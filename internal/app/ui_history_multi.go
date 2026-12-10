package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// multiRebaseUIState is the per-app state of the multi-commit rewrite
// dialogs: the action the menu opened, the HEAD and branch and the chosen
// commits captured by value at open time, the subjects shown in the commit
// list, the asynchronous message read behind the squash editor, and the
// repository generation they belong to.
type multiRebaseUIState struct {
	repoGen uint64

	open           bool
	action         string
	expectedHead   string
	expectedBranch string
	hashes         []string
	subjects       map[string]string

	loading       bool
	readErr       error
	message       string
	submitClicked bool
}

// multiRebaseUI returns the app's multi-commit rewrite state, creating it on
// first use and discarding every open dialog draft when the repository
// generation moved past it: a switch or close makes the captured commits,
// HEAD, branch and message meaningless, so nothing of the previous
// repository carries over. The message read of the closing dialog is
// canceled with it, so its late result can never land in the next
// repository's dialog.
func multiRebaseUI(a *app) *multiRebaseUIState {
	st := featureState(a, func() *multiRebaseUIState { return &multiRebaseUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		if st.open || st.loading {
			a.session.CancelRead("multi-rebase-read")
		}
		st.clearMultiRebaseDraft()
	}
	return st
}

// clearMultiRebaseDraft closes the dialog and drops every value captured for
// it, so a reopened dialog starts from the repository as it is then.
func (st *multiRebaseUIState) clearMultiRebaseDraft() {
	st.open = false
	st.action = ""
	st.expectedHead = ""
	st.expectedBranch = ""
	st.hashes = nil
	st.subjects = nil
	st.loading = false
	st.readErr = nil
	st.message = ""
	st.submitClicked = false
}

// openMultiRebaseModal opens the multi-commit rewrite dialog of action for
// the chosen commits. Everything the dialog or its worker needs later is
// captured now, on the UI thread: the action, the HEAD and branch the rebase
// must still find when it runs, the commit hashes ordered oldest first and
// their subjects — the background guard refuses the write when the repository
// moved since. The squash action starts its full-message read here so the
// text is on its way before the dialog first renders.
func (a *app) openMultiRebaseModal(action string, hashes []string) {
	st := multiRebaseUI(a)
	snap := a.session.Snapshot()
	st.open = true
	st.action = action
	st.expectedHead = snap.Status.Head
	st.expectedBranch = snap.Status.Branch
	st.hashes = slices.Clone(hashes)
	st.subjects = map[string]string{}
	for _, cm := range snap.Commits {
		for _, h := range st.hashes {
			if cm.Hash == h {
				st.subjects[h] = cm.Subject
			}
		}
	}
	st.loading = false
	st.readErr = nil
	st.message = ""
	st.submitClicked = false
	if action == "squash" {
		a.startMultiRebaseMessageRead(st)
	}
}

// startMultiRebaseMessageRead reads the commit messages the squash editor
// pre-fills in one background read: every chosen commit's complete multi-line
// message joined oldest first, each trimmed of surrounding whitespace and
// separated from the next by a blank line — never the one-line subjects,
// which would silently drop the bodies. The result lands only when the dialog
// still waits for the messages of exactly those commits: a switched
// repository invalidates the generation in between, and a reopened dialog's
// different selection rejects a stale callback of the same generation.
func (a *app) startMultiRebaseMessageRead(st *multiRebaseUIState) {
	hashes := slices.Clone(st.hashes)
	st.loading = true
	st.readErr = nil
	session.Read(a.session, "multi-rebase-read", func(repo *git.Repo) (string, error) {
		parts := make([]string, 0, len(hashes))
		for _, h := range hashes {
			message, err := repo.Message(h)
			if err != nil {
				return "", err
			}
			parts = append(parts, strings.TrimSpace(message))
		}
		return strings.Join(parts, "\n\n"), nil
	}, func(message string, err error) {
		if !st.open || st.action != "squash" || !slices.Equal(st.hashes, hashes) {
			return
		}
		st.loading = false
		if err != nil {
			st.readErr = err
			return
		}
		st.readErr = nil
		st.message = message
	})
}

// multiRebaseMenuItems opens the commit context menu with the multi-commit
// rewrites when the right-clicked row belongs to a selection of two or more:
// Squash and Drop with the count in their labels, then a separator, ahead of
// the single-commit items. Every feasibility answer comes from the snapshot
// alone — the menu cannot wait on Git — and an offer the snapshot cannot
// support is disabled without explanation, because the guarded write checks
// again with reasons. A single row chosen, or a right-click outside the
// selection, adds nothing at all: the menu is exactly the single-commit one.
func (a *app) multiRebaseMenuItems(m *ui.Menu, cm git.Commit) {
	hv := &a.historyView
	if hv.selection.Len() < 2 || !hv.selection.Has(cm.Hash) {
		return
	}
	snap := a.session.Snapshot()
	selected := make([]string, 0, hv.selection.Len())
	for k := range hv.selection.All() {
		selected = append(selected, k)
	}
	n := hv.selection.Len()
	feasible := multiRebaseFeasible(snap.Commits, snap.Status.Head, snap.Status.Branch, snap.Status.State, a.session.Busy(), selected)
	if m.Item(fmt.Sprintf("Squash %d Commits…", n)).Disabled(!feasible.squash).Chosen() {
		a.openMultiRebaseModal("squash", feasible.hashes)
	}
	if m.Item(fmt.Sprintf("Drop %d Commits…", n)).Disabled(!feasible.drop).Chosen() {
		a.openMultiRebaseModal("drop", feasible.hashes)
	}
	replay := multiReplayFeasible(snap.Commits, snap.Status.Head, snap.Status.State, a.session.Busy(), selected)
	if m.Item(fmt.Sprintf("Cherry-pick %d Commits…", n)).Disabled(!replay.pick).Chosen() {
		a.openReplayManyModal(replay.pickOrder, "cherry-pick")
	}
	if m.Item(fmt.Sprintf("Revert %d Commits…", n)).Disabled(!replay.revert).Chosen() {
		a.openReplayManyModal(replay.revertOrder, "revert")
	}
	m.Separator()
}

// multiRebaseModals mounts the dialogs of the multi-commit rewrites: the
// squash editor or the drop confirmation, one at a time.
func (a *app) multiRebaseModals(c *ui.Context) {
	a.multiRebaseSquashModal(c)
	a.multiRebaseDropModal(c)
}

// multiRebaseSquashModal is the message editor of Squash N Commits: the
// commits listed oldest first, the fold target and backup ref spelled out,
// and the multi-line message pre-filled from the commits themselves. While
// the full messages are still being read the editor shows a loading line and
// a failed read shows the error — either way the confirmation stays disabled,
// because a rewrite must never start from a message the user did not see —
// and a blank message disables it too, because Git would refuse it the same
// way. The editor takes the focus the frame it appears, Enter inside the
// text is its line break, and Cmd+Enter is the keyboard confirmation, exactly
// as the single-commit squash editor does it.
func (a *app) multiRebaseSquashModal(c *ui.Context) {
	p := a.pal
	st := multiRebaseUI(a)
	if !st.open || st.action != "squash" {
		return
	}
	n := len(st.hashes)
	blank := strings.TrimSpace(st.message) == ""
	confirmDisabled := a.session.Busy() || st.loading || st.readErr != nil || blank

	cmdConfirmed := false
	_, cancelled, confirmed := dialogFrame(c, p, "multi-rebase-squash-modal", &st.open, fmt.Sprintf("Squash %d Commits", n), 480, func() {
		// Cmd+Enter confirms from anywhere in the dialog — the message editor
		// takes plain Enter as a line break but leaves a modified one to the
		// shortcuts. As the frame's own Enter shortcut, the registration is
		// unconditional and the gate decides here.
		if c.Shortcut(ui.Cmd, ui.KeyEnter) && !confirmDisabled {
			cmdConfirmed = true
		}
		ui.Scroll(c.Key("multi-rebase-commit-list")).FillWidth().MaxHeight(160).Shrink(0).Children(func() {
			ui.Column(c).Gap(4).FillWidth().Children(func() {
				for _, h := range st.hashes {
					ui.Row(c.Key("multi-rebase-row-" + h)).Gap(6).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, irShort(h)).Font("monospace").FontSize(12).TextColor(p.muted).SingleLine().Shrink(0)
						ui.Text(c, st.subjects[h]).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					})
				}
			})
		})
		foldTarget := irShort(st.hashes[0])
		ui.Text(c, "The commits are folded into "+foldTarget+". Later commits are replayed. The branch is backed up first to "+irBackupRefPreview(st.expectedBranch, st.expectedHead)+".").FontSize(12).TextColor(p.muted).MaxWidth(444)
		switch {
		case st.loading:
			ui.Text(c, "Loading messages…").FontSize(12.5).TextColor(p.muted)
		case st.readErr != nil:
			ui.Text(c, st.readErr.Error()).FontSize(12).TextColor(p.danger).MaxWidth(444)
		default:
			ui.TextArea(c.Key("multi-rebase-message"), &st.message).
				Label("Commit message").
				Height(110).
				FillWidth().
				AutoFocus()
		}
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(444)
		}
	},
		dialogAction{key: "multi-rebase-cancel", text: "Cancel", label: "Cancel", disabled: st.submitClicked && a.session.Busy()},
		dialogAction{key: "multi-rebase-confirm", text: "Squash", label: "Squash", disabled: confirmDisabled})
	if cancelled {
		a.closeMultiRebaseModal()
	}
	// The key and the click can never both land in one frame — the write the
	// first one starts disables the button — and either way the one
	// confirmation path runs once.
	if confirmed || cmdConfirmed {
		a.submitMultiRebase()
	}
	if !st.open {
		a.closeMultiRebaseModal()
	}
}

