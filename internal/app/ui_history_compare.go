package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/repository"
)

// historyCompare is the two-commit comparison state of the History page.
// All fields are owned by the UI thread; the background file-list read
// publishes through sessionRead with the fixed scope "history-compare".
type historyCompareState struct {
	// base is the older side of the comparison, target the newer one: the
	// files and diffs are those of git diff <base> <target>. By default base
	// is the commit lower in the list and target the one higher up; the swap
	// button exchanges them.
	base   git.Commit
	target git.Commit

	files   []git.FileChange
	loading bool
	err     error
	fileSel int
	// fileList is the scroll state of the comparison's changed-file list;
	// it resets wherever fileSel does, so a new or swapped comparison's
	// list starts at its first row.
	fileList ui.ListState

	// tree is the comparison's own tree state: the rows and the folder
	// focus of one comparison never leak into the single commit's tree or
	// the other comparison's.
	tree historyTreeView
}

// historySelectionCache is the one-entry cache syncHistorySelection builds
// on: the commits chosen in the list, in list order, derived against one
// immutable snapshot slice. The snapshot replaces its commit slice whole on
// every load and never mutates it in place, so the identity of the slice is
// the identity of its rows: while the same backing array and length arrive
// and the chosen keys are the ones the cache recorded, the derivation cannot
// have a different answer. Retaining the source keeps its backing array
// alive, so a new snapshot can never reuse its address.
type historySelectionCache struct {
	// src is the snapshot commit slice the entry was derived against.
	src []git.Commit
	// keys are the chosen commit hashes ordered was collected for. Their
	// count and identity — not their order, which a Selection does not
	// keep — decide whether the entry still answers for the choice.
	keys map[string]struct{}
	// index is the hash-to-row table of src, rebuilt only when src itself
	// changes, so that after the first frame of a snapshot neither the
	// prune nor the ordering scans every loaded commit again.
	index map[string]int
	// ordered are the chosen commits in list order.
	ordered []git.Commit
	// keepKey is the lone non-commit key (a visible stash row's name)
	// exempted when this entry was built; changing it — as hiding stashes
	// without reloading commits does — must miss the cache so the now-hidden
	// stash key is pruned from the selection.
	keepKey string
	valid   bool
}

// historySelectionKeysMatch reports whether the selection holds exactly the
// keys the cache recorded: same count, and every chosen key among them. A
// selection is usually one or two keys, so a frame with an unchanged choice
// costs a couple of table lookups and builds nothing.
func historySelectionKeysMatch(sel *ui.Selection[string], keys map[string]struct{}) bool {
	if sel.Len() != len(keys) {
		return false
	}
	for k := range sel.All() {
		if _, ok := keys[k]; !ok {
			return false
		}
	}
	return true
}

// deriveHistorySelection refreshes the cache against the snapshot slice and
// the chosen keys, reporting whether it rebuilt. A hit — same slice, same
// keys — costs nothing beyond the key comparison; a miss prunes the keys of
// rows the snapshot no longer has, collects the survivors in list order
// through the hash-to-row table, and remembers the keys that survive. The
// table itself is rebuilt only when the snapshot slice changes, so steady
// frames of a deep history touch nothing proportional to its length.
func deriveHistorySelection(c *historySelectionCache, sel *ui.Selection[string], commits []git.Commit) bool {
	return deriveHistorySelectionKeeping(c, sel, commits, "")
}

