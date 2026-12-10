package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// laneColors color the lanes of the commit graph, one set per theme
// polarity. Both sets share the same eight hues; the light set darkens
// the green, amber, cyan and lime lanes because the plain shades fall
// under WCAG's 3:1 non-text contrast on the near-white window, while the
// dark set keeps the plain shades, all readable on the dark background.
var lightLaneColors = []ui.Color{
	ui.Hex("#3b82f6"), ui.Hex("#ef4444"), ui.Hex("#009e68"), ui.Hex("#c87700"),
	ui.Hex("#8b5cf6"), ui.Hex("#ec4899"), ui.Hex("#0097b5"), ui.Hex("#5a9b00"),
}

var darkLaneColors = []ui.Color{
	ui.Hex("#3b82f6"), ui.Hex("#ef4444"), ui.Hex("#10b981"), ui.Hex("#f59e0b"),
	ui.Hex("#8b5cf6"), ui.Hex("#ec4899"), ui.Hex("#06b6d4"), ui.Hex("#84cc16"),
}

func laneColor(i int, dark bool) ui.Color {
	if i < 0 {
		i = 0
	}
	if dark {
		return darkLaneColors[i%len(darkLaneColors)]
	}
	return lightLaneColors[i%len(lightLaneColors)]
}

const (
	historyLaneWidth = 12.0
	historyMaxLanes  = 12
	historyRowHeight = 24.0
	// historyListNearEnd is how many rows before the end of the commit list
	// count as near it for automatic loading: one page is 500 rows, so the
	// next page starts about a fifth of it before the user reaches the end.
	historyListNearEnd = 100
	// historyGraphPad is how far past its row the graph lines reach so that
	// lines connect seamlessly across rows.
	historyGraphPad = 3.0
)

// historyDetailResult is the background-worker payload of one commit-detail
// read: the full commit metadata and the files it changes.
type historyDetailResult struct {
	detail git.CommitDetail
	files  []git.FileChange
	// untrackedFrom is the index the untracked files of a stash start at in
	// files; it is len(files) for a commit or a stash without untracked
	// files.
	untrackedFrom int
}

// historyPaneMode is what the detail pane shows for the current selection:
// nothing, one commit's details, a two-commit comparison, a comparison of
// one commit against the working tree, or a placeholder for three or more
// selected commits.
type historyPaneMode uint8

const (
	historyNoSelection historyPaneMode = iota
	historySingleCommit
	historyCompare
	historyMultiSelect
	historyCompareLocal
)

// historyState holds the History page state on app. All fields are
// owned by the UI thread; background reads publish through session.Read with
// the fixed scopes "history-detail", "history-compare",
// "history-compare-local" and "history-diff".
type historyState struct {
	// repoGen is the repository generation the state below belongs to. When
	// session.Generation() moves past it the page resets itself.
	repoGen uint64

	// sel is the hash of the chosen commit, "" for none. commit is a copy of
	// the chosen git.Commit captured on the UI thread (with cloned Parents),
	// passed to background reads so workers never read live UI state. With
	// several commits chosen, sel is the row the keys move from — the last
	// commit the user acted on.
	sel    string
	commit git.Commit

	// stashUntracked is the untracked-files commit of a selected stash —
	// the third parent of the stash commit — or "" for a commit and for a
	// stash without untracked files. stashUntrackedFrom is where those
	// files start in files: the tracked changes of the stash come first.
	stashUntracked     string
	stashUntrackedFrom int

	detail        git.CommitDetail
	files         []git.FileChange
	detailLoading bool
	detailErr     error

	fileSel int
	// fileList is the scroll state of the commit's changed-file list; it
	// resets wherever fileSel does, so a newly chosen commit's list starts
	// at its first row.
	fileList ui.ListState

	// graphWidth caches the widest lane count of the snapshot's graph rows,
	// keyed on the rows slice itself, so a frame of an unchanged snapshot
	// never scans them again. The key self-invalidates when a load replaces
	// the slice, and a repository switch drops the entry with the rest of
	// the state.
	graphWidth graphWidthCache

	// rowsCache is the one-entry cache of the list's display rows: the
	// commits plus one row per stash anchored in the loaded walk, derived
	// once per snapshot, stash list and filter choice. A repository switch
	// drops it with the rest of the state.
	rowsCache historyRowsCache

	// collapsedMerges are the hashes of the merges whose merged-in commits
	// the list hides, built on first use, and mergeCollapseRev is its
	// revision, bumped on every change so the derivation's cache key moves
	// with it even when the set empties. Neither persists: a repository
	// switch drops both with the rest of the state, while refreshes,
	// paging and the filter choices keep them — a hash the walk no longer
	// lists simply does nothing.
	collapsedMerges  map[string]bool
	mergeCollapseRev uint64
	// mergeLabels caches the Collapse/Expand accessibility labels per merge
	// hash on first paint so steady frames allocate no label strings per row.
	mergeLabels map[string]historyMergeButtonLabels

	// treeMode groups the changed files in folders; it is the repository's
	// saved choice, read when the repository opens, independently of the
	// Local Changes view choice, and shared by all three changed-file lists
	// of the page — the commit's own and both comparisons'. The collapse
	// state of the folder rows lives in treeCollapsed keyed by the merged
	// folder path, shared by the three lists as well because paths repeat
	// across the commits and comparisons of one repository, and
	// treeCollapseRev is the version the row derivation rebuilds on. None
	// of it persists: treeCollapsed survives choosing another commit or
	// comparison but not the repository switch.
	treeMode        bool
	treeCollapsed   map[string]bool
	treeCollapseRev uint64
	// historyTreeView is the single commit's tree state: the cached row
	// derivation, the selected tree row — a row index rather than the file
	// index fileSel is in the flat list — and the folder focus with the
	// commit it belongs to, so choosing another commit drops it.
	historyTreeView

	// mode is the detail pane's current mode; selection holds every chosen
	// commit hash, as the list's multi-selection does. compare is the
	// two-commit comparison state, meaningful only in historyCompare mode,
	// and compareLocal the commit-to-working-tree comparison state,
	// meaningful only in historyCompareLocal mode.
	mode         historyPaneMode
	selection    ui.Selection[string]
	compare      historyCompareState
	compareLocal historyCompareLocalState

	// selCache is the one-entry cache syncHistorySelection derives the
	// detail pane from: the chosen commits in list order, and the
	// hash-to-index table of the snapshot slice they were collected
	// against. It resets with the rest of the state on a repository
	// switch.
	selCache historySelectionCache

	// filesView is the state of the file list header's Changes/All Files
	// choice and of the whole-repository tree and file content the All
	// Files view shows. Its reads publish through session.Read with the
	// fixed scopes "history-files-tree" and "history-file-content".
	filesView historyFilesView

	diff diffPanel

	splitSize float32
	// listSel is the selected row of the commit list widget, kept in sync
	// with sel through the list's ListState.Key identity.
	listSel int
	list    ui.ListState
}

