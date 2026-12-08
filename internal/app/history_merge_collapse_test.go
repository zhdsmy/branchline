package app

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// collapseSynthHash is the synthetic full-width hash of a fixture number.
func collapseSynthHash(n int) string {
	return fmt.Sprintf("%040x", 0x1000+n)
}

// collapseBasicCommits builds the small merge topology most collapse tests
// share, newest first: M1 merges the side chain s2, s1 into the mainline m1,
// and everything chains back to base and root. Collapsing M1 must hide s2
// and s1 and nothing else.
func collapseBasicCommits() []git.Commit {
	root := git.Commit{Hash: collapseSynthHash(1), Subject: "root"}
	base := git.Commit{Hash: collapseSynthHash(2), Subject: "base", Parents: []string{root.Hash}}
	s1 := git.Commit{Hash: collapseSynthHash(3), Subject: "side one", Parents: []string{base.Hash}}
	s2 := git.Commit{Hash: collapseSynthHash(4), Subject: "side two", Parents: []string{s1.Hash}}
	m1 := git.Commit{Hash: collapseSynthHash(5), Subject: "main one", Parents: []string{base.Hash}}
	mg := git.Commit{Hash: collapseSynthHash(6), Subject: "merge side", Parents: []string{m1.Hash, s2.Hash}}
	return []git.Commit{mg, s2, m1, s1, base, root}
}

// collapseSet builds the collapsed-merge set literal.
func collapseSet(hashes ...string) map[string]bool {
	out := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		out[h] = true
	}
	return out
}

// hiddenSubjects collects the subjects of the commits without a row: the
// ones commitRowAt reports -1 for.
func hiddenSubjects(commits []git.Commit, r historyRowsResult) []string {
	var out []string
	for i, cm := range commits {
		if r.commitRowAt(i) == -1 {
			out = append(out, cm.Subject)
		}
	}
	return out
}

// deriveCollapsed derives the display rows of the fixture with one
// collapsed-merge set through a fresh cache.
func deriveCollapsed(commits []git.Commit, stashes []git.Stash, collapsed map[string]bool, rev uint64) historyRowsResult {
	var c historyRowsCache
	return deriveHistoryRowsCollapsed(&c, commits, git.Graph(commits), stashes, false, false, collapsed, rev)
}

// commitIndicesOf maps subjects to their index in commits.
func commitIndicesOf(t *testing.T, commits []git.Commit, subjects ...string) []int {
	t.Helper()
	out := make([]int, 0, len(subjects))
	for _, subj := range subjects {
		found := -1
		for i, cm := range commits {
			if cm.Subject == subj {
				found = i
				break
			}
		}
		if found < 0 {
			t.Fatalf("subject %q missing from the fixture", subj)
		}
		out = append(out, found)
	}
	return out
}

// visibleSubjects lists the subjects of the rows in order, commits only.
func visibleSubjects(commits []git.Commit, r historyRowsResult) []string {
	var out []string
	for i := 0; i < r.count(); i++ {
		row := r.row(i)
		if row.commit >= 0 {
			out = append(out, commits[row.commit].Subject)
		}
	}
	return out
}

// Collapsing one merge hides exactly the commits only its second parent's
// side reaches: the side chain vanishes from the rows while the merge
// itself, the mainline and the shared ancestors stay, in their order.
func TestHistoryMergeCollapseHidesSideOnly(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]

	r := deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)

	hidden := hiddenSubjects(commits, r)
	if len(hidden) != 2 {
		t.Fatalf("hidden commits = %v, want the two side commits", hidden)
	}
	wantHidden := map[string]bool{"side one": true, "side two": true}
	for _, h := range hidden {
		if !wantHidden[h] {
			t.Fatalf("hidden commits = %v, want only side one and side two", hidden)
		}
	}
	visible := visibleSubjects(commits, r)
	want := []string{"merge side", "main one", "base", "root"}
	if len(visible) != len(want) {
		t.Fatalf("visible rows = %v, want %v", visible, want)
	}
	for i := range want {
		if visible[i] != want[i] {
			t.Fatalf("visible rows = %v, want %v", visible, want)
		}
	}
	// The merge itself never hides, and its row survives at the top.
	if idx := commitIndicesOf(t, commits, "merge side")[0]; r.commitRowAt(idx) != 0 {
		t.Fatalf("merge display row = %d, want 0", r.commitRowAt(idx))
	}
	assertGraphNoDangling(t, r)
	if r.hiddenCounts[mg.Hash] != 2 {
		t.Fatalf("hidden count of the collapsed merge = %d, want 2", r.hiddenCounts[mg.Hash])
	}
}

