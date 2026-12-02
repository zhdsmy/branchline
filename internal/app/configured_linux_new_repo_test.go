package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// newRepoLinuxHeadState answers born or unborn for HEAD of the server
// repository at dir, without failing the test when HEAD does not resolve.
func newRepoLinuxHeadState(t *testing.T, srv *sshtest.Target, dir string) string {
	t.Helper()
	return strings.TrimSpace(srv.RunShell(t,
		"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(dir)+
			" rev-parse --verify --quiet HEAD >/dev/null 2>&1 && printf born || printf unborn"))
}

// Creating a repository on a configured Linux SSH container (sshlab) through
// the New Repository dialog's SSH Server form runs git init on the server
// inside a parent folder whose name holds a space and non-ASCII letters: the
// new repository has its .git, HEAD is the unborn main symbolic reference
// with no commits, and it opens as an SSH repository stored at the server's
// absolute working tree root. A name already in use is refused inside the
// dialog without touching the existing folder's files or writing a .git.
func TestConfiguredLinuxNewRepository(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)

	// The server folder's own name carries a space and non-ASCII letters.
	parentBase := srv.TempDir(t, "newrepo-linux-parent")
	parent := parentBase + "/code 数据"
	srv.RunShell(t, "mkdir -p -- "+git.ShellQuote(parent))

	h := newTestApp(t)
	closeSync(t, h)
	openNewRepoDialog(t, h)
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	replaceField(t, h, "Server Folder", srv.Address(parent))
	replaceField(t, h, "Name", "srv fresh")
	clickCreateNewRepo(t, h)

	st := h.app.newRepoUI()
	if st.open {
		t.Fatalf("dialog stayed open after the server create; err %q", st.err)
	}
	target := parent + "/srv fresh"
	if !remotePathExists(t, srv, target, ".git") {
		t.Fatalf("the server has no .git at %s", target)
	}
	if got := srv.RunGit(t, target, "symbolic-ref", "HEAD"); got != "refs/heads/main" {
		t.Fatalf("server HEAD = %q, want refs/heads/main", got)
	}
	if got := newRepoLinuxHeadState(t, srv, target); got != "unborn" {
		t.Fatalf("new repository HEAD state = %q, want unborn (no commits)", got)
	}

	if !h.app.session.HasRepo() {
		t.Fatal("no repository open after the server create")
	}
	meta := h.app.session.Meta()
	if meta.Kind != store.SSH {
		t.Fatalf("session kind = %q, want ssh", meta.Kind)
	}
	if meta.Path != target {
		t.Fatalf("session path = %q, want the server's absolute root %q", meta.Path, target)
	}
	if strings.HasPrefix(meta.Path, "~") || !strings.HasPrefix(meta.Path, "/") {
		t.Fatalf("stored path %q is not absolute", meta.Path)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("snapshot of the server repository failed to load: %v", err)
	}
	snap := h.app.session.Snapshot()
	if snap.Status.Head != "" || snap.Status.Branch != "main" {
		t.Fatalf("session status = head %q branch %q, want unborn main", snap.Status.Head, snap.Status.Branch)
	}
	repos := h.store.Repos()
	if len(repos) != 1 || repos[0].Kind != store.SSH || repos[0].Path != target {
		t.Fatalf("store repos = %+v, want one SSH entry at %q", repos, target)
	}
	if repos[0].Host != srv.Host || repos[0].User != srv.User || repos[0].Port != srv.Port {
		t.Fatalf("stored login = %s@%s:%d, want %s@%s:%d", repos[0].User, repos[0].Host, repos[0].Port, srv.User, srv.Host, srv.Port)
	}
	if repos[0].Name != "srv fresh" {
		t.Fatalf("stored name = %q, want srv fresh", repos[0].Name)
	}

	// A folder already holding the name is never initialized into: the create
	// is refused inside the dialog, the existing file survives byte-identical
	// and no .git appears, and nothing new is saved or opened.
	srv.WriteFile(t, parent, "taken/sentinel.txt", []byte("keep me\n"))
	openNewRepoDialog(t, h)
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment for the collision: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	replaceField(t, h, "Server Folder", srv.Address(parent))
	replaceField(t, h, "Name", "taken")
	clickCreateNewRepo(t, h)

	st = h.app.newRepoUI()
	if !st.open {
		t.Fatal("dialog closed when the name existed")
	}
	if st.busy {
		t.Fatal("dialog stayed busy after the refused create")
	}
	if !strings.Contains(st.err, `a file or folder named "taken" already exists`) {
		t.Fatalf("error = %q, want the collision named", st.err)
	}
	if !h.ui.HasText(st.err) {
		t.Fatalf("error not visible in the dialog; texts=%q", h.ui.Texts())
	}
	if got := string(srv.ReadFile(t, parent, "taken/sentinel.txt")); got != "keep me\n" {
		t.Fatalf("sentinel after the refused create = %q, want intact", got)
	}
	if remotePathExists(t, srv, parent, "taken/.git") {
		t.Fatal("the refused create wrote a .git into the existing folder")
	}
	if repos := h.store.Repos(); len(repos) != 1 {
		t.Fatalf("store after the refused create = %+v, want still the one entry", repos)
	}
	if got := h.app.session.Meta().Path; got != target {
		t.Fatalf("session path after the refused create = %q, want the first repository %q", got, target)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}
