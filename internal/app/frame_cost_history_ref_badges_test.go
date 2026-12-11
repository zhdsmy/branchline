//go:build !race

package app

import (
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The ref badges of a History row: frames over a commit 5000 branches point
// at must cost no more per frame than over one 10 branches point at, as the
// badges past the row's width fold into the "+N" pill without ever being
// measured. The frame that mounts the row, before the row has a width of its
// own, must fold them too rather than lay all 5000 out once: its
// allocations stay within four times the small fixture's, where the large
// sidebar's own 5000 rows add about three each and every laid-out badge
// added over a hundred.
func TestFrameCostHistoryRefBadges(t *testing.T) {
	mount := map[string]uint64{}
	small, large := frameCostPair(t, "HistoryRefBadges", func(t *testing.T, scale string) *testHarness {
		n := 10
		if scale == "large" {
			n = 5000
		}
		repo := frameCostSidebarRepo(t, "ref-badges-"+scale, n, 0, 0, 0)
		h := newTestApp(t)
		h.app.route.page = pageHistory
		h.openRepo(repo.StoreRepo())
		h.queue.Drain(t)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		h.ui.Frame()
		runtime.ReadMemStats(&after)
		mount[scale] = after.Mallocs - before.Mallocs
		h.drain()
		if scale == "large" && !slices.ContainsFunc(h.ui.Texts(), isFoldPill) {
			t.Fatalf("large fixture shows no \"+N\" pill: %q", h.ui.Texts())
		}
		return h
	})
	frameCostAssert(t, "HistoryRefBadges", small, large)
	t.Logf("HistoryRefBadges mount frame | small %d allocs | large %d allocs", mount["small"], mount["large"])
	if mount["large"] > 4*mount["small"] {
		t.Fatalf("the frame mounting a commit with 5000 branches allocates %d, past 4 × %d of one with 10", mount["large"], mount["small"])
	}
}

// isFoldPill reports whether text is the "+N" pill of folded badges.
func isFoldPill(text string) bool {
	n, err := strconv.Atoi(strings.TrimPrefix(text, "+"))
	return strings.HasPrefix(text, "+") && err == nil && n > 0
}