func (h *historyState) resetForRepo(gen uint64) {
	split := h.splitSize
	*h = historyState{repoGen: gen, splitSize: split, listSel: -1}
}

// graphWidthCache is the one-entry cache of the widest lane count of a
// commit graph's rows: the rows slice the width was scanned from, and the
// width. The snapshot's graph rows are regenerated whole on every load, so
// the identity of the slice is the identity of its contents: while the same
// backing array and length arrive, the scan cannot have a different answer.
type graphWidthCache struct {
	src   []git.GraphRow
	width int
	valid bool
}

// historyGraphWidth is the widest lane count of the graph rows, at least one
// so the graph column keeps room for the dot of a lane-less row. Scanning
// every row of a long history on every frame costs real time once Load More
// deepens the walk, so the answer is cached on the slice itself: a hit —
// the very slice a previous scan answered for — skips the scan, a miss
// scans and replaces the entry. Retaining the source in the cache keeps its
// backing array alive, so a new graph can never reuse its address.
func historyGraphWidth(c *graphWidthCache, rows []git.GraphRow) int {
	if c.valid && sliceid.Same(c.src, rows) {
		return c.width
	}
	width := 1
	for _, r := range rows {
		width = max(width, r.Width)
	}
	c.src = rows
	c.width = width
	c.valid = true
	return width
}

// historyPage renders the History page: a branch-graph commit
// list with Load More pagination, commit detail with a changed-file list, and
// a shared diff panel for the chosen file.
func (a *app) historyPage(c *ui.Context) {
	p := a.pal
	top := a.pageTopInset(c)
	hv := &a.historyView

	if hv.splitSize <= 0 {
		hv.splitSize = 340
	}

	// Repository switches reset every selection and read of the previous
	// repository, before any state of it can be read below.
	if gen := a.session.Generation(); hv.repoGen != gen {
		a.session.CancelRead("history-detail")
		a.session.CancelRead(historyFilesTreeScope)
		a.session.CancelRead(historyFilesContentScope)
		hv.diff.Clear(a.session, "history-diff")
		hv.resetForRepo(gen)
		if a.store != nil {
			if meta, ok := a.store.Get(a.session.Meta().ID); ok {
				hv.treeMode = meta.Local.Diff.HistoryFileListTree
			}
		}
	}

	c.OnWindowShortcut(ui.Cmd, ui.KeyF, a.openHistorySearch)

	// The detail pane's diff of a file in a commit or between two of them
	// offers the history of the lines a change covers: the hook is the
	// panel's way into the inspector, built once and reinstalled only when
	// the panel itself is remade, so no frame allocates for it.
	if hv.diff.lineHistoryHook == nil {
		hv.diff.lineHistoryHook = func(path, rev string, start, end int) {
			a.openLineHistoryAt(pageHistory, path, rev, start, end)
		}
	}
	ui.Column(c.Key("history-page")).Fill().Padding(top, 0, 0, 0).Children(func() {
		a.startMark(c)
		a.commitOperationBanner(c, p)
		switch {
		case a.session.LoadErr() != nil:
			placeholderCard(c, "Failed to load repository snapshot", a.session.LoadErr().Error(), "", p)
		case a.session.Loading() && !a.session.Loaded():
			placeholderCard(c, "Loading commit history…", a.session.Meta().Location(), "", p)
		case len(a.session.Snapshot().Commits) == 0:
			if ref := a.session.HistoryBranch(); ref != "" {
				a.historyEmptyBranchPlaceholder(c, p, historyBranchShortName(ref))
			} else if a.session.HistoryCurrentBranch() {
				a.historyEmptyFilteredPlaceholder(c, p)
			} else {
				placeholderCard(c, "No commits yet", "This repository has no commits in its history.", a.session.Meta().Location(), p)
			}
		default:
			if a.fileInspectorActive(pageHistory) {
				a.fileInspectorView(c, p)
			} else if a.isHistorySearchOpen() {
				a.historySearchView(c, p)
			} else {
				ui.SplitVertical(c, &hv.splitSize, func() {
					a.historyCommitList(c, p)
				}, func() {
					a.historyDetailPane(c, p)
				}).Grow(1).FillWidth()
			}
		}
		a.commitActionModals(c)
	})
}

// historyFilterControls renders the two history filters at the right end of
// the History list header, ahead of the Search button: the branch scope
// drop-down and the first-parent check box, independent of one another. Both
// report their change into chooseHistoryFilters, which applies it for this
// opening and writes it to the repository's settings. Their values are
// derived fresh from the session on every frame, as the interactive rebase
// action selects derive theirs; a change reloads the history, and the answer
// shows the choice the session then holds.
func (a *app) historyFilterControls(c *ui.Context, p palette) {
	choice := "All Branches"
	if a.session.HistoryCurrentBranch() {
		choice = "Current Branch"
	}
	options := []string{"All Branches", "Current Branch"}
	// The branch filter takes precedence over the two scopes, so while it is
	// on the drop-down shows the branch's short name as the choice, after the
	// two scopes. Without a branch filter the control is exactly what it has
	// always been.
	if ref := a.session.HistoryBranch(); ref != "" {
		choice = historyBranchShortName(ref)
		options = append(options, choice)
	}
	if ui.Select(c.Key("history-branch-filter"), &choice, options).
		Height(22).FontSize(11.5).
		Label("History Branches").
		Tooltip("Which branches the history shows").
		Changed() {
		switch choice {
		case "All Branches":
			a.chooseHistoryFilters(false, a.session.HistoryFirstParent(), "")
		case "Current Branch":
			a.chooseHistoryFilters(true, a.session.HistoryFirstParent(), "")
		}
		// Choosing the branch's own short name again keeps everything as it
		// is: the history stays filtered to that branch.
	}
	firstParent := a.session.HistoryFirstParent()
	if ui.Checkbox(c.Key("history-first-parent"), &firstParent, "First Parent").
		Height(22).FontSize(11.5).
		Label("First Parent Only").
		Tooltip("Follow only the first parent of a merge").
		Changed() {
		a.chooseHistoryFilters(a.session.HistoryCurrentBranch(), firstParent, a.session.HistoryBranch())
	}
	// The stash choice only exists while the repository has stash entries
	// at all: without them it could never change a single row, so the
	// header stays exactly as it always was.
	if len(a.session.Snapshot().Stashes) > 0 {
		hideStashes := a.session.HistoryHideStashes()
		showStashes := !hideStashes
		if ui.Checkbox(c.Key("history-show-stashes"), &showStashes, "Stashes").
			Height(22).FontSize(11.5).
			Label("Show Stashes").
			Tooltip("Show stashes above the commits they were made on").
			Changed() {
			a.chooseHistoryStashes(!showStashes)
		}
	}
}

