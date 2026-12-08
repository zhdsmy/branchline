package app

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/repository"
)

// historyDisplayRows is the one entry into the display-row derivation of
// the History list: the snapshot's commits plus one row per visible stash,
// minus the rows the collapsed merges hide. The derivation caches on its
// exact inputs — the snapshot slices, the two filters and the collapse
// set's revision — so calling it again inside one frame, as the selection
// sync does after the list itself, is the cache hit, never a recomputation.
func (a *app) historyDisplayRows(snap repository.Snapshot) historyRowsResult {
	hv := &a.historyView
	return deriveHistoryRowsCollapsed(&hv.rowsCache, snap.Commits, snap.Graph, snap.Stashes,
		a.session.HistoryHideStashes(), a.session.HistoryFirstParent(),
		hv.collapsedMerges, hv.mergeCollapseRev)
}

// toggleHistoryMergeCollapse flips one merge's collapse: collapsing hides
// the commits its non-first parents alone reach, expanding shows them
// again. Every change bumps the revision so the derivation's cache entry
// — keyed on it — recomputes; collapsing additionally reconciles the
// selection and the cursor with the rows that remain.
func (a *app) toggleHistoryMergeCollapse(cm git.Commit) {
	hv := &a.historyView
	if hv.collapsedMerges == nil {
		hv.collapsedMerges = make(map[string]bool)
	}
	if hv.collapsedMerges[cm.Hash] {
		delete(hv.collapsedMerges, cm.Hash)
		hv.mergeCollapseRev++
		return
	}
	hv.collapsedMerges[cm.Hash] = true
	hv.mergeCollapseRev++
}

// historyMergeButton renders the collapse button of one merge row, between
// the lane graph and the subject column: a chevron down while the merge
// shows its commits, a chevron right with the count of hidden ones once
// collapsed. The button is a control inside the row rather than the row
// itself, so its click never becomes the row click the list would choose
// the row with.
func (a *app) historyMergeButton(c *ui.Context, p palette, cm git.Commit, hiddenN int) {
	hv := &a.historyView
	collapsed := hv.collapsedMerges[cm.Hash]
	label := "Collapse Merge " + cm.Short()
	tip := "Hide the commits this merge brought in"
	icon, fb := "chevron.down", fallbackDown
	if collapsed {
		label = "Expand Merge " + cm.Short()
		tip = "Show the commits this merge brought in"
		icon, fb = "chevron.right", fallbackFwd
	}
	b := ui.ButtonBase(c.Key("mc-" + cm.Hash)).
		Height(historyRowHeight).
		AlignItems(ui.Center).
		Label(label).
		Tooltip(tip).
		Expanded(!collapsed).
		FocusRing(false)
	if b.Hovered() {
		b.Background(p.hover)
	}
	b.Children(func() {
		ui.Box(c).Width(14).Shrink(0).Center().Children(func() {
			symbolIcon(c, icon, fb, 10, p.faint)
		})
		if collapsed && hiddenN > 0 {
			ui.Text(c, "+"+strconv.Itoa(hiddenN)).FontSize(11).TextColor(p.faint).SingleLine().Shrink(0).PaddingEnd(3)
		}
	})
	if b.Clicked() {
		a.toggleHistoryMergeCollapse(cm)
	}
}
