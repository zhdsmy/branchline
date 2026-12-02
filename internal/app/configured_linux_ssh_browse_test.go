package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// On a configured Linux SSH host (sshlab), the Add SSH folder browser
// walks its main path: Browse from a temporary folder, into a subfolder
// with the keys, Cmd+Enter choosing it, and the Add that follows meeting
// no repository there — so the not-a-git notice's Create Repository Here
// makes it one on the server, and the repository opens.
func TestConfiguredLinuxSSHBrowse(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	parent := srv.TempDir(t, "browse-linux")
	srv.RunShell(t, "mkdir -p -- "+git.ShellQuote(parent+"/sub"))

	h := newTestApp(t)
	openSSHForm(t, h)
	// The configured Linux host is reached through its ssh config alias,
	// with no explicit identity file: sshlab puts both on ssh's
	// configuration.
	typeSSHForm(t, h, srv.Address(parent), "", "")
	h.ui.Frame()

	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	sshBrowseAssertListed(t, h)
	if st := sshBrowseStateOf(h); st.current != parent {
		t.Fatalf("browser path = %q, want %q", st.current, parent)
	}

	// Down highlights the first row — sub, the only folder — and Enter
	// enters it.
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if st := sshBrowseStateOf(h); st.current != parent+"/sub" {
		t.Fatalf("browser path after entering = %q, want %q", st.current, parent+"/sub")
	}

	// Cmd+Enter answers the folder on display: the input becomes its
	// address.
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	if got := sshFormState(h).sshAddress; got != srv.Address(parent+"/sub") {
		t.Fatalf("address after Cmd+Enter = %q, want %q", got, srv.Address(parent+"/sub"))
	}
	if sshBrowseStateOf(h).open {
		t.Fatal("browser stayed open after Cmd+Enter")
	}

	// The folder is no repository: Add opens the not-a-git notice, and
	// Create Repository Here makes it one on the server.
	if err := h.ui.Click("Add"); err != nil {
		t.Fatalf("click Add: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("the notice did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Create Repository Here"); err != nil {
		t.Fatalf("click Create Repository Here: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	if got := srv.RunGit(t, parent+"/sub", "rev-parse", "--show-toplevel"); got != parent+"/sub" {
		t.Fatalf("server toplevel = %q, want %q", got, parent+"/sub")
	}
	if sshFormState(h).sshOpen {
		t.Fatal("the Add SSH dialog stayed open after the create")
	}
	if !h.app.session.HasRepo() {
		t.Fatal("no repository open after the create")
	}
	if got := h.app.session.Meta().Path; got != parent+"/sub" {
		t.Fatalf("opened path = %q, want %q", got, parent+"/sub")
	}
}
