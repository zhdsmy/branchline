package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Over a real SSH connection the sidebar's pin and hide choices act on the
// server repository's rows exactly as locally — pinned ahead of the
// section, hidden away until revealed — and the merged-branch deletion
// reads and deletes on the server: the branches merged into main are gone
// there afterwards, proven through the server's own show-ref.
func TestSidebarPinHideMergedDeleteLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	// Server-side fixture: a second commit on main, the merged branches
	// pinned at the first commit, one branch with a commit main does not
	// contain.
	remoteCommitFile(t, srv, repo.Path, "b.txt", "two\n", "second commit")
	for _, br := range []string{"merged-one", "merged-x", "pin-me", "hide-me"} {
		srv.RunGit(t, repo.Path, "branch", br, "HEAD~1")
	}
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "unmerged", "HEAD~1")
	remoteCommitFile(t, srv, repo.Path, "c.txt", "three\n", "unmerged work")
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")

	h := newTestApp(t, repo)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	// Pin and hide act on the server repository's rows; both are local
	// settings, so the server itself never changes for them.
	chooseRefMenuItem(t, h, "pin-me", "Pin")
	chooseRefMenuItem(t, h, "hide-me", "Hide")

	rows := sidebarRefRows(t, h)
	if len(rows) == 0 || rows[0].kind != "branch" || rows[0].name != "pin-me" {
		t.Fatalf("first sidebar row = %+v, want the pinned pin-me", rows)
	}
	if sidebarBranchRowVisible(h, "hide-me") {
		t.Fatal("hide-me still visible after Hide on the SSH repository")
	}
	wantPinnedHiddenSettings(t, h, []string{"refs/heads/pin-me"}, []string{"refs/heads/hide-me"})

	// The merged deletion reads on the server: the hidden branch joins the
	// list, the pinned one does not.
	chooseMergedDeleteItem(t, h, "main")
	wantBatchDeleteRows(t, h, "hide-me", "merged-one", "merged-x")
	for _, absent := range []string{"main", "unmerged", "pin-me"} {
		if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, absent); ok {
			t.Fatalf("%s is listed in the Delete Branches dialog; texts=%q", absent, h.ui.Texts())
		}
	}

	clickDialogButton(t, h, "Confirm Delete Branches")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected SSH deletion error: %v", err)
	}
	for _, gone := range []string{"merged-one", "merged-x", "hide-me"} {
		out := srv.RunShell(t, "cd "+shellQ(repo.Path)+"; git show-ref --verify --quiet "+shellQ("refs/heads/"+gone)+"; echo rc=$?")
		if strings.TrimSpace(out) != "rc=1" {
			t.Fatalf("server refs/heads/%s still exists after the deletion: %q", gone, out)
		}
	}
	for _, kept := range []string{"main", "unmerged", "pin-me"} {
		if got := srv.RunGit(t, repo.Path, "rev-parse", "--verify", "--quiet", "refs/heads/"+kept); got == "" {
			t.Fatalf("server refs/heads/%s missing after the deletion", kept)
		}
	}
}
