package app

// Creating a worktree from the interface on a configured Linux SSH container
// (sshlab): the dialog's create lands in a server directory with the new
// branch checked out, and removing the checkout through the sidebar deletes
// it again. The test skips without the container; the reviewer runs it there.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

func TestConfiguredLinuxWorktreeCreate(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// Create a worktree of the new branch from the Repository menu.
	clickMenuItem(t, rig, menuIDNewWorktree)
	h.ui.Frame()
	if !worktreeNewUI(h.app).open {
		t.Fatalf("New Worktree… did not open the dialog; texts=%q", h.ui.Texts())
	}
	h.ui.Type("linuxside")
	h.ui.Frame()
	if err := h.ui.Click("Open the new worktree"); err != nil {
		t.Fatalf("untick Open the new worktree: %v", err)
	}
	h.ui.Frame()
	folder := worktreeNewUI(h.app).folder
	if err := h.ui.Click("Confirm New Worktree"); err != nil {
		t.Fatalf("click Confirm New Worktree: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the worktree on the Linux container failed: %v", err)
	}
	if out := srv.RunShell(t, "test -d "+git.ShellQuote(folder)+" && echo present || echo absent"); strings.TrimSpace(out) != "present" {
		t.Fatalf("server directory of the new worktree = %q, want present", out)
	}
	if out := strings.TrimSpace(srv.RunGit(t, folder, "rev-parse", "--abbrev-ref", "HEAD")); out != "linuxside" {
		t.Fatalf("branch of the server worktree = %q, want linuxside", out)
	}
	tip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	if out := strings.TrimSpace(srv.RunGit(t, folder, "rev-parse", "HEAD")); out != tip {
		t.Fatalf("commit of the server worktree = %q, want %q", out, tip)
	}

	// The sidebar's Worktrees section lists the new checkout; remove it
	// through the row's menu and the server forgets it with its directory.
	keys := worktreeRowKeys(h)
	found := false
	for _, key := range keys {
		if key == folder {
			found = true
		}
	}
	if !found {
		t.Fatalf("worktree rows = %q, want the new server checkout %q among them", keys, folder)
	}

	menu := openWorktreeMenu(t, h, folder)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("removing the worktree on the Linux container failed: %v", err)
	}
	if out := srv.RunShell(t, "test -d "+git.ShellQuote(folder)+" && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("server directory of the removed worktree = %q, want absent", out)
	}
	if out := srv.RunGit(t, repo.Path, "worktree", "list", "--porcelain"); strings.Contains(out, folder) {
		t.Fatalf("the server still lists the removed worktree:\n%s", out)
	}
	// The branch survives the removal: only the checkout went.
	if out := srv.RunGit(t, repo.Path, "branch", "--list", "linuxside"); !strings.Contains(out, "linuxside") {
		t.Fatalf("the branch was removed with the worktree:\n%s", out)
	}
}
