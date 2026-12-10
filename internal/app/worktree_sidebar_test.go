package app

// Tests of the sidebar's Worktrees section: the section appears only while
// the repository has linked checkouts, its rows open, copy and remove
// worktrees, and the remove confirmation re-reads the worktree list before
// deleting. The fixtures build their linked worktrees inside the tests' own
// temporary directories through the git layer or plain git commands; nothing
// outside the temporary directories is touched.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/sliceid"
	"github.com/zhdsmy/branchline/internal/store"
)

// realPath resolves symlinks in path, the canonical form git worktree list
// reports and the Worktrees rows key by. macOS temporary directories live
// under /var, a symlink to /private/var, so expectations compare in this
// form.
func realPath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return resolved
}

// addWorktree adds a linked checkout of the fixture repository at dir with
// branch checked out, through the same git layer entry point the app uses.
// branch must not exist yet.
func addWorktree(t *testing.T, repo *gitRepoFixture, dir, branch string) {
	t.Helper()
	r := git.New(&git.LocalExecutor{Dir: repo.Path()})
	if err := r.WorktreeAddAt(dir, branch, "HEAD"); err != nil {
		t.Fatalf("add linked worktree %s of %s: %v", dir, branch, err)
	}
}

// addDetachedWorktree adds a linked checkout of the fixture repository at
// dir with a detached HEAD.
func addDetachedWorktree(t *testing.T, repo *gitRepoFixture, dir string) {
	t.Helper()
	repo.Git("worktree", "add", "--detach", "--", dir, "HEAD")
}

// worktreeFixture builds a repository with main checked out and one linked
// worktree of branch wtBranch in a directory named after dirName, and
// returns the repository and the linked checkout's canonical path.
func worktreeFixture(t *testing.T, name, dirName, wtBranch string) (*gitRepoFixture, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "initial commit")
	dir := filepath.Join(t.TempDir(), dirName)
	addWorktree(t, repo, dir, wtBranch)
	return repo, realPath(t, dir)
}

// worktreeRowKeys lists the keys of the row table's worktree rows in
// display order. Worktree rows key by "wt-" plus the canonical checkout
// path.
func worktreeRowKeys(h *testHarness) []string {
	var out []string
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if strings.HasPrefix(entry.key, "wt-") {
			out = append(out, strings.TrimPrefix(entry.key, "wt-"))
		}
	}
	return out
}

// sidebarSectionEntry returns the row table entry of the section header of
// title, or false when the table has no such section.
func sidebarSectionEntry(h *testHarness, title string) (sidebarRowEntry, bool) {
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowSection && entry.title == title {
			return entry, true
		}
	}
	return sidebarRowEntry{}, false
}

// waitPosted blocks until at least one UI callback waits in the queue
// without running it, so the test can change the world before the callback
// executes — exactly the moment a slow user gets between a background
// answer and its delivery.
func (q *uiQueue) waitPosted(t *testing.T) {
	t.Helper()
	var timedOut bool
	timer := time.AfterFunc(queueTimeout, func() {
		q.mu.Lock()
		timedOut = true
		q.cond.Broadcast()
		q.mu.Unlock()
	})
	defer timer.Stop()

	q.mu.Lock()
	for len(q.pending) == 0 && q.active > 0 && !timedOut {
		q.cond.Wait()
	}
	posted := len(q.pending)
	q.mu.Unlock()
	if posted == 0 {
		if timedOut {
			t.Fatal("timed out waiting for a posted UI callback")
		}
		t.Fatal("no UI callback posted and no active workers")
	}
}

// openWorktreeMenu right-clicks the worktree row of fullPath and returns the
// menu it opened.
func openWorktreeMenu(t *testing.T, h *testHarness, fullPath string) []string {
	t.Helper()
	if err := h.ui.RightClick(fullPath); err != nil {
		t.Fatalf("right-click worktree row %q: %v\ntexts=%q", fullPath, err, h.ui.Texts())
	}
	return h.ui.Menu()
}

// storeRepoCount counts the store entries whose path is exactly path.
func storeRepoCount(h *testHarness, path string) int {
	n := 0
	for _, r := range h.store.Repos() {
		if r.Path == path {
			n++
		}
	}
	return n
}

// A repository with no linked checkout has no Worktrees section at all:
// neither the header nor a single row shows.
func TestWorktreeSidebarHiddenWithoutLinkedWorktrees(t *testing.T) {
	repo := newGitRepo(t, "wt-no-section")
	repo.CommitFile("base.txt", "base\n", "initial commit")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if _, ok := sidebarSectionEntry(h, "Worktrees"); ok {
		t.Fatal("Worktrees section present with only the main checkout")
	}
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("worktree rows present with only the main checkout: %q", got)
	}
	if _, ok := h.ui.Find("Worktrees"); ok {
		t.Fatalf("Worktrees header visible with only the main checkout; texts=%q", h.ui.Texts())
	}
}

