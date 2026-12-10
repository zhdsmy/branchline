package historyview

const (
	// RefBadgeMinWidth is the least width one ref badge shrinks to: the 10
	// DIP of its horizontal padding leave 26 DIP of text, two to three
	// glyphs and the ellipsis, which is as far as a badge can shrink and
	// still read as one. Badges narrower than this would cut mid-word
	// without saying anything, so the row folds the ones that no longer
	// fit behind a "+N" pill instead.
	RefBadgeMinWidth = 36.0
	// refBadgeFoldReserve is the room the fold reserves for the "+N" pill
	// itself — its text, padding and surrounding gaps — when counting how
	// many badges stay visible.
	refBadgeFoldReserve = 40.0
	// RefBadgeGap is the gap of the subject column the badges sit in, which
	// the fold arithmetic and natural width check account for.
	RefBadgeGap = 5.0
)

// RefBadgeFold counts how many of the leading badges stay visible in avail
// DIP: all of them while even their minimum widths fit, and otherwise as
// many as fit their minimum widths next to the reserve the "+N" pill needs —
// at least the first, which is the HEAD badge of the commit the user most
// likely looks for. A zero avail — the column's first frame, whose previous
// width is not known yet — folds nothing.
func RefBadgeFold(count int, avail float32) int {
	if avail <= 0 || count == 0 {
		return count
	}
	if float32(count)*RefBadgeMinWidth+float32(count)*RefBadgeGap <= avail {
		return count
	}
	keep := int((avail - refBadgeFoldReserve + RefBadgeGap) / (RefBadgeMinWidth + RefBadgeGap))
	return max(keep, 1)
}
