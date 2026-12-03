package app

// The Worktrees section on a configured Linux SSH container (sshlab): rows
// of the server's linked checkouts list, Open saves and opens one as an SSH
// repository of the same server, and Remove Worktree deletes one — the
// server's directory really gone afterwards. The test skips without the
// container; the reviewer runs it there.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

func TestConfiguredLinuxWorktreeSidebar(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	srvRepo := srv.Repo(t, repo.Path)
	openDir := srv.TempDir(t, "wtopen")
	addSSHWorktree(t, srvRepo, openDir, "topic")
	removeDir := srv.TempDir(t, "wtremove")
	addSSHWorktree(t, srvRepo, removeDir, "doomed")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// Both linked checkouts list under the main one, in git's order.
	section, ok := sidebarSectionEntry(h, "Worktrees")
	if !ok {
		t.Fatal("Worktrees section missing on the Linux container")
	}
	if section.count != 3 {
		t.Fatalf("Worktrees count = %d, want 3", section.count)
	}
	got := worktreeRowKeys(h)
	if len(got) != 3 || got[0] != repo.Path || got[1] != openDir || got[2] != removeDir {
		t.Fatalf("worktree rows = %q, want [%s %s %s]", got, repo.Path, openDir, removeDir)
	}

	// Remove doomed: the server forgets the checkout and its directory is
	// really gone, and the row leaves the sidebar.
	menu := openWorktreeMenu(t, h, removeDir)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("removing the checkout on the Linux container failed: %v", err)
	}
	if out := srv.RunShell(t, "test -d "+git.ShellQuote(removeDir)+" && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("server directory of the removed checkout = %q, want absent", out)
	}
	if out := srv.RunGit(t, repo.Path, "worktree", "list", "--porcelain"); strings.Contains(out, removeDir) {
		t.Fatalf("the server still lists the removed checkout:\n%s", out)
	}
	if got := worktreeRowKeys(h); len(got) != 2 {
		t.Fatalf("worktree rows after the removal = %q, want 2 rows", got)
	}

	// Open the remaining linked checkout: the new entry is an SSH repository
	// of the same server at the checkout's server path, and it loads.
	menu = openWorktreeMenu(t, h, openDir)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()
	meta := h.app.session.Meta()
	resolved := strings.TrimSpace(srv.RunGit(t, openDir, "rev-parse", "--show-toplevel"))
	if meta.Path != resolved {
		t.Fatalf("opened repository path = %q, want the server's %q", meta.Path, resolved)
	}
	if meta.Host != repo.Host || meta.User != repo.User || meta.Port != repo.Port {
		t.Fatalf("opened repository connects to %s@%s:%d, want the source repository's %s@%s:%d",
			meta.User, meta.Host, meta.Port, repo.User, repo.Host, repo.Port)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened worktree failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.Branch; got != "topic" {
		t.Fatalf("opened repository branch = %q, want topic", got)
	}
}
