package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// splitBranchUpstream splits a short upstream name such as "origin/feature/x"
// into its remote and remote branch name against the repository's configured
// remotes, preferring the longest matching remote prefix so names containing
// slashes resolve unambiguously. The split itself is git.SplitRemoteName, the
// same attribution the reference scan gives every remote-tracking branch.
func splitBranchUpstream(upstream string, remotes []string) (remote, remoteBranch string, ok bool) {
	return git.SplitRemoteName(upstream, remotes)
}

// branchSyncMenuItems adds Pull, Checkout, Checkout and… and Push to entries
// to a local branch's context menu in the sidebar:
//   - Pull '<upstream>' appears only on the current branch when it has a live
//     upstream and disables while a write or Git operation is in progress;
//   - Checkout appears on every non-current branch, upstream or not: it checks
//     the branch out exactly as double-clicking its row does, and disables
//     while a write or Git operation is in progress;
//   - Checkout and… appears on every non-current branch with a live upstream:
//     a submenu of Fast-Forward…, Merge…, Rebase… and Reset…, each opening the
//     dialog that switches to the branch and brings it level with its
//     upstream, disabled while a write or Git operation is in progress;
//   - Push to appears whenever the repository has at least one remote: a single
//     item naming the upstream when tracked, a single item naming the lone
//     remote when untracked with one remote, or a Push to submenu listing each
//     remote when untracked with several remotes. Every one of them opens the
//     Push dialog preselected for the row instead of pushing directly: the
//     upstream's remote and remote branch name without tracking when tracked,
//     the chosen remote with the branch's own name and upstream tracking
//     otherwise.
func (a *app) branchSyncMenuItems(m *ui.Menu, br git.Branch) {
	snap := a.session.Snapshot()
	busy := a.session.Busy()

	remote, remoteBranch, hasUpstream := "", "", false
	if br.Upstream != "" && !br.Gone {
		remote, remoteBranch, hasUpstream = splitBranchUpstream(br.Upstream, snap.Refs.Remotes)
	}

	showPull := br.Current && hasUpstream
	showCheckout := !br.Current
	showCheckoutAnd := !br.Current && hasUpstream
	showPush := len(snap.Refs.Remotes) > 0
	if !showPull && !showCheckout && !showCheckoutAnd && !showPush {
		return
	}

	m.Separator()
	if showPull {
		pullDisabled := busy || snap.Status.State != ""
		if m.Item("Pull '" + br.Upstream + "'").Disabled(pullDisabled).Chosen() {
			a.branchSyncPull(br.Name, br.Hash, br.Upstream)
		}
	}
	if showCheckout {
		checkoutDisabled := !a.canCheckoutLocalBranch()
		if m.Item("Checkout").Disabled(checkoutDisabled).Chosen() {
			a.checkoutLocalBranch(br.Name)
		}
	}
	if showCheckoutAnd {
		checkoutDisabled := busy || snap.Status.State != ""
		m.Submenu("Checkout and…", func(sub *ui.Menu) {
			for _, ch := range checkoutSyncChoices {
				action := ch.action
				if sub.Item(ch.title + "…").Disabled(checkoutDisabled).Chosen() {
					a.openCheckoutSync(br, action)
				}
			}
		})
	}
	if !showPush {
		return
	}
	switch {
	case hasUpstream:
		if m.Item("Push to '" + br.Upstream + "'…").Disabled(busy).Chosen() {
			a.openSidebarPushDialog(snap, br, remote, remoteBranch, false)
		}
	case len(snap.Refs.Remotes) == 1:
		targetRemote := snap.Refs.Remotes[0]
		if m.Item("Push to '" + targetRemote + "'…").Disabled(busy).Chosen() {
			a.openSidebarPushDialog(snap, br, targetRemote, br.Name, true)
		}
	default:
		m.Submenu("Push to", func(sub *ui.Menu) {
			for _, r := range snap.Refs.Remotes {
				targetRemote := r
				if sub.Item(targetRemote + "…").Disabled(busy).Chosen() {
					a.openSidebarPushDialog(snap, br, targetRemote, br.Name, true)
				}
			}
		})
	}
}

// canCheckoutLocalBranch reports whether a direct local branch checkout is
// allowed right now: no write is in progress and no multi-step Git operation
// (merge, rebase, cherry-pick, revert) is active. Both the Checkout menu item
// and double-clicking a sidebar branch row share this guard.
func (a *app) canCheckoutLocalBranch() bool {
	return !a.session.Busy() && a.session.Snapshot().Status.State == ""
}

// checkoutLocalBranch checks out a local branch through the shared guard used
// by both the context menu item and double-clicking its sidebar row, opening
// the checkout-blocked dialog when local changes or untracked files would be
// overwritten. The HEAD and branch the snapshot shows are captured now, on
// the UI thread: the retry the blocked dialog offers runs long after the
// click, and the worker re-validates against these values before every
// attempt, forced or not.
func (a *app) checkoutLocalBranch(name string) {
	if !a.canCheckoutLocalBranch() {
		return
	}
	st := a.session.Snapshot().Status
	expectedHead := st.Head
	expectedBranch := st.Branch
	a.checkoutOfferingStash("Checkout "+name, name, func(r *git.Repo, force bool) error {
		return ops.CheckoutLocalBranchWithGuard(r, expectedHead, expectedBranch, name, force)
	})
}

// branchSyncPull runs a guarded pull of the checked-out branch's upstream
// through the shared sync worker and askpass channel.
func (a *app) branchSyncPull(expectedBranch, expectedHead, expectedUpstream string) {
	if a.session.Busy() {
		return
	}
	st := syncStateFor(a)
	repo, gen := a.syncRepo()
	if repo == nil {
		return
	}
	st.syncErr = ""
	a.session.ClearActionErr()
	st.syncWorkerStarted()
	if !a.session.DoThen("Pulling", func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		note, err := ops.BranchPullWithGuard(repo, expectedBranch, expectedHead, expectedUpstream)
		return activity.Noted(note, err)
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		// A pull fetches before it merges: its end restarts the automatic
		// fetch's interval like a fetch's does.
		noteRepoFetched(a)
		if note := activity.Note(err); note != "" {
			a.session.ClearActionErr()
			a.toast = note
		}
	}) {
		st.syncWorkerDone()
	}
}
