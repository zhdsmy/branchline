package app

// The submodule row menu's Init, Sync and Deinit over a real loopback SSH
// connection: the writes run on the server through the same guarded worker
// path as the local ones, and the results are verified on the server.

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// Over SSH, Init Submodule on a deinitialized submodule registers it on the
// server: the clone's configuration gains the URL while the working tree
// stays empty.
func TestSubmoduleInitLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	sub := addSSHSubmodule(t, srv, repo.Path)
	srv.RunGit(t, repo.Path, "submodule", "deinit", "-q", "-f", "--", "lib")

	h := newTestApp(t)
	openSyncRepo(t, h, repo)
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Init Submodule"); err != nil {
		t.Fatalf("choose Init Submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("init over SSH failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "config", "--get", "submodule.lib.url")); got != sub {
		t.Fatalf("submodule.lib.url after the SSH init = %q, want %q", got, sub)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "ls -A "+git.ShellQuote(path.Join(repo.Path, "lib"))+" | wc -l")); got != "0" {
		t.Fatalf("init over SSH checked out %s entries, want the working tree untouched", got)
	}
}

// Over SSH, Sync Submodule URL copies the .gitmodules URL into the server
// clone's configuration and the submodule's own remote.
func TestSubmoduleSyncLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	addSSHSubmodule(t, srv, repo.Path)
	moved := srv.InitRepo(t, "syncmoved")
	srv.RunGit(t, repo.Path, "config", "--file", ".gitmodules", "submodule.lib.url", moved)

	h := newTestApp(t)
	openSyncRepo(t, h, repo)
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Sync Submodule URL"); err != nil {
		t.Fatalf("choose Sync Submodule URL: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sync over SSH failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "config", "--get", "submodule.lib.url")); got != moved {
		t.Fatalf("submodule.lib.url after the SSH sync = %q, want %q", got, moved)
	}
	if got := strings.TrimSpace(srv.RunGit(t, path.Join(repo.Path, "lib"), "config", "--get", "remote.origin.url")); got != moved {
		t.Fatalf("remote.origin.url after the SSH sync = %q, want %q", got, moved)
	}
}

// Over SSH, the deinit confirmation opens and confirming empties the
// submodule's working tree on the server and unregisters it there.
func TestSubmoduleDeinitLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	addSSHSubmodule(t, srv, repo.Path)

	h := newTestApp(t)
	openSyncRepo(t, h, repo)
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Deinit Submodule…"); err != nil {
		t.Fatalf("choose Deinit Submodule…: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()
	requireDeinitDialog(t, h)

	mustClick(t, h, "Deinit")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("deinit over SSH failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "ls -A "+git.ShellQuote(path.Join(repo.Path, "lib"))+" | wc -l")); got != "0" {
		t.Fatalf("the deinitialized working tree on the server holds %s entries, want 0", got)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "git -C "+git.ShellQuote(repo.Path)+" config --get submodule.lib.url 2>/dev/null || echo unset")); got != "unset" {
		t.Fatalf("submodule.lib.url on the server after deinit = %q, want unregistered", got)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "git -C "+git.ShellQuote(path.Join(repo.Path, ".git", "modules", "lib"))+" rev-parse --verify -q HEAD 2>/dev/null || echo missing")); got == "missing" {
		t.Fatal(".git/modules/lib on the server lost its objects after deinit")
	}
}
