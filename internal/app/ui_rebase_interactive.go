package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/rebaseplan"
	"github.com/zhdsmy/branchline/internal/session"
)

// interactiveRebaseListHeight returns the exact height of a fixed-height
// virtual list up to maxHeight: giving the list its real height from the
// first frame avoids an initial layout sized from an estimated row height
// jumping when the rows are measured, which would shift the centered dialog
// underneath a pointer press on a draggable row.
const (
	irRowHeight     float32 = 30
	irRowGap        float32 = 2
	irRowsMaxHeight float32 = 320
)

func interactiveRebaseListHeight(count int, rowHeight, gap, maxHeight float32) float32 {
	if count <= 0 {
		return 0
	}
	return min(float32(count)*rowHeight+float32(count-1)*gap, maxHeight)
}

// irActionBackend converts the displayed action back to the lowercase verb
// the rebase todo language uses.
func irActionBackend(action string) string {
	return strings.ToLower(action)
}

// interactiveRebaseUIState is the per-app state of the interactive rebase:
// the form draft with the HEAD, branch and base it was opened against, the
// plan rows as the user edits them, the asynchronous plan read behind the
// form, and the repository generation they belong to.
type interactiveRebaseUIState struct {
	repoGen uint64

	open          bool
	branch        string
	onto          string
	ontoLabel     string
	expectedHead  string
	loading       bool
	readErr       error
	rows          []*rebaseplan.Row
	submitClicked bool

	// list is the place of the plan rows list, kept by item key across the
	// moves of the rows, and moves is the queue of row moves clicked while
	// the list built: a move applies only once every row of the pass is
	// built, so one pass never draws a commit twice. moves is drained within
	// the frame it was recorded in and never survives it.
	list  ui.ListState
	moves []interactiveRebaseMove

	// planVersion counts the in-place mutations of the plan rows — a chosen
	// action and every move that really swaps — so a mutation the backing
	// slice cannot show still invalidates the derived cache. A wholesale
	// replacement of rows needs no count: the cache key compares the backing
	// array itself.
	planVersion uint64

	// derived is the cache of everything the form computes from the plan and
	// the message state: fold chains, message targets, the validation, the
	// drop count, the blocker results, the messages still to read and the
	// result preview. An unchanged plan and message state hit it, so a frame
	// scans nothing.
	derived irDerivedCache

	// resultExpanded is the toggle of the rebase result list, collapsed
	// every time the form opens and never saved: the preview answers what
	// this rebase leaves behind, a question the user asks of the draft at
	// hand, so nothing of it survives into the next draft. resultList is
	// the place of the expanded rows, kept by commit across their moves.
	resultExpanded bool
	resultList     ui.ListState
}

// interactiveRebaseMove is one move of the plan a control recorded: the
// commit it moves, and either the direction in the execution order — a move
// button's ±1 — or, for a drag drop, the hash of the display row below the
// insertion line, empty for the line past the bottom row. A move with dir
// zero applies as a drag drop; both kinds resolve their target by the full
// hash in the current order when they apply, never by a captured position.
type interactiveRebaseMove struct {
	hash  string
	dir   int
	after string
}

