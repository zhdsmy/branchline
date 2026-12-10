package app

// Tests of the New Worktree dialog and its three entries: the Repository
// menu item, and the New Worktree… items of the local and remote branch
// context menus. The dialog creates a linked checkout of the repository as
// a new branch, of an existing branch, or as a local branch tracking a
// remote one, and its write worker re-reads the repository before creating
// anything. Fixtures build their repositories and worktrees inside the
// tests' own temporary directories; nothing outside them is touched.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/store"
)

// openNewWorktreeFromMenu clicks the Repository menu's New Worktree… item
// and verifies the dialog opened.
func openNewWorktreeFromMenu(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, menuIDNewWorktree)
	h.ui.Frame()
	if !worktreeNewUI(h.app).open {
		t.Fatalf("New Worktree… did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// worktreeNewConfirmButton returns the state of the dialog's Create button.
func worktreeNewConfirmButton(t *testing.T, h *testHarness) (ui.AccessInfo, bool) {
	t.Helper()
	return h.ui.AccessByRole(ui.RoleButton, "Confirm New Worktree")
}

// worktreeNewCreateLog collects the git invocations of the write the dialog
// ran, identified by the Create worktree activity entry. The entry's log must
// be complete: past its record cap a git worktree add could hide in what
// dropped and assertNoWorktreeAdd would pass on a prefix.
func worktreeNewCreateLog(t *testing.T, h *testHarness) []git.CommandRecord {
	t.Helper()
	var entry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Create worktree") {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Create worktree entry among %d activity entries", len(activityEntries(h)))
	}
	commands, dropped := entry.Commands()
	if dropped > 0 {
		t.Fatalf("the Create worktree entry dropped %d command record(s): the no-worktree-add assertion is unreliable", dropped)
	}
	return commands
}

// assertNoWorktreeAdd fails when the commands hold a git worktree add: the
// refused creation must never reach it.
func assertNoWorktreeAdd(t *testing.T, commands []git.CommandRecord) {
	t.Helper()
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "worktree" && cmd.Args[1] == "add" {
			t.Fatalf("git worktree add ran although the guard must refuse first; commands %v", commands)
		}
	}
}

// worktreeNewDefaultFolderExpected computes the dialog's default folder for
// branch: the main worktree's parent directory joined with the main
// directory's name, a dash and the branch's slashes flattened to dashes.
func worktreeNewDefaultFolderExpected(t *testing.T, repo *gitRepoFixture, branch string) string {
	t.Helper()
	main := realPath(t, repo.Path())
	flat := strings.ReplaceAll(branch, "/", "-")
	return filepath.Join(filepath.Dir(main), filepath.Base(main)+"-"+flat)
}

// The Repository menu carries New Worktree… directly after New Tag… in the
// same group, and the item shares the New Branch… enabled condition: on with
// a commit to start from, off without a repository, on an unborn branch, and
// while a write runs.
func TestWorktreeNewMenuEntry(t *testing.T) {
	repo := newGitRepo(t, "wtnew-menu-entry")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)

	// Without a repository the item is disabled.
	h.ui.Frame()
	if rig.states[menuIDNewWorktree] {
		t.Fatal("New Worktree… enabled without a repository")
	}

	h.openRepo(repo.StoreRepo())
	h.drain()
	if !rig.states[menuIDNewWorktree] {
		t.Fatal("New Worktree… disabled with a repository open")
	}

	// The item stands in the Repository menu directly behind New Tag… with
	// no separator between them.
	var repoItems []string
	for _, top := range rig.menu.Items() {
		if top.Label == "Repository" {
			for _, it := range top.Submenu {
				repoItems = append(repoItems, it.Label)
			}
		}
	}
	tagIdx := slices.Index(repoItems, "New Tag…")
	wtIdx := slices.Index(repoItems, "New Worktree…")
	if tagIdx < 0 || wtIdx != tagIdx+1 {
		t.Fatalf("Repository menu items %q: New Worktree… must directly follow New Tag…", repoItems)
	}

	// While a write runs the item disables with the other create items.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the write worker is held")
	}
	if rig.states[menuIDNewWorktree] {
		t.Fatal("New Worktree… enabled while a write runs")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	if !rig.states[menuIDNewWorktree] {
		t.Fatal("New Worktree… disabled after the write ended")
	}
}

