package app

import (
	"slices"
	"strings"
	"testing"
)

// The single-branch history filter on a configured Linux SSH container
// (sshlab): filtering to the server repository's feature branch lists
// exactly the commits the server's own rev-list of it walks, and pointing
// the filter at a branch renamed away on the server reads as no commits with
// no load error — the container's older git must honor --ignore-missing —
// showing the branch's empty state.
func TestConfiguredLinuxHistoryBranchFilter(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	featureHash := hfsshTwoBranchFixture(t, srv, repo.Path)
	wantBranch := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "refs/heads/feature"))

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()

	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("filtered load failed: %v", err)
	}
	if !slices.Contains(wantBranch, featureHash) {
		t.Fatal("fixture broken: the feature commit is not in the server's branch walk")
	}
	// The branch's chain is linear, so the topo-ordered log lists it exactly
	// as rev-list does.
	if got := hfsshHashes(h); !slices.Equal(got, wantBranch) {
		t.Fatalf("filtered commits = %q, want exactly the server's rev-list refs/heads/feature %q", got, wantBranch)
	}
	if h.ui.HasText("main work") {
		t.Fatalf("main-only commit visible in the filtered history; texts=%q", h.ui.Texts())
	}

	// The branch is renamed away on the server: the filter dangles, the
	// reload reads no commits with no load error, and the empty state names
	// the branch.
	srv.RunGit(t, repo.Path, "branch", "-m", "feature", "renamed-feature")
	h.app.session.Reload()
	h.drain()

	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("load of the dangling branch filter failed: %v", err)
	}
	if h.ui.HasText("Failed to load repository snapshot") {
		t.Fatalf("load failure shown for the dangling filter; texts=%q", h.ui.Texts())
	}
	if len(h.app.session.Snapshot().Commits) != 0 {
		t.Fatalf("dangling filter snapshot = %d commits, want 0", len(h.app.session.Snapshot().Commits))
	}
	if !h.ui.HasText("No commits on 'feature'") {
		t.Fatalf("missing the branch empty state title; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("The branch no longer exists or has no commits.") {
		t.Fatalf("missing the branch empty state explanation; texts=%q", h.ui.Texts())
	}

	// Show All Branches restores the server history.
	if err := h.ui.Click("Show All Branches"); err != nil {
		t.Fatalf("click Show All Branches: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.ui.HasText("main work") {
		t.Fatalf("main commits missing after Show All Branches; texts=%q", h.ui.Texts())
	}
}
