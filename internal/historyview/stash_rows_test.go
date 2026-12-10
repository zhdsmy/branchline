package historyview

import (
	"fmt"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/graphtest"
)

// rowCommits builds a linear commit chain of n commits whose hashes
// are short synthetic hex strings: index 0 the newest. Parent links chain
// newest to oldest, the oldest a root.
func rowCommits(n int) []git.Commit {
	commits := make([]git.Commit, n)
	for i := 0; i < n; i++ {
		h := fmt.Sprintf("%040x", 0x100+i)
		commits[i] = git.Commit{Hash: h, Subject: fmt.Sprintf("commit %d", n-i)}
		if i+1 < n {
			commits[i].Parents = []string{fmt.Sprintf("%040x", 0x100+i+1)}
		}
	}
	return commits
}

// rowStashes builds n stash entries on base, newest first as git
// reports them: stash@{0} first. Their hashes and parents are synthetic but
// shaped as real stashes are: base, index, and untracked when withUntracked.
func rowStashes(base string, n int, withUntracked bool) []git.Stash {
	stashes := make([]git.Stash, n)
	for i := 0; i < n; i++ {
		hash := fmt.Sprintf("%040x", 0x800+i)
		parents := []string{base, fmt.Sprintf("%040x", 0x900+i)}
		if withUntracked {
			parents = append(parents, fmt.Sprintf("%040x", 0xa00+i))
		}
		stashes[i] = git.Stash{
			Index:   i,
			Name:    fmt.Sprintf("stash@{%d}", i),
			Hash:    hash,
			Parents: parents,
			Message: fmt.Sprintf("On main: work %d", i),
		}
	}
	return stashes
}

// deriveRows derives display rows for the fixture through a fresh cache,
// laying the input commits out with the plain lane graph as a snapshot of
// an unfiltered history carries it.
func deriveRows(commits []git.Commit, stashes []git.Stash, hide, firstParent bool) RowsResult {
	return deriveRowsWithGraph(commits, git.Graph(commits), stashes, hide, firstParent)
}

// deriveRowsWithGraph is deriveRows with the input graph chosen by the
// caller, as a snapshot carries it.
func deriveRowsWithGraph(commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, hide, firstParent bool) RowsResult {
	var c RowsCache
	return deriveDisplayRows(&c, commits, graph, stashes, hide, firstParent)
}

// rowKinds renders the derivation as a string, one character per row: 'c'
// for a commit, 's' for a stash. It makes row order assertions read as the
// list looks.
func rowKinds(r RowsResult) string {
	out := make([]byte, r.Count())
	for i := 0; i < r.Count(); i++ {
		row := r.Row(i)
		if row.Stash >= 0 {
			out[i] = 's'
		} else {
			out[i] = 'c'
		}
	}
	return string(out)
}

// stashRowsOf lists the display rows of the stashes in row order, as (row,
// stash index) pairs.
func stashRowsOf(r RowsResult) [][2]int {
	var out [][2]int
	for i := 0; i < r.Count(); i++ {
		row := r.Row(i)
		if row.Stash >= 0 {
			out = append(out, [2]int{i, row.Stash})
		}
	}
	return out
}

// assertGraphNoDangling verifies the derived graph closes every lane and
// its row count matches the display rows.
func assertGraphNoDangling(t *testing.T, r RowsResult) {
	t.Helper()
	if len(r.Graph) != r.Count() {
		t.Fatalf("graph rows = %d, display rows = %d, want equal", len(r.Graph), r.Count())
	}
	graphtest.AssertNoDanglingLanes(t, r.Graph)
}

// assertStashLaneJoinsBase verifies the stash row descends with exactly
// one line: its single parent is the base commit, so exactly one bottom
// segment leaves the row. Lines toward the index or untracked parents
// would add segments — and dangle, since the walk never lists them.
func assertStashLaneJoinsBase(t *testing.T, r RowsResult, stashRow int) {
	t.Helper()
	if stashRow+1 >= len(r.Graph) {
		t.Fatalf("stash row %d has no row below it for a base", stashRow)
	}
	bottoms := 0
	for _, s := range r.Graph[stashRow].Segments {
		if s.Kind == git.SegmentBottom {
			bottoms++
		}
	}
	if bottoms != 1 {
		t.Fatalf("stash row %d bottom segments = %d, want the single line toward its base commit: %v", stashRow, bottoms, r.Graph[stashRow].Segments)
	}
}