// A side-chain commit the mainline itself reaches through another edge is
// not hidden: only the commits exclusive to the second parent are.
func TestHistoryMergeCollapseKeepsSharedAncestor(t *testing.T) {
	root := git.Commit{Hash: collapseSynthHash(1), Subject: "root"}
	base := git.Commit{Hash: collapseSynthHash(2), Subject: "base", Parents: []string{root.Hash}}
	s1 := git.Commit{Hash: collapseSynthHash(3), Subject: "side one", Parents: []string{base.Hash}}
	s2 := git.Commit{Hash: collapseSynthHash(4), Subject: "side two", Parents: []string{s1.Hash}}
	// m1 chains onto s1, not onto base: s1 is a mainline ancestor.
	m1 := git.Commit{Hash: collapseSynthHash(5), Subject: "main one", Parents: []string{s1.Hash}}
	mg := git.Commit{Hash: collapseSynthHash(6), Subject: "merge side", Parents: []string{m1.Hash, s2.Hash}}
	commits := []git.Commit{mg, s2, m1, s1, base, root}

	r := deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)

	hidden := hiddenSubjects(commits, r)
	if len(hidden) != 1 || hidden[0] != "side two" {
		t.Fatalf("hidden commits = %v, want only side two", hidden)
	}
	visible := visibleSubjects(commits, r)
	for _, want := range []string{"merge side", "main one", "side one", "base", "root"} {
		found := false
		for _, v := range visible {
			if v == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("visible rows = %v, missing %q", visible, want)
		}
	}
	if r.hiddenCounts[mg.Hash] != 1 {
		t.Fatalf("hidden count = %d, want 1: side one is reachable but not hidden", r.hiddenCounts[mg.Hash])
	}
}

// An unmerged branch tip reaching into the side chain keeps the whole chain
// visible: it is a starting point of the walk, so nothing it reaches hides.
func TestHistoryMergeCollapseUnmergedTipKeepsSide(t *testing.T) {
	commits := collapseBasicCommits()
	s2 := commits[1]
	mg := commits[0]
	tip := git.Commit{Hash: collapseSynthHash(7), Subject: "loose tip", Parents: []string{s2.Hash}}
	commits = append([]git.Commit{tip}, commits...)

	r := deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)

	if hidden := hiddenSubjects(commits, r); len(hidden) != 0 {
		t.Fatalf("hidden commits = %v, want none: the loose tip reaches every side commit", hidden)
	}
	if r.hiddenCounts[mg.Hash] != 0 {
		t.Fatalf("hidden count = %d, want 0 with nothing hidden", r.hiddenCounts[mg.Hash])
	}
	if got := len(visibleSubjects(commits, r)); got != len(commits) {
		t.Fatalf("visible rows = %d, want all %d commits", got, len(commits))
	}
}

// collapseNestedCommits builds nested merges, newest first: M2 merges y1
// into x1, M1 merges M2 into m1, and the rest chains to base and root.
func collapseNestedCommits() []git.Commit {
	root := git.Commit{Hash: collapseSynthHash(1), Subject: "root"}
	base := git.Commit{Hash: collapseSynthHash(2), Subject: "base", Parents: []string{root.Hash}}
	x1 := git.Commit{Hash: collapseSynthHash(3), Subject: "x one", Parents: []string{base.Hash}}
	y1 := git.Commit{Hash: collapseSynthHash(4), Subject: "y one", Parents: []string{base.Hash}}
	m2 := git.Commit{Hash: collapseSynthHash(5), Subject: "inner merge", Parents: []string{x1.Hash, y1.Hash}}
	m1 := git.Commit{Hash: collapseSynthHash(6), Subject: "main one", Parents: []string{base.Hash}}
	mg := git.Commit{Hash: collapseSynthHash(7), Subject: "outer merge", Parents: []string{m1.Hash, m2.Hash}}
	return []git.Commit{mg, m2, m1, x1, y1, base, root}
}

