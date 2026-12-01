package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Confirming Discard Folder while the validating status read fails reports
// the error and changes nothing under the folder: the tracked files keep
// their edits byte for byte and the untracked file is not deleted.
func TestChangesFolderDiscardStatusReadFailure(t *testing.T) {
	repo := treeActionsRepo(t, "folddisc-status")
	repo.WriteFile("app/fresh.txt", "fresh\n")
	h := openTreeActionsHarness(t, repo)

	mustClick(t, h, "Discard Folder app")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	injected := fmt.Errorf("injected status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	wantStatus := repo.Git("status", "--porcelain")

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "discard validation failed") {
		t.Fatalf("folder discard error = %v, want the validation failure", err)
	}
	if !h.ui.HasText("discard validation failed") {
		t.Fatalf("validation failure not visible in the page; texts=%q", h.ui.Texts())
	}
	assertFileBytes(t, repo, "app/one.txt", "one\nedited\n")
	assertFileBytes(t, repo, "app/nested/two.txt", "two\nedited\n")
	assertFileBytes(t, repo, "app/fresh.txt", "fresh\n")
	if got := repo.Git("status", "--porcelain"); got != wantStatus {
		t.Fatalf("status changed despite the failed validation: before %q after %q", wantStatus, got)
	}
}

// A file of the folder staged externally between the question and its
// confirmation is a status the user never saw: the discard refuses, naming
// the file that no longer reads as unstaged, and nothing under the folder
// changes.
func TestChangesFolderDiscardExternallyChangedFile(t *testing.T) {
	repo := treeActionsRepo(t, "folddisc-external")
	repo.WriteFile("app/fresh.txt", "fresh\n")
	h := openTreeActionsHarness(t, repo)

	mustClick(t, h, "Discard Folder app")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	// The captured rows go stale before the confirmation: app/one.txt is now
	// staged instead of a plain unstaged modification.
	repo.Git("add", "--", "app/one.txt")

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "no longer unstaged") {
		t.Fatalf("folder discard error = %v, want the stale-row refusal", err)
	}
	if !h.ui.HasText("no longer unstaged") {
		t.Fatalf("the refusal is not visible in the page; texts=%q", h.ui.Texts())
	}
	// The staged file keeps both its edit and its new index entry, the other
	// files of the folder exactly what they were.
	assertFileBytes(t, repo, "app/one.txt", "one\nedited\n")
	if got := readWorktreeFile(t, repo, "app/nested/two.txt"); got != "two\nedited\n" {
		t.Fatalf("app/nested/two.txt reverted despite the refusal: %q", got)
	}
	assertFileBytes(t, repo, "app/fresh.txt", "fresh\n")
	status := repo.Git("status", "--porcelain")
	if !strings.Contains(status, "M  app/one.txt") {
		t.Fatalf("the external stage was undone despite the refusal: status %q", status)
	}
	if !strings.Contains(status, " M app/nested/two.txt") {
		t.Fatalf("app/nested/two.txt was staged or reverted despite the refusal: status %q", status)
	}
}

// When an untracked subdirectory stands in the place of a file the discard
// would restore, the discard refuses before touching anything: the guard's
// refusal surfaces, the untracked content inside survives, and no file of
// the folder is reverted or deleted.
func TestChangesFolderDiscardRefusesUntrackedSubdirectory(t *testing.T) {
	repo := newGitRepo(t, "folddisc-obstruct")
	repo.CommitFile("box/gone.txt", "gone\n", "add gone")
	repo.CommitFile("box/keep.txt", "keep\n", "add keep")
	repo.WriteFile("box/keep.txt", "keep\nedited\n")
	if err := os.Remove(filepath.Join(repo.Path(), "box/gone.txt")); err != nil {
		t.Fatalf("remove box/gone.txt: %v", err)
	}
	// An untracked file inside a directory at the deleted file's place: the
	// directory blocks the restore checkout would have to do.
	repo.WriteFile("box/gone.txt/inner.txt", "untracked work\n")

	h := openTreeActionsHarness(t, repo)
	mustClick(t, h, "Discard Folder box")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}
	wantStatus := repo.Git("status", "--porcelain")

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "refusing to write the working tree") {
		t.Fatalf("folder discard error = %v, want the obstruction refusal", err)
	}
	if !strings.Contains(err.Error(), "box/gone.txt") {
		t.Fatalf("the refusal does not name the obstructed path: %v", err)
	}
	if !h.ui.HasText("refusing to write the working tree") {
		t.Fatalf("the refusal is not visible in the page; texts=%q", h.ui.Texts())
	}
	assertFileBytes(t, repo, "box/gone.txt/inner.txt", "untracked work\n")
	assertFileBytes(t, repo, "box/keep.txt", "keep\nedited\n")
	if got := repo.Git("status", "--porcelain"); got != wantStatus {
		t.Fatalf("status changed despite the obstruction refusal: before %q after %q", wantStatus, got)
	}
}

// Over loopback SSH the folder discard's validation protects the server
// repository the same way: a failed validating status read reports the
// error, and the folder's tracked edits and untracked file on the server
// are exactly as they were.
func TestChangesFolderDiscardStatusReadFailureLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}

	srv.WriteFile(t, repo.Path, "app/one.txt", []byte("one\n"))
	srv.WriteFile(t, repo.Path, "app/nested/two.txt", []byte("two\n"))
	srv.RunGit(t, repo.Path, "add", "--", "app")
	srv.RunGit(t, repo.Path, "commit", "-qm", "add app folder")
	srv.WriteFile(t, repo.Path, "app/one.txt", []byte("one\nedited\n"))
	srv.WriteFile(t, repo.Path, "app/nested/two.txt", []byte("two\nedited\n"))
	srv.WriteFile(t, repo.Path, "app/fresh.txt", []byte("fresh\n"))
	h.app.session.Reload()
	h.drain()

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	mustClick(t, h, "Discard Folder app")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	injected := fmt.Errorf("injected SSH status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	wantStatus := srv.RunGit(t, repo.Path, "status", "--porcelain")

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "discard validation failed") {
		t.Fatalf("SSH folder discard error = %v, want the validation failure", err)
	}
	if !h.ui.HasText("discard validation failed") {
		t.Fatalf("validation failure not visible in the page; texts=%q", h.ui.Texts())
	}
	if got := string(srv.ReadFile(t, repo.Path, "app/one.txt")); got != "one\nedited\n" {
		t.Fatalf("SSH app/one.txt reverted despite the failed validation: %q", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "app/nested/two.txt")); got != "two\nedited\n" {
		t.Fatalf("SSH app/nested/two.txt reverted despite the failed validation: %q", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "app/fresh.txt")); got != "fresh\n" {
		t.Fatalf("SSH app/fresh.txt deleted despite the failed validation: %q", got)
	}
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain"); got != wantStatus {
		t.Fatalf("SSH status changed despite the failed validation: before %q after %q", wantStatus, got)
	}
}
