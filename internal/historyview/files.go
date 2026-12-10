package historyview

import (
	"path"
	"sort"
	"strings"

	"github.com/zhdsmy/branchline/internal/changesview"
	"github.com/zhdsmy/branchline/internal/git"
)

// ContentKind is what the right pane of the all-files view shows for
// the selected file: its text lines, or the reason there is nothing to
// display as lines.
type ContentKind uint8

const (
	ContentText ContentKind = iota
	ContentEmpty
	ContentBinary
	ContentTooLarge
	ContentSubmodule
	ContentSymlink
)

// FilesRow is one row of the all-files tree of a commit: either a
// folder row or an entry row. Depth counts rows, not path segments, so the
// children of a folder are exactly one level deeper than it.
type FilesRow struct {
	Depth int
	// Folder is set on a folder row, whose display is its bare name.
	Folder  bool
	Display string
	// FullPath is the row's complete path inside the repository, which the
	// expansion state keys on and the row identity derives from.
	FullPath string
	// Entry is the tree entry of a file row.
	Entry git.TreeEntry
}

// filesFolder is the mutable tree BuildFilesIndex assembles
// before the rows derive from it: the entries of the folder itself and its
// subfolders by their next segment.
type filesFolder struct {
	entries []git.TreeEntry
	folders map[string]*filesFolder
	order   []string
}

func (f *filesFolder) child(segment string) *filesFolder {
	if f.folders == nil {
		f.folders = make(map[string]*filesFolder)
	}
	sub, ok := f.folders[segment]
	if !ok {
		sub = &filesFolder{}
		f.folders[segment] = sub
		f.order = append(f.order, segment)
	}
	return sub
}

// FilesIndex is the nested folder index of one commit's tree entries.
// It is built once, inside the background read of the tree, and treated as
// immutable afterwards: the UI thread derives rows from it and looks entries
// up by path without ever scanning or sorting the entries again.
type FilesIndex struct {
	root   *filesFolder
	ByPath map[string]git.TreeEntry
}

// Lookup returns the entry of one full path: the blob hash, mode and size a
// file of the tree carries in the index's commit. Folders are not entries,
// so a folder's path answers false.
func (x *FilesIndex) Lookup(path string) (git.TreeEntry, bool) {
	entry, ok := x.ByPath[path]
	return entry, ok
}

// BuildFilesIndex files every entry of the tree under the folder its
// path names and records it by its full path. Entries are treated as opaque:
// paths with spaces, tabs, newlines or non-ASCII names split on slashes like
// any other, and submodule or symlink entries file exactly where blobs do.
func BuildFilesIndex(entries []git.TreeEntry) *FilesIndex {
	index := &FilesIndex{
		root:   &filesFolder{},
		ByPath: make(map[string]git.TreeEntry, len(entries)),
	}
	for _, e := range entries {
		segments := changesview.SplitSlash(e.Path)
		folder := index.root
		for _, segment := range segments[:len(segments)-1] {
			folder = folder.child(segment)
		}
		folder.entries = append(folder.entries, e)
		index.ByPath[e.Path] = e
	}
	return index
}

// flattenFilesRows derives the rows of the tree for one expansion
// set: folder rows before file rows inside every folder, each ordered
// byte-wise by name, one row per folder level without merging single-child
// chains so every level of the path stays visible. Folders are collapsed by
// default: only the root's rows show until a folder's full path enters the
// expansion set, and expansion paths the tree does not have are ignored.
func flattenFilesRows(index *FilesIndex, expanded map[string]bool) []FilesRow {
	var rows []FilesRow
	flattenFilesFolder(index.root, "", 0, expanded, &rows)
	return rows
}

// flattenFilesFolder appends the rows of folder, already at depth, in
// display order: subfolders first byte-ordered by their bare segment, then
// the folder's own entries byte-ordered by path. An expanded subfolder's
// rows follow its row recursively; a collapsed one stops at its own row.
func flattenFilesFolder(folder *filesFolder, prefix string, depth int, expanded map[string]bool, rows *[]FilesRow) {
	segments := append([]string(nil), folder.order...)
	sort.Strings(segments)
	for _, segment := range segments {
		sub := folder.folders[segment]
		full := segment
		if prefix != "" {
			full = prefix + "/" + segment
		}
		*rows = append(*rows, FilesRow{
			Depth:    depth,
			Folder:   true,
			Display:  segment,
			FullPath: full,
		})
		if expanded[full] {
			flattenFilesFolder(sub, full, depth+1, expanded, rows)
		}
	}

	sorted := append([]git.TreeEntry(nil), folder.entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for _, e := range sorted {
		*rows = append(*rows, FilesRow{
			Depth:    depth,
			Display:  path.Base(e.Path),
			FullPath: e.Path,
			Entry:    e,
		})
	}
}

// FilesFlatCache is the one-entry cache of the flattened rows: the
// tree index and expansion revision they were derived from, the rows, and
// the row lookups by path. Frames of an unchanged tree and expansion reuse
// the rows; expanding a folder or loading another commit's tree rebuilds
// them once.
type FilesFlatCache struct {
	index       *FilesIndex
	rev         uint64
	Rows        []FilesRow
	RowByFolder map[string]int
	RowByFile   map[string]int
}

// Lookup returns the derivation for the state's tree index and expansion
// revision, building it when either moved on.
func (c *FilesFlatCache) Lookup(index *FilesIndex, rev uint64, expanded map[string]bool) *FilesFlatCache {
	if c.index == index && c.rev == rev {
		return c
	}
	c.index = index
	c.rev = rev
	c.Rows = flattenFilesRows(index, expanded)
	c.RowByFolder = make(map[string]int)
	c.RowByFile = make(map[string]int)
	for i, r := range c.Rows {
		if r.Folder {
			c.RowByFolder[r.FullPath] = i
		} else {
			c.RowByFile[r.FullPath] = i
		}
	}
	return c
}

// FilesContentResult is the background-worker payload of one blob
// read: the classification the pane shows, with the text lines already
// split and cleaned so the UI thread never scans the content again.
type FilesContentResult struct {
	Kind   ContentKind
	Lines  []string
	Target string
}

// ClassifyFilesContent decides what the blob of one entry is: a
// symlink's target, an empty file, a binary file — a NUL within the first
// 8000 bytes — or text. Text lines split on line feeds with nothing after a
// trailing one counting as a line, the carriage return of a CRLF ending
// stripped, and bytes that are not valid UTF-8 replaced by the replacement
// character.
func ClassifyFilesContent(entry git.TreeEntry, data []byte) FilesContentResult {
	if entry.Mode == "120000" {
		return FilesContentResult{Kind: ContentSymlink, Target: string(data)}
	}
	if len(data) == 0 {
		return FilesContentResult{Kind: ContentEmpty}
	}
	probe := data
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	for _, b := range probe {
		if b == 0 {
			return FilesContentResult{Kind: ContentBinary}
		}
	}
	text := strings.ToValidUTF8(string(data), "�")
	parts := strings.Split(text, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	lines := make([]string, len(parts))
	for i, line := range parts {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return FilesContentResult{Kind: ContentText, Lines: lines}
}