// Nested merges collapse independently: the outer one hides the whole
// merged-in side, the inner one only what its own second parent brought.
func TestHistoryMergeCollapseNested(t *testing.T) {
	commits := collapseNestedCommits()
	outer := commits[0]
	inner := commits[1]

	t.Run("outer only", func(t *testing.T) {
		r := deriveCollapsed(commits, nil, collapseSet(outer.Hash), 1)
		hidden := hiddenSubjects(commits, r)
		want := map[string]bool{"inner merge": true, "x one": true, "y one": true}
		if len(hidden) != len(want) {
			t.Fatalf("hidden = %v, want %v", hidden, want)
		}
		for _, h := range hidden {
			if !want[h] {
				t.Fatalf("hidden = %v, want %v", hidden, want)
			}
		}
		if r.hiddenCounts[outer.Hash] != 3 {
			t.Fatalf("outer hidden count = %d, want 3", r.hiddenCounts[outer.Hash])
		}
		assertGraphNoDangling(t, r)
	})

	t.Run("inner only", func(t *testing.T) {
		r := deriveCollapsed(commits, nil, collapseSet(inner.Hash), 1)
		hidden := hiddenSubjects(commits, r)
		if len(hidden) != 1 || hidden[0] != "y one" {
			t.Fatalf("hidden = %v, want only y one", hidden)
		}
		if r.hiddenCounts[inner.Hash] != 1 {
			t.Fatalf("inner hidden count = %d, want 1", r.hiddenCounts[inner.Hash])
		}
		assertGraphNoDangling(t, r)
	})

	t.Run("both", func(t *testing.T) {
		r := deriveCollapsed(commits, nil, collapseSet(outer.Hash, inner.Hash), 1)
		hidden := hiddenSubjects(commits, r)
		want := map[string]bool{"inner merge": true, "x one": true, "y one": true}
		if len(hidden) != len(want) {
			t.Fatalf("hidden = %v, want %v", hidden, want)
		}
		// The outer count covers everything its side parent reaches that is
		// hidden, including what the inner collapse accounts for.
		if r.hiddenCounts[outer.Hash] != 3 {
			t.Fatalf("outer hidden count = %d, want 3", r.hiddenCounts[outer.Hash])
		}
		if r.hiddenCounts[inner.Hash] != 1 {
			t.Fatalf("inner hidden count = %d, want 1", r.hiddenCounts[inner.Hash])
		}
		assertGraphNoDangling(t, r)
	})
}

// An octopus merge hides the union of what its second, third and later
// parents alone reach.
func TestHistoryMergeCollapseOctopus(t *testing.T) {
	root := git.Commit{Hash: collapseSynthHash(1), Subject: "root"}
	base := git.Commit{Hash: collapseSynthHash(2), Subject: "base", Parents: []string{root.Hash}}
	s1 := git.Commit{Hash: collapseSynthHash(3), Subject: "side one", Parents: []string{base.Hash}}
	t1 := git.Commit{Hash: collapseSynthHash(4), Subject: "topic one", Parents: []string{base.Hash}}
	m1 := git.Commit{Hash: collapseSynthHash(5), Subject: "main one", Parents: []string{base.Hash}}
	mg := git.Commit{Hash: collapseSynthHash(6), Subject: "octopus merge", Parents: []string{m1.Hash, s1.Hash, t1.Hash}}
	commits := []git.Commit{mg, s1, m1, t1, base, root}

	r := deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)

	hidden := hiddenSubjects(commits, r)
	want := map[string]bool{"side one": true, "topic one": true}
	if len(hidden) != len(want) {
		t.Fatalf("hidden = %v, want %v", hidden, want)
	}
	for _, h := range hidden {
		if !want[h] {
			t.Fatalf("hidden = %v, want %v", hidden, want)
		}
	}
	if r.hiddenCounts[mg.Hash] != 2 {
		t.Fatalf("hidden count = %d, want 2", r.hiddenCounts[mg.Hash])
	}
	assertGraphNoDangling(t, r)
}

