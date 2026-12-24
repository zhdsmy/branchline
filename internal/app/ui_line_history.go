package app

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/historyview"
	"github.com/zhdsmy/branchline/internal/session"
)

// lineHistoryState is the Line History mode's share of the file inspector's
// state: the line range and revision it was opened for, and the commits the
// background read of them produced. Once the mode was entered for the
// inspector's file it stays available — active — until the inspector closes
// or moves to another file: switching away to File History or Blame and
// back must find the read's results as they were left, with no fresh read.
type lineHistoryState struct {
	// active records that the mode was entered once: the segmented control
	// of the top bar offers Line History from then on.
	active bool
	rev    string
	start  int
	end    int

	commits   []git.LineHistoryCommit
	limit     int
	truncated bool
	loading   bool
	err       error
	sel       int
	list      ui.ListState
}

// blameSelectionRange is the line range the blame row's context menu offers
// the history of: the smallest and largest chosen line, or the line the
// menu opened on when nothing is chosen — which cannot happen in practice,
// since a right-click on an unchosen line chooses it first. contiguous
// reports whether the chosen lines are exactly the range with no gaps, the
// only shape git log -L can walk.
func blameSelectionRange(st *fileInspectorState, clicked int) (start, end int, contiguous bool) {
	start, end = clicked, clicked
	count := 0
	first := true
	for n := range st.blameSelection.All() {
		count++
		if first || n < start {
			start = n
		}
		if first || n > end {
			end = n
		}
		first = false
	}
	if count == 0 {
		return clicked, clicked, true
	}
	return start, end, end-start+1 == count
}

// lineHistoryItemLabel is the menu item's text for the range: one line by
// its number, several by their outer lines joined with an en dash.
func lineHistoryItemLabel(start, end int) string {
	if start == end {
		return "Show History of Line " + strconv.Itoa(start)
	}
	return "Show History of Lines " + strconv.Itoa(start) + "–" + strconv.Itoa(end)
}

// openLineHistory switches the inspector to the Line History of the chosen
// line range at the revision the blame resolved to. Entering the same range
// again keeps the data it has — nothing is re-read — while a new range
// discards the old one and starts over.
func (a *app) openLineHistory(start, end int) {
	st := a.fileInspectorUI()
	if !st.open {
		return
	}
	at, _ := historyview.ResolveBlameRevision(st.blameRev, a.session.Snapshot().Status.Head)
	lines := &st.lines
	same := lines.active && lines.rev == at && lines.start == start && lines.end == end
	if !same {
		lines.rev = at
		lines.start = start
		lines.end = end
		lines.commits = nil
		lines.limit = 0
		lines.truncated = false
		lines.err = nil
		lines.loading = false
		lines.sel = -1
		lines.list = ui.ListState{}
		st.diff.Clear(a.session, fileHistoryDiffScope)
	}
	lines.active = true
	st.mode = inspectorModeLines
	a.fileInspectorModeEntered()
}

// openLineHistoryAt opens the file inspector straight into the Line
// History of the range start..end of path at rev, on the given page,
// replacing any inspector already open. Unlike entering the mode from the
// blame, the file and revision are already known, so neither the blame nor
// the file history's log ever reads: the only git the opening runs is the
// one git log -L of the lines.
func (a *app) openLineHistoryAt(page pageKind, path, rev string, start, end int) {
	if !a.session.HasRepo() || path == "" || rev == "" || start < 1 || end < start {
		return
	}
	a.openInspectorFresh(page, inspectorModeLines, path, rev, start, end)
}

// defaultLineHistoryUILimit is the default cap for the line history walk:
// the newest commits of the range, with no pagination. lineHistoryUILimit
// is a variable so tests can inject a small cap on the UI thread (captured
// before starting the background read) without creating 200+ real commits.
const defaultLineHistoryUILimit = 200

var lineHistoryUILimit = defaultLineHistoryUILimit

// startLineHistoryLoad begins the asynchronous read of the commits that
// changed the inspector's line range. Two reads of the scope supersede each
// other — a new range cancels the old read's git — and a completion arriving
// after the range, file or revision moved on is dropped. The UI asks git
// for limit+1 commits so an exact-limit history does not display the
// truncation notice; when more than limit commits arrive, only the newest
// limit are kept and truncated is set.
func (a *app) startLineHistoryLoad() {
	st := a.fileInspectorUI()
	if !st.open || !a.session.HasRepo() {
		return
	}
	lines := &st.lines
	path, rev, start, end := st.path, lines.rev, lines.start, lines.end
	limit := lineHistoryUILimit
	if limit <= 0 {
		limit = defaultLineHistoryUILimit
	}
	lines.limit = limit
	lines.truncated = false
	lines.loading = true
	started := session.Read(a.session, lineHistoryScope, func(repo *git.Repo) ([]git.LineHistoryCommit, error) {
		return repo.LineHistory(path, start, end, rev, limit+1)
	}, func(commits []git.LineHistoryCommit, err error) {
		if !st.open || st.path != path || st.lines.rev != rev || st.lines.start != start || st.lines.end != end {
			// The freshest read no longer matches what the inspector shows.
			st.lines.loading = false
			return
		}
		st.lines.loading = false
		if err != nil {
			st.lines.err = err
			st.lines.commits = nil
			st.lines.truncated = false
			st.diff.Clear(a.session, fileHistoryDiffScope)
			return
		}
		st.lines.err = nil
		truncated := len(commits) > limit
		if truncated {
			commits = commits[:limit]
		}
		if commits == nil {
			commits = []git.LineHistoryCommit{}
		}
		st.lines.commits = commits
		st.lines.truncated = truncated
		if len(commits) == 0 {
			st.lines.sel = -1
			st.diff.Clear(a.session, fileHistoryDiffScope)
			return
		}
		if st.lines.sel < 0 || st.lines.sel >= len(commits) {
			st.lines.sel = 0
		}
		a.loadLineHistoryDiff(commits[st.lines.sel])
	})
	if !started {
		st.lines.loading = false
	}
}

