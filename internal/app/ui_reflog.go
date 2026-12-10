package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/historyview"
	"github.com/zhdsmy/branchline/internal/session"
)

// reflogPageSize is how many entries one read of the dialog fetches: the
// page the dialog opens with, and the page every Load More appends.
const reflogPageSize = 100

// reflogReadScope is the session.Read scope of the dialog's reflog reads.
const reflogReadScope = "reflog-entries"

// reflogUIState is the per-app state of the Reflog dialog: the entries the
// background reads produced in order, whether the walk goes on past them,
// the row chosen in the list, and the bookkeeping of the read in flight.
// Every field is owned by the UI thread; background workers receive
// captured values only and publish through post.
type reflogUIState struct {
	repoGen uint64

	open bool
	gen  int

	// entries is the reflog as read so far, newest first, numbered across
	// the pages; dates and labels hold each entry's formatted relative time
	// and accessible row label computed once when its page arrives so steady
	// frames never re-format times or rebuild labels per visible row. more
	// reports whether the walk holds at least one entry past entries.
	entries []git.ReflogEntry
	dates   []string
	labels  []string
	more    bool

	// reading is a read in flight, the first page while entries is still
	// empty and a Load More page once it is not; readErr is the failure of
	// the last read, empty when there is none.
	reading bool
	readErr string

	// selected is the row the user chose, the list's own choice: clicking
	// selects the row and does nothing else.
	selected int
	list     ui.ListState
}