// When the walk has not paged in the merge's side yet, collapsing hides
// nothing — the side is not loaded at all — and the page that then reads
// the side in hides it under the same rule: the parents of the newly
// loaded commits are already loaded, so the reachability answer completes.
func TestHistoryMergeCollapsePagingAppliesToNewCommits(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]

	// The first page ends mid-side-chain: it holds the merge, the newest
	// side commit and the mainline down to main one, but not yet side one.
	page1 := commits[:3]
	r1 := deriveCollapsed(page1, nil, collapseSet(mg.Hash), 1)
	hidden1 := hiddenSubjects(page1, r1)
	if len(hidden1) != 1 || hidden1[0] != "side two" {
		t.Fatalf("first page hidden = %v, want side two alone: the mainline reaches nothing of it", hidden1)
	}
	if r1.hiddenCounts[mg.Hash] != 1 {
		t.Fatalf("first page hidden count = %d, want 1", r1.hiddenCounts[mg.Hash])
	}

	r2 := deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)
	hidden := hiddenSubjects(commits, r2)
	if len(hidden) != 2 {
		t.Fatalf("paged hidden = %v, want the two side commits", hidden)
	}
	if r2.hiddenCounts[mg.Hash] != 2 {
		t.Fatalf("paged hidden count = %d, want 2", r2.hiddenCounts[mg.Hash])
	}
}

// A stash anchored on a hidden commit hides with it, while a stash anchored
// on a commit still shown keeps its row above that commit.
func TestHistoryMergeCollapseStashOnHiddenCommit(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]
	s1Idx := commitIndicesOf(t, commits, "side one")[0]
	m1Idx := commitIndicesOf(t, commits, "main one")[0]

	stashes := append(historyRowStashes(commits[s1Idx].Hash, 1, false),
		historyRowStashes(commits[m1Idx].Hash, 1, false)...)
	// The second fixture reuses the reflog names of the first: rename it so
	// the rows read apart.
	stashes[1].Name = "stash@{1}"
	stashes[1].Index = 1
	stashes[1].Hash = fmt.Sprintf("%040x", 0x801)

	r := deriveCollapsed(commits, stashes, collapseSet(mg.Hash), 1)

	if r.stashNames["stash@{0}"] {
		t.Fatalf("stash rows = %v, want the hidden commit's stash gone", r.stashNames)
	}
	if !r.stashNames["stash@{1}"] {
		t.Fatalf("stash rows = %v, want the visible commit's stash kept", r.stashNames)
	}
	pairs := stashRowsOf(r)
	if len(pairs) != 1 {
		t.Fatalf("stash rows = %v, want exactly one", pairs)
	}
	baseRow := pairs[0][0] + 1
	if row := r.row(baseRow); row.commit != m1Idx {
		t.Fatalf("row below the stash = %+v, want the visible base commit %d", row, m1Idx)
	}
	if r.commitRowAt(s1Idx) != -1 {
		t.Fatalf("hidden side one's row = %d, want -1", r.commitRowAt(s1Idx))
	}
	assertGraphNoDangling(t, r)
}

// An empty collapse set — at any revision — and a set whose hashes the list
// does not have both derive the input itself: no rows, the very graph slice,
// no count table.
func TestHistoryMergeCollapsePassthrough(t *testing.T) {
	commits := collapseBasicCommits()
	graph := git.Graph(commits)

	t.Run("nil set", func(t *testing.T) {
		var c historyRowsCache
		r := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, nil, 0)
		if r.rows != nil {
			t.Fatal("rows built with no collapse, want the nil identity mapping")
		}
		if len(r.graph) != len(graph) || &r.graph[0] != &graph[0] {
			t.Fatal("graph recomputed with no collapse, want the input slice itself")
		}
		if r.commitRow != nil {
			t.Fatal("commitRow built with no collapse, want nil")
		}
		if r.hiddenCounts != nil {
			t.Fatalf("hidden counts = %v, want nil", r.hiddenCounts)
		}
	})

	t.Run("empty set at a later revision", func(t *testing.T) {
		var c historyRowsCache
		r := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, collapseSet(), 3)
		if r.rows != nil {
			t.Fatal("rows built for an empty collapse set, want the nil identity mapping")
		}
		if len(r.graph) != len(graph) || &r.graph[0] != &graph[0] {
			t.Fatal("graph recomputed for an empty collapse set, want the input slice itself")
		}
	})

	t.Run("hashes not in the list", func(t *testing.T) {
		var c historyRowsCache
		foreign := collapseSet(fmt.Sprintf("%040x", 0xffff))
		r := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, foreign, 1)
		if r.rows != nil {
			t.Fatal("rows built for collapsed hashes outside the list, want the nil identity mapping")
		}
		if len(r.graph) != len(graph) || &r.graph[0] != &graph[0] {
			t.Fatal("graph recomputed for foreign collapse hashes, want the input slice itself")
		}
	})
}

