package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// ctsshOpenRepo opens an SSH repository in a fresh harness on the Local
// Changes page and fails on any snapshot load error, so every test of this
// file starts from a fully loaded server repository.
func ctsshOpenRepo(t *testing.T, repo store.Repo) *testHarness {
	t.Helper()
	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("initial route page = %v, want pageChanges", h.app.route.page)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if !h.app.session.Loaded() {
		t.Fatal("expected SSH session snapshot to be marked loaded")
	}
	return h
}

// ctsshExists reports whether relPath exists on disk inside remoteDir on the
// server, using POSIX sh compatible with GNU and BusyBox.
func ctsshExists(t *testing.T, srv *sshtest.Target, remoteDir, relPath string) bool {
	t.Helper()
	full := remoteDir + "/" + relPath
	out := strings.TrimSpace(srv.RunShell(t,
		"if [ -e "+git.ShellQuote(full)+" ]; then printf present; else printf absent; fi"))
	return out == "present"
}

// ctsshStaged reports whether path differs between HEAD and the index on the
// server — the answer diff --cached gives, because every tracked file has an
// index entry whether or not the user staged it.
func ctsshStaged(t *testing.T, srv *sshtest.Target, remoteDir, path string) bool {
	t.Helper()
	return strings.TrimSpace(srv.RunGit(t, remoteDir, "diff", "--cached", "--name-only", "--", path)) != ""
}

