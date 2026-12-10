package changesview

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// treeChanges is a changesTree fixture shorthand: an untracked file at path,
// or a rename when orig is set.
func treeChange(p, orig string) git.FileChange {
	f := git.FileChange{Path: p, Status: '?'}
	if orig != "" {
		f = git.FileChange{Path: p, OrigPath: orig, Status: 'R'}
	}
	return f
}

// treeRowsOf flattens rows into "depth:display" (folders) or
// "depth:file:display" lines, so every assertion compares the shape of the
// whole tree in one string.
func treeRowsOf(rows []TreeRow) string {
	var lines []string
	for _, r := range rows {
		if r.Folder {
			lines = append(lines, fmt.Sprintf("%d:folder:%s:%s:%d", r.Depth, r.FullPath, r.Display, r.Count))
		} else {
			lines = append(lines, fmt.Sprintf("%d:file:%s:%s", r.Depth, r.File.Path, r.Display))
		}
	}
	return strings.Join(lines, "\n")
}

func TestTreeSortsFoldersBeforeFilesBytewise(t *testing.T) {
	// Inside every folder the subfolders come before the files, each ordered
	// by byte-wise name, and files at the root sit at depth 0.
	rows := BuildTree([]git.FileChange{
		treeChange("zeta.txt", ""),
		treeChange("beta/two.txt", ""),
		treeChange("alpha/one.txt", ""),
		treeChange("alpha/aaa.txt", ""),
		treeChange("Alpha/upper.txt", ""),
		treeChange("mid.txt", ""),
	}, nil, false)
	want := strings.Join([]string{
		"0:folder:Alpha:Alpha:1",
		"1:file:Alpha/upper.txt:upper.txt",
		"0:folder:alpha:alpha:2",
		"1:file:alpha/aaa.txt:aaa.txt",
		"1:file:alpha/one.txt:one.txt",
		"0:folder:beta:beta:1",
		"1:file:beta/two.txt:two.txt",
		"0:file:mid.txt:mid.txt",
		"0:file:zeta.txt:zeta.txt",
	}, "\n")
	if got := treeRowsOf(rows); got != want {
		t.Fatalf("tree rows =\n%s\nwant\n%s", got, want)
	}
}

func TestTreeMergesSingleChildChains(t *testing.T) {
	// A folder chain where every folder holds nothing but the next single
	// folder merges into one row carrying the joined path a/b/c, ending where
	// files or a second child appear; a folder holding only one file is a
	// row of its own, not merged away.
	rows := BuildTree([]git.FileChange{
		treeChange("a/b/c/one.txt", ""),
		treeChange("a/b/c/two.txt", ""),
		treeChange("solo/only.txt", ""),
		treeChange("split/x/one.txt", ""),
		treeChange("split/y/two.txt", ""),
	}, nil, false)
	want := strings.Join([]string{
		"0:folder:a/b/c:a/b/c:2",
		"1:file:a/b/c/one.txt:one.txt",
		"1:file:a/b/c/two.txt:two.txt",
		"0:folder:solo:solo:1",
		"1:file:solo/only.txt:only.txt",
		"0:folder:split:split:2",
		"1:folder:split/x:x:1",
		"2:file:split/x/one.txt:one.txt",
		"1:folder:split/y:y:1",
		"2:file:split/y/two.txt:two.txt",
	}, "\n")
	if got := treeRowsOf(rows); got != want {
		t.Fatalf("tree rows =\n%s\nwant\n%s", got, want)
	}
}

func TestTreeCountsFilesAtEveryDepth(t *testing.T) {
	// The count of a folder row covers its files at every level below, not
	// only the files it holds itself.
	rows := BuildTree([]git.FileChange{
		treeChange("top/one.txt", ""),
		treeChange("top/inner/two.txt", ""),
		treeChange("top/inner/deep/three.txt", ""),
	}, nil, false)
	var top, inner, deep *TreeRow
	for i := range rows {
		if rows[i].Folder {
			switch rows[i].FullPath {
			case "top":
				top = &rows[i]
			case "top/inner":
				inner = &rows[i]
			case "top/inner/deep":
				deep = &rows[i]
			}
		}
	}
	if top == nil || inner == nil || deep == nil {
		t.Fatalf("folder rows missing: %s", treeRowsOf(rows))
	}
	if top.Count != 3 || inner.Count != 2 || deep.Count != 1 {
		t.Fatalf("counts = top %d inner %d deep %d, want 3/2/1", top.Count, inner.Count, deep.Count)
	}
}

func TestTreeCollapsedFolderKeepsRowHidesChildren(t *testing.T) {
	// A collapsed folder row stays in the output keyed by its merged path,
	// while everything under it leaves; other folders are unaffected.
	rows := BuildTree([]git.FileChange{
		treeChange("a/b/c/one.txt", ""),
		treeChange("a/b/c/two.txt", ""),
		treeChange("other/x.txt", ""),
	}, map[string]bool{"a/b/c": true}, false)
	want := strings.Join([]string{
		"0:folder:a/b/c:a/b/c:2",
		"0:folder:other:other:1",
		"1:file:other/x.txt:x.txt",
	}, "\n")
	if got := treeRowsOf(rows); got != want {
		t.Fatalf("collapsed tree rows =\n%s\nwant\n%s", got, want)
	}
}

func TestTreeExpandAllIgnoresCollapse(t *testing.T) {
	// The filtered view expands every folder: the collapse state changes
	// nothing while it applies.
	files := []git.FileChange{
		treeChange("a/b/one.txt", ""),
		treeChange("a/b/two.txt", ""),
	}
	collapsed := map[string]bool{"a/b": true}
	open := BuildTree(files, nil, true)
	shut := BuildTree(files, collapsed, true)
	if got, want := treeRowsOf(shut), treeRowsOf(open); got != want {
		t.Fatalf("expandAll rows differ by collapse state:\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(treeRowsOf(open), "1:file:a/b/one.txt") {
		t.Fatalf("expanded rows missing the files: %s", treeRowsOf(open))
	}
}

func TestTreeRenameFilesUnderNewPath(t *testing.T) {
	// A renamed file is filed under the path it has now, displaying its bare
	// new name with the full original path after the arrow.
	rows := BuildTree([]git.FileChange{
		treeChange("newdir/newname.txt", "olddir/oldname.txt"),
	}, nil, false)
	want := strings.Join([]string{
		"0:folder:newdir:newdir:1",
		"1:file:newdir/newname.txt:newname.txt ← olddir/oldname.txt",
	}, "\n")
	if got := treeRowsOf(rows); got != want {
		t.Fatalf("rename tree rows =\n%s\nwant\n%s", got, want)
	}
}
