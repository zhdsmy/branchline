package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/repository"
)

// pushDialogUIState is the Push dialog draft inside the app's sync state:
// the fields the user edits, the branch list, remote list, current branch and
// HEAD hash captured from the snapshot when the dialog opened, and the
// repository generation they belong to. It lives in the sync state the
// generation check already resets on a repository switch or close, so
// nothing captured for one repository carries over to the next.
type pushDialogUIState struct {
	repoGen uint64

	open        bool
	branch      string
	branches    []git.Branch
	remote      string
	remotes     []string
	dest        string
	destEdited  bool
	setUpstream bool
	force       bool
	forceAgree  bool
	tags        bool

	expectHeadBranch string
	expectHead       string
}

// pushDialogUI returns the app's Push dialog state inside its sync state,
// discarding every open draft when the repository generation moved past it:
// a switch or close makes the captured branches, remotes and HEAD
// meaningless, so the dialog of the previous repository never carries over.
// It runs on the UI thread.
func pushDialogUI(a *app) *pushDialogUIState {
	st := &syncStateFor(a).pushDlg
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		st.clearPushDraft()
	}
	return st
}

// clearPushDraft closes the dialog and drops every value captured for it, so
// a reopened dialog starts from the repository as it is then.
func (st *pushDialogUIState) clearPushDraft() {
	st.open = false
	st.branch = ""
	st.branches = nil
	st.remote = ""
	st.remotes = nil
	st.dest = ""
	st.destEdited = false
	st.setUpstream = false
	st.force = false
	st.forceAgree = false
	st.tags = false
	st.expectHeadBranch = ""
	st.expectHead = ""
}

// pushDialogBranch is the captured local branch the dialog's choice names,
// nil when the branch list no longer holds it — impossible while the dialog
// constrains the choice to its own options.
func pushDialogBranch(st *pushDialogUIState) *git.Branch {
	for i := range st.branches {
		if st.branches[i].Name == st.branch {
			return &st.branches[i]
		}
	}
	return nil
}

// liveUpstreamOf splits the branch's upstream into its remote and the branch
// name there when the upstream exists, is not gone, and its remote is still
// configured; the third value is false in every other case, including an
// upstream whose remote was deleted since the tracking was set up.
func liveUpstreamOf(b git.Branch, remotes []string) (remote, remoteBranch string, ok bool) {
	if b.Upstream == "" || b.Gone {
		return "", "", false
	}
	return splitBranchUpstream(b.Upstream, remotes)
}

// pushDialogDefaults derives the dialog's initial fields for one local
// branch: the remote and remote branch name of a live upstream, or the
// repository's default remote and the branch's own name when there is none.
// Upstream tracking is offered exactly when the branch has no live upstream
// yet; force and tags are never offered by default.
func pushDialogDefaults(b git.Branch, remotes []string) (remote, dest string, setUpstream bool) {
	if upRemote, upBranch, ok := liveUpstreamOf(b, remotes); ok {
		return upRemote, upBranch, false
	}
	return defaultRemoteOf(git.Refs{Remotes: remotes}), b.Name, true
}

// capturePushDialog opens the Push dialog filled from the snapshot: the
// branch list with hashes and upstreams, the remote list, the preselected
// branch, remote, remote branch name and tracking choice, and the current
// branch name and HEAD hash the push must still find when it runs — the
// background guard refuses the write when any of them has moved since.
// Everything is captured here, on the UI thread, in the one copy the toolbar
// and the sidebar share, so neither entry point carries its own version of
// what the dialog starts from.
func capturePushDialog(a *app, snap repository.Snapshot, branch, remote, dest string, setUpstream bool) {
	dlg := pushDialogUI(a)
	dlg.clearPushDraft()
	dlg.open = true
	dlg.branch = branch
	dlg.branches = slices.Clone(snap.Refs.Branches)
	dlg.remotes = slices.Clone(snap.Refs.Remotes)
	dlg.remote = remote
	dlg.dest = dest
	dlg.setUpstream = setUpstream
	dlg.expectHeadBranch = snap.Status.Branch
	dlg.expectHead = snap.Status.Head
}

