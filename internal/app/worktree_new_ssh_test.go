package app

// The New Worktree dialog over a real loopback SSH connection: the folder
// rules are the server's POSIX ones, a tilde folder is refused inline rather
// than creating a literal "~" directory on the server, Browse… opens the
// server folder browser at the folder's parent with the repository's own
// connection, and an opened new worktree joins the repository list as an SSH
// entry of the same server.

import (
	"path"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/store"
)

// openSSHWorktreeDialog opens the New Worktree dialog of the SSH repository
// through the Repository menu and verifies it is the new-branch mode.
func openSSHWorktreeDialog(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, menuIDNewWorktree)
	h.ui.Frame()
	st := worktreeNewUI(h.app)
	if !st.open || st.mode != ops.WorktreeNewBranch {
		t.Fatalf("dialog open=%v mode=%d, want the new-branch mode; texts=%q", st.open, st.mode, h.ui.Texts())
	}
}

// Over SSH the default folder follows the server's POSIX paths: the main
// checkout's parent joined with the main directory's name, a dash and the
// branch as typed. Creating a new branch checks it out in that server
// directory at the captured commit.
func TestWorktreeNewSSHCreateNewBranch(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openSSHWorktreeDialog(t, h, rig)
	h.ui.Type("serverside")
	h.ui.Frame()
	st := worktreeNewUI(h.app)
	want := path.Join(path.Dir(repo.Path), path.Base(repo.Path)+"-serverside")
	if st.folder != want {
		t.Fatalf("default SSH folder = %q, want %q", st.folder, want)
	}
	if strings.Contains(st.folder, "~") {
		t.Fatalf("default SSH folder = %q, want no tilde — the server receives it literally", st.folder)
	}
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
		t.Fatalf("creating the SSH worktree failed: %v", err)
	}
	// The directory exists on the server with the new branch checked out.
	if out := srv.RunShell(t, "test -d "+git.ShellQuote(folder)+" && echo present || echo absent"); strings.TrimSpace(out) != "present" {
		t.Fatalf("server directory of the new worktree = %q, want present", out)
	}
	if out := strings.TrimSpace(srv.RunGit(t, folder, "rev-parse", "--abbrev-ref", "HEAD")); out != "serverside" {
		t.Fatalf("branch of the new server worktree = %q, want serverside", out)
	}
	tip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	if out := strings.TrimSpace(srv.RunGit(t, folder, "rev-parse", "HEAD")); out != tip {
		t.Fatalf("commit of the new server worktree = %q, want %q", out, tip)
	}
	// The sidebar's Worktrees section lists the new server checkout.
	keys := worktreeRowKeys(h)
	found := false
	for _, key := range keys {
		if key == folder {
			found = true
		}
	}
	if !found {
		t.Fatalf("worktree rows = %q, want the new server checkout %q among them", keys, folder)
	}
}

// Over SSH the tracking mode creates the local branch on the server with
// its upstream wired to the remote branch.
func TestWorktreeNewSSHCreateTracking(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	bare := srv.InitBareRepo(t, "bare")
	srv.RunGit(t, repo.Path, "remote", "add", "origin", bare)
	srv.RunGit(t, repo.Path, "push", "-q", "origin", "HEAD:refs/heads/feature")
	srv.RunGit(t, repo.Path, "fetch", "-q", "origin")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if _, ok := h.ui.Find("origin/feature"); !ok {
		t.Fatalf("origin/feature missing from the sidebar over SSH; texts=%q", h.ui.Texts())
	}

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
		t.Fatalf("creating the tracking worktree over SSH failed: %v", err)
	}
	if out := strings.TrimSpace(srv.RunGit(t, folder, "rev-parse", "--abbrev-ref", "HEAD")); out != "feature" {
		t.Fatalf("branch of the server worktree = %q, want feature", out)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "config", "--get", "branch.feature.remote")); out != "origin" {
		t.Fatalf("branch.feature.remote on the server = %q, want origin", out)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "config", "--get", "branch.feature.merge")); out != "refs/heads/feature" {
		t.Fatalf("branch.feature.merge on the server = %q, want refs/heads/feature", out)
	}
}