// chooseHistoryFilters applies the history filter choices for this opening
// through the session's atomic scope setter — reloading the history at most
// once even when clearing the branch filter and changing a scope together —
// and writes them to the repository's settings, preserving every other
// setting, as toggleChangesTree does for its file list. A failed write
// surfaces as the settings toast while the opening keeps the user's choice.
// branch is the single-branch filter's target full reference, "" to clear
// it; callers choosing a scope clear it while the First Parent check box
// passes the current one through, keeping the branch filter.
func (a *app) chooseHistoryFilters(currentBranch, firstParent bool, branch string) {
	a.session.SetHistoryScope(currentBranch, firstParent, branch)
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
	local.HistoryCurrentBranch = currentBranch
	local.HistoryFirstParent = firstParent
	local.HistoryBranch = branch
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// historyEmptyFilteredPlaceholder is the empty state of the history filtered
// to the current branch when HEAD reaches no commits — an empty repository
// or a not yet committed orphan branch. The header and its branch drop-down
// are not drawn without a commit list, so the placeholder carries the way
// back to the unfiltered history itself.
func (a *app) historyEmptyFilteredPlaceholder(c *ui.Context, p palette) {
	ui.Column(c).
		Grow(1).
		Center().
		Padding(24).
		Gap(10).
		Children(func() {
			ui.Text(c, "No commits on the current branch").FontSize(18).FontWeight(600).TextColor(p.text).TextAlign(ui.Center)
			ui.Text(c, "HEAD points at a branch without commits yet; the other branches' history is filtered out.").FontSize(13).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(480)
			if ui.Button(c.Key("history-show-all-branches"), "Show All Branches").Label("Show All Branches").Clicked() {
				a.chooseHistoryFilters(false, a.session.HistoryFirstParent(), "")
			}
		})
}

// historyEmptyBranchPlaceholder is the empty state of the history filtered
// to a single branch that reads as no commits — deleted or renamed since,
// or never committed to. The filter is never cleared on its own: the
// placeholder names the branch, explains what happened, and carries the way
// back to the unfiltered history itself, keeping the first-parent choice.
func (a *app) historyEmptyBranchPlaceholder(c *ui.Context, p palette, short string) {
	ui.Column(c).
		Grow(1).
		Center().
		Padding(24).
		Gap(10).
		Children(func() {
			ui.Text(c, "No commits on '"+short+"'").FontSize(18).FontWeight(600).TextColor(p.text).TextAlign(ui.Center)
			ui.Text(c, "The branch no longer exists or has no commits.").FontSize(13).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(480)
			if ui.Button(c.Key("history-show-all-branches"), "Show All Branches").Label("Show All Branches").Clicked() {
				a.chooseHistoryFilters(false, a.session.HistoryFirstParent(), "")
			}
		})
}

// historyCommitList renders the virtualized list of commits: graph lane,
// ref badges, subject, author, short hash and date per row, with a Load More
// footer while the snapshot reports more commits. Rows are built only for
// the window in view, so a 1000-commit first page stays fast.
func (a *app) historyCommitList(c *ui.Context, p palette) {
	hv := &a.historyView
	snap := a.session.Snapshot()
	head := snap.Status.Head
	firstParent := a.session.HistoryFirstParent()

	// The display rows are the commits plus one row per stash anchored in
	// the loaded list, minus the rows the collapsed merges hide, derived
	// once per snapshot and choice: with nothing to insert they are the
	// snapshot's own slices, so a repository without stashes pays exactly
	// what it always did.
	rows := a.historyDisplayRows(snap)

	graphW := historyGraphWidth(&hv.graphWidth, rows.graph)
	graphW = min(graphW, historyMaxLanes)
	graphColW := float32(graphW)*historyLaneWidth + 10

	hv.list.Key = func(row int) any {
		dr := rows.row(row)
		if dr.stash >= 0 {
			return snap.Stashes[dr.stash].Name
		}
		return snap.Commits[dr.commit].Hash
	}
	hv.list.Label = func(row int) string {
		dr := rows.row(row)
		if dr.stash >= 0 {
			return historyStashRowLabel(snap.Stashes[dr.stash])
		}
		cm := snap.Commits[dr.commit]
		return "Commit " + cm.Short() + " " + cm.Subject
	}
	hv.list.Selected = &hv.listSel
	// The list chooses several rows by their commit-hash keys: a click
	// chooses one row, Cmd-click adds a row or takes it out, Shift-click
	// chooses a range. MenuKeepsSelection keeps a right-click on a row from
	// changing the choice: the menu acts on the row it was opened for.
	hv.list.Selection = &hv.selection
	hv.list.MenuKeepsSelection = true
	// The user scrolling near the end of the loaded commits starts the next
	// page, under the same conditions the Load More row enables its button:
	// the walk has more commits, and no snapshot read or write is in
	// flight. A miss queues nothing: reaching the end again once the
	// session settles — or once a page arrived — fires again. The list
	// calls EndReached for the user's scrolling only, so programmatic
	// reveals like Show in History never load through it.
	hv.list.NearEnd = historyListNearEnd
	hv.list.EndReached = func(int) {
		if snap.More && !a.session.Loading() && !a.session.Busy() {
			a.session.LoadMore(0)
		}
	}

	ui.Column(c.Key("history-list")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Row(c.Key("history-list-header")).Height(30).FillWidth().PaddingX(14).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "History").FontSize(15).FontWeight(700).TextColor(p.text).SingleLine()
			ui.Text(c, fmt.Sprintf("%d commits", len(snap.Commits))).FontSize(11.5).TextColor(p.faint).SingleLine()
			ui.Spacer(c)
			a.historyFilterControls(c, p)
			a.historySearchHeaderButton(c, p)
		})
		ui.Box(c).Height(1).FillWidth().Background(p.hairline)

		// The list paints its chosen rows through the theme accent while it
		// has the keyboard focus, and in the theme's SurfacePressed gray —
		// with the rows' own text colors — while it does not, as AppKit's
		// tables do. The local theme narrows that accent to the macOS-style
		// selection blue without touching the page header, the Load More
		// button or any other widget, and Rows hands each row its emphasis
		// state so the row can choose readable text and badge colors over
		// whichever fill the list actually paints.
		listTheme := *c.Theme()
		listTheme.Accent = p.listSelected
		listTheme.AccentText = p.onAccent
		a.applyPendingHistoryReveal(snap)
		ui.Themed(c.Key("history-list-theme"), &listTheme).
			Grow(1).FillWidth().MinHeight(0).Background(ui.Transparent).
			Children(func() {
				list := ui.List(c.Key("history-scroll"), &hv.list, rows.count()).
					Grow(1).FillWidth().MinHeight(0).Label("Commit History").
					Rows(func(r ui.ListRow) {
						dr := rows.row(r.Index)
						if dr.stash >= 0 {
							a.historyStashRow(r.Context, p, r.Index, r.Selected(), r.Emphasized(), snap.Stashes[dr.stash], rows.graph, graphColW)
						} else {
							cm := snap.Commits[dr.commit]
							a.historyCommitRow(r.Context, p, r.Index, r.Selected(), r.Emphasized(), cm, rows.graph, head, graphColW, firstParent, rows.hiddenLabels[cm.Hash])
						}
					})
				if list.Changed() {
					// The user chose rows herself: a pending Show in History
					// reveal must not take the selection back. The selection
					// change itself is picked up by syncHistorySelection
					// below, which reacts to the chosen rows no matter how
					// they changed.
					a.cancelPendingHistoryReveal()
				}

				// Left and Right collapse and expand the merge the cursor
				// rests on, exactly as the row's button does. The keys are
				// claimed only in the state that has something to do —
				// Left on an already collapsed merge, Right on an expanded
				// one, and either on a plain row or under the first-parent
				// filter are never claimed — so the arrow keys keep
				// whatever other meaning they have there.
				if !firstParent && hv.listSel >= 0 && hv.listSel < rows.count() {
					dr := rows.row(hv.listSel)
					if dr.stash < 0 && dr.commit >= 0 && dr.commit < len(snap.Commits) {
						cm := snap.Commits[dr.commit]
						if len(cm.Parents) > 1 {
							if hv.collapsedMerges[cm.Hash] {
								if hv.list.Shortcut(c, 0, ui.KeyRight) {
									a.toggleHistoryMergeCollapse(cm)
								}
							} else if hv.list.Shortcut(c, 0, ui.KeyLeft) {
								a.toggleHistoryMergeCollapse(cm)
							}
						}
					}
				}
			})
		// Rows can change without any user input — a snapshot reload dropping
		// an amended or rebased-away commit, Load More, a repository switch —
		// so the detail pane is derived from the chosen rows on every frame,
		// not only when the user clicks.
		a.syncHistorySelection(snap)

		if snap.More {
			ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
			a.historyLoadMoreRow(c, p)
		}
	})
}

