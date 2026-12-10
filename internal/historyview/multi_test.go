package historyview

import (
	"fmt"
	"slices"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// fakeHash is a deterministic 40-hex fake object id for in-memory commit
// fixtures: distinct numbers never collide, and the full length keeps every
// downstream short-hash trimming honest.
func fakeHash(n int) string {
	return fmt.Sprintf("%040x", n)
}

// multiChainCommits builds an in-memory linear commit chain: the slice the
// snapshot would carry (newest first), and the hashes oldest first. Row i
// hashes to fakeHash(i+1), its first parent is the row before it, and the
// root carries no parents.
func multiChainCommits(n int) ([]git.Commit, []string) {
	oldest := make([]git.Commit, 0, n)
	hashes := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		cm := git.Commit{Hash: fakeHash(i), Subject: fmt.Sprintf("commit %d", i)}
		if i > 1 {
			cm.Parents = []string{fakeHash(i - 1)}
		}
		oldest = append(oldest, cm)
		hashes = append(hashes, cm.Hash)
	}
	newest := slices.Clone(oldest)
	slices.Reverse(newest)
	return newest, hashes
}

// multiMergeCommits builds the merge topology the chain rules must reject:
// a linear root chain of baseCount commits, then a merge whose first parent
// is the chain tip and whose second parent is a side commit hanging off the
// root, then topCount linear commits on top. It returns the snapshot rows
// (newest first, merge parents first), the hashes of the linear chain
// commits oldest first (excluding the merge and the side commit), the merge
// hash and the side hash.
func multiMergeCommits(baseCount, topCount int) ([]git.Commit, []string, string, string) {
	baseNewest, baseChain := multiChainCommits(baseCount)
	side := fakeHash(990)
	merge := fakeHash(991)

	fullChain := slices.Clone(baseChain)
	prev := merge
	var topRows []git.Commit
	for i := baseCount + 1; i <= baseCount+topCount; i++ {
		topRows = append([]git.Commit{{Hash: fakeHash(i), Subject: fmt.Sprintf("commit %d", i), Parents: []string{prev}}}, topRows...)
		fullChain = append(fullChain, fakeHash(i))
		prev = fakeHash(i)
	}

	rows := slices.Clone(topRows)
	rows = append(rows, git.Commit{Hash: merge, Subject: "merge side", Parents: []string{baseChain[len(baseChain)-1], side}})
	rows = append(rows, baseNewest...)
	rows = append(rows, git.Commit{Hash: side, Subject: "side commit", Parents: []string{baseChain[0]}})
	return rows, fullChain, merge, side
}