// multiRebaseDropModal is the confirmation of Drop N Commits: the commits
// listed oldest first and what the rewrite does, no message to edit. Drop
// discards the commits outright, so its confirmation is the destructive one
// — red, deaf to Enter, the focus on Cancel — and it stays disabled while a
// write runs, because a busy session would refuse the write anyway.
func (a *app) multiRebaseDropModal(c *ui.Context) {
	p := a.pal
	st := multiRebaseUI(a)
	if !st.open || st.action != "drop" {
		return
	}
	n := len(st.hashes)
	confirm := fmt.Sprintf("Drop %d Commits", n)

	_, cancelled, confirmed := dialogFrame(c, p, "multi-rebase-drop-modal", &st.open, confirm+"?", 430, func() {
		ui.Scroll(c.Key("multi-rebase-drop-list")).FillWidth().MaxHeight(160).Shrink(0).Children(func() {
			ui.Column(c).Gap(4).FillWidth().Children(func() {
				for _, h := range st.hashes {
					ui.Row(c.Key("multi-rebase-drop-row-" + h)).Gap(6).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, irShort(h)).Font("monospace").FontSize(12).TextColor(p.muted).SingleLine().Shrink(0)
						ui.Text(c, st.subjects[h]).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					})
				}
			})
		})
		ui.Text(c, "The commits are removed from the current branch. Later commits are replayed. The branch is backed up first to "+irBackupRefPreview(st.expectedBranch, st.expectedHead)+".").FontSize(12).TextColor(p.muted).MaxWidth(394)
		if err := a.session.ActionErr(); st.submitClicked && err != nil {
			ui.Text(c, err.Error()).FontSize(12).TextColor(p.danger).MaxWidth(394)
		}
	},
		dialogAction{key: "multi-rebase-drop-cancel", text: "Cancel", label: "Cancel", disabled: st.submitClicked && a.session.Busy()},
		dialogAction{key: "multi-rebase-drop-confirm", text: confirm, label: confirm, disabled: a.session.Busy(), destructive: true})
	if cancelled {
		a.closeMultiRebaseModal()
	}
	if confirmed {
		a.submitMultiRebase()
	}
	if !st.open {
		a.closeMultiRebaseModal()
	}
}

