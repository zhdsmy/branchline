package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// countOpens makes every repository the app opens record its name in
// order, so a test sees which repositories a flow loaded and which it left
// alone.
func countOpens(h *testHarness) *[]string {
	var opened []string
	prefs := h.store.Settings()
	h.app.openRepoFn = func(m store.Repo) *git.Repo {
		opened = append(opened, m.Name)
		return git.New(m.ExecutorFor(prefs))
	}
	return &opened
}

// tabNames lists the strip's names in tab order.
func tabNames(a *app) []string {
	var names []string
	for _, tab := range a.tabs {
		names = append(names, tabName(tab))
	}
	return names
}

// restoreFixture adds the named repositories to a fresh app's list, saves
// them as the open tabs with active shown, and starts the app as a launch
// does. Each repository has one commit, whose hash the map returns.
func restoreFixture(t *testing.T, names []string, active string) (*testHarness, map[string]store.Repo, map[string]string, *[]string) {
	t.Helper()
	t.Setenv("BRANCHLINE_OPEN", "")
	h := newTestApp(t)
	saved := map[string]store.Repo{}
	heads := map[string]string{}
	var ids []string
	for _, name := range names {
		r := newGitRepo(t, name)
		heads[name] = r.CommitFile("a.txt", name+"\n", name+" commit")
		s, err := h.store.Add(r.StoreRepo())
		if err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
		saved[name] = s
		ids = append(ids, s.ID)
	}
	if err := h.store.SetTabSession(ids, saved[active].ID, true); err != nil {
		t.Fatalf("save tab session: %v", err)
	}
	opened := countOpens(h)
	h.app.openStartupRepo()
	h.drain()
	return h, saved, heads, opened
}

// TestRepoTabRestoreLoadsActiveOnly pins the startup restore: every saved
// tab comes back in its order with the active one shown, only the active
// tab's repository loads, the others keep their place in the saved session,
// and a background tab loads the first time it shows.
func TestRepoTabRestoreLoadsActiveOnly(t *testing.T) {
	h, saved, heads, opened := restoreFixture(t, []string{"restore-a", "restore-b", "restore-c"}, "restore-b")

	if got, want := tabNames(h.app), []string{"restore-a", "restore-b", "restore-c"}; !slices.Equal(got, want) {
		t.Fatalf("restored tabs = %q, want %q", got, want)
	}
	if h.app.activeTab != 1 || h.app.session.Snapshot().Status.Head != heads["restore-b"] {
		t.Fatalf("active tab %d with HEAD %q, want tab 1 showing restore-b at %q", h.app.activeTab, h.app.session.Snapshot().Status.Head, heads["restore-b"])
	}
	if !slices.Equal(*opened, []string{"restore-b"}) {
		t.Fatalf("startup opened %q, want only the active restore-b", *opened)
	}
	for _, i := range []int{0, 2} {
		if h.app.tabs[i].session.HasRepo() {
			t.Fatalf("background tab %d opened its repository at startup", i)
		}
	}
	wantIDs := []string{saved["restore-a"].ID, saved["restore-b"].ID, saved["restore-c"].ID}
	if got := h.store.OpenTabs(); !slices.Equal(got, wantIDs) {
		t.Fatalf("saved tabs after restore = %v, want all three %v", got, wantIDs)
	}
	h.ui.Frame()
	if !h.ui.HasText("restore-a") || !h.ui.HasText("restore-c") {
		t.Fatalf("strip does not name the waiting tabs; texts=%q", h.ui.Texts())
	}

	h.app.switchTab(0)
	h.drain()
	if h.app.session.Meta().ID != saved["restore-a"].ID || h.app.session.Snapshot().Status.Head != heads["restore-a"] {
		t.Fatalf("first show of tab 0 = %q at %q, want restore-a loaded at %q", h.app.session.Meta().Name, h.app.session.Snapshot().Status.Head, heads["restore-a"])
	}
	if !slices.Equal(*opened, []string{"restore-b", "restore-a"}) {
		t.Fatalf("opens after showing tab 0 = %q, want restore-a loaded once on its first show", *opened)
	}
	if got := h.store.OpenTabs(); !slices.Equal(got, wantIDs) {
		t.Fatalf("saved tabs after the first show = %v, want the order kept %v", got, wantIDs)
	}
	if active, _ := h.store.ActiveTab(); active != saved["restore-a"].ID {
		t.Fatalf("saved active = %q, want restore-a", active)
	}

	// Showing it again reads nothing new: the tab keeps its loaded session.
	h.app.switchTab(1)
	h.app.switchTab(0)
	h.drain()
	if len(*opened) != 2 {
		t.Fatalf("opens after showing tab 0 again = %q, want no further open", *opened)
	}
}

// TestRepoTabRestoreClosingActiveShowsWaitingNeighbor closes the active tab
// beside a tab still waiting to open: the neighbor taking over loads.
func TestRepoTabRestoreClosingActiveShowsWaitingNeighbor(t *testing.T) {
	h, saved, heads, _ := restoreFixture(t, []string{"close-a", "close-b"}, "close-a")
	h.app.closeTabAt(0)
	h.drain()
	if len(h.app.tabs) != 1 || h.app.session.Meta().ID != saved["close-b"].ID || h.app.session.Snapshot().Status.Head != heads["close-b"] {
		t.Fatalf("after closing the active tab: %d tabs showing %q at %q, want close-b loaded", len(h.app.tabs), h.app.session.Meta().Name, h.app.session.Snapshot().Status.Head)
	}
}