// openPushDialog opens the toolbar Push dialog. Every validation mirrors the
// quick push: with no usable snapshot the real state is probed by the sync
// worker instead of opening an empty dialog, and an unborn branch, a
// detached HEAD, or a remoteless repository is a pre-flight error in the
// dismissible toolbar strip rather than a dialog.
func (a *app) openPushDialog() {
	if a.session.Busy() || !a.session.HasRepo() {
		return
	}
	if !a.session.Loaded() || a.session.LoadErr() != nil {
		// The snapshot never loaded — an SSH repository whose encrypted key
		// had no askpass yet, or a repository that broke after opening: the
		// quick push probes the real state through the askpass channel and
		// reports what it finds in the toolbar.
		a.syncPush()
		return
	}
	snap := a.session.Snapshot()
	headKind, ok := snapshotHeadKind(snap.Refs, snap.Status)
	if !ok {
		// A checkout landing between the snapshot's two reads tore it: the
		// quick push re-reads refs and the HEAD state live instead of
		// trusting a torn classification.
		a.syncPush()
		return
	}
	st := syncStateFor(a)
	st.syncErr = ""
	a.session.ClearActionErr()
	if _, err := resolvePushTarget(snap.Refs, headKind); err != nil {
		st.syncErr = err.Error()
		return
	}
	if len(snap.Refs.Remotes) == 0 {
		st.syncErr = errMsgPushNoRemote
		return
	}
	cur := ops.CurrentBranchOf(snap.Refs)
	if cur == nil {
		st.syncErr = errMsgPushNoBranch
		return
	}
	remote, dest, setUpstream := pushDialogDefaults(*cur, snap.Refs.Remotes)
	capturePushDialog(a, snap, cur.Name, remote, dest, setUpstream)
}

// openSidebarPushDialog opens the same Push dialog from a sidebar branch
// row's Push to menu item, preselected for the menu item rather than for the
// current branch: the row's branch, the remote the item names, and the
// remote branch name and tracking choice the item means. Because pushing
// another branch never touches HEAD, a detached or unborn HEAD is no
// pre-flight error here as it is in the toolbar: it is captured as the state
// the worker guards, exactly like a born one. With no usable snapshot the
// row and its menu cannot have been rendered, so the call is inert rather
// than a fallback to the quick push — that one pushes the current branch,
// not the row's.
func (a *app) openSidebarPushDialog(snap repository.Snapshot, br git.Branch, remote, remoteBranch string, setUpstream bool) {
	if a.session.Busy() || !a.session.HasRepo() {
		return
	}
	if !a.session.Loaded() || a.session.LoadErr() != nil {
		return
	}
	if ops.FindLocalBranch(snap.Refs, br.Name) == nil {
		return
	}
	st := syncStateFor(a)
	st.syncErr = ""
	a.session.ClearActionErr()
	capturePushDialog(a, snap, br.Name, remote, remoteBranch, setUpstream)
}

// closePushDialog closes the Push dialog and clears its draft. Canceling,
// dismissing, submitting and switching repositories all end here so no
// captured branch, remote or HEAD survives the dialog.
func (a *app) closePushDialog() {
	pushDialogUI(a).clearPushDraft()
}

// normalizePushDest reduces a typed remote branch name to the branch it
// means: surrounding whitespace is never part of it, and the refs/heads/
// prefix of a full ref is the spelling, not the name.
func normalizePushDest(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "refs/heads/")
}

// pushDestProblem says why the normalized remote branch name cannot be
// pushed to, empty when it can. It shares the character rules of the branch
// dialogs.
func pushDestProblem(raw string) string {
	if normalizePushDest(raw) == "" {
		return "Enter a remote branch name"
	}
	return ops.ValidateBranchName(normalizePushDest(raw))
}

// pushDialogCanSubmit reports whether the dialog's confirm button can run: a
// valid remote branch name, no repository write running, and for a force
// push the explicit overwrite agreement.
func pushDialogCanSubmit(st *pushDialogUIState, busy bool) bool {
	if busy || pushDestProblem(st.dest) != "" {
		return false
	}
	if st.force && !st.forceAgree {
		return false
	}
	return true
}

