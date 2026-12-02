package app

import (
	"strings"
	"testing"
)

// File Reset on a configured Linux SSH container (sshlab): through the real
// context menu of the commit detail's file row, Reset File to State at
// Commit puts exactly the commit's version into the server's working tree
// and index, Reset File to State Before Commit restores the first parent's
// version — deleting the file the commit added — and Cancel writes nothing.
func TestConfiguredLinuxFileReset(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// Linear history on the server: a.txt is modified in three commits, the
	// last one also adding z.txt.
	remoteCommitFile(t, srv, repo.Path, "a.txt", "v1\n", "a v1")
	c2 := remoteCommitFile(t, srv, repo.Path, "a.txt", "v2\n", "a v2")
	c3 := remoteCommitFile(t, srv, repo.Path, "a.txt", "v3\n", "a v3")
	srv.WriteFile(t, repo.Path, "a.txt", []byte("v4\n"))
	srv.WriteFile(t, repo.Path, "z.txt", []byte("z\n"))
	srv.RunGit(t, repo.Path, "add", "--", "a.txt", "z.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "a v4 with z")
	c4 := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	zBlob := cldlServerCommitBlob(t, srv, repo.Path, "HEAD", "z.txt")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()

	// Cancel first: not one byte of the server's working tree or index
	// moves, and HEAD stays at the tip.
	chooseFileReset(t, h, c3, "a v3", "a.txt",
		"Reset File to State at Commit…", "Reset File to State at Commit")
	if !hasExactText(h.ui, "a.txt will be reset to its state in "+short7(c3)+".") {
		t.Fatalf("SSH dialog missing the outcome line; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()
	if hasExactText(h.ui, "Reset File to State at Commit") {
		t.Fatal("SSH reset dialog still open after Cancel")
	}
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != "v4\n" {
		t.Fatalf("server a.txt changed by the canceled reset: %q", got)
	}
	if got, want := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"), cldlServerCommitBlob(t, srv, repo.Path, c4, "a.txt"); got != want {
		t.Fatalf("server index a.txt changed by the canceled reset: %q, want %q", got, want)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c4 {
		t.Fatalf("server HEAD moved by the canceled reset: %q, want %q", got, c4)
	}

	// Reset at commit: the working tree and the index carry exactly the
	// commit's version, z.txt is untouched, and HEAD does not move.
	chooseFileReset(t, h, c3, "a v3", "a.txt",
		"Reset File to State at Commit…", "Reset File to State at Commit")
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH reset at commit failed: %v", err)
	}
	if got, want := cldlServerFileHash(t, srv, repo.Path, "a.txt"), cldlServerCommitBlob(t, srv, repo.Path, c3, "a.txt"); got != want {
		t.Fatalf("server worktree a.txt after at-reset blob = %q, want the version of c3 %q", got, want)
	}
	if got, want := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"), cldlServerCommitBlob(t, srv, repo.Path, c3, "a.txt"); got != want {
		t.Fatalf("server index a.txt after at-reset blob = %q, want the version of c3 %q", got, want)
	}
	if got := string(srv.ReadFile(t, repo.Path, "z.txt")); got != "z\n" {
		t.Fatalf("server z.txt changed by the at-reset: %q", got)
	}
	if got := cldlServerIndexBlob(t, srv, repo.Path, "z.txt"); got != zBlob {
		t.Fatalf("server index z.txt changed by the at-reset: %q, want %q", got, zBlob)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c4 {
		t.Fatalf("server HEAD moved by the at-reset: %q, want %q", got, c4)
	}

	// Reset before commit: the file is restored to the first parent's
	// version — v2 for the commit that wrote v3 — in both the working tree
	// and the index.
	chooseFileReset(t, h, c3, "a v3", "a.txt",
		"Reset File to State Before Commit…", "Reset File to State Before Commit")
	if !hasExactText(h.ui, "a.txt will be reset to its state in "+short7(c2)+".") {
		t.Fatalf("SSH before-reset dialog names the wrong revision; texts=%q", h.ui.Texts())
	}
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH reset before commit failed: %v", err)
	}
	if got, want := cldlServerFileHash(t, srv, repo.Path, "a.txt"), cldlServerCommitBlob(t, srv, repo.Path, c2, "a.txt"); got != want {
		t.Fatalf("server worktree a.txt after before-reset blob = %q, want the first parent's version %q", got, want)
	}
	if got, want := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"), cldlServerCommitBlob(t, srv, repo.Path, c2, "a.txt"); got != want {
		t.Fatalf("server index a.txt after before-reset blob = %q, want the first parent's version %q", got, want)
	}
	if got, want := cldlServerCommitBlob(t, srv, repo.Path, c3, "a.txt"), cldlServerCommitBlob(t, srv, repo.Path, c2, "a.txt"); got == want {
		t.Fatal("fixture: the commit's own version must differ from its first parent's")
	}

	// z.txt enters in c4: before c4 it does not exist, so resetting to that
	// state deletes it from the server's working tree and the index while
	// nothing else moves.
	chooseFileReset(t, h, c4, "a v4 with z", "z.txt",
		"Reset File to State Before Commit…", "Reset File to State Before Commit")
	if !hasExactText(h.ui, "z.txt does not exist in "+short7(c3)+" and will be deleted.") {
		t.Fatalf("SSH dialog missing the deletion line for an added file; texts=%q", h.ui.Texts())
	}
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH before-reset of added file failed: %v", err)
	}
	if remotePathExists(t, srv, repo.Path, "z.txt") {
		t.Fatal("server z.txt still present after the before-reset of the commit that added it")
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "ls-files", "--", "z.txt")); got != "" {
		t.Fatalf("server index still lists z.txt: %q, want gone", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != "v2\n" {
		t.Fatalf("server a.txt changed by the z.txt reset: %q", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c4 {
		t.Fatalf("server HEAD moved by the file resets: %q, want %q", got, c4)
	}
	if !remoteRefExists(t, srv, repo.Path, "refs/heads/main") {
		t.Fatal("server main ref missing after the file resets")
	}
}