// A tilde folder is refused inline — the server would receive it as a
// literal directory name, since nothing expands it there — and submitting
// is impossible: the repository directory never grows a "~" entry.
func TestWorktreeNewSSHFolderTildeRefused(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openSSHWorktreeDialog(t, h, rig)
	h.ui.Type("tildebranch")
	h.ui.Frame()
	replaceField(t, h, "Folder", "~/wtnew-tilde")
	h.ui.Frame()

	if !h.ui.HasText("Use an absolute path on the server.") {
		t.Fatalf("tilde folder problem not shown; texts=%q", h.ui.Texts())
	}
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with a tilde folder = %+v, want disabled", btn)
	}
	// Pressing the disabled button anyway changes nothing on the server.
	_ = h.ui.Click("Confirm New Worktree")
	h.drain()
	if out := srv.RunShell(t, "test -e "+git.ShellQuote(repo.Path+"/~")+" && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("a literal ~ directory exists in the server repository = %q, want absent", out)
	}
	if out := srv.RunShell(t, "test -e ~/wtnew-tilde && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("a tilde worktree exists on the server = %q, want absent", out)
	}

	// A relative folder is refused the same way.
	replaceField(t, h, "Folder", "relative/folder")
	h.ui.Frame()
	if !h.ui.HasText("Use an absolute path on the server.") {
		t.Fatalf("relative folder problem not shown; texts=%q", h.ui.Texts())
	}
	if btn, ok := worktreeNewConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Create with a relative folder = %+v, want disabled", btn)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Browse… of an SSH repository opens the server folder browser floating over