// deriveHistorySelectionKeeping is deriveHistorySelection with one key
// exempt from the prune of rows the snapshot does not list: the reflog name
// of a selected stash row, which is no commit hash but a live row of the
// list. The exemption never enters the ordered commits — compare, squash,
// drop and replay only ever see commits — but it survives in the keys the
// cache records, so the selection keeps its one stash row and steady
// frames of it still hit the cache.
func deriveHistorySelectionKeeping(c *historySelectionCache, sel *ui.Selection[string], commits []git.Commit, keepKey string) bool {
	if c.valid && c.keepKey == keepKey && sameBackingSlice(c.src, commits) && historySelectionKeysMatch(sel, c.keys) {
		return false
	}
	if !c.valid || !sameBackingSlice(c.src, commits) {
		if c.index == nil {
			c.index = make(map[string]int, len(commits))
		} else {
			clear(c.index)
		}
		for i, cm := range commits {
			c.index[cm.Hash] = i
		}
		c.src = commits
	}
	// The keys of rows the snapshot dropped leave the selection here, as
	// they always have: the list keeps them otherwise, and the pane would
	// go on showing commits the history no longer holds.
	if sel.Len() > 0 {
		var gone []string
		for k := range sel.All() {
			if k == keepKey {
				continue
			}
			if _, ok := c.index[k]; !ok {
				gone = append(gone, k)
			}
		}
		for _, k := range gone {
			sel.Remove(k)
		}
	}
	rows := make([]int, 0, sel.Len())
	for k := range sel.All() {
		if i, ok := c.index[k]; ok {
			rows = append(rows, i)
		}
	}
	slices.Sort(rows)
	if c.keys == nil {
		c.keys = make(map[string]struct{}, len(rows))
	} else {
		clear(c.keys)
	}
	c.ordered = c.ordered[:0]
	for _, i := range rows {
		cm := commits[i]
		c.ordered = append(c.ordered, cm)
		c.keys[cm.Hash] = struct{}{}
	}
	if keepKey != "" && sel.Has(keepKey) {
		c.keys[keepKey] = struct{}{}
	}
	c.keepKey = keepKey
	c.valid = true
	return true
}

