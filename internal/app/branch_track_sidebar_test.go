package app

// Tests of the ahead/behind counts and the gone-upstream mark of the
// sidebar's local branch rows: the row shows ↓M ↑N against its upstream
// beside the name, or the gone icon when the upstream no longer exists, and
// both pieces carry the upstream's name and counts to assistive technology
// and their tooltip. The strings are computed when the sidebar's row table
// rebuilds and read from the cache while the rows draw.

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// branchTrackFixture builds a repository whose local branches cover every
// upstream state the sidebar rows show: ahead1 one commit ahead of
// origin/ahead1, behind1 one behind, div1 one ahead and one behind, clean0
// in step, gone1 whose upstream was deleted and pruned, and plain1 without
// an upstream at all. main tracks origin/main in step. It returns the bare
// remote's path.
func branchTrackFixture(t *testing.T, name string) (*gitRepoFixture, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")

	// ahead1: one local commit the upstream never got.
	repo.CheckoutNewBranch("ahead1")
	repo.Git("push", "-q", "-u", "origin", "ahead1")
	repo.CommitFile("ahead.txt", "ahead\n", "ahead work")

	// behind1: the upstream holds one commit the local branch reset away.
	repo.Checkout("main")
	repo.CheckoutNewBranch("behind1")
	repo.Git("push", "-q", "-u", "origin", "behind1")
	repo.CommitFile("behind.txt", "behind\n", "upstream work")
	repo.Git("push", "-q", "origin", "behind1")
	repo.Git("reset", "-q", "--hard", "HEAD~1")

	// div1: one commit of its own over the reset-away upstream commit.
	repo.Checkout("main")
	repo.CheckoutNewBranch("div1")
	repo.Git("push", "-q", "-u", "origin", "div1")
	repo.CommitFile("divup.txt", "up\n", "upstream work")
	repo.Git("push", "-q", "origin", "div1")
	repo.Git("reset", "-q", "--hard", "HEAD~1")
	repo.CommitFile("divown.txt", "own\n", "own work")

	// clean0: exactly in step with its upstream.
	repo.Checkout("main")
	repo.CheckoutNewBranch("clean0")
	repo.Git("push", "-q", "-u", "origin", "clean0")

	// gone1: pushed with an upstream, then the upstream branch deleted on
	// the remote and pruned locally, so the upstream is gone.
	repo.Checkout("main")
	repo.CheckoutNewBranch("gone1")
	repo.Git("push", "-q", "-u", "origin", "gone1")
	repo.Checkout("main")
	runGitCommand(t, bareDir, "update-ref", "-d", "refs/heads/gone1")
	repo.Git("fetch", "-q", "--prune", "origin")

	// plain1: no upstream at all.
	repo.CreateBranch("plain1")
	repo.Checkout("main")
	return repo, bareDir
}

// hasAccessName reports whether the accessibility tree of the last frame
// holds an element with exactly this accessible name.
func hasAccessName(tt *ui.Tester, name string) bool {
	for _, a := range tt.AccessAll() {
		if a.Name == name {
			return true
		}
	}
	return false
}