// The pure feasibility rules of the multi-commit rewrite menu items: both
// items need the chosen commits on the first-parent chain from HEAD with no
// merge commit above the oldest one, squash needs them adjacent, and drop
// refuses only the selection that would empty the branch.
func TestMultiFeasible(t *testing.T) {
	// The shared five-commit chain, newest first as the snapshot carries it:
	// c5 is HEAD on main, c1 the root.
	commits, chain := multiChainCommits(5)
	c1, c2, c3, c4, c5 := chain[0], chain[1], chain[2], chain[3], chain[4]
	other := fakeHash(950)

	type want struct {
		hashes []string
		squash bool
		drop   bool
	}
	tests := []struct {
		name     string
		head     string
		branch   string
		state    string
		busy     bool
		selected []string
		want     want
	}{
		{
			name:     "two adjacent middle commits",
			selected: []string{c2, c3},
			want:     want{hashes: []string{c2, c3}, squash: true, drop: true},
		},
		{
			name:     "three adjacent middle commits in any click order",
			selected: []string{c4, c2, c3},
			want:     want{hashes: []string{c2, c3, c4}, squash: true, drop: true},
		},
		{
			name:     "adjacent pair including HEAD",
			selected: []string{c4, c5},
			want:     want{hashes: []string{c4, c5}, squash: true, drop: true},
		},
		{
			name:     "adjacent pair including the root",
			selected: []string{c1, c2},
			want:     want{hashes: []string{c1, c2}, squash: true, drop: true},
		},
		{
			name:     "middle run of three keeps drop",
			selected: []string{c2, c3, c4},
			want:     want{hashes: []string{c2, c3, c4}, squash: true, drop: true},
		},
		{
			name:     "non-adjacent commits disable squash but keep drop",
			selected: []string{c2, c4},
			want:     want{hashes: []string{c2, c4}, squash: false, drop: true},
		},
		{
			name:     "whole branch selected disables drop but keeps squash",
			selected: []string{c1, c2, c3, c4, c5},
			want:     want{hashes: []string{c1, c2, c3, c4, c5}, squash: true, drop: false},
		},
		{
			name:     "whole branch minus HEAD keeps drop",
			selected: []string{c1, c2, c3, c4},
			want:     want{hashes: []string{c1, c2, c3, c4}, squash: true, drop: true},
		},
		{
			name:     "one commit alone offers nothing",
			selected: []string{c3},
			want:     want{hashes: []string{c3}, squash: false, drop: false},
		},
		{
			name:     "a commit of another branch disables both",
			selected: []string{c2, other},
			want:     want{hashes: nil, squash: false, drop: false},
		},
		{
			name:     "detached HEAD disables both",
			branch:   "",
			selected: []string{c2, c3},
			want:     want{hashes: []string{c2, c3}, squash: false, drop: false},
		},
		{
			name:     "operation in progress disables both",
			state:    "merge",
			selected: []string{c2, c3},
			want:     want{hashes: []string{c2, c3}, squash: false, drop: false},
		},
		{
			name:     "busy session disables both",
			busy:     true,
			selected: []string{c2, c3},
			want:     want{hashes: []string{c2, c3}, squash: false, drop: false},
		},
		{
			name:     "no HEAD at all disables both",
			head:     "",
			selected: []string{c2, c3},
			want:     want{hashes: nil, squash: false, drop: false},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			head := tc.head
			if head == "" && tc.name != "no HEAD at all disables both" {
				head = c5
			}
			branch := tc.branch
			if branch == "" && tc.name != "detached HEAD disables both" {
				branch = "main"
			}
			got := MultiRebaseFeasible(commits, head, branch, tc.state, tc.busy, tc.selected)
			if !slices.Equal(got.Hashes, tc.want.hashes) {
				t.Errorf("hashes = %v, want %v (oldest first)", got.Hashes, tc.want.hashes)
			}
			if got.Squash != tc.want.squash {
				t.Errorf("squash = %v, want %v", got.Squash, tc.want.squash)
			}
			if got.Drop != tc.want.drop {
				t.Errorf("drop = %v, want %v", got.Drop, tc.want.drop)
			}
		})
	}
}

// A merge commit anywhere between HEAD and the oldest chosen commit disables
// both items — rewriting across it would flatten the merge — whether the
// merge sits inside the selected range or above it.
func TestMultiFeasibleMergeOnChain(t *testing.T) {
	// Topology: c1 (root) - c2 - c3 - merge - c4 - c5, with the side commit
	// hanging off c1 and merged in at the merge.
	rows, chain, merge, side := multiMergeCommits(3, 2)
	c1, c2, c4, c5 := chain[0], chain[1], chain[3], chain[4]
	head := c5

	t.Run("merge inside the selected range disables both", func(t *testing.T) {
		got := MultiRebaseFeasible(rows, head, "main", "", false, []string{c2, c4})
		if got.Squash || got.Drop {
			t.Errorf("squash=%v drop=%v, want both disabled with the merge inside the range", got.Squash, got.Drop)
		}
		if !slices.Equal(got.Hashes, []string{c2, c4}) {
			t.Errorf("hashes = %v, want %v ordered oldest first", got.Hashes, []string{c2, c4})
		}
	})

	t.Run("merge above the selection disables both", func(t *testing.T) {
		got := MultiRebaseFeasible(rows, head, "main", "", false, []string{c1, c2})
		if got.Squash || got.Drop {
			t.Errorf("squash=%v drop=%v, want both disabled with the merge above the selection", got.Squash, got.Drop)
		}
	})

	t.Run("selection entirely above the merge stays offered", func(t *testing.T) {
		got := MultiRebaseFeasible(rows, head, "main", "", false, []string{c4, c5})
		if !got.Squash || !got.Drop {
			t.Errorf("squash=%v drop=%v, want both offered for the pair above the merge", got.Squash, got.Drop)
		}
		if !slices.Equal(got.Hashes, []string{c4, c5}) {
			t.Errorf("hashes = %v, want %v", got.Hashes, []string{c4, c5})
		}
	})

	t.Run("the merge commit itself in the selection disables both", func(t *testing.T) {
		got := MultiRebaseFeasible(rows, head, "main", "", false, []string{merge, c5})
		if got.Squash || got.Drop {
			t.Errorf("squash=%v drop=%v, want both disabled with the merge selected", got.Squash, got.Drop)
		}
	})

	t.Run("a commit of the side branch is not on the chain", func(t *testing.T) {
		got := MultiRebaseFeasible(rows, head, "main", "", false, []string{c4, side})
		if got.Squash || got.Drop {
			t.Errorf("squash=%v drop=%v, want both disabled for the side commit", got.Squash, got.Drop)
		}
		if len(got.Hashes) != 0 {
			t.Errorf("hashes = %v, want none when the chain walk never finds one", got.Hashes)
		}
	})
}

