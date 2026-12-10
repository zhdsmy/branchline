package diffview

import "testing"

// The shrink order is fixed: statistics leave before the badge, and the
// badge leaves before the level stops fitting anything else, so the
// controls never compete with optional content.
func TestHeaderLevelShrinkOrder(t *testing.T) {
	const (
		controls = 160
		stats    = 60
		badge    = 50
	)
	levelAt := func(avail float32) int {
		return HeaderLevelFor(avail, controls, stats, badge)
	}
	if got := levelAt(500); got != HeaderFull {
		t.Fatalf("ample width level = %d, want full", got)
	}
	if got := levelAt(controls + stats + badge + 2); got != HeaderFull {
		t.Fatalf("exact fit level = %d, want full", got)
	}
	// The slack keeps a borderline fit honest: exactly the measured width
	// already drops a level rather than trusting a zero-margin fit.
	if got := levelAt(controls + stats + badge); got != HeaderNoStats {
		t.Fatalf("borderline fit level = %d, want noStats", got)
	}
	if got := levelAt(controls + badge + 20); got != HeaderNoStats {
		t.Fatalf("width without room for statistics level = %d, want noStats", got)
	}
	if got := levelAt(controls + 10); got != HeaderCompact {
		t.Fatalf("width without room for the badge level = %d, want compact", got)
	}
	// Shrinking through the levels never shows statistics without the badge.
	for avail := float32(500); avail >= controls+stats+badge+2; avail-- {
		if levelAt(avail) != HeaderFull {
			t.Fatalf("level below full at avail %.0f that fits everything", avail)
		}
	}
	seenNoStats, seenCompact := false, false
	for avail := float32(500); avail >= 0; avail-- {
		switch levelAt(avail) {
		case HeaderNoStats:
			seenNoStats = true
			if seenCompact {
				t.Fatalf("noStats after compact while shrinking at avail %.0f", avail)
			}
		case HeaderCompact:
			seenCompact = true
		}
	}
	if !seenNoStats || !seenCompact {
		t.Fatalf("shrink sweep skipped levels: noStats=%v compact=%v", seenNoStats, seenCompact)
	}
	// An empty avail, as the first frame before the header has bounds,
	// keeps the full layout.
	if got := levelAt(0); got != HeaderFull {
		t.Fatalf("empty avail level = %d, want full", got)
	}
	// Content without statistics can still drop the badge: the levels do
	// not depend on content that is absent anyway.
	if got := HeaderLevelFor(controls+20, controls, 0, badge); got != HeaderCompact {
		t.Fatalf("badge-only width without statistics level = %d, want compact", got)
	}
}
