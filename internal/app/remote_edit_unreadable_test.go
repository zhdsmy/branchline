package app

import (
	"os"
	"path/filepath"
	"testing"
)

// A local copy that can no longer be read must never be deleted silently:
// Discard Local Copy asks for confirmation exactly as it does for an edited
// copy, canceling keeps the file, and only confirming removes it. A copy the
// comparison cannot read may hold edits the user made, so treating it as
// unchanged would destroy them without asking.
func TestRemoteEditUnreadableDiscardConfirmsThenDeletes(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	h, capture, _ := openRemoteEditHarness(t, repo, srv)

	chooseRemoteEditItem(t, h, "a.txt", "Open for Editing")
	h.drain()
	opened := capture.openedPaths()
	if len(opened) != 1 {
		t.Fatalf("opens = %q, want exactly one", opened)
	}
	local := opened[0]
	if got, err := os.ReadFile(local); err != nil || string(got) != "base\n" {
		t.Fatalf("copy content = %q err %v, want base", got, err)
	}

	// The copy becomes unreadable between the download and the discard, as
	// it does when the editor saves with restrictive permissions or the file
	// system starts failing: the comparison cannot prove it unchanged.
	if err := os.Chmod(local, 0); err != nil {
		t.Fatalf("chmod copy unreadable: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(local, 0o600) })
	if _, err := os.ReadFile(local); err == nil {
		t.Fatal("fixture: the copy is still readable after chmod 000")
	}

	chooseRemoteEditItem(t, h, "a.txt", "Discard Local Copy")
	h.drain()
	h.ui.Frame()

	// Unreadable means possibly edited: the confirmation must ask first, and
	// the file must still be there while it asks.
	if !h.ui.HasText("Discard local copy?") {
		t.Fatalf("no confirmation for an unreadable copy; texts=%q", h.ui.Texts())
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("copy gone before the confirmation was answered: %v", err)
	}
	if entry := remoteEditEntryOf(h, "a.txt"); entry == nil || !entry.hasCopy {
		t.Fatal("entry gone before the confirmation was answered")
	}

	// Canceling keeps the copy and the entry.
	mustClick(t, h, "Cancel")
	h.drain()
	h.ui.Frame()
	if _, err := os.Stat(local); err != nil {
		t.Fatalf("copy gone after canceling the confirmation: %v", err)
	}
	if entry := remoteEditEntryOf(h, "a.txt"); entry == nil || !entry.hasCopy {
		t.Fatal("entry gone after canceling the confirmation")
	}
	if _, ok := h.ui.Access("Edited Locally"); !ok {
		t.Fatal("badge gone after canceling the confirmation")
	}

	// Asking again confirms again — the unreadable copy never compares as
	// unchanged — and only the explicit confirm deletes it.
	chooseRemoteEditItem(t, h, "a.txt", "Discard Local Copy")
	h.drain()
	h.ui.Frame()
	if !h.ui.HasText("Discard local copy?") {
		t.Fatalf("no confirmation on the second discard of the unreadable copy; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Confirm Discard Local Copy")
	h.drain()
	h.ui.Frame()

	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Fatalf("copy still exists after confirming (err %v), want it deleted", err)
	}
	if _, err := os.Stat(filepath.Dir(local)); !os.IsNotExist(err) {
		t.Fatalf("copy directory still exists after confirming (err %v), want it deleted", err)
	}
	if entry := remoteEditEntryOf(h, "a.txt"); entry != nil {
		t.Fatalf("entry still present after the confirmed discard: %+v", entry)
	}
	if _, ok := h.ui.Access("Edited Locally"); ok {
		t.Fatal("badge still present after the confirmed discard")
	}

	// Nothing of this ever touches the server file.
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != "base\n" {
		t.Fatalf("server content = %q, want base — the discard must never write", got)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("load failed: %v", err)
	}
}
