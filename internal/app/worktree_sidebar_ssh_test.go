package app

// The Worktrees section over a real loopback SSH connection: the rows list
// the server's checkouts, Open saves a new SSH repository entry carrying the
// connection of the repository it came from, and Remove Worktree deletes the
// checkout on the server.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// addSSHWorktree adds a linked checkout of the server repository at dir with
// branch checked out, through the git layer over the SSH connection.
func addSSHWorktree(t *testing.T, srvRepo *git.Repo, dir, branch string) {
	t.Helper()
	if err := srvRepo.WorktreeAddAt(dir, branch, "HEAD"); err != nil {
		t.Fatalf("add linked worktree %s on the server: %v", dir, err)
	}
}

// Over a real loopback SSH connection the Worktrees section lists the
// server's checkouts: the count includes the main one, the rows stand in
// git's order with the current checkout first and marked, and the branch
// names show beside the directory names.
func TestWorktreeSidebarLoopbackSSHList(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srvRepo := srv.Repo(t, repo.Path)
	linkedDir := srv.TempDir(t, "linked")
	addSSHWorktree(t, srvRepo, linkedDir, "topic")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	section, ok := sidebarSectionEntry(h, "Worktrees")
	if !ok {
		t.Fatal("Worktrees section missing over SSH with a linked checkout")
	}
	if section.count != 2 {
		t.Fatalf("Worktrees count = %d, want 2", section.count)
	}
	got := worktreeRowKeys(h)
	if len(got) != 2 {
		t.Fatalf("worktree rows over SSH = %q, want 2 rows", got)
	}
	if got[0] != repo.Path {
		t.Fatalf("first worktree row = %q, want the main checkout %q", got[0], repo.Path)
	}
	if got[1] != linkedDir {
		t.Fatalf("second worktree row = %q, want the linked checkout %q", got[1], linkedDir)
	}
	if info := sidebarAccessInfo(t, h, repo.Path); !info.Selected {
		t.Fatal("the current checkout row does not report selected over SSH")
	}
	if _, ok := h.ui.Find("topic"); !ok {
		t.Fatalf("linked branch name missing over SSH; texts=%q", h.ui.Texts())
	}
}

// Over SSH, Open on a linked checkout resolves its path on the server and
// saves a new SSH repository entry: host, user, port and identity are those
// of the repository the row belonged to, and the path is the server's.
func TestWorktreeSidebarLoopbackSSHOpen(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srvRepo := srv.Repo(t, repo.Path)
	linkedDir := srv.TempDir(t, "linked")
	addSSHWorktree(t, srvRepo, linkedDir, "topic")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()

	menu := openWorktreeMenu(t, h, linkedDir)
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()

	meta := h.app.session.Meta()
	if meta.Kind != store.SSH {
		t.Fatalf("opened repository kind = %q, want SSH", meta.Kind)
	}
	if meta.Host != repo.Host || meta.User != repo.User || meta.Port != repo.Port {
		t.Fatalf("opened repository connects to %s@%s:%d, want the source repository's %s@%s:%d",
			meta.User, meta.Host, meta.Port, repo.User, repo.Host, repo.Port)
	}
	if meta.Identity != repo.Identity {
		t.Fatalf("opened repository identity = %q, want the source repository's %q", meta.Identity, repo.Identity)
	}
	resolved := strings.TrimSpace(srv.RunGit(t, linkedDir, "rev-parse", "--show-toplevel"))
	if meta.Path != resolved {
		t.Fatalf("opened repository path = %q, want the server's resolved path %q", meta.Path, resolved)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened SSH worktree failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.Branch; got != "topic" {
		t.Fatalf("opened repository branch = %q, want topic", got)
	}
	entries := 0
	for _, r := range h.store.Repos() {
		if r.Kind == store.SSH && r.Path == meta.Path {
			entries++
		}
	}
	if entries != 1 {
		t.Fatalf("store SSH entries at %q = %d, want exactly 1", meta.Path, entries)
	}
}

// Over SSH, confirming Remove Worktree on a clean linked checkout deletes it
// on the server: git there forgets the checkout, its directory is gone, and
// the row leaves the sidebar.
func TestWorktreeSidebarLoopbackSSHRemove(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srvRepo := srv.Repo(t, repo.Path)
	linkedDir := srv.TempDir(t, "linked")
	addSSHWorktree(t, srvRepo, linkedDir, "topic")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()

	menu := openWorktreeMenu(t, h, linkedDir)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Confirm Remove Worktree")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("removing the SSH checkout failed: %v", err)
	}
	if out := srv.RunGit(t, repo.Path, "worktree", "list", "--porcelain"); strings.Contains(out, linkedDir) {
		t.Fatalf("the server still lists the removed checkout:\n%s", out)
	}
	if out := srv.RunShell(t, "test -d "+git.ShellQuote(linkedDir)+" && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("server directory of the removed checkout = %q, want absent", out)
	}
	if got := worktreeRowKeys(h); len(got) != 0 {
		t.Fatalf("worktree rows after the removal = %q, want none", got)
	}
}
