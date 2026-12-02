package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// remoteBranchLinuxPushPeer clones the server's bare repository, commits
// fileName on branch and pushes it back: the remote branch someone else moved
// for the lease and fetch scenarios. It returns the new commit hash.
func remoteBranchLinuxPushPeer(t *testing.T, srv *sshtest.Target, bareDir, branch, fileName, msg string) string {
	t.Helper()
	peerDir := srv.TempDir(t, "peer")
	srv.RunShell(t, "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1\n"+
		"git clone -q "+shellQ(bareDir)+" "+shellQ(peerDir)+"\n"+
		"cd "+shellQ(peerDir)+"\n"+
		"git config user.name Peer\ngit config user.email peer@branchline.invalid\n"+
		"git checkout -q -B "+shellQ(branch)+" origin/"+shellQ(branch)+"\n"+
		"printf 'peer\\n' > "+shellQ(fileName)+"\ngit add -- "+shellQ(fileName)+"\n"+
		"git commit -q -m "+shellQ(msg)+"\n"+
		"git push -q origin "+shellQ(branch)+"\n")
	return srv.RunGit(t, bareDir, "rev-parse", "refs/heads/"+branch)
}

// Remote branches on a configured Linux SSH container (sshlab): the sidebar
// menu's Checkout creates a tracking branch on the server with the remote
// branch's content, Pull into the current branch fast-forwards it onto the
// remote branch's new commit, and Delete — canceled first, confirmed after —
// removes the branch from the server's bare remote only. A delete whose
// lease no longer matches — the bare's branch moved after the last fetch —
// is refused and the moved branch survives.
func TestConfiguredLinuxRemoteBranch(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path
	initialHead := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	// feature on the server, pushed to a bare repository of the same server,
	// and removed locally: only the remote-tracking branch remains.
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.WriteFile(t, repoDir, "feature.txt", []byte("feature\n"))
	srv.RunGit(t, repoDir, "add", "feature.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature work")
	featureTip := srv.RunGit(t, repoDir, "rev-parse", "HEAD")
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	bare := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bare)
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "main")
	srv.RunGit(t, repoDir, "push", "-q", "origin", "feature")
	srv.RunGit(t, repoDir, "branch", "-D", "feature")

	h := newTestApp(t)
	closeSync(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}
	if _, ok := h.ui.Find("origin/feature"); !ok {
		t.Fatalf("origin/feature missing from the sidebar; texts=%q", h.ui.Texts())
	}

	// Checkout origin/feature: the local tracking branch is created on the
	// server, HEAD moves onto it and the working tree carries its content.
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Checkout…"); err != nil {
		t.Fatalf("choose Checkout…: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Checkout Remote Branch"); err != nil {
		t.Fatalf("click Confirm Checkout Remote Branch: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH remote branch checkout failed: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("server branch after checkout = %q, want feature", got)
	}
	if got := srv.RunGit(t, repoDir, "config", "--get", "branch.feature.remote"); got != "origin" {
		t.Fatalf("server branch.feature.remote = %q, want origin", got)
	}
	if got := srv.RunGit(t, repoDir, "config", "--get", "branch.feature.merge"); got != "refs/heads/feature" {
		t.Fatalf("server branch.feature.merge = %q, want refs/heads/feature", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "feature@{upstream}"); got != "origin/feature" {
		t.Fatalf("server feature upstream = %q, want origin/feature", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != featureTip {
		t.Fatalf("server HEAD after checkout = %q, want the feature tip %q", got, featureTip)
	}
	if got := string(srv.ReadFile(t, repoDir, "feature.txt")); got != "feature\n" {
		t.Fatalf("server feature.txt after checkout = %q, want feature\\n", got)
	}

	// Pull origin/feature into main: back on main first, the pull
	// fast-forwards the server's main onto the remote branch's commit.
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	h.app.session.Reload()
	h.drain()
	chooseRemotePullInto(t, h, "origin/feature", "main")
	assertPullDialog(t, h, "origin/feature", "main")
	confirmRemotePull(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH pull into failed: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != featureTip {
		t.Fatalf("server HEAD after the pull = %q, want the feature tip %q", got, featureTip)
	}
	parents := strings.Fields(srv.RunGit(t, repoDir, "rev-list", "--parents", "-1", "HEAD"))
	if len(parents) != 2 || parents[0] != featureTip || parents[1] != initialHead {
		t.Fatalf("server HEAD parentage after the pull = %q, want %q with the initial commit %q as its only parent", parents, featureTip, initialHead)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("server checked-out branch after the pull = %q, want main", got)
	}
	if got := string(srv.ReadFile(t, repoDir, "feature.txt")); got != "feature\n" {
		t.Fatalf("server feature.txt after the pull = %q, want feature\\n", got)
	}

	// Delete origin/feature: canceling leaves every reference of both the bare
	// and the server repository unchanged; confirming removes feature from the
	// bare and its tracking ref while main and the local branches survive.
	bareBefore := srv.RunGit(t, bare, "for-each-ref")
	repoBefore := srv.RunGit(t, repoDir, "for-each-ref")
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature for delete: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete 'origin/feature'…"); err != nil {
		t.Fatalf("choose Delete 'origin/feature'…: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Delete Remote Branch") {
		t.Fatalf("delete dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel in the delete dialog: %v", err)
	}
	h.ui.Frame()
	if got := srv.RunGit(t, bare, "for-each-ref"); got != bareBefore {
		t.Fatalf("bare refs changed after Cancel:\nbefore=%q\nafter=%q", bareBefore, got)
	}
	if got := srv.RunGit(t, repoDir, "for-each-ref"); got != repoBefore {
		t.Fatalf("server repo refs changed after Cancel:\nbefore=%q\nafter=%q", repoBefore, got)
	}

	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature for delete again: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete 'origin/feature'…"); err != nil {
		t.Fatalf("choose Delete 'origin/feature'… again: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Delete Remote Branch"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branch: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH remote branch delete failed: %v", err)
	}
	if remoteBranchExists(t, srv, bare, "feature") {
		t.Fatal("feature survived on the bare remote after the confirmed delete")
	}
	if remoteRefExists(t, srv, repoDir, "refs/remotes/origin/feature") {
		t.Fatal("refs/remotes/origin/feature survived on the server after the confirmed delete")
	}
	if got := srv.RunGit(t, bare, "rev-parse", "refs/heads/main"); got != initialHead {
		t.Fatalf("bare main after delete = %q, want unchanged %q", got, initialHead)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != initialHead {
		t.Fatalf("server refs/remotes/origin/main after delete = %q, want unchanged %q", got, initialHead)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/heads/main"); got != featureTip {
		t.Fatalf("server local main after delete = %q, want unchanged %q", got, featureTip)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/heads/feature"); got != featureTip {
		t.Fatalf("server local feature after delete = %q, want unchanged %q", got, featureTip)
	}
	if _, ok := h.ui.Find("origin/feature"); ok {
		t.Fatal("origin/feature stayed visible in the sidebar after the delete")
	}

	// The lease: publish feature again and fetch, so the tracking ref exists
	// for the menu; open the delete dialog, then move the bare's branch with a
	// peer commit behind the repository's back. Confirming is refused with the
	// stale-info reason and the bare keeps the peer's commit.
	srv.RunGit(t, repoDir, "push", "-q", "origin", "feature")
	srv.RunGit(t, repoDir, "fetch", "-q", "origin")
	h.app.session.Reload()
	h.drain()
	if _, ok := h.ui.Find("origin/feature"); !ok {
		t.Fatalf("origin/feature missing from the sidebar after re-publishing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.RightClick("origin/feature"); err != nil {
		t.Fatalf("right-click origin/feature for the lease delete: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete 'origin/feature'…"); err != nil {
		t.Fatalf("choose Delete 'origin/feature'… for the lease: %v", err)
	}
	h.ui.Frame()
	moved := remoteBranchLinuxPushPeer(t, srv, bare, "feature", "moved.txt", "moved ahead")
	if err := h.ui.Click("Confirm Delete Remote Branch"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branch with a moved branch: %v", err)
	}
	h.drain()

	assertRepoErrorShown(t, h, "stale info")
	if got := srv.RunGit(t, bare, "rev-parse", "refs/heads/feature"); got != moved {
		t.Fatalf("bare feature after the refused delete = %q, want the peer's %q untouched", got, moved)
	}
	if got := srv.RunGit(t, bare, "rev-parse", "refs/heads/main"); got != initialHead {
		t.Fatalf("bare main after the refused delete = %q, want unchanged %q", got, initialHead)
	}
	if !remoteRefExists(t, srv, repoDir, "refs/remotes/origin/feature") {
		t.Fatal("refs/remotes/origin/feature vanished even though the delete was refused")
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/feature"); got != featureTip {
		t.Fatalf("refs/remotes/origin/feature after the refused delete = %q, want unchanged %q", got, featureTip)
	}
}