// With one linked checkout the Worktrees section shows after Stashes, its
// count is the number of checkouts including the main one, the rows list the
// main checkout first, the current checkout carries the current-row mark,
// and the branch names show beside the directory names. A detached checkout
// displays detached instead of a branch name.
func TestWorktreeSidebarListsWorktrees(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-list", "linked", "topic")
	detachedDir := filepath.Join(t.TempDir(), "spot")
	addDetachedWorktree(t, repo, detachedDir)
	detached := realPath(t, detachedDir)

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	section, ok := sidebarSectionEntry(h, "Worktrees")
	if !ok {
		t.Fatal("Worktrees section missing with two linked checkouts")
	}
	if section.count != 3 {
		t.Fatalf("Worktrees count = %d, want 3 (main plus two linked)", section.count)
	}

	// The section stands after Stashes: the Stashes header comes first in
	// the row table, and no reference section follows Worktrees.
	rows := h.app.refsView.sidebarRows.rows
	stashIdx, wtIdx := -1, -1
	for i, entry := range rows {
		if entry.kind == sidebarRowSection && entry.title == "Stashes" {
			stashIdx = i
		}
		if entry.kind == sidebarRowSection && entry.title == "Worktrees" {
			wtIdx = i
		}
	}
	if stashIdx < 0 || wtIdx < 0 || wtIdx <= stashIdx {
		t.Fatalf("section order wrong: Stashes at %d, Worktrees at %d", stashIdx, wtIdx)
	}

	main := realPath(t, repo.Path())
	wantKeys := []string{main, linked, detached}
	if got := worktreeRowKeys(h); len(got) != len(wantKeys) {
		t.Fatalf("worktree rows = %q, want %q", got, wantKeys)
	} else {
		for i, want := range wantKeys {
			if got[i] != want {
				t.Fatalf("worktree row %d = %q, want %q (rows %q)", i, got[i], want, got)
			}
		}
	}

	// The current checkout — the main one here — reports selected exactly
	// as the current branch row does, and the linked rows do not.
	if info := sidebarAccessInfo(t, h, main); !info.Selected {
		t.Fatal("the current checkout row does not report selected")
	}
	if info := sidebarAccessInfo(t, h, linked); info.Selected {
		t.Fatal("a linked checkout row reports selected although it is not current")
	}

	// The rows show the directory names, the branch names in the dimmed
	// trailing text, and detached for the detached checkout.
	for _, name := range []string{"wt-list", "linked", "spot", "topic", "main", "detached"} {
		if _, ok := h.ui.Find(name); !ok {
			t.Fatalf("%q missing from the sidebar; texts=%q", name, h.ui.Texts())
		}
	}
}

// Collapsing the Worktrees section remembers the choice in the repository's
// settings: the rows hide, and reopening the repository — after opening
// another one — reads the section back collapsed.
func TestWorktreeSidebarCollapsePersists(t *testing.T) {
	repo, _ := worktreeFixture(t, "wt-collapse", "linked", "topic")
	other := newGitRepo(t, "wt-collapse-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	saved := h.openRepo(repo.StoreRepo())
	h.drain()

	scrollSidebarRowIntoView(t, h, "sec-Worktrees")
	mustClick(t, h, "Worktrees")
	h.ui.Frame()
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("worktree rows still listed after collapsing: %q", got)
	}
	meta, ok := h.store.Get(saved.ID)
	if !ok {
		t.Fatalf("repository %q missing from the store", saved.ID)
	}
	if expanded := meta.Local.SidebarSections.Worktrees; expanded == nil || *expanded {
		t.Fatalf("SidebarSections.Worktrees = %v, want a saved collapsed state", expanded)
	}

	// Opening another repository and coming back reloads the section
	// collapsed: the rows stay hidden while the other sections read their
	// own state.
	h.openRepo(other.StoreRepo())
	h.drain()
	h.openRepo(meta)
	h.drain()
	if _, ok := sidebarSectionEntry(h, "Worktrees"); !ok {
		t.Fatal("Worktrees section missing after reopening the repository")
	}
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("worktree rows visible after reopening although the section is collapsed: %q", got)
	}

	// Expanding again lists the rows and remembers the expanded state.
	scrollSidebarRowIntoView(t, h, "sec-Worktrees")
	mustClick(t, h, "Worktrees")
	h.ui.Frame()
	if got := worktreeRowKeys(h); len(got) != 2 {
		t.Fatalf("worktree rows after expanding = %q, want 2 rows", got)
	}
	meta, ok = h.store.Get(saved.ID)
	if !ok {
		t.Fatalf("repository %q missing from the store", saved.ID)
	}
	if expanded := meta.Local.SidebarSections.Worktrees; expanded == nil || !*expanded {
		t.Fatalf("SidebarSections.Worktrees after expanding = %v, want saved expanded", expanded)
	}
}

// The sidebar's filter box narrows the Worktrees rows by their directory
// and branch names: non-matching rows drop out, the header count follows,
// and a filter matching nothing of the section shows the No matches
// placeholder where the section's rows stood.
func TestWorktreeSidebarFilter(t *testing.T) {
	repo, _ := worktreeFixture(t, "wt-filter", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// The branch name matches: the linked row stays, the main row goes.
	typeSidebarFilter(t, h, "topic")
	if got := worktreeRowKeys(h); len(got) != 1 {
		t.Fatalf("filtered by branch name: rows = %q, want exactly the linked row", got)
	}
	if count := sidebarSectionCount(t, h, "Worktrees"); count != 1 {
		t.Fatalf("Worktrees count under the branch filter = %d, want 1", count)
	}

	// The directory name matches case-insensitively.
	typeSidebarFilter(t, h, "LINKED")
	if got := worktreeRowKeys(h); len(got) != 1 {
		t.Fatalf("filtered by directory name: rows = %q, want exactly the linked row", got)
	}

	// The main checkout's directory name matches its own row.
	typeSidebarFilter(t, h, "wt-filter")
	if got := worktreeRowKeys(h); len(got) != 1 {
		t.Fatalf("filtered by the main directory name: rows = %q, want exactly the main row", got)
	}

	// Nothing of the section matches: No matches stands in it, exactly as it
	// does in the Branches section — the fixture's Remotes, Tags and Stashes
	// sections are empty, so theirs keep their empty-state placeholders.
	typeSidebarFilter(t, h, "zzz-no-such-worktree")
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("rows under a filter matching nothing: %q", got)
	}
	placeholders := sidebarPlaceholderTexts(h)
	noMatches := 0
	for _, text := range placeholders {
		if text == "No matches" {
			noMatches++
		}
	}
	if noMatches != 2 {
		t.Fatalf("%d No matches placeholders, want 2 (Branches and Worktrees); all placeholders %q", noMatches, placeholders)
	}
	// The Worktrees placeholder stands after the Stashes section, where the
	// section's rows would be: it is the last placeholder of the table.
	if placeholders[len(placeholders)-1] != "No matches" {
		t.Fatalf("the last placeholder = %q, want the Worktrees section's No matches; all placeholders %q",
			placeholders[len(placeholders)-1], placeholders)
	}

	// Clearing the box brings every row back.
	typeSidebarFilter(t, h, "")
	if got := worktreeRowKeys(h); len(got) != 2 {
		t.Fatalf("rows after clearing the filter = %q, want 2 rows", got)
	}
	if count := sidebarSectionCount(t, h, "Worktrees"); count != 2 {
		t.Fatalf("Worktrees count after clearing = %d, want 2", count)
	}
}

