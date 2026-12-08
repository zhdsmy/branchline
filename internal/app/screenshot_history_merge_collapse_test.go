package app

import (
	"strings"
	"testing"
)

// setupScreenshotHistoryMergeCollapsed captures the top of the History list
// with the rich fixture's merge collapsed: the merge row shows the
// right-pointing chevron and the count of hidden commits, the two commits
// the merge brought in are gone from the rows below it, and no lane hangs
// toward them. The crop is the same handful of rows the stash-rows scene
// frames, so the pair stays small.
func setupScreenshotHistoryMergeCollapsed(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	merge := strings.TrimSpace(r.Git("rev-parse", "HEAD"))

	h := newSnapshotApp(t)
	openHistoryPage(t, h, r.StoreRepo())
	mustSnapshotClick(t, h, collapseMergeButtonLabel(merge))
	h.ui.Move(0, 0)
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("+2") {
		t.Fatalf("history-merge-collapsed state missing the hidden count; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Add greeting helper") || h.ui.HasText("Handle empty names in greeting") {
		t.Fatalf("history-merge-collapsed still shows the merged-in commits; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Merge branch 'feature'") || !h.ui.HasText("Use greeting helper in main") {
		t.Fatalf("history-merge-collapsed state missing the mainline rows; texts=%q", h.ui.Texts())
	}
	return h
}