// interactiveRebaseUI returns the app's interactive rebase state, creating
// it on first use and discarding every open form draft when the repository
// generation moved past it: a switch or close makes the captured base, HEAD,
// branch and plan meaningless, so nothing of the previous repository carries
// over. The plan read of the closing form is canceled with it, so its late
// result can never land in the next repository's form.
func interactiveRebaseUI(a *app) *interactiveRebaseUIState {
	st := featureState(a, func() *interactiveRebaseUIState { return &interactiveRebaseUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		if st.open || st.loading {
			a.session.CancelRead("ir-plan")
		}
		st.clearInteractiveRebaseDraft()
		a.clearInteractiveRebaseOptions()
		a.clearInteractiveRebaseMessages()
	}
	return st
}

// clearInteractiveRebaseDraft closes the form and drops every value captured
// for it, so a reopened form starts from the repository as it is then.
func (st *interactiveRebaseUIState) clearInteractiveRebaseDraft() {
	st.open = false
	st.branch = ""
	st.onto = ""
	st.ontoLabel = ""
	st.expectedHead = ""
	st.loading = false
	st.readErr = nil
	st.rows = nil
	st.submitClicked = false
	st.list = ui.ListState{}
	st.moves = nil
	st.derived = irDerivedCache{}
	st.resultExpanded = false
	st.resultList = ui.ListState{}
}

// commitInteractiveRebaseMenuItems adds the interactive rebase item to the
// context menu of one commit of the History list: rewriting the commits of
// the current branch that come after that commit. Right-clicking HEAD itself
// would leave an empty plan, so the item disables on the HEAD commit row
// besides the shared operation and repository conditions; a detached or
// unborn HEAD has no branch for the rebase to move.
func (a *app) commitInteractiveRebaseMenuItems(m *ui.Menu, cm git.Commit) {
	snap := a.session.Snapshot()
	label := "Interactively Rebase HEAD to Here…"
	if snap.Status.Branch != "" {
		label = "Interactively Rebase '" + snap.Status.Branch + "' to Here…"
	}
	disabled := a.session.Busy() || snap.Status.State != "" || snap.Status.Head == "" || snap.Status.Branch == "" || cm.Hash == snap.Status.Head
	if m.Item(label).Disabled(disabled).Chosen() {
		a.openInteractiveRebaseModal(cm)
	}
}

// openInteractiveRebaseModal opens the Interactive Rebase form for the
// commits after cm. Everything the form or its worker needs later is
// captured now, on the UI thread: the full hash of the base commit — onto is
// never a branch or reflog expression, so what the plan rewrites cannot move
// underneath the form without the guard noticing — and the HEAD hash and
// branch the rebase must still find when it runs. The plan read starts here
// so the rows are on their way before the form first renders.
func (a *app) openInteractiveRebaseModal(cm git.Commit) {
	st := interactiveRebaseUI(a)
	snap := a.session.Snapshot()
	st.open = true
	st.branch = snap.Status.Branch
	st.onto = cm.Hash
	st.ontoLabel = ops.IrShort(cm.Hash) + " " + cm.Subject
	st.expectedHead = snap.Status.Head
	st.readErr = nil
	st.rows = nil
	st.submitClicked = false
	st.list = ui.ListState{}
	st.moves = nil
	st.derived = irDerivedCache{}
	st.resultExpanded = false
	st.resultList = ui.ListState{}
	a.clearInteractiveRebaseMessages()
	a.startInteractiveRebasePlanRead(st)
	a.startInteractiveRebaseOptionsRead(st.onto, st.branch, st.expectedHead)
}

// startInteractiveRebasePlanRead reads the plan of the open form in one
// background read. The base is captured before the read starts and the
// result lands only when the form still waits for the plan of exactly that
// base: a retried read, a reopened form or a switched repository invalidates
// the sequence in between, and the onto comparison rejects a stale callback
// of the same generation outright.
func (a *app) startInteractiveRebasePlanRead(st *interactiveRebaseUIState) {
	onto := st.onto
	st.loading = true
	st.readErr = nil
	st.list = ui.ListState{}
	st.moves = nil
	st.derived = irDerivedCache{}
	session.Read(a.session, "ir-plan", func(repo *git.Repo) ([]git.RebaseTodo, error) {
		return repo.RebaseRangePlan(onto)
	}, func(plan []git.RebaseTodo, err error) {
		if !st.open || st.onto != onto {
			return
		}
		st.loading = false
		defer a.kickInteractiveRebaseOptionsRead(onto)
		if err != nil {
			st.readErr = err
			return
		}
		st.readErr = nil
		rows := make([]*rebaseplan.Row, len(plan))
		for i, step := range plan {
			rows[i] = &rebaseplan.Row{
				Hash:    step.Hash,
				Subject: step.Subject,
				Author:  step.Author,
				Action:  rebaseplan.ActionDisplay(step.Action),
			}
		}
		st.rows = rows
		st.list = ui.ListState{}
		st.moves = nil
		st.derived = irDerivedCache{}
	})
}

// applyInteractiveRebaseMoves executes every move the rows queued while the
// list built — a move button's step or a drag's drop — counting the plan
// version once per move that really changed the order: the backing array
// stays through every in-place mutation, so only the version can tell the
// derived cache the rows changed.
func applyInteractiveRebaseMoves(st *interactiveRebaseUIState) {
	for _, m := range st.moves {
		changed := false
		if m.dir != 0 {
			changed = rebaseplan.MoveRow(st.rows, m.hash, m.dir)
		} else {
			changed = rebaseplan.MoveRowAfter(st.rows, m.hash, m.after)
		}
		if changed {
			st.planVersion++
		}
	}
	st.moves = st.moves[:0]
}

// interactiveRebaseModal is the Interactive Rebase form: it lists the
// commits the rebase will replay, newest on top as the History list shows
// them, with the action and the position of each commit the user controls.
// The submit button stays disabled until a plan is read, while a read is in
// flight, while it failed, while the draft folds into nothing, and while a
// write is running — none of those states can produce a rebase the user
// confirmed. A plan dropping commits makes the dialog destructive: dropping
// a commit is the user's own choice in the row's action list, but the Enter
// key must never finish it, because a user choosing actions row by row
// presses Enter there all the time.
func (a *app) interactiveRebaseModal(c *ui.Context) {
	p := a.pal
	st := interactiveRebaseUI(a)
	if !st.open {
		return
	}

	// Drain any deferred move queued by a late-built row during the previous
	// layout pass before deriving plan state for this frame.
	if !st.loading && st.readErr == nil && len(st.moves) > 0 {
		applyInteractiveRebaseMoves(st)
	}

	ensureInteractiveRebaseMessages(a, st)
	// Everything the form derives from the plan and the message state comes
	// out of the one cache: an unchanged plan scans nothing frame after
	// frame, and a plan or message mutation recomputes the whole set once.
	derived := st.irDerived(interactiveRebaseMessages(a))
	msgLoading, msgFailed, msgValidation := derived.msgLoading, derived.msgFailed, derived.msgValidation
	problem := derived.problem
	drops := derived.drops
	rebaseDisabled := a.session.Busy() || st.loading || st.readErr != nil || len(st.rows) == 0 || problem != "" || msgLoading || msgFailed || msgValidation != ""

	// A plan that drops commits discards them outright: the confirmation is
	// the destructive one — red, deaf to Enter, its autofocus ignored — while
	// a plan keeping every commit only reshapes the branch the rebase replays
	// anyway, so its Rebase confirms on Enter like every non-destructive
	// dialog.
	primary := dialogAction{key: "ir-start", text: "Rebase", label: "Rebase", disabled: rebaseDisabled, autoFocus: true}
	if drops > 0 {
		primary = dialogAction{key: "ir-start", text: "Rebase", label: "Rebase", disabled: rebaseDisabled, destructive: true}
	}

	_, cancelled, confirmed := dialogFrame(c, p, "ir", &st.open, "Interactive Rebase", 640, func() {
		ui.Text(c, "Drag a row or use its arrows to change the order; the rebase applies the commits from bottom to top.").FontSize(12).TextColor(p.muted).MaxWidth(604)
		ui.Field(c, "Rebase:", func() {
			ui.Text(c, st.branch).Font("monospace").FontSize(12).TextColor(p.text)
		})
		ui.Field(c, "Onto:", func() {
			ui.Text(c, st.ontoLabel).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…")
		})
		switch {
		case st.loading:
			// A new plan read starts the rows list from the top again:
			// the place of the rows it replaces means nothing to it, as
			// the scroll container's reset offset did before.
			st.list = ui.ListState{}
			st.moves = nil
			ui.Text(c, "Loading plan…").FontSize(12.5).TextColor(p.muted)
		case st.readErr != nil:
			st.moves = nil
			ui.Text(c, st.readErr.Error()).FontSize(12).TextColor(p.danger).MaxWidth(604)
			if ui.Button(c.Key("ir-retry"), "Retry").Label("Retry").Clicked() {
				a.startInteractiveRebasePlanRead(st)
			}
		default:
			// The list draws only the rows in view; its order is the reverse
			// of the execution order, the newest commit on top. A move
			// button's click cannot swap rows while the rows build — the
			// rows not built yet would shift underneath the pass, drawing
			// one commit twice — so the button records the move and the
			// swaps apply once the whole list is built. The pass rebuilds
			// for the click it consumed, so the frame shows the outcome the
			// same as an immediate swap would. With fewer rows than the
			// list's height the list is exactly as tall as its content;
			// past MaxHeight it scrolls.
			st.list.KeepOffset = true
			st.list.Key = func(row int) any { return st.rows[len(st.rows)-1-row].Hash }
			st.list.Reorder = func(rows []int, to int) {
				// rows and to are display positions of the order before the
				// drag: to is the row the insertion line sits before, len the
				// line past the bottom row. The list is the reverse
				// projection of the execution order, so the row below the
				// insertion line is rows[len-1-to] there; past the bottom row
				// the drop makes the dragged commit the oldest of the replay.
				// The drop cannot swap rows while the rows build for the same
				// reason a move button cannot, so it queues into the same
				// moves list and applies once the whole list is built.
				if len(rows) != 1 || rows[0] < 0 || rows[0] >= len(st.rows) || to < 0 || to > len(st.rows) {
					return
				}
				after := ""
				if to < len(st.rows) {
					after = st.rows[len(st.rows)-1-to].Hash
				}
				st.moves = append(st.moves, interactiveRebaseMove{hash: st.rows[len(st.rows)-1-rows[0]].Hash, after: after})
			}
			ui.List(c.Key("ir-rows-scroll"), &st.list, len(st.rows)).
				Height(interactiveRebaseListHeight(len(st.rows), irRowHeight, irRowGap, irRowsMaxHeight)).
				Gap(irRowGap).FillWidth().
				Rows(func(r ui.ListRow) {
					a.interactiveRebaseRowView(r.Context, p, st, st.rows, len(st.rows)-1-r.Index)
				})
			if len(st.moves) > 0 {
				applyInteractiveRebaseMoves(st)
			}
		}
		a.interactiveRebaseResultSection(c, p, st, derived)
		a.interactiveRebaseMessagePanel(c, p, st)
		if drops > 0 {
			ui.Text(c, fmt.Sprintf("%d commit(s) will be dropped.", drops)).FontSize(12).TextColor(p.danger)
		}
		if problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(604)
		}
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(604)
		}
		a.interactiveRebaseOptionsSection(c, p)
	},
		dialogAction{key: "ir-cancel", text: "Cancel", label: "Cancel"},
		primary)
	if confirmed {
		a.submitInteractiveRebase()
	}
	// Canceling, dismissing and a rebase finishing behind the form all end in
	// the one close, once: the submission keeps the form open over its write,
	// so no two of these can need the close in the same pass.
	if cancelled || !st.open {
		a.closeInteractiveRebaseModal()
	}
}

