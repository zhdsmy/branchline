package app

import (
	"strconv"
	"strings"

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
// — keyed on it — recomputes. Collapsing reconciles the selection and the
// cursor with the rows that remain, here rather than in a frame: hidden
// commits leave the selection, a cursor resting on one moves onto the
// merge's own row, and a selection emptied by the prune becomes the merge
// itself, so the detail pane never reads a commit without a row.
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
	snap := a.session.Snapshot()
	// The cursor's row key as the list currently shows it, before the set
	// change: the derivation below answers with the rows after it, whose
	// numbering no longer matches the cursor.
	cursorKey := ""
	if hv.listSel >= 0 {
		before := a.historyDisplayRows(snap)
		if hv.listSel < before.count() {
			dr := before.row(hv.listSel)
			switch {
			case dr.stash >= 0 && dr.stash < len(snap.Stashes):
				cursorKey = snap.Stashes[dr.stash].Name
			case dr.commit >= 0 && dr.commit < len(snap.Commits):
				cursorKey = snap.Commits[dr.commit].Hash
			}
		}
	}
	hv.collapsedMerges[cm.Hash] = true
	hv.mergeCollapseRev++

	rows := a.historyDisplayRows(snap)
	index := make(map[string]int, len(snap.Commits))
	for i, c := range snap.Commits {
		index[c.Hash] = i
	}
	hiddenRow := func(key string) bool {
		if i, ok := index[key]; ok {
			return rows.commitRowAt(i) == -1
		}
		return false
	}

	// The keys of hidden commits leave the selection; the rows no longer
	// list them, so nothing may stay chosen there.
	if hv.selection.Len() > 0 {
		var keys []string
		for k := range hv.selection.All() {
			keys = append(keys, k)
		}
		for _, k := range keys {
			if hiddenRow(k) {
				hv.selection.Remove(k)
			}
		}
	}

	// A cursor resting on a row that hid — a commit of the side chain or
	// the stash row anchored on one — moves onto the merge's own row.
	if cursorKey != "" && cursorKey != cm.Hash {
		cursorHidden := hiddenRow(cursorKey)
		if strings.HasPrefix(cursorKey, "stash@{") && !rows.stashNames[cursorKey] {
			cursorHidden = true
		}
		if cursorHidden {
			if i, ok := index[cm.Hash]; ok {
				hv.listSel = rows.commitRowAt(i)
			}
		}
	}

	// The merge is the one commit the user still pointed at when its row
	// is all the collapse leaves of the choice: an emptied selection falls
	// back to it, exactly as selecting its row does.
	if hv.selection.Len() == 0 {
		a.selectHistoryCommit(cm)
	}
}

// expandAllHistoryMerges empties the collapse set, bumping its revision so
// the derivation recomputes: the way back to rows a reveal must land on.
func (a *app) expandAllHistoryMerges() {
	hv := &a.historyView
	if len(hv.collapsedMerges) == 0 {
		return
	}
	clear(hv.collapsedMerges)
	hv.mergeCollapseRev++
}

// historyRevealRowExpanding is the display row of the commit at index ci
// of the snapshot for a cross-page reveal — Show in History, a search
// result, Compare to Local — expanding every collapsed merge first when
// the commit hides behind one: a reveal never ends on a row that does not
// exist. The derivation is the cache hit of the list's own when nothing
// had to expand.
func (a *app) historyRevealRowExpanding(snap repository.Snapshot, ci int) int {
	row := a.historyDisplayRows(snap).commitRowAt(ci)
	if row < 0 {
		a.expandAllHistoryMerges()
		row = a.historyDisplayRows(snap).commitRowAt(ci)
	}
	return row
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
