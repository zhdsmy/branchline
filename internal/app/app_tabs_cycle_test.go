package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// cycleTabsHarness builds three tabs — alpha, beta, gamma — with alpha's
// tab active, for the keyboard cycling tests.
func cycleTabsHarness(t *testing.T) *testHarness {
	t.Helper()
	repoA := newGitRepo(t, "cycle-alpha")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "cycle-beta")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	repoG := newGitRepo(t, "cycle-gamma")
	repoG.CommitFile("g.txt", "one\n", "commit g1")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(repoB.StoreRepo())
	h.drain()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(repoG.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	h.drain()
	if len(h.app.tabs) != 3 || h.app.activeTab != 0 {
		t.Fatalf("fixture: tabs = %d active = %d, want 3 tabs with the first active", len(h.app.tabs), h.app.activeTab)
	}
	return h
}

// TestRepoTabCycleCtrlTab presses Ctrl+Tab through the window's real key
// path: the active tab moves right one step per press and wraps at the
// right end.
func TestRepoTabCycleCtrlTab(t *testing.T) {
	h := cycleTabsHarness(t)

	sequence := []int{1, 2, 0, 1}
	for step, want := range sequence {
		h.ui.Key(ui.Ctrl, ui.KeyTab)
		h.drain()
		if h.app.activeTab != want {
			t.Fatalf("Ctrl+Tab press %d: activeTab = %d, want %d — cycling right with wraparound", step+1, h.app.activeTab, want)
		}
	}
	if h.app.session != h.app.tabs[1].session {
		t.Fatal("the session did not follow the cycled tab")
	}
}

// TestRepoTabCycleCtrlShiftTab presses Ctrl+Shift+Tab: the active tab moves
// left one step per press, wrapping past the first tab to the last.
func TestRepoTabCycleCtrlShiftTab(t *testing.T) {
	h := cycleTabsHarness(t)

	sequence := []int{2, 1, 0, 2}
	for step, want := range sequence {
		h.ui.Key(ui.Ctrl|ui.Shift, ui.KeyTab)
		h.drain()
		if h.app.activeTab != want {
			t.Fatalf("Ctrl+Shift+Tab press %d: activeTab = %d, want %d — cycling left with wraparound", step+1, h.app.activeTab, want)
		}
	}
}

// TestRepoTabCycleBracketShortcuts pins the ⌘⇧] and ⌘⇧[ spellings of the
// same cycling: right bracket forward, left bracket backward.
func TestRepoTabCycleBracketShortcuts(t *testing.T) {
	h := cycleTabsHarness(t)

	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("⌘⇧]: activeTab = %d, want 1", h.app.activeTab)
	}
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	h.drain()
	if h.app.activeTab != 2 {
		t.Fatalf("⌘⇧] again: activeTab = %d, want 2", h.app.activeTab)
	}
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("⌘⇧[: activeTab = %d, want 1 — back one tab", h.app.activeTab)
	}
}

// TestRepoTabCycleBracketNeverNavigates pins the separation from the back
// shortcut: ⌘⇧[ must not touch the browsing history the plain ⌘[ walks.
// One tab makes cycling a no-op, so any movement is the wrong shortcut's.
func TestRepoTabCycleBracketNeverNavigates(t *testing.T) {
	repoA := newGitRepo(t, "cycle-nav")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "cycle-nav-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(repoB.StoreRepo())
	h.drain()

	// Walk Changes → History in the second tab, so a history to go back in exists.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("open History: %v", err)
	}
	h.drain()
	if len(h.app.history) != 1 {
		t.Fatalf("fixture: navigation history = %d entries, want 1", len(h.app.history))
	}
	routeBefore := h.app.route

	// ⌘⇧[ cycles back to the first tab — the history of either tab must
	// not move; going back would drop the one entry it has.
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	h.drain()
	if h.app.activeTab != 0 {
		t.Fatalf("⌘⇧[ did not cycle to the previous tab; activeTab = %d", h.app.activeTab)
	}
	// Returning to the second tab must find its history untouched.
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("fixture: could not cycle back; activeTab = %d", h.app.activeTab)
	}
	if h.app.route != routeBefore {
		t.Fatalf("the route moved to %+v — ⌘⇧[ triggered Back/Forward instead of only cycling tabs", h.app.route)
	}
	if len(h.app.history) != 1 {
		t.Fatalf("the browsing history moved to %d entries — ⌘⇧[ navigated", len(h.app.history))
	}

	// Positive control: plain ⌘[ does go back, creating forward history.
	h.ui.Key(ui.Cmd, ui.KeyBracketLeft)
	h.drain()
	if len(h.app.history) != 0 || len(h.app.forward) != 1 {
		t.Fatalf("positive control: ⌘[ did not go back; history=%d forward=%d", len(h.app.history), len(h.app.forward))
	}
	backRoute := h.app.route

	// ⌘⇧] cycles forward to tab 0 without consuming tab 1's forward history.
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	h.drain()
	if h.app.activeTab != 0 {
		t.Fatalf("⌘⇧] did not cycle to the next tab; activeTab = %d", h.app.activeTab)
	}
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("fixture: could not cycle back to tab 1; activeTab = %d", h.app.activeTab)
	}
	if h.app.route != backRoute || len(h.app.forward) != 1 {
		t.Fatalf("⌘⇧] triggered Forward instead of only cycling tabs: route=%+v forward=%d", h.app.route, len(h.app.forward))
	}
}

