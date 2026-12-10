package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/historyview"
)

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
			ui.Text(c, historyview.RelDate(s.Date)).FontSize(11.5).TextColor(metaColor).SingleLine().Width(104).Shrink(0)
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
// folders, as historyFileTree does for a commit: untracked files use the
// stash's third-parent root commit for diffs, context-menu actions and open
// targets, while tracked changes keep using the stash commit itself.
func (a *app) historyStashFileTree(c *ui.Context, p palette) {
	hv := &a.historyView
	a.historyFileTreeList(c, p, &hv.historyTreeView, hv.sel, hv.files, &hv.fileSel, &hv.fileList,
		func(m *ui.Menu, f git.FileChange) {
			a.historyFileContextMenu(m, a.historyDetailFileCommit(f), f)
		},
		func(f git.FileChange) {
			if hv.sel != "" {
				hv.diff.Load(a.session, "history-diff", diffview.CommitFileRequest(a.historyDetailFileCommit(f), f))
			}
		},
		historyFileOpenTarget)
}
