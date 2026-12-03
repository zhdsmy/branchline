package app

import (
	"strings"
	"testing"
)

// Over a real loopback SSH connection, Open of a History file row reads the
// commit's version of the file from the server into a read-only snapshot on
// this Mac and opens it there.
func TestOpenFileSSHHistoryRow(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\n"))
	srv.RunGit(t, repo.Path, "add", "a.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "second commit")
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, head, "second commit")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("a.txt"), "Open")
	h.drain()

	// The oracle is the exact content the fixture wrote and committed —
	// srv.RunGit trims trailing newlines, so git show cannot serve as a
	// byte-exact oracle over SSH.
	assertSnapshotFile(t, capture.openedPaths(), snapParent, "a.txt", "one\ntwo\n", "history")
	assertNoOpenExtras(t, capture, "open")
}

// A working-tree file of a repository on a server cannot open on this Mac:
// Open of its Local Changes row reads the server's file into a read-only
// snapshot here, exactly what the server holds in its working tree.
func TestOpenFileSSHChangesRowReadsServerWorktree(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\nremote edited\n"))

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	chooseFileMenuItem(t, h, "Unstaged a.txt", "Open")
	h.drain()

	want := string(srv.ReadFile(t, repo.Path, "a.txt"))
	assertSnapshotFile(t, capture.openedPaths(), snapParent, "a.txt", want, "changes")
	assertNoOpenExtras(t, capture, "open")
}