// A stash appears as its own row directly above the commit it was made on,
// whichever position the base commit holds in the list.
func TestStashRowsAboveBase(t *testing.T) {
	positions := []struct {
		name     string
		commits  int
		baseFrom int // index of the base commit in the newest-first chain
	}{
		{"base in the middle", 7, 3},
		{"base first", 5, 0},
		{"base last", 5, 4},
	}
	for _, pos := range positions {
		t.Run(pos.name, func(t *testing.T) {
			commits := rowCommits(pos.commits)
			base := commits[pos.baseFrom]
			stashes := rowStashes(base.Hash, 1, false)

			r := deriveRows(commits, stashes, false, false)

			if r.Count() != pos.commits+1 {
				t.Fatalf("row count = %d, want %d commits plus one stash", r.Count(), pos.commits+1)
			}
			want := pos.baseFrom
			got := -1
			for i := 0; i < r.Count(); i++ {
				row := r.Row(i)
				if row.Stash >= 0 {
					got = i
				}
				if row.Commit == pos.baseFrom {
					if got >= 0 && i != got+1 {
						t.Fatalf("base commit at row %d, stash row at %d, want the stash directly above", i, got)
					}
				}
			}
			if got != want {
				t.Fatalf("stash row = %d, want %d (directly above base at %d)", got, want, pos.baseFrom)
			}
			if r.Row(got).Commit != -1 || r.Row(got).Stash != 0 {
				t.Fatalf("stash row content = %+v, want commit -1 stash 0", r.Row(got))
			}
			if row := r.Row(got + 1); row.Commit != pos.baseFrom || row.Stash != -1 {
				t.Fatalf("row below stash = %+v, want the base commit at index %d", row, pos.baseFrom)
			}
			assertGraphNoDangling(t, r)
			assertStashLaneJoinsBase(t, r, got)
			if !r.StashNames["stash@{0}"] {
				t.Fatalf("stashNames = %v, want stash@{0} among them", r.StashNames)
			}
			if r.CommitRowAt(pos.baseFrom) != got+1 {
				t.Fatalf("commitRowAt(%d) = %d, want %d", pos.baseFrom, r.CommitRowAt(pos.baseFrom), got+1)
			}
		})
	}
}

// Two stashes made on the same commit stack above it, the newest —
// stash@{0} — on top.
func TestStashRowsSameBaseOrder(t *testing.T) {
	commits := rowCommits(5)
	base := commits[2]
	stashes := rowStashes(base.Hash, 2, true)

	r := deriveRows(commits, stashes, false, false)

	if r.Count() != 7 {
		t.Fatalf("row count = %d, want 5 commits plus two stashes", r.Count())
	}
	pairs := stashRowsOf(r)
	if len(pairs) != 2 {
		t.Fatalf("stash rows = %v, want exactly two", pairs)
	}
	// stash@{0} is index 0 of the stash list and must sit above stash@{1}.
	if pairs[0][1] != 0 || pairs[1][1] != 1 {
		t.Fatalf("stash rows = %v, want stash@{0} above stash@{1}", pairs)
	}
	if pairs[1][0] != pairs[0][0]+1 {
		t.Fatalf("stash rows at %d and %d, want them adjacent", pairs[0][0], pairs[1][0])
	}
	baseRow := pairs[1][0] + 1
	if row := r.Row(baseRow); row.Commit != 2 || row.Stash != -1 {
		t.Fatalf("row %d = %+v, want the base commit of index 2", baseRow, row)
	}
	assertGraphNoDangling(t, r)
	assertStashLaneJoinsBase(t, r, pairs[0][0])
	assertStashLaneJoinsBase(t, r, pairs[1][0])
	if !r.StashNames["stash@{0}"] || !r.StashNames["stash@{1}"] {
		t.Fatalf("stashNames = %v, want both entries", r.StashNames)
	}
}