// A worktree added or removed outside the app shows or loses its row after
// the next refresh: the row table follows the worktree list the snapshot
// reads, never serving rows of the list as it was.
func TestWorktreeSidebarRowsFollowExternalChanges(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-follow", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if got := worktreeRowKeys(h); len(got) != 2 {
		t.Fatalf("rows before the external change = %q, want 2 rows", got)
	}

	// Adding a checkout externally and refreshing grows the section.
	extraDir := filepath.Join(t.TempDir(), "extra")
	addWorktree(t, repo, extraDir, "extra-branch")
	extra := realPath(t, extraDir)
	h.app.session.Reload()
	h.drain()
	got := worktreeRowKeys(h)
	if len(got) != 3 {
		t.Fatalf("rows after externally adding a worktree = %q, want 3 rows", got)
	}
	found := false
	for _, key := range got {
		if key == extra {
			found = true
		}
	}
	if !found {
		t.Fatalf("externally added worktree %s missing from rows %q", extra, got)
	}

	// Removing it externally and refreshing shrinks the section back.
	repo.Git("worktree", "remove", "--", extraDir)
	h.app.session.Reload()
	h.drain()
	got = worktreeRowKeys(h)
	if len(got) != 2 {
		t.Fatalf("rows after externally removing the worktree = %q, want 2 rows", got)
	}
	for _, key := range got {
		if key == extra {
			t.Fatalf("externally removed worktree still listed in rows %q", got)
		}
	}

	// Removing the last linked checkout drops the whole section.
	repo.Git("worktree", "remove", "--", linked)
	h.app.session.Reload()
	h.drain()
	if _, ok := sidebarSectionEntry(h, "Worktrees"); ok {
		t.Fatal("Worktrees section survived the removal of the last linked checkout")
	}
}

// The cached row table rebuilds when the worktree list of the snapshot
// changes even while every other input stays exactly as it was: rows built
// against the old list are never served again.
func TestWorktreeSidebarRowCacheTracksWorktrees(t *testing.T) {
	repo, _ := worktreeFixture(t, "wt-cache", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	before := h.app.refsView.sidebarRows.rows
	if len(before) == 0 {
		t.Fatal("row table empty before the experiment")
	}

	// Unchanged inputs answer with the cached rows: the very slice the
	// table was built with comes back.
	h.ui.Frame()
	if rows := h.app.refsView.sidebarRows.rows; !sliceid.Same(before, rows) {
		t.Fatal("an unchanged frame rebuilt the row table")
	}

	// A snapshot whose worktree list alone changed — the shape of a refresh
	// that learned of a linked checkout coming or going — rebuilds the
	// table instead of serving rows of the list as it was.
	snap := h.app.session.Snapshot()
	if len(snap.Worktrees) != 2 {
		t.Fatalf("fixture: snapshot holds %d worktrees, want 2", len(snap.Worktrees))
	}
	trimmed := snap
	trimmed.Worktrees = snap.Worktrees[:1]
	h.app.session.SetSnapshotForTest(trimmed)
	h.ui.Frame()
	rows := h.app.refsView.sidebarRows.rows
	if sliceid.Same(before, rows) {
		t.Fatal("the row table did not rebuild when the worktree list changed")
	}
	if _, ok := sidebarSectionEntry(h, "Worktrees"); ok {
		t.Fatal("Worktrees section present although the snapshot lists the main checkout alone")
	}
}

// Open on a linked checkout resolves its real path, saves it into the
// repository list as a local repository, and opens it: the current
// repository becomes the linked checkout.
func TestWorktreeOpenLinkedWorktree(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-open", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	menu := openWorktreeMenu(t, h, linked)
	want := []string{"Open", "Copy Path", "-", "Remove Worktree…"}
	if len(menu) != len(want) {
		t.Fatalf("worktree menu %q, want exactly %q", menu, want)
	}
	for i, w := range want {
		if menu[i] != w {
			t.Fatalf("worktree menu item %d = %q, want %q; menu %q", i, menu[i], w, menu)
		}
	}
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()

	if got := h.app.session.Meta().Path; got != linked {
		t.Fatalf("active repository path = %q, want the resolved linked checkout %q", got, linked)
	}
	if got := h.app.session.Meta().Kind; got != store.Local {
		t.Fatalf("active repository kind = %q, want local", got)
	}
	if storeRepoCount(h, linked) != 1 {
		t.Fatalf("store entries at %q = %d, want exactly 1; repos %v", linked, storeRepoCount(h, linked), h.store.Repos())
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened worktree failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.Branch; got != "topic" {
		t.Fatalf("opened repository branch = %q, want topic", got)
	}
}

// Double-clicking a linked checkout's row opens it exactly as choosing Open
// in its menu does.
func TestWorktreeOpenOnDoubleClick(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-open-double", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	doubleClick(t, h.ui, linked)
	h.drain()
	if got := h.app.session.Meta().Path; got != linked {
		t.Fatalf("active repository after double-clicking the row = %q, want %q", got, linked)
	}
}

// Opening the main checkout from inside a linked one reuses the repository
// list entry the main checkout already has: the entry keeps its identity
// and the name the user gave it, and no second entry appears. The entry is
// seeded at the checkout's canonical path, the form the application's own
// Add Local Repository flow saves — opening resolves to exactly that form.
func TestWorktreeOpenMainReusesEntry(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-open-reuse", "linked", "topic")
	mainPath := realPath(t, repo.Path())

	h := newTestApp(t)
	savedMain := h.openRepo(store.Repo{Kind: store.Local, Path: mainPath, Name: "wt-open-reuse"})
	h.drain()
	if err := h.store.Rename(savedMain.ID, "my main checkout"); err != nil {
		t.Fatalf("rename the main entry: %v", err)
	}

	// Open the linked checkout, then open the main checkout back from its
	// row: the entry the list already holds answers, unchanged.
	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on the linked row: %v; menu=%q", err, menu)
	}
	h.drain()
	if got := h.app.session.Meta().Path; got != linked {
		t.Fatalf("active repository = %q, want the linked checkout %q", got, linked)
	}

	menu = openWorktreeMenu(t, h, mainPath)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on the main row: %v; menu=%q", err, menu)
	}
	h.drain()

	meta := h.app.session.Meta()
	if meta.Path != mainPath {
		t.Fatalf("active repository path = %q, want the main checkout %q", meta.Path, mainPath)
	}
	if meta.ID != savedMain.ID {
		t.Fatalf("opened entry ID = %q, want the reused entry %q", meta.ID, savedMain.ID)
	}
	if meta.Name != "my main checkout" {
		t.Fatalf("opened entry name = %q, want the user-given name kept", meta.Name)
	}
	if storeRepoCount(h, mainPath) != 1 {
		t.Fatalf("store entries at the main checkout = %d, want exactly 1", storeRepoCount(h, mainPath))
	}
}