// syncHistorySelection reconciles the History detail pane with the rows
// chosen in the commit list. It runs on every frame the list builds, because
// the choice can change without user input: keys of commits a reload dropped
// (amended away, rebased out, reset off the walk) are pruned here, since the
// selection itself keeps keys of rows that are gone. Pruning to one commit
// falls back to the single-commit view; pruning to none clears the pane.
//
// The derivation of the chosen commits — the prune and the list-ordering —
// is cached on the snapshot slice and the chosen keys: an unchanged frame
// reuses it instead of tabulating and scanning every loaded commit, so the
// per-frame cost follows the number of chosen commits, not the number
// loaded.
func (a *app) syncHistorySelection(snap repository.Snapshot) {
	hv := &a.historyView

	// The list's cursor indexes the display rows, not the commits: a stash
	// row above shifts every row beneath it. The derivation is the one the
	// list itself just built, so this lookup is the cache hit, never a
	// recomputation.
	rows := deriveHistoryDisplayRows(&hv.rowsCache, snap.Commits, snap.Graph, snap.Stashes,
		a.session.HistoryHideStashes(), a.session.HistoryFirstParent())
	// cursorCommit is the commit index of the row the cursor rests on, -1
	// when there is no cursor or it rests on a stash row.
	cursorCommit := -1
	if hv.listSel >= 0 && hv.listSel < rows.count() {
		cursorCommit = rows.row(hv.listSel).commit
	}

	// Stash rows never join a multi-selection: compare, squash, drop and
	// the replays only ever act on commits, so a stash key survives only
	// when it is the selection — one stash row chosen by itself — and the
	// row is among those the list shows. Every other stash key is left for
	// the prune below, which drops it with the keys of commits the
	// snapshot no longer lists: a selection of two or more loses its stash
	// rows and falls back to the commits alone, and a stash key whose row
	// the filter hid or whose entry is gone leaves as well.
	keepStash := ""
	if len(rows.stashNames) > 0 && hv.selection.Len() == 1 {
		for k := range hv.selection.All() {
			if rows.stashNames[k] {
				keepStash = k
			}
		}
	}

	rebuilt := deriveHistorySelectionKeeping(&hv.selCache, &hv.selection, snap.Commits, keepStash)
	ordered := hv.selCache.ordered

	// A single stash row shows the stash in the detail pane, exactly as a
	// commit shows its own detail.
	if len(ordered) == 0 && keepStash != "" {
		for si := range snap.Stashes {
			if snap.Stashes[si].Name != keepStash {
				continue
			}
			entry := snap.Stashes[si]
			prevSel := hv.sel
			hv.sel = entry.Hash
			if rebuilt {
				hv.commit = git.Commit{Hash: entry.Hash, Parents: append([]string(nil), entry.Parents...), Date: entry.Date}
			}
			untracked := ""
			if len(entry.Parents) >= 3 {
				untracked = entry.Parents[2]
			}
			if hv.mode != historySingleCommit || prevSel != entry.Hash || hv.stashUntracked != untracked {
				a.exitHistoryMode()
				hv.mode = historySingleCommit
				a.selectHistoryStash(entry)
			}
			return
		}
	}

	switch len(ordered) {
	case 0:
		if hv.mode != historyNoSelection {
			a.exitHistoryMode()
			hv.mode = historyNoSelection
		}
		hv.sel = ""
		hv.commit = git.Commit{}
		// With nothing chosen the list's cursor row is reset, so the keys
		// start over from the first row.
		hv.listSel = -1
	case 1:
		// prevSel is the commit the single-commit detail was last started
		// for; sel is overwritten below, so it must be captured first. The
		// reload is skipped only when nothing about the selection changed —
		// clicking the row that is already shown does not re-read its detail.
		prevSel := hv.sel
		hv.sel = ordered[0].Hash
		if rebuilt {
			// The capture of the chosen commit is refreshed with the
			// derivation: the snapshot slice it came from is immutable, so
			// re-copying it every frame could never observe a change.
			cm := ordered[0]
			cm.Parents = append([]string(nil), cm.Parents...)
			hv.commit = cm
		}
		if hv.mode != historySingleCommit || prevSel != ordered[0].Hash {
			// The commit-to-working-tree comparison keeps the detail pane
			// while the selection still is its own one commit: every other
			// arrival at a single commit falls back to the commit's detail.
			if hv.mode == historyCompareLocal && hv.compareLocal.commit.Hash == ordered[0].Hash {
				a.maybeRefreshHistoryCompareLocal(snap)
			} else {
				a.exitHistoryMode()
				hv.mode = historySingleCommit
				a.selectHistoryCommit(ordered[0])
			}
		}
	case 2:
		// The default direction follows the list order, not the order the
		// rows were clicked in: the commit lower in the list (the older one
		// in a newest-first history) is the base, the one higher up the
		// target.
		base, target := ordered[1], ordered[0]
		if cursorCommit >= 0 {
			hv.sel = snap.Commits[cursorCommit].Hash
			cm := snap.Commits[cursorCommit]
			cm.Parents = append([]string(nil), cm.Parents...)
			hv.commit = cm
		} else {
			hv.sel = target.Hash
			cm := target
			cm.Parents = append([]string(nil), cm.Parents...)
			hv.commit = cm
		}
		cmp := &hv.compare
		samePair := cmp.base.Hash != "" && cmp.target.Hash != "" &&
			((cmp.base.Hash == base.Hash && cmp.target.Hash == target.Hash) ||
				(cmp.base.Hash == target.Hash && cmp.target.Hash == base.Hash))
		if hv.mode != historyCompare || !samePair {
			a.exitHistoryMode()
			hv.mode = historyCompare
			hv.compare.base = base
			hv.compare.target = target
			a.startHistoryCompareLoad()
		}
	default:
		if hv.mode != historyMultiSelect {
			a.exitHistoryMode()
			hv.mode = historyMultiSelect
		}
		hv.sel = ""
		hv.commit = git.Commit{}
		if cursorCommit >= 0 {
			hv.sel = snap.Commits[cursorCommit].Hash
			cm := snap.Commits[cursorCommit]
			cm.Parents = append([]string(nil), cm.Parents...)
			hv.commit = cm
		}
	}
}

// exitHistoryMode tears down the pane mode the selection is leaving: every
// in-flight read is invalidated and the detail, comparison and diff content
// is dropped, so nothing of it can surface under the new mode.
func (a *app) exitHistoryMode() {
	hv := &a.historyView
	a.session.cancelRead("history-detail")
	a.session.cancelRead("history-compare")
	a.session.cancelRead("history-compare-local")
	hv.diff.Clear(a.session, "history-diff")
	hv.detail = git.CommitDetail{}
	hv.detailErr = nil
	hv.detailLoading = false
	hv.files = nil
	hv.fileSel = -1
	hv.fileList = ui.ListState{}
	hv.stashUntracked = ""
	hv.stashUntrackedFrom = 0
	hv.historyTreeView = historyTreeView{}
	hv.compare = historyCompareState{fileSel: -1}
	hv.compareLocal = historyCompareLocalState{fileSel: -1}
}

