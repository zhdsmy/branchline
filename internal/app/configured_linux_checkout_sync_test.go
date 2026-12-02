package app

import (
	"strings"
	"testing"
)

// Checkout and… on a configured Linux SSH container (sshlab): Fast-Forward
// on a branch behind its upstream switches the server repository to it and
// moves it to the upstream tip, and Merge on diverged branches switches to
// the branch and records the merge commit with the upstream tip as its
// second parent, all verified on the server.
func TestConfiguredLinuxCheckoutSync(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "main")

	// ff on the server, pushed, then reset one commit behind its upstream:
	// the upstream tip adds ups.txt.
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "ff")
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "ff")
	srv.WriteFile(t, repoDir, "ups.txt", []byte("ups\n"))
	srv.RunGit(t, repoDir, "add", "--", "ups.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "upstream work")
	ffUpstreamTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "push", "-q", "origin", "ff")
	srv.RunGit(t, repoDir, "reset", "-q", "--hard", "HEAD~1")

	// feature on the server, pushed, then diverged: the upstream commit adds
	// more.txt, the feature commit adds feat.txt.
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "feature")
	srv.WriteFile(t, repoDir, "more.txt", []byte("more\n"))
	srv.RunGit(t, repoDir, "add", "--", "more.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "more upstream work")
	upstreamTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "push", "-q", "origin", "feature")
	srv.RunGit(t, repoDir, "reset", "-q", "--hard", "HEAD~1")
	srv.WriteFile(t, repoDir, "feat.txt", []byte("feat\n"))
	srv.RunGit(t, repoDir, "add", "--", "feat.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature work")
	featureTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "checkout", "-q", "main")

	h := newTestApp(t)
	closeSync(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if _, ok := h.ui.Find("ff"); !ok {
		t.Fatalf("ff missing from the SSH sidebar; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("feature"); !ok {
		t.Fatalf("feature missing from the SSH sidebar; texts=%q", h.ui.Texts())
	}

	// Fast-Forward of the branch behind its upstream.
	chooseCheckoutAnd(t, h, "ff", "Fast-Forward…")
	assertCheckoutSyncDialog(t, h, "ff", "origin/ff")
	confirmCheckoutSync(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH checkout and fast-forward failed: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "ff" {
		t.Fatalf("server checked-out branch after the fast-forward = %q, want ff", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "ff")); got != ffUpstreamTip {
		t.Fatalf("server ff after the fast-forward = %q, want the upstream tip %q", got, ffUpstreamTip)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD")); got != ffUpstreamTip {
		t.Fatalf("server HEAD after the fast-forward = %q, want %q", got, ffUpstreamTip)
	}
	if got := string(srv.ReadFile(t, repoDir, "ups.txt")); got != "ups\n" {
		t.Fatalf("server ups.txt = %q, want ups\\n", got)
	}

	// Merge of the diverged branch.
	chooseCheckoutAnd(t, h, "feature", "Merge…")
	assertCheckoutSyncDialog(t, h, "feature", "origin/feature")
	confirmCheckoutSync(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH checkout and merge failed: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("server checked-out branch after the merge = %q, want feature", got)
	}
	parents := strings.Fields(srv.RunGit(t, repoDir, "rev-list", "--parents", "-1", "feature"))
	if len(parents) != 3 {
		t.Fatalf("server feature parents after the merge = %q, want a merge commit with two parents", parents)
	}
	if parents[1] != featureTip {
		t.Fatalf("first parent of the server merge = %q, want feature tip %q", parents[1], featureTip)
	}
	if parents[2] != upstreamTip {
		t.Fatalf("second parent of the server merge = %q, want the upstream tip %q", parents[2], upstreamTip)
	}
	if got := string(srv.ReadFile(t, repoDir, "feat.txt")); got != "feat\n" {
		t.Fatalf("server feat.txt = %q, want feat\\n", got)
	}
	if got := string(srv.ReadFile(t, repoDir, "more.txt")); got != "more\n" {
		t.Fatalf("server more.txt = %q, want more\\n", got)
	}
}
