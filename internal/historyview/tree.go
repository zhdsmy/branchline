package historyview

import (
	"path"

	"github.com/zhdsmy/branchline/internal/changesview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// TreeCache derives the rows of one changed-file tree from its file
// list and the collapse state, exactly as changesview.ListCache does for Local
// Changes: the derivation is valid only for the exact files slice it was
// built from, which the loads replace wholesale rather than mutate, so
// sharing a backing array and length proves the contents unchanged. The
// collapse set enters by revision: comparing the map every frame would cost
// what the tree saves. The indexes below are built once with the rows and
// answer the per-frame selection and click lookups without scanning the
// list.
type TreeCache struct {
	valid       bool
	listID      string
	files       []git.FileChange
	collapseRev uint64

	Rows        []changesview.TreeRow
	rowByFile   map[string]int
	RowByFolder map[string]int
	FlatByPath  map[string]int
}

// Lookup returns the derivation for the list's files at collapseRev,
// building it when the identity, the slice or the revision moved on since
// the last build. Choosing another commit, swapping a comparison's
// direction, collapsing a folder and retrying a failed read each recompute
// the rows once; the frames in between reuse them without allocating.
func (c *TreeCache) Lookup(listID string, files []git.FileChange, collapseRev uint64, collapsed map[string]bool) *TreeCache {
	if c.valid && c.listID == listID && sliceid.Same(c.files, files) && c.collapseRev == collapseRev {
		return c
	}
	c.valid = true
	c.listID = listID
	c.files = files
	c.collapseRev = collapseRev
	c.Rows = changesview.BuildTree(files, collapsed, false)
	c.rowByFile = make(map[string]int, len(files))
	c.RowByFolder = make(map[string]int)
	for i, r := range c.Rows {
		if r.Folder {
			c.RowByFolder[r.FullPath] = i
		} else {
			c.rowByFile[r.File.Path] = i
		}
	}
	c.FlatByPath = make(map[string]int, len(files))
	for i, f := range files {
		c.FlatByPath[f.Path] = i
	}
	return c
}

// RowOfFile is the row the selection rests on while file is the chosen one:
// its own row when it shows, the nearest collapsed ancestor folder when it
// is hidden inside one, or -1 when it is nowhere. The first ancestor found
// walking the path upward is the nearest one visible: an expanded ancestor
// would show everything above it, so no folder closer to the file can sit
// in the rows.
func (c *TreeCache) RowOfFile(filePath string) int {
	if row, ok := c.rowByFile[filePath]; ok {
		return row
	}
	for dir := path.Dir(filePath); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if row, ok := c.RowByFolder[dir]; ok {
			return row
		}
	}
	return -1
}
