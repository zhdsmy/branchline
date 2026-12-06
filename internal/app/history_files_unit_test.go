package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// historyFilesRowText renders one row of the flattened all-files tree as a
// compact assertion string: "F<depth>:<path>" for a folder row,
// "<depth>:<path>" for a file row, with the entry's mode appended when it is
// not the plain file mode so submodule and symlink rows read apart.
func historyFilesRowText(r historyFilesRow) string {
	if r.folder {
		return "F" + strings.Repeat(">", r.depth) + ":" + r.fullPath
	}
	suffix := ""
	switch r.entry.Mode {
	case "160000":
		suffix = " [submodule]"
	case "120000":
		suffix = " [symlink]"
	}
	return strings.Repeat(">", r.depth) + ":" + r.fullPath + suffix
}

// historyFilesRowsText flattens the index of entries with the expansion set
// and joins the row assertion strings.
func historyFilesRowsText(entries []git.TreeEntry, expanded map[string]bool) string {
	index := buildHistoryFilesIndex(entries)
	rows := flattenHistoryFilesRows(index, expanded)
	var lines []string
	for _, r := range rows {
		lines = append(lines, historyFilesRowText(r))
	}
	return strings.Join(lines, "\n")
}

func fileEntry(path string) git.TreeEntry {
	return git.TreeEntry{Path: path, Hash: strings.Repeat("a", 40), Mode: "100644", Size: 12}
}