// Opening a checkout whose directory was deleted outside the app fails its
// resolution: a toast explains which checkout cannot open, and the
// repository list gains nothing.
func TestWorktreeOpenMissingDirectoryShowsToast(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-open-missing", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	before := len(h.store.Repos())
	originalPath := h.app.session.Meta().Path

	if err := os.RemoveAll(linked); err != nil {
		t.Fatalf("delete the linked checkout directory: %v", err)
	}
	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on the missing checkout: %v; menu=%q", err, menu)
	}
	h.drain()

	if !h.ui.HasText("Cannot open worktree linked") {
		t.Fatalf("toast explaining the failed resolution missing; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != before {
		t.Fatalf("the repository list changed from %d to %d entries although the open failed", before, len(h.store.Repos()))
	}
	if got := h.app.session.Meta().Path; got != originalPath {
		t.Fatalf("active repository = %q, want the session untouched at %q", got, originalPath)
	}
}

// An open whose answer arrives after the user switched to another
// repository is dropped: the other repository stays current, the list gains
// nothing, and no toast appears.
func TestWorktreeOpenResultDroppedOnRepoSwitch(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-open-switch", "linked", "topic")
	other := newGitRepo(t, "wt-open-switch-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	before := len(h.store.Repos())

	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	// The resolution completes in the background and posts its answer, but
	// the answer is not delivered yet: the user switches repositories in
	// exactly this moment.
	h.queue.waitPosted(t)
	otherSaved := h.openRepo(other.StoreRepo())
	h.drain()

	if got := h.app.session.Meta().ID; got != otherSaved.ID {
		t.Fatalf("active repository = %q, want the one the user switched to %q", got, otherSaved.ID)
	}
	if len(h.store.Repos()) != before+1 {
		t.Fatalf("store entries = %d, want %d (only the repository the user switched to was added)",
			len(h.store.Repos()), before+1)
	}
	if storeRepoCount(h, linked) != 0 {
		t.Fatal("the dropped open still added the linked checkout to the repository list")
	}
	if h.ui.HasText("Cannot open worktree") {
		t.Fatalf("a toast of the dropped open appeared; texts=%q", h.ui.Texts())
	}
}

// Open and Remove Worktree… disable while a repository write runs, and Open
// disables on the current checkout's row in every state. Copy Path stays
// available through all of it.
func TestWorktreeMenuDisabledStates(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-menu-disabled", "linked", "topic")
	mainPath := realPath(t, repo.Path())

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// The current checkout's row: Open disabled, Remove Worktree… disabled.
	if err := h.ui.RightClick(mainPath); err != nil {
		t.Fatalf("right-click the current checkout row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Open"); err == nil {
		t.Fatal("Open is enabled on the current checkout row")
	}
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err == nil {
		t.Fatal("Remove Worktree… is enabled on the current checkout row")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// While a write is in flight both items disable on the linked row too,
	// and Copy Path keeps working.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the write worker is held")
	}
	if err := h.ui.RightClick(linked); err != nil {
		t.Fatalf("right-click the linked row while busy: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Open"); err == nil {
		t.Fatal("Open is enabled while a write runs")
	}
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err == nil {
		t.Fatal("Remove Worktree… is enabled while a write runs")
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("Copy Path unavailable while busy: %v", err)
	}
	if got := h.ui.Clipboard(); got != linked {
		t.Fatalf("clipboard while busy = %q, want %q", got, linked)
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
}

// Copy Path puts the checkout's full path on the clipboard.
func TestWorktreeCopyPath(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-copy", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	h.ui.SetClipboard("")
	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path: %v; menu=%q", err, menu)
	}
	if got := h.ui.Clipboard(); got != linked {
		t.Fatalf("clipboard = %q, want exactly %q", got, linked)
	}
}

// Confirming Remove Worktree on a clean linked checkout deletes it: the
// directory is gone, git forgets the checkout, and its row leaves the
// sidebar. The branch it had checked out survives.
func TestWorktreeRemoveClean(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-remove-clean", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText(linked) {
		t.Fatalf("dialog does not name the directory it deletes; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("topic") {
		t.Fatalf("dialog does not say the branch survives; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also delete uncommitted changes and untracked files"); !ok {
		t.Fatalf("force checkbox missing; texts=%q", h.ui.Texts())
	} else if info.Checked {
		t.Fatal("force checkbox is checked by default")
	}

	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("removing the clean checkout failed: %v", err)
	}
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("linked checkout directory still exists: %v", err)
	}
	if out := repo.Git("worktree", "list", "--porcelain"); strings.Contains(out, linked) {
		t.Fatalf("git still lists the removed checkout:\n%s", out)
	}
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("worktree rows after the removal = %q, want none — the section is gone", got)
	}
	if _, ok := sidebarSectionEntry(h, "Worktrees"); ok {
		t.Fatal("Worktrees section still present although only the main checkout is left")
	}
	if !branchExists(t, repo, "topic") {
		t.Fatal("the branch of the removed checkout was deleted")
	}
	// Leaving the force checkbox unticked runs git worktree remove without --force.
	var removeCmd *git.CommandRecord
	for _, e := range activityEntries(h) {
		if !strings.Contains(e.Label, "Remove worktree") {
			continue
		}
		cmds := entryCommands(t, e)
		for i := range cmds {
			if len(cmds[i].Args) >= 2 && cmds[i].Args[0] == "worktree" && cmds[i].Args[1] == "remove" {
				removeCmd = &cmds[i]
			}
		}
	}
	if removeCmd == nil {
		t.Fatal("expected a logged git worktree remove command")
	}
	if slices.Contains(removeCmd.Args, "--force") || slices.Contains(removeCmd.Args, "-f") {
		t.Fatalf("git worktree remove carried force although the checkbox stayed unticked: %q", removeCmd.Args)
	}
}

// A checkout holding uncommitted changes refuses removal without the
// checkbox: git's own error surfaces and nothing is deleted. Ticking the
// checkbox carries the force the removal needs, deleting the changes with
// the checkout.
func TestWorktreeRemoveDirtyRequiresForce(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-remove-dirty", "linked", "topic")
	if err := os.WriteFile(filepath.Join(linked, "dirty.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatalf("write the dirty file: %v", err)
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Without the checkbox git refuses: the directory and the dirty file
	// stay, and the error surfaces as a write error.
	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("removing a dirty checkout without the checkbox succeeded, want git's refusal")
	}
	if _, err := os.Stat(filepath.Join(linked, "dirty.txt")); err != nil {
		t.Fatalf("the dirty file is gone although git refused: %v", err)
	}
	if out := repo.Git("worktree", "list", "--porcelain"); !strings.Contains(out, linked) {
		t.Fatalf("git no longer lists the checkout although the removal was refused:\n%s", out)
	}
	h.app.session.ClearActionErr()

	// With the checkbox ticked the removal carries force and deletes the
	// checkout, changes and all.
	menu = openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree… again: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	mustClick(t, h, "Also delete uncommitted changes and untracked files")
	h.ui.Frame()
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("forced removal of the dirty checkout failed: %v", err)
	}
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("linked checkout directory still exists after the forced removal: %v", err)
	}
}