// TestRepoTabRestoreOpeningWaitingRepoSwitches opens a repository a waiting
// tab holds from the list: the window switches to that tab, which loads,
// rather than opening the repository a second time in the active tab.
func TestRepoTabRestoreOpeningWaitingRepoSwitches(t *testing.T) {
	h, saved, heads, opened := restoreFixture(t, []string{"switch-a", "switch-b"}, "switch-a")
	if !h.app.switchRepoByID(saved["switch-b"].ID) {
		t.Fatal("switchRepoByID reported the repository missing")
	}
	h.drain()
	if len(h.app.tabs) != 2 || h.app.activeTab != 1 || h.app.session.Snapshot().Status.Head != heads["switch-b"] {
		t.Fatalf("after opening switch-b: %d tabs, active %d at %q; want its waiting tab 1 shown and loaded", len(h.app.tabs), h.app.activeTab, h.app.session.Snapshot().Status.Head)
	}
	if got := tabNames(h.app); !slices.Equal(got, []string{"switch-a", "switch-b"}) {
		t.Fatalf("tabs = %q, want switch-a kept in tab 0", got)
	}
	if !slices.Equal(*opened, []string{"switch-a", "switch-b"}) {
		t.Fatalf("opens = %q, want each repository opened once", *opened)
	}
}

// TestRepoTabRestoreRenamedAndRemovedWhileWaiting renames and removes the
// repositories of tabs still waiting to open: the renamed one opens under
// its new name, the removed one's tab closes and leaves the saved session.
func TestRepoTabRestoreRenamedAndRemovedWhileWaiting(t *testing.T) {
	h, saved, _, _ := restoreFixture(t, []string{"wait-a", "wait-b", "wait-c"}, "wait-a")
	if err := h.store.Rename(saved["wait-b"].ID, "wait-renamed"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	h.app.removeRepo(&reposUIState{}, saved["wait-c"])
	h.drain()
	if got := h.store.OpenTabs(); !slices.Equal(got, []string{saved["wait-a"].ID, saved["wait-b"].ID}) {
		t.Fatalf("saved tabs after removing wait-c = %v, want wait-a and wait-b", got)
	}
	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after removing wait-c = %q, want its tab closed", tabNames(h.app))
	}
	h.app.switchTab(1)
	h.drain()
	if got := h.app.session.Meta().Name; got != "wait-renamed" {
		t.Fatalf("waiting tab opened as %q, want the list's new name wait-renamed", got)
	}
}

// TestRepoTabRestoreSkipsGoneDuplicatesAndCaps restores a saved session
// naming a repository twice, one gone from the list, and more than the
// window holds: duplicates and gone entries are skipped, the rest come back
// up to the limit, and an active repository past the limit leaves the first
// tab shown.
func TestRepoTabRestoreSkipsGoneDuplicatesAndCaps(t *testing.T) {
	t.Setenv("BRANCHLINE_OPEN", "")
	h := newTestApp(t)
	first := newGitRepo(t, "cap-00")
	head := first.CommitFile("a.txt", "a\n", "first")
	s0, err := h.store.Add(first.StoreRepo())
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	ids := []string{s0.ID, s0.ID, "gone"}
	want := []string{"cap-00"}
	for i := 1; i <= maxTabs+1; i++ {
		name := fmt.Sprintf("cap-%02d", i)
		// The tabs past the first never load, so a plain folder serves.
		s, err := h.store.Add(store.Repo{Kind: store.Local, Name: name, Path: filepath.Join(t.TempDir(), name)})
		if err != nil {
			t.Fatalf("add %s: %v", name, err)
		}
		ids = append(ids, s.ID)
		if len(want) < maxTabs {
			want = append(want, name)
		}
	}
	if err := h.store.SetTabSession(ids, ids[len(ids)-1], true); err != nil {
		t.Fatalf("save tab session: %v", err)
	}
	opened := countOpens(h)
	h.app.openStartupRepo()
	h.drain()
	if got := tabNames(h.app); !slices.Equal(got, want) {
		t.Fatalf("restored tabs = %q, want %q", got, want)
	}
	if h.app.activeTab != 0 || h.app.session.Snapshot().Status.Head != head || !slices.Equal(*opened, []string{"cap-00"}) {
		t.Fatalf("active tab %d at %q after opening %q, want tab 0 with cap-00 loaded alone", h.app.activeTab, h.app.session.Snapshot().Status.Head, *opened)
	}
}