// interactiveRebaseRowView renders one plan row of the form: the short hash,
// subject and author of the commit, its move controls and its action choice.
// display is the plan in the execution order and pos the row's position in
// it — the form shows the newest commit on top — so the top row is already
// as late as it can go and disables moving up, the bottom row disables
// moving down. The order display holds never changes while the rows build:
// move buttons record their clicks, and the swaps apply once the whole list
// is built.
func (a *app) interactiveRebaseRowView(c *ui.Context, p palette, st *interactiveRebaseUIState, display []*rebaseplan.Row, pos int) {
	row := display[pos]
	short := ops.IrShort(row.Hash)
	ui.Row(c.Key("ir-row-" + row.Hash)).Height(irRowHeight).FillWidth().Gap(8).AlignItems(ui.Center).PaddingX(4).Children(func() {
		ui.Text(c, short).Font("monospace").FontSize(11).TextColor(p.muted).Width(56).Shrink(0).SingleLine()
		// The subject and its message button share one flexible stretch: the
		// subject keeps growing into whatever the button leaves of it, so the
		// button's presence never narrows the row's fixed columns and every
		// row's author text starts at the same x.
		ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, row.Subject).FontSize(12.5).TextColor(p.text).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			a.interactiveRebaseRowMessageButton(c, p, st, display, pos)
		})
		ui.Text(c, row.Author).FontSize(11.5).TextColor(p.muted).SingleLine().Ellipsis("…").Width(96).Shrink(0)

		upDisabled := pos == len(display)-1
		a.interactiveRebaseMoveButton(c, p, st, row, "up", upDisabled)
		downDisabled := pos == 0
		a.interactiveRebaseMoveButton(c, p, st, row, "down", downDisabled)

		action := ui.Select(c.Key("ir-action-"+row.Hash), &row.Action, rebaseplan.ActionNames).Label("Action " + short).Width(104).Shrink(0)
		if action.Changed() {
			// The choice wrote the row in place through the binding: the plan's
			// backing array is unchanged, so the plan version carries the
			// mutation to the derived cache.
			st.planVersion++
			if row.Action == "Reword" {
				// Choosing Reword is the user's request to edit the message:
				// the editor opens on the row at once, and the read of the
				// original messages starts in the same frame instead of one
				// later.
				a.openInteractiveRebaseMessageEditor(st, row.Hash)
			}
			ensureInteractiveRebaseMessages(a, st)
		}
	})
}

