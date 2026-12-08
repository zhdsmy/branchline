package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// historyDisplayRow is one row of the History list: either a commit of the
// snapshot — commit is its index in snap.Commits — or a stash entry shown
// above the commit it was made on — stash is its index in snap.Stashes and
// commit is -1.
type historyDisplayRow struct {
	commit int
	stash  int
}

// historyRowsResult is the derivation of the History list's display rows:
// the rows themselves with their graph, the display row of each commit, and
// the names of the stash entries the rows show. A nil rows means the
// identity mapping — every row is the commit of the same index — and the
// graph is then the snapshot's own slice, never recomputed: with nothing to
// insert the derivation must cost nothing.
type historyRowsResult struct {
	rows  []historyDisplayRow
	graph []git.GraphRow
	// n is the number of rows when rows is nil: the commit count.
	n int
	// commitRow maps a commit index to its display row; nil when rows is.
	commitRow []int
	// stashNames are the reflog names of the stash entries the rows show.
	stashNames map[string]bool
}

// count is the number of display rows.
func (r historyRowsResult) count() int {
	if r.rows == nil {
		return r.n
	}
	return len(r.rows)
}

// row is the display row at index i, the identity mapping when rows is nil.
func (r historyRowsResult) row(i int) historyDisplayRow {
	if r.rows == nil {
		return historyDisplayRow{commit: i, stash: -1}
	}
	return r.rows[i]
}

// commitRowAt is the display row of the commit at index ci, the identity
// mapping when rows is nil.
func (r historyRowsResult) commitRowAt(ci int) int {
	if r.commitRow == nil {
		return ci
	}
	return r.commitRow[ci]
}

// historyRowsCache is the one-entry cache of the display-row derivation.
// The snapshot replaces its commit, graph and stash slices whole on every
// load and never mutates them in place, so their backing-array identity
// decides whether the inputs moved; the two filter choices join them.
// Retaining the sources keeps their backing arrays alive, so a later
// snapshot can never reuse their addresses.
type historyRowsCache struct {
	commits     []git.Commit
	stashes     []git.Stash
	hide        bool
	firstParent bool
	result      historyRowsResult
	valid       bool
}

// deriveHistoryDisplayRows computes the display rows of the History list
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
func deriveHistoryDisplayRows(c *historyRowsCache, commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, hide, firstParent bool) historyRowsResult {
	if c.valid && c.hide == hide && c.firstParent == firstParent &&
		sameBackingSlice(c.commits, commits) && sameBackingSlice(c.stashes, stashes) {
		return c.result
	}
	res := historyRowsResult{n: len(commits), graph: graph}
	if !hide && len(stashes) > 0 {
		res = mergeHistoryStashRows(commits, graph, stashes, firstParent)
	}
	c.commits = commits
	c.stashes = stashes
	c.hide = hide
	c.firstParent = firstParent
	c.result = res
	c.valid = true
	return res
}

// mergeHistoryStashRows inserts one row per stash whose base commit is in
// commits, directly above the base's row, and recomputes the lane graph of
// the merged list. The stash rows are the newest-first order of the stash
// list within one base commit. With no stash anchored in the list the
// passthrough answers instead.
func mergeHistoryStashRows(commits []git.Commit, graph []git.GraphRow, stashes []git.Stash, firstParent bool) historyRowsResult {
	// Group the entries by their base commit in the order they must stack:
	// within one base the newest reflog entry is the topmost row.
	byBase := make(map[string][]int, len(stashes))
	for si, s := range stashes {
		if len(s.Parents) == 0 || s.Parents[0] == "" {
			continue
		}
		byBase[s.Parents[0]] = append(byBase[s.Parents[0]], si)
	}
	insertions := 0
	for _, cm := range commits {
		insertions += len(byBase[cm.Hash])
	}
	if insertions == 0 {
		return historyRowsResult{n: len(commits), graph: graph}
	}

	rows := make([]historyDisplayRow, 0, len(commits)+insertions)
	merged := make([]git.Commit, 0, len(commits)+insertions)
	commitRow := make([]int, len(commits))
	stashNames := make(map[string]bool, insertions)
	for ci, cm := range commits {
		for _, si := range byBase[cm.Hash] {
			s := stashes[si]
			rows = append(rows, historyDisplayRow{commit: -1, stash: si})
			// The lane graph sees the stash as a commit of exactly one
			// parent, its base: the row opens a fresh lane and the next row
			// — the base — continues it downward. The index and untracked
			// parents never join because the walk never lists them.
			merged = append(merged, git.Commit{Hash: s.Hash, Parents: []string{cm.Hash}})
			stashNames[s.Name] = true
		}
		commitRow[ci] = len(rows)
		rows = append(rows, historyDisplayRow{commit: ci, stash: -1})
		merged = append(merged, cm)
	}
	res := historyRowsResult{
		rows:       rows,
		commitRow:  commitRow,
		stashNames: stashNames,
	}
	if firstParent {
		res.graph = git.FirstParentGraph(merged)
	} else {
		res.graph = git.Graph(merged)
	}
	return res
}

// historyStashRowLabel is the accessibility label of the row of one stash
// entry in the History list: its reflog name and message, exactly as the
// sidebar's own label plus the message, so a screen reader hears which
// stash the row shows. The message duplicates the row's visible text.
func historyStashRowLabel(s git.Stash) string {
	return "Stash " + s.Name + " " + stashDisplayMessage(s.Message, s.Name)
}