// A checkout removed outside the app while its confirmation dialog waits is
// never touched: confirming re-reads the worktree list, the guard refuses
// because the path is gone from it, and git worktree remove never runs.
func TestWorktreeRemoveGuardRejectsExternallyRemoved(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-remove-guard", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
	}

	// The checkout disappears outside the app while the dialog is open.
	repo.Git("worktree", "remove", "--", linked)
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("the removal of an externally removed checkout succeeded, want the guard's refusal")
	}
	var removeEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Remove worktree") {
			removeEntry = e
		}
	}
	if removeEntry == nil {
		t.Fatalf("no Remove worktree entry among %d activity entries", len(activityEntries(h)))
	}
	commands := entryCommands(t, removeEntry)
	ranRemove, ranList := false, false
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "worktree" {
			switch cmd.Args[1] {
			case "remove":
				ranRemove = true
			case "list":
				ranList = true
			}
		}
	}
	if ranRemove {
		t.Fatalf("git worktree remove ran although the guard must refuse first; commands %v", commands)
	}
	if !ranList {
		t.Fatalf("the guard never re-read the worktree list; commands %v", commands)
	}
}

// Switching repositories while the removal confirmation is open closes the
// dialog: nothing of the previous repository's draft survives the switch.
func TestWorktreeRemoveDialogClosesOnRepoSwitch(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-remove-switch", "linked", "topic")
	other := newGitRepo(t, "wt-remove-switch-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
	}

	h.openRepo(other.StoreRepo())
	h.drain()
	if hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog stayed open across the repository switch; texts=%q", h.ui.Texts())
	}
	if _, err := os.Stat(linked); err != nil {
		t.Fatalf("the linked checkout was touched by the closed dialog: %v", err)
	}
}