// interactiveRebaseMoveButton is one move control of a plan row. Screen up
// is later in the execution order (+1), screen down is earlier (-1): the
// list is the reverse projection of the order the rebase applies.
func (a *app) interactiveRebaseMoveButton(c *ui.Context, p palette, st *interactiveRebaseUIState, row *rebaseplan.Row, direction string, disabled bool) {
	sf := "chevron.up"
	fallback := fallbackUpArr
	dir := 1
	if direction == "down" {
		sf = "chevron.down"
		fallback = fallbackDownArr
		dir = -1
	}
	label := "Move Up " + ops.IrShort(row.Hash)
	if direction == "down" {
		label = "Move Down " + ops.IrShort(row.Hash)
	}
	color := p.muted
	if disabled {
		color = p.faint
	}
	b := ui.ButtonBase(c.Key("ir-move-"+direction+"-"+row.Hash)).
		Size(22, 22).
		Radius(5).
		Center().
		Shrink(0).
		Label(label).
		Disabled(disabled).
		FocusRing(false)
	if b.Hovered() && !disabled {
		b.Background(p.hover)
	}
	b.Children(func() {
		symbolIcon(c, sf, fallback, 10, color)
	})
	if b.Clicked() {
		// The swap applies once the whole list is built: a row not yet built
		// must never shift underneath the pass and draw its commit twice.
		st.moves = append(st.moves, interactiveRebaseMove{hash: row.Hash, dir: dir})
	}
}

