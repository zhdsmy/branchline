package app

import (
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestRepoTabCloseStopsLastSharedConnection opens two repositories of one
// server in two tabs beside a local one: closing the first keeps the shared
// connection the other still uses, closing the second stops it.
func TestRepoTabCloseStopsLastSharedConnection(t *testing.T) {
	isolatedPrefsGitConfig(t)
	srv := sshtest.StartLoopback(t)
	t.Setenv("PATH", srv.BinDir()+string(os.PathListSeparator)+os.Getenv("PATH"))
	one := sshStoreRepo(t, srv, srv.InitRepo(t, "shared-one"))
	two := sshStoreRepo(t, srv, srv.InitRepo(t, "shared-two"))
	local := newGitRepo(t, "shared-local")
	local.CommitFile("a.txt", "a\n", "local")

	h := newTestApp(t)
	h.openRepo(local.StoreRepo())
	h.drain()
	h.app.newTab()
	h.openRepo(one)
	h.drain()
	h.app.newTab()
	h.openRepo(two)
	h.drain()
	for _, tab := range h.app.tabs[1:] {
		if err := tab.session.LoadErr(); err != nil {
			t.Fatalf("SSH tab load: %v", err)
		}
	}
	ex, ok := h.app.session.Repo().Exec.(*git.SSHExecutor)
	if !ok {
		t.Fatalf("SSH tab executor = %T", h.app.session.Repo().Exec)
	}
	socket := ex.ControlPath()
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("fixture: no shared connection after loading: %v", err)
	}

	h.app.closeTabAt(1)
	h.drain()
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("closing one of two tabs on the server stopped the connection the other uses: %v", err)
	}

	h.app.closeTabAt(1)
	h.drain()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(socket); errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("closing the last tab on the server left its shared connection open")
		}
	}
	if len(h.app.tabs) != 1 || h.app.session.Meta().Name != "shared-local" {
		t.Fatalf("tabs after closing both SSH tabs: %q", tabNames(h.app))
	}
}