// reflogUI returns the app's dialog state, discarding everything of a
// repository the session moved past: the entries belong to the repository
// the dialog was opened for, so a repository switch closes the dialog and
// a completion arriving afterwards is dropped by the generation that
// survived the reset.
func reflogUI(a *app) *reflogUIState {
	st := featureState(a, func() *reflogUIState { return &reflogUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		monotonic := st.gen + 1
		*st = reflogUIState{repoGen: gen, gen: monotonic, selected: -1}
	}
	return st
}

// openReflogDialog opens the Reflog dialog of the active repository and
// starts the background read of the first page. Without a repository there
// is nothing to read, so the call does nothing, exactly as the menu item's
// disabled state says. Everything of an earlier opening is discarded: the
// generation advancing drops its completions.
func (a *app) openReflogDialog() {
	if !a.session.HasRepo() {
		return
	}
	st := reflogUI(a)
	gen := st.gen + 1
	*st = reflogUIState{
		repoGen:  a.session.Generation(),
		open:     true,
		gen:      gen,
		selected: -1,
	}
	a.startReflogRead(st, 0)
}

// closeReflogDialog closes the dialog: the generation advancing drops the
// completion of a read still in flight, and canceling the read stops its
// git instead of letting it finish unseen.
func (a *app) closeReflogDialog() {
	st := reflogUI(a)
	st.open = false
	st.gen++
	a.session.CancelRead(reflogReadScope)
}

// startReflogRead reads one page of HEAD's reflog through the session's
// read machinery: skip is how many entries the walk leaves out — zero for
// the opening read, the count read so far for a Load More — so the entries
// arriving keep numbering across the pages. Asking git for one entry past
// the page size tells whether older entries follow without ever offering
// Load More for an empty final page when the reflog length is a multiple
// of the page size. The repository switch or close drops the completion.
func (a *app) startReflogRead(st *reflogUIState, skip int) {
	st.reading = true
	st.readErr = ""
	gen := st.gen
	started := session.Read(a.session, reflogReadScope, func(repo *git.Repo) ([]git.ReflogEntry, error) {
		return repo.Reflog(skip, reflogPageSize+1)
	}, func(entries []git.ReflogEntry, err error) {
		cur := reflogUI(a)
		if cur.gen != gen || !cur.open {
			return
		}
		cur.reading = false
		if err != nil {
			cur.readErr = session.RedactError(err).Error()
			return
		}
		hasMore := len(entries) > reflogPageSize
		if hasMore {
			entries = entries[:reflogPageSize]
		}
		for _, e := range entries {
			cur.entries = append(cur.entries, e)
			cur.dates = append(cur.dates, historyview.RelDate(e.Time))
			cur.labels = append(cur.labels, reflogEntryRowLabel(e))
		}
		cur.more = hasMore
	})
	if !started {
		st.reading = false
	}
}

// reflogLoadMore reads the next page behind the entries the dialog holds,
// the walk's numbering carrying over through the skip.
func (a *app) reflogLoadMore() {
	st := reflogUI(a)
	if !st.open || st.reading || !st.more {
		return
	}
	a.startReflogRead(st, len(st.entries))
}

// reflogEntryRowLabel is the accessible label of one entry's row: the
// selector, the action and the subject the row shows, so the row reads as
// exactly what it offers.
func reflogEntryRowLabel(e git.ReflogEntry) string {
	return e.Selector + ", " + e.Action + ", " + e.Commit.Subject
}

// reflogModals mounts the dialogs the Reflog dialog itself and its row
// menu open: the Reflog dialog on every page, and the Checkout Commit
// dialog its rows open on every page but History — there the commit
// actions already mount it, and rendering it twice in one frame would
// duplicate the dialog.
func (a *app) reflogModals(c *ui.Context) {
	a.reflogDialog(c)
	if a.route.page != pageHistory {
		a.checkoutCommitModal(c)
	}
}

// reflogDialog is the Reflog dialog: HEAD's reflog read in the background
// on open, one row per entry with its selector, hash, action, time and
// subject, Load More appending the next page while the walk goes on. The
// dialog mounts at the frame root, so it shows on either page and counts
// into the menu gate with every other dialog.
func (a *app) reflogDialog(c *ui.Context) {
	p := a.pal
	st := reflogUI(a)
	if !st.open {
		return
	}

	enterClose := false
	_, cancelled, _ := dialogFrame(c, p, "reflog-modal", &st.open, "Reflog", 640, func() {
		// Enter closes: the dialog has one button, so the frame registers
		// no shortcut of its own, and the rows never take Enter — choosing
		// is all a click does.
		if c.Shortcut(0, ui.KeyEnter) {
			enterClose = true
		}

		switch {
		case len(st.entries) == 0 && st.reading:
			ui.Row(c.Key("reflog-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Reflog Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).AccessHidden(true)
				ui.Text(c, "Loading reflog…").FontSize(12).TextColor(p.muted).SingleLine()
			})
		case len(st.entries) == 0 && st.readErr != "":
			ui.Text(c, st.readErr).FontSize(11.5).TextColor(p.danger).MaxWidth(604)
		case len(st.entries) == 0:
			ui.Text(c, "No reflog entries.").FontSize(12.5).TextColor(p.text)
		default:
			a.reflogList(c, p, st)
		}
	},
		dialogAction{key: "reflog-close", text: "Close", label: "Close"},
		dialogAction{})
	if cancelled || enterClose || !st.open {
		a.closeReflogDialog()
	}
}

// reflogList renders the entries the reads produced: one row per entry in
// the walk's own order — selector, short hash, action, relative time and
// subject, the action and the subject truncating instead of wrapping — and
// the Load More control while the walk goes on. The list chooses rows by
// clicking and draws the choice; choosing is all a click does.
func (a *app) reflogList(c *ui.Context, p palette, st *reflogUIState) {
	st.list.Key = func(row int) any { return st.entries[row].Selector }
	st.list.Selected = &st.selected
	st.list.Label = func(row int) string {
		if row < len(st.labels) {
			return st.labels[row]
		}
		return reflogEntryRowLabel(st.entries[row])
	}
	listTheme := *c.Theme()
	listTheme.Accent = p.listSelected
	listTheme.AccentText = p.onAccent
	// The list takes the height of its rows up to the cap: a short reflog
	// leaves no empty band beneath it, and a long one scrolls.
	height := float32(len(st.entries)*23 + 5)
	if height > 300 {
		height = 300
	}
	ui.Themed(c.Key("reflog-list-theme"), &listTheme).
		FillWidth().Height(height).Shrink(0).Background(ui.Transparent).
		Children(func() {
			ui.List(c.Key("reflog-list"), &st.list, len(st.entries)).
				FillWidth().FillHeight().Gap(1).Padding(2, 2).
				Rows(func(row ui.ListRow) {
					dateText := ""
					if row.Index < len(st.dates) {
						dateText = st.dates[row.Index]
					}
					a.reflogEntryRow(row, p, st.entries[row.Index], dateText)
				})
		})
	if st.readErr != "" && len(st.entries) > 0 {
		ui.Text(c, st.readErr).FontSize(11.5).TextColor(p.danger).MaxWidth(604)
	}
	if st.more {
		ui.Row(c.Key("reflog-more-row")).FillWidth().Justify(ui.Center).Children(func() {
			if ui.Button(c.Key("reflog-load-more"), "Load More").Label("Load More").Disabled(st.reading).Clicked() && !st.reading {
				a.reflogLoadMore()
			}
		})
	}
}

// reflogEntryRow renders one reflog entry: the selector git numbers it
// with, the short hash of the commit HEAD moved to, the entry's action and
// time, and the commit's subject. Text colors follow the row's emphasis,
// exactly as the history rows' do: white on the accent fill of a chosen
// row in the focused list, the ordinary colors otherwise. The right-click
// menu acts on the entry the row names — captured here by value, never
// read back from the selection — because a right-click does not choose
// the row.
func (a *app) reflogEntryRow(row ui.ListRow, p palette, e git.ReflogEntry, dateText string) {
	c := row.Context
	metaColor := p.muted
	textColor := p.text
	if row.Emphasized() {
		metaColor = p.onAccentMuted
		textColor = p.onAccent
	}
	ui.Row(c).
		Height(22).
		FillWidth().
		PaddingX(6).
		Gap(8).
		AlignItems(ui.Center).
		Children(func() {
			ui.Text(c, e.Selector).Font("monospace").FontSize(11).TextColor(metaColor).SingleLine().Width(66).Shrink(0)
			ui.Text(c, e.Commit.Short()).Font("monospace").FontSize(11).TextColor(metaColor).SingleLine().Width(54).Shrink(0)
			ui.Text(c, e.Action).FontSize(11).TextColor(textColor).SingleLine().Ellipsis("…").Width(192).Shrink(0)
			ui.Text(c, dateText).FontSize(11).TextColor(metaColor).SingleLine().Width(76).Shrink(0)
			ui.Text(c, e.Commit.Subject).FontSize(11).TextColor(textColor).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		}).
		ContextMenu(func(m *ui.Menu) {
			a.reflogEntryMenu(m, e)
		})
}

// reflogEntryMenu is the context menu of one entry's row: the recovery
// actions of the entry's commit, then the copy items every commit menu
// carries. New Branch… and Checkout Commit… end the dialog before opening
// theirs: both are modals of the same window, and the Reflog dialog must
// not stay beneath the dialog the choice opens.
//
// New Branch… starts at the entry's full commit hash — the source
// reference the write re-reads is the hash itself, so the branch lands on
// the commit even as the reflog moves; the selector HEAD@{n} shifts with
// every new entry and is never it. Checkout Commit… carries the disabled
// rules of the commit context menu's item exactly: no checkout while a
// write or an operation is in flight, and none to the commit HEAD already
// is detached at.
func (a *app) reflogEntryMenu(m *ui.Menu, e git.ReflogEntry) {
	snap := a.session.Snapshot()
	branchDisabled := a.session.Busy() || e.Commit.Hash == ""
	if m.Item("New Branch…").Disabled(branchDisabled).Chosen() {
		a.closeReflogDialog()
		a.openBranchCreateDialog(e.Commit.Hash, e.Commit.Short(), e.Commit.Hash)
	}
	detachedThere := snap.Status.Branch == "" && snap.Status.Head == e.Commit.Hash
	checkoutDisabled := a.session.Busy() || snap.Status.State != "" || detachedThere
	if m.Item("Checkout Commit…").Disabled(checkoutDisabled).Chosen() {
		a.closeReflogDialog()
		a.openCheckoutModal(e.Commit)
	}
	a.copyCommitMenuItems(m, e.Commit)
}
