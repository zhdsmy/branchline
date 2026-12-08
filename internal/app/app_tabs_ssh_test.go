package app

import (
	"os"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestRepoTabLoopbackSSHSwitchAndClose runs the tab strip over a real
// loopback SSH connection: one local tab and one SSH tab switch back and
// forth, each showing its own history, and closing the SSH tab closes its
// session — the server connection's repository is gone with the tab.
func TestRepoTabLoopbackSSHSwitchAndClose(t *testing.T) {
	isolatedPrefsGitConfig(t)
	srv := sshtest.StartLoopback(t)
	if binDir := srv.BinDir(); binDir != "" {
		if pathEnv := os.Getenv("PATH"); pathEnv != "" {
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+pathEnv)
		} else {
			t.Setenv("PATH", binDir)
		}
	}

	remoteDir := srv.InitRepo(t, "tabs-ssh")
	srv.WriteFile(t, remoteDir, "ssh-two.txt", []byte("two\n"))
	srv.RunGit(t, remoteDir, "add", "--", "ssh-two.txt")
	srv.RunGit(t, remoteDir, "commit", "-q", "-m", "ssh seed commit")
	sshMeta := sshStoreRepo(t, srv, remoteDir)

	localRepo := newGitRepo(t, "tabs-local")
	localRepo.CommitFile("l.txt", "one\n", "local seed commit")

	h := newTestApp(t)
	savedSSH, err := h.store.Add(sshMeta)
	if err != nil {
		t.Fatalf("seed store with SSH repo: %v", err)
	}
	h.openRepo(sshMeta)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	sessSSH := h.app.session
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("open the SSH tab's history: %v", err)
	}
	h.drain()
	if !h.ui.HasText("ssh seed commit") {
		t.Fatalf("fixture: the SSH tab does not list its commit; texts=%q", h.ui.Texts())
	}

	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	sessLocal := h.app.session
	h.openRepo(localRepo.StoreRepo())
	h.drain()
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("open the local tab's history: %v", err)
	}
	h.drain()
	if !h.ui.HasText("local seed commit") {
		t.Fatalf("fixture: the local tab does not list its commit; texts=%q", h.ui.Texts())
	}

	// Switch to the SSH tab through its strip tab: its own history shows.
	if err := h.ui.Click("Tab '" + savedSSH.Name + "'"); err != nil {
		t.Fatalf("click the SSH tab: %v", err)
	}
	h.drain()
	if h.app.session != sessSSH {
		t.Fatal("clicking the SSH tab did not restore its session")
	}
	if !h.ui.HasText("ssh seed commit") {
		t.Fatalf("the SSH tab shows the wrong history after switching; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("local seed commit") {
		t.Fatal("the local tab's commit shows inside the SSH tab")
	}

	// And back: the local tab shows its own again.
	localName := h.app.tabs[1].session.Meta().Name
	if localName == "" {
		t.Fatal("fixture: the local tab has no repository name")
	}
	if err := h.ui.Click("Tab '" + localName + "'"); err != nil {
		t.Fatalf("click the local tab: %v", err)
	}
	h.drain()
	if h.app.session != sessLocal {
		t.Fatal("clicking the local tab did not restore its session")
	}
	if !h.ui.HasText("local seed commit") {
		t.Fatalf("the local tab shows the wrong history after switching back; texts=%q", h.ui.Texts())
	}

	// Close the SSH tab through its strip close button: its session closes
	// with it — Meta() is empty, the repository detached.
	node, ok := findTabNode(t, h, savedSSH.Name)
	if !ok {
		t.Fatalf("no Tab '%s' in the strip", savedSSH.Name)
	}
	h.ui.Move(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()
	if err := h.ui.Click("Close Tab '" + savedSSH.Name + "'"); err != nil {
		t.Fatalf("click the SSH tab's close button: %v", err)
	}
	h.drain()

	if len(h.app.tabs) != 1 {
		t.Fatalf("tabs after closing the SSH tab = %d, want 1", len(h.app.tabs))
	}
	if sessSSH.HasRepo() || sessSSH.Meta().Name != "" {
		t.Fatalf("the SSH tab's session still holds its repository after the close: %+v", sessSSH.Meta())
	}
	if h.app.session != sessLocal {
		t.Fatal("the local tab did not survive the SSH tab's close")
	}
	if !h.ui.HasText("local seed commit") {
		t.Fatalf("the surviving tab lost its history; texts=%q", h.ui.Texts())
	}
}