// closeInteractiveRebaseModal closes the form, cancels its plan read and
// clears the draft. Canceling, dismissing and finishing a rebase all end
// here so no captured base or plan survives the form.
func (a *app) closeInteractiveRebaseModal() {
	st := interactiveRebaseUI(a)
	if st.open || st.loading {
		a.session.CancelRead("ir-plan")
	}
	st.clearInteractiveRebaseDraft()
	a.clearInteractiveRebaseOptions()
	a.clearInteractiveRebaseMessages()
}

// submitInteractiveRebase starts the rebase the form describes through the
// session's write path. The form stays open with its draft: the background
// worker re-validates everything it assumed, and a refusal is the user's to
// fix, so only a started-and-finished rebase closes the form. The plan, the
// base, HEAD and the branch are captured here by value — the rows are copied
// outright, so the worker never reads mutable form state.
func (a *app) submitInteractiveRebase() {
	st := interactiveRebaseUI(a)
	if a.session.Busy() {
		return
	}
	if st.loading || st.readErr != nil || len(st.rows) == 0 {
		return
	}
	if rebaseplan.Problem(st.rows) != "" {
		return
	}
	plan, err := a.buildInteractiveRebasePlan(st)
	if err != nil {
		return
	}
	st.submitClicked = true
	onto := st.onto
	expectedHead := st.expectedHead
	expectedBranch := st.branch
	opts := a.interactiveRebaseOptions()
	a.session.DoThen("Rebasing", func(repo *git.Repo) error {
		return ops.InteractiveRebaseWithOptionsGuard(repo, expectedHead, expectedBranch, onto, plan, opts)
	}, func(err error) {
		if err == nil {
			a.closeInteractiveRebaseModal()
		}
	})
}