// pushDialog is the modal of the toolbar Push: the local branch to push, the
// remote and the branch name there, upstream tracking, and the two options.
// A ticked force push unfolds its warning and the explicit agreement the
// confirm button is gated on; the button itself switches between Push and
// Force Push with the choice, and the force spelling is the frame's
// destructive one — red, with Enter never confirming it, in the destination
// input included.
func (a *app) pushDialog(c *ui.Context) {
	p := a.pal
	st := pushDialogUI(a)
	if !st.open {
		return
	}
	branchNames := make([]string, len(st.branches))
	for i, b := range st.branches {
		branchNames[i] = b.Name
	}
	canSubmit := pushDialogCanSubmit(st, a.session.Busy())
	primary := dialogAction{key: "push-dialog-confirm", text: "Push", label: "Confirm Push", disabled: !canSubmit, destructive: st.force}
	if st.force {
		primary.text = "Force Push"
		primary.label = "Confirm Force Push"
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "push-dialog", &st.open, "Push", 460, func() {
		ui.Field(c, "Branch:", func() {
			if ui.Select(c, &st.branch, branchNames).FillWidth().Label("Push Local Branch").Changed() {
				// A different branch starts from its own upstream state:
				// the remote, the destination and the tracking default are
				// recomputed, the typed destination is forgotten, and no
				// force push of the previous branch can follow the choice.
				if b := pushDialogBranch(st); b != nil {
					st.remote, st.dest, st.setUpstream = pushDialogDefaults(*b, st.remotes)
				}
				st.destEdited = false
				st.force = false
				st.forceAgree = false
			}
		})
		ui.Field(c, "Remote:", func() {
			if ui.Select(c, &st.remote, st.remotes).FillWidth().Label("Push Remote").Changed() {
				// A destination the user typed stays; a default one follows
				// the new remote: the upstream's branch name when this is
				// the upstream's remote, the branch's own name otherwise.
				if !st.destEdited {
					if b := pushDialogBranch(st); b != nil {
						if upRemote, upBranch, ok := liveUpstreamOf(*b, st.remotes); ok && upRemote == st.remote {
							st.dest = upBranch
						} else {
							st.dest = b.Name
						}
					}
				}
				st.forceAgree = false
			}
		})
		ui.Field(c, "Remote branch:", func() {
			in := ui.TextInput(c.Key("push-dialog-dest"), &st.dest).FillWidth().Label("Push Remote Branch")
			if in.Changed() {
				st.destEdited = true
				st.forceAgree = false
			}
			// Enter in the input submits the plain push, as it always did —
			// the input takes the key before every shortcut, so the frame's
			// Enter never double-submits. A ticked force push is destructive,
			// so no Enter anywhere confirms it, here included.
			if in.Submitted() && !st.force && pushDialogCanSubmit(st, a.session.Busy()) {
				a.submitPushDialog()
			}
		})
		if problem := pushDestProblem(st.dest); problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger)
		}
		ui.Checkbox(c.Key("push-dialog-upstream"), &st.setUpstream, "Set upstream tracking").Label("Set upstream tracking").Tooltip("--set-upstream")
		if ui.Checkbox(c.Key("push-dialog-force"), &st.force, "Force push (with lease)").Label("Force push (with lease)").Tooltip("--force-with-lease").Changed() {
			// The agreement never survives the box flipping in either
			// direction: unticking retires it, and ticking again starts
			// from disagreement.
			st.forceAgree = false
		}
		if st.force {
			target := st.remote + "/" + strings.TrimSpace(st.dest)
			ui.Text(c, "Force pushing may overwrite commits on "+target+" for everyone.").FontSize(12).TextColor(p.danger).Wrap()
			ui.Text(c, "--force-with-lease protects you: if the remote branch was updated since your last fetch, the push is rejected instead of overwriting it.").FontSize(12).TextColor(p.muted).Wrap()
			ui.Checkbox(c.Key("push-dialog-agree"), &st.forceAgree, "I understand, force push with lease").Label("Confirm force push with lease")
		}
		ui.Checkbox(c.Key("push-dialog-tags"), &st.tags, "Push all tags").Label("Push all tags").Tooltip("--tags")
	},
		dialogAction{key: "push-dialog-cancel", text: "Cancel", label: "Cancel"},
		primary)
	if cancelled {
		a.closePushDialog()
	}
	if confirmed {
		a.submitPushDialog()
	}
	if dismissed {
		a.closePushDialog()
	}
}

// submitPushDialog captures every field and expectation on the UI thread,
// closes the dialog first — an askpass modal of the push must never stack on
// it — and pushes through the session's sync lifecycle: the askpass-enabled
// repository copy, the worker counting, and the up-to-date note surfacing as
// a toast instead of an error.
func (a *app) submitPushDialog() {
	st := pushDialogUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	req := ops.PushDialogRequest{
		Branch:             st.branch,
		Dest:               normalizePushDest(st.dest),
		Remote:             st.remote,
		SetUpstream:        st.setUpstream,
		Force:              st.force,
		Tags:               st.tags,
		ExpectedHeadBranch: st.expectHeadBranch,
		ExpectedHead:       st.expectHead,
	}
	if b := pushDialogBranch(st); b != nil {
		req.ExpectedBranchHash = b.Hash
	}
	a.closePushDialog()
	if req.Branch == "" || req.Remote == "" || req.Dest == "" {
		return
	}
	syncSt := syncStateFor(a)
	repo, gen := a.syncRepo()
	if repo == nil {
		return
	}
	syncSt.syncErr = ""
	a.session.ClearActionErr()
	syncSt.syncWorkerStarted()
	if !a.session.DoThen("Pushing", func(taskRepo *git.Repo) error {
		defer syncSt.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		note, err := ops.PushDialogWithGuard(repo, req)
		return activity.Noted(note, err)
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		if note := activity.Note(err); note != "" {
			a.session.ClearActionErr()
			a.toast = note
		}
	}) {
		syncSt.syncWorkerDone()
	}
}
