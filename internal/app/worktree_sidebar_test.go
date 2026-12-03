package app

// Tests of the sidebar's Worktrees section: the section appears only while
// the repository has linked checkouts, its rows open, copy and remove
// worktrees, and the remove confirmation re-reads the worktree list before
// deleting. The fixtures build their linked worktrees inside the tests' own
// temporary directories through the git layer or plain git commands; nothing
// outside the temporary directories is touched.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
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

// sidebarRowKeysByPrefix lists the keys of the row table starting with
// prefix, in display order.
func sidebarRowKeysByPrefix(h *testHarness, prefix string) []string {
	var out []string
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if strings.HasPrefix(entry.key, prefix) {
			out = append(out, entry.key)
		}
	}
	return out
}

// rowsBacking reports whether a and b are the same row table backing array:
// the row cache answered a frame with its cached rows instead of rebuilding.
func rowsBacking[T any](a, b []T) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == 0 && len(b) == 0
	}
	return &a[0] == &b[0]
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
	if rows := h.app.refsView.sidebarRows.rows; !rowsBacking(before, rows) {
		t.Fatal("an unchanged frame rebuilt the row table")
	}

	// A snapshot whose worktree list alone changed — the shape of a refresh
	// that learned of a linked checkout coming or going — rebuilds the
	// table instead of serving rows of the list as it was.
	snap := h.app.session.Snapshot()
	if len(snap.Worktrees) != 2 {
		t.Fatalf("fixture: snapshot holds %d worktrees, want 2", len(snap.Worktrees))
	}
	h.app.session.snapshot.Worktrees = snap.Worktrees[:1]
	h.ui.Frame()
	rows := h.app.refsView.sidebarRows.rows
	if rowsBacking(before, rows) {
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
	h.app.session.do("holding write", func(r *git.Repo) error { return nil })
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
		t.Fatalf("choose Remove Worksheet… again: %v; menu=%q", err, menu)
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
	var removeEntry *activityEntry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.label, "Remove worktree") {
			removeEntry = e
		}
	}
	if removeEntry == nil {
		t.Fatalf("no Remove worktree entry among %d activity entries", len(activityEntries(h)))
	}
	commands, _ := removeEntry.commands()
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
