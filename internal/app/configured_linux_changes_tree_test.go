package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clctStaged reports whether path differs between HEAD and the index on the
// server — the answer diff --cached gives, because every tracked file has an
// index entry whether or not the user staged it.
func clctStaged(t *testing.T, srv *sshtest.Target, remoteDir, path string) bool {
	t.Helper()
	return strings.TrimSpace(srv.RunGit(t, remoteDir, "diff", "--cached", "--name-only", "--", path)) != ""
}

// clctExists reports whether relPath exists on disk inside remoteDir on the
// server, using POSIX sh compatible with GNU and BusyBox.
func clctExists(t *testing.T, srv *sshtest.Target, remoteDir, relPath string) bool {
	t.Helper()
	full := remoteDir + "/" + relPath
	out := strings.TrimSpace(srv.RunShell(t,
		"if [ -e "+git.ShellQuote(full)+" ]; then printf present; else printf absent; fi"))
	return out == "present"
}

// Local Changes in tree view on a configured Linux SSH container (sshlab):
// the folder rows act on exactly the files under their folder — names with
// spaces and non-ASCII bytes included. Stage Folder moves the folder's files
// at every depth into the server's index, Unstage Folder moves them back
// out, and Discard Folder, once confirmed, reverts the tracked files under
// the non-ASCII folder to their HEAD content byte for byte while everything
// outside the folder keeps its bytes exactly.
func TestConfiguredLinuxChangesTree(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	srv.WriteFile(t, repo.Path, "dir with space/first.txt", []byte("first\n"))
	srv.WriteFile(t, repo.Path, "dir with space/nested/second.txt", []byte("second\n"))
	srv.WriteFile(t, repo.Path, "目录/one.txt", []byte("one\n"))
	srv.WriteFile(t, repo.Path, "目录/two.txt", []byte("two\n"))
	srv.WriteFile(t, repo.Path, "other/outside.txt", []byte("outside\n"))
	srv.RunGit(t, repo.Path, "add", "--",
		"dir with space/first.txt", "dir with space/nested/second.txt",
		"目录/one.txt", "目录/two.txt", "other/outside.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "tracked tree files")
	srv.WriteFile(t, repo.Path, "dir with space/first.txt", []byte("first\nedited\n"))
	srv.WriteFile(t, repo.Path, "dir with space/nested/second.txt", []byte("second\nedited\n"))
	srv.WriteFile(t, repo.Path, "目录/one.txt", []byte("one\nedited\n"))
	srv.WriteFile(t, repo.Path, "目录/two.txt", []byte("two\nedited\n"))
	srv.WriteFile(t, repo.Path, "other/outside.txt", []byte("outside\nedited\n"))
	srv.WriteFile(t, repo.Path, "dir with space/fresh.txt", []byte("fresh\n"))

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if h.app.route.page != pageChanges {
		t.Fatalf("initial route page = %v, want pageChanges", h.app.route.page)
	}

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	for _, label := range []string{
		"Unstaged Folder dir with space, 3 files",
		"Unstaged Folder 目录, 2 files",
		"Unstaged Folder other, 1 file",
	} {
		if _, ok := treeFolderShown(h, label); !ok {
			t.Fatalf("folder row %q missing in tree mode; texts=%q", label, h.ui.Texts())
		}
	}

	mustClick(t, h, "Stage Folder dir with space")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Stage Folder error over SSH: %v", err)
	}
	for _, path := range []string{"dir with space/first.txt", "dir with space/nested/second.txt", "dir with space/fresh.txt"} {
		if !clctStaged(t, srv, repo.Path, path) {
			t.Fatalf("server diff --cached missing %s after Stage Folder; cached=%q",
				path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}
	for _, path := range []string{"目录/one.txt", "目录/two.txt", "other/outside.txt"} {
		if clctStaged(t, srv, repo.Path, path) {
			t.Fatalf("%s was staged although it is outside the folder; cached=%q",
				path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}

	if _, ok := treeFolderShown(h, "Staged Folder dir with space, 3 files"); !ok {
		t.Fatalf("the staged copies did not reappear under a staged folder row; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Unstage Folder dir with space")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Unstage Folder error over SSH: %v", err)
	}
	if got := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); strings.TrimSpace(got) != "" {
		t.Fatalf("server index still holds %q after Unstage Folder, want empty", got)
	}

	// Discard Folder asks first; once confirmed it reverts exactly the files
	// under the non-ASCII folder to HEAD, byte for byte.
	mustClick(t, h, "Discard Folder 目录")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Confirm Discard")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Discard Folder error over SSH: %v", err)
	}
	for path, want := range map[string]string{
		"目录/one.txt": "one\n",
		"目录/two.txt": "two\n",
	} {
		if got := string(srv.ReadFile(t, repo.Path, path)); got != want {
			t.Fatalf("server %s not reverted to HEAD after Discard Folder: content=%q want %q", path, got, want)
		}
	}
	for path, want := range map[string]string{
		"dir with space/first.txt":         "first\nedited\n",
		"dir with space/fresh.txt":         "fresh\n",
		"other/outside.txt":                "outside\nedited\n",
		"dir with space/nested/second.txt": "second\nedited\n",
	} {
		if got := string(srv.ReadFile(t, repo.Path, path)); got != want {
			t.Fatalf("server %s outside the folder changed: content=%q want %q", path, got, want)
		}
	}
	if !clctExists(t, srv, repo.Path, "dir with space/fresh.txt") {
		t.Fatal("the untracked file inside the spaced folder was deleted although only 目录 was discarded")
	}
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain", "--", "目录"); strings.TrimSpace(got) != "" {
		t.Fatalf("server status under 目录 after Discard Folder = %q, want clean", got)
	}
}
