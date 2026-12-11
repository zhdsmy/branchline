//go:build !race

package app

import (
	"slices"
	"testing"
)

// The tab strip costs almost nothing per frame: three tabs against one may
// add at most 6 steady-state allocations a frame — two per tab — because
// the strip is a handful of rows over the same page content. The second
// tab draws both of its dots, uncommitted changes and a background write's
// mark, within the same budget. The one-tab window pays nothing at all: it
// draws no strip.
func TestFrameCostTabStrip(t *testing.T) {
	build := func(t *testing.T, tabs int) *testHarness {
		repo := frameCostLinearRepo(t, "tab-strip-one", 50)
		repoB := frameCostLinearRepo(t, "tab-strip-two", 50)
		h := newTestApp(t)
		h.openRepo(repo.StoreRepo())
		h.drain()
		if tabs >= 2 {
			repoB.WriteFile("untracked.txt", "dirty\n")
			h.app.newTab()
			h.drain()
			h.openRepo(repoB.StoreRepo())
			h.drain()
		}
		if tabs >= 3 {
			h.app.newTab()
			h.drain()
			// The third tab stays empty: the strip must cost the same with
			// or without a repository behind every tab.
		}
		// Land back on the first tab: the steady frame draws its repository
		// page under the strip.
		h.app.switchTab(0)
		h.drain()
		if got := len(h.app.tabs); got != tabs {
			t.Fatalf("fixture: tabs = %d, want %d", got, tabs)
		}
		if tabs >= 2 {
			h.app.tabs[1].mark = tabMarkFinished
			h.ui.Frame()
			for _, label := range []string{dotUncommitted, dotFinished} {
				if got := tabsWithDot(t, h, label); !slices.Contains(got, "tab-strip-two") {
					t.Fatalf("fixture: tabs with the %q dot = %q, want the second among them", label, got)
				}
			}
		}
		return h
	}

	one := frameCostMeasure(t, build(t, 1))
	three := frameCostMeasure(t, build(t, 3))
	frameCostReport(t, "TabStrip", one, three)
	if one.gitCmds != 0 || three.gitCmds != 0 {
		t.Fatalf("tab strip frames ran git commands: one tab %d, three tabs %d", one.gitCmds, three.gitCmds)
	}
	if three.allocs-one.allocs > 6 {
		t.Fatalf("three tabs cost %.0f allocs/frame over one tab's %.0f, want at most 6 — two per tab", three.allocs-one.allocs, one.allocs)
	}
	t.Logf("tab strip steady cost: one tab %.0f allocs/frame, three tabs %.0f, delta %.0f", one.allocs, three.allocs, three.allocs-one.allocs)
}
