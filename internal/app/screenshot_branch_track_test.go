package app

import (
	"testing"
)

// setupScreenshotBranchTrack captures the sidebar's Branches section of a
// fixture whose branches cover the count states: one only ahead, one only
// behind, one diverged, and one whose upstream is gone. The region crop
// keeps only the sidebar, where the counts and the icon draw.
func setupScreenshotBranchTrack(t *testing.T) *testHarness {
	t.Helper()
	repo, _ := branchTrackFixture(t, "branchline")

	h := newSnapshotApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	for _, want := range []string{
		"origin/ahead1: 1 ahead",
		"origin/behind1: 1 behind",
		"origin/div1: 1 ahead, 1 behind",
		"Upstream origin/gone1 is gone",
	} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Fatalf("branch-track state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}