// startHistoryCompareLoad begins the asynchronous read of the files changed
// between the comparison's base and target under the "history-compare"
// scope. Only the hashes cross into the worker. Results of superseded reads
// are discarded by sessionRead itself; done additionally checks the state
// still compares the same commits in the same direction before applying, so
// a slow read cannot surface after the selection changed or the direction
// was swapped.
func (a *app) startHistoryCompareLoad() {
	hv := &a.historyView
	baseHash := hv.compare.base.Hash
	targetHash := hv.compare.target.Hash
	hv.compare.loading = true
	hv.compare.err = nil
	hv.compare.files = nil
	hv.compare.fileSel = -1
	hv.compare.fileList = ui.ListState{}
	hv.compare.tree = historyTreeView{}
	hv.diff.Clear(a.session, "history-diff")
	started := sessionRead(a.session, "history-compare", func(repo *git.Repo) ([]git.FileChange, error) {
		return repo.RangeFiles(baseHash, targetHash)
	}, func(files []git.FileChange, err error) {
		if hv.compare.base.Hash != baseHash || hv.compare.target.Hash != targetHash {
			return
		}
		hv.compare.loading = false
		if err != nil {
			hv.compare.err = err
			hv.compare.files = nil
			hv.compare.fileSel = -1
			hv.compare.fileList = ui.ListState{}
			return
		}
		hv.compare.files = files
		hv.compare.err = nil
		if len(files) == 0 {
			hv.compare.fileSel = -1
			hv.compare.fileList = ui.ListState{}
			return
		}
		hv.compare.fileSel = 0
		hv.compare.fileList = ui.ListState{}
		hv.diff.Load(a.session, "history-diff", rangeFileDiffRequest(hv.compare.base, hv.compare.target, files[0]))
	})
	if !started {
		hv.compare.loading = false
	}
}

// swapComparisonDirection exchanges the base and target of the active
// comparison and reloads the file list and diff. The selection itself is not
// re-read: the swap is a pure inversion of the same pair.
func (a *app) swapComparisonDirection() {
	hv := &a.historyView
	if hv.mode != historyCompare {
		return
	}
	hv.compare.base, hv.compare.target = hv.compare.target, hv.compare.base
	a.startHistoryCompareLoad()
}

// historyCompareInfo renders the comparison header in the detail pane's left
// column: one row per commit with its short hash, author, date and subject —
// the base's hash in red, the target's in green — and the button that swaps
// the comparison direction.
func (a *app) historyCompareInfo(c *ui.Context, p palette) {
	hv := &a.historyView
	cmp := &hv.compare
	ui.Column(c.Key("history-compare-info")).Padding(10, 14).Gap(8).FillWidth().Shrink(0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Comparing").FontSize(11).FontWeight(600).TextColor(p.muted).SingleLine()
			ui.Spacer(c)
			b := ui.ButtonBase(c.Key("compare-swap")).
				Height(22).
				PaddingX(8).
				Radius(5).
				Center().
				Label("Swap Comparison Direction").
				FocusRing(false)
			if b.Hovered() {
				b.Background(p.hover)
			}
			b.Children(func() {
				ui.Text(c, "Swap").FontSize(11.5).FontWeight(500).TextColor(p.muted).SingleLine()
			})
			if b.Clicked() {
				a.swapComparisonDirection()
			}
		})
		a.historyCompareCommitRow(c, p, cmp.base, p.danger, "Comparison Base "+cmp.base.Short())
		a.historyCompareCommitRow(c, p, cmp.target, c.Theme().Success, "Comparison Target "+cmp.target.Short())
	})
}

// historyCompareCommitRow renders one commit of the comparison on a single
// row: its short hash in the given direction color, then subject, author and
// date. The row carries a label naming the comparison side so tests and
// assistive technology can tell the two rows apart.
func (a *app) historyCompareCommitRow(c *ui.Context, p palette, cm git.Commit, hashColor ui.Color, label string) {
	ui.Row(c.Key("compare-row-" + cm.Hash)).FillWidth().Gap(6).AlignItems(ui.Center).Label(label).Children(func() {
		ui.Text(c, cm.Short()).Font("monospace").FontSize(11).TextColor(hashColor).SingleLine().Shrink(0)
		ui.Text(c, cm.Subject).FontSize(11.5).FontWeight(500).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		ui.Text(c, cm.Author).FontSize(10.5).TextColor(p.faint).SingleLine().Width(64).Shrink(0).Ellipsis("…")
		ui.Text(c, historyRelDate(cm.Date)).FontSize(10.5).TextColor(p.faint).SingleLine().Width(72).Shrink(0)
	})
}

