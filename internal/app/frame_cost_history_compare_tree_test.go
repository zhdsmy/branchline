//go:build !race

package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// frameCostCompareTreeHarness drives the changed-file tree of a two-commit
// comparison over n files and scrolls the list to its middle, the steady
// state the measurement starts from. The comparison is the second commit
// against the first of the same stream frameCostHistoryTreeRepo builds:
// every one of the n files differs between them.
func frameCostCompareTreeHarness(t *testing.T, scale string, small, large int) *testHarness {
	t.Helper()
	n := small
	if scale == "large" {
		n = large
	}
	repo, hash := frameCostHistoryTreeRepo(t, "cmp-tree-"+scale, n)
	base := strings.TrimSpace(repo.Git("rev-parse", "HEAD~1"))
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, hash, "commit 2", base, "commit 1")
	if got := len(h.app.historyView.compare.files); got != n {
		t.Fatalf("fixture: compare files = %d, want %d", got, n)
	}
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	rows := len(h.app.historyView.compare.tree.treeRows.Rows)
	if rows < n {
		t.Fatalf("fixture: rows = %d, want at least the %d files", rows, n)
	}
	h.app.historyView.compare.fileList.ScrollTo(rows/2, ui.Center)
	h.ui.Frame()
	h.ui.Frame()
	if first, _ := h.app.historyView.compare.fileList.Visible(); first == 0 {
		t.Fatal("fixture: the list did not scroll to its middle")
	}
	return h
}

// The tree of a comparison's changed files builds once when the comparison,
// the view or a collapse choice changes — never per frame: drawing frames
// over the middle of a tree of 5000 files changed between two commits must
// cost no more in allocations, bytes and time than over a 500-file one, and
// no frame may run a Git command.
func TestFrameCostHistoryCompareTree(t *testing.T) {
	small, large := frameCostPair(t, "HistoryCompareTree", func(t *testing.T, scale string) *testHarness {
		return frameCostCompareTreeHarness(t, scale, 500, 5000)
	})
	frameCostAssert(t, "HistoryCompareTree", small, large)
	if large.bytes > small.bytes*3/2+4096 {
		t.Fatalf("HistoryCompareTree large = %d B/frame grows past small %d×1.5+4096 = %d", large.bytes, small.bytes, small.bytes*3/2+4096)
	}
}