// The tree of a commit's whole repository groups entries into nested folder
// rows ahead of the file rows of every folder, ordered byte-wise, one row per
// folder level without merging single-child chains.
func TestHistoryFilesFlattenTable(t *testing.T) {
	cases := []struct {
		name     string
		entries  []git.TreeEntry
		expanded map[string]bool
		want     string
	}{
		{
			name:    "empty tree has no rows",
			entries: nil,
			want:    "",
		},
		{
			name: "root files only sort byte-wise at depth zero",
			entries: []git.TreeEntry{
				fileEntry("zeta.txt"),
				fileEntry("alpha.txt"),
				fileEntry("mid.txt"),
			},
			want: ":alpha.txt\n:mid.txt\n:zeta.txt",
		},
		{
			name: "nested folders collapse to root rows and expand one level at a time",
			entries: []git.TreeEntry{
				fileEntry("chain/deep/down/alpha.txt"),
				fileEntry("chain/deep/down/beta.txt"),
				fileEntry("top.txt"),
			},
			// Nothing expanded: only the root's rows show — the chain's
			// topmost folder and the root file. Single-child chains are
			// NOT merged: expanding chain shows deep, not chain/deep/down.
			want: "F:chain\n:top.txt",
		},
		{
			name: "expanded folders open level by level without chain merging",
			entries: []git.TreeEntry{
				fileEntry("chain/deep/down/alpha.txt"),
				fileEntry("top.txt"),
			},
			expanded: map[string]bool{"chain": true, "chain/deep": true},
			want:     "F:chain\nF>:chain/deep\nF>>:chain/deep/down\n:top.txt",
		},
		{
			name: "fully expanded chain nests the files at their depth",
			entries: []git.TreeEntry{
				fileEntry("chain/deep/down/alpha.txt"),
				fileEntry("chain/deep/down/beta.txt"),
			},
			expanded: map[string]bool{"chain": true, "chain/deep": true, "chain/deep/down": true},
			want:     "F:chain\nF>:chain/deep\nF>>:chain/deep/down\n>>>:chain/deep/down/alpha.txt\n>>>:chain/deep/down/beta.txt",
		},
		{
			name: "folder and file sharing the name prefix sort folder first",
			entries: []git.TreeEntry{
				fileEntry("a.txt"),
				fileEntry("a"),
				fileEntry("a/b"),
			},
			// Folder a sorts before both files; the files keep byte order,
			// a before a.txt. Collapsed, a/b hides inside the folder.
			want: "F:a\n:a\n:a.txt",
		},
		{
			name: "folder and file sharing the name prefix with the folder expanded",
			entries: []git.TreeEntry{
				fileEntry("a.txt"),
				fileEntry("a"),
				fileEntry("a/b"),
			},
			expanded: map[string]bool{"a": true},
			want:     "F:a\n>:a/b\n:a\n:a.txt",
		},
		{
			name: "uppercase sorts before lowercase byte-wise",
			entries: []git.TreeEntry{
				fileEntry("lower.txt"),
				fileEntry("Upper.txt"),
				fileEntry("Zed.txt"),
				fileEntry("zed.txt"),
			},
			want: ":Upper.txt\n:Zed.txt\n:lower.txt\n:zed.txt",
		},
		{
			name: "folders sort before files of their folder, not interleaved",
			entries: []git.TreeEntry{
				fileEntry("mm.txt"),
				fileEntry("aa/inside.txt"),
				fileEntry("zz/inside.txt"),
			},
			want: "F:aa\nF:zz\n:mm.txt",
		},
		{
			name: "paths with spaces tabs newlines and non-ASCII names",
			entries: []git.TreeEntry{
				fileEntry("with space/inner file.txt"),
				fileEntry("tab\there.txt"),
				fileEntry("new\nline.txt"),
				fileEntry("héllo wörld/说明.txt"),
			},
			expanded: map[string]bool{"with space": true, "héllo wörld": true},
			want:     "F:héllo wörld\n>:héllo wörld/说明.txt\nF:with space\n>:with space/inner file.txt\n:new\nline.txt\n:tab\there.txt",
		},
		{
			name: "submodule and symlink entries carry their modes",
			entries: []git.TreeEntry{
				{Path: "libs/libsub", Hash: strings.Repeat("b", 40), Mode: "160000", Size: 0},
				{Path: "link.txt", Hash: strings.Repeat("c", 40), Mode: "120000", Size: 9},
				fileEntry("plain.txt"),
			},
			expanded: map[string]bool{"libs": true},
			want:     "F:libs\n>:libs/libsub [submodule]\n:link.txt [symlink]\n:plain.txt",
		},
		{
			name: "expanded paths missing from the tree are ignored",
			entries: []git.TreeEntry{
				fileEntry("real/inside.txt"),
			},
			expanded: map[string]bool{"real": true, "ghost": true, "ghost/nested": true},
			want:     "F:real\n>:real/inside.txt",
		},
		{
			name: "collapsed parent hides everything below even with expanded descendants",
			entries: []git.TreeEntry{
				fileEntry("outer/inner/deep.txt"),
			},
			// outer stays collapsed, so nothing under it shows even though
			// inner is in the expansion set.
			expanded: map[string]bool{"outer/inner": true},
			want:     "F:outer",
		},
		{
			name: "root expansion of every level in byte order across siblings",
			entries: []git.TreeEntry{
				fileEntry("b/x.txt"),
				fileEntry("a/y.txt"),
				fileEntry("b/w.txt"),
				fileEntry("root.txt"),
			},
			expanded: map[string]bool{"a": true, "b": true},
			want:     "F:a\n>:a/y.txt\nF:b\n>:b/w.txt\n>:b/x.txt\n:root.txt",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := historyFilesRowsText(tc.entries, tc.expanded)
			if got != tc.want {
				t.Fatalf("rows =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// The index answers the entry of a full path, so a selection surviving a
// commit switch can re-read the file's entry — its blob hash and mode — in
// the commit the tree belongs to.
func TestHistoryFilesIndexLookup(t *testing.T) {
	sub := git.TreeEntry{Path: "libs/sub", Hash: strings.Repeat("b", 40), Mode: "160000", Size: 0}
	link := git.TreeEntry{Path: "link.txt", Hash: strings.Repeat("c", 40), Mode: "120000", Size: 4}
	plain := git.TreeEntry{Path: "dir/plain.txt", Hash: strings.Repeat("a", 40), Mode: "100644", Size: 12}
	index := buildHistoryFilesIndex([]git.TreeEntry{sub, link, plain})
	for _, want := range []git.TreeEntry{sub, link, plain} {
		got, ok := index.lookup(want.Path)
		if !ok {
			t.Fatalf("lookup %q missing", want.Path)
		}
		if got != want {
			t.Fatalf("lookup %q = %+v, want %+v", want.Path, got, want)
		}
	}
	if _, ok := index.lookup("ghost.txt"); ok {
		t.Fatal("lookup answered a path the tree does not have")
	}
	if _, ok := index.lookup("dir"); ok {
		t.Fatal("lookup answered a folder path: only entries count")
	}
}
