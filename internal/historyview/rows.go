package historyview

import (
	"strconv"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// DisplayRow is one row of the History list: either a commit of the
// snapshot — commit is its index in snap.Commits — or a stash entry shown
// above the commit it was made on — stash is its index in snap.Stashes and
// commit is -1.
type DisplayRow struct {
	Commit int
	Stash  int
}

// RowsResult is the derivation of the History list's display rows:
// the rows themselves with their graph, the display row of each commit, and
// the names of the stash entries the rows show. A nil rows means the
// identity mapping — every row is the commit of the same index — and the
// graph is then the snapshot's own slice, never recomputed: with nothing to
// insert the derivation must cost nothing.
type RowsResult struct {
	rows  []DisplayRow
	Graph []git.GraphRow
	// n is the number of rows when rows is nil: the commit count.
	n int
	// commitRow maps a commit index to its display row; nil when rows is.
	// A commit a collapsed merge hides maps to -1: it has no row.
	commitRow []int
	// StashNames are the reflog names of the stash entries the rows show.
	StashNames map[string]bool
	// hiddenCounts counts, per collapsed merge hash, the loaded commits
	// reachable from its second and later parents that are now hidden.
	hiddenCounts map[string]int
	// HiddenLabels caches the formatted "+N" text per collapsed merge with
	// at least one hidden commit so frames never format counts per row.
	HiddenLabels map[string]string
}

// Count is the number of display rows.
func (r RowsResult) Count() int {
	if r.rows == nil {
		return r.n
	}
	return len(r.rows)
}

// Row is the display row at index i, the identity mapping when rows is nil.
func (r RowsResult) Row(i int) DisplayRow {
	if r.rows == nil {
		return DisplayRow{Commit: i, Stash: -1}
	}
	return r.rows[i]
}

// CommitRowAt is the display row of the commit at index ci, the identity
// mapping when rows is nil.
func (r RowsResult) CommitRowAt(ci int) int {
	if r.commitRow == nil {
		return ci
	}
	return r.commitRow[ci]
}

// RowsCache is the one-entry cache of the display-row derivation.
// The snapshot replaces its commit, graph and stash slices whole on every
// load and never mutates them in place, so their backing-array identity
// decides whether the inputs moved; the two filter choices join them.
// Retaining the sources keeps their backing arrays alive, so a later
// snapshot can never reuse their addresses.
type RowsCache struct {
	commits     []git.Commit
	stashes     []git.Stash
	hide        bool
	firstParent bool
	// collapseRev is the revision of the collapsed-merge set the entry was
	// derived with; 0 is the never-collapsed opening state.
	collapseRev uint64
	Result      RowsResult
	valid       bool
}

// deriveDisplayRows computes the display rows of the History list
// from the snapshot's commits, graph and stashes, the show-stashes choice
// and the first-parent filter, caching the answer on those exact inputs.
//
// Every stash whose base commit — its first parent — is in the loaded
// commits becomes a row of its own directly above that commit's row,
// ordered by reflog position with the newest entry on top. A stash whose
// base the walk has not reached — not yet paged in, or filtered out —
// does not appear: the row would float without the line that anchors it.
// The lane graph is then recomputed over the merged list where each stash
// is a commit of one parent — its base alone, the index and untracked
// parents never joining, because they are not in the walk and their lines
// would hang — laid out as the snapshot's own graph is, first-parent or
// not. With nothing to insert the result is the input itself: no rows
// slice, no graph recomputation, the identity mapping.
func deriveDisplayRows(c *RowsCache, commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, hide, firstParent bool) RowsResult {
	return DeriveRowsCollapsed(c, commits, graph, stashes, hide, firstParent, nil, 0)
}

// DeriveRowsCollapsed is deriveDisplayRows with the set of
// collapsed merge hashes and its revision joining the inputs. A merge of the
// set hides the commits only its second and later parents reach: the walk of
// the visible commits starts at the branch tips — the loaded commits no
// loaded commit is the parent of — and follows every parent link except the
// non-first parents of collapsed merges. Hidden commits have no row, stash
// rows anchored on one are hidden with it, and the lane graph is recomputed
// over the rows left, each collapsed merge feeding it its first parent
// alone, as the first-parent layout does — on copies, never the snapshot's
// own commits. With the first-parent filter on the collapse does not apply:
// its walk is already the truncated one. An empty set, or one whose hashes
// are not in the list, derives the input itself exactly as before.
func DeriveRowsCollapsed(c *RowsCache, commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, hide, firstParent bool, collapsed map[string]bool, collapseRev uint64) RowsResult {
	if c.valid && c.hide == hide && c.firstParent == firstParent && c.collapseRev == collapseRev &&
		sliceid.Same(c.commits, commits) && sliceid.Same(c.stashes, stashes) {
		return c.Result
	}
	res := RowsResult{n: len(commits), Graph: graph}
	active := !firstParent && len(collapsed) > 0 && collapseSetActive(commits, collapsed)
	switch {
	case active:
		res = mergeCollapsedRows(commits, stashes, hide, collapsed)
	case !hide && len(stashes) > 0:
		res = mergeStashRows(commits, graph, stashes, firstParent)
	}
	c.commits = commits
	c.stashes = stashes
	c.hide = hide
	c.firstParent = firstParent
	c.collapseRev = collapseRev
	c.Result = res
	c.valid = true
	return res
}

// collapseSetActive reports whether any hash of the collapsed-merge set is
// in the loaded list at all. A set without one changes no row, so the
// derivation stays the input itself.
func collapseSetActive(commits []git.Commit, collapsed map[string]bool) bool {
	for _, cm := range commits {
		if collapsed[cm.Hash] {
			return true
		}
	}
	return false
}

// hiddenCommits computes the loaded commits a collapse set hides:
// every loaded commit the full parent walk cannot reach when it starts at
// the branch tips — the loaded commits no loaded commit is the parent of —
// and skips the non-first parents of collapsed merges. The walk never
// leaves the loaded list: paging the deeper history in only adds commits
// whose children are loaded already, so the answer completes on its own.
func hiddenCommits(commits []git.Commit, collapsed map[string]bool) map[string]bool {
	index := make(map[string]int, len(commits))
	child := make([]bool, len(commits))
	for i, cm := range commits {
		index[cm.Hash] = i
	}
	for _, cm := range commits {
		for _, p := range cm.Parents {
			if j, ok := index[p]; ok {
				child[j] = true
			}
		}
	}
	visible := make([]bool, len(commits))
	stack := make([]int, 0, len(commits))
	for i := range commits {
		if !child[i] {
			stack = append(stack, i)
		}
	}
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visible[i] {
			continue
		}
		visible[i] = true
		parents := commits[i].Parents
		if collapsed[commits[i].Hash] && len(parents) > 1 {
			parents = parents[:1]
		}
		for _, p := range parents {
			if j, ok := index[p]; ok && !visible[j] {
				stack = append(stack, j)
			}
		}
	}
	var hidden map[string]bool
	for i, cm := range commits {
		if !visible[i] {
			if hidden == nil {
				hidden = make(map[string]bool)
			}
			hidden[cm.Hash] = true
		}
	}
	return hidden
}

