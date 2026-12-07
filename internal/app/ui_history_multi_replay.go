package app

import (
	"slices"

	"github.com/zhdsmy/branchline/internal/git"
)

// multiReplayFeasibility is what the History commit context menu can offer
// for a multi-commit selection of replays: the chosen commits in both
// execution orders — cherry-pick applies oldest first so each lands on the
// one before it, revert applies newest first so each reversal matches the
// bytes below it — and whether either replay is offered at all.
type multiReplayFeasibility struct {
	pickOrder   []string
	revertOrder []string
	pick        bool
	revert      bool
}

// multiReplayFeasible derives the replay offers of a multi-commit selection
// from the snapshot alone: no Git command runs, because a context menu must
// answer in the frame it is built. Every chosen commit must be among the
// loaded rows — an answer missing one of them would order the rest as if the
// selection were smaller, so nothing is offered at all then. The loaded rows
// put children before their parents in either ordering the History list can
// have, so walking them in order yields the revert order (newest first) and
// reversing it the cherry-pick order (oldest first). Both items disable when
// a write is running, when an operation is in progress, and when a merge
// commit is inside the selection — the multi-commit dialog offers no
// mainline choice, so a merge cannot be replayed. Cherry-pick alone
// additionally disables when HEAD itself is selected, because picking a
// commit onto itself can never apply, exactly as the single-commit item
// does. Unlike the rewrite offers the chosen commits never have to sit on
// the current branch: picking another branch's rows is the point of a
// cherry-pick, and adjacency never matters either.
func multiReplayFeasible(commits []git.Commit, head, state string, busy bool, selected []string) multiReplayFeasibility {
	out := multiReplayFeasibility{}
	if len(selected) < 2 {
		return out
	}
	chosen := make(map[string]bool, len(selected))
	for _, h := range selected {
		chosen[h] = true
	}
	var revertOrder []string
	mergeIn := false
	headIn := false
	for _, cm := range commits {
		if !chosen[cm.Hash] {
			continue
		}
		revertOrder = append(revertOrder, cm.Hash)
		if len(cm.Parents) > 1 {
			mergeIn = true
		}
		if cm.Hash == head {
			headIn = true
		}
	}
	if len(revertOrder) != len(chosen) {
		return multiReplayFeasibility{}
	}
	out.revertOrder = revertOrder
	out.pickOrder = slices.Clone(revertOrder)
	slices.Reverse(out.pickOrder)
	shared := busy || state != "" || mergeIn
	out.pick = !shared && !headIn
	out.revert = !shared
	return out
}