// historyMultiSelectInfo renders the placeholder for three or more chosen
// commits: how many are chosen and how to compare two of them.
func (a *app) historyMultiSelectInfo(c *ui.Context, p palette) {
	hv := &a.historyView
	ui.Column(c.Key("history-multi-info")).Padding(14).Gap(4).FillWidth().Shrink(0).Children(func() {
		ui.Text(c, fmt.Sprintf("%d commits selected", hv.selection.Len())).FontSize(12.5).FontWeight(600).TextColor(p.muted)
		ui.Text(c, "Select exactly two commits to compare them.").FontSize(11.5).TextColor(p.faint)
	})
}

// compareTreeListID is the identity of the two-commit comparison's file
// list for its tree: the base and target hashes in their order. Swapping
// the direction is a different list, so the folder focus of the comparison
// before the swap cannot carry into the one after.
func compareTreeListID(base, target git.Commit) string {
	return base.Hash + ".." + target.Hash
}

// historyCompareFileList renders the files changed between the compared
// commits, styled as the single commit's changed-file list. Clicking a file
// loads its range diff into the shared diff panel. The header carries the
// icon button switching the list between the flat list and the tree, the
// same choice the single commit's header offers.
func (a *app) historyCompareFileList(c *ui.Context, p palette) {
	hv := &a.historyView
	cmp := &hv.compare
	ui.Column(c.Key("history-compare-files")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Row(c.Key("history-compare-files-header")).Height(26).FillWidth().PaddingX(14).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, "Changed files").FontSize(11).FontWeight(600).TextColor(p.muted).SingleLine()
			if len(cmp.files) > 0 {
				ui.Text(c, fmt.Sprint(len(cmp.files))).FontSize(11).TextColor(p.faint).SingleLine()
			}
			ui.Spacer(c)
			a.historyFileViewToggle(c, "history-compare-files-view-toggle", p)
		})
		ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
		switch {
		case cmp.loading:
			ui.Row(c.Key("compare-files-loading")).Padding(8, 14).FillWidth().Shrink(0).Children(func() {
				ui.Text(c, "Loading changed files…").FontSize(11.5).TextColor(p.faint).SingleLine()
			})
		case cmp.err != nil:
			ui.Column(c.Key("compare-files-error")).Padding(8, 14).Gap(6).FillWidth().Shrink(0).Children(func() {
				ui.Text(c, "Failed to load changed files").FontSize(11.5).FontWeight(600).TextColor(p.danger)
				ui.Text(c, cmp.err.Error()).FontSize(11).TextColor(p.muted)
				if ui.Button(c.Key("compare-files-retry"), "Retry").Label("Retry Comparison").Clicked() {
					a.startHistoryCompareLoad()
				}
			})
		case len(cmp.files) == 0:
			ui.Row(c.Key("compare-files-empty")).Padding(8, 14).FillWidth().Shrink(0).Children(func() {
				ui.Text(c, "No differences").FontSize(11.5).TextColor(p.faint).SingleLine()
			})
		case hv.treeMode:
			// Compare-mode file rows carry only the external diff entry
			// of their context menu: the File History and Blame entries
			// of the single-commit rows belong to one commit, not to a
			// range.
			a.historyFileTreeList(c.Key("compare-files"), p, &cmp.tree, compareTreeListID(cmp.base, cmp.target), cmp.files, &cmp.fileSel, &cmp.fileList,
				func(m *ui.Menu, f git.FileChange) {
					a.compareFileContextMenu(m, f)
				},
				func(f git.FileChange) {
					if cmp.base.Hash != "" {
						hv.diff.Load(a.session, "history-diff", rangeFileDiffRequest(cmp.base, cmp.target, f))
					}
				},
				compareFileOpenTarget)
		default:
			a.changedFileList(c.Key("compare-files"), &cmp.fileList, cmp.files, p, &cmp.fileSel,
				func(m *ui.Menu, f git.FileChange) {
					a.compareFileContextMenu(m, f)
				},
				func(i int, f git.FileChange) {
					if cmp.base.Hash != "" {
						hv.diff.Load(a.session, "history-diff", rangeFileDiffRequest(cmp.base, cmp.target, f))
					}
				},
				compareFileOpenTarget)
		}
	})
}