// mergeStashRows inserts one row per stash whose base commit is in
// commits, directly above the base's row, and recomputes the lane graph of
// the merged list. The stash rows are the newest-first order of the stash
// list within one base commit. With no stash anchored in the list the
// passthrough answers instead.
func mergeStashRows(commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, firstParent bool) RowsResult {
	return buildMergedRows(commits, graph, stashes, false, firstParent, nil, nil)
}

// mergeCollapsedRows derives the display rows with a collapse set
// active: hidden commits have no row, their stash rows hide with them, and
// the lane graph is the plain layout of the rows left where every collapsed
// merge feeds in only its first parent. The commits handed to git.Graph are
// copies — the reslicing a truncation takes never touches the snapshot's
// own commits or the backing array of their parent lists.
func mergeCollapsedRows(commits []git.Commit, stashes []git.Stash, hide bool, collapsed map[string]bool) RowsResult {
	hidden := hiddenCommits(commits, collapsed)
	res := buildMergedRows(commits, nil, stashes, hide, false, hidden, collapsed)
	res.hiddenCounts, res.HiddenLabels = mergeHiddenCounts(commits, hidden, collapsed)
	return res
}

// mergeHiddenCounts counts, per collapsed merge of the loaded list, the
// loaded commits reachable from its second and later parents that the
// collapse hides: the "+N" of its row's collapse button, along with the
// cached "+N" display string when the count is positive. The count walks
// the full parent graph — the collapse itself does not limit it — because
// it answers what collapsing took away, not what the visible walk keeps.
func mergeHiddenCounts(commits []git.Commit, hidden map[string]bool, collapsed map[string]bool) (map[string]int, map[string]string) {
	if len(hidden) == 0 {
		return nil, nil
	}
	index := make(map[string]int, len(commits))
	for i, cm := range commits {
		index[cm.Hash] = i
	}
	var counts map[string]int
	var labels map[string]string
	for _, cm := range commits {
		if !collapsed[cm.Hash] || len(cm.Parents) < 2 {
			continue
		}
		n := 0
		seen := make([]bool, len(commits))
		stack := make([]int, 0, len(commits))
		for _, p := range cm.Parents[1:] {
			if j, ok := index[p]; ok {
				stack = append(stack, j)
			}
		}
		for len(stack) > 0 {
			i := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[i] {
				continue
			}
			seen[i] = true
			if hidden[commits[i].Hash] {
				n++
			}
			for _, p := range commits[i].Parents {
				if j, ok := index[p]; ok && !seen[j] {
					stack = append(stack, j)
				}
			}
		}
		if counts == nil {
			counts = make(map[string]int)
		}
		counts[cm.Hash] = n
		if n > 0 {
			if labels == nil {
				labels = make(map[string]string)
			}
			labels[cm.Hash] = "+" + strconv.Itoa(n)
		}
	}
	return counts, labels
}

