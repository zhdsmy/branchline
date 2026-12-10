package app

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/repoerr"
)

// commitActionsUIState is the per-app state of the commit context actions:
// the Reset dialog draft with the HEAD and branch it was opened against, and
// the repository generation they belong to.
type commitActionsUIState struct {
	repoGen uint64

	resetOpen         bool
	resetBranch       string
	resetExpectedHead string
	resetTarget       git.Commit
	resetMode         string
	resetHardAgreed   bool

	// The diagnostics lifecycle of the open dialog. resetLive marks an
	// opening whose close was not logged yet — it outlives resetOpen because
	// a dismissal clears resetOpen before the close line can be written, and
	// it is what keeps one closing from ever logging twice. resetFrames
	// counts the frames the dialog drew in, and resetFramesNoted is the copy
	// of it the frame-end note compared, so a frame that left them equal
	// drew no dialog. resetHidden is the latched hidden state that keeps a
	// run of dialog-less frames to a single hidden line. The window's active
	// state and keyboard focus and the primary display's scale are captured
	// lazily on the first frame of the opening and logged when they change.
	resetLive           bool
	resetOpenedAt       time.Time
	resetFrames         int
	resetFramesNoted    int
	resetHidden         bool
	resetGen            uint64
	resetWinActiveKnown bool
	resetWinActive      bool
	resetWinFocusKnown  bool
	resetWinFocused     bool
	resetScaleKnown     bool
	resetScale          float64

	// readWindowState is an optional test seam returning the live window's
	// keyboard focus and primary display scale. Production leaves it nil and
	// queries a.win.IsFocused and mygo.Screen.PrimaryDisplay when a.win != nil.
	readWindowState func() (focused bool, scale float64, ok bool)
}