// historyCommitRow renders one commit row inside the virtual list. Row
// clicks and selection painting are the list's own concern (ListState); the
// row only draws the commit. selected tells it the row is chosen and
// emphasized that the list shows its chosen rows in the accent — while the
// list has the keyboard focus — rather than in the SurfacePressed gray an
// unfocused list paints them with. Text and badge colors follow emphasized:
// the white-on-accent palette only reads on the blue fill, so a chosen row
// of an unfocused list keeps the ordinary text colors, which are the ones
// readable on gray. rowBg and the halo the graph column draws around the
// commit dot match the fill the list actually paints: the selection blue
// for an emphasized row in an active window, the faded gray of an inactive
// one, the theme's SurfacePressed for a chosen but unemphasized row, and
// the page background otherwise.
func (a *app) historyCommitRow(c *ui.Context, p palette, i int, selected, emphasized bool, cm git.Commit, graph []git.GraphRow, head string, graphColW float32, firstParent bool, hiddenLabel string) {
	metaColor := p.muted
	rowBg, halo := p.bg, ui.Transparent
	if emphasized {
		metaColor = p.onAccentMuted
		rowBg, halo = p.listSelected, p.onAccent
		if !c.WindowActive() {
			// The list fades the selection fill to a neutral gray in an
			// inactive window, as mygo's inactiveAccent does; the hollow HEAD
			// dot must match whatever the row is actually filled with.
			rowBg = ui.Hex("#737373")
		}
	} else if selected {
		// A chosen row of a list without the focus shows in the theme's
		// SurfacePressed: the hollow HEAD dot fills with that gray, and the
		// halo erasing the lane lines under the dot paints in the fill's own
		// color — a ring of any other color would float on the gray.
		rowBg = c.Theme().SurfacePressed
		halo = rowBg
	}
	row := ui.Row(c).
		Height(historyRowHeight).
		FillWidth().
		PaddingX(6).
		Gap(10).
		AlignItems(ui.Center).
		Children(func() {
			var row git.GraphRow
			if i < len(graph) {
				row = graph[i]
			}
			isHead := cm.Hash == head && head != ""
			ui.Box(c.Key("graph")).Width(graphColW).Height(historyRowHeight - 4).Shrink(0).Draw(func(pt *ui.Painter, r ui.Rect) {
				drawHistoryGraph(pt, r, row, historyGraphPad, isHead, rowBg, halo, p.dark)
			})

			// A merge row carries the collapse button between the graph and
			// the subject column, except under the first-parent filter,
			// whose walk is already the truncated one. Plain rows draw
			// nothing here and do not narrow.
			if len(cm.Parents) > 1 && !firstParent {
				a.historyMergeButton(c, p, emphasized, cm, hiddenLabel)
			}

			weight := 400
			if isHead {
				weight = 600
			}
			historySubjectColumn(c, cm, p, emphasized, weight, graphColW)
			a.authorCell(c, cm.Author, metaColor)
			ui.Text(c, cm.Short()).Font("monospace").FontSize(11).TextColor(metaColor).SingleLine().Width(64).Shrink(0)
			ui.Text(c, historyRelDate(cm.Date)).FontSize(11.5).TextColor(metaColor).SingleLine().Width(104).Shrink(0)
		})
	row.ContextMenu(func(m *ui.Menu) {
		a.commitContextMenu(m, cm)
	})
}

// historyLoadMoreRow renders the bottom-of-list pagination control. It is
// disabled while a snapshot read or a write is in flight, so repeated clicks
// cannot accumulate LogLimit while busy.
func (a *app) historyLoadMoreRow(c *ui.Context, p palette) {
	busy := a.session.Loading() || a.session.Busy()
	ui.Row(c.Key("load-more-row")).FillWidth().Padding(6, 14).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("load-more")).
			Height(26).
			PaddingX(12).
			Radius(6).
			Center().
			Label("Load More").
			Disabled(busy).
			FocusRing(false).
			Border(1, p.border)
		switch {
		case busy:
			b.Background(p.hover)
		case b.Hovered():
			b.Background(p.hover)
		default:
			b.Background(p.surface)
		}
		fg := p.text
		if busy {
			fg = p.faint
		}
		b.Children(func() {
			label := "Load More"
			if a.session.Loading() {
				label = "Loading…"
			}
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(fg).SingleLine()
		})
		if b.Clicked() {
			a.session.LoadMore(0)
		}
	})
}

// selectHistoryCommit chooses a commit and starts the asynchronous detail
// read. The commit is copied on the UI thread with its parents cloned so the
// background worker reads no live UI state. Choosing one commit narrows a
// wider selection to it, which is what a Show in History reveal needs to
// leave a comparison behind; the user-driven narrowing already happened in
// the list itself, so the writes below are no-ops then.
func (a *app) selectHistoryCommit(cm git.Commit) {
	a.selectHistoryEntry(cm, cm.Hash, "")
}

