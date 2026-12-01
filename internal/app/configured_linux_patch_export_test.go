package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Saving the patch of a commit of a configured Linux SSH repository (sshlab)
// reads it with the server's git and writes it to a file on this Mac, byte-
// identical with what the server's own Git CLI prints for the commit. The
// flow enters through the real commit context menu, as on this Mac.
func TestConfiguredLinuxPatchExport(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	c1 := remoteCommitFile(t, srv, repo.Path, "notes.txt", "first notes\n", "add notes over linux ssh")
	remoteCommitFile(t, srv, repo.Path, "notes.txt", "second notes\n", "grow notes over linux ssh")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History: %v", err)
	}
	h.ui.Frame()

	path := filepath.Join(t.TempDir(), "linux.patch")
	exportPatchTo(t, h, c1, "add notes over linux ssh", path)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the saved patch: %v", err)
	}
	want := gitShowEmailRemote(t, srv, repo.Path, c1)
	if string(got) != string(want) {
		t.Fatalf("saved patch %d bytes, server CLI %d bytes — not byte-identical\nsaved head: %q\nserver head: %q",
			len(got), len(want), firstLine(string(got)), firstLine(string(want)))
	}
	if !strings.HasPrefix(string(got), "From "+c1) {
		t.Fatalf("saved patch does not start with the From line of %s: %q", c1, firstLine(string(got)))
	}
	if !h.ui.HasText("Saved linux.patch") {
		t.Fatalf("missing the success toast; texts=%q", h.ui.Texts())
	}
}