// Directory names with spaces and non-ASCII characters list, open, copy and
// remove exactly as plain ones do: the paths move through the interface
// byte-exact.
func TestWorktreePathsWithSpacesAndUnicode(t *testing.T) {
	repo := newGitRepo(t, "wt-unicode")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	dir := filepath.Join(t.TempDir(), "línked wørk")
	addWorktree(t, repo, dir, "töpïc")
	linked := realPath(t, dir)

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if got := worktreeRowKeys(h); len(got) != 2 || got[1] != linked {
		t.Fatalf("rows = %q, want the unicode checkout at row 1 as %q", got, linked)
	}
	if _, ok := h.ui.Find("línked wørk"); !ok {
		t.Fatalf("unicode directory name missing; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("töpïc"); !ok {
		t.Fatalf("unicode branch name missing; texts=%q", h.ui.Texts())
	}

	// Copy Path carries the exact path.
	h.ui.SetClipboard("")
	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path: %v; menu=%q", err, menu)
	}
	if got := h.ui.Clipboard(); got != linked {
		t.Fatalf("clipboard = %q, want exactly %q", got, linked)
	}

	// Open resolves and opens it.
	menu = openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()
	if got := h.app.session.Meta().Path; got != linked {
		t.Fatalf("active repository = %q, want %q", got, linked)
	}

	// Remove deletes it from inside itself: opening the main checkout back
	// first, since the current checkout cannot be removed.
	mainPath := realPath(t, repo.Path())
	menu = openWorktreeMenu(t, h, mainPath)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on the main row: %v; menu=%q", err, menu)
	}
	h.drain()
	menu = openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("removing the unicode checkout failed: %v", err)
	}
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("unicode checkout directory still exists: %v", err)
	}
}

// Mounting the Worktrees services from refsSidebar keeps an open removal
// confirmation alive and clickable when the sidebar scrolls away from the
// section or collapses it, and Copy Path writes to the clipboard even from
// rows scrolled down past the first viewport.
func TestWorktreeRemoveDialogSurvivesScrollAndCollapse(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-dialog-mount", "linked", "topic")
	for i := 0; i < 40; i++ {
		repo.CreateBranch(fmt.Sprintf("br-%02d", i))
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Scroll down to the Worktrees row and verify Copy Path writes the full path.
	scrollSidebarRowIntoView(t, h, "wt-"+linked)
	h.ui.SetClipboard("")
	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path from scrolled row: %v; menu=%q", err, menu)
	}
	if got := h.ui.Clipboard(); got != linked {
		t.Fatalf("clipboard after scrolled Copy Path = %q, want %q", got, linked)
	}

	// Open the removal dialog, then scroll the sidebar all the way to the top
	// so no worktree row is built by the virtual list.
	menu = openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
	}

	h.app.refsView.sidebarList.ScrollIntoView(0)
	h.ui.Frame()
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog vanished after scrolling the sidebar away; texts=%q", h.ui.Texts())
	}

	// Collapsing the Worktrees section drops every worktree row from the row
	// table; the confirmation dialog must stay mounted and confirmable.
	worktreeUI(h.app).collapsed = true
	h.ui.Frame()
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("worktree rows still in row table after collapsing: %q", got)
	}
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog vanished after collapsing Worktrees; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("confirming dialog after scroll and collapse failed: %v", err)
	}
	if _, err := os.Stat(linked); !os.IsNotExist(err) {
		t.Fatalf("linked checkout directory still exists after confirming: %v", err)
	}
}

// When the main worktree is a bare repository (git clone --bare plus
// worktree add) and a linked checkout is opened, the bare row shows its
// directory name without a branch or "detached", disables Open and
// double-click, disables Remove Worktree…, and still allows Copy Path.
func TestWorktreeSidebarBareMainWorktree(t *testing.T) {
	src := newGitRepo(t, "wt-bare-src")
	src.CommitFile("base.txt", "base\n", "initial commit")

	root := t.TempDir()
	bareDir := filepath.Join(root, "origin.git")
	runGitCommand(t, root, "clone", "--bare", src.Path(), bareDir)
	barePath := realPath(t, bareDir)

	linkedDir := filepath.Join(root, "linked")
	runGitCommand(t, bareDir, "worktree", "add", "--", linkedDir, "main")
	linkedPath := realPath(t, linkedDir)

	h := newTestApp(t)
	h.openRepo(store.Repo{Kind: store.Local, Path: linkedPath, Name: "linked"})
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading linked checkout of a bare repo failed: %v", err)
	}

	snap := h.app.session.Snapshot()
	if len(snap.Worktrees) != 2 {
		t.Fatalf("snapshot worktrees = %+v, want 2 (bare main + linked)", snap.Worktrees)
	}
	if snap.Worktrees[0].Path != barePath || snap.Worktrees[0].Head != "" || snap.Worktrees[0].Branch != "" {
		t.Fatalf("bare main worktree = %+v, want path=%q with empty Head and Branch", snap.Worktrees[0], barePath)
	}
	if !snap.Worktrees[1].Current || snap.Worktrees[1].Path != linkedPath {
		t.Fatalf("linked worktree = %+v, want Current=true at %q", snap.Worktrees[1], linkedPath)
	}

	if _, ok := h.ui.Find("origin.git"); !ok {
		t.Fatalf("bare repository directory name missing from sidebar; texts=%q", h.ui.Texts())
	}
	if hasExactText(h.ui, "detached") {
		t.Fatalf("bare repository row must not display detached; texts=%q", h.ui.Texts())
	}

	// Double-clicking the bare row does nothing (no toast, stays on linked).
	beforeRepos := len(h.store.Repos())
	doubleClick(t, h.ui, barePath)
	h.drain()
	if got := h.app.session.Meta().Path; got != linkedPath {
		t.Fatalf("active repository after double-clicking bare row = %q, want %q", got, linkedPath)
	}
	if h.ui.HasText("Cannot open worktree") {
		t.Fatalf("double-clicking bare row attempted to open it; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != beforeRepos {
		t.Fatalf("store entries changed from %d to %d after double-clicking bare row", beforeRepos, len(h.store.Repos()))
	}

	// Context menu on the bare row: Open disabled, Remove Worktree… disabled, Copy Path works.
	h.ui.SetClipboard("")
	openWorktreeMenu(t, h, barePath)
	if err := h.ui.ChooseMenuItem("Open"); err == nil {
		t.Fatal("Open is enabled on the bare main worktree row")
	}
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err == nil {
		t.Fatal("Remove Worktree… is enabled on the bare main worktree row")
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("Copy Path on bare row failed: %v", err)
	}
	if got := h.ui.Clipboard(); got != barePath {
		t.Fatalf("clipboard after Copy Path on bare row = %q, want %q", got, barePath)
	}
}

