package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// historyBranchMenuFixture builds a repository with main checked out and
// work of its own, the feature branch ahead with work only it reaches, and
// feature pushed to a bare origin so the sidebar lists feature and
// origin/feature.
func historyBranchMenuFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CreateBranch("feature")
	repo.Checkout("feature")
	repo.CommitFile("feature.txt", "feature\n", "feature work")
	repo.Checkout("main")
	repo.CommitFile("main.txt", "main\n", "main work")
	repo.AddBareRemote("origin")
	repo.Git("push", "-q", "origin", "feature")
	return repo
}

// Choosing the local branch row's Show Only in History entry filters the
// history to the commits the branch reaches, switches to the History page
// showing the branch's short name in the drop-down, and writes the full
// reference to the repository settings.
func TestHistoryBranchMenuLocalEntry(t *testing.T) {
	repo := historyBranchMenuFixture(t, "hbmenu-local")

	h := newTestApp(t)
	saved := h.openRepo(repo.StoreRepo())
	h.drain()
	if h.app.route.page == pageHistory {
		t.Fatal("setup: the repository opened on the History page, the navigation assertion would prove nothing")
	}
	// Seed unrelated repository settings so the test confirms the branch
	// filter save leaves them intact.
	seedMeta, ok := h.store.Get(saved.ID)
	if !ok {
		t.Fatal("setup: repository missing from the store")
	}
	seedLocal := seedMeta.Local
	seedLocal.TabWidth = 8
	seedLocal.HistoryHideStashes = true
	if err := h.store.UpdateLocal(saved.ID, seedLocal); err != nil {
		t.Fatalf("setup: seed unrelated repo settings: %v", err)
	}

	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}
	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("session branch filter = %q, want refs/heads/feature", got)
	}
	if h.ui.HasText("main work") {
		t.Fatalf("main-only commit visible in the filtered history; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("feature work") {
		t.Fatalf("feature commit missing in the filtered history; texts=%q", h.ui.Texts())
	}
	if len(h.app.session.Snapshot().Commits) != 2 {
		t.Fatalf("filtered snapshot = %d commits (%q), want exactly the two the branch reaches",
			len(h.app.session.Snapshot().Commits), historySubjects(h))
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "feature" {
		t.Fatalf("branch select access = %+v (found=%v), want value feature", sel, ok)
	}
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != "refs/heads/feature" {
		t.Fatalf("stored branch filter = %q, want refs/heads/feature", meta.Local.HistoryBranch)
	}
	if meta.Local.TabWidth != 8 || !meta.Local.HistoryHideStashes {
		t.Fatalf("unrelated repo settings were lost: %+v", meta.Local)
	}

	// A new app instance over the same store file reopens filtered.
	h2 := newTestAppAtStore(t, h.store.Path())
	openHistoryPage(t, h2, repo.StoreRepo())
	if got := h2.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("reopened branch filter = %q, want refs/heads/feature", got)
	}
	if len(h2.app.session.Snapshot().Commits) != 2 {
		t.Fatalf("reopened snapshot = %d commits, want the two the branch reaches", len(h2.app.session.Snapshot().Commits))
	}
}

// The remote branch row carries the same entry, filtering to the commits
// the remote-tracking branch reaches and storing its full reference.
func TestHistoryBranchMenuRemoteEntry(t *testing.T) {
	repo := historyBranchMenuFixture(t, "hbmenu-remote")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if h.app.route.page == pageHistory {
		t.Fatal("setup: the repository opened on the History page, the navigation assertion would prove nothing")
	}

	if _, ok := h.ui.Find("origin/feature"); !ok {
		t.Fatalf("origin/feature missing from the sidebar; texts=%q", h.ui.Texts())
	}
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'origin/feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}
	if got := h.app.session.HistoryBranch(); got != "refs/remotes/origin/feature" {
		t.Fatalf("session branch filter = %q, want refs/remotes/origin/feature", got)
	}
	if h.ui.HasText("main work") {
		t.Fatalf("main-only commit visible in the filtered history; texts=%q", h.ui.Texts())
	}
	if len(h.app.session.Snapshot().Commits) != 2 {
		t.Fatalf("filtered snapshot = %d commits (%q), want exactly the two the branch reaches",
			len(h.app.session.Snapshot().Commits), historySubjects(h))
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "origin/feature" {
		t.Fatalf("branch select access = %+v (found=%v), want value origin/feature", sel, ok)
	}
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != "refs/remotes/origin/feature" {
		t.Fatalf("stored branch filter = %q, want refs/remotes/origin/feature", meta.Local.HistoryBranch)
	}
}

// Choosing the entry for the branch the history already shows changes
// nothing: the page still switches to History, but no reload runs.
func TestHistoryBranchMenuReentryNoReload(t *testing.T) {
	repo := historyBranchMenuFixture(t, "hbmenu-reentry")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.app.session.SetHistoryScope(false, false, "refs/heads/feature")
	h.drain()
	mustClick(t, h, "Changes")
	h.ui.Frame()
	if h.app.route.page == pageHistory {
		t.Fatal("setup: still on History after clicking Changes")
	}
	rec := installHistoryLogRecorder(t, h)
	before := countHistoryLogs(rec)

	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if got := countHistoryLogs(rec) - before; got != 0 {
		t.Fatalf("re-choosing the same branch ran %d git log commands, want 0", got)
	}
	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("session branch filter = %q, want refs/heads/feature", got)
	}
	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}
}