// selectHistoryEntry is selectHistoryCommit with the selection key and the
// untracked commit chosen by the caller: a commit keys by its hash, a stash
// row by its reflog name, and only a stash carries an untracked commit.
func (a *app) selectHistoryEntry(cm git.Commit, key, stashUntracked string) {
	hv := &a.historyView
	hv.sel = cm.Hash
	cm.Parents = append([]string(nil), cm.Parents...)
	hv.commit = cm
	hv.stashUntracked = stashUntracked
	if hv.selection.Len() != 1 || !hv.selection.Has(key) {
		hv.selection.Clear()
		hv.selection.Add(key)
	}
	hv.detailLoading = true
	// Drop the previous commit's detail, error, file list and file selection
	// at once: while the new detail read is in flight the pane must not show
	// the old commit's files or failure.
	hv.detail = git.CommitDetail{}
	hv.detailErr = nil
	hv.files = nil
	hv.fileSel = -1
	hv.fileList = ui.ListState{}
	hv.stashUntrackedFrom = 0
	hv.diff.Clear(a.session, "history-diff")
	// The all-files view drops the tree and content of the commit before;
	// the expansion set and the selected file's path survive inside it.
	a.historyFilesCommitChanged(cm.Hash)
	a.startHistoryDetailLoad(cm)
}

// startHistoryDetailLoad begins the asynchronous read of the commit's detail
// and changed-file list under the fixed "history-detail" scope. Results of
// superseded reads are discarded by session.Read itself; done additionally
// checks the selection still points at the same commit before applying.
func (a *app) startHistoryDetailLoad(cm git.Commit) {
	hv := &a.historyView
	hash := cm.Hash
	untrackedHash := hv.stashUntracked
	session.Read(a.session, "history-detail", func(repo *git.Repo) (historyDetailResult, error) {
		d, err := repo.Detail(cm.Hash)
		if err != nil {
			return historyDetailResult{}, err
		}
		files, err := repo.CommitFiles(cm)
		if err != nil {
			return historyDetailResult{}, err
		}
		// A stash selected in the list carries its untracked files in the
		// third parent, a root commit of its own: comparing it against the
		// empty tree lists them as the additions they are, after the tracked
		// changes the stash commit itself makes against its base.
		untrackedFrom := len(files)
		if untrackedHash != "" {
			untracked, err := repo.CommitFiles(git.Commit{Hash: untrackedHash})
			if err != nil {
				return historyDetailResult{}, err
			}
			files = append(files, untracked...)
		}
		return historyDetailResult{detail: d, files: files, untrackedFrom: untrackedFrom}, nil
	}, func(res historyDetailResult, err error) {
		if hv.sel != hash {
			return
		}
		hv.detailLoading = false
		if err != nil {
			hv.detailErr = err
			hv.files = nil
			hv.detail = git.CommitDetail{}
			hv.fileSel = -1
			hv.fileList = ui.ListState{}
			hv.stashUntrackedFrom = 0
			hv.diff.Clear(a.session, "history-diff")
			return
		}
		hv.detail = res.detail
		hv.files = res.files
		hv.stashUntrackedFrom = res.untrackedFrom
		hv.detailErr = nil
		if len(res.files) == 0 {
			hv.fileSel = -1
			hv.fileList = ui.ListState{}
			hv.diff.Clear(a.session, "history-diff")
			return
		}
		hv.fileSel = 0
		hv.fileList = ui.ListState{}
		hv.diff.Load(a.session, "history-diff", commitFileDiffRequest(a.historyDetailDiffCommit(0), res.files[0]))
	})
}

// historyDetailDiffCommit is the commit a file of the detail's list diffs
// against: the commit itself, or — for the untracked files a stash
// selection appends after its tracked changes — the stash's untracked
// commit, whose comparison against the empty tree is the file's addition
// in full.
func (a *app) historyDetailDiffCommit(fileIndex int) git.Commit {
	hv := &a.historyView
	if hv.stashUntracked != "" && fileIndex >= 0 && fileIndex >= hv.stashUntrackedFrom {
		return git.Commit{Hash: hv.stashUntracked}
	}
	return hv.commit
}

// historyDetailFileCommit resolves the commit that owns file f in the
// History detail pane: the selected commit (or stash commit for a stash's
// tracked changes), or the stash's third-parent root commit for the
// untracked files appended after them.
func (a *app) historyDetailFileCommit(f git.FileChange) git.Commit {
	hv := &a.historyView
	if hv.stashUntracked == "" {
		return hv.commit
	}
	return a.historyDetailDiffCommit(historyDetailFileIndex(hv.files, f))
}

// historyDetailPane renders the bottom split: commit metadata plus the list
// of changed files on the left, and the shared diff panel on the right. With
// two commits chosen the left column carries the comparison header and the
// files changed between them; with three or more it shows a placeholder.
func (a *app) historyDetailPane(c *ui.Context, p palette) {
	hv := &a.historyView
	if hv.mode != historySingleCommit {
		// Outside the single-commit view the all-files state belongs to no
		// commit: dropping it here means a comparison round trip can never
		// surface one commit's tree under another.
		a.resetHistoryFilesForModeChange()
	}
	// The clipboard flush precedes the pane body so a Copy Path choice of
	// the all-files rows lands on the clipboard in the frame after the
	// choice; the menu build recording it never receives a *ui.Context.
	if hv.filesView.hasClipboard {
		c.WriteClipboard(hv.filesView.clipboard)
		hv.filesView.clipboard = ""
		hv.filesView.hasClipboard = false
	}
	ui.Row(c.Key("history-detail-pane")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c.Key("history-detail-left")).Width(320).FillHeight().Shrink(0).Children(func() {
			switch hv.mode {
			case historyCompare:
				a.historyCompareInfo(c, p)
				ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
				a.historyCompareFileList(c, p)
			case historyCompareLocal:
				a.historyCompareLocalInfo(c, p)
				ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
				a.historyCompareLocalFileList(c, p)
			case historyMultiSelect:
				a.historyMultiSelectInfo(c, p)
			default:
				a.historyCommitInfo(c, p)
				ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
				a.historyFileList(c, p)
			}
		})
		ui.Box(c).Width(1).FillHeight().Background(p.hairline).Shrink(0)
		ui.Box(c.Key("history-detail-right")).Grow(1).FillHeight().MinWidth(0).Children(func() {
			if hv.mode == historySingleCommit && hv.filesView.view == historyFilesAllView {
				a.historyFileContentPane(c, p)
			} else {
				hv.diff.View(c, a.session, "history-diff", p)
			}
		})
	})
}