// A stash whose base commit is not in the loaded list never appears: the
// walk has not reached it, or a filter keeps it out.
func TestStashRowsBaseOutsideList(t *testing.T) {
	commits := rowCommits(5)
	stashes := rowStashes("deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", 1, false)

	r := deriveRows(commits, stashes, false, false)

	if r.Count() != len(commits) {
		t.Fatalf("row count = %d, want the %d commits alone", r.Count(), len(commits))
	}
	if len(stashRowsOf(r)) != 0 {
		t.Fatalf("stash rows = %v, want none: the base commit is not in the walk", stashRowsOf(r))
	}
	// Nothing to show means the snapshot's own rows and graph: no copies,
	// no recomputation — the identity mapping and the input graph slice.
	if r.rows != nil {
		t.Fatalf("rows = %v, want nil (the identity mapping) with nothing to insert", r.rows)
	}
	if len(r.Graph) != len(commits) {
		t.Fatalf("graph rows = %d, want the input's %d", len(r.Graph), len(commits))
	}
	graphtest.AssertNoDanglingLanes(t, r.Graph)
}

// Without any stash — none recorded, or the filter hiding them — the
// derivation is the input itself: no row slice at all, the very graph the
// caller passed in.
func TestStashRowsPassthrough(t *testing.T) {
	commits := rowCommits(6)
	graph := git.Graph(commits)

	t.Run("no stashes", func(t *testing.T) {
		r := deriveRowsWithGraph(commits, graph, nil, false, false)
		if r.rows != nil {
			t.Fatal("rows built with nothing to insert, want the nil identity mapping")
		}
		if len(r.Graph) != len(graph) || &r.Graph[0] != &graph[0] {
			t.Fatal("graph recomputed with nothing to insert, want the input slice itself")
		}
		if r.Count() != len(commits) || rowKinds(r) != "cccccc" {
			t.Fatalf("rows = %q of %d, want six commits", rowKinds(r), r.Count())
		}
		if len(r.StashNames) != 0 {
			t.Fatalf("stashNames = %v, want none", r.StashNames)
		}
	})

	t.Run("filter hides stashes", func(t *testing.T) {
		stashes := rowStashes(commits[1].Hash, 1, true)
		r := deriveRowsWithGraph(commits, graph, stashes, true, false)
		if r.rows != nil {
			t.Fatal("rows built with the stash filter off, want the nil identity mapping")
		}
		if len(r.Graph) != len(graph) || &r.Graph[0] != &graph[0] {
			t.Fatal("graph recomputed with the stash filter off, want the input slice itself")
		}
		if len(stashRowsOf(r)) != 0 {
			t.Fatalf("stash rows = %v, want none with the filter off", stashRowsOf(r))
		}
	})
}

// With First Parent on, the graph the rows carry is the first-parent layout
// of the merged list: a merge commit's side line is gone, but the stash
// still sits above its base with its own lane joining it.
func TestStashRowsFirstParent(t *testing.T) {
	// A small merge topology, newest first: merge, side, base-before-merge,
	// root. The merge links the side commit as its second parent.
	root := git.Commit{Hash: fmt.Sprintf("%040x", 0x100), Subject: "root"}
	pre := git.Commit{Hash: fmt.Sprintf("%040x", 0x101), Subject: "pre", Parents: []string{root.Hash}}
	side := git.Commit{Hash: fmt.Sprintf("%040x", 0x102), Subject: "side", Parents: []string{pre.Hash}}
	merge := git.Commit{Hash: fmt.Sprintf("%040x", 0x103), Subject: "merge", Parents: []string{pre.Hash, side.Hash}}
	commits := []git.Commit{merge, side, pre, root}

	stashes := rowStashes(pre.Hash, 1, true)

	// The input graph is the first-parent layout of the commits alone, as
	// the snapshot carries it.
	input := git.FirstParentGraph(commits)
	var c RowsCache
	r := deriveDisplayRows(&c, commits, input, stashes, false, true)

	if r.Count() != 5 {
		t.Fatalf("row count = %d, want 4 commits plus one stash", r.Count())
	}
	pairs := stashRowsOf(r)
	if len(pairs) != 1 {
		t.Fatalf("stash rows = %v, want exactly one", pairs)
	}
	// pre is at commit index 2; the stash sits directly above it.
	if row := r.Row(pairs[0][0] + 1); row.Commit != 2 {
		t.Fatalf("row below stash = %+v, want the base commit of index 2", row)
	}
	assertGraphNoDangling(t, r)
	assertStashLaneJoinsBase(t, r, pairs[0][0])

	// The merge row keeps exactly one downward line in the merged graph,
	// as the plain first-parent layout gives it: the second parent's line
	// would dangle above the trimmed walk.
	mergeRow := -1
	for i := 0; i < r.Count(); i++ {
		if r.Row(i).Commit == 0 {
			mergeRow = i
		}
	}
	if mergeRow < 0 {
		t.Fatal("merge commit missing from the display rows")
	}
	bottoms := 0
	for _, s := range r.Graph[mergeRow].Segments {
		if s.Kind == git.SegmentBottom {
			bottoms++
		}
	}
	if bottoms != 1 {
		t.Fatalf("merge row %d bottom segments = %d, want the single first-parent line", mergeRow, bottoms)
	}
}

