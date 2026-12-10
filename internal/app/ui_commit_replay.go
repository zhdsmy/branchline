package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// captureOperationIdentity snapshots the operation the status is showing.
func captureOperationIdentity(st git.Status) ops.OperationIdentity {
	return ops.OperationIdentity{State: st.State, Head: st.Head, Target: st.Operation, Stop: st.Stopped}
}

// commitReplayUIState is the per-app state of the commit replay actions: the
// Cherry-pick/Revert dialog draft with the HEAD and branch it was opened
// against, the Abort confirmation's captured operation, and the repository
// generation they belong to.
type commitReplayUIState struct {
	repoGen uint64

	replayOpen           bool
	replayKind           string
	replayExpectedHead   string
	replayExpectedBranch string
	replayTarget         git.Commit
	replayMany           []git.Commit
	replayCommitIt       bool
	replayRecordOrigin   bool
	replayMainline       int

	abortOpen   bool
	abortTarget ops.OperationIdentity
}

// commitReplayUI returns the app's commit-replay state, creating it on first
// use and discarding every open dialog draft when the repository generation
// moved past it: a switch or close makes the captured target, HEAD, branch
// and operation meaningless, so nothing of the previous repository carries
// over.
func commitReplayUI(a *app) *commitReplayUIState {
	st := featureState(a, func() *commitReplayUIState { return &commitReplayUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		st.clearReplayDraft()
		st.clearAbort()
	}
	return st
}

// clearReplayDraft closes the Cherry-pick/Revert dialog and drops every value
// captured for it, so a reopened dialog starts from the repository as it is
// then.
func (st *commitReplayUIState) clearReplayDraft() {
	st.replayOpen = false
	st.replayKind = ""
	st.replayExpectedHead = ""
	st.replayExpectedBranch = ""
	st.replayTarget = git.Commit{}
	st.replayMany = nil
	st.replayCommitIt = false
	st.replayRecordOrigin = false
	st.replayMainline = 0
}

// clearAbort closes the Abort confirmation and drops the captured operation,
// so a reopened confirmation captures the operation fresh.
func (st *commitReplayUIState) clearAbort() {
	st.abortOpen = false
	st.abortTarget = ops.OperationIdentity{}
}

// commitReplayMenuItems adds the Cherry-pick and Revert items to the commit
// context menu. Neither may run while a write is busy or an operation is in
// progress, because a replay on top of one would corrupt it; cherry-picking
// HEAD onto itself can never apply, so that one item additionally disables
// on the current commit.
func (a *app) commitReplayMenuItems(m *ui.Menu, cm git.Commit) {
	snap := a.session.Snapshot()
	busyOrState := a.session.Busy() || snap.Status.State != ""
	if m.Item("Cherry-pick Commit…").Disabled(busyOrState || cm.Hash == snap.Status.Head).Chosen() {
		a.openReplayModal(cm, "cherry-pick")
	}
	if m.Item("Revert Commit…").Disabled(busyOrState).Chosen() {
		a.openReplayModal(cm, "revert")
	}
}

// openReplayModal opens the Cherry-pick or Revert dialog for the commit cm.
// Everything the dialog or its worker needs later is captured now, on the UI
// thread: the commit itself with its parents cloned, and the HEAD hash and
// branch the replay must still find when it runs — the background guard
// refuses the write when either has moved since.
func (a *app) openReplayModal(cm git.Commit, kind string) {
	st := commitReplayUI(a)
	snap := a.session.Snapshot()
	cm.Parents = slices.Clone(cm.Parents)
	st.replayOpen = true
	st.replayKind = kind
	st.replayExpectedHead = snap.Status.Head
	st.replayExpectedBranch = snap.Status.Branch
	st.replayTarget = cm
	st.replayMany = nil
	st.replayCommitIt = true
	st.replayRecordOrigin = false
	st.replayMainline = 1
}

// openReplayManyModal captures the multi-commit selection for the Cherry-pick
// or Revert dialog in the execution order the caller computed: oldest first
// for a cherry-pick, newest first for a revert. Everything is captured now,
// on the UI thread — the commits cloned out of the snapshot rows, the HEAD
// hash and the branch the replay must still find when it runs — because the
// background guard refuses the write when the repository moved since.
func (a *app) openReplayManyModal(hashes []string, kind string) {
	st := commitReplayUI(a)
	snap := a.session.Snapshot()
	byHash := make(map[string]git.Commit, len(snap.Commits))
	for _, cm := range snap.Commits {
		byHash[cm.Hash] = cm
	}
	many := make([]git.Commit, 0, len(hashes))
	for _, h := range hashes {
		cm, ok := byHash[h]
		if !ok {
			return
		}
		cm.Parents = slices.Clone(cm.Parents)
		many = append(many, cm)
	}
	st.replayOpen = true
	st.replayKind = kind
	st.replayExpectedHead = snap.Status.Head
	st.replayExpectedBranch = snap.Status.Branch
	st.replayTarget = git.Commit{}
	st.replayMany = many
	st.replayCommitIt = true
	st.replayRecordOrigin = false
	st.replayMainline = 1
}

// commitReplayModals mounts the modals of the commit replay actions: the
// Cherry-pick/Revert dialog and the Abort confirmation. It renders on the
// History page through commitActionModals and on the Local Changes page, and
// since only one page is on screen per frame the two mounts never both build
// a modal.
func (a *app) commitReplayModals(c *ui.Context) {
	a.replayModal(c)
	a.abortOperationModal(c)
}

// replayModal is the Cherry-pick/Revert dialog: it applies one commit onto
// the current branch — or its reverse — with the options Git offers for both.
// The Mainline parent group only appears for a merge commit, because -m is
// meaningless otherwise; the -x checkbox only appears for a cherry-pick,
// because revert ignores it.
func (a *app) replayModal(c *ui.Context) {
	p := a.pal
	st := commitReplayUI(a)
	if !st.replayOpen {
		return
	}
	many := len(st.replayMany) > 0
	title := "Cherry-pick Commit"
	confirm := "Confirm Cherry-pick"
	if st.replayKind == "revert" {
		title = "Revert Commit"
		confirm = "Confirm Revert"
	}
	if many {
		title = fmt.Sprintf("Cherry-pick %d Commits", len(st.replayMany))
		if st.replayKind == "revert" {
			title = fmt.Sprintf("Revert %d Commits", len(st.replayMany))
		}
	}

	_, cancelled, confirmed := dialogFrame(c, p, "commit-replay-modal", &st.replayOpen, title, 460, func() {
		if many {
			// The commits list in the execution order the capture fixed:
			// oldest first for a cherry-pick, newest first for a revert. A
			// long selection caps the list in a scroll view instead of
			// growing the dialog off the window. There is no mainline
			// parent group: the menu never offers a merge commit here.
			ui.Field(c, "Commits:", func() {
				ui.Scroll(c.Key("replay-commit-list")).FillWidth().MaxHeight(160).Shrink(0).Children(func() {
					ui.Column(c).Gap(4).FillWidth().Children(func() {
						for _, cm := range st.replayMany {
							ui.Row(c.Key("replay-row-" + cm.Hash)).Gap(6).FillWidth().AlignItems(ui.Center).Children(func() {
								ui.Text(c, cm.Short()).Font("monospace").FontSize(12).TextColor(p.muted).SingleLine().Shrink(0)
								ui.Text(c, cm.Subject).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
							})
						}
					})
				})
			})
		} else {
			ui.Field(c, "Commit:", func() {
				ui.Text(c, st.replayTarget.Short()+" "+st.replayTarget.Subject).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…")
			})
			if len(st.replayTarget.Parents) > 1 {
				ui.Field(c, "Mainline parent:", func() {
					ui.RadioGroup(c, func() {
						for i := range st.replayTarget.Parents {
							n := i + 1
							ui.Radio(c, &st.replayMainline, n, fmt.Sprintf("Parent %d", n))
						}
					}).Label("Mainline parent")
				})
			}
		}
		ui.Checkbox(c.Key("replay-commit-it"), &st.replayCommitIt, "Commit the changes")
		if st.replayKind == "cherry-pick" {
			ui.Checkbox(c.Key("replay-record-origin"), &st.replayRecordOrigin, "Append origin commit SHA (-x)")
		}
	},
		dialogAction{key: "replay-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "replay-confirm", text: confirm, label: confirm, disabled: a.session.Busy(), autoFocus: true})
	if cancelled {
		a.closeReplayModal()
	}
	if confirmed {
		a.submitReplay()
	}
	if !st.replayOpen {
		a.closeReplayModal()
	}
}

// closeReplayModal closes the Cherry-pick/Revert dialog and clears its draft.
// Canceling, dismissing and submitting all end here so no captured target or
// option survives the dialog.
func (a *app) closeReplayModal() {
	st := commitReplayUI(a)
	st.clearReplayDraft()
}

// submitReplay runs the replay the dialog describes through the session's
// write path. The background worker re-validates everything the dialog
// assumed — the HEAD, the branch, the absence of an operation in progress,
// a clean index and working tree, and the target commit itself — because any
// of it can change between the click and the write.
func (a *app) submitReplay() {
	st := commitReplayUI(a)
	if a.session.Busy() {
		return
	}
	kind := st.replayKind
	opts := git.ReplayOptions{NoCommit: !st.replayCommitIt}
	if kind == "cherry-pick" {
		opts.RecordOrigin = st.replayRecordOrigin
	}
	if len(st.replayTarget.Parents) > 1 {
		opts.Mainline = st.replayMainline
	}
	target := st.replayTarget.Hash
	var many []string
	for _, cm := range st.replayMany {
		many = append(many, cm.Hash)
	}
	expectedHead := st.replayExpectedHead
	expectedBranch := st.replayExpectedBranch
	a.closeReplayModal()
	label := "Cherry-picking"
	if kind == "revert" {
		label = "Reverting"
	}
	a.session.Do(label, func(repo *git.Repo) error {
		if len(many) > 0 {
			return ops.ReplayManyWithGuard(repo, kind, expectedHead, expectedBranch, many, opts)
		}
		return ops.ReplayWithGuard(repo, kind, expectedHead, expectedBranch, target, opts)
	})
}

// operationBannerColors are the wash and edge of the operation banner: a
// translucent amber that reads as a warning without shouting, tuned per
// theme polarity so the border stays visible over the wash.
func operationBannerColors(p palette) (bg, edge ui.Color) {
	amber := ui.Hex("#f59e0b")
	if p.dark {
		return amber.Alpha(0.16), amber.Alpha(0.55)
	}
	return amber.Alpha(0.12), amber.Alpha(0.5)
}

// commitOperationBanner renders the operation-in-progress banner at the top
// of the History and Local Changes pages while a cherry-pick, revert, merge,
// rebase or mailbox patch application is in progress, with the recovery
// actions Git offers for it. A merge shows only Continue and Abort, because
// git merge has nothing to skip. Continue stays disabled while conflicts are
// unresolved, because Git would refuse it the same way. With no operation in
// progress the banner builds nothing at all, so the idle pages keep exactly
// the pixels they had.
func (a *app) commitOperationBanner(c *ui.Context, p palette) {
	if a.commitBisectBanner(c, p) {
		return
	}
	st := a.session.Snapshot().Status
	show := st.State == "cherry-pick" || st.State == "revert" ||
		((st.State == "merge" || st.State == "rebase" || st.State == "am") && st.Operation != "")
	if !show {
		return
	}
	kind := "Cherry-pick"
	conflictHint := " Resolve conflicts and stage the files to continue, or abort."
	resumeHint := ""
	switch st.State {
	case "revert":
		kind = "Revert"
	case "merge":
		kind = "Merge"
		resumeHint = " All conflicts resolved; continue to commit the merge, or abort."
	case "rebase":
		kind = "Rebase"
		conflictHint = " Resolve conflicts and stage the files to continue, or skip/abort."
		resumeHint = " Continue, skip, or abort the rebase."
	case "am":
		kind = "Patch apply"
		conflictHint = " Resolve conflicts and stage the files to continue, or skip/abort."
		resumeHint = " Continue, skip, or abort applying the patches."
	}
	msg := kind + " in progress."
	conflicted := st.Conflicted()
	if conflicted {
		msg += conflictHint
	} else {
		msg += resumeHint
	}
	bg, edge := operationBannerColors(p)
	busy := a.session.Busy()
	// The outer box carries the page inset as padding: a margin on a
	// full-width row shifts it without shrinking it, pushing its right edge
	// and the Abort button past the window.
	ui.Box(c.Key("operation-banner-wrap")).FillWidth().Padding(0, 24, 8, 24).Children(func() {
		ui.Row(c.Key("operation-banner")).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).Radius(6).
			Background(bg).Border(1, edge).
			Role(ui.RoleStatus).Label("Operation in progress").Children(func() {
			ui.Text(c, msg).FontSize(12).TextColor(p.text).Grow(1).Shrink(1).MinWidth(0)
			if ui.Button(c.Key("operation-continue"), "Continue").Label("Continue Operation").Disabled(busy || conflicted).Clicked() {
				a.recoverOperation("continue")
			}
			if st.State != "merge" {
				if ui.Button(c.Key("operation-skip"), "Skip").Label("Skip Commit").Disabled(busy).Clicked() {
					a.recoverOperation("skip")
				}
			}
			if ui.Button(c.Key("operation-abort"), "Abort").Label("Abort Operation").Disabled(busy).Clicked() {
				a.askAbortOperation()
			}
		})
	})
}

// recoverOperation starts a Continue or Skip of the operation the snapshot
// is showing. The identity is captured here, on the UI thread, from what the
// user actually sees; the worker re-reads the repository and refuses to act
// when the operation changed underneath.
func (a *app) recoverOperation(action string) {
	if a.session.Busy() {
		return
	}
	captured := captureOperationIdentity(a.session.Snapshot().Status)
	if !captured.Valid() {
		return
	}
	label := "Continuing"
	if action == "skip" {
		label = "Skipping"
	}
	a.session.Do(label, func(repo *git.Repo) error {
		return ops.RecoverOperationWithGuard(repo, action, captured)
	})
}

// askAbortOperation opens the Abort confirmation for the operation the
// snapshot is showing, capturing its identity now so the confirmation and
// the worker both act on what the user saw when they clicked.
func (a *app) askAbortOperation() {
	if a.session.Busy() {
		return
	}
	captured := captureOperationIdentity(a.session.Snapshot().Status)
	if !captured.Valid() {
		return
	}
	st := commitReplayUI(a)
	st.abortOpen = true
	st.abortTarget = captured
}

// abortOperationModal is the Abort confirmation: discarding the uncommitted
// changes of a cherry-pick, revert, merge, rebase or patch application is
// destructive, so it asks once more before the worker may run. Confirming
// stays disabled while a repository write is running, because a busy session
// would refuse the write anyway.
func (a *app) abortOperationModal(c *ui.Context) {
	p := a.pal
	st := commitReplayUI(a)
	if !st.abortOpen {
		return
	}
	title := "Abort cherry-pick?"
	description := "All uncommitted changes from this operation will be discarded."
	switch st.abortTarget.State {
	case "revert":
		title = "Abort revert?"
	case "merge":
		title = "Abort merge?"
		description = "All uncommitted changes from this merge will be discarded."
	case "rebase":
		title = "Abort rebase?"
		description = "Undo the rebase and restore the original branch."
	case "am":
		title = "Abort patch apply?"
		description = "Undo the patch application and restore the original branch."
	}
	_, cancelled, confirmed := dialogFrame(c, p, "abort-operation-modal", &st.abortOpen, title, 430, func() {
		ui.Text(c, description).FontSize(13).TextColor(p.muted).MaxWidth(390)
	},
		dialogAction{key: "abort-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "abort-confirm", text: "Confirm Abort", label: "Confirm Abort", disabled: a.session.Busy(), destructive: true})
	if cancelled {
		a.closeAbortModal()
	}
	if confirmed {
		a.submitAbortOperation()
	}
	if !st.abortOpen {
		a.closeAbortModal()
	}
}

// closeAbortModal closes the Abort confirmation and drops the captured
// operation, so no stale identity survives the dialog.
func (a *app) closeAbortModal() {
	st := commitReplayUI(a)
	st.clearAbort()
}

// submitAbortOperation starts the Abort the confirmation captured. The
// worker re-reads the repository and refuses when the operation changed
// since the user opened the confirmation.
func (a *app) submitAbortOperation() {
	st := commitReplayUI(a)
	if a.session.Busy() {
		return
	}
	captured := st.abortTarget
	a.closeAbortModal()
	if !captured.Valid() {
		return
	}
	a.session.Do("Aborting", func(repo *git.Repo) error {
		return ops.RecoverOperationWithGuard(repo, "abort", captured)
	})
}
