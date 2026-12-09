package app

// The branch counts read over SSH exactly as locally: the server runs the
// for-each-ref scan, so a branch behind its upstream shows ↓1 and one whose
// upstream was deleted shows the gone icon.

import (
	"strings"
	"testing"
)

// Over a real SSH connection the sidebar rows of a server repository show
// the behind count and the gone-upstream icon: one branch one commit behind
// its upstream, another whose upstream the server deleted and the fetch
// pruned.
func TestBranchTrackSidebarLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	// behind1: its upstream on the server's bare remote holds one commit
	// the branch reset away, exactly as the local fixture builds it.
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "behind1")
	bare := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repo.Path, "remote", "add", "origin", bare)
	srv.RunGit(t, repo.Path, "push", "-q", "-u", "origin", "behind1")
	remoteCommitFile(t, srv, repo.Path, "up.txt", "up\n", "upstream work")
	srv.RunGit(t, repo.Path, "push", "-q", "origin", "behind1")
	srv.RunGit(t, repo.Path, "reset", "-q", "--hard", "HEAD~1")

	// gone1: pushed with an upstream, the upstream branch deleted on the
	// bare remote, and the local remote-tracking ref pruned.
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "gone1")
	srv.RunGit(t, repo.Path, "push", "-q", "-u", "origin", "gone1")
	srv.RunGit(t, bare, "update-ref", "-d", "refs/heads/gone1")
	srv.RunGit(t, repo.Path, "fetch", "-q", "--prune", "origin")
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")

	// The fixture itself must read as gone on the server, or the UI
	// assertions below prove nothing.
	track := strings.TrimSpace(srv.RunGit(t, repo.Path, "for-each-ref", "--format=%(upstream:track)", "refs/heads/gone1"))
	if track != "[gone]" {
		t.Fatalf("fixture: server track of gone1 = %q, want [gone]", track)
	}

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	if countAccessNamed(h.ui, "origin/behind1: 1 behind") == 0 {
		t.Fatalf("SSH count origin/behind1: 1 behind missing; texts=%q", h.ui.Texts())
	}
	if countAccessNamed(h.ui, "Upstream origin/gone1 is gone") == 0 {
		t.Fatalf("SSH gone-upstream marker missing; texts=%q", h.ui.Texts())
	}
	row, ok := accessByName(h.ui, "behind1")
	if !ok || row.Name != "behind1" {
		t.Fatalf("SSH behind1 row label = %+v found=%v, want exactly behind1", row, ok)
	}
}
