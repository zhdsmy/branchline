package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/changesview"
)

// changesFilesList renders the Conflicted, Unstaged and Staged sections as
// one virtual list that builds only the rows in view. The row sequence
// reproduces the previous three-section layout exactly: a gap of 4 inside
// each section, the hairline between two sections wrapped in 10 of space,
// and the conflict section with its hairline present only when conflicts
// exist. A divider row is 6 + 1 + 6 high so the list's uniform 4-gap adds
// up to the original 10 on each side of the line.
func (a *app) changesFilesList(c *ui.Context, cache *changesview.ListCache) {
	s := &a.changesView
	s.list.Key = func(row int) any {
		return cache.Rows[row].Key()
	}
	ui.List(c.Key("changes-lists-scroll"), &s.list, len(cache.Rows)).
		Grow(1).FillWidth().MinHeight(0).
		Padding(0, 12, 10, 12).Gap(4).
		Rows(func(r ui.ListRow) {
			a.changesListRow(r.Context, cache, cache.Rows[r.Index])
		})
}

// changesListRow builds one row of the file list, dispatching on the row
// kind the cache recorded.
func (a *app) changesListRow(c *ui.Context, cache *changesview.ListCache, row changesview.Row) {
	p := a.pal
	filtered := cache.Filter != ""
	switch row.Kind {
	case changesview.RowConflictHeader:
		if filtered {
			a.changesConflictHeaderFiltered(c, len(cache.ShownConflicted), len(cache.Conflicted))
		} else {
			a.changesConflictHeader(c, len(cache.Conflicted))
		}
	case changesview.RowConflicted:
		a.changesConflictRow(c, row.File, cache, p)
	case changesview.RowDividerConflict, changesview.RowDividerUnstaged:
		ui.Column(c).Height(13).FillWidth().Children(func() {
			ui.Box(c).Height(6).FillWidth()
			ui.Box(c).Height(1).FillWidth().Background(p.hairline)
			ui.Box(c).Height(6).FillWidth()
		})
	case changesview.RowUnstagedHeader:
		a.changesFileSectionHeader(c, false, cache.ShownOrdinary, len(cache.Ordinary), filtered)
	case changesview.RowUnstaged:
		a.changesFileRow(c, row.File, false, row.Depth, row.Display)
	case changesview.RowUnstagedFolder:
		a.changesFolderRow(c, cache, row)
	case changesview.RowUnstagedEmpty:
		a.changesFileEmptyHint(c, false, filtered && len(cache.Ordinary) > 0)
	case changesview.RowStagedHeader:
		a.changesFileSectionHeader(c, true, cache.ShownStaged, len(cache.Staged), filtered)
	case changesview.RowStaged:
		a.changesFileRow(c, row.File, true, row.Depth, row.Display)
	case changesview.RowStagedFolder:
		a.changesFolderRow(c, cache, row)
	case changesview.RowStagedEmpty:
		a.changesFileEmptyHint(c, true, filtered && len(cache.Staged) > 0)
	}
}

// changesConflictHeaderFiltered renders the title row of the Conflicted
// section while a filter is active, counting the files the filter keeps
// against all conflicted ones. Without a filter the section header is
// changesConflictHeader.
func (a *app) changesConflictHeaderFiltered(c *ui.Context, shown, total int) {
	p := a.pal
	ui.Row(c.Key("changes-section-header-conflicted")).Height(30).FillWidth().Padding(0, 2).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("Conflicted (%d of %d)", shown, total)).FontSize(12).FontWeight(650).TextColor(p.danger).SingleLine()
	})
}