// With the first-parent filter on the collapse does not apply: the rows and
// the graph are exactly what the same inputs derive without it, down to the
// first-parent layout of the lane graph.
func TestHistoryMergeCollapseFirstParentIgnoresCollapse(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]
	input := git.FirstParentGraph(commits)

	var c historyRowsCache
	r := deriveHistoryRowsCollapsed(&c, commits, input, nil, false, true, collapseSet(mg.Hash), 1)

	if hidden := hiddenSubjects(commits, r); len(hidden) != 0 {
		t.Fatalf("hidden commits = %v, want none under first parent", hidden)
	}
	if r.rows != nil {
		t.Fatal("rows built under first parent, want the nil identity mapping")
	}
	if len(r.graph) != len(input) || &r.graph[0] != &input[0] {
		t.Fatal("graph recomputed under first parent, want the input slice itself")
	}
	if len(r.hiddenCounts) != 0 {
		t.Fatalf("hidden counts = %v, want none under first parent", r.hiddenCounts)
	}
}

// The graph of the rows left matches a manual oracle: the visible commits
// in list order with every collapsed merge truncated to its first parent,
// laid out by the plain lane walk — so no lane hangs toward a hidden
// commit.
func TestHistoryMergeCollapseGraphMatchesOracle(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]

	r := deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)

	var oracle []git.Commit
	for i, cm := range commits {
		if r.commitRowAt(i) == -1 {
			continue
		}
		if len(cm.Parents) > 1 {
			cm.Parents = cm.Parents[:1]
		}
		oracle = append(oracle, cm)
	}
	want := git.Graph(oracle)
	if len(r.graph) != len(want) {
		t.Fatalf("graph rows = %d, oracle has %d", len(r.graph), len(want))
	}
	for i := range want {
		if r.graph[i].Lane != want[i].Lane || r.graph[i].Color != want[i].Color ||
			r.graph[i].Width != want[i].Width || len(r.graph[i].Segments) != len(want[i].Segments) {
			t.Fatalf("graph row %d = %+v, oracle %+v", i, r.graph[i], want[i])
		}
		for j := range want[i].Segments {
			if r.graph[i].Segments[j] != want[i].Segments[j] {
				t.Fatalf("graph row %d segment %d = %+v, oracle %+v", i, j, r.graph[i].Segments[j], want[i].Segments[j])
			}
		}
	}
	assertGraphNoDangling(t, r)
}

// The snapshot's own commits never change: the truncated parent list the
// graph computation sees lives on copies.
func TestHistoryMergeCollapseDoesNotMutateInput(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]

	deriveCollapsed(commits, nil, collapseSet(mg.Hash), 1)

	if len(commits[0].Parents) != 2 {
		t.Fatalf("input merge parents = %v, want the original two", commits[0].Parents)
	}
}

// The cache returns the same answer while the inputs stand, and recomputes
// when the collapse revision moves — even back into the passthrough of an
// emptied set — exactly as it does for the other keys.
func TestHistoryMergeCollapseCache(t *testing.T) {
	commits := collapseBasicCommits()
	mg := commits[0]
	graph := git.Graph(commits)
	set := collapseSet(mg.Hash)

	var c historyRowsCache
	first := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, set, 1)
	second := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, set, 1)
	if len(second.rows) == 0 || &second.rows[0] != &first.rows[0] {
		t.Fatal("cache miss on unchanged inputs: the rows were recomputed")
	}

	// A revision bump recomputes even though the set itself is unchanged.
	third := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, set, 2)
	if len(third.rows) > 0 && len(first.rows) > 0 && &third.rows[0] == &first.rows[0] {
		t.Fatal("cache hit across a collapse revision bump: the rows were not recomputed")
	}

	// Emptying the set at a new revision derives the passthrough again.
	fourth := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, collapseSet(), 3)
	if fourth.rows != nil {
		t.Fatal("rows survive an emptied collapse set, want the nil identity mapping")
	}
	if len(fourth.graph) != len(graph) || &fourth.graph[0] != &graph[0] {
		t.Fatal("graph not the input slice after the collapse set emptied")
	}
	// The revision alone keys the entry: another bump with the same empty
	// set recomputes again rather than answering from the passthrough entry.
	fifth := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, collapseSet(), 4)
	if fifth.rows != nil {
		t.Fatal("rows built for the empty set at yet another revision")
	}
}