// An unborn branch — a repository without a single commit — disables New
// Worktree… exactly as it disables New Branch….
func TestWorktreeNewMenuDisabledOnUnbornHead(t *testing.T) {
	repo := newGitRepo(t, "wtnew-menu-unborn")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if rig.states[menuIDNewWorktree] {
		t.Fatal("New Worktree… enabled on an unborn branch")
	}
	if rig.states[menuIDNewBranch] {
		t.Fatal("fixture: New Branch… enabled on an unborn branch")
	}
}

// The local branch row's context menu offers New Worktree… directly after
// New Tag… in the same group. The item is disabled on the current branch and
// on a branch checked out in another worktree, and enabled on a free branch.
func TestWorktreeNewLocalBranchMenuItems(t *testing.T) {
	repo, linked := worktreeFixture(t, "wtnew-local-menu", "linked", "topic")
	repo.CheckoutNewBranch("free")
	repo.Checkout("main")
	_ = linked

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// A free branch: the item stands directly behind New Tag… and is enabled.
	if err := h.ui.RightClick("free"); err != nil {
		t.Fatalf("right-click free: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	tagIdx := slices.Index(menu, "New Tag…")
	wtIdx := slices.Index(menu, "New Worktree…")
	if tagIdx < 0 || wtIdx != tagIdx+1 {
		t.Fatalf("local branch menu %q: New Worktree… must directly follow New Tag…", menu)
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("New Worktree… on a free branch = %v, want enabled", err)
	}
	h.ui.Frame()
	if !worktreeNewUI(h.app).open {
		t.Fatal("choosing New Worktree… did not open the dialog")
	}
	st := worktreeNewUI(h.app)
	if st.mode != ops.WorktreeNewExisting || st.branch != "free" {
		t.Fatalf("dialog mode = %d branch %q, want the existing-branch mode of free", st.mode, st.branch)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()

	// The current branch's item is disabled.
	if err := h.ui.RightClick("main"); err != nil {
		t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err == nil {
		t.Fatal("New Worktree… enabled on the current branch")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// A branch checked out in another worktree is disabled too.
	if err := h.ui.RightClick("topic"); err != nil {
		t.Fatalf("right-click topic: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err == nil {
		t.Fatal("New Worktree… enabled on a branch checked out in another worktree")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// While a write runs the item disables everywhere.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if err := h.ui.RightClick("free"); err != nil {
		t.Fatalf("right-click free while busy: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err == nil {
		t.Fatal("New Worktree… enabled while a write runs")
	}
	h.ui.CloseMenu()
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
}

// The remote branch row's context menu offers New Worktree… directly after
// New Tag… for an ordinary branch, and never for a branch literally named
// HEAD.
func TestWorktreeNewRemoteBranchMenuItems(t *testing.T) {
	repo, _ := remoteHeadBranchFixture(t, "wtnew-remote-menu", "https://github.com/owner/repo.git")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// An ordinary remote branch: the item stands directly behind New Tag…
	// and is enabled.
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	tagIdx := slices.Index(menu, "New Tag…")
	wtIdx := slices.Index(menu, "New Worktree…")
	if tagIdx < 0 || wtIdx != tagIdx+1 {
		t.Fatalf("remote branch menu %q: New Worktree… must directly follow New Tag…", menu)
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("New Worktree… on origin/feature = %v, want enabled", err)
	}
	h.ui.Frame()
	st := worktreeNewUI(h.app)
	if !st.open || st.mode != ops.WorktreeNewTracking || st.remote != "origin/feature" {
		t.Fatalf("dialog open=%v mode=%d remote=%q, want the tracking mode of origin/feature", st.open, st.mode, st.remote)
	}
	if st.name != "feature" {
		t.Fatalf("prefilled local name = %q, want feature", st.name)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()

	// A remote branch literally named HEAD never carries the item.
	if err := h.ui.RightClick("origin/HEAD"); err != nil {
		t.Fatalf("right-click origin/HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	if menu := h.ui.Menu(); slices.Contains(menu, "New Worktree…") {
		t.Fatalf("origin/HEAD menu shows New Worktree… although the branch cannot be tracked; menu=%q", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// While a write runs the item disables.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature while busy: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err == nil {
		t.Fatal("New Worktree… enabled while a write runs")
	}
	h.ui.CloseMenu()
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
}

// The menu-opened dialog starts in the new-branch mode: an empty autofocused
// Branch name input, the start point naming the current branch — or the
// commit of a detached HEAD — and the folder defaulting to the main
// directory's sibling named after it and the branch as typed. Editing the
// folder stops the following; the checkbox starts ticked.
func TestWorktreeNewDialogDefaults(t *testing.T) {
	repo := newGitRepo(t, "wtnew-dialog")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	st := worktreeNewUI(h.app)
	if st.mode != ops.WorktreeNewBranch {
		t.Fatalf("dialog mode = %d, want the new-branch mode", st.mode)
	}
	if !h.ui.HasText("Starting at main") {
		t.Fatalf("start point text missing; texts=%q", h.ui.Texts())
	}

	// Typing the branch name fills the folder after the rule until the user
	// edits it: slashes flatten to dashes.
	h.ui.Type("feature/login")
	h.ui.Frame()
	want := worktreeNewDefaultFolderExpected(t, repo, "feature/login")
	if got := worktreeNewUI(h.app).folder; got != want {
		t.Fatalf("folder after typing = %q, want %q", got, want)
	}

	// Editing the folder stops the following.
	replaceField(t, h, "Folder", filepath.Join(t.TempDir(), "custom"))
	h.ui.Frame()
	focusField(t, h, "Branch name")
	h.ui.Key(ui.Cmd, ui.KeyA)
	h.ui.Frame()
	h.ui.Type("other")
	h.ui.Frame()
	if got := worktreeNewUI(h.app).folder; !strings.HasSuffix(got, "custom") {
		t.Fatalf("folder after editing the name again = %q, want the user's custom folder kept", got)
	}

	// The checkbox starts ticked.
	if info, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Open the new worktree"); !ok {
		t.Fatalf("Open the new worktree checkbox missing; texts=%q", h.ui.Texts())
	} else if !info.Checked {
		t.Fatal("Open the new worktree is not checked by default")
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()

	// A detached HEAD names the start point by its short commit.
	repo.Git("checkout", "--detach", "HEAD")
	h.app.session.Reload()
	h.drain()
	openNewWorktreeFromMenu(t, h, rig)
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	if !h.ui.HasText("Starting at " + short7(head)) {
		t.Fatalf("detached start point text missing; texts=%q", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// The existing-branch mode shows the branch read-only and pre-fills the
// folder after it; the tracking mode offers the editable local name prefilled
// with the branch part after the remote and says what it tracks.
func TestWorktreeNewDialogModes(t *testing.T) {
	repo := remoteMenuFixture(t, "wtnew-modes")
	repo.CreateBranch("taken")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Existing-branch mode of a local branch.
	if err := h.ui.RightClick("taken"); err != nil {
		t.Fatalf("right-click taken: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	st := worktreeNewUI(h.app)
	if st.mode != ops.WorktreeNewExisting {
		t.Fatalf("mode = %d, want existing", st.mode)
	}
	if !h.ui.HasText("Branch:") && !h.ui.HasText("taken") {
		t.Fatalf("existing branch not shown; texts=%q", h.ui.Texts())
	}
	want := worktreeNewDefaultFolderExpected(t, repo, "taken")
	if st.folder != want {
		t.Fatalf("existing mode folder = %q, want %q", st.folder, want)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()

	// Tracking mode of a remote branch.
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	st = worktreeNewUI(h.app)
	if st.mode != ops.WorktreeNewTracking {
		t.Fatalf("mode = %d, want tracking", st.mode)
	}
	if st.name != "feature" {
		t.Fatalf("prefilled local name = %q, want feature", st.name)
	}
	if !h.ui.HasText("Tracking origin/feature") {
		t.Fatalf("tracking text missing; texts=%q", h.ui.Texts())
	}
	want = worktreeNewDefaultFolderExpected(t, repo, "feature")
	if st.folder != want {
		t.Fatalf("tracking mode folder = %q, want %q", st.folder, want)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Every defect the inline validation knows disables Create and shows its
// reason: an invalid or colliding branch name, an empty folder, and a local
// folder that is neither absolute nor under the home.
func TestWorktreeNewDialogInlineValidation(t *testing.T) {
	repo := newGitRepo(t, "wtnew-validation")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)

	// The empty branch name the dialog opens with disables Create.
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with the initial empty name = %+v, want disabled", btn)
	}

	// An illegal branch name disables Create with its reason.
	h.ui.Type("bad..name")
	h.ui.Frame()
	if !h.ui.HasText("Must not contain '..'.") {
		t.Fatalf("illegal name problem not shown; texts=%q", h.ui.Texts())
	}
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with illegal name = %+v, want disabled", btn)
	}

	// A collision with an existing branch disables Create too.
	clearInput(t, h.ui)
	h.ui.Type("main")
	h.ui.Frame()
	if !h.ui.HasText("already exists") {
		t.Fatalf("collision problem not shown; texts=%q", h.ui.Texts())
	}
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with colliding name = %+v, want disabled", btn)
	}

	// A valid name enables Create again.
	clearInput(t, h.ui)
	h.ui.Type("fine")
	h.ui.Frame()
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Create with valid inputs = %+v, want enabled", btn)
	}

	// An empty folder disables Create with its reason.
	replaceField(t, h, "Folder", "")
	h.ui.Frame()
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with empty folder = %+v, want disabled", btn)
	}

	// A relative folder is refused, and so is a folder needing a shell's
	// tilde expansion — the app writes what git is told.
	replaceField(t, h, "Folder", "relative/folder")
	h.ui.Frame()
	if !h.ui.HasText("Use an absolute path") {
		t.Fatalf("relative folder problem not shown; texts=%q", h.ui.Texts())
	}
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with relative folder = %+v, want disabled", btn)
	}

	// A home-relative folder is fine.
	replaceField(t, h, "Folder", "~/wtnew-validation-home")
	h.ui.Frame()
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Create with home-relative folder = %+v, want enabled", btn)
	}

	// While a write runs Create disables regardless of the inputs.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create while a write runs = %+v, want disabled", btn)
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Choose… writes the picked folder joined with the folder's last segment
// back into the input: the worktree lands beside other checkouts of the
// chosen parent, named as the user already read it.
func TestWorktreeNewChooseFolder(t *testing.T) {
	repo := newGitRepo(t, "wtnew-choose")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	picked := filepath.Join(t.TempDir(), "picked")

	stubPickCloneFolder(t, func() (string, error) { return picked, nil })

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("feat")
	h.ui.Frame()
	before := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Choose…"); err != nil {
		t.Fatalf("click Choose…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	want := filepath.Join(picked, filepath.Base(before))
	if got := worktreeNewUI(h.app).folder; got != want {
		t.Fatalf("folder after Choose… = %q, want %q", got, want)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Creating a worktree of a new branch checks the branch out in the new
// directory at exactly the captured commit, refreshes the sidebar's
// Worktrees section with the new row, and — the checkbox ticked — opens the
// new worktree as a repository of its own.
func TestWorktreeNewCreateNewBranchOpensIt(t *testing.T) {
	repo := newGitRepo(t, "wtnew-create-open")
	tip := repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	before := len(h.store.Repos())

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("wip")
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the worktree failed: %v", err)
	}
	// The new directory holds a checkout of wip at the captured commit.
	if out := runGitCommand(t, folder, "rev-parse", "--abbrev-ref", "HEAD"); strings.TrimSpace(out) != "wip" {
		t.Fatalf("branch of the new worktree = %q, want wip", out)
	}
	if out := strings.TrimSpace(runGitCommand(t, folder, "rev-parse", "HEAD")); out != tip {
		t.Fatalf("commit of the new worktree = %q, want %q", out, tip)
	}
	if !branchExists(t, repo, "wip") {
		t.Fatal("the wip branch was not created")
	}
	// The checkbox was ticked: the new worktree opened as a repository.
	wantPath := realPath(t, folder)
	if got := h.app.session.Meta().Path; got != wantPath {
		t.Fatalf("active repository = %q, want the new worktree %q", got, wantPath)
	}
	if len(h.store.Repos()) != before+1 {
		t.Fatalf("store entries = %d, want %d", len(h.store.Repos()), before+1)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened worktree failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.Branch; got != "wip" {
		t.Fatalf("opened repository branch = %q, want wip", got)
	}
}

// With the checkbox unticked the create stays quiet: the worktree and its
// branch exist, the new row joins the sidebar's Worktrees section, and the
// current repository and the repository list do not change.
func TestWorktreeNewCreateWithoutOpening(t *testing.T) {
	repo := newGitRepo(t, "wtnew-create-quiet")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	before := len(h.store.Repos())
	originalPath := h.app.session.Meta().Path

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("quiet")
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Open the new worktree"); err != nil {
		t.Fatalf("untick Open the new worktree: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the worktree failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, ".git")); err != nil {
		t.Fatalf("the new worktree directory was not created: %v", err)
	}
	if got := h.app.session.Meta().Path; got != originalPath {
		t.Fatalf("active repository = %q, want the session untouched at %q", got, originalPath)
	}
	if len(h.store.Repos()) != before {
		t.Fatalf("store entries = %d, want %d unchanged", len(h.store.Repos()), before)
	}
	// The sidebar's Worktrees section lists the new checkout.
	wantKey := realPath(t, folder)
	keys := worktreeRowKeys(h)
	if !slices.Contains(keys, wantKey) {
		t.Fatalf("worktree rows = %q, want the new checkout %q among them", keys, wantKey)
	}
}

// The existing-branch mode checks the branch out as it is — no new branch,
// no moved commit — in the folder the dialog named.
func TestWorktreeNewCreateExistingBranch(t *testing.T) {
	repo := newGitRepo(t, "wtnew-create-existing")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CheckoutNewBranch("topic")
	topicTip := repo.CommitFile("topic.txt", "topic\n", "topic work")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	before := len(h.store.Repos())

	if err := h.ui.RightClick("topic"); err != nil {
		t.Fatalf("right-click topic: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Open the new worktree"); err != nil {
		t.Fatalf("untick Open the new worktree: %v", err)
	}
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the worktree failed: %v", err)
	}
	if out := strings.TrimSpace(runGitCommand(t, folder, "rev-parse", "--abbrev-ref", "HEAD")); out != "topic" {
		t.Fatalf("branch of the new worktree = %q, want topic", out)
	}
	if out := strings.TrimSpace(runGitCommand(t, folder, "rev-parse", "HEAD")); out != topicTip {
		t.Fatalf("commit of the new worktree = %q, want the branch tip %q", out, topicTip)
	}
	// The checkout carries the branch's files.
	if data, err := os.ReadFile(filepath.Join(folder, "topic.txt")); err != nil || string(data) != "topic\n" {
		t.Fatalf("topic.txt in the new worktree = %q (err %v), want the branch's content", data, err)
	}
	if len(h.store.Repos()) != before {
		t.Fatalf("store entries = %d, want %d unchanged", len(h.store.Repos()), before)
	}
}

// The tracking mode creates the local branch as a copy of the remote branch
// with its upstream wired, exactly as git worktree add --track does.
func TestWorktreeNewCreateTrackingBranch(t *testing.T) {
	repo := remoteMenuFixture(t, "wtnew-create-tracking")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Open the new worktree"); err != nil {
		t.Fatalf("untick Open the new worktree: %v", err)
	}
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the worktree failed: %v", err)
	}
	remoteTip := strings.TrimSpace(repo.Git("rev-parse", "refs/remotes/origin/feature"))
	if out := strings.TrimSpace(runGitCommand(t, folder, "rev-parse", "--abbrev-ref", "HEAD")); out != "feature" {
		t.Fatalf("branch of the new worktree = %q, want feature", out)
	}
	if out := strings.TrimSpace(runGitCommand(t, folder, "rev-parse", "HEAD")); out != remoteTip {
		t.Fatalf("commit of the new worktree = %q, want the remote tip %q", out, remoteTip)
	}
	// The tracking configuration points at the remote branch.
	if got := gitOutTrim(t, repo.Path(), "config", "--get", "branch.feature.remote"); got != "origin" {
		t.Fatalf("branch.feature.remote = %q, want origin", got)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "--get", "branch.feature.merge"); got != "refs/heads/feature" {
		t.Fatalf("branch.feature.merge = %q, want refs/heads/feature", got)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "--abbrev-ref", "feature@{upstream}"); got != "origin/feature" {
		t.Fatalf("feature upstream = %q, want origin/feature", got)
	}
}

// --- write guards ---

// A start point moved after the dialog opened refuses the create: nothing
// is built, git worktree add never runs, and the error explains why.
func TestWorktreeNewGuardStartMoved(t *testing.T) {
	repo := newGitRepo(t, "wtnew-guard-start")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("late")
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder

	// main gains a commit externally after the dialog opened.
	repo.CommitFile("late.txt", "late\n", "late work")

	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("creating from a moved start point succeeded, want the guard's refusal")
	}
	if !strings.Contains(err.Error(), "moved") {
		t.Fatalf("refusal = %q, want it to say the start point moved", err)
	}
	assertNoWorktreeAdd(t, worktreeNewCreateLog(t, h))
	if _, statErr := os.Stat(folder); !os.IsNotExist(statErr) {
		t.Fatalf("the folder exists although the create was refused: %v", statErr)
	}
	if branchExists(t, repo, "late") {
		t.Fatal("the branch was created although the create was refused")
	}
}

// A branch deleted after its dialog opened refuses the create: it must not
// silently become a new branch starting at HEAD.
func TestWorktreeNewGuardExistingBranchDeleted(t *testing.T) {
	repo := newGitRepo(t, "wtnew-guard-deleted")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CheckoutNewBranch("doomed")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("doomed"); err != nil {
		t.Fatalf("right-click doomed: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder

	repo.Git("branch", "-D", "doomed")

	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("creating a worktree of a deleted branch succeeded, want the guard's refusal")
	}
	assertNoWorktreeAdd(t, worktreeNewCreateLog(t, h))
	if _, statErr := os.Stat(folder); !os.IsNotExist(statErr) {
		t.Fatalf("the folder exists although the create was refused: %v", statErr)
	}
	// Nothing resurrected the branch: neither a checkout of it nor a new
	// branch of its name starting at HEAD exists.
	if branchExists(t, repo, "doomed") {
		t.Fatal("the deleted branch reappeared — the create must not become a new branch")
	}
}

// A same-named local branch created after the tracking dialog opened refuses
// the create: checking it out as it is would put commits into a worktree the
// user never looked at.
func TestWorktreeNewGuardLocalBranchAppeared(t *testing.T) {
	repo := remoteMenuFixture(t, "wtnew-guard-appeared")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder

	repo.Git("branch", "feature")

	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("creating over a freshly appeared local branch succeeded, want the guard's refusal")
	}
	assertNoWorktreeAdd(t, worktreeNewCreateLog(t, h))
	if _, statErr := os.Stat(folder); !os.IsNotExist(statErr) {
		t.Fatalf("the folder exists although the create was refused: %v", statErr)
	}
	// The appeared branch keeps its own commit: it was never checked out or
	// rewired to track the remote branch.
	if out, err := tryGitCommand(repo.Path(), "config", "--get", "branch.feature.remote"); err == nil {
		t.Fatalf("branch.feature.remote = %q, want the key absent — the appeared branch must stay untouched", strings.TrimSpace(out))
	}
}

// A remote branch moved after the dialog opened refuses the create: the new
// local branch would copy a commit the user never saw.
func TestWorktreeNewGuardRemoteMoved(t *testing.T) {
	repo := remoteMenuFixture(t, "wtnew-guard-remote")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err != nil {
		t.Fatalf("choose New Worktree…: %v", err)
	}
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder

	// The tracking reference moves externally: main's tip is a different
	// commit than feature's in this fixture.
	mainTip := strings.TrimSpace(repo.Git("rev-parse", "main"))
	repo.Git("update-ref", "refs/remotes/origin/feature", mainTip)

	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("creating from a moved remote branch succeeded, want the guard's refusal")
	}
	assertNoWorktreeAdd(t, worktreeNewCreateLog(t, h))
	if _, statErr := os.Stat(folder); !os.IsNotExist(statErr) {
		t.Fatalf("the folder exists although the create was refused: %v", statErr)
	}
	if branchExists(t, repo, "feature") {
		t.Fatal("the tracking branch was created although the create was refused")
	}
}

// --- git's own refusals ---

// A folder that already exists with content is git's refusal, not the
// dialog's: the create fails with git's error and the directory's files are
// exactly as they were.
func TestWorktreeNewFolderExistsRefused(t *testing.T) {
	repo := newGitRepo(t, "wtnew-folder-exists")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	occupied := filepath.Join(t.TempDir(), "occupied")
	if err := os.MkdirAll(occupied, 0o755); err != nil {
		t.Fatalf("mkdir occupied: %v", err)
	}
	if err := os.WriteFile(filepath.Join(occupied, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatalf("write keep.txt: %v", err)
	}

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("occupied-branch")
	h.ui.Frame()
	replaceField(t, h, "Folder", occupied)
	h.ui.Frame()
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("creating into an occupied folder succeeded, want git's refusal")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("refusal = %q, want git's own already exists error", err)
	}
	data, readErr := os.ReadFile(filepath.Join(occupied, "keep.txt"))
	if readErr != nil || string(data) != "keep\n" {
		t.Fatalf("keep.txt = %q (err %v), want the occupied directory untouched", data, readErr)
	}
	entries, readErr := os.ReadDir(occupied)
	if readErr != nil {
		t.Fatalf("read occupied directory: %v", readErr)
	}
	if len(entries) != 1 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("occupied directory holds %v, want exactly keep.txt", names)
	}
}

// A branch checked out in another worktree is refused even when the create
// is invoked directly, bypassing the disabled menu item: the guard re-reads
// the worktree list, and nothing is created.
func TestWorktreeNewCheckedOutElsewhereRefused(t *testing.T) {
	repo, linked := worktreeFixture(t, "wtnew-checked-out", "linked", "topic")
	_ = linked

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("topic"); err != nil {
		t.Fatalf("right-click topic: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("New Worktree…"); err == nil {
		t.Fatal("New Worktree… enabled on a branch checked out in another worktree")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Bypass the menu: open the dialog state as the item would have and
	// submit it directly.
	br := git.Branch{}
	for _, b := range h.app.session.Snapshot().Refs.Branches {
		if b.Name == "topic" {
			br = b
		}
	}
	if br.Name == "" {
		t.Fatal("fixture: branch topic missing from the snapshot")
	}
	h.app.openWorktreeNewExistingDialog(br)
	folder := worktreeNewUI(h.app).folder
	h.app.submitWorktreeNew()
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("creating a worktree of a branch checked out elsewhere succeeded, want the refusal")
	}
	assertNoWorktreeAdd(t, worktreeNewCreateLog(t, h))
	if _, statErr := os.Stat(folder); !os.IsNotExist(statErr) {
		t.Fatalf("the folder exists although the create was refused: %v", statErr)
	}
	if out := repo.Git("worktree", "list", "--porcelain"); strings.Contains(out, folder) {
		t.Fatalf("git lists the refused worktree:\n%s", out)
	}
}

// Spaces and non-ASCII characters in the folder and the branch name carry
// through the whole flow byte-exact.
func TestWorktreeNewSpacesAndUnicode(t *testing.T) {
	repo := newGitRepo(t, "wtnew-unicode")
	tip := repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("Zoë工作")
	h.ui.Frame()
	target := filepath.Join(t.TempDir(), "Zoë 工作")
	replaceField(t, h, "Folder", target)
	h.ui.Frame()
	if err := h.ui.Click("Open the new worktree"); err != nil {
		t.Fatalf("untick Open the new worktree: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the unicode worktree failed: %v", err)
	}
	if out := strings.TrimSpace(runGitCommand(t, target, "rev-parse", "--abbrev-ref", "HEAD")); out != "Zoë工作" {
		t.Fatalf("branch of the unicode worktree = %q, want Zoë工作", out)
	}
	if out := strings.TrimSpace(runGitCommand(t, target, "rev-parse", "HEAD")); out != tip {
		t.Fatalf("commit of the unicode worktree = %q, want %q", out, tip)
	}
}

// Switching repositories while the dialog is open closes it: nothing of the
// previous repository's draft survives.
func TestWorktreeNewDialogClosesOnRepoSwitch(t *testing.T) {
	repo := newGitRepo(t, "wtnew-switch")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	other := newGitRepo(t, "wtnew-switch-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.openRepo(other.StoreRepo())
	h.drain()
	if worktreeNewUI(h.app).open {
		t.Fatal("New Worktree dialog stayed open across the repository switch")
	}
	if hasExactText(h.ui, "New Worktree") {
		t.Fatalf("New Worktree dialog still renders; texts=%q", h.ui.Texts())
	}
}

// Enter in the branch name input submits exactly like the Create button.
func TestWorktreeNewEnterSubmits(t *testing.T) {
	repo := newGitRepo(t, "wtnew-enter")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("enter-branch")
	h.ui.Frame()
	if err := h.ui.Click("Open the new worktree"); err != nil {
		t.Fatalf("untick Open the new worktree: %v", err)
	}
	h.ui.Frame()
	focusField(t, h, "Branch name")
	h.ui.Key(0, ui.KeyEnter)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating via Enter failed: %v", err)
	}
	if !branchExists(t, repo, "enter-branch") {
		t.Fatal("enter-branch was not created by pressing Enter")
	}
}

// The menu-opened New Worktree dialog gates the menu bar exactly like the
// other dialogs: every managed item disables while it is open.
func TestWorktreeNewDialogGatesMenuBar(t *testing.T) {
	repo := newGitRepo(t, "wtnew-gate")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, repo.StoreRepo())
	h.ui.Frame()

	openNewWorktreeFromMenu(t, h, rig)
	assertMenuGateDisabled(t, rig)

	escapeCloses(t, h, func() bool { return !worktreeNewUI(h.app).open })
}

// When the open repository is a linked worktree of a bare main repository,
// the default folder still lands beside the bare main worktree (e.g.
// app.git-feature-bare), not beside the currently open linked checkout.
func TestWorktreeNewBareMainWorktreeDefaultFolder(t *testing.T) {
	src := newGitRepo(t, "wtnew-bare-src")
	src.CommitFile("a.txt", "one\n", "initial commit")

	root := t.TempDir()
	bareDir := filepath.Join(root, "app.git")
	runGitCommand(t, root, "clone", "--bare", src.Path(), bareDir)
	barePath := realPath(t, bareDir)

	linkedDir := filepath.Join(root, "sub", "linked")
	if err := os.MkdirAll(filepath.Dir(linkedDir), 0o755); err != nil {
		t.Fatalf("mkdir linked parent: %v", err)
	}
	runGitCommand(t, bareDir, "worktree", "add", "--", linkedDir, "main")
	linkedPath := realPath(t, linkedDir)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(store.Repo{Kind: store.Local, Path: linkedPath, Name: "linked"})
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading linked checkout of bare repo failed: %v", err)
	}

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("feature/bare")
	h.ui.Frame()

	want := filepath.Join(filepath.Dir(barePath), filepath.Base(barePath)+"-feature-bare")
	if got := worktreeNewUI(h.app).folder; got != want {
		t.Fatalf("default folder for bare main worktree = %q, want %q", got, want)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Switching repositories while a worktree create with Open ticked is still
// in flight discards the late completion: the session stays on the newly
// opened repository and the new worktree is neither opened nor added to the
// repository list.
func TestWorktreeNewLateCreateCompletionIgnoredAfterSwitch(t *testing.T) {
	repo := newGitRepo(t, "wtnew-late-src")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	other := newGitRepo(t, "wtnew-late-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	otherMeta := other.StoreRepo()
	savedOther, err := h.store.Add(otherMeta)
	if err != nil {
		t.Fatalf("add other repo: %v", err)
	}
	before := len(h.store.Repos())

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("late-open")
	h.ui.Frame()

	h.queue.PauseWorkers()
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	createWorker := h.queue.WaitWorker(t)

	// Switch to other while the create worker is still running, then let
	// the worker finish.
	h.queue.ResumeWorkers()
	h.openRepo(savedOther)
	h.queue.ReleaseWorker(createWorker)
	h.drain()

	wantOther := realPath(t, other.Path())
	if got := realPath(t, h.app.session.Meta().Path); got != wantOther {
		t.Fatalf("active repository after late create = %q, want %q", got, wantOther)
	}
	if len(h.store.Repos()) != before {
		t.Fatalf("store entries after late create = %d, want %d unchanged", len(h.store.Repos()), before)
	}
}