// closeMultiRebaseModal closes the multi-commit rewrite dialog, cancels its
// message read and clears the draft. Canceling, dismissing, switching the
// repository and finishing a rebase all end here so no captured commit or
// message survives the dialog, and a repository untouched by the write stays
// exactly as it was.
func (a *app) closeMultiRebaseModal() {
	st := multiRebaseUI(a)
	if st.open || st.loading {
		a.session.CancelRead("multi-rebase-read")
	}
	st.clearMultiRebaseDraft()
}

// submitMultiRebase starts the rewrite the dialog describes through the
// session's write path. The dialog stays open while the background worker
// re-validates everything it assumed and runs the rewrite: guard refusals and
// write or post-write status errors keep the dialog open with its draft so the
// user can see the error, whereas a completed rewrite or a conflict stop closes
// the dialog (the rebase banner takes over on a conflict stop) and toasts the
// outcome with the backup ref. The action, the hashes, HEAD, the branch and
// the message are captured here by value — the worker never reads mutable
// dialog state.
func (a *app) submitMultiRebase() {
	st := multiRebaseUI(a)
	if a.session.Busy() {
		return
	}
	if st.action == "squash" {
		if st.loading || st.readErr != nil || strings.TrimSpace(st.message) == "" {
			return
		}
	}
	st.submitClicked = true
	action := st.action
	expectedHead := st.expectedHead
	expectedBranch := st.expectedBranch
	hashes := slices.Clone(st.hashes)
	message := st.message
	var stopped bool
	a.session.DoThen("Rebasing", func(repo *git.Repo) error {
		var err error
		stopped, err = multiRebaseWithGuard(repo, action, expectedHead, expectedBranch, hashes, message)
		return err
	}, func(err error) {
		if err != nil {
			return
		}
		a.closeMultiRebaseModal()
		backup := irBackupRefPreview(expectedBranch, expectedHead)
		if stopped {
			a.toast = fmt.Sprintf("Stopped on a conflict; backup at %s", backup)
			return
		}
		verb := "Squashed"
		if action == "drop" {
			verb = "Dropped"
		}
		a.toast = fmt.Sprintf("%s %d commits; backup at %s", verb, len(hashes), backup)
	})
}

