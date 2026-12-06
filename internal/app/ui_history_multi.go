package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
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
			a.session.cancelRead("multi-rebase-read")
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
	sessionRead(a.session, "multi-rebase-read", func(repo *git.Repo) (string, error) {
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
	m.Separator()
}

// multiRebaseModals mounts the dialogs of the multi-commit rewrites: the
// squash editor or the drop confirmation, one at a time.
func (a *app) multiRebaseModals(c *ui.Context) {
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