// TestRepoTabCycleCtrlTabFromFocusedInputs pins that Ctrl+Tab and
// Ctrl+Shift+Tab still switch tabs when the commit message box or the
// commit search input holds focus, and never insert characters into either.
func TestRepoTabCycleCtrlTabFromFocusedInputs(t *testing.T) {
	h := cycleTabsHarness(t)

	// 1. Focus the commit message TextArea on tab 0 and type text.
	if err := h.ui.Click("Commit message"); err != nil {
		t.Fatalf("focus Commit message: %v", err)
	}
	h.ui.Type("keep me")
	h.ui.Frame()
	if got := h.app.changesView.message; got != "keep me" {
		t.Fatalf("fixture: commit message = %q, want %q", got, "keep me")
	}

	h.ui.Key(ui.Ctrl, ui.KeyTab)
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("Ctrl+Tab from focused commit message: activeTab = %d, want 1", h.app.activeTab)
	}
	h.ui.Key(ui.Ctrl|ui.Shift, ui.KeyTab)
	h.drain()
	if h.app.activeTab != 0 {
		t.Fatalf("Ctrl+Shift+Tab back to tab 0: activeTab = %d, want 0", h.app.activeTab)
	}
	if got := h.app.changesView.message; got != "keep me" {
		t.Fatalf("commit message mutated by Ctrl+Tab = %q, want %q", got, "keep me")
	}

	// 2. Open History -> Search Commits on tab 0, focus the Search query TextInput, and type text.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("open History: %v", err)
	}
	h.drain()
	if err := h.ui.Click("Search Commits"); err != nil {
		t.Fatalf("open Search Commits: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.ui.Click("Search query"); err != nil {
		t.Fatalf("focus Search query: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Type("needle")
	h.ui.Frame()
	if got := h.app.searchUI().query; got != "needle" {
		t.Fatalf("fixture: search query = %q, want %q", got, "needle")
	}

	h.ui.Key(ui.Ctrl, ui.KeyTab)
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("Ctrl+Tab from focused search input: activeTab = %d, want 1", h.app.activeTab)
	}
	h.ui.Key(ui.Ctrl|ui.Shift, ui.KeyTab)
	h.drain()
	if h.app.activeTab != 0 {
		t.Fatalf("Ctrl+Shift+Tab back to tab 0: activeTab = %d, want 0", h.app.activeTab)
	}
	if got := h.app.searchUI().query; got != "needle" {
		t.Fatalf("search query mutated by Ctrl+Tab = %q, want %q", got, "needle")
	}
}

// TestRepoTabCycleSingleTabNoop pins the single-tab case: the cycling keys
// do nothing at all — no switch, no error, no navigation.
func TestRepoTabCycleSingleTabNoop(t *testing.T) {
	repoA := newGitRepo(t, "cycle-single")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()

	h.ui.Key(ui.Ctrl, ui.KeyTab)
	h.ui.Key(ui.Ctrl|ui.Shift, ui.KeyTab)
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	h.drain()
	if len(h.app.tabs) != 1 || h.app.activeTab != 0 {
		t.Fatalf("cycling with one tab changed tabs = %d active = %d", len(h.app.tabs), h.app.activeTab)
	}
}

// TestRepoTabRemoveRepoClosesBackgroundTab removes the repository a
// background tab holds, through the switcher row's real remove button: the
// tab closes with its repository — no confirmation, drafts included — and
// the active tab is undisturbed.
func TestRepoTabRemoveRepoClosesBackgroundTab(t *testing.T) {
	repoA := newGitRepo(t, "remove-bg-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "remove-bg-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	savedA := h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatal("fixture: tab B is not active")
	}

	openSwitcherPopup(t, h)
	if err := h.ui.Click("Remove " + savedA.Name); err != nil {
		t.Fatalf("click Remove %s: %v\ntexts=%q", savedA.Name, err, h.ui.Texts())
	}
	h.drain()

	if len(h.app.tabs) != 1 {
		t.Fatalf("tabs after removing the background repository = %d, want 1 — its tab closes with it", len(h.app.tabs))
	}
	if sessA.HasRepo() || sessA.Meta().Name != "" {
		t.Fatal("the removed tab's session still holds its repository")
	}
	if h.app.session != sessB {
		t.Fatal("the active tab changed for the background removal")
	}
	if h.app.session.Meta().Name == "" {
		t.Fatal("the surviving tab lost its repository")
	}
	for _, r := range h.store.Repos() {
		if r.ID == savedA.ID {
			t.Fatal("the repository is still in the store list")
		}
	}
}

// TestRepoTabRemoveRepoActiveTabWithOthers removes the repository the
// active tab itself holds while another tab exists: the active tab closes
// exactly as closing it by hand would, and the neighbor takes over.
func TestRepoTabRemoveRepoActiveTabWithOthers(t *testing.T) {
	repoA := newGitRepo(t, "remove-act-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "remove-act-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	savedA := h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	// Activate the first tab again: it is the one removed.
	h.app.switchTab(0)
	h.drain()

	openSwitcherPopup(t, h)
	if err := h.ui.Click("Remove " + savedA.Name); err != nil {
		t.Fatalf("click Remove %s: %v\ntexts=%q", savedA.Name, err, h.ui.Texts())
	}
	h.drain()

	if len(h.app.tabs) != 1 {
		t.Fatalf("tabs after removing the active repository = %d, want 1", len(h.app.tabs))
	}
	if h.app.session != sessB {
		t.Fatal("the neighbor tab did not take over after the active tab's removal")
	}
	if h.app.session.Meta().Name == "" {
		t.Fatal("the surviving tab lost its repository")
	}
	if h.ui.HasText("Close Tab?") {
		t.Fatal("the removal asked about the draft: removal needs no confirmation")
	}
}