// Removing a locked linked worktree is refused by git both with and without
// force: the write error surfaces without crashing and the directory and git
// registration remain intact.
func TestWorktreeRemoveLockedRefused(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-remove-locked", "linked", "topic")
	repo.Git("worktree", "lock", "--", linked)

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	for _, withForce := range []bool{false, true} {
		menu := openWorktreeMenu(t, h, linked)
		if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
			t.Fatalf("force=%v choose Remove Worktree…: %v; menu=%q", withForce, err, menu)
		}
		h.ui.Frame()
		if withForce {
			mustClick(t, h, "Also delete uncommitted changes and untracked files")
			h.ui.Frame()
		}
		mustClick(t, h, "Confirm Remove Worktree")
		h.drain()

		err := h.app.session.ActionErr()
		if err == nil {
			t.Fatalf("force=%v removing locked worktree succeeded, want git refusal", withForce)
		}
		if !h.ui.HasText(err.Error()) {
			t.Fatalf("force=%v write error %q not rendered in UI; texts=%q", withForce, err.Error(), h.ui.Texts())
		}
		if _, statErr := os.Stat(linked); statErr != nil {
			t.Fatalf("force=%v locked worktree directory missing after refusal: %v", withForce, statErr)
		}
		if out := repo.Git("worktree", "list", "--porcelain"); !strings.Contains(out, linked) {
			t.Fatalf("force=%v git no longer lists locked worktree:\n%s", withForce, out)
		}
		h.app.session.ClearActionErr()
		h.ui.Frame()
	}
}

// Removing a prunable worktree whose directory was deleted outside git
// never crashes: modern git cleans up the stale worktree registration
// (keeping the branch and dropping the row), while older git refuses and
// surfaces the write error through the normal banner.
func TestWorktreeRemovePrunableMissingDirectory(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-remove-missing", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := os.RemoveAll(linked); err != nil {
		t.Fatalf("delete linked worktree directory: %v", err)
	}
	if out := repo.Git("worktree", "list", "--porcelain"); !strings.Contains(out, linked) || !strings.Contains(out, "prunable") {
		t.Fatalf("expected prunable entry for %s:\n%s", linked, out)
	}

	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		if !h.ui.HasText(err.Error()) {
			t.Fatalf("write error %q not rendered in UI; texts=%q", err.Error(), h.ui.Texts())
		}
		if !branchExists(t, repo, "topic") {
			t.Fatal("the branch was deleted after git refused removing the prunable worktree")
		}
		return
	}
	if out := repo.Git("worktree", "list", "--porcelain"); strings.Contains(out, linked) {
		t.Fatalf("git still lists the prunable checkout after removal succeeded:\n%s", out)
	}
	if _, ok := sidebarSectionEntry(h, "Worktrees"); ok {
		t.Fatal("Worktrees section stayed after removing the only linked prunable checkout")
	}
	if !branchExists(t, repo, "topic") {
		t.Fatal("the branch of the removed prunable checkout was deleted")
	}
}

// When opened in a linked checkout, the main worktree row is not current:
// Open is enabled on the main row while Remove Worktree… stays disabled,
// and the current linked row disables both Open and Remove Worktree….
func TestWorktreeMenuFromLinkedCheckout(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-menu-linked", "linked", "topic")
	mainPath := realPath(t, repo.Path())

	h := newTestApp(t)
	h.openRepo(store.Repo{Kind: store.Local, Path: linked, Name: "linked"})
	h.drain()

	// Current linked checkout: Open and Remove Worktree… both disabled.
	openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Open"); err == nil {
		t.Fatal("Open is enabled on the current linked checkout row")
	}
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err == nil {
		t.Fatal("Remove Worktree… is enabled on the current linked checkout row")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Main worktree (not current): Remove Worktree… disabled, Open enabled.
	openWorktreeMenu(t, h, mainPath)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err == nil {
		t.Fatal("Remove Worktree… is enabled on the non-current main worktree row")
	}
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("Open on the non-current main worktree row failed: %v", err)
	}
	h.drain()
	if got := h.app.session.Meta().Path; got != mainPath {
		t.Fatalf("active repository after opening main row = %q, want %q", got, mainPath)
	}
}

