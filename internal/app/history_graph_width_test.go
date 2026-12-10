package app

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/sliceid"
)

// Rendering the History commit list fills the cache with the snapshot's own
// graph slice: the frame path looks the width up through the cache rather
// than scanning on its own.
func TestHistoryGraphWidthCacheUsedByFrame(t *testing.T) {
	repo := newGitRepo(t, "hist-width-cache")
	repo.CommitFile("a.txt", "one\n", "first commit")
	repo.CommitFile("b.txt", "two\n", "second commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()

	cache := &h.app.historyView.graphWidth
	if !cache.Valid {
		t.Fatal("graph width cache empty after rendering the history page")
	}
	if !sliceid.Same(cache.Src, h.app.session.Snapshot().Graph) {
		t.Fatal("graph width cache keyed on a slice other than the snapshot's graph rows")
	}
}