// When the loaded commits end before every chosen commit is found on the
// first-parent chain — a deeper page never loaded — both items disable; a
// selection fully found before the chain runs out stays offered.
func TestMultiFeasibleChainRunsOut(t *testing.T) {
	commits, chain := multiChainCommits(5)
	c2, c3, c4, c5 := chain[1], chain[2], chain[3], chain[4]
	// Only the newest three rows are loaded: c2 never appears on the walk.
	loaded := commits[:3]
	got := MultiRebaseFeasible(loaded, c5, "main", "", false, []string{c2, c3})
	if got.Squash || got.Drop {
		t.Errorf("squash=%v drop=%v, want both disabled when the chain runs out of loaded commits", got.Squash, got.Drop)
	}
	if len(got.Hashes) != 0 {
		t.Errorf("hashes = %v, want none when the walk never finds every chosen commit", got.Hashes)
	}
	// Every chosen commit found before the walk ends stays offered even
	// though the chain itself continues past the loaded rows.
	got = MultiRebaseFeasible(loaded, c5, "main", "", false, []string{c3, c4})
	if !got.Squash || !got.Drop {
		t.Errorf("squash=%v drop=%v, want both offered when every chosen commit is found", got.Squash, got.Drop)
	}
	if !slices.Equal(got.Hashes, []string{c3, c4}) {
		t.Errorf("hashes = %v, want %v", got.Hashes, []string{c3, c4})
	}
}

// The pure feasibility rules of the multi-commit replay menu items: both
// need every chosen commit present in the loaded commits, both disable on a
// merge commit inside the selection, on a busy session and while an
// operation is in progress, and cherry-pick alone disables when the
// selection contains HEAD. Unlike the rewrite items the chosen commits do
// not have to sit on the branch — picking another branch's rows is the point
// of a cherry-pick — and adjacency never matters.
func TestMultiReplayFeasible(t *testing.T) {
	// The shared five-commit chain, newest first as the snapshot carries it:
	// c5 is HEAD on main, c1 the root.
	commits, chain := multiChainCommits(5)
	c1, c2, c3, c4, c5 := chain[0], chain[1], chain[2], chain[3], chain[4]
	missing := fakeHash(950)

	type want struct {
		pickOrder   []string
		revertOrder []string
		pick        bool
		revert      bool
	}
	tests := []struct {
		name     string
		head     string
		state    string
		busy     bool
		selected []string
		want     want
	}{
		{
			name:     "three middle commits in any click order",
			selected: []string{c4, c2, c3},
			want: want{
				pickOrder:   []string{c2, c3, c4},
				revertOrder: []string{c4, c3, c2},
				pick:        true,
				revert:      true,
			},
		},
		{
			name:     "non-adjacent commits stay offered",
			selected: []string{c2, c4},
			want: want{
				pickOrder:   []string{c2, c4},
				revertOrder: []string{c4, c2},
				pick:        true,
				revert:      true,
			},
		},
		{
			name:     "HEAD in the selection disables cherry-pick alone",
			selected: []string{c4, c5},
			want: want{
				pickOrder:   []string{c4, c5},
				revertOrder: []string{c5, c4},
				pick:        false,
				revert:      true,
			},
		},
		{
			name:     "whole branch including the root keeps both orders complete",
			selected: []string{c1, c2, c3, c4, c5},
			want: want{
				pickOrder:   []string{c1, c2, c3, c4, c5},
				revertOrder: []string{c5, c4, c3, c2, c1},
				pick:        false,
				revert:      true,
			},
		},
		{
			name:     "whole branch minus HEAD keeps cherry-pick",
			selected: []string{c1, c2, c3, c4},
			want: want{
				pickOrder:   []string{c1, c2, c3, c4},
				revertOrder: []string{c4, c3, c2, c1},
				pick:        true,
				revert:      true,
			},
		},
		{
			name:     "one commit alone offers nothing",
			selected: []string{c3},
			want:     want{},
		},
		{
			name:     "empty selection offers nothing",
			selected: nil,
			want:     want{},
		},
		{
			name:     "a commit missing from the loaded rows disables both",
			selected: []string{c2, missing},
			want:     want{},
		},
		{
			name:     "busy session disables both",
			busy:     true,
			selected: []string{c2, c3},
			want: want{
				pickOrder:   []string{c2, c3},
				revertOrder: []string{c3, c2},
			},
		},
		{
			name:     "merge in progress disables both",
			state:    "merge",
			selected: []string{c2, c3},
			want: want{
				pickOrder:   []string{c2, c3},
				revertOrder: []string{c3, c2},
			},
		},
		{
			name:     "cherry-pick in progress disables both",
			state:    "cherry-pick",
			selected: []string{c2, c3},
			want: want{
				pickOrder:   []string{c2, c3},
				revertOrder: []string{c3, c2},
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			head := tc.head
			if head == "" {
				head = c5
			}
			got := MultiReplayFeasible(commits, head, tc.state, tc.busy, tc.selected)
			if !slices.Equal(got.PickOrder, tc.want.pickOrder) {
				t.Errorf("pickOrder = %v, want %v (oldest first)", got.PickOrder, tc.want.pickOrder)
			}
			if !slices.Equal(got.RevertOrder, tc.want.revertOrder) {
				t.Errorf("revertOrder = %v, want %v (newest first)", got.RevertOrder, tc.want.revertOrder)
			}
			if got.Pick != tc.want.pick {
				t.Errorf("pick = %v, want %v", got.Pick, tc.want.pick)
			}
			if got.Revert != tc.want.revert {
				t.Errorf("revert = %v, want %v", got.Revert, tc.want.revert)
			}
		})
	}
}

