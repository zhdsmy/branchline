package app

import (
	"os"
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

	opened := capture.openedPaths()
	if len(opened) != 1 {
		t.Fatalf("opens = %q, want exactly one", opened)
	}
	file := opened[0]
	if !strings.HasPrefix(file, snapParent+string(os.PathSeparator)) {
		t.Fatalf("open file %q is not inside the snapshot parent %q", file, snapParent)
	}
	// The oracle is the exact content the fixture wrote and committed —
	// srv.RunGit trims trailing newlines, so git show cannot serve as a
	// byte-exact oracle over SSH.
	want := "one\ntwo\n"
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read snapshot %q: %v", file, err)
	}
	if string(data) != want {
		t.Fatalf("snapshot content = %q, want the committed %q", string(data), want)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("stat snapshot %q: %v", file, err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("snapshot permissions = %o, want 0400", info.Mode().Perm())
	}
	if got := capture.previewedPaths(); len(got) != 0 {
		t.Fatalf("previews = %q, want none beside the open", got)
	}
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

	opened := capture.openedPaths()
	if len(opened) != 1 {
		t.Fatalf("opens = %q, want exactly one", opened)
	}
	file := opened[0]
	if !strings.HasPrefix(file, snapParent+string(os.PathSeparator)) {
		t.Fatalf("open file %q is not a snapshot inside %q: the server's path itself cannot open on this Mac", file, snapParent)
	}
	want := string(srv.ReadFile(t, repo.Path, "a.txt"))
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read snapshot %q: %v", file, err)
	}
	if string(data) != want {
		t.Fatalf("snapshot content = %q, want %q of the server's working tree", string(data), want)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("stat snapshot %q: %v", file, err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("snapshot permissions = %o, want 0400", info.Mode().Perm())
	}
}