// multiRebaseWithGuard re-validates the repository against what the
// multi-commit rewrite dialog captured before it rewrites the branch: the
// captured values must be complete, the status must still be readable, no
// merge, rebase, cherry-pick or revert may be in progress, HEAD and the
// branch must still be exactly where the dialog saw them, and the index and
// working tree must carry no uncommitted tracked changes — the backend always
// autostashes, but these actions offer no such choice, so local work is the
// user's to commit or stash first. Then every chosen commit is resolved
// live: it must still exist and must not be a merge commit, because
// interactive rebase replays merges as their changes, which is not what a
// multi-commit rewrite means. The fresh plan of the range — the oldest
// chosen commit's first parent as onto, --root for a root — must contain
// every chosen commit still, adjacent for a squash, and a drop may never be
// the whole branch from its root, which git would leave as a rootless empty
// commit. Only then does the rewrite run, the backup ref written by the
// rebase itself: any check failing returns the error without touching the
// working tree, the index, HEAD or any branch — not even the backup —
// because the dialog's snapshot of the repository can be stale by the time
// the write starts, and replaying a rewrite the user never confirmed against
// would destroy commits. After the rewrite returns, a fresh status read tells
// whether the rebase finished (stopped=false) or stopped on a conflict
// (stopped=true), without turning a conflict stop into an error.
func multiRebaseWithGuard(repo *git.Repo, action, expectedHead, expectedBranch string, hashes []string, message string) (bool, error) {
	switch action {
	case "squash", "drop":
	default:
		return false, fmt.Errorf("unknown multi-commit rebase action %q", action)
	}
	if expectedHead == "" || expectedBranch == "" {
		return false, fmt.Errorf("cannot rebase: the repository is not on a branch")
	}
	if len(hashes) == 0 {
		return false, fmt.Errorf("cannot rebase: no commits selected")
	}
	if action == "squash" && strings.TrimSpace(message) == "" {
		return false, fmt.Errorf("cannot rebase: the commit message is empty")
	}
	st, err := repo.Status()
	if err != nil {
		return false, fmt.Errorf("cannot rebase: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return false, fmt.Errorf("cannot rebase: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return false, fmt.Errorf("cannot rebase: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if quickRebaseHasTrackedLocalChanges(st) {
		return false, fmt.Errorf("cannot rebase with uncommitted local changes; commit or stash them first")
	}
	var oldestDetail git.CommitDetail
	for i, h := range hashes {
		detail, err := repo.Detail(h)
		if err != nil {
			return false, fmt.Errorf("cannot rebase: the commit %s no longer exists: %w", irShort(h), err)
		}
		if len(detail.Parents) > 1 {
			return false, fmt.Errorf("cannot rebase: the commit %s is a merge commit", irShort(h))
		}
		if i == 0 {
			oldestDetail = detail
		}
	}
	onto := "--root"
	if len(oldestDetail.Parents) > 0 {
		onto = oldestDetail.Parents[0]
	}
	live, err := repo.RebaseRangePlan(onto)
	if err != nil {
		return false, fmt.Errorf("cannot rebase: the commits can no longer be rewritten: %w", err)
	}
	positions := make([]int, len(hashes))
	for i, h := range hashes {
		positions[i] = slices.IndexFunc(live, func(step git.RebaseTodo) bool { return step.Hash == h })
		if positions[i] < 0 {
			return false, fmt.Errorf("cannot rebase: the commit %s is no longer on the current branch", irShort(h))
		}
	}
	if action == "squash" {
		for i := 1; i < len(positions); i++ {
			if positions[i] != positions[i-1]+1 {
				return false, fmt.Errorf("cannot rebase: the commits are no longer adjacent on the current branch")
			}
		}
	}
	if action == "drop" && onto == "--root" && len(hashes) == len(live) {
		return false, fmt.Errorf("cannot drop every commit of the branch")
	}
	plan := make([]git.RebaseTodo, len(live))
	copy(plan, live)
	switch action {
	case "squash":
		// The oldest chosen commit stays a pick; the rest fold into it, the
		// last of them carrying the edited message for the folded whole.
		for i, pos := range positions {
			if i == 0 {
				continue
			}
			plan[pos].Action = "fixup"
			plan[pos].Subject = ""
			if i == len(positions)-1 {
				plan[pos].PreparedMessage = message
			}
		}
	case "drop":
		for _, pos := range positions {
			plan[pos].Action = "drop"
		}
	}
	if err := repo.RebaseWithOptions(onto, plan, git.RebaseOptions{Backup: true}); err != nil {
		return false, err
	}
	// A rebase that stops on a conflict exits as nil error at the git layer:
	// the write ran, the backup ref is written, and the banner takes over.
	// Read the status once to tell a finished rewrite from a conflict stop
	// without treating a conflict stop as an error.
	after, err := repo.Status()
	if err != nil {
		return false, fmt.Errorf("cannot read the repository state after the rebase: %w", err)
	}
	return after.State == "rebase", nil
}

// multiRebaseFeasibility is what the History commit context menu can offer
// for a multi-commit selection: the chosen commits ordered oldest first, and
// whether folding them into one (squash) or removing them (drop) is a
// rewrite the branch can carry at all.
type multiRebaseFeasibility struct {
	hashes []string
	squash bool
	drop   bool
}

// multiRebaseFeasible derives the squash and drop offers of a multi-commit
// selection from the snapshot alone: no Git command runs, because a context
// menu must answer in the frame it is built. The chosen commits must all sit
// on the first-parent chain from HEAD inside the loaded commits, found before
// the chain runs out of loaded rows; the walk's answer orders them oldest
// first. Both items disable when a merge commit sits anywhere between HEAD
// and the oldest chosen commit — the rewrite would flatten it — when an
// operation is in progress, when a write is running, and on a detached HEAD,
// exactly as the single-commit rewrites do. Squash additionally needs the
// chosen commits adjacent on the chain, and drop refuses the one selection
// the rewrite cannot carry: the whole branch from its root to HEAD, which
// git would leave as a single rootless empty commit. A failed or incomplete
// chain walk reports no hashes at all, so a caller can never act on a
// partial ordering.
func multiRebaseFeasible(commits []git.Commit, head, branch, state string, busy bool, selected []string) multiRebaseFeasibility {
	out := multiRebaseFeasibility{}
	if len(selected) == 0 || head == "" {
		return out
	}
	chosen := make(map[string]bool, len(selected))
	for _, h := range selected {
		chosen[h] = true
	}
	byHash := make(map[string]git.Commit, len(commits))
	for _, cm := range commits {
		byHash[cm.Hash] = cm
	}
	// Walk the first-parent chain from HEAD inside the loaded commits. The
	// chain is newest first by construction; positions index into it.
	type step struct {
		hash   string
		merge  bool
		parent string
	}
	var chain []step
	positions := map[string]int{}
	cur := head
	found := 0
	for found < len(chosen) {
		cm, ok := byHash[cur]
		if !ok {
			// The chain left the loaded rows before every chosen commit was
			// found: the snapshot cannot answer the rewrite's shape.
			return multiRebaseFeasibility{}
		}
		parent := ""
		if len(cm.Parents) > 0 {
			parent = cm.Parents[0]
		}
		positions[cur] = len(chain)
		chain = append(chain, step{hash: cur, merge: len(cm.Parents) > 1, parent: parent})
		if chosen[cur] {
			found++
		}
		if len(cm.Parents) == 0 {
			break // the root: the walk is complete whatever it found
		}
		cur = parent
	}
	// A chosen commit the walk never found sits off the branch's first-parent
	// chain — another branch's row in an unfiltered history, or deeper than
	// the loaded pages reach.
	for h := range chosen {
		if _, ok := positions[h]; !ok {
			return multiRebaseFeasibility{}
		}
	}
	// Positions index the chain from HEAD (0) downward, so the oldest chosen
	// commit carries the largest position and the newest the smallest.
	oldest := 0
	newest := len(chain) - 1
	for h := range chosen {
		p := positions[h]
		oldest = max(oldest, p)
		newest = min(newest, p)
	}
	hashes := make([]string, 0, len(chosen))
	for i := oldest; i >= newest; i-- {
		if chosen[chain[i].hash] {
			hashes = append(hashes, chain[i].hash)
		}
	}
	out.hashes = hashes

	shared := busy || state != "" || branch == ""
	mergeInRange := false
	for i := 0; i <= oldest; i++ {
		if chain[i].merge {
			mergeInRange = true
			break
		}
	}
	adjacent := len(chosen) == oldest-newest+1
	// Dropping every commit from the root to HEAD would empty the branch:
	// git leaves a single rootless empty commit there instead, so the rewrite
	// refuses it before it starts.
	rootToHeadAllChosen := chain[len(chain)-1].parent == "" && len(chosen) == len(chain)
	out.squash = !shared && !mergeInRange && len(chosen) >= 2 && adjacent
	out.drop = !shared && !mergeInRange && len(chosen) >= 2 && !rootToHeadAllChosen
	return out
}