// A merge commit anywhere inside the selection disables both items: the
// multi-commit dialogs offer no mainline choice, so a merge cannot be
// replayed. The merge rows keep their order capture — the menu needs it for
// nothing, but the pure answer stays complete.
func TestMultiReplayFeasibleMergeSelected(t *testing.T) {
	rows, chain, merge, side := multiMergeCommits(3, 2)
	c2, c4, c5 := chain[1], chain[3], chain[4]

	t.Run("the merge itself in the selection disables both", func(t *testing.T) {
		got := MultiReplayFeasible(rows, c5, "", false, []string{merge, c5})
		if got.Pick || got.Revert {
			t.Errorf("pick=%v revert=%v, want both disabled with the merge selected", got.Pick, got.Revert)
		}
	})

	t.Run("a merge below the selection does not matter", func(t *testing.T) {
		// One more commit on top so the pair above the merge excludes HEAD.
		rows3, chain3, _, _ := multiMergeCommits(3, 3)
		t4, t5, t6 := chain3[3], chain3[4], chain3[5]
		got := MultiReplayFeasible(rows3, t6, "", false, []string{t4, t5})
		if !got.Pick || !got.Revert {
			t.Errorf("pick=%v revert=%v, want both offered for the pair above the merge", got.Pick, got.Revert)
		}
		if !slices.Equal(got.PickOrder, []string{t4, t5}) {
			t.Errorf("pickOrder = %v, want %v", got.PickOrder, []string{t4, t5})
		}
	})

	t.Run("a side-branch commit off the first-parent chain stays offered", func(t *testing.T) {
		got := MultiReplayFeasible(rows, c5, "", false, []string{c2, side})
		if !got.Pick || !got.Revert {
			t.Errorf("pick=%v revert=%v, want both offered for a cross-branch pair", got.Pick, got.Revert)
		}
	})

	t.Run("loaded rows missing one chosen commit disable both", func(t *testing.T) {
		loaded := rows[:3]
		got := MultiReplayFeasible(loaded, c5, "", false, []string{c2, c4})
		if got.Pick || got.Revert {
			t.Errorf("pick=%v revert=%v, want both disabled when a chosen commit is not loaded", got.Pick, got.Revert)
		}
		if len(got.PickOrder) != 0 || len(got.RevertOrder) != 0 {
			t.Errorf("orders = %v / %v, want empty when the answer is impossible", got.PickOrder, got.RevertOrder)
		}
	})
}