// ops.RemoveWorktreeWithGuard refuses the main worktree (even when not current),
// refuses the current worktree (even when not main), and refuses when
// reading the worktree list fails — never invoking git worktree remove in
// any of those cases.
func TestWorktreeRemoveGuardRefusesMainCurrentAndReadError(t *testing.T) {
	repo, linked := worktreeFixture(t, "wt-guard-checks", "linked", "topic")
	mainPath := realPath(t, repo.Path())

	assertNoRemove := func(t *testing.T, label string, log *git.CommandLog, wantList bool) {
		t.Helper()
		requireCommandLogComplete(t, log)
		cmds, _ := log.Snapshot()
		ranList, ranRemove := false, false
		for _, cmd := range cmds {
			if len(cmd.Args) >= 2 && cmd.Args[0] == "worktree" {
				switch cmd.Args[1] {
				case "list":
					ranList = true
				case "remove":
					ranRemove = true
				}
			}
		}
		if ranRemove {
			t.Fatalf("%s: git worktree remove ran although guard must refuse; commands=%v", label, cmds)
		}
		if wantList && !ranList {
			t.Fatalf("%s: guard did not re-read worktree list; commands=%v", label, cmds)
		}
	}

	// From the linked checkout: list[0] is mainPath (Current=false), list[1] is linked (Current=true).
	logMain := git.NewCommandLog()
	linkedRepoMain := git.New(&git.LocalExecutor{Dir: linked}).WithCommandLog(logMain)
	if err := ops.RemoveWorktreeWithGuard(linkedRepoMain, mainPath, true); err == nil || !strings.Contains(err.Error(), "main worktree") {
		t.Fatalf("guard on main worktree err = %v, want main worktree refusal", err)
	}
	assertNoRemove(t, "main worktree", logMain, true)
	if _, err := os.Stat(mainPath); err != nil {
		t.Fatalf("main worktree touched after guard refusal: %v", err)
	}

	logCurrent := git.NewCommandLog()
	linkedRepoCur := git.New(&git.LocalExecutor{Dir: linked}).WithCommandLog(logCurrent)
	if err := ops.RemoveWorktreeWithGuard(linkedRepoCur, linked, true); err == nil || !strings.Contains(err.Error(), "current worktree") {
		t.Fatalf("guard on current worktree err = %v, want current worktree refusal", err)
	}
	assertNoRemove(t, "current worktree", logCurrent, true)
	if _, err := os.Stat(linked); err != nil {
		t.Fatalf("current worktree touched after guard refusal: %v", err)
	}

	// Read error: non-git directory causes Worktrees() to fail before remove.
	logErr := git.NewCommandLog()
	notRepo := git.New(&git.LocalExecutor{Dir: t.TempDir()}).WithCommandLog(logErr)
	if err := ops.RemoveWorktreeWithGuard(notRepo, linked, true); err == nil {
		t.Fatal("guard succeeded although reading worktree list failed")
	}
	assertNoRemove(t, "read error", logErr, false)
	if _, err := os.Stat(linked); err != nil {
		t.Fatalf("linked worktree touched after read error: %v", err)
	}
}

// The removal confirmation omits the branch line for a detached worktree,
// ignores Enter (destructive action), disables Confirm while a write is
// running, and deletes nothing when Cancel or Escape closes it.
func TestWorktreeRemoveDialogCancelEscapeReturnAndBusy(t *testing.T) {
	repo := newGitRepo(t, "wt-dialog-safety")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	detachedDir := filepath.Join(t.TempDir(), "spot")
	addDetachedWorktree(t, repo, detachedDir)
	detached := realPath(t, detachedDir)

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openDialog := func() {
		t.Helper()
		menu := openWorktreeMenu(t, h, detached)
		if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
			t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
		}
		h.ui.Frame()
		if !hasExactText(h.ui, "Remove Worktree") {
			t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
		}
	}

	assertNoRemoveAction := func(step string) {
		t.Helper()
		for _, e := range activityEntries(h) {
			if strings.Contains(e.Label, "Remove worktree") {
				t.Fatalf("%s: unexpected Remove worktree activity entry %q", step, e.Label)
			}
		}
		if _, err := os.Stat(detached); err != nil {
			t.Fatalf("%s: detached worktree missing: %v", step, err)
		}
	}

	openDialog()
	if h.ui.HasText("will not be deleted") {
		t.Fatalf("detached worktree dialog mentioned a branch; texts=%q", h.ui.Texts())
	}

	// Enter with the focus in the body's force checkbox must not trigger the
	// destructive confirmation nor close the dialog: the key is the toggle,
	// never the confirm the destructive frame registers no shortcut for.
	// The dialog opens with the focus on cancel — where Enter is the cancel
	// click dialog_focus_test.go pins — so the click on the box moves it
	// there first, ticking the answer on; Enter toggles it back off.
	if err := h.ui.Click("Also delete uncommitted changes and untracked files"); err != nil {
		t.Fatalf("click the force checkbox: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also delete uncommitted changes and untracked files"); !ok || !box.Focused || !box.Checked {
		t.Fatalf("force checkbox after its click = %+v found=%v, want focused and checked", box, ok)
	}
	h.ui.Key(0, ui.KeyEnter)
	h.drain()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("Enter closed or submitted the destructive remove dialog; texts=%q", h.ui.Texts())
	}
	assertNoRemoveAction("after Enter")
	if worktreeUI(h.app).remForce {
		// Enter's toggle off is what the box means now: the removal must
		// never carry the force the ticked box stood for.
		t.Fatal("the force answer stayed ticked although Enter toggles the focused box")
	}

	// While a write runs, the Confirm button is disabled.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Remove Worktree"); !ok || !btn.Disabled {
		t.Fatalf("Confirm Remove Worktree button while busy: ok=%v disabled=%v", ok, btn.Disabled)
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Remove Worktree"); !ok || btn.Disabled {
		t.Fatalf("Confirm Remove Worktree button after idle: ok=%v disabled=%v", ok, btn.Disabled)
	}

	// Cancel closes the dialog without deleting anything.
	mustClick(t, h, "Cancel")
	h.drain()
	if hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog stayed open after Cancel; texts=%q", h.ui.Texts())
	}
	assertNoRemoveAction("after Cancel")

	// Escape dismisses the dialog without deleting anything.
	openDialog()
	h.ui.Key(0, ui.KeyEscape)
	h.drain()
	if hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog stayed open after Escape; texts=%q", h.ui.Texts())
	}
	assertNoRemoveAction("after Escape")
}