func (a *app) historyCommitInfo(c *ui.Context, p palette) {
	hv := &a.historyView
	switch {
	case hv.sel == "":
		ui.Column(c.Key("history-info-empty")).Padding(14).Gap(4).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, "No commit selected").FontSize(12.5).FontWeight(600).TextColor(p.muted)
			ui.Text(c, "Choose a commit in the list above to see its details.").FontSize(11.5).TextColor(p.faint)
		})
	case hv.detailLoading:
		ui.Column(c.Key("history-info-loading")).Padding(14).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, "Loading commit details…").FontSize(12.5).TextColor(p.muted)
		})
	case hv.detailErr != nil:
		ui.Column(c.Key("history-info-error")).Padding(14).Gap(6).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, "Failed to load commit details").FontSize(12.5).FontWeight(600).TextColor(p.danger)
			ui.Text(c, hv.detailErr.Error()).FontSize(11.5).TextColor(p.muted)
			if ui.Button(c.Key("history-detail-retry"), "Retry").Label("Retry Commit Details").Clicked() {
				hv.detailErr = nil
				hv.detailLoading = true
				a.startHistoryDetailLoad(hv.commit)
			}
		})
	default:
		d := hv.detail
		ui.Scroll(c.Key("history-info-scroll")).FillWidth().MaxHeight(190).Shrink(0).Children(func() {
			ui.Column(c).Padding(12, 14).Gap(7).FillWidth().Children(func() {
				a.commitMessageText(c, firstLineOf(d.Message), 12.5, 600, p.text)
				if body := restOfMessage(d.Message); body != "" {
					a.commitMessageText(c, body, 11.5, 0, p.muted)
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Commit").FontSize(11).TextColor(p.faint).SingleLine().Width(52).Shrink(0)
					ui.Text(c, d.Hash).Font("monospace").FontSize(11).TextColor(p.muted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Author").FontSize(11).TextColor(p.faint).SingleLine().Width(52).Shrink(0)
					a.authorDetailAvatar(c, d.Author)
					ui.Text(c, d.Author+" <"+d.AuthorEmail+">").FontSize(11).TextColor(p.muted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Date").FontSize(11).TextColor(p.faint).SingleLine().Width(52).Shrink(0)
					ui.Text(c, d.Date.Format("Jan 2, 2006 15:04")).FontSize(11).TextColor(p.muted).SingleLine()
				})
				if len(d.Parents) > 0 {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "Parents").FontSize(11).TextColor(p.faint).SingleLine().Width(52).Shrink(0)
						var shorts []string
						for _, par := range d.Parents {
							if len(par) > 7 {
								par = par[:7]
							}
							shorts = append(shorts, par)
						}
						ui.Text(c, strings.Join(shorts, " ")).Font("monospace").FontSize(11).TextColor(p.muted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					})
				}
			})
		})
	}
}

// historyFileList renders the files of the selected commit: the files the
// commit changes, or — after the header's switch to All Files — the whole
// tree of the repository at the commit. In Changes the header carries the
// file count and the icon button switching the list between the flat list
// and the tree, its label the view a click turns on; All Files hides both
// and the right pane shows the selected file's content instead of the diff.
func (a *app) historyFileList(c *ui.Context, p palette) {
	hv := &a.historyView
	ui.Column(c.Key("history-files")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Row(c.Key("history-files-header")).Height(26).FillWidth().PaddingX(14).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Segmented(c.Key("history-files-view"), &hv.filesView.view, "Changes", "All Files").FontSize(11).Height(20).Label("History Files View")
			if hv.filesView.view == historyFilesChangesView {
				if len(hv.files) > 0 {
					ui.Text(c, fmt.Sprint(len(hv.files))).FontSize(11).TextColor(p.faint).SingleLine()
				}
				ui.Spacer(c)
				a.historyFileViewToggle(c, "history-files-view-toggle", p)
			}
		})
		ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
		if hv.filesView.view == historyFilesAllView {
			a.historyAllFilesTree(c, p)
			return
		}
		switch {
		case hv.sel == "" || hv.detailLoading || hv.detailErr != nil:
			// Nothing to list yet; the info section above reports the state.
		case len(hv.files) == 0:
			ui.Row(c.Key("history-files-empty")).Padding(8, 14).FillWidth().Shrink(0).Children(func() {
				ui.Text(c, "No files changed").FontSize(11.5).TextColor(p.faint).SingleLine()
			})
		case hv.treeMode:
			if hv.stashUntracked != "" {
				a.historyStashFileTree(c.Key("history-files"), p)
			} else {
				a.historyFileTree(c.Key("history-files"), p)
			}
		default:
			a.changedFileList(c.Key("history-files"), &hv.fileList, hv.files, p, &hv.fileSel,
				func(m *ui.Menu, f git.FileChange) {
					a.historyFileContextMenu(m, a.historyDetailFileCommit(f), f)
				},
				func(i int, f git.FileChange) {
					if hv.sel != "" {
						hv.diff.Load(a.session, "history-diff", commitFileDiffRequest(a.historyDetailDiffCommit(i), f))
					}
				},
				historyFileOpenTarget)
		}
	})
}

// tagColor is the purple of tags and renamed files: tag badges and the R
// and C status letters share it, dark enough in the light theme and light
// enough in the dark theme to read on their own translucent tint as WCAG
// AA asks of text.
func tagColor(p palette) ui.Color {
	if p.dark {
		return ui.Hex("#a580ff")
	}
	return ui.Hex("#6e42cb")
}

func historyStatusColor(p palette, s byte) ui.Color {
	switch s {
	case 'A', '?':
		return p.success
	case 'D':
		return p.danger
	case 'R', 'C':
		return tagColor(p)
	}
	return p.accent
}

// drawHistoryGraph draws one row of the commit graph in r: the lane lines
// passing through it, the lines merging into or branching out of the commit,
// and the commit's dot — hollow for HEAD. Lines reach pad past the row's top
// and bottom so rows connect seamlessly. On a selected row halo is the 1pt
// light ring drawn under the dot so a blue lane dot stays visible against
// the blue selection fill, and rowBg fills the hollow HEAD center with the
// row's own background; unselected rows pass a transparent halo and the page
// background, which leaves them exactly as before.
func drawHistoryGraph(p *ui.Painter, r ui.Rect, g git.GraphRow, pad float32, head bool, rowBg ui.Color, halo ui.Color, dark bool) {
	x := func(lane int) float32 { return r.X + 5 + float32(lane)*historyLaneWidth + historyLaneWidth/2 }
	top, bottom, mid := r.Y-pad, r.Y+r.H+pad, r.Y+r.H/2
	for _, s := range g.Segments {
		if s.From >= historyMaxLanes || s.To >= historyMaxLanes {
			continue
		}
		col := laneColor(s.Color, dark)
		switch s.Kind {
		case git.SegmentFull:
			p.Line(x(s.From), top, x(s.To), bottom, 1.5, col)
		case git.SegmentTop:
			if s.From == g.Lane {
				p.Line(x(s.From), top, x(g.Lane), mid, 1.5, col)
			} else {
				p.StrokePolyline([][2]float32{{x(s.From), top}, {x(s.From), mid - historyLaneWidth/2}, {x(g.Lane), mid}}, 1.5, col)
			}
		case git.SegmentBottom:
			if s.To == g.Lane {
				p.Line(x(g.Lane), mid, x(s.To), bottom, 1.5, col)
			} else {
				p.StrokePolyline([][2]float32{{x(g.Lane), mid}, {x(s.To), mid + historyLaneWidth/2}, {x(s.To), bottom}}, 1.5, col)
			}
		}
	}
	if g.Lane >= historyMaxLanes {
		return
	}
	cx, d := x(g.Lane), float32(7)
	col := laneColor(g.Color, dark)
	if halo.A != 0 {
		ring := d + 2
		p.Fill(ui.Rect{X: cx - ring/2, Y: mid - ring/2, W: ring, H: ring}, halo, ring/2)
	}
	p.Fill(ui.Rect{X: cx - d/2, Y: mid - d/2, W: d, H: d}, col, d/2)
	if head {
		p.Fill(ui.Rect{X: cx - 1.8, Y: mid - 1.8, W: 3.6, H: 3.6}, rowBg, 1.8)
	}
}

