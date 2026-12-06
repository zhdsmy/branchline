package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// sshStashMessages returns the trimmed reflog subjects of the stash entries
// of remoteDir on the server, newest first.
func sshStashMessages(t *testing.T, srv *sshtest.Target, dir string) []string {
	t.Helper()
	out := strings.TrimSpace(srv.RunGit(t, dir, "stash", "list", "--format=%gs"))
	if out == "" {
		return nil
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

// On a loopback SSH repository the stash management operations run their git
// on the server: a rename rewrites exactly the chosen entry and moves it to
// the front, the batch drop deletes exactly the checked pair, and the patch
// export reads on the server while writing the file on this Mac.
func TestStashRenameDropBatchAndPatchExportLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	dir := repo.Path

	// Three entries pushed on the server before the app opens, the newest
	// carrying an untracked file so the patch round trip covers both parts.
	for i, message := range []string{"ssh first work", "ssh middle work", "ssh newest work"} {
		srv.WriteFile(t, dir, "a.txt", []byte("one\n"+message+"\n"))
		args := []string{"stash", "push", "-q", "-m", message}
		if i == 2 {
			srv.WriteFile(t, dir, "untracked-ssh.txt", []byte("ssh untracked bytes\n"))
			args = []string{"stash", "push", "-q", "-u", "-m", message}
		}
		srv.RunGit(t, dir, args...)
	}
	if n := len(sshStashLines(t, srv, dir)); n != 3 {
		t.Fatalf("fixture: server stash count = %d, want 3", n)
	}

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	// Rename the middle entry: it moves to the front with the new message,
	// the other entries unchanged, verified on the server.
	openRenameStashDialog(t, h, "stash@{1}")
	h.ui.Command("selectAll")
	h.ui.Frame()
	h.ui.Type("ssh renamed middle")
	h.ui.Frame()
	if err := h.ui.Click("Confirm Rename Stash"); err != nil {
		t.Fatalf("click Confirm Rename Stash: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected SSH rename error: %v", err)
	}
	messages := sshStashMessages(t, srv, dir)
	if len(messages) != 3 {
		t.Fatalf("server stash messages after rename = %v, want three entries", messages)
	}
	if messages[0] != "ssh renamed middle" {
		t.Fatalf("server newest entry message = %q, want the rename at the front", messages[0])
	}
	if messages[1] != "On main: ssh newest work" || messages[2] != "On main: ssh first work" {
		t.Fatalf("the other server entries changed or reordered: %v", messages)
	}

	// Drop the renamed entry and the oldest one through the Drop Stashes
	// dialog: exactly the middle newest entry survives on the server.
	openDropBatchDialog(t, h, "stash@{0}")
	if err := h.ui.Click("Drop stash@{2}"); err != nil {
		t.Fatalf("tick stash@{2}: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Drop 2 Stashes"); err != nil {
		t.Fatalf("click Drop 2 Stashes: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected SSH batch drop error: %v", err)
	}
	messages = sshStashMessages(t, srv, dir)
	if len(messages) != 1 || messages[0] != "On main: ssh newest work" {
		t.Fatalf("server stash after the batch drop = %v, want only the newest entry", messages)
	}
	survivingHash := strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "stash@{0}"))

	// Export the surviving entry as a patch: the file lands on this Mac with
	// exactly the bytes the git layer reads for the entry, untracked files
	// included.
	path := filepath.Join(t.TempDir(), "ssh-stash.patch")
	installPatchSavePicker(t, func() (string, error) { return path, nil })
	saveStashPatchAs(t, h, "stash@{0}")
	h.drain()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the exported SSH patch: %v", err)
	}
	oracle, err := git.New(&git.LocalExecutor{Dir: dir}).StashPatch(survivingHash)
	if err != nil {
		t.Fatalf("oracle StashPatch(%s): %v", survivingHash, err)
	}
	if string(got) != oracle {
		t.Fatalf("exported SSH patch bytes differ from the server repository's StashPatch\nsaved head: %q\nread head:  %q\nsaved %d bytes, read %d bytes",
			firstLine(string(got)), firstLine(oracle), len(got), len(oracle))
	}
	if !strings.Contains(string(got), "untracked-ssh.txt") {
		t.Error("the exported SSH patch does not carry the untracked file")
	}
	if !h.ui.HasText("Saved ssh-stash.patch") {
		t.Fatalf("missing the success toast; texts=%q", h.ui.Texts())
	}
}
