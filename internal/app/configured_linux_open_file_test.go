package app

import (
	"os"
	"strings"
	"testing"
)

// assertSSHOpenedSnapshot verifies exactly one captured open, a read-only
// snapshot of snapParent whose bytes are want, and returns nothing: the
// checks of the two rows of the container test share their shape.
func assertSSHOpenedSnapshot(t *testing.T, opened []string, snapParent, want, what string) {
	t.Helper()
	if len(opened) != 1 {
		t.Fatalf("%s opens = %q, want exactly one", what, opened)
	}
	file := opened[0]
	if !strings.HasPrefix(file, snapParent+string(os.PathSeparator)) {
		t.Fatalf("%s open file %q is not inside the snapshot parent %q", what, file, snapParent)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s snapshot %q: %v", what, file, err)
	}
	if string(data) != want {
		t.Fatalf("%s snapshot content = %q, want %q", what, string(data), want)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("stat %s snapshot %q: %v", what, file, err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("%s snapshot permissions = %o, want 0400", what, info.Mode().Perm())
	}
}

// On a configured Linux SSH container (sshlab): Open of a History file row
// reads the commit's version into a snapshot on this Mac, and Open of a
// Local Changes row reads the server's working-tree file the same way.
func TestConfiguredLinuxOpenFile(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\n"))
	srv.RunGit(t, repo.Path, "add", "a.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "second commit")
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	// The server's working tree moves past the commit so the two versions differ.
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\nworktree\n"))

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	// The History row opens the version the second commit recorded.
	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, head, "second commit")
	h.drain()
	chooseFileMenuItem(t, h, fileRowLabel("a.txt"), "Open")
	h.drain()
	// The oracle is the exact content the fixture wrote and committed —
	// srv.RunGit trims trailing newlines, so git show cannot serve as a
	// byte-exact oracle.
	assertSSHOpenedSnapshot(t, capture.openedPaths(), snapParent, "one\ntwo\n", "history")

	// The Local Changes row opens what the server's working tree holds now —
	// a newer content than the commit's, proving the read did not come from
	// the object store.
	mustClick(t, h, "Changes")
	h.ui.Frame()
	chooseFileMenuItem(t, h, "Unstaged a.txt", "Open")
	h.drain()
	opened := capture.openedPaths()
	if len(opened) != 2 {
		t.Fatalf("changes opens = %q, want a second one", opened)
	}
	assertSSHOpenedSnapshot(t, opened[1:], snapParent,
		string(srv.ReadFile(t, repo.Path, "a.txt")), "changes")
}
