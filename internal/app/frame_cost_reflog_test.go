//go:build !race

package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The Reflog dialog renders its rows through a virtualized ui.List with
// pre-formatted entry dates and row labels: drawing a frame after loading
// 200 entries must cost no more than with 20, and no frame may run a Git
// command.
func TestFrameCostReflogDialog(t *testing.T) {
	small, large := frameCostPair(t, "ReflogDialog", func(t *testing.T, scale string) *testHarness {
		n := 20
		if scale == "large" {
			n = 200
		}
		repo := reflogBigFixture(t, "frame-cost-reflog-"+scale, n)
		h := openReflogHarness(t, repo)
		if scale == "large" {
			btn, ok := h.ui.AccessByRole(ui.RoleButton, "Load More")
			if !ok {
				t.Fatalf("fixture: missing Load More for %d entries", n)
			}
			h.ui.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
			h.ui.Frame()
			h.drain()
		}
		if got := len(reflogStateOf(h).entries); got != n {
			t.Fatalf("fixture: loaded %d entries, want %d", got, n)
		}
		return h
	})
	frameCostAssert(t, "ReflogDialog", small, large)
}