// Collapsing a merge never mutates the snapshot's commit slice, any commit's
// Parents slice or backing array, or the snapshot's Graph rows and Segments.
func TestHistoryMergeCollapseSnapshotUnchanged(t *testing.T) {
	cloneCommits := func(src []git.Commit) []git.Commit {
		out := make([]git.Commit, len(src))
		for i, cm := range src {
			if cm.Parents != nil {
				p := make([]string, len(cm.Parents))
				copy(p, cm.Parents)
				cm.Parents = p
			}
			if cm.Refs != nil {
				r := make([]git.Ref, len(cm.Refs))
				copy(r, cm.Refs)
				cm.Refs = r
			}
			out[i] = cm
		}
		return out
	}
	cloneGraph := func(src []git.GraphRow) []git.GraphRow {
		out := make([]git.GraphRow, len(src))
		for i, gr := range src {
			if gr.Segments != nil {
				s := make([]git.Segment, len(gr.Segments))
				copy(s, gr.Segments)
				gr.Segments = s
			}
			out[i] = gr
		}
		return out
	}

	t.Run("derivation", func(t *testing.T) {
		commits := collapseBasicCommits()
		graph := git.Graph(commits)
		wantCommits := cloneCommits(commits)
		wantGraph := cloneGraph(graph)

		mg := commits[0]
		var c historyRowsCache
		res := deriveHistoryRowsCollapsed(&c, commits, graph, nil, false, false, collapseSet(mg.Hash), 1)
		if res.count() >= len(commits) {
			t.Fatalf("collapsed row count = %d, want fewer than %d", res.count(), len(commits))
		}
		if !reflect.DeepEqual(commits, wantCommits) {
			t.Fatalf("input commits mutated by collapse derivation:\ngot  %+v\nwant %+v", commits, wantCommits)
		}
		if !reflect.DeepEqual(graph, wantGraph) {
			t.Fatalf("input graph mutated by collapse derivation:\ngot  %+v\nwant %+v", graph, wantGraph)
		}
		if got := commits[0].Parents[:cap(commits[0].Parents)]; !reflect.DeepEqual(got, wantCommits[0].Parents) {
			t.Fatalf("merge parent backing array = %v, want %v", got, wantCommits[0].Parents)
		}
	})

	t.Run("real UI snapshot", func(t *testing.T) {
		repo, merge, _, _ := mergeCollapseUIRepo(t, "mgc-snap-immutable")
		h := newTestApp(t)
		openMergeCollapseHistory(t, h, repo)

		snapBefore := h.app.session.Snapshot()
		wantCommits := cloneCommits(snapBefore.Commits)
		wantGraph := cloneGraph(snapBefore.Graph)

		if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
			t.Fatalf("collapse click: %v", err)
		}
		h.ui.Frame()
		h.drain()
		assertSideRowsGone(t, h)

		snapAfter := h.app.session.Snapshot()
		if !reflect.DeepEqual(snapAfter.Commits, wantCommits) {
			t.Fatalf("session snapshot Commits mutated after collapse:\ngot  %+v\nwant %+v", snapAfter.Commits, wantCommits)
		}
		if !reflect.DeepEqual(snapAfter.Graph, wantGraph) {
			t.Fatalf("session snapshot Graph mutated after collapse:\ngot  %+v\nwant %+v", snapAfter.Graph, wantGraph)
		}
		for i, cm := range snapAfter.Commits {
			if len(cm.Parents) != len(wantCommits[i].Parents) || !reflect.DeepEqual(cm.Parents, wantCommits[i].Parents) {
				t.Fatalf("snapshot commit %d parents = %v, want %v", i, cm.Parents, wantCommits[i].Parents)
			}
		}
	})
}
