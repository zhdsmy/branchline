package historyview

import (
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// GraphWidthCache is the one-entry cache of the widest lane count of a
// commit graph's rows: the rows slice the width was scanned from, and the
// width. The snapshot's graph rows are regenerated whole on every load, so
// the identity of the slice is the identity of its contents: while the same
// backing array and length arrive, the scan cannot have a different answer.
type GraphWidthCache struct {
	Src   []git.GraphRow
	width int
	Valid bool
}

// GraphWidth is the widest lane count of the graph rows, at least one
// so the graph column keeps room for the dot of a lane-less row. Scanning
// every row of a long history on every frame costs real time once Load More
// deepens the walk, so the answer is cached on the slice itself: a hit —
// the very slice a previous scan answered for — skips the scan, a miss
// scans and replaces the entry. Retaining the source in the cache keeps its
// backing array alive, so a new graph can never reuse its address.
func GraphWidth(c *GraphWidthCache, rows []git.GraphRow) int {
	if c.Valid && sliceid.Same(c.Src, rows) {
		return c.width
	}
	width := 1
	for _, r := range rows {
		width = max(width, r.Width)
	}
	c.Src = rows
	c.width = width
	c.Valid = true
	return width
}
