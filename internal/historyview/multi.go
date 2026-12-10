package historyview

import (
	"slices"

	"github.com/zhdsmy/branchline/internal/git"
)

// MultiRebaseFeasibility is what the History commit context menu can offer
// for a multi-commit selection: the chosen commits ordered oldest first, and
// whether folding them into one (squash) or removing them (drop) is a
// rewrite the branch can carry at all.
type MultiRebaseFeasibility struct {
	Hashes []string
	Squash bool
	Drop   bool
}

// MultiRebaseFeasible derives the squash and drop offers of a multi-commit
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
func MultiRebaseFeasible(commits []git.Commit, head, branch, state string, busy bool, selected []string) MultiRebaseFeasibility {
	out := MultiRebaseFeasibility{}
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
			return MultiRebaseFeasibility{}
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
			return MultiRebaseFeasibility{}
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
	out.Hashes = hashes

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
	out.Squash = !shared && !mergeInRange && len(chosen) >= 2 && adjacent
	out.Drop = !shared && !mergeInRange && len(chosen) >= 2 && !rootToHeadAllChosen
	return out
}

// MultiReplayFeasibility is what the History commit context menu can offer
// for a multi-commit selection of replays: the chosen commits in both
// execution orders — cherry-pick applies oldest first so each lands on the
// one before it, revert applies newest first so each reversal matches the
// bytes below it — and whether either replay is offered at all.
type MultiReplayFeasibility struct {
	PickOrder   []string
	RevertOrder []string
	Pick        bool
	Revert      bool
}

// MultiReplayFeasible derives the replay offers of a multi-commit selection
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
func MultiReplayFeasible(commits []git.Commit, head, state string, busy bool, selected []string) MultiReplayFeasibility {
	out := MultiReplayFeasibility{}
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
		return MultiReplayFeasibility{}
	}
	out.RevertOrder = revertOrder
	out.PickOrder = slices.Clone(revertOrder)
	slices.Reverse(out.PickOrder)
	shared := busy || state != "" || mergeIn
	out.Pick = !shared && !headIn
	out.Revert = !shared
	return out
}
