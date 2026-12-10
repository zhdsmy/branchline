package changesview

import (
	"sync"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// fileRowKey is the key of a row git reports twice for one path: the path
// and the row's status letter — as a file removed from the index but kept
// on disk, which is deleted among the tracked changes and untracked at
// once — plus the row's place among the path's rows, so rows identical in
// both still key apart and can never panic the list.
type fileRowKey struct {
	path   string
	status byte
	n      int
}

// FileRowKeys keys every row of the list. A path only one row shows keys
// by the path alone, so the row keeps its key — and with it the list's
// selection — when the file's status letter changes under it, as a
// modified file deleted on disk does. The path's first row keeps the plain
// key when git reports it twice, and the further rows key by path, status
// and place; the list requires unique keys, and two rows of one key panic
// the frame.
//
// The derivation is one pass over the files, so it runs once per file
// slice rather than once a frame: the virtual list's frames cost the same
// however many files the commit changed. The memo keys on the slice
// itself, as the views' derivations do — a reload replaces the slice
// wholesale rather than mutating it — and keeps it whole, so a later slice
// can never reuse its backing array and read the keys of another list.
func FileRowKeys(files []git.FileChange) []any {
	fileRowKeyMemo.mu.Lock()
	defer fileRowKeyMemo.mu.Unlock()
	if fileRowKeyMemo.valid && sliceid.Same(fileRowKeyMemo.src, files) {
		return fileRowKeyMemo.keys
	}
	keys := deriveFileRowKeys(files)
	fileRowKeyMemo.valid = true
	fileRowKeyMemo.src = files
	fileRowKeyMemo.keys = keys
	return keys
}

// fileRowKeyMemo is the one-entry cache behind FileRowKeys: the file slice
// the keys were derived from, retained whole, and the keys. Frames of an
// unchanged file list hit it and derive nothing. The lists of one window
// never alternate in a frame — a page shows one at a time — so one entry
// misses only on the load replacing the slice. The mutex is for the tests
// driving windows of their own; the view thread holds it for nanoseconds.
var fileRowKeyMemo struct {
	mu    sync.Mutex
	valid bool
	src   []git.FileChange
	keys  []any
}

// deriveFileRowKeys builds the row keys of one file list, as FileRowKeys
// describes them.
func deriveFileRowKeys(files []git.FileChange) []any {
	counts := make(map[string]int, len(files))
	dups := false
	for _, f := range files {
		counts[f.Path]++
		if counts[f.Path] > 1 {
			dups = true
		}
	}
	keys := make([]any, len(files))
	if !dups {
		for i, f := range files {
			keys[i] = f.Path
		}
		return keys
	}
	seen := make(map[string]int, len(files))
	for i, f := range files {
		seen[f.Path]++
		if counts[f.Path] == 1 || seen[f.Path] == 1 {
			keys[i] = f.Path
		} else {
			keys[i] = fileRowKey{path: f.Path, status: f.Status, n: seen[f.Path]}
		}
	}
	return keys
}
