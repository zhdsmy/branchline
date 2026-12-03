package app

// Adding a submodule on a configured Linux SSH container (sshlab): one
// successful add stages .gitmodules and the gitlink on the server and lists
// the row in the sidebar, and one failing add — a URL that is not a
// repository on the server — keeps the dialog open with git's error and
// leaves the server's .gitmodules, index and working tree untouched. The
// test skips without the container; the reviewer runs it there.

import (
	"path"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

func TestConfiguredLinuxSubmoduleAdd(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	sub := srv.InitRepo(t, "linuxaddsrc")
	srv.WriteFile(t, sub, "libfile.txt", []byte("lib one\n"))
	srv.RunGit(t, sub, "add", "libfile.txt")
	srv.RunGit(t, sub, "commit", "-q", "-m", "lib one")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSSHRepoThroughSwitcher(t, h, repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// The successful add: the server clones its own path.
	folder := path.Base(sub)
	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(sub)
	h.ui.Frame()
	mustClick(t, h, "Confirm Add Submodule")
	h.drain()
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the submodule on the Linux container failed: %v", err)
	}
	if addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog is still open after the successful add; texts=%q", h.ui.Texts())
	}
	gitmodules := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(repo.Path, ".gitmodules")))
	if !strings.Contains(gitmodules, "path = "+folder) {
		t.Fatalf("server .gitmodules = %q, want a section with path = %s", gitmodules, folder)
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

	// The failing add: a path of the server that holds no repository. The
	// dialog stays open with git's error, and the repository is untouched.
	gitmodulesBefore := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(repo.Path, ".gitmodules")))
	lsFilesBefore := srv.RunGit(t, repo.Path, "ls-files", "-s")
	missing := repo.Path + "-missing"

	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(missing)
	h.ui.Frame()
	mustClick(t, h, "Confirm Add Submodule")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("adding a nonexistent repository on the Linux container succeeded")
	}
	if !addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog closed although the add failed; texts=%q", h.ui.Texts())
	}
	showsFatal := false
	for _, text := range h.ui.Texts() {
		if strings.Contains(text, "fatal") {
			showsFatal = true
		}
	}
	if !showsFatal {
		t.Fatalf("git's error is not shown in the dialog; texts=%q", h.ui.Texts())
	}
	if got := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(repo.Path, ".gitmodules"))); got != gitmodulesBefore {
		t.Fatalf("server .gitmodules changed through the failed add: before %q after %q", gitmodulesBefore, got)
	}
	if got := srv.RunGit(t, repo.Path, "ls-files", "-s"); got != lsFilesBefore {
		t.Fatalf("the server index changed through the failed add:\nbefore %q\nafter  %q", lsFilesBefore, got)
	}
	folderName := path.Base(missing)
	if out := srv.RunShell(t, "test -e "+git.ShellQuote(path.Join(repo.Path, folderName))+" && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("the folder %q exists on the server although the add failed: %q", folderName, out)
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}