// The entry is its own group in the local branch menu — a separator, then
// Show Only '<name>' in History — right behind the sync group and ahead of
// the manage group, in the menu of a branch without remotes.
func TestHistoryBranchMenuItemPosition(t *testing.T) {
	repo := newGitRepo(t, "hbmenu-position")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	if err := h.ui.RightClick("main"); err != nil {
		t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	menu := h.ui.Menu()
	h.ui.CloseMenu()

	idx := slices.Index(menu, "Show Only 'main' in History")
	if idx < 0 {
		t.Fatalf("menu %q misses the Show Only in History entry", menu)
	}
	if idx == 0 || menu[idx-1] != "-" {
		t.Fatalf("menu %q: the entry does not start its own group", menu)
	}
	pin := slices.Index(menu, "Pin")
	if pin < 0 || menu[pin-1] != "-" {
		t.Fatalf("menu %q: the manage group lost its separator", menu)
	}
	for i := idx + 1; i < pin-1; i++ {
		if strings.HasPrefix(menu[i], "Show Only") {
			t.Fatalf("menu %q: a second Show Only entry inside the group", menu)
		}
	}
	// Nothing of the entry's group stands between it and the manage group:
	// the separator ahead of Pin is the group's own.
	if pin-idx != 2 {
		t.Fatalf("menu %q: the entry does not stand right ahead of the manage group", menu)
	}
}

// A remote branch literally named HEAD never carries the entry: its short
// name cannot scope a history unambiguously.
func TestHistoryBranchMenuNoItemForRemoteHead(t *testing.T) {
	repo, _ := remoteHeadBranchFixture(t, "hbmenu-remotehead", "https://github.com/owner/repo.git")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	if _, ok := h.ui.Find("origin/HEAD"); !ok {
		t.Fatalf("origin/HEAD missing from the sidebar; texts=%q", h.ui.Texts())
	}
	if err := h.ui.RightClick("origin/HEAD"); err != nil {
		t.Fatalf("right-click origin/HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	menu := h.ui.Menu()
	h.ui.CloseMenu()
	for _, item := range menu {
		if strings.HasPrefix(item, "Show Only") {
			t.Fatalf("menu %q: origin/HEAD carries the Show Only entry", menu)
		}
	}
}

// With the filter on a branch whose short name is 40 characters long, the
// header keeps its single row: the branch drop-down widens for the name,
// and the First Parent and Stashes check boxes stay complete inside the
// header — same row as the drop-down, unshrunk, inside the window.
func TestHistoryBranchMenuLongNameHeaderBounds(t *testing.T) {
	long := "feature/" + strings.Repeat("x", 32)
	if len(long) != 40 {
		t.Fatalf("fixture: branch name = %d characters, want 40", len(long))
	}
	repo := newGitRepo(t, "hbmenu-longname")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CreateBranch(long)
	repo.WriteFile("dirty.txt", "dirty\n")
	repo.Git("add", "--", "dirty.txt")
	repo.Git("stash", "push", "-q", "-m", "long name stash")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// The check boxes as the unfiltered header draws them.
	fpBefore, ok := h.ui.AccessByRole(ui.RoleCheckBox, "First Parent Only")
	if !ok {
		t.Fatal("setup: First Parent Only missing from the unfiltered header")
	}
	stBefore, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Show Stashes")
	if !ok {
		t.Fatal("setup: Show Stashes missing from the unfiltered header")
	}

	rec := installHistoryLogRecorder(t, h)
	if err := h.ui.RightClick(long); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", long, err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only '" + long + "' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	wantRef := "refs/heads/" + long
	if got := h.app.session.HistoryBranch(); got != wantRef {
		t.Fatalf("session branch filter = %q, want %q", got, wantRef)
	}
	if args := lastHistoryLogArgs(t, rec); !slices.Contains(args, wantRef) {
		t.Fatalf("log args %q miss slash-containing branch ref %q", args, wantRef)
	}
	meta, ok := h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != wantRef {
		t.Fatalf("stored branch filter = %q, want %q", meta.Local.HistoryBranch, wantRef)
	}

	sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches")
	if !ok {
		t.Fatal("branch drop-down missing from the filtered header")
	}
	if sel.Value != long {
		t.Fatalf("branch select value = %q, want %q", sel.Value, long)
	}
	fpAfter, ok := h.ui.AccessByRole(ui.RoleCheckBox, "First Parent Only")
	if !ok {
		t.Fatal("First Parent Only missing from the filtered header")
	}
	stAfter, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Show Stashes")
	if !ok {
		t.Fatal("Show Stashes missing from the filtered header")
	}
	// The harness window is 1200 wide.
	for name, box := range map[string]ui.AccessInfo{"First Parent Only": fpAfter, "Show Stashes": stAfter} {
		if box.Bounds.Y < sel.Bounds.Y-1 || box.Bounds.Y > sel.Bounds.Y+1 {
			t.Fatalf("%s Y = %v, want the drop-down's row %v: the header wrapped", name, box.Bounds.Y, sel.Bounds.Y)
		}
		if box.Bounds.X+box.Bounds.W > 1200 {
			t.Fatalf("%s right edge %v past the window width 1200", name, box.Bounds.X+box.Bounds.W)
		}
	}
	if fpAfter.Bounds.W != fpBefore.Bounds.W {
		t.Fatalf("First Parent Only width %v, want unshrunk %v", fpAfter.Bounds.W, fpBefore.Bounds.W)
	}
	if stAfter.Bounds.W != stBefore.Bounds.W {
		t.Fatalf("Show Stashes width %v, want unshrunk %v", stAfter.Bounds.W, stBefore.Bounds.W)
	}
}