// accessByName returns the first accessibility node with exactly this name.
func accessByName(tt *ui.Tester, name string) (ui.AccessInfo, bool) {
	for _, a := range tt.AccessAll() {
		if a.Name == name {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

// goneLabelOf is the icon label of the fixture's branch when its upstream
// was deleted.
func goneLabelOf(branch string) string {
	return "Upstream origin/" + branch + " is gone"
}

// wantBranchTrackRow asserts the row of branch still reads as the branch
// name to assistive technology, and that the upstream marker is exactly
// what state asks for: the count label for counts, the gone label for a
// deleted upstream, or neither for a clean or untracked branch.
func wantBranchTrackRow(t *testing.T, h *testHarness, branch, countLabel, goneLabel string) {
	t.Helper()
	row, ok := h.ui.AccessByRole(ui.RoleListItem, branch)
	if !ok {
		t.Fatalf("branch row %q missing from the sidebar; texts=%q", branch, h.ui.Texts())
	}
	if row.Name != branch {
		t.Fatalf("row label = %q, want exactly the branch name %q", row.Name, branch)
	}
	if countLabel != "" {
		info, ok := accessByName(h.ui, countLabel)
		if !ok {
			t.Fatalf("count element %q missing for %q; texts=%q", countLabel, branch, h.ui.Texts())
		}
		if info.Role == ui.RoleListItem {
			t.Fatalf("count element %q is the row itself — the count must be its own element", countLabel)
		}
	} else {
		prefix := "origin/" + branch + ": "
		for _, a := range h.ui.AccessAll() {
			if strings.HasPrefix(a.Name, prefix) {
				t.Fatalf("branch %q unexpectedly carries count element %q", branch, a.Name)
			}
		}
	}
	if goneLabel != "" {
		if _, ok := accessByName(h.ui, goneLabel); !ok {
			t.Fatalf("gone-upstream marker %q missing for %q; texts=%q", goneLabel, branch, h.ui.Texts())
		}
	} else if hasAccessName(h.ui, goneLabelOf(branch)) {
		t.Fatalf("branch %q unexpectedly shows the gone-upstream icon", branch)
	}
}

// The six upstream states of one fixture read through the real sidebar:
// counts against the upstream where it exists and differs, the gone icon
// where it was deleted, and nothing at all for a branch in step or without
// an upstream.
func TestBranchTrackSidebarRowStates(t *testing.T) {
	repo, _ := branchTrackFixture(t, "track-states")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// The upstream short name survives the prune: the gone row's label can
	// name it.
	goneUpstream := ""
	for _, br := range h.app.session.Snapshot().Refs.Branches {
		if br.Name == "gone1" {
			goneUpstream = br.Upstream
			if !br.Gone {
				t.Fatal("fixture: gone1 is not marked gone after the prune")
			}
		}
	}
	if goneUpstream != "origin/gone1" {
		t.Fatalf("gone1 upstream after the prune = %q, want origin/gone1", goneUpstream)
	}

	wantBranchTrackRow(t, h, "ahead1", "origin/ahead1: 1 ahead", "")
	wantBranchTrackRow(t, h, "behind1", "origin/behind1: 1 behind", "")
	wantBranchTrackRow(t, h, "div1", "origin/div1: 1 ahead, 1 behind", "")
	wantBranchTrackRow(t, h, "gone1", "", "Upstream origin/gone1 is gone")
	wantBranchTrackRow(t, h, "clean0", "", "")
	wantBranchTrackRow(t, h, "plain1", "", "")
	wantBranchTrackRow(t, h, "main", "", "")
}

// Committing through the real Changes page moves the count with the commit:
// the current branch gains ↑1 the moment the snapshot reloads.
func TestBranchTrackSidebarCountFollowsCommit(t *testing.T) {
	repo := newGitRepo(t, "track-commit")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("trackme")
	repo.Git("push", "-q", "-u", "origin", "trackme")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	prefix := "origin/trackme: "
	for _, a := range h.ui.AccessAll() {
		if strings.HasPrefix(a.Name, prefix) {
			t.Fatalf("trackme shows count %q before the commit", a.Name)
		}
	}

	repo.WriteFile("work.txt", "work\n")
	h.app.session.Reload()
	h.drain()
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Stage work.txt"); err != nil {
		t.Fatalf("stage work.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	typeCommitMessage(t, h, "commit on trackme")
	if err := h.ui.Click("Commit"); err != nil {
		t.Fatalf("click Commit: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}

	if !hasAccessName(h.ui, "origin/trackme: 1 ahead") {
		t.Fatalf("count origin/trackme: 1 ahead missing after the commit; texts=%q", h.ui.Texts())
	}
}

// Fetching through the real toolbar button moves the count the other way:
// a peer's commit on the remote makes the branch ↓1.
func TestBranchTrackSidebarCountFollowsFetch(t *testing.T) {
	repo := newGitRepo(t, "track-fetch")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("fetchme")
	repo.Git("push", "-q", "-u", "origin", "fetchme")
	repo.Checkout("main")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())
	prefix := "origin/fetchme: "
	for _, a := range h.ui.AccessAll() {
		if strings.HasPrefix(a.Name, prefix) {
			t.Fatalf("fetchme shows count %q before the fetch", a.Name)
		}
	}

	pushPeerCommit(t, bareDir, "fetchme", "peer.txt", "peer\n", "peer commit")
	if err := h.ui.ClickWith(ui.Alt, "Fetch"); err != nil {
		t.Fatalf("click Fetch: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("fetch failed: %v", err)
	}

	if !hasAccessName(h.ui, "origin/fetchme: 1 behind") {
		t.Fatalf("count origin/fetchme: 1 behind missing after the fetch; texts=%q", h.ui.Texts())
	}
}

// The filtered sidebar's flat rows carry the same count: the row shows its
// whole name then, and the count element reads exactly as in the tree.
func TestBranchTrackSidebarFilterFlatRows(t *testing.T) {
	repo, _ := branchTrackFixture(t, "track-filter")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	typeSidebarFilter(t, h, "ahead1")
	h.ui.Frame()
	if !hasAccessName(h.ui, "origin/ahead1: 1 ahead") {
		t.Fatalf("count missing on the filtered flat row; texts=%q", h.ui.Texts())
	}
	row, ok := h.ui.AccessByRole(ui.RoleListItem, "ahead1")
	if !ok || row.Name != "ahead1" {
		t.Fatalf("filtered row label = %+v found=%v, want the full branch name ahead1", row, ok)
	}

	typeSidebarFilter(t, h, "gone1")
	h.ui.Frame()
	if !hasAccessName(h.ui, "Upstream origin/gone1 is gone") {
		t.Fatalf("gone icon missing on the filtered flat row; texts=%q", h.ui.Texts())
	}
}

// An upstream deleted after the repository opened turns the count into the
// gone icon on the refresh the prune causes: the app's own fetch prunes.
func TestBranchTrackSidebarGoneAfterPrune(t *testing.T) {
	repo, bareDir := branchTrackFixture(t, "track-gone")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())
	if hasAccessName(h.ui, "Upstream origin/ahead1 is gone") {
		t.Fatal("ahead1 shows the gone icon before its upstream was deleted")
	}

	runGitCommand(t, bareDir, "update-ref", "-d", "refs/heads/ahead1")
	if err := h.ui.ClickWith(ui.Alt, "Fetch"); err != nil {
		t.Fatalf("click Fetch: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("fetch failed: %v", err)
	}

	if !hasAccessName(h.ui, "Upstream origin/ahead1 is gone") {
		t.Fatalf("gone icon missing after the prune; texts=%q", h.ui.Texts())
	}
	if hasAccessName(h.ui, "origin/ahead1: 1 ahead") {
		t.Fatal("the gone upstream still shows a count")
	}
}

// The count and the icon tell what they mean on hover: the count's tooltip
// names the upstream and both counts, the icon's says the upstream is gone.
func TestBranchTrackSidebarTooltips(t *testing.T) {
	repo, _ := branchTrackFixture(t, "track-tips")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	hover := func(name string) {
		t.Helper()
		info, ok := accessByName(h.ui, name)
		if !ok {
			t.Fatalf("%q missing; texts=%q", name, h.ui.Texts())
		}
		b := info.Bounds
		if b.W == 0 {
			t.Fatalf("%q has no visible bounds %+v", name, b)
		}
		h.ui.Move(4, 780)
		h.ui.Frame()
		h.ui.Move(b.X+b.W/2, b.Y+b.H/2)
		h.ui.Advance(1200 * time.Millisecond)
		h.ui.Frame()
	}

	wantTooltip := func(text string) {
		t.Helper()
		found := false
		for _, a := range h.ui.AccessAll() {
			if a.Role == ui.RoleTooltip {
				found = true
				if !strings.Contains(a.Name, text) {
					t.Fatalf("tooltip reads %q, want %q", a.Name, text)
				}
			}
		}
		if !found {
			t.Fatalf("no tooltip showing for %q; texts=%q", text, h.ui.Texts())
		}
	}

	// The AX description of the count element is its tooltip text: the
	// upstream's name with the ahead count first.
	info, ok := accessByName(h.ui, "origin/div1: 1 ahead, 1 behind")
	if !ok {
		t.Fatalf("div1 count element missing; texts=%q", h.ui.Texts())
	}
	if info.Description != "origin/div1: 1 ahead, 1 behind" {
		t.Fatalf("count description = %q, want the upstream and counts", info.Description)
	}
	hover("origin/div1: 1 ahead, 1 behind")
	wantTooltip("origin/div1: 1 ahead, 1 behind")

	// The gone icon: the label and the description both say what happened.
	gone, ok := accessByName(h.ui, "Upstream origin/gone1 is gone")
	if !ok {
		t.Fatalf("gone icon missing; texts=%q", h.ui.Texts())
	}
	if gone.Description != "Upstream origin/gone1 is gone" {
		t.Fatalf("gone icon description = %q, want the gone sentence", gone.Description)
	}
	hover("Upstream origin/gone1 is gone")
	wantTooltip("Upstream origin/gone1 is gone")
}

// Frames over the count-bearing rows cost only what their static text
// elements cost: the measurement compares the same expanded sidebar before
// and after every upstream is stripped, so the rows, their names and the
// repository-wide frame costs cancel and only the count elements and the
// gone icon differ. A row that formatted its counts while it drew —
// several allocations per row per frame — grows the delta far past the
// couple of allocations the precomputed texts cost.
func TestBranchTrackSidebarFrameCost(t *testing.T) {
	repo, _ := branchTrackFixture(t, "track-framecost")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Move(600, 780)
	h.ui.Frame()
	h.ui.Frame()

	measured := testing.AllocsPerRun(20, func() { h.ui.Frame() })

	// Strip every upstream: the rows keep their names and order, the count
	// elements and the gone icon alone disappear.
	for _, br := range h.app.session.Snapshot().Refs.Branches {
		if br.Upstream != "" {
			repo.Git("branch", "--unset-upstream", br.Name)
		}
	}
	h.app.session.Reload()
	h.drain()
	h.ui.Frame()

	without := testing.AllocsPerRun(20, func() { h.ui.Frame() })
	delta := measured - without
	t.Logf("frame cost: with counts %.2f, without %.2f, delta %.2f", measured, without, delta)
	if delta < 0 {
		t.Fatalf("the sidebar without counts costs more than with them (%.0f vs %.0f): the comparison is meaningless", without, measured)
	}
	if limit := 16.0; delta > limit {
		t.Fatalf("the count rows add %.0f allocations per frame, past the %.0f ceiling — the rows must read precomputed strings, not format per frame", delta, limit)
	}
}

// External changes picked up by the automatic refresh update the sidebar's
// counts and gone icon, even when the branch list itself is unchanged: a
// terminal commit makes the current branch ↑1, an external fetch moving
// only a remote-tracking branch makes a clean branch ↓1 and the committed
// branch ↓1 ↑1, and an external fetch --prune turns a deleted upstream
// into the gone icon.
func TestBranchTrackSidebarAutoRefresh(t *testing.T) {
	repo := newGitRepo(t, "track-auto-refresh")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")

	repo.CheckoutNewBranch("clean0")
	repo.Git("push", "-q", "-u", "origin", "clean0")
	repo.Checkout("main")
	repo.CheckoutNewBranch("trackme")
	repo.Git("push", "-q", "-u", "origin", "trackme")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())

	wantBranchTrackRow(t, h, "clean0", "", "")
	wantBranchTrackRow(t, h, "trackme", "", "")
	beforeRows := h.app.refsView.sidebarRows.rows

	// An external commit on the checked-out branch moves HEAD ahead of its
	// upstream; the next automatic refresh reloads and rebuilds the row table.
	repo.CommitFile("ext.txt", "ext\n", "external commit")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if sameBackingSlice(beforeRows, h.app.refsView.sidebarRows.rows) {
		t.Fatal("sidebar row cache did not rebuild after an external commit")
	}
	wantBranchTrackRow(t, h, "trackme", "origin/trackme: 1 ahead", "")
	wantBranchTrackRow(t, h, "clean0", "", "")
	afterCommitRows := h.app.refsView.sidebarRows.rows

	// An external fetch updates only remote-tracking refs: the local branch
	// list and local branch tips stay identical, yet the row cache must
	// still invalidate so the updated counts show on both branches.
	pushPeerCommit(t, bareDir, "clean0", "peer-c.txt", "peer\n", "peer on clean0")
	pushPeerCommit(t, bareDir, "trackme", "peer-t.txt", "peer\n", "peer on trackme")
	repo.Git("fetch", "-q", "origin")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if sameBackingSlice(afterCommitRows, h.app.refsView.sidebarRows.rows) {
		t.Fatal("sidebar row cache did not rebuild after an external fetch")
	}
	wantBranchTrackRow(t, h, "clean0", "origin/clean0: 1 behind", "")
	wantBranchTrackRow(t, h, "trackme", "origin/trackme: 1 ahead, 1 behind", "")

	// An external fetch --prune after the upstream branch is deleted on the
	// remote turns the behind count into the gone icon.
	runGitCommand(t, bareDir, "update-ref", "-d", "refs/heads/clean0")
	repo.Git("fetch", "-q", "--prune", "origin")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	wantBranchTrackRow(t, h, "clean0", "", "Upstream origin/clean0 is gone")
	wantBranchTrackRow(t, h, "trackme", "origin/trackme: 1 ahead, 1 behind", "")
}

// Only local branch rows carry upstream counts and the gone icon: remote
// branch rows and tag rows never show them, and each marker appears once
// inside its own local branch row.
func TestBranchTrackSidebarOnlyLocalBranches(t *testing.T) {
	repo, _ := branchTrackFixture(t, "track-only-local")
	repo.Git("tag", "v1.0", "div1")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	all := h.ui.AccessAll()
	for _, tc := range []struct {
		branch string
		marker string
	}{
		{"ahead1", "origin/ahead1: 1 ahead"},
		{"behind1", "origin/behind1: 1 behind"},
		{"div1", "origin/div1: 1 ahead, 1 behind"},
		{"gone1", "Upstream origin/gone1 is gone"},
	} {
		row, ok := h.ui.AccessByRole(ui.RoleListItem, tc.branch)
		if !ok {
			t.Fatalf("local branch row %q missing; texts=%q", tc.branch, h.ui.Texts())
		}
		var matches []ui.AccessInfo
		for _, a := range all {
			if a.Name == tc.marker {
				matches = append(matches, a)
			}
		}
		if len(matches) != 1 {
			t.Fatalf("marker %q appeared %d times, want 1", tc.marker, len(matches))
		}
		m := matches[0]
		cy := m.Bounds.Y + m.Bounds.H/2
		if m.Bounds.H <= 0 || cy < row.Bounds.Y || cy > row.Bounds.Y+row.Bounds.H {
			t.Fatalf("marker %q bounds %+v lie outside local branch row %q bounds %+v", tc.marker, m.Bounds, tc.branch, row.Bounds)
		}
	}

	// Remote branch rows and the tag row are mounted in the same sidebar
	// and must not carry any count or gone-upstream element.
	for _, name := range []string{"origin/ahead1", "origin/behind1", "origin/div1", "origin/clean0", "origin/main", "v1.0"} {
		row, ok := h.ui.AccessByRole(ui.RoleListItem, name)
		if !ok {
			t.Fatalf("non-local sidebar row %q missing; texts=%q", name, h.ui.Texts())
		}
		for _, a := range all {
			if a.Role == ui.RoleListItem || a.Bounds.H <= 0 || a.Bounds.X >= row.Bounds.X+row.Bounds.W {
				continue
			}
			cy := a.Bounds.Y + a.Bounds.H/2
			if cy < row.Bounds.Y || cy > row.Bounds.Y+row.Bounds.H {
				continue
			}
			if strings.Contains(a.Name, " ahead") ||
				strings.Contains(a.Name, " behind") ||
				strings.Contains(a.Name, "is gone") ||
				strings.Contains(a.Name, "↑") ||
				strings.Contains(a.Name, "↓") ||
				a.Name == "icloud.slash" {
				t.Fatalf("non-local row %q unexpectedly shows upstream marker %q (%+v)", name, a.Name, a)
			}
		}
	}
}