// refBadgeColors are the tint and text colors of an unselected commit row's
// badges: a translucent wash of the badge's own hue, with the hue itself
// for the text, dark or light enough per theme polarity to read on the
// wash as WCAG AA asks of text.
func refBadgeColors(p palette, kind git.RefKind) (bg, fg ui.Color) {
	tint := 0.16
	switch kind {
	case git.RefTag:
		fg = tagColor(p)
	case git.RefRemote:
		fg = p.danger
		tint = 0.13
	default: // branches and detached HEAD
		fg = p.accent
	}
	return fg.Alpha(float32(tint)), fg
}

const (
	// refBadgePadX is the horizontal padding on each side of a badge box,
	// matching Padding(1, 5) so natural width measurement matches layout.
	refBadgePadX = 5.0
	// refBadgeMinWidth is the least width one ref badge shrinks to: the 10
	// DIP of its horizontal padding leave 26 DIP of text, two to three
	// glyphs and the ellipsis, which is as far as a badge can shrink and
	// still read as one. Badges narrower than this would cut mid-word
	// without saying anything, so the row folds the ones that no longer
	// fit behind a "+N" pill instead.
	refBadgeMinWidth = 36.0
	// refBadgeFoldReserve is the room the fold reserves for the "+N" pill
	// itself — its text, padding and surrounding gaps — when counting how
	// many badges stay visible.
	refBadgeFoldReserve = 40.0
	// refBadgeGap is the gap of the subject column the badges sit in, which
	// the fold arithmetic and natural width check account for.
	refBadgeGap = 5.0
	// refBadgeFontSize and refBadgeFontWeight match the text style inside
	// each badge so MeasureText computes the same width as flex layout.
	refBadgeFontSize   = 10.0
	refBadgeFontWeight = 600
	// refBadgeFitSlack absorbs sub-pixel rounding between MeasureText and
	// flex layout so badges switch to shrinking just before clipping.
	refBadgeFitSlack = 1.0
	// refBadgeLeadShrink lets the first badge (typically HEAD → branch) keep
	// more of its width than trailing badges once badges must shrink.
	refBadgeLeadShrink = 0.5
)

// refBadgeWidthKey scopes the per-row width state kept via ui.Local on the
// subject column so a newly mounted, resized, or graph-shifted row requests
// one follow-up frame to settle its badge layout, then stays quiet.
type refBadgeWidthKey struct{}

type refBadgeWidthState struct {
	seen   bool
	avail  float32
	winW   float32
	graphW float32
}

// historySubjectColumn renders the subject column of a commit row — the ref
// badges ahead of the subject text — shared by the History rows and the
// search results so both collapse the same way in a narrow window. The row
// clips sideways, so nothing it holds can paint past its bounds into the
// author column; inside it the subject shrinks all the way before any badge
// shrinks, badges then shrink with an ellipsis down to their minimum width,
// and badges that cannot fit even so fold behind a "+N" pill.
func historySubjectColumn(c *ui.Context, cm git.Commit, p palette, emphasized bool, weight int, graphColW float32) {
	row := ui.Row(c).Gap(refBadgeGap).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).ClipX()
	row.Children(func() {
		avail := float32(0)
		if len(cm.Refs) > 0 {
			// Bounds returns the column width laid out in the previous frame:
			// zero for a newly mounted row and stale on the first frame after
			// a window resize or graph-column width change. Request a single
			// follow-up frame when the inputs or measured width changed, and
			// stop once the width settles so quiet frames request nothing.
			avail = row.Bounds().W
			winW, _ := c.Size()
			st := ui.Local(row, refBadgeWidthKey{}, func() refBadgeWidthState { return refBadgeWidthState{} })
			if !st.seen {
				st.seen = true
				st.avail = avail
				st.winW = winW
				st.graphW = graphColW
				if avail <= 0 {
					c.AnimationFrame()
				}
			} else if avail != st.avail || winW != st.winW || graphColW != st.graphW {
				st.avail = avail
				st.winW = winW
				st.graphW = graphColW
				c.AnimationFrame()
			}
		}
		collapseSubject := historyRefBadges(c, cm.Refs, p, emphasized, avail)
		subj := ui.Text(c, cm.Subject).FontSize(12.5).FontWeight(weight).TextColor(badgeSubjectColor(p, emphasized)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		if collapseSubject {
			subj.MaxWidth(0)
		}
	})
}

// badgeSubjectColor is the color the subject text of a commit row reads in:
// the emphasized rows' on-accent white, the ordinary text color otherwise.
func badgeSubjectColor(p palette, emphasized bool) ui.Color {
	if emphasized {
		return p.onAccent
	}
	return p.text
}

// refBadgeFold counts how many of the leading badges stay visible in avail
// DIP: all of them while even their minimum widths fit, and otherwise as
// many as fit their minimum widths next to the reserve the "+N" pill needs —
// at least the first, which is the HEAD badge of the commit the user most
// likely looks for. A zero avail — the column's first frame, whose previous
// width is not known yet — folds nothing.
func refBadgeFold(count int, avail float32) int {
	if avail <= 0 || count == 0 {
		return count
	}
	if float32(count)*refBadgeMinWidth+float32(count)*refBadgeGap <= avail {
		return count
	}
	keep := int((avail - refBadgeFoldReserve + refBadgeGap) / (refBadgeMinWidth + refBadgeGap))
	return max(keep, 1)
}