// commitActionsUI returns the app's commit-action state, creating it on first
// use and discarding every open dialog draft when the repository generation
// moved past it: a switch or close makes the captured target, HEAD and branch
// meaningless, so the dialogs of the previous repository never carry over.
func commitActionsUI(a *app) *commitActionsUIState {
	st := featureState(a, func() *commitActionsUIState { return &commitActionsUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		if st.resetLive {
			st.logResetClose("generation", "from", strconv.FormatUint(st.resetGen, 10), "to", strconv.FormatUint(gen, 10))
		}
		st.repoGen = gen
		st.clearResetDraft()
	}
	return st
}

// clearResetDraft closes the Reset dialog and drops every value captured for
// it, so a reopened dialog starts from the repository as it is then.
func (st *commitActionsUIState) clearResetDraft() {
	st.resetOpen = false
	st.resetBranch = ""
	st.resetExpectedHead = ""
	st.resetTarget = git.Commit{}
	st.resetMode = ""
	st.resetHardAgreed = false
	st.resetOpenedAt = time.Time{}
	st.resetFrames = 0
	st.resetFramesNoted = 0
	st.resetHidden = false
	st.resetWinActiveKnown = false
	st.resetWinFocusKnown = false
	st.resetScaleKnown = false
}

// logResetClose writes the close line of the dialog opening whose live flag
// is up, with how long it was open and how many frames it drew in, and latches
// the opening closed so no second close of it can ever log again. Logging is
// all this does: the draft clearing stays with closeResetModal and
// clearResetDraft.
func (st *commitActionsUIState) logResetClose(reason string, extra ...string) {
	if !st.resetLive {
		return
	}
	st.resetLive = false
	kv := []string{"reason", reason,
		"open_ms", strconv.FormatInt(time.Since(st.resetOpenedAt).Milliseconds(), 10),
		"frames", strconv.Itoa(st.resetFrames)}
	diagLog("reset-dialog close", append(kv, extra...)...)
}

// resetModeDescriptions are the four git reset modes the dialog offers, in
// the dialog's order, with the one-line explanation shown under the radio
// group for the chosen one.
var resetModeDescriptions = []struct {
	mode  string
	label string
	note  string
}{
	{"soft", "Soft", "Keep all changes and stage differences."},
	{"mixed", "Mixed", "Keep all changes and unstage differences."},
	{"hard", "Hard", "Discard all uncommitted tracked changes and commits after the target revision."},
	{"keep", "Keep", "Keep local changes; stop if a modified file differs between revisions."},
}

func resetModeNote(mode string) string {
	for _, m := range resetModeDescriptions {
		if m.mode == mode {
			return m.note
		}
	}
	return ""
}

// commitContextMenu builds the context menu of one commit of the History
// list. The menu acts on the commit whose row was clicked — captured here by
// value, never read back from the selection — because a right-click does not
// change which row is selected. Further commit actions (cherry-pick, revert,
// tagging) add their items to this one menu so every commit action shares a
// single composition root.
func (a *app) commitContextMenu(m *ui.Menu, cm git.Commit) {
	a.multiRebaseMenuItems(m, cm)
	a.checkoutCommitMenuItem(m, cm)
	snap := a.session.Snapshot()
	branch := snap.Status.Branch
	current := "HEAD"
	if branch != "" {
		current = "'" + branch + "'"
	}
	disabled := a.session.Busy() || snap.Status.Head == "" || snap.Status.State != ""
	a.commitMergeMenuItems(m, cm)
	a.commitRebaseMenuItems(m, cm)
	a.commitInteractiveRebaseMenuItems(m, cm)
	a.commitRebaseQuickMenuItems(m, cm)
	if m.Item("Reset " + current + " to Here…").Disabled(disabled).Chosen() {
		a.openResetModal(cm)
	}
	m.Separator()
	a.commitBisectMenuItems(m, cm)
	a.commitReplayMenuItems(m, cm)
	m.Separator()
	// Comparing against the working tree reads it as it is, which a write in
	// flight would race; before the first snapshot the selection the mode
	// starts from does not exist yet either.
	compareLocalDisabled := a.session.Busy() || !a.session.Loaded()
	if m.Item("Compare to Local Changes").Disabled(compareLocalDisabled).Chosen() {
		a.startHistoryCompareLocal(cm)
	}
	a.savePatchMenuItem(m, cm)
	a.copyPatchMenuItem(m, cm)
	a.commitWebMenuItem(m, cm)
	a.copyCommitMenuItems(m, cm)
	a.customCommandCommitMenuItems(m, cm)
}

// openResetModal opens the Reset dialog for the commit cm. Everything the
// dialog or its worker needs later is captured now, on the UI thread: the
// commit itself with its parents cloned, and the HEAD hash and branch the
// reset must still find when it runs — the background guard refuses the write
// when either has moved since.
func (a *app) openResetModal(cm git.Commit) {
	st := commitActionsUI(a)
	if st.resetLive {
		st.logResetClose("reopen")
	}
	snap := a.session.Snapshot()
	cm.Parents = append([]string(nil), cm.Parents...)
	st.resetOpen = true
	st.resetBranch = snap.Status.Branch
	st.resetExpectedHead = snap.Status.Head
	st.resetTarget = cm
	st.resetMode = "mixed"
	st.resetHardAgreed = false
	st.resetLive = true
	st.resetOpenedAt = time.Now()
	st.resetFrames = 0
	st.resetFramesNoted = 0
	st.resetHidden = false
	st.resetGen = a.session.Generation()
	st.resetWinActiveKnown = false
	st.resetWinFocusKnown = false
	st.resetScaleKnown = false
	diagLog("reset-dialog open", "detached", strconv.FormatBool(snap.Status.Branch == ""), "gen", strconv.FormatUint(st.resetGen, 10))
}

// commitActionModals mounts the modals of the commit context actions. It is
// the single composition root for every modal the commit context menu opens:
// the Reset dialog now, cherry-pick and revert later. It renders on the
// History page regardless of which page section is showing, because a modal
// belongs to the window, not to the list the click happened in.
func (a *app) commitActionModals(c *ui.Context) {
	a.resetModal(c)
	a.commitReplayModals(c)
	a.interactiveRebaseModal(c)
	a.checkoutCommitModal(c)
	a.commitRebaseQuickModals(c)
	a.multiRebaseModals(c)
	a.fileResetModal(c)
	a.bisectEndModal(c)
}

// resetModal is the Reset dialog: it moves the current branch — or the
// detached HEAD — to the commit it was opened for, in one of the four reset
// modes. The destructive Hard mode asks for an explicit second agreement, and
// its confirmation also stays disabled while a repository write is running,
// because a busy session would refuse the write anyway.
func (a *app) resetModal(c *ui.Context) {
	p := a.pal
	st := commitActionsUI(a)
	if !st.resetOpen {
		return
	}
	st.resetFrames++
	// The second agreement belongs to Hard alone: switching to another mode
	// puts the box back to unchecked, so a leftover tick never arms a later
	// Hard reset by accident.
	if st.resetMode != "hard" {
		st.resetHardAgreed = false
	}

	branchLabel := st.resetBranch
	if branchLabel == "" {
		branchLabel = "HEAD"
	}
	title := "Reset Current Branch to Revision"
	if st.resetBranch == "" {
		title = "Reset HEAD to Revision"
	}
	confirmDisabled := a.session.Busy() || (st.resetMode == "hard" && !st.resetHardAgreed)

	dismissed, cancelled, confirmed := dialogFrame(c, p, "commit-reset-modal", &st.resetOpen, title, 460, func() {
		ui.Field(c, "Branch:", func() {
			ui.Text(c, branchLabel).Font("monospace").FontSize(12).TextColor(p.text)
		})
		ui.Field(c, "Move to:", func() {
			ui.Text(c, st.resetTarget.Short()+" "+st.resetTarget.Subject).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…")
		})
		ui.RadioGroup(c, func() {
			for _, m := range resetModeDescriptions {
				ui.Radio(c, &st.resetMode, m.mode, m.label)
			}
		}).Label("Reset Type")
		noteColor := p.muted
		if st.resetMode == "hard" {
			noteColor = p.danger
		}
		ui.Text(c, resetModeNote(st.resetMode)).FontSize(12).TextColor(noteColor)
		if st.resetMode == "hard" {
			ui.Checkbox(c.Key("reset-hard-agree"), &st.resetHardAgreed, "I understand, discard all local changes")
		}
	},
		dialogAction{key: "reset-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "reset-confirm", text: "Confirm Reset", label: "Confirm Reset", disabled: confirmDisabled, destructive: true})
	if cancelled {
		a.closeResetModal("cancel")
	}
	if confirmed {
		a.submitReset()
	}
	if dismissed || !st.resetOpen {
		// The modal itself ended the dialog — Escape or a click on the
		// backdrop, which the frame reports as its dismissal.
		a.closeResetModal("dismiss")
	}
}

// closeResetModal closes the Reset dialog and clears its draft. Canceling,
// dismissing and submitting all end here so no captured target or agreement
// survives the dialog. The close of a live opening logs exactly once.
func (a *app) closeResetModal(reason string) {
	st := commitActionsUI(a)
	st.logResetClose(reason)
	st.clearResetDraft()
}

// submitReset runs the reset the dialog describes through the session's write
// path. The background worker re-validates everything the dialog assumed —
// the HEAD, the branch, the absence of an operation in progress and the
// target commit itself — because any of it can change between the click and
// the write. A second guard against the mode and the Hard agreement stands in
// front even though the button already enforces both: a disabled control must
// never be the only thing protecting the working tree.
func (a *app) submitReset() {
	st := commitActionsUI(a)
	if a.session.Busy() {
		return
	}
	mode := st.resetMode
	if mode == "hard" && !st.resetHardAgreed {
		return
	}
	target := st.resetTarget.Hash
	expectedHead := st.resetExpectedHead
	expectedBranch := st.resetBranch
	a.closeResetModal("confirm")
	a.session.Do("Resetting", func(repo *git.Repo) error {
		return resetWithGuard(repo, expectedHead, expectedBranch, target, mode)
	})
}

// diagPageName is the diagnostics name of a page: a fixed word, never
// anything the repository or the user supplies.
func diagPageName(page pageKind) string {
	switch page {
	case pageHistory:
		return "history"
	default:
		return "changes"
	}
}

// resetHiddenWhy classifies what keeps the open Reset dialog out of the
// frame: no repository at all, the repository's missing-directory notice
// replacing the page, or the route pointing at a page the dialog does not
// mount on. Anything else the caller cannot classify is unknown.
func (a *app) resetHiddenWhy() string {
	switch {
	case !a.session.HasRepo():
		return "no-repo"
	case !a.session.Loading() && repoerr.IsMissingRepo(a.session.Meta().Kind, a.session.LoadErr()):
		return "missing-repo"
	case a.route.page != pageHistory:
		return "page"
	default:
		return "unknown"
	}
}

// noteResetDialogFrame runs once per frame at the end of the window's view
// and writes the diagnostics only a whole frame can answer: whether a
// repository generation move closed an open dialog while History was not
// drawn, whether the open Reset dialog drew in it at all, and how the
// window's active state, its keyboard focus and the primary display's scale
// moved while the dialog was open. The dialog's drawing is the frame counter
// of the state: resetModal increments it every frame it builds, so a frame
// that leaves the count as the previous frame noted it drew no dialog.
func (a *app) noteResetDialogFrame(c *ui.Context) {
	st := commitActionsUI(a)
	if !st.resetOpen {
		return
	}
	drawn := st.resetFrames != st.resetFramesNoted
	st.resetFramesNoted = st.resetFrames
	switch {
	case drawn && st.resetHidden:
		st.resetHidden = false
		diagLog("reset-dialog shown")
	case !drawn && !st.resetHidden:
		st.resetHidden = true
		diagLog("reset-dialog hidden", "page", diagPageName(a.route.page), "why", a.resetHiddenWhy())
	}

	// The window's active state reads through the frame's context on every
	// platform; keyboard focus and primary display scale need the running
	// application — headless tests have no native window unless they install
	// readWindowState. Each logs on change alone.
	if active := c.WindowActive(); !st.resetWinActiveKnown {
		st.resetWinActiveKnown = true
		st.resetWinActive = active
	} else if active != st.resetWinActive {
		st.resetWinActive = active
		diagLog("reset-dialog window", "active", strconv.FormatBool(active))
	}
	var focused bool
	var scale float64
	var haveWin bool
	if st.readWindowState != nil {
		focused, scale, haveWin = st.readWindowState()
	} else if a.win != nil {
		focused = a.win.IsFocused()
		scale = mygo.Screen.PrimaryDisplay().ScaleFactor
		haveWin = true
	}
	if haveWin {
		if !st.resetWinFocusKnown {
			st.resetWinFocusKnown = true
			st.resetWinFocused = focused
		} else if focused != st.resetWinFocused {
			st.resetWinFocused = focused
			diagLog("reset-dialog window", "focused", strconv.FormatBool(focused))
		}
		if !st.resetScaleKnown {
			st.resetScaleKnown = true
			st.resetScale = scale
		} else if scale != st.resetScale {
			diagLog("reset-dialog scale", "from", strconv.FormatFloat(st.resetScale, 'f', -1, 64), "to", strconv.FormatFloat(scale, 'f', -1, 64))
			st.resetScale = scale
		}
	}
}

// resetWithGuard re-validates the repository against what the Reset dialog
// captured before it moves HEAD: the status must still be readable, no merge,
// rebase, cherry-pick or revert may be in progress, HEAD and the branch must
// still be exactly where the dialog saw them, and the target commit must
// still exist. Only then does the reset run. Any check failing returns the
// error without touching the working tree, the index or HEAD — the dialog's
// snapshot of the repository can be stale by the time the write starts, and
// in particular a Hard reset on a moved HEAD must never discard changes the
// user confirmed against a different state.
func resetWithGuard(repo *git.Repo, expectedHead, expectedBranch, targetHash, mode string) error {
	switch mode {
	case "soft", "mixed", "hard", "keep":
	default:
		return fmt.Errorf("unknown reset mode %q", mode)
	}
	if expectedHead == "" {
		return fmt.Errorf("cannot reset: the repository has no commits")
	}
	if targetHash == "" {
		return fmt.Errorf("cannot reset: no target commit")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot reset: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot reset: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot reset: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if _, err := repo.PathHash(targetHash + "^{commit}"); err != nil {
		return fmt.Errorf("cannot reset: the target commit %s no longer exists: %w", targetHash, err)
	}
	return repo.Reset(targetHash, mode)
}