// buildMergedRows builds the display rows of the commits plus one
// row per stash anchored on a visible base, directly above that base,
// recomputing the lane graph over the merged list. hidden commits and the
// stash rows anchored on one have no row at all; collapsed merges hand the
// graph their first parent alone, on copies. With nothing to insert and
// nothing hidden the result is the input itself: no rows slice, no graph
// recomputation, the identity mapping.
func buildMergedRows(commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, hide, firstParent bool, hidden, collapsed map[string]bool) RowsResult {
	// Group the entries by their base commit in the order they must stack:
	// within one base the newest reflog entry is the topmost row. A base a
	// collapse hides anchors nothing: the row would float over the hidden
	// commit's gap, so it hides with it.
	byBase := make(map[string][]int, len(stashes))
	for si, s := range stashes {
		if len(s.Parents) == 0 || s.Parents[0] == "" {
			continue
		}
		byBase[s.Parents[0]] = append(byBase[s.Parents[0]], si)
	}
	insertions := 0
	hiddenCount := 0
	for _, cm := range commits {
		if hidden[cm.Hash] {
			hiddenCount++
			continue
		}
		insertions += len(byBase[cm.Hash])
	}
	if insertions == 0 && hiddenCount == 0 && len(collapsed) == 0 {
		return RowsResult{n: len(commits), Graph: graph}
	}
	if hide {
		insertions = 0
	}

	rows := make([]DisplayRow, 0, len(commits)+insertions-hiddenCount)
	merged := make([]git.Commit, 0, len(commits)+insertions-hiddenCount)
	commitRow := make([]int, len(commits))
	for i := range commitRow {
		commitRow[i] = -1
	}
	stashNames := make(map[string]bool, insertions)
	for ci, cm := range commits {
		if hidden[cm.Hash] {
			continue
		}
		if !hide {
			for _, si := range byBase[cm.Hash] {
				s := stashes[si]
				rows = append(rows, DisplayRow{Commit: -1, Stash: si})
				// The lane graph sees the stash as a commit of exactly one
				// parent, its base: the row opens a fresh lane and the next
				// row — the base — continues it downward. The index and
				// untracked parents never join because the walk never lists
				// them.
				merged = append(merged, git.Commit{Hash: s.Hash, Parents: []string{cm.Hash}})
				stashNames[s.Name] = true
			}
		}
		commitRow[ci] = len(rows)
		rows = append(rows, DisplayRow{Commit: ci, Stash: -1})
		merged = append(merged, collapseGraphCommit(cm, collapsed))
	}
	res := RowsResult{
		rows:       rows,
		commitRow:  commitRow,
		StashNames: stashNames,
	}
	if firstParent {
		res.Graph = git.FirstParentGraph(merged)
	} else {
		res.Graph = git.Graph(merged)
	}
	return res
}

// collapseGraphCommit is the shape the lane graph sees of one commit: the
// commit itself, except for a collapsed merge, which hands in only its
// first parent — a copy of the commit whose parent slice is the leading
// part of the original, so neither the commit nor its backing array
// changes. Exactly one lane descends from the merge then, the mainline's,
// instead of one per parent hanging toward commits the rows no longer
// list.
func collapseGraphCommit(cm git.Commit, collapsed map[string]bool) git.Commit {
	if len(cm.Parents) > 1 && collapsed[cm.Hash] {
		cm.Parents = cm.Parents[:1:1]
	}
	return cm
}
