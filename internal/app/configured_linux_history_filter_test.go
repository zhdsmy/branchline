package app

import (
	"slices"
	"strings"
	"testing"
)

// History filtering on a configured Linux SSH container (sshlab): the Current
// Branch scope of a two-branch server repository hides the feature-only
// commit exactly while it is on, listing what the server's own rev-list of
// HEAD walks; after the feature branch is merged and deleted on the server,
// the First Parent Only filter keeps the merge commit but leaves the feature
// commit out, matching the server's rev-list --first-parent of HEAD.
func TestConfiguredLinuxHistoryFilter(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	featureHash := hfsshTwoBranchFixture(t, srv, repo.Path)
	wantAll := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--branches", "--remotes", "--tags", "HEAD"))
	wantCurrent := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "HEAD"))
	if !slices.Contains(wantAll, featureHash) {
		t.Fatal("fixture broken: the feature commit is not in the unfiltered server walk")
	}
	if slices.Contains(wantCurrent, featureHash) {
		t.Fatal("fixture broken: the feature commit is in the server walk of HEAD")
	}

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}
	if !h.ui.HasText("feature only work") {
		t.Fatalf("setup: feature commit missing in All Branches; texts=%q", h.ui.Texts())
	}

	// Current Branch: the feature commit leaves the list, which then holds
	// exactly the commits the server walks from HEAD.
	driveHistoryBranchSelect(t, h, 1)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("filtered SSH load failed: %v", err)
	}
	if h.ui.HasText("feature only work") {
		t.Fatalf("feature commit still visible in Current Branch; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !slices.Equal(got, wantCurrent) {
		t.Fatalf("filtered SSH commits = %q, want exactly the server's rev-list HEAD %q", got, wantCurrent)
	}
	driveHistoryBranchSelect(t, h, 0)
	if !h.ui.HasText("feature only work") {
		t.Fatalf("feature commit missing again after switching back; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !hfsshEqualSet(got, wantAll) {
		t.Fatalf("unfiltered SSH commits = %q, want the server's walk across every ref %q", got, wantAll)
	}

	// The feature branch is merged and deleted on the server: its commit is
	// now reachable only through the merge's second parent.
	srv.RunGit(t, repo.Path, "merge", "--no-ff", "-m", "merge feature into main", "feature")
	srv.RunGit(t, repo.Path, "branch", "-q", "-d", "feature")
	wantMergedAll := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "HEAD"))
	wantChain := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--first-parent", "HEAD"))
	if slices.Contains(wantChain, featureHash) {
		t.Fatal("fixture broken: the feature commit is in the server's first-parent chain")
	}
	h.app.session.Reload()
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH reload after the merge failed: %v", err)
	}
	if !h.ui.HasText("feature only work") {
		t.Fatalf("feature commit missing before the first-parent filter: HEAD reaches it through the merge; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !hfsshEqualSet(got, wantMergedAll) {
		t.Fatalf("merged SSH commits before first-parent filter = %q, want server rev-list HEAD %q", got, wantMergedAll)
	}

	// First Parent Only: the feature commit leaves while the merge stays, and
	// the loaded history is exactly the server's first-parent chain.
	if err := h.ui.Click("First Parent Only"); err != nil {
		t.Fatalf("click First Parent Only: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if h.ui.HasText("feature only work") {
		t.Fatalf("feature commit still visible with First Parent on; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("merge feature into main") {
		t.Fatalf("merge commit missing with First Parent on; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !slices.Equal(got, wantChain) {
		t.Fatalf("first-parent SSH commits = %q, want exactly the server's rev-list --first-parent HEAD %q", got, wantChain)
	}
}