// TestRepoTabLimit fills the window to maxTabs: New Tab, Open in New Tab
// and a flow finishing after its tab closed all stop there with a toast.
func TestRepoTabLimit(t *testing.T) {
	repoA := newGitRepo(t, "limit-a")
	repoA.CommitFile("a.txt", "a\n", "a")
	repoB := newGitRepo(t, "limit-b")
	repoB.CommitFile("b.txt", "b\n", "b")
	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	savedB, err := h.store.Add(repoB.StoreRepo())
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	for len(h.app.tabs) < maxTabs {
		clickMenuItem(t, rig, menuIDNewTab)
		h.drain()
	}
	if h.ui.HasText(tabLimitToast) {
		t.Fatal("the limit toast showed before the limit was reached")
	}
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	if len(h.app.tabs) != maxTabs || !h.ui.HasText(tabLimitToast) {
		t.Fatalf("New Tab past the limit: %d tabs, want %d and the toast %q; texts=%q", len(h.app.tabs), maxTabs, tabLimitToast, h.ui.Texts())
	}

	// The active tab is empty, so Open in New Tab fills it in place. The
	// toasts below are read before any frame consumes them.
	h.app.openInNewTab(savedB)
	if h.app.toast != "" {
		t.Fatalf("Open in New Tab into the empty active tab toasted %q", h.app.toast)
	}
	h.drain()
	if len(h.app.tabs) != maxTabs || h.app.session.Meta().ID != savedB.ID {
		t.Fatalf("Open in New Tab into the empty active tab: %d tabs showing %q", len(h.app.tabs), h.app.session.Meta().Name)
	}
	// Every tab now holds a repository or is empty but inactive: a further
	// one finds the window full.
	repoC := newGitRepo(t, "limit-c")
	repoC.CommitFile("c.txt", "c\n", "c")
	savedC, err := h.store.Add(repoC.StoreRepo())
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	h.app.openInNewTab(savedC)
	if toast := h.app.toast; toast != tabLimitToast {
		t.Fatalf("Open in New Tab past the limit toasted %q, want %q", toast, tabLimitToast)
	}
	h.drain()
	if len(h.app.tabs) != maxTabs || h.app.session.Meta().ID != savedB.ID {
		t.Fatalf("Open in New Tab past the limit: %d tabs showing %q, want %d still showing limit-b", len(h.app.tabs), h.app.session.Meta().Name, maxTabs)
	}

	// A flow whose tab closed opens its repository in a tab of its own,
	// which a full window cannot add.
	gone := newRepoTab(h.app)
	h.app.openRepoFrom(gone, savedC)
	if toast := h.app.toast; toast != "limit-c is in the repository list: close a tab to open it." {
		t.Fatalf("openRepoFrom a closed tab in a full window toasted %q", toast)
	}
	h.drain()
	if len(h.app.tabs) != maxTabs || h.app.session.Meta().ID != savedB.ID {
		t.Fatalf("openRepoFrom a closed tab in a full window: %d tabs showing %q", len(h.app.tabs), h.app.session.Meta().Name)
	}
}

// TestRepoMenuOpenInNewTab chooses Open in New Tab from the switcher's row
// menu: a repository no tab holds opens in a new tab beside the active one,
// one a tab holds switches there, and an empty active tab takes it in place.
func TestRepoMenuOpenInNewTab(t *testing.T) {
	alpha := newGitRepo(t, "newtab-alpha")
	alpha.CommitFile("a.txt", "a\n", "alpha")
	beta := newGitRepo(t, "newtab-beta")
	betaHash := beta.CommitFile("b.txt", "b\n", "beta")
	gamma := newGitRepo(t, "newtab-gamma")
	gamma.CommitFile("c.txt", "c\n", "gamma")

	h := newTestApp(t, beta.StoreRepo(), gamma.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()

	choose := func(name string) {
		t.Helper()
		openSwitcherPopup(t, h)
		rightClickRepoRow(t, h, name)
		if err := h.ui.ChooseMenuItem("Open in New Tab"); err != nil {
			t.Fatalf("choose Open in New Tab on %s: %v; menu=%q", name, err, h.ui.Menu())
		}
		h.ui.Frame()
		h.drain()
		if h.app.reposUI().popupOpen {
			t.Fatalf("the popup stayed open after Open in New Tab on %s", name)
		}
	}

	choose("newtab-beta")
	if got := tabNames(h.app); !slices.Equal(got, []string{"newtab-alpha", "newtab-beta"}) || h.app.activeTab != 1 {
		t.Fatalf("after opening beta in a new tab: tabs %q, active %d", got, h.app.activeTab)
	}
	if h.app.session.Snapshot().Status.Head != betaHash {
		t.Fatalf("beta tab HEAD = %q, want %q", h.app.session.Snapshot().Status.Head, betaHash)
	}

	choose("newtab-alpha")
	if got := tabNames(h.app); len(got) != 2 || h.app.activeTab != 0 {
		t.Fatalf("Open in New Tab on alpha: tabs %q, active %d; want a switch to its tab 0", got, h.app.activeTab)
	}

	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	choose("newtab-gamma")
	if got := tabNames(h.app); !slices.Equal(got, []string{"newtab-alpha", "newtab-beta", "newtab-gamma"}) || h.app.activeTab != 2 {
		t.Fatalf("Open in New Tab from an empty tab: tabs %q, active %d; want gamma in the empty tab 2", got, h.app.activeTab)
	}
}
