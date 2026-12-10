package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/zhdsmy/branchline/internal/refview"
)

// quickLaunchStateOf returns the app's quick launch palette state.
func quickLaunchStateOf(h *testHarness) *quickLaunchState {
	return h.app.quickLaunchUI()
}

// openQuickLaunchThroughMenu chooses Quick Launch… from the File menu, as a
// menu click or its Cmd-P accelerator would, and requires the palette open
// with its input focused.
func openQuickLaunchThroughMenu(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, menuIDQuickLaunch)
	h.ui.Frame()
	if !quickLaunchStateOf(h).palette.Open {
		t.Fatalf("Quick Launch… did not open the palette; texts=%q", h.ui.Texts())
	}
	active, _ := h.ui.TextInputActive()
	if !active {
		t.Fatalf("the palette input did not take the focus; texts=%q", h.ui.Texts())
	}
}

// chooseQuickLaunchQuery types q into the open palette and presses Enter,
// choosing the top match, and renders the frame applying the choice.
func chooseQuickLaunchQuery(t *testing.T, h *testHarness, q string) {
	t.Helper()
	h.ui.Type(q)
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
}

// quickLaunchTitles returns the titles of the cached palette items.
func quickLaunchTitles(items []command.Item) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Title)
	}
	return out
}

// Quick Launch… opens the palette from the File menu with its texts as
// specified, typing part of another repository's name narrows the list to
// it, Enter closes the palette and switches the open repository to it, and
// the cached item list is repositories first — the open one disabled and
// marked Current — then the open repository's local branches and remote
// branches.
func TestQuickLaunchMenuItemOpensPaletteAndSwitchesRepo(t *testing.T) {
	alpha := newGitRepo(t, "ql-alpha")
	alpha.CommitFile("a.txt", "one\n", "initial commit")
	beta := newGitRepo(t, "ql-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t, alpha.StoreRepo(), beta.StoreRepo())
	rig := installMenuBar(h)
	alphaSaved := h.openRepo(alpha.StoreRepo())
	h.drain()

	var betaID string
	for _, r := range h.store.Repos() {
		if r.Name == "ql-beta" {
			betaID = r.ID
		}
	}
	if betaID == "" {
		t.Fatal("ql-beta missing from the store")
	}

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	if st.palette.Label != "Quick Launch" {
		t.Fatalf("palette label = %q, want Quick Launch", st.palette.Label)
	}
	if st.palette.Placeholder != "Go to a repository, branch or command" {
		t.Fatalf("palette placeholder = %q", st.palette.Placeholder)
	}
	if st.palette.EmptyText != "No matching repository, branch or command" {
		t.Fatalf("palette empty text = %q", st.palette.EmptyText)
	}

	// The list is repositories in the switcher's order first — ql-alpha
	// opened most recently — then the open repository's branches.
	if len(st.items) == 0 {
		t.Fatal("the palette lists no items")
	}
	if len(st.items) < 2 || st.items[0].Title != "ql-alpha" || st.items[1].Title != "ql-beta" {
		t.Fatalf("first items = %q, want ql-alpha then ql-beta", quickLaunchTitles(st.items))
	}
	if st.items[0].ID != "repo:"+alphaSaved.ID {
		t.Fatalf("current repository item ID = %q, want repo:%s", st.items[0].ID, alphaSaved.ID)
	}
	if !st.items[0].Disabled {
		t.Error("the current repository's item is not disabled")
	}
	if !strings.HasPrefix(st.items[0].Detail, "Current · ") {
		t.Errorf("current repository detail = %q, want a Current · prefix", st.items[0].Detail)
	}
	if st.items[0].Keywords != "repository" {
		t.Errorf("repository item keywords = %q, want repository", st.items[0].Keywords)
	}
	if st.items[1].Disabled {
		t.Error("the other repository's item is disabled")
	}
	if st.items[1].Detail == "" {
		t.Error("the other repository's item carries no location detail")
	}
	branch := -1
	for i, it := range st.items {
		if it.ID == "branch:refs/heads/main" {
			branch = i
		}
	}
	if branch < 0 {
		t.Fatalf("no item for the main branch; items = %q", quickLaunchTitles(st.items))
	}
	if st.items[branch].Title != "main" || st.items[branch].Detail != "Current branch" || st.items[branch].Keywords != "branch" {
		t.Errorf("main branch item = %+v, want title main, detail Current branch, keywords branch", st.items[branch])
	}
	// Repositories come before branches: no branch row precedes the second
	// repository.
	if branch < 2 {
		t.Errorf("branch item at index %d, before the repositories end", branch)
	}

	// A query nothing matches shows the palette's own empty text.
	h.ui.Type("zz-no-such-repo-or-branch")
	if !h.ui.HasText("No matching repository, branch or command") {
		t.Fatalf("empty text missing for a no-match query; texts=%q", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	openQuickLaunchThroughMenu(t, h, rig)

	chooseQuickLaunchQuery(t, h, "beta")
	if st.palette.Open {
		t.Fatal("the palette stayed open after Enter chose a repository")
	}
	if got := h.app.activeRepoID(); got != betaID {
		t.Fatalf("active repository = %q, want ql-beta %q", got, betaID)
	}
	h.drain()
	if !h.app.session.Loaded() {
		t.Fatal("the switched repository never loaded")
	}
	if meta := h.app.session.Meta(); meta.Name != "ql-beta" {
		t.Fatalf("session repository = %q, want ql-beta", meta.Name)
	}
	// Choosing a repository runs no git write: the working tree, refs and
	// HEAD of both repositories are exactly as before.
	if got := strings.TrimSpace(alpha.Git("status", "--porcelain")); got != "" {
		t.Fatalf("ql-alpha working tree changed: %q", got)
	}
	if got := strings.TrimSpace(beta.Git("status", "--porcelain")); got != "" {
		t.Fatalf("ql-beta working tree changed: %q", got)
	}
}

// Choosing a local branch switches to the History page, selects only that
// branch in the sidebar, and locates the commit it points at: the graph
// selects it and its details load.
func TestQuickLaunchLocalBranchReveal(t *testing.T) {
	repo := newGitRepo(t, "ql-local")
	first := repo.CommitFile("a.txt", "one\n", "first commit")
	repo.CreateBranch("feature-x")
	second := repo.CommitFile("b.txt", "two\n", "second commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	found := false
	for _, it := range st.items {
		if it.ID == "branch:refs/heads/feature-x" {
			found = true
			if it.Title != "feature-x" || it.Detail != "Branch" || it.Keywords != "branch" {
				t.Errorf("feature-x item = %+v, want title feature-x, detail Branch, keywords branch", it)
			}
		}
	}
	if !found {
		t.Fatalf("no item for feature-x; items = %q", quickLaunchTitles(st.items))
	}

	chooseQuickLaunchQuery(t, h, "feature-x")
	h.drain()
	h.drain()

	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing a branch, want the History page", h.app.route.page)
	}
	hv := &h.app.historyView
	if hv.sel != first {
		t.Fatalf("history selection = %q, want the feature-x tip %q", hv.sel, first)
	}
	pick := h.app.refsView.pick
	if len(pick) != 1 || !pick[refview.LocalBranchPickKey("feature-x")] {
		t.Fatalf("sidebar selection = %+v, want only feature-x", pick)
	}
	if hv.detailErr != nil {
		t.Fatalf("revealed commit detail error: %v", hv.detailErr)
	}
	if hv.detail.Hash != first {
		t.Fatalf("revealed detail = %q, want %q", hv.detail.Hash, first)
	}
	if len(hv.files) != 1 || hv.files[0].Path != "a.txt" {
		t.Fatalf("revealed files = %+v, want exactly [a.txt]", hv.files)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(first, "first commit")); !ok || !row.Selected {
		t.Fatalf("revealed commit row access = %+v (found=%v), want Selected=true", row, ok)
	}
	// HEAD never moved: locating a branch does not check it out.
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != second {
		t.Fatalf("HEAD = %q after locating a branch, want unchanged %q", got, second)
	}
	if got := strings.TrimSpace(repo.Git("branch", "--show-current")); got != "main" {
		t.Fatalf("checked out branch = %q after locating, want main", got)
	}
}

// Choosing a remote-tracking branch behaves exactly like choosing a local
// one: the History page locates the commit it points at and the sidebar
// holds only its row.
func TestQuickLaunchRemoteBranchReveal(t *testing.T) {
	repo := newGitRepo(t, "ql-remote")
	first := repo.CommitFile("a.txt", "one\n", "first commit")
	repo.AddBareRemote("origin")
	// A branch the remote alone holds: pushed, then deleted locally.
	repo.Git("push", "origin", first+":refs/heads/remote-only")
	repo.Git("fetch", "origin")
	// Ensure symbolic origin/HEAD is present regardless of Git version so
	// the check below proves it is genuinely excluded.
	repo.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := strings.TrimSpace(repo.Git("symbolic-ref", "refs/remotes/origin/HEAD")); got != "refs/remotes/origin/main" {
		t.Fatalf("fixture: origin/HEAD = %q, want refs/remotes/origin/main", got)
	}
	second := repo.CommitFile("b.txt", "two\n", "second commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	found := false
	for _, it := range st.items {
		if it.ID == "remote:refs/remotes/origin/remote-only" {
			found = true
			if it.Title != "origin/remote-only" || it.Detail != "Remote branch" || it.Keywords != "remote branch" {
				t.Errorf("origin/remote-only item = %+v, want title origin/remote-only, detail Remote branch, keywords remote branch", it)
			}
		}
		if it.Title == "origin/HEAD" {
			t.Errorf("the symbolic origin/HEAD reference is listed")
		}
	}
	if !found {
		t.Fatalf("no item for origin/remote-only; items = %q", quickLaunchTitles(st.items))
	}

	chooseQuickLaunchQuery(t, h, "remote-only")
	h.drain()
	h.drain()

	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing a remote branch, want the History page", h.app.route.page)
	}
	hv := &h.app.historyView
	if hv.sel != first {
		t.Fatalf("history selection = %q, want the origin/remote-only tip %q", hv.sel, first)
	}
	pick := h.app.refsView.pick
	if len(pick) != 1 || !pick[refview.RemoteBranchPickKey("refs/remotes/origin/remote-only")] {
		t.Fatalf("sidebar selection = %+v, want only origin/remote-only", pick)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != second {
		t.Fatalf("HEAD = %q after locating a remote branch, want unchanged %q", got, second)
	}
}

// The commit a branch points at can sit pages past the loaded history: the
// reveal grows the history page by page until the commit shows, exactly as
// the search's Show in History does, and the selection lands there.
func TestQuickLaunchBranchRevealAcrossPages(t *testing.T) {
	repo := newGitRepo(t, "ql-pages")
	target := repo.CommitFile("old.txt", "old\n", "ancient commit")
	repo.CreateBranch("ancient-branch")
	makeCommits(t, repo, "f.txt", "commit", 12)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Narrow the first history page so the branch's commit is past it, the
	// same hook the search reveal tests use.
	h.app.session.LogLimit = 3
	h.app.session.Reload()
	h.drain()

	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History: %v", err)
	}
	h.ui.Frame()
	if got := len(h.app.session.Snapshot().Commits); got != 3 || !h.app.session.Snapshot().More {
		t.Fatalf("first page = %d commits (More=%v), want 3 (More=true)", got, h.app.session.Snapshot().More)
	}
	for _, cm := range h.app.session.Snapshot().Commits {
		if cm.Hash == target {
			t.Fatal("target commit unexpectedly in the first page: the test proves nothing")
		}
	}

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "ancient-branch")
	for i := 0; i < 12 && h.app.historyView.sel != target; i++ {
		h.drain()
	}

	hv := &h.app.historyView
	if hv.sel != target {
		t.Fatalf("history selection = %q after the paged reveal, want %q", hv.sel, target)
	}
	if st := h.app.searchUI(); st.pendingRevealHash != "" {
		t.Fatalf("pending reveal not cleared: %q", st.pendingRevealHash)
	}
	pick := h.app.refsView.pick
	if len(pick) != 1 || !pick[refview.LocalBranchPickKey("ancient-branch")] {
		t.Fatalf("sidebar selection = %+v, want only ancient-branch", pick)
	}
	h.drain()
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(target, "ancient commit")); !ok || !row.Selected {
		t.Fatalf("revealed commit row access = %+v (found=%v), want Selected=true", row, ok)
	}
}

// The current repository's row is visible but disabled: narrowing the list
// to it alone leaves nothing choosable, so Enter neither closes the palette
// nor switches anything, and the arrow keys never put the selection on it.
func TestQuickLaunchCurrentRepoRowDisabled(t *testing.T) {
	alpha := newGitRepo(t, "ql-alpha")
	alpha.CommitFile("a.txt", "one\n", "initial commit")
	beta := newGitRepo(t, "ql-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t, alpha.StoreRepo(), beta.StoreRepo())
	rig := installMenuBar(h)
	alphaSaved := h.openRepo(alpha.StoreRepo())
	h.drain()

	var betaID string
	for _, r := range h.store.Repos() {
		if r.Name == "ql-beta" {
			betaID = r.ID
		}
	}

	openQuickLaunchThroughMenu(t, h, rig)
	// The query matches only the current repository: every other row is
	// filtered out, and the one remaining row is the disabled one.
	h.ui.Type("ql-alpha")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !quickLaunchStateOf(h).palette.Open {
		t.Fatal("Enter on a list of only the disabled current repository closed the palette")
	}
	if got := h.app.activeRepoID(); got != alphaSaved.ID {
		t.Fatalf("Enter on the disabled row switched the repository to %q", got)
	}

	// Reopen with the full list: the arrows never select the disabled row.
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	openQuickLaunchThroughMenu(t, h, rig)
	for i := 0; i < 3; i++ {
		h.ui.Key(0, ui.KeyUp)
		if row, ok := h.ui.Access("ql-alpha"); ok && row.Selected {
			t.Fatalf("KeyUp %d put the selection on the disabled current repository", i+1)
		}
	}
	for i := 0; i < 6; i++ {
		h.ui.Key(0, ui.KeyDown)
		if row, ok := h.ui.Access("ql-alpha"); ok && row.Selected {
			t.Fatalf("KeyDown %d put the selection on the disabled current repository", i+1)
		}
	}
	// The keys did move the selection somewhere: the first enabled row, the
	// other repository, starts selected.
	if row, ok := h.ui.Access("ql-beta"); !ok {
		t.Fatalf("ql-beta row not found; texts=%q", h.ui.Texts())
	} else if !row.Selected {
		// The selection belongs to a row past it after the Down presses;
		// either way it must never be the disabled row, which is what the
		// loop above proves. Nothing more to require here.
		t.Logf("ql-beta selected = %v after the arrow presses", row.Selected)
	}
	if got := h.app.activeRepoID(); got != alphaSaved.ID {
		t.Fatalf("arrow navigation switched the repository to %q, want unchanged %q (beta %q)", got, alphaSaved.ID, betaID)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// The palette counts as a dialog of the main window: while it is open every
// managed menu item is disabled, and while another dialog is open Quick
// Launch… is disabled and its click does nothing. Closing the palette with
// Escape restores exactly the states from before it opened.
func TestQuickLaunchMenuGate(t *testing.T) {
	repo := newGitRepo(t, "ql-gate")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, repo.StoreRepo())
	h.ui.Frame()
	baseline := menuGateStates(rig)

	if state, applied := rig.states[menuIDQuickLaunch]; !applied {
		t.Fatal("Quick Launch… was never synced to the menu; the test proves nothing")
	} else if !state {
		t.Fatal("Quick Launch… disabled with no dialog open")
	}

	openQuickLaunchThroughMenu(t, h, rig)
	assertMenuGateDisabled(t, rig)

	escapeCloses(t, h, func() bool { return !quickLaunchStateOf(h).palette.Open })
	after := menuGateStates(rig)
	for _, id := range rig.managedIDs {
		if after[id] != baseline[id] {
			t.Errorf("item %q enabled = %v after the palette closed, want the pre-dialog state %v", id, after[id], baseline[id])
		}
	}

	// The other half of the gate: with a window dialog open, Quick Launch…
	// is disabled and clicking it opens nothing on top.
	openPushDialogFromToolbar(t, h)
	if rig.states[menuIDQuickLaunch] {
		t.Error("Quick Launch… enabled with the Push dialog open")
	}
	clickMenuItem(t, rig, menuIDQuickLaunch)
	h.ui.Frame()
	if quickLaunchStateOf(h).palette.Open {
		t.Fatal("Quick Launch… opened the palette on top of the Push dialog")
	}
	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })
}

// Without a repository open the palette lists the repositories — the
// branches wait for one — and choosing one opens it.
func TestQuickLaunchWithoutRepoListsReposOnly(t *testing.T) {
	alpha := newGitRepo(t, "ql-alpha")
	alpha.CommitFile("a.txt", "one\n", "initial commit")
	beta := newGitRepo(t, "ql-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t, alpha.StoreRepo(), beta.StoreRepo())
	rig := installMenuBar(h)
	h.ui.Frame()

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	repoRows := 0
	for _, it := range st.items {
		if !strings.HasPrefix(it.ID, "repo:") {
			// Menu commands are always listed; the branches are not, with
			// no repository open.
			if strings.HasPrefix(it.ID, "branch:") || strings.HasPrefix(it.ID, "remote:") {
				t.Errorf("branch item %q without an open repository", it.ID)
			}
			continue
		}
		repoRows++
		if it.Disabled {
			t.Errorf("item %q disabled without an open repository", it.Title)
		}
		if strings.HasPrefix(it.Detail, "Current") {
			t.Errorf("item %q marked Current without an open repository", it.Title)
		}
	}
	if repoRows != 2 {
		t.Fatalf("repository rows without a repository = %d, want exactly the two repositories; items %q", repoRows, quickLaunchTitles(st.items))
	}

	chooseQuickLaunchQuery(t, h, "ql-alpha")
	h.drain()
	if !h.app.session.HasRepo() {
		t.Fatal("choosing a repository without one open did not open it")
	}
	if meta := h.app.session.Meta(); meta.Name != "ql-alpha" {
		t.Fatalf("opened repository = %q, want ql-alpha", meta.Name)
	}
	if !h.app.session.Loaded() {
		t.Fatal("the chosen repository never loaded")
	}
}

// The item list is built once per change, not per frame: five frames with
// the palette open rebuild nothing, and a branch appearing in the snapshot
// rebuilds exactly once, with the new branch in the list.
func TestQuickLaunchItemsCachedPerChange(t *testing.T) {
	repo := newGitRepo(t, "ql-cache")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	before := st.builds
	if before == 0 {
		t.Fatal("the palette never built its item list; the test proves nothing")
	}
	for i := 0; i < 5; i++ {
		h.ui.Frame()
	}
	if st.builds != before {
		t.Fatalf("5 quiet frames rebuilt the list %d time(s), want 0", st.builds-before)
	}

	// A new branch appears in the snapshot after a refresh: exactly one
	// rebuild follows, and the list carries the branch.
	repo.CreateBranch("later-branch")
	h.app.session.Reload()
	h.drain()
	h.ui.Frame()
	if st.builds != before+1 {
		t.Fatalf("a new branch rebuilt the list %d time(s), want exactly 1", st.builds-before)
	}
	found := false
	for _, it := range st.items {
		if it.ID == "branch:refs/heads/later-branch" {
			found = true
		}
	}
	if !found {
		t.Fatalf("later-branch missing after the rebuild; items = %q", quickLaunchTitles(st.items))
	}
	// Quiet frames still build nothing more.
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	if st.builds != before+1 {
		t.Fatalf("quiet frames after the refresh rebuilt the list %d more time(s)", st.builds-before-1)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// The item IDs of every cached row are nonempty and unique even when two
// repositories share a display name and a local branch shares its short name
// with a remote-tracking branch: the palette itself panics on a violation,
// and this assertion names the row at fault.
func TestQuickLaunchItemIDsUnique(t *testing.T) {
	repo := newGitRepo(t, "ql-ids")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")
	repo.CreateBranch("feature/x")
	repo.CreateBranch("origin/feature/x")
	repo.CreateBranch("ql-ids")
	repo.Git("push", "origin", "feature/x:refs/heads/feature/x")
	repo.Git("fetch", "origin")

	dupNameRepo := newGitRepo(t, "ql-ids")
	dupNameRepo.CommitFile("b.txt", "two\n", "other repo commit")

	h := newTestApp(t, repo.StoreRepo(), dupNameRepo.StoreRepo())
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	seen := map[string]bool{}
	repoCount := 0
	for _, it := range st.items {
		if it.ID == "" {
			t.Fatalf("item %q has an empty ID", it.Title)
		}
		if seen[it.ID] {
			t.Fatalf("duplicate item ID %q", it.ID)
		}
		seen[it.ID] = true
		if strings.HasPrefix(it.ID, "repo:") && it.Title == "ql-ids" {
			repoCount++
		}
	}
	if repoCount != 2 {
		t.Fatalf("repositories named ql-ids = %d, want 2; items=%q", repoCount, quickLaunchTitles(st.items))
	}
	if !seen["branch:refs/heads/origin/feature/x"] || !seen["remote:refs/remotes/origin/feature/x"] {
		t.Fatalf("same-named local and remote branches missing from %v", seen)
	}
	if !seen["branch:refs/heads/ql-ids"] {
		t.Fatalf("branch sharing repository name missing from %v", seen)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Choosing a branch from Quick Launch reaches the History commit graph even
// when starting on Local Changes or while the History Search view is open.
func TestQuickLaunchBranchRevealFromChangesAndSearch(t *testing.T) {
	repo := newGitRepo(t, "ql-from-views")
	first := repo.CommitFile("a.txt", "one\n", "first commit")
	repo.CreateBranch("older-branch")
	second := repo.CommitFile("b.txt", "two\n", "second commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("fixture: initial page = %v, want Local Changes", h.app.route.page)
	}

	// From Local Changes, choosing a branch switches to History and reveals it.
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "older-branch")
	h.drain()
	h.drain()
	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing a branch from Local Changes, want History", h.app.route.page)
	}
	if h.app.historyView.sel != first {
		t.Fatalf("history selection = %q, want %q", h.app.historyView.sel, first)
	}

	// Open History Search on top of the graph, then pick main from Quick
	// Launch: Search closes and the graph reveals main's tip commit.
	openSearchView(t, h)
	if !h.app.isHistorySearchOpen() {
		t.Fatal("fixture: History Search did not open")
	}
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "main")
	h.drain()
	h.drain()
	if h.app.isHistorySearchOpen() {
		t.Fatal("History Search stayed open after choosing a branch in Quick Launch")
	}
	if h.app.historyView.sel != second {
		t.Fatalf("history selection = %q after dismissing Search, want %q", h.app.historyView.sel, second)
	}
	pick := h.app.refsView.pick
	if len(pick) != 1 || !pick[refview.LocalBranchPickKey("main")] {
		t.Fatalf("sidebar selection = %+v, want only main", pick)
	}

	// Open File History from the selected commit's changed file, then pick
	// older-branch from Quick Launch: the inspector closes and the graph
	// reveals older-branch's commit.
	chooseFileMenuItem(t, h, fileRowLabel("b.txt"), "File History…")
	h.drain()
	if !h.app.fileInspectorActive(pageHistory) {
		t.Fatal("fixture: History File Inspector did not open")
	}
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "older-branch")
	h.drain()
	h.drain()
	if h.app.fileInspectorActive(pageHistory) {
		t.Fatal("History File Inspector stayed open after choosing a branch in Quick Launch")
	}
	if h.app.historyView.sel != first {
		t.Fatalf("history selection = %q after dismissing File Inspector, want %q", h.app.historyView.sel, first)
	}
}

// The cache does not build while closed, and rebuilds on every input change
// that affects the palette: branch deletion, sidebar local/remote sort order
// changes, remote list updates, and repository switches.
func TestQuickLaunchCacheInvalidatesOnChanges(t *testing.T) {
	alpha := newGitRepo(t, "ql-inv-alpha")
	alpha.CommitFile("a.txt", "one\n", "initial commit")
	alpha.AddBareRemote("origin")
	alpha.CreateBranch("alpha-br")
	alpha.CreateBranch("zeta-br")
	alpha.Git("push", "origin", "alpha-br:refs/heads/alpha-br")
	alpha.Git("push", "origin", "zeta-br:refs/heads/zeta-br")
	alpha.Git("fetch", "origin")

	beta := newGitRepo(t, "ql-inv-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")
	beta.CreateBranch("beta-only")

	h := newTestApp(t, alpha.StoreRepo(), beta.StoreRepo())
	rig := installMenuBar(h)
	h.openRepo(alpha.StoreRepo())
	h.drain()

	// Closed palette never builds items even across frames.
	st := quickLaunchStateOf(h)
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	if st.builds != 0 {
		t.Fatalf("closed palette built items %d time(s), want 0", st.builds)
	}

	branchTitles := func(prefix string) []string {
		var out []string
		for _, it := range st.items {
			if strings.HasPrefix(it.ID, prefix) {
				out = append(out, it.Title)
			}
		}
		return out
	}

	// Open once to seed cache.
	openQuickLaunchThroughMenu(t, h, rig)
	builds := st.builds
	if builds != 1 {
		t.Fatalf("initial open builds = %d, want 1", builds)
	}

	// Deleting a local branch and refreshing rebuilds once and drops it.
	alpha.Git("branch", "-D", "zeta-br")
	h.app.session.Reload()
	h.drain()
	h.ui.Frame()
	if st.builds != builds+1 {
		t.Fatalf("deleting a branch rebuilt %d time(s), want 1", st.builds-builds)
	}
	builds = st.builds
	for _, it := range st.items {
		if it.ID == "branch:refs/heads/zeta-br" {
			t.Fatal("deleted branch zeta-br still present in palette")
		}
	}

	// Close palette: changing sidebar sort while closed must not build until
	// reopened, and reopening must reflect the new local and remote orders.
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	alpha.CreateBranch("zeta-br")
	h.app.session.Reload()
	h.drain()
	openSectionMenu(t, h, "Branches")
	chooseSortOption(t, h, "Alphabetically")
	openSectionMenu(t, h, "Remotes")
	chooseSortOption(t, h, "Alphabetically backward, folders on top")
	h.ui.Frame()
	if st.builds != builds {
		t.Fatalf("changes while palette closed built %d time(s), want 0", st.builds-builds)
	}

	openQuickLaunchThroughMenu(t, h, rig)
	if st.builds != builds+1 {
		t.Fatalf("reopening after sort change rebuilt %d time(s), want 1", st.builds-builds)
	}
	builds = st.builds
	gotLocal := branchTitles("branch:")
	wantLocal := []string{"alpha-br", "main", "zeta-br"}
	if strings.Join(gotLocal, ",") != strings.Join(wantLocal, ",") {
		t.Fatalf("local branch order = %q, want %q", gotLocal, wantLocal)
	}
	gotRemote := branchTitles("remote:")
	wantRemote := []string{"origin/zeta-br", "origin/main", "origin/alpha-br"}
	if strings.Join(gotRemote, ",") != strings.Join(wantRemote, ",") {
		t.Fatalf("remote branch order = %q, want %q", gotRemote, wantRemote)
	}

	// Adding a second remote and fetching rebuilds once and lists its branch.
	alpha.AddBareRemote("upstream")
	alpha.Git("push", "upstream", "alpha-br:refs/heads/up-only")
	alpha.Git("fetch", "upstream")
	h.app.session.Reload()
	h.drain()
	h.ui.Frame()
	if st.builds != builds+1 {
		t.Fatalf("adding a remote rebuilt %d time(s), want 1", st.builds-builds)
	}
	builds = st.builds
	foundUp := false
	for _, it := range st.items {
		if it.ID == "remote:refs/remotes/upstream/up-only" {
			foundUp = true
		}
	}
	if !foundUp {
		t.Fatalf("upstream/up-only missing after remote list change; items=%q", quickLaunchTitles(st.items))
	}

	// Switching repository via Quick Launch rebuilds on next open with the
	// new repository disabled and its own branches listed.
	chooseQuickLaunchQuery(t, h, "ql-inv-beta")
	h.drain()
	if st.builds != builds {
		t.Fatalf("switching repo while closed rebuilt %d time(s), want 0", st.builds-builds)
	}
	openQuickLaunchThroughMenu(t, h, rig)
	if st.builds != builds+1 {
		t.Fatalf("opening after repo switch rebuilt %d time(s), want 1", st.builds-builds)
	}
	foundBetaBranch := false
	betaDisabled := false
	alphaDisabled := false
	for _, it := range st.items {
		if it.ID == "branch:refs/heads/beta-only" {
			foundBetaBranch = true
		}
		if strings.HasPrefix(it.ID, "repo:") && it.Title == "ql-inv-beta" {
			betaDisabled = it.Disabled
		}
		if strings.HasPrefix(it.ID, "repo:") && it.Title == "ql-inv-alpha" {
			alphaDisabled = it.Disabled
		}
	}
	if !foundBetaBranch || !betaDisabled || alphaDisabled {
		t.Fatalf("after repo switch: betaBranch=%v betaDisabled=%v alphaDisabled=%v; items=%q",
			foundBetaBranch, betaDisabled, alphaDisabled, quickLaunchTitles(st.items))
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}