// Over a real loopback SSH connection, typing into the Local Changes filter
// box leaves only the matching files of the server repository in the list,
// and Stage Shown stages exactly the files the filter keeps in view: the
// server's index gains them while the filtered-out file stays out of it.
func TestChangesFilterLoopbackSSHStageShown(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "match-a.txt", []byte("a\n"))
	srv.WriteFile(t, repo.Path, "match-b.txt", []byte("b\n"))
	srv.WriteFile(t, repo.Path, "hidden.txt", []byte("hidden\n"))

	h := ctsshOpenRepo(t, repo)
	if !h.ui.HasText("Unstaged (3)") {
		t.Fatalf("unfiltered count missing; texts=%q", h.ui.Texts())
	}

	typeChangesFilter(t, h, "match")

	if !h.ui.HasText("Unstaged (2 of 3)") {
		t.Fatalf("filtered count missing; texts=%q", h.ui.Texts())
	}
	if !changeRowShown(h, "Unstaged match-a.txt") {
		t.Fatalf("match-a.txt row missing under the filter; texts=%q", h.ui.Texts())
	}
	if changeRowShown(h, "Unstaged hidden.txt") {
		t.Fatal("hidden.txt must be hidden by the filter")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Stage Shown"); !ok {
		t.Fatalf("Stage Shown button missing under the filter; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Stage Shown")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Stage Shown error over SSH: %v", err)
	}
	for _, path := range []string{"match-a.txt", "match-b.txt"} {
		if !ctsshStaged(t, srv, repo.Path, path) {
			t.Fatalf("server diff --cached missing %s after Stage Shown; cached=%q", path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}
	if ctsshStaged(t, srv, repo.Path, "hidden.txt") {
		t.Fatal("hidden.txt reached the server index although the filter hides it")
	}
	if porcelain := srv.RunGit(t, repo.Path, "status", "--porcelain", "--", "hidden.txt"); !strings.HasPrefix(porcelain, "??") {
		t.Fatalf("server hidden.txt porcelain = %q, want an untracked file", porcelain)
	}
}

// changesTreeSSHFixture builds the server working tree the tree-mode SSH
// tests share: a folder whose name carries a space with a nested file, a
// folder with a non-ASCII name, both with tracked edits, and an outside
// folder of its own, everything committed first and then modified.
func changesTreeSSHFixture(t *testing.T, srv *sshtest.Target, repoDir string) {
	t.Helper()
	srv.WriteFile(t, repoDir, "dir with space/first.txt", []byte("first\n"))
	srv.WriteFile(t, repoDir, "dir with space/nested/second.txt", []byte("second\n"))
	srv.WriteFile(t, repoDir, "目录/one.txt", []byte("one\n"))
	srv.WriteFile(t, repoDir, "目录/two.txt", []byte("two\n"))
	srv.WriteFile(t, repoDir, "other/outside.txt", []byte("outside\n"))
	srv.RunGit(t, repoDir, "add", "--",
		"dir with space/first.txt", "dir with space/nested/second.txt",
		"目录/one.txt", "目录/two.txt", "other/outside.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "tracked tree files")
	srv.WriteFile(t, repoDir, "dir with space/first.txt", []byte("first\nedited\n"))
	srv.WriteFile(t, repoDir, "dir with space/nested/second.txt", []byte("second\nedited\n"))
	srv.WriteFile(t, repoDir, "目录/one.txt", []byte("one\nedited\n"))
	srv.WriteFile(t, repoDir, "目录/two.txt", []byte("two\nedited\n"))
	srv.WriteFile(t, repoDir, "other/outside.txt", []byte("outside\nedited\n"))
	srv.WriteFile(t, repoDir, "dir with space/fresh.txt", []byte("fresh\n"))
}

// Over a real loopback SSH connection, the folder rows of the tree view act
// on exactly the files under their folder — names with spaces and non-ASCII
// bytes included: Stage Folder moves the folder's files at every depth into
// the server's index and Unstage Folder moves them back out, while the files
// outside the folder never change their index state.
func TestChangesTreeLoopbackSSHFolderStageUnstage(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	changesTreeSSHFixture(t, srv, repo.Path)

	h := ctsshOpenRepo(t, repo)
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if !h.app.changesView.treeMode {
		t.Fatal("clicking Show as Tree did not switch the view state")
	}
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
		if !ctsshStaged(t, srv, repo.Path, path) {
			t.Fatalf("server diff --cached missing %s after Stage Folder; cached=%q", path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}
	for _, path := range []string{"目录/one.txt", "目录/two.txt", "other/outside.txt"} {
		if ctsshStaged(t, srv, repo.Path, path) {
			t.Fatalf("%s was staged although it is outside the folder; cached=%q", path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}

	// The staged copies reappear under a staged folder row, whose Unstage
	// moves exactly them back out of the index.
	if _, ok := treeFolderShown(h, "Staged Folder dir with space, 3 files"); !ok {
		t.Fatalf("the staged copies did not reappear under a staged folder row; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Unstage Folder dir with space")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Unstage Folder error over SSH: %v", err)
	}
	for _, path := range []string{"dir with space/first.txt", "dir with space/nested/second.txt", "dir with space/fresh.txt"} {
		if ctsshStaged(t, srv, repo.Path, path) {
			t.Fatalf("%s is still in the server index after Unstage Folder; cached=%q", path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}
	staged := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only")
	if strings.TrimSpace(staged) != "" {
		t.Fatalf("server index still holds %q after Unstage Folder, want empty", staged)
	}
}

// Over a real loopback SSH connection, Discard Folder of the non-ASCII
// folder asks first: Cancel leaves every byte on the server untouched, and
// Confirm Discard reverts exactly the tracked files under the folder to
// their HEAD content byte for byte, while everything outside the folder —
// the other folders' edits and the untracked file — survives unchanged.
func TestChangesTreeLoopbackSSHFolderDiscard(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	changesTreeSSHFixture(t, srv, repo.Path)

	h := ctsshOpenRepo(t, repo)
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	mustClick(t, h, "Discard Folder 目录")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Cancel")
	h.ui.Frame()
	if h.ui.HasText("Discard changes?") {
		t.Fatalf("Cancel did not close the confirmation; texts=%q", h.ui.Texts())
	}
	for path, want := range map[string]string{
		"目录/one.txt":               "one\nedited\n",
		"目录/two.txt":               "two\nedited\n",
		"dir with space/first.txt": "first\nedited\n",
	} {
		if got := string(srv.ReadFile(t, repo.Path, path)); got != want {
			t.Fatalf("Cancel altered server %s: content=%q want %q", path, got, want)
		}
	}

	mustClick(t, h, "Discard Folder 目录")
	h.ui.Frame()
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
	// Everything outside the folder keeps its bytes exactly: the edits of the
	// sibling folders and the untracked file inside the spaced folder.
	for path, want := range map[string]string{
		"dir with space/first.txt":         "first\nedited\n",
		"dir with space/nested/second.txt": "second\nedited\n",
		"dir with space/fresh.txt":         "fresh\n",
		"other/outside.txt":                "outside\nedited\n",
	} {
		if got := string(srv.ReadFile(t, repo.Path, path)); got != want {
			t.Fatalf("server %s outside the folder changed: content=%q want %q", path, got, want)
		}
	}
	if !ctsshExists(t, srv, repo.Path, "dir with space/fresh.txt") {
		t.Fatal("the untracked file inside the spaced folder was deleted although only 目录 was discarded")
	}
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain", "--", "目录"); strings.TrimSpace(got) != "" {
		t.Fatalf("server status under 目录 after Discard Folder = %q, want clean", got)
	}
}
