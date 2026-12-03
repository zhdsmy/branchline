package app

// Adding a submodule over a real loopback SSH connection: the server clones
// the URL — a path of the server, not of this Mac — stages .gitmodules and
// the gitlink there, and the sidebar lists the new row. The add itself
// carries the file-transport override for the URL the user typed, exactly
// as a local add does.

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// Over a real loopback SSH connection, adding a submodule with a path of
// the server as the URL clones it on the server: the server's .gitmodules
// records it, the gitlink is staged at mode 160000, and the sidebar's
// Submodules section lists the new row. The folder is the repository name
// of the URL — the disposable directory's base name.
func TestSubmoduleAddLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	sub := srv.InitRepo(t, "sshaddsrc")
	srv.WriteFile(t, sub, "libfile.txt", []byte("lib one\n"))
	srv.RunGit(t, sub, "add", "libfile.txt")
	srv.RunGit(t, sub, "commit", "-q", "-m", "lib one")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	folder := path.Base(sub)
	openAddSubmoduleFromMenu(t, h, rig)
	if !h.ui.HasText("The server clones the URL.") {
		t.Fatalf("SSH server-clone note missing from the dialog; texts=%q", h.ui.Texts())
	}
	h.ui.Type(sub)
	h.ui.Frame()
	mustClick(t, h, "Confirm Add Submodule")
	h.drain()
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the submodule over SSH failed: %v", err)
	}
	if addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog is still open after a successful add; texts=%q", h.ui.Texts())
	}

	gitmodules := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(repo.Path, ".gitmodules")))
	if !strings.Contains(gitmodules, "path = "+folder) {
		t.Fatalf("server .gitmodules = %q, want a section with path = %s", gitmodules, folder)
	}
	if !strings.Contains(gitmodules, "url = "+sub) {
		t.Fatalf("server .gitmodules = %q, want the source url %q recorded", gitmodules, sub)
	}
	if got := srv.RunGit(t, repo.Path, "ls-files", "-s", "--", folder); !strings.HasPrefix(got, "160000 ") {
		t.Fatalf("server staged entry of %s = %q, want a 160000 gitlink", folder, got)
	}
	found := false
	for _, key := range submoduleRowKeys(h) {
		if key == folder {
			found = true
		}
	}
	if !found {
		t.Fatalf("submodule rows = %q, want %s among them", submoduleRowKeys(h), folder)
	}
	if !ranSubmoduleAdd(addSubmoduleActivityLog(t, h)) {
		t.Fatalf("the activity entry holds no git submodule add command; commands %v", addSubmoduleActivityLog(t, h))
	}
}