// chooseHistoryStashes applies the show-stashes choice for this opening —
// it only rearranges the display rows, never reloads — and writes it to
// the repository's settings, preserving every other setting, exactly as
// chooseHistoryFilters does for the two filters. A failed write surfaces
// as the settings toast while the opening keeps the user's choice.
func (a *app) chooseHistoryStashes(hide bool) {
	a.session.SetHistoryHideStashes(hide)
	if a.store == nil {
		return
	}
	id := a.session.Meta().ID
	if id == "" {
		return
	}
	meta, ok := a.store.Get(id)
	if !ok {
		return
	}
	local := meta.Local
	local.HistoryHideStashes = hide
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// historyStashRow renders one stash row inside the History list, mirroring
// historyCommitRow's layout: the lane graph with the entry's dot, an
// archive box, the reflog name in small monospace, the stash message in
// the muted color of the row's metadata, an empty author column, and the
// short hash and date. Stash entries carry no author of their own — the
// reflog never records one — so the column stays empty rather than
// inventing one.
func (a *app) historyStashRow(c *ui.Context, p palette, i int, selected, emphasized bool, s git.Stash, graph []git.GraphRow, graphColW float32) {
	metaColor := p.muted
	rowBg, halo := p.bg, ui.Transparent
	if emphasized {
		metaColor = p.onAccentMuted
		rowBg, halo = p.listSelected, p.onAccent
		if !c.WindowActive() {
			rowBg = ui.Hex("#737373")
		}
	} else if selected {
		rowBg = c.Theme().SurfacePressed
		halo = rowBg
	}
	hash := s.Hash
	if len(hash) > 7 {
		hash = hash[:7]
	}
	row := ui.Row(c).
		Height(historyRowHeight).
		FillWidth().
		PaddingX(6).
		Gap(10).
		AlignItems(ui.Center).
		Children(func() {
			var grow git.GraphRow
			if i < len(graph) {
				grow = graph[i]
			}
			ui.Box(c.Key("graph")).Width(graphColW).Height(historyRowHeight - 4).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
				drawHistoryGraph(pt, r, grow, historyGraphPad, false, rowBg, halo, p.dark)
			})
			ui.Row(c).Gap(5).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).ClipX().Children(func() {
				symbolIcon(c, "archivebox", fallbackStash, 12, metaColor)
				ui.Text(c, s.Name).Font("monospace").FontSize(10.5).TextColor(metaColor).SingleLine().Shrink(0)
				ui.Text(c, stashDisplayMessage(s.Message, s.Name)).FontSize(12.5).TextColor(metaColor).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
			ui.Box(c).Width(authorAvatarRowSize + authorAvatarCellGap + authorNameWidth).Shrink(0)
			ui.Text(c, hash).Font("monospace").FontSize(11).TextColor(metaColor).SingleLine().Width(64).Shrink(0)
			ui.Text(c, historyRelDate(s.Date)).FontSize(11.5).TextColor(metaColor).SingleLine().Width(104).Shrink(0)
		})
	row.ContextMenu(func(m *ui.Menu) {
		a.stashMenuItems(m, s)
	})
}

// selectHistoryStash chooses the stash row of the entry and starts the
// detail read, exactly as selecting a commit does: the detail worker reads
// the stash commit git describes, and the file list is its tracked changes
// followed by the untracked files its third parent carries. The commit the
// reads capture is the stash commit with its real parents — the base, the
// index commit and the untracked one — never the single-parent shape the
// lane graph saw: diffs and file lists need the true base comparison.
func (a *app) selectHistoryStash(entry git.Stash) {
	untracked := ""
	if len(entry.Parents) >= 3 {
		untracked = entry.Parents[2]
	}
	cm := git.Commit{Hash: entry.Hash, Parents: append([]string(nil), entry.Parents...), Date: entry.Date}
	a.selectHistoryEntry(cm, entry.Name, untracked)
}

// historyStashFileTree renders the changed files of a selected stash in
// folders, as historyFileTree does for a commit: the same rows and the
// same context menu, except that a file among the untracked additions
// diffs against the stash's untracked commit instead of the stash commit
// itself — comparing it against the base through the stash commit would
// show nothing, because the untracked files are not in the stash commit's
// tree.
func (a *app) historyStashFileTree(c *ui.Context, p palette) {
	hv := &a.historyView
	a.historyFileTreeList(c, p, &hv.historyTreeView, hv.sel, hv.files, &hv.fileSel, &hv.fileList,
		func(m *ui.Menu, f git.FileChange) {
			a.historyFileContextMenu(m, hv.commit, f)
		},
		func(f git.FileChange) {
			if hv.sel != "" {
				hv.diff.Load(a.session, "history-diff", commitFileDiffRequest(a.historyDetailDiffCommit(historyDetailFileIndex(hv.files, f)), f))
			}
		},
		historyFileOpenTarget)
}

// historyDetailFileIndex finds the row of f in the detail's file list:
// its path and status, falling back to the path alone. A path can appear
// twice in a stash's list — deleted among the tracked changes and added
// among the untracked files — so the status joins the match first.
func historyDetailFileIndex(files []git.FileChange, f git.FileChange) int {
	for i, other := range files {
		if other.Path == f.Path && other.Status == f.Status {
			return i
		}
	}
	for i, other := range files {
		if other.Path == f.Path {
			return i
		}
	}
	return -1
}
