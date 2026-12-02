package app

import (
	"slices"
	"strings"
	"testing"
)

// Local Changes in tree view on a configured Linux SSH container (sshlab):
// the folder rows act on exactly the files under their folder — names with
// spaces and non-ASCII bytes included. Stage Folder moves the folder's files
// at every depth into the server's index, Unstage Folder moves them back out
// without disturbing staged files outside the folder, and Discard Folder
// leaves every byte untouched on Cancel and, once confirmed, reverts the
// tracked files under the non-ASCII folder to their HEAD content and deletes
// its untracked file while everything outside the folder keeps its bytes.
func TestConfiguredLinuxChangesTree(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	changesTreeSSHFixture(t, srv, repo.Path)
	srv.WriteFile(t, repo.Path, "other/staged-keep.txt", []byte("keep\n"))
	srv.RunGit(t, repo.Path, "add", "--", "other/staged-keep.txt")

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
		"Unstaged Folder 目录, 3 files",
		"Unstaged Folder other, 1 file",
		"Staged Folder other, 1 file",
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
	for _, path := range []string{"dir with space/first.txt", "dir with space/nested/second.txt", "dir with space/fresh.txt", "other/staged-keep.txt"} {
		if !ctsshStaged(t, srv, repo.Path, path) {
			t.Fatalf("server diff --cached missing %s after Stage Folder; cached=%q",
				path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}
	for _, path := range []string{"目录/one.txt", "目录/two.txt", "目录/fresh.txt", "other/outside.txt"} {
		if ctsshStaged(t, srv, repo.Path, path) {
			t.Fatalf("%s was staged although it is outside the folder; cached=%q",
				path, srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"))
		}
	}
	wantAfterStage := []string{
		"dir with space/first.txt",
		"dir with space/fresh.txt",
		"dir with space/nested/second.txt",
		"other/staged-keep.txt",
	}
	if got := ctsshStagedPaths(t, srv, repo.Path); !slices.Equal(got, wantAfterStage) {
		t.Fatalf("server staged paths after Stage Folder = %q, want %q", got, wantAfterStage)
	}

	if _, ok := treeFolderShown(h, "Staged Folder dir with space, 3 files"); !ok {
		t.Fatalf("the staged copies did not reappear under a staged folder row; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Unstage Folder dir with space")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Unstage Folder error over SSH: %v", err)
	}
	if !ctsshStaged(t, srv, repo.Path, "other/staged-keep.txt") {
		t.Fatal("other/staged-keep.txt was unstaged although it is outside the folder")
	}
	if got := ctsshStagedPaths(t, srv, repo.Path); !slices.Equal(got, []string{"other/staged-keep.txt"}) {
		t.Fatalf("server staged paths after Unstage Folder = %q, want [other/staged-keep.txt]", got)
	}

	// Discard Folder asks first: Cancel leaves every byte untouched, and once
	// confirmed it reverts tracked files under the non-ASCII folder to HEAD
	// and deletes its untracked file.
	beforeStatus := srv.RunGit(t, repo.Path, "status", "--porcelain")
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
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain"); got != beforeStatus {
		t.Fatalf("Cancel altered server status: before=%q after=%q", beforeStatus, got)
	}
	for path, want := range map[string]string{
		"目录/one.txt":   "one\nedited\n",
		"目录/two.txt":   "two\nedited\n",
		"目录/fresh.txt": "fresh-dir\n",
	} {
		if got := string(srv.ReadFile(t, repo.Path, path)); got != want {
			t.Fatalf("Cancel altered server %s: content=%q want %q", path, got, want)
		}
	}

	mustClick(t, h, "Discard Folder 目录")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not reopen; texts=%q", h.ui.Texts())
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
	if remotePathExists(t, srv, repo.Path, "目录/fresh.txt") {
		t.Fatal("untracked 目录/fresh.txt survived Discard Folder")
	}
	for path, want := range map[string]string{
		"dir with space/first.txt":         "first\nedited\n",
		"dir with space/fresh.txt":         "fresh\n",
		"other/outside.txt":                "outside\nedited\n",
		"other/staged-keep.txt":            "keep\n",
		"dir with space/nested/second.txt": "second\nedited\n",
	} {
		if got := string(srv.ReadFile(t, repo.Path, path)); got != want {
			t.Fatalf("server %s outside the folder changed: content=%q want %q", path, got, want)
		}
	}
	if !remotePathExists(t, srv, repo.Path, "dir with space/fresh.txt") {
		t.Fatal("the untracked file inside the spaced folder was deleted although only 目录 was discarded")
	}
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain", "--", "目录"); strings.TrimSpace(got) != "" {
		t.Fatalf("server status under 目录 after Discard Folder = %q, want clean", got)
	}
}