// loadLineHistoryDiff points the shared diff panel at the patch of one line
// history commit: the patch text already read, so the panel only parses it.
func (a *app) loadLineHistoryDiff(cm git.LineHistoryCommit) {
	st := a.fileInspectorUI()
	cm.Parents = append([]string(nil), cm.Parents...)
	// A merge commit carries no patch and no new-side path in it: the diff
	// panel shows its empty state, titled with the file's own path.
	path := cm.Path
	if path == "" {
		path = st.path
	}
	st.diff.Load(a.session, fileHistoryDiffScope, diffview.Request{
		Kind:   diffview.KindLineHistory,
		Commit: cm.Commit,
		File:   git.FileChange{Path: path},
		Patch:  cm.Patch,
	})
}

func (a *app) retryLineHistoryLoad() {
	st := a.fileInspectorUI()
	st.lines.err = nil
	st.lines.commits = nil
	st.lines.truncated = false
	a.startLineHistoryLoad()
}

// lineHistoryModeView is the Line History mode: the commits that changed the
// chosen line range above, the patch of the chosen commit — of exactly those
// lines — in the shared diff panel below.
func (a *app) lineHistoryModeView(c *ui.Context, p palette) {
	st := a.fileInspectorUI()
	ui.SplitVertical(c, &st.splitSize, func() {
		a.lineHistoryListPane(c, p)
	}, func() {
		st.diff.View(c, a.session, fileHistoryDiffScope, p)
	}).Grow(1).FillWidth().MinHeight(0)
}

func (a *app) lineHistoryListPane(c *ui.Context, p palette) {
	st := a.fileInspectorUI()
	switch {
	case st.lines.loading && st.lines.commits == nil:
		placeholderCard(c, "Loading history…", st.path, "", p)
	case st.lines.err != nil:
		ui.Column(c.Key("line-history-error")).Grow(1).FillWidth().Center().Padding(24).Gap(8).Children(func() {
			ui.Text(c, "Failed to load line history").FontSize(16).FontWeight(600).TextColor(p.danger).TextAlign(ui.Center)
			ui.Text(c, st.lines.err.Error()).FontSize(12.5).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(520)
			if ui.Button(c.Key("line-history-retry"), "Retry").Label("Retry Line History").Clicked() {
				a.retryLineHistoryLoad()
			}
		})
	case st.lines.commits != nil && len(st.lines.commits) == 0:
		placeholderCard(c, "No commits changed these lines", st.path, "", p)
	default:
		a.lineHistoryList(c, p)
	}
}

// lineHistoryList renders the virtualized commit list of the line range,
// with the cap notice at its end when the walk hit the limit. Rows are the
// file history's commit rows.
func (a *app) lineHistoryList(c *ui.Context, p palette) {
	st := a.fileInspectorUI()

	st.lines.list.Key = func(row int) any {
		return st.lines.commits[row].Hash
	}
	st.lines.list.Label = func(row int) string {
		cm := st.lines.commits[row]
		return "Line History Commit " + cm.Short() + " " + cm.Subject
	}
	st.lines.list.Selected = &st.lines.sel

	ui.Column(c.Key("line-history-list")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		listTheme := *c.Theme()
		listTheme.Accent = p.listSelected
		listTheme.AccentText = p.onAccent
		ui.Themed(c.Key("line-history-list-theme"), &listTheme).
			Grow(1).FillWidth().MinHeight(0).Background(ui.Transparent).
			Children(func() {
				list := ui.List(c.Key("line-history-scroll"), &st.lines.list, len(st.lines.commits)).
					Grow(1).FillWidth().MinHeight(0).FocusRingOffset(paneListRingOffset).Label("Line History").
					Rows(func(r ui.ListRow) {
						a.fileHistoryCommitRow(r.Context, p, r.Emphasized(), st.lines.commits[r.Index].Commit)
					})
				if list.Changed() && st.lines.sel >= 0 && st.lines.sel < len(st.lines.commits) {
					a.loadLineHistoryDiff(st.lines.commits[st.lines.sel])
				}
			})
		if st.lines.truncated {
			limit := st.lines.limit
			if limit <= 0 {
				limit = defaultLineHistoryUILimit
			}
			ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
			ui.Row(c.Key("line-history-limit-row")).FillWidth().Padding(6, 14).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Showing the latest "+strconv.Itoa(limit)+" commits").FontSize(12).TextColor(p.muted).SingleLine()
			})
		}
	})
}
