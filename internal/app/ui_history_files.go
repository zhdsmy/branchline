package app

import (
	"path"
	"sort"

	"github.com/zhdsmy/branchline/internal/git"
)

// historyFilesRow is one row of the all-files tree of a commit: either a
// folder row or an entry row. Depth counts rows, not path segments, so the
// children of a folder are exactly one level deeper than it.
type historyFilesRow struct {
	depth int
	// folder is set on a folder row, whose display is its bare name.
	folder  bool
	display string
	// fullPath is the row's complete path inside the repository, which the
	// expansion state keys on and the row identity derives from.
	fullPath string
	// entry is the tree entry of a file row.
	entry git.TreeEntry
}

// historyFilesFolder is the mutable tree buildHistoryFilesIndex assembles
// before the rows derive from it: the entries of the folder itself and its
// subfolders by their next segment.
type historyFilesFolder struct {
	entries []git.TreeEntry
	folders map[string]*historyFilesFolder
	order   []string
}

func (f *historyFilesFolder) child(segment string) *historyFilesFolder {
	if f.folders == nil {
		f.folders = make(map[string]*historyFilesFolder)
	}
	sub, ok := f.folders[segment]
	if !ok {
		sub = &historyFilesFolder{}
		f.folders[segment] = sub
		f.order = append(f.order, segment)
	}
	return sub
}

// historyFilesIndex is the nested folder index of one commit's tree entries.
// It is built once, inside the background read of the tree, and treated as
// immutable afterwards: the UI thread derives rows from it and looks entries
// up by path without ever scanning or sorting the entries again.
type historyFilesIndex struct {
	root   *historyFilesFolder
	byPath map[string]git.TreeEntry
}

// lookup returns the entry of one full path: the blob hash, mode and size a
// file of the tree carries in the index's commit. Folders are not entries,
// so a folder's path answers false.
func (x *historyFilesIndex) lookup(path string) (git.TreeEntry, bool) {
	entry, ok := x.byPath[path]
	return entry, ok
}

// buildHistoryFilesIndex files every entry of the tree under the folder its
// path names and records it by its full path. Entries are treated as opaque:
// paths with spaces, tabs, newlines or non-ASCII names split on slashes like
// any other, and submodule or symlink entries file exactly where blobs do.
func buildHistoryFilesIndex(entries []git.TreeEntry) *historyFilesIndex {
	index := &historyFilesIndex{
		root:   &historyFilesFolder{},
		byPath: make(map[string]git.TreeEntry, len(entries)),
	}
	for _, e := range entries {
		segments := splitSlash(e.Path)
		folder := index.root
		for _, segment := range segments[:len(segments)-1] {
			folder = folder.child(segment)
		}
		folder.entries = append(folder.entries, e)
		index.byPath[e.Path] = e
	}
	return index
}

// flattenHistoryFilesRows derives the rows of the tree for one expansion
// set: folder rows before file rows inside every folder, each ordered
// byte-wise by name, one row per folder level without merging single-child
// chains so every level of the path stays visible. Folders are collapsed by
// default: only the root's rows show until a folder's full path enters the
// expansion set, and expansion paths the tree does not have are ignored.
func flattenHistoryFilesRows(index *historyFilesIndex, expanded map[string]bool) []historyFilesRow {
	var rows []historyFilesRow
	flattenHistoryFilesFolder(index.root, "", 0, expanded, &rows)
	return rows
}

// flattenHistoryFilesFolder appends the rows of folder, already at depth, in
// display order: subfolders first byte-ordered by their bare segment, then
// the folder's own entries byte-ordered by path. An expanded subfolder's
// rows follow its row recursively; a collapsed one stops at its own row.
func flattenHistoryFilesFolder(folder *historyFilesFolder, prefix string, depth int, expanded map[string]bool, rows *[]historyFilesRow) {
	segments := append([]string(nil), folder.order...)
	sort.Strings(segments)
	for _, segment := range segments {
		sub := folder.folders[segment]
		full := segment
		if prefix != "" {
			full = prefix + "/" + segment
		}
		*rows = append(*rows, historyFilesRow{
			depth:    depth,
			folder:   true,
			display:  segment,
			fullPath: full,
		})
		if expanded[full] {
			flattenHistoryFilesFolder(sub, full, depth+1, expanded, rows)
		}
	}

	sorted := append([]git.TreeEntry(nil), folder.entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for _, e := range sorted {
		*rows = append(*rows, historyFilesRow{
			depth:    depth,
			display:  path.Base(e.Path),
			fullPath: e.Path,
			entry:    e,
		})
	}
}