// The stash graph rows the derivation computes match a manual merge of the
// commits with single-parent synthetic commits for the stashes, run through
// the same lane layout: the stash never opens lines toward its index or
// untracked parents, which the walk never lists.
func TestStashRowsGraphMatchesManualMerge(t *testing.T) {
	commits := rowCommits(6)
	base := commits[3]
	stashes := rowStashes(base.Hash, 2, true)

	r := deriveRows(commits, stashes, false, false)

	// Manual oracle: the commits in order with stash@{0} then stash@{1}
	// inserted before the base, each with only the base as parent.
	var oracle []git.Commit
	for i, cm := range commits {
		if i == 3 {
			for _, si := range []int{0, 1} {
				oracle = append(oracle, git.Commit{Hash: stashes[si].Hash, Parents: []string{base.Hash}})
			}
		}
		oracle = append(oracle, cm)
	}
	want := git.Graph(oracle)
	if len(r.Graph) != len(want) {
		t.Fatalf("graph rows = %d, oracle has %d", len(r.Graph), len(want))
	}
	for i := range want {
		if r.Graph[i].Lane != want[i].Lane || r.Graph[i].Color != want[i].Color || len(r.Graph[i].Segments) != len(want[i].Segments) {
			t.Fatalf("graph row %d = %+v, oracle %+v", i, r.Graph[i], want[i])
		}
	}
	assertGraphNoDangling(t, r)
}

// The cache returns the same answer for the same slices and choices, and
// recomputes when any of them moves: a load replacing a slice, or the user
// flipping one of the two filters.
func TestStashRowsCache(t *testing.T) {
	commits := rowCommits(5)
	stashes := rowStashes(commits[2].Hash, 1, false)
	graph := git.Graph(commits)

	var c RowsCache
	first := deriveDisplayRows(&c, commits, graph, stashes, false, false)
	second := deriveDisplayRows(&c, commits, graph, stashes, false, false)
	if len(second.rows) == 0 || &second.rows[0] != &first.rows[0] {
		t.Fatal("cache miss on unchanged inputs: the rows were recomputed")
	}

	// Flipping the first-parent choice invalidates the entry.
	third := deriveDisplayRows(&c, commits, graph, stashes, false, true)
	if len(third.rows) > 0 && len(first.rows) > 0 && &third.rows[0] == &first.rows[0] {
		t.Fatal("cache hit across a first-parent flip: the rows were not recomputed")
	}
	// So does flipping the show-stashes choice — into the passthrough,
	// where rows is the nil identity mapping.
	fourth := deriveDisplayRows(&c, commits, graph, stashes, true, true)
	if fourth.rows != nil {
		t.Fatal("hiding stashes must derive the passthrough, rows nil")
	}
	// A new stash slice — the snapshot's reload replacing it — invalidates
	// the entry even when the entries themselves read the same.
	fresh := append([]git.Stash(nil), stashes...)
	fifth := deriveDisplayRows(&c, commits, graph, fresh, false, true)
	if len(fifth.rows) == 0 {
		t.Fatal("rows missing after the stash slice was replaced")
	}
	if len(third.rows) > 0 && len(fifth.rows) > 0 && &fifth.rows[0] == &third.rows[0] {
		t.Fatal("cache hit across a stash-slice replacement: the rows were not recomputed")
	}
	sixth := deriveDisplayRows(&c, commits, graph, fresh, false, true)
	if len(sixth.rows) == 0 || len(fifth.rows) == 0 || &sixth.rows[0] != &fifth.rows[0] {
		t.Fatal("cache miss on unchanged inputs after invalidation")
	}
}