// the visible New Worktree dialog at the folder's parent directory with the
// repository's own connection — host, user, port and identity. While open,
// the browser owns Enter, Cmd+Enter and Escape (never submitting or closing
// the dialog underneath), Escape leaves the dialog and its draft intact, and
// choosing a folder writes back only the path joined with the folder's last
// segment.
func TestWorktreeNewSSHBrowseWritesFolder(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	parent := path.Dir(repo.Path)
	chosen := parent + "/chosen"
	srv.RunShell(t, "mkdir -p -- "+git.ShellQuote(chosen))

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openSSHWorktreeDialog(t, h, rig)
	h.ui.Type("browse-me")
	h.ui.Frame()
	beforeFolder := worktreeNewUI(h.app).folder
	baseName := path.Base(beforeFolder)

	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	sshBrowseAssertListed(t, h)

	// The browser floats over the visible dialog: both modals render and
	// count once each against the menu gate.
	if !hasExactText(h.ui, "New Worktree") {
		t.Fatalf("New Worktree dialog title missing while browser is open; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("Folder"); !ok {
		t.Fatalf("Folder input missing while browser is open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Choose Folder") {
		t.Fatalf("browser title missing; texts=%q", h.ui.Texts())
	}
	if !h.app.dialogOpen || framedDialogs != 2 {
		t.Fatalf("with browser over New Worktree: dialogOpen=%v framedDialogs=%d, want true and 2", h.app.dialogOpen, framedDialogs)
	}
	assertMenuGateDisabled(t, rig)

	st := sshBrowseStateOf(h)
	if st.host != repo.Host || st.user != repo.User || st.port != repo.Port {
		t.Fatalf("browser connects to %s@%s:%d, want the repository's %s@%s:%d",
			st.user, st.host, st.port, repo.User, repo.Host, repo.Port)
	}
	if st.identity != repo.Identity {
		t.Fatalf("browser identity = %q, want the repository's %q", st.identity, repo.Identity)
	}
	if st.current != parent {
		t.Fatalf("browser opened at %q, want the folder's parent %q", st.current, parent)
	}

	// Highlight and Enter the chosen subfolder: Enter belongs to the browser,
	// not to the New Worktree dialog underneath.
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if st := sshBrowseStateOf(h); st.highlight < 0 || st.folders[st.highlight] != "chosen" {
		t.Fatalf("highlight = %d of %q, want the chosen row first", st.highlight, st.folders)
	}
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if !worktreeNewUI(h.app).open {
		t.Fatal("Enter in the browser submitted or closed the New Worktree dialog underneath")
	}
	if st := sshBrowseStateOf(h); !st.open || st.current != chosen {
		t.Fatalf("browser after Enter: open=%v current=%q, want open at %q", st.open, st.current, chosen)
	}

	// Escape closes only the browser; the New Worktree dialog and its draft
	// remain untouched.
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if sshBrowseStateOf(h).open {
		t.Fatal("Escape did not close the folder browser")
	}
	if !worktreeNewUI(h.app).open {
		t.Fatal("Escape closed the New Worktree dialog along with the browser")
	}
	if got := worktreeNewUI(h.app).name; got != "browse-me" {
		t.Fatalf("branch name after browser Escape = %q, want browse-me unchanged", got)
	}
	if got := worktreeNewUI(h.app).folder; got != beforeFolder {
		t.Fatalf("folder after browser Escape = %q, want %q unchanged", got, beforeFolder)
	}
	if !h.app.dialogOpen || framedDialogs != 1 {
		t.Fatalf("after closing browser over New Worktree: dialogOpen=%v framedDialogs=%d, want true and 1", h.app.dialogOpen, framedDialogs)
	}

	// Reopen the browser, enter chosen, and confirm with Cmd+Enter: only the
	// folder updates, preserving its last segment.
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("reopen Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	sshBrowseAssertListed(t, h)
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if st := sshBrowseStateOf(h); st.current != chosen {
		t.Fatalf("browser path on reopen after Enter = %q, want %q", st.current, chosen)
	}
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	if sshBrowseStateOf(h).open {
		t.Fatal("browser stayed open after the answer")
	}
	if !worktreeNewUI(h.app).open {
		t.Fatal("New Worktree dialog closed when the browser answered")
	}

	want := chosen + "/" + baseName
	if got := worktreeNewUI(h.app).folder; got != want {
		t.Fatalf("folder after choosing = %q, want %q", got, want)
	}
	// The branch draft is exactly as typed: only the folder moved.
	if got := worktreeNewUI(h.app).name; got != "browse-me" {
		t.Fatalf("branch name after choosing = %q, want browse-me unchanged", got)
	}
	// Choosing a parent folder counts as editing the folder, so further
	// branch typing leaves the chosen folder alone.
	focusField(t, h, "Branch name")
	h.ui.Type("-more")
	h.ui.Frame()
	if got := worktreeNewUI(h.app).folder; got != want {
		t.Fatalf("folder changed after typing more branch name: got %q, want %q", got, want)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Opening the new worktree after the create — the checkbox stays ticked —
// saves and opens it as an SSH repository of the same server: host, user,
// port and identity are those of the repository the dialog belonged to.
func TestWorktreeNewSSHOpenNewEntry(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = srv

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	before := len(h.store.Repos())

	openSSHWorktreeDialog(t, h, rig)
	h.ui.Type("opened")
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the SSH worktree failed: %v", err)
	}
	meta := h.app.session.Meta()
	if meta.Kind != store.SSH {
		t.Fatalf("opened repository kind = %q, want SSH", meta.Kind)
	}
	if meta.Host != repo.Host || meta.User != repo.User || meta.Port != repo.Port {
		t.Fatalf("opened repository connects to %s@%s:%d, want the source repository's %s@%s:%d",
			meta.User, meta.Host, meta.Port, repo.User, repo.Host, repo.Port)
	}
	if meta.Identity != repo.Identity {
		t.Fatalf("opened repository identity = %q, want the source repository's %q", meta.Identity, repo.Identity)
	}
	if meta.Path != folder {
		t.Fatalf("opened repository path = %q, want the new worktree %q", meta.Path, folder)
	}
	if len(h.store.Repos()) != before+1 {
		t.Fatalf("store entries = %d, want %d", len(h.store.Repos()), before+1)
	}
	entries := 0
	for _, r := range h.store.Repos() {
		if r.Kind == store.SSH && r.Path == folder {
			entries++
		}
	}
	if entries != 1 {
		t.Fatalf("store SSH entries at %q = %d, want exactly 1", folder, entries)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened worktree failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.Branch; got != "opened" {
		t.Fatalf("opened repository branch = %q, want opened", got)
	}
}
