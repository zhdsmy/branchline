package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Over a real loopback SSH connection, the server repository's feature
// branch row carries the Show Only in History entry: choosing it filters the
// history to exactly the commits the server's own rev-list of the branch
// walks, with the drop-down showing the short name and the settings carrying
// the full reference.
func TestHistoryBranchLoopbackSSHMenuEntry(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	hfsshTwoBranchFixture(t, srv, repo.Path)
	wantBranch := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "refs/heads/feature"))

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if h.app.route.page == pageHistory {
		t.Fatal("setup: the repository opened on the History page, the navigation assertion would prove nothing")
	}

	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("filtered SSH load failed: %v", err)
	}
	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("session branch filter = %q, want refs/heads/feature", got)
	}
	// The branch's chain is linear, so the topo-ordered log lists it exactly
	// as rev-list does.
	if got := hfsshHashes(h); !slices.Equal(got, wantBranch) {
		t.Fatalf("filtered SSH commits = %q, want exactly the server's rev-list refs/heads/feature %q", got, wantBranch)
	}
	if h.ui.HasText("main work") {
		t.Fatalf("main-only commit visible in the filtered history; texts=%q", h.ui.Texts())
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "feature" {
		t.Fatalf("branch select access = %+v (found=%v), want value feature", sel, ok)
	}
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != "refs/heads/feature" {
		t.Fatalf("stored branch filter = %q, want refs/heads/feature", meta.Local.HistoryBranch)
	}

	// Picking All Branches in the drop-down walks every server ref again.
	driveHistoryBranchSelectTo(t, h, 2, 0)
	wantAll := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--branches", "--remotes", "--tags", "HEAD"))
	if got := hfsshHashes(h); !hfsshEqualSet(got, wantAll) {
		t.Fatalf("unfiltered SSH commits = %q, want the server's walk across every ref %q", got, wantAll)
	}
	if got := h.app.session.HistoryBranch(); got != "" {
		t.Fatalf("branch filter after All Branches = %q, want cleared", got)
	}
}