// refBadgeFoldColors picks the pill and text colors of the "+N" overflow
// badge: a muted translucent tint on ordinary rows, and a high-contrast
// frosted pill matching selectedRefBadgeColors on an emphasized selection
// row so the count meets WCAG AA contrast in both light and dark themes.
func refBadgeFoldColors(p palette, emphasized bool) (bg, fg ui.Color) {
	if !emphasized {
		if p.dark {
			return p.muted.Alpha(0.16), p.text
		}
		return p.muted.Alpha(0.16), ui.Hex("#343842")
	}
	if !p.dark {
		return ui.RGBA(255, 255, 255, 0.92), ui.Hex("#343842")
	}
	return ui.RGBA(10, 22, 48, 0.42), p.onAccent
}

// historyRefBadges renders the branch, remote branch, tag and HEAD badges of
// one commit, distinguishing the four kinds by color. Rows not emphasized —
// unchosen, or chosen in a list without the focus, whose fill is gray —
// keep the original translucent tints; on an emphasized row those tints
// would sit on the filled selection blue and become unreadable or invisible,
// so the badges switch to high-contrast pills: light frosted pills with deep
// semantic text in the light theme, deep semantic pills with white text in
// the dark theme. While the badges fit avail at their measured natural
// widths, every badge keeps Shrink(0) so the subject absorbs the entire
// shortage before any badge ellipsizes; once the badges themselves exceed
// avail, the caller collapses the subject to zero width while keeping it in
// the accessibility tree, the badges shrink with an ellipsis down to
// refBadgeMinWidth (the leading badge shrinking more slowly), and trailing
// badges past refBadgeFold collapse into one "+N" pill that names them all
// to assistive technology.
func historyRefBadges(c *ui.Context, refs []git.Ref, p palette, emphasized bool, avail float32) (collapseSubject bool) {
	if len(refs) == 0 {
		return false
	}
	type badge struct {
		label    string
		kind     git.RefKind
		isBranch bool
	}
	var badgeBuf [8]badge
	badges := badgeBuf[:0]
	for _, r := range refs {
		if r.Name == "" {
			continue
		}
		b := badge{label: r.Name, kind: r.Kind}
		switch r.Kind {
		case git.RefHead:
			// Detached HEAD decorates the commit as plain "HEAD" — always
			// with Current set, because %D never tells the two apart; a
			// branch-pointing HEAD arrives as "HEAD -> branch" and lands in
			// RefBranch instead, so nothing here is ever redundant.
			b.label = "HEAD"
			b.isBranch = true
		case git.RefBranch:
			if r.Current {
				b.label = "HEAD → " + r.Name
			}
			b.isBranch = true
		}
		badges = append(badges, b)
	}
	if len(badges) == 0 {
		return false
	}

	var natBuf [8]float32
	natWidths := natBuf[:0]
	var spanBuf [1]ui.Span
	measureBadge := func(text string) float32 {
		spanBuf[0] = ui.Span{Text: text, Size: refBadgeFontSize, Weight: refBadgeFontWeight}
		w, _ := c.MeasureText(0, spanBuf[:]...)
		return w + 2*refBadgePadX
	}

	keep := len(badges)
	badgesShrink := false
	if avail > 0 {
		allNat := float32(len(badges)) * refBadgeGap
		for _, b := range badges {
			nw := measureBadge(b.label)
			natWidths = append(natWidths, nw)
			allNat += nw
		}
		if allNat+refBadgeFitSlack > avail {
			keep = refBadgeFold(len(badges), avail)
			shownNat := float32(keep) * refBadgeGap
			for i := 0; i < keep; i++ {
				shownNat += natWidths[i]
			}
			if foldedN := len(badges) - keep; foldedN > 0 {
				shownNat += measureBadge(fmt.Sprintf("+%d", foldedN)) + refBadgeGap
			}
			if shownNat+refBadgeFitSlack > avail {
				badgesShrink = true
				collapseSubject = true
			}
		}
	}

	for i, b := range badges[:keep] {
		bg, fg := refBadgeColors(p, b.kind)
		if emphasized {
			bg, fg = selectedRefBadgeColors(p, b.kind, b.isBranch)
		}
		box := ui.Box(c).Padding(1, refBadgePadX).Radius(4).Background(bg)
		if badgesShrink {
			shrink := float32(1)
			if i == 0 {
				shrink = refBadgeLeadShrink
			}
			box.Shrink(shrink).MinWidth(min(natWidths[i], refBadgeMinWidth))
			box.Children(func() {
				ui.Text(c, b.label).FontSize(refBadgeFontSize).FontWeight(refBadgeFontWeight).TextColor(fg).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
		} else {
			box.Shrink(0).Children(func() {
				ui.Text(c, b.label).FontSize(refBadgeFontSize).FontWeight(refBadgeFontWeight).TextColor(fg).SingleLine()
			})
		}
	}
	if folded := badges[keep:]; len(folded) > 0 {
		names := make([]string, len(folded))
		for i, b := range folded {
			names[i] = b.label
		}
		count := fmt.Sprintf("+%d", len(folded))
		label := fmt.Sprintf("%d more refs: %s", len(folded), strings.Join(names, ", "))
		pillBg, pillFg := refBadgeFoldColors(p, emphasized)
		ui.Box(c).Padding(1, refBadgePadX).Radius(4).Background(pillBg).Shrink(0).Label(label).Children(func() {
			ui.Text(c, count).FontSize(refBadgeFontSize).FontWeight(refBadgeFontWeight).TextColor(pillFg).SingleLine()
		})
	}
	return collapseSubject
}

// selectedRefBadgeColors picks the pill and text colors of a badge on an
// emphasized commit row — the chosen row of the focused list, filled with
// the selection blue: light frosted pills with deep semantic text in the
// light theme, deep semantic pills with white text in the dark theme, the
// three semantic hues (branch blue, remote red, tag purple) still distinct
// at a glance.
func selectedRefBadgeColors(p palette, kind git.RefKind, isBranch bool) (bg, fg ui.Color) {
	switch {
	case !p.dark:
		switch {
		case isBranch:
			return ui.RGBA(255, 255, 255, 0.92), ui.Hex("#1756ad")
		case kind == git.RefRemote:
			return ui.RGBA(254, 242, 242, 0.94), ui.Hex("#b42327")
		default: // RefTag
			return ui.RGBA(245, 243, 255, 0.94), ui.Hex("#6d28d9")
		}
	default:
		switch {
		case isBranch:
			return ui.RGBA(10, 22, 48, 0.42), p.onAccent
		case kind == git.RefRemote:
			return ui.Hex("#b42327"), p.onAccent
		default: // RefTag
			return ui.Hex("#6d28d9"), p.onAccent
		}
	}
}

func firstLineOf(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

func restOfMessage(s string) string {
	_, rest, ok := strings.Cut(s, "\n")
	if !ok {
		return ""
	}
	return strings.TrimSpace(rest)
}

// historyRelDate formats a commit time compactly for the commit list.
func historyRelDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return t.Format("15:04")
	}
	if t.Year() == now.Year() {
		return t.Format("Jan 2 15:04")
	}
	return t.Format("Jan 2, 2006")
}
