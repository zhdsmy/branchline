package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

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
func TestHistoryMultiFeasible(t *testing.T) {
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
			got := multiRebaseFeasible(commits, head, branch, tc.state, tc.busy, tc.selected)
			if !slices.Equal(got.hashes, tc.want.hashes) {
				t.Errorf("hashes = %v, want %v (oldest first)", got.hashes, tc.want.hashes)
			}
			if got.squash != tc.want.squash {
				t.Errorf("squash = %v, want %v", got.squash, tc.want.squash)
			}
			if got.drop != tc.want.drop {
				t.Errorf("drop = %v, want %v", got.drop, tc.want.drop)
			}
		})
	}
}

// A merge commit anywhere between HEAD and the oldest chosen commit disables
// both items — rewriting across it would flatten the merge — whether the
// merge sits inside the selected range or above it.
func TestHistoryMultiFeasibleMergeOnChain(t *testing.T) {
	// Topology: c1 (root) - c2 - c3 - merge - c4 - c5, with the side commit
	// hanging off c1 and merged in at the merge.
	rows, chain, merge, side := multiMergeCommits(3, 2)
	c1, c2, c4, c5 := chain[0], chain[1], chain[3], chain[4]
	head := c5

	t.Run("merge inside the selected range disables both", func(t *testing.T) {
		got := multiRebaseFeasible(rows, head, "main", "", false, []string{c2, c4})
		if got.squash || got.drop {
			t.Errorf("squash=%v drop=%v, want both disabled with the merge inside the range", got.squash, got.drop)
		}
		if !slices.Equal(got.hashes, []string{c2, c4}) {
			t.Errorf("hashes = %v, want %v ordered oldest first", got.hashes, []string{c2, c4})
		}
	})

	t.Run("merge above the selection disables both", func(t *testing.T) {
		got := multiRebaseFeasible(rows, head, "main", "", false, []string{c1, c2})
		if got.squash || got.drop {
			t.Errorf("squash=%v drop=%v, want both disabled with the merge above the selection", got.squash, got.drop)
		}
	})

	t.Run("selection entirely above the merge stays offered", func(t *testing.T) {
		got := multiRebaseFeasible(rows, head, "main", "", false, []string{c4, c5})
		if !got.squash || !got.drop {
			t.Errorf("squash=%v drop=%v, want both offered for the pair above the merge", got.squash, got.drop)
		}
		if !slices.Equal(got.hashes, []string{c4, c5}) {
			t.Errorf("hashes = %v, want %v", got.hashes, []string{c4, c5})
		}
	})

	t.Run("the merge commit itself in the selection disables both", func(t *testing.T) {
		got := multiRebaseFeasible(rows, head, "main", "", false, []string{merge, c5})
		if got.squash || got.drop {
			t.Errorf("squash=%v drop=%v, want both disabled with the merge selected", got.squash, got.drop)
		}
	})

	t.Run("a commit of the side branch is not on the chain", func(t *testing.T) {
		got := multiRebaseFeasible(rows, head, "main", "", false, []string{c4, side})
		if got.squash || got.drop {
			t.Errorf("squash=%v drop=%v, want both disabled for the side commit", got.squash, got.drop)
		}
		if len(got.hashes) != 0 {
			t.Errorf("hashes = %v, want none when the chain walk never finds one", got.hashes)
		}
	})
}

// When the loaded commits end before every chosen commit is found on the
// first-parent chain — a deeper page never loaded — both items disable; a
// selection fully found before the chain runs out stays offered.
func TestHistoryMultiFeasibleChainRunsOut(t *testing.T) {
	commits, chain := multiChainCommits(5)
	c2, c3, c4, c5 := chain[1], chain[2], chain[3], chain[4]
	// Only the newest three rows are loaded: c2 never appears on the walk.
	loaded := commits[:3]
	got := multiRebaseFeasible(loaded, c5, "main", "", false, []string{c2, c3})
	if got.squash || got.drop {
		t.Errorf("squash=%v drop=%v, want both disabled when the chain runs out of loaded commits", got.squash, got.drop)
	}
	if len(got.hashes) != 0 {
		t.Errorf("hashes = %v, want none when the walk never finds every chosen commit", got.hashes)
	}
	// Every chosen commit found before the walk ends stays offered even
	// though the chain itself continues past the loaded rows.
	got = multiRebaseFeasible(loaded, c5, "main", "", false, []string{c3, c4})
	if !got.squash || !got.drop {
		t.Errorf("squash=%v drop=%v, want both offered when every chosen commit is found", got.squash, got.drop)
	}
	if !slices.Equal(got.hashes, []string{c3, c4}) {
		t.Errorf("hashes = %v, want %v", got.hashes, []string{c3, c4})
	}
}

// --- menu items ---

// multiChainRepo builds a linear main of the initial fixture commit plus one
// commit per subject, each adding its own file so replays never conflict.
// It returns the commit hashes oldest first.
func multiChainRepo(t *testing.T, name string, subjects ...string) (*gitRepoFixture, []string) {
	t.Helper()
	repo := newGitRepo(t, name)
	oldest := []string{repo.CommitFile("base.txt", "base\n", "base commit")}
	for i, subject := range subjects {
		oldest = append(oldest, repo.CommitFile(fmt.Sprintf("f%d.txt", i+1), subject+"\n", subject))
	}
	return repo, oldest
}

// multiSelectRows selects the given commits through real clicks: a plain
// click on the first, Cmd-clicks on the rest.
func multiSelectRows(t *testing.T, h *testHarness, hashes []string, subjects []string) {
	t.Helper()
	clickCommitRow(t, h, hashes[0], subjects[0])
	h.drain()
	for i := 1; i < len(hashes); i++ {
		cmdClickCommitRow(t, h, hashes[i], subjects[i])
	}
	h.ui.Frame()
	h.drain()
}

// With two or three rows chosen and the right-click on one of them, the menu
// starts with the multi-commit squash and drop items, the count in their
// labels, a separator, and only then the single-commit items.
func TestHistoryMultiMenuItemsOnTop(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-top", "m two", "m three", "m four", "m five")
	c2, c3, c4 := chain[1], chain[2], chain[3]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Two rows: N is 2.
	multiSelectRows(t, h, []string{c3, c2}, []string{"m three", "m two"})
	if err := h.ui.RightClick(commitRowLabel(c3, "m three")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	menu := h.ui.Menu()
	if len(menu) < 6 {
		t.Fatalf("menu %q too short for the multi-commit items", menu)
	}
	if menu[0] != "Squash 2 Commits…" || menu[1] != "Drop 2 Commits…" || menu[2] != "Cherry-pick 2 Commits…" || menu[3] != "Revert 2 Commits…" || menu[4] != "-" {
		t.Fatalf("menu top = %q, want Squash / Drop / Cherry-pick / Revert 2 Commits… / separator", menu[:min(7, len(menu))])
	}
	if menu[5] != "Checkout Commit…" {
		t.Fatalf("menu item after the separator = %q, want Checkout Commit… leading the single-commit items", menu[5])
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Three rows: N follows the selection size.
	cmdClickCommitRow(t, h, c4, "m four")
	h.ui.Frame()
	h.drain()
	if err := h.ui.RightClick(commitRowLabel(c2, "m two")); err != nil {
		t.Fatalf("right-click another selected row: %v", err)
	}
	menu = h.ui.Menu()
	if len(menu) < 6 || menu[0] != "Squash 3 Commits…" || menu[1] != "Drop 3 Commits…" || menu[2] != "Cherry-pick 3 Commits…" || menu[3] != "Revert 3 Commits…" || menu[4] != "-" {
		t.Fatalf("menu top with three rows = %q, want Squash / Drop / Cherry-pick / Revert 3 Commits… / separator", menu[:min(7, len(menu))])
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// With a single row chosen, or with the right-click landing outside the
// selection, the menu is exactly the single-commit menu: no squash or drop
// items anywhere, and Checkout Commit first.
func TestHistoryMultiMenuAbsentWithoutMultiSelection(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-absent", "m two", "m three", "m four", "m five")
	c2, c3, c5 := chain[1], chain[2], chain[4]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// A single row chosen: no multi items.
	clickCommitRow(t, h, c3, "m three")
	h.drain()
	if err := h.ui.RightClick(commitRowLabel(c3, "m three")); err != nil {
		t.Fatalf("right-click single row: %v", err)
	}
	menu := h.ui.Menu()
	if len(menu) == 0 || menu[0] != "Checkout Commit…" {
		t.Fatalf("menu %q does not start with Checkout Commit… for a single selection", menu)
	}
	for _, item := range menu {
		if strings.HasPrefix(item, "Squash ") || strings.HasPrefix(item, "Drop ") {
			t.Fatalf("single-selection menu %q carries the multi-commit item %q", menu, item)
		}
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Two rows chosen but the right-click outside them: no multi items either.
	multiSelectRows(t, h, []string{c2, c3}, []string{"m two", "m three"})
	if err := h.ui.RightClick(commitRowLabel(c5, "m five")); err != nil {
		t.Fatalf("right-click unselected row: %v", err)
	}
	menu = h.ui.Menu()
	for _, item := range menu {
		if strings.HasPrefix(item, "Squash ") || strings.HasPrefix(item, "Drop ") {
			t.Fatalf("menu of a row outside the selection %q carries the multi-commit item %q", menu, item)
		}
	}
	if len(menu) == 0 || menu[0] != "Checkout Commit…" {
		t.Fatalf("menu %q does not start with Checkout Commit… for a row outside the selection", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// And back on a selected row the items return.
	if err := h.ui.RightClick(commitRowLabel(c2, "m two")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	menu = h.ui.Menu()
	if len(menu) < 2 || menu[0] != "Squash 2 Commits…" {
		t.Fatalf("menu %q missing the multi-commit items back on a selected row", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Choosing the squash item captures the selection by value for the dialog:
// the action, HEAD, branch and the commit hashes ordered oldest first,
// regardless of the order the rows were clicked in.
func TestHistoryMultiMenuChooseCapturesSelection(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-choose", "m two", "m three", "m four", "m five")
	c2, c3, c4 := chain[1], chain[2], chain[3]
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	// Click newest first so only the chain order can explain the capture.
	multiSelectRows(t, h, []string{c4, c3, c2}, []string{"m four", "m three", "m two"})

	if err := h.ui.RightClick(commitRowLabel(c3, "m three")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Squash 3 Commits…"); err != nil {
		t.Fatalf("choose Squash 3 Commits…: %v; menu=%q", err, h.ui.Menu())
	}
	st := multiRebaseUI(h.app)
	if !st.open {
		t.Fatal("the squash dialog did not open")
	}
	if st.action != "squash" {
		t.Fatalf("captured action = %q, want squash", st.action)
	}
	want := []string{c2, c3, c4}
	if !slices.Equal(st.hashes, want) {
		t.Fatalf("captured hashes = %v, want oldest first %v", st.hashes, want)
	}
	if st.expectedHead != head {
		t.Fatalf("captured HEAD = %q, want %q", st.expectedHead, head)
	}
	if st.expectedBranch != "main" {
		t.Fatalf("captured branch = %q, want main", st.expectedBranch)
	}
}

// Choosing the drop item captures the same for the drop action.
func TestHistoryMultiMenuChooseDropCapturesSelection(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-choose-drop", "m two", "m three", "m four", "m five")
	c2, c4 := chain[1], chain[3]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	multiSelectRows(t, h, []string{c2, c4}, []string{"m two", "m four"})

	if err := h.ui.RightClick(commitRowLabel(c4, "m four")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Drop 2 Commits…"); err != nil {
		t.Fatalf("choose Drop 2 Commits…: %v; menu=%q", err, h.ui.Menu())
	}
	st := multiRebaseUI(h.app)
	if !st.open {
		t.Fatal("the drop dialog did not open")
	}
	if st.action != "drop" {
		t.Fatalf("captured action = %q, want drop", st.action)
	}
	if want := []string{c2, c4}; !slices.Equal(st.hashes, want) {
		t.Fatalf("captured hashes = %v, want oldest first %v", st.hashes, want)
	}
}

// The menu-level disabled states mirror the feasibility rules: a non-adjacent
// selection disables squash alone, the whole-branch selection disables drop
// alone, and a merge in the rewritten range, a commit off the branch, a
// detached HEAD, an operation in progress or a busy session disable both.
func TestHistoryMultiMenuDisabledStates(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-disabled", "m two", "m three", "m four", "m five")
	c2, c3, c4, c5 := chain[1], chain[2], chain[3], chain[4]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	chooseErr := func(item string) error {
		t.Helper()
		err := h.ui.ChooseMenuItem(item)
		h.ui.CloseMenu()
		h.ui.Frame()
		return err
	}
	rightClick := func(hash, subject string) {
		t.Helper()
		if err := h.ui.RightClick(commitRowLabel(hash, subject)); err != nil {
			t.Fatalf("right-click %q: %v", subject, err)
		}
	}

	// Non-adjacent commits: squash disables, drop stays offered.
	multiSelectRows(t, h, []string{c2, c4}, []string{"m two", "m four"})
	rightClick(c2, "m two")
	if err := chooseErr("Squash 2 Commits…"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing squash of a non-adjacent pair = %v, want a disabled error", err)
	}
	rightClick(c2, "m two")
	if err := chooseErr("Drop 2 Commits…"); err != nil {
		t.Fatalf("choosing drop of a non-adjacent pair = %v, want offered", err)
	}
	// Close the dialog the choice opened so the next selection starts clean.
	multiRebaseUI(h.app).clearMultiRebaseDraft()
	h.ui.Frame()

	// The whole branch selected — Cmd+A on a purely linear history — disables
	// drop but keeps squash.
	clickCommitRow(t, h, c3, "m three")
	h.ui.Frame()
	h.ui.Key(ui.Cmd, ui.KeyA)
	h.ui.Frame()
	h.drain()
	if n := h.app.historyView.selection.Len(); n != 5 {
		t.Fatalf("fixture: Cmd+A selected %d rows, want all 5", n)
	}
	rightClick(c3, "m three")
	if err := chooseErr("Drop 5 Commits…"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing drop of the whole branch = %v, want a disabled error", err)
	}
	rightClick(c3, "m three")
	if err := chooseErr("Squash 5 Commits…"); err != nil {
		t.Fatalf("choosing squash of the whole branch = %v, want offered", err)
	}
	multiRebaseUI(h.app).clearMultiRebaseDraft()
	h.ui.Frame()

	// A merge commit inside the rewritten range disables both. The merge
	// lands on top of the chain tip, so the pair below it is rewritten
	// across it.
	repo.Git("checkout", "-qb", "side", c2)
	repo.WriteFile("side.txt", "side\n")
	repo.Git("add", "--", "side.txt")
	repo.Git("commit", "-m", "side commit")
	repo.Checkout("main")
	repo.Git("merge", "--no-ff", "-m", "merge side", "side")
	mergeHead := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	h.app.session.Reload()
	h.drain()
	clickCommitRow(t, h, c2, "m two")
	h.drain()
	cmdClickCommitRow(t, h, c3, "m three")
	h.ui.Frame()
	h.drain()
	rightClick(c2, "m two")
	for _, item := range []string{"Squash 2 Commits…", "Drop 2 Commits…"} {
		if err := chooseErr(item); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q with a merge in the range = %v, want a disabled error", item, err)
		}
		rightClick(c2, "m two")
	}

	// A commit of the side branch in the selection disables both.
	sideHash := strings.TrimSpace(repo.Git("rev-parse", "side"))
	clickCommitRow(t, h, c4, "m four")
	h.drain()
	cmdClickCommitRow(t, h, sideHash, "side commit")
	h.ui.Frame()
	h.drain()
	for _, item := range []string{"Squash 2 Commits…", "Drop 2 Commits…"} {
		rightClick(sideHash, "side commit")
		if err := chooseErr(item); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q with a side-branch commit = %v, want a disabled error", item, err)
		}
	}
	h.app.session.Reload()
	h.drain()

	// A detached HEAD disables both.
	repo.Git("checkout", "-q", "--detach", "HEAD")
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.Branch; got != "" {
		t.Fatalf("fixture: branch = %q, want detached", got)
	}
	clickCommitRow(t, h, c4, "m four")
	h.drain()
	cmdClickCommitRow(t, h, c5, "m five")
	h.ui.Frame()
	h.drain()
	for _, item := range []string{"Squash 2 Commits…", "Drop 2 Commits…"} {
		rightClick(c4, "m four")
		if err := chooseErr(item); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q while detached = %v, want a disabled error", item, err)
		}
	}
	repo.Checkout("main")
	h.app.session.Reload()
	h.drain()
	_ = mergeHead
}

// While a write is running both items disable: the busy session could not
// host another write anyway, and the menu says so up front.
func TestHistoryMultiMenuDisabledWhileBusy(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-busy", "m two", "m three")
	c2, c3 := chain[1], chain[2]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	multiSelectRows(t, h, []string{c2, c3}, []string{"m two", "m three"})

	// Hold a real write: staging a file keeps the session busy for exactly as
	// long as the test holds the worker.
	repo.WriteFile("pending.txt", "pending\n")
	h.app.session.Reload()
	h.drain()
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage pending.txt"); err != nil {
		t.Fatalf("click Stage pending.txt: %v", err)
	}
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the stage worker is held")
	}
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History: %v", err)
	}
	h.ui.Frame()
	for _, item := range []string{"Squash 2 Commits…", "Drop 2 Commits…"} {
		if err := h.ui.RightClick(commitRowLabel(c2, "m two")); err != nil {
			t.Fatalf("right-click while busy: %v", err)
		}
		err := h.ui.ChooseMenuItem(item)
		h.ui.CloseMenu()
		if err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q while busy = %v, want a disabled error", item, err)
		}
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
}

// During another operation in progress — here a conflicted cherry-pick —
// both items disable: the rewrite would stack onto the unfinished operation.
func TestHistoryMultiMenuDisabledDuringOperation(t *testing.T) {
	repo, chain := multiChainRepo(t, "hm-menu-op", "m two", "m three")
	c2, c3 := chain[1], chain[2]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	repo.Git("checkout", "-qb", "other", c2)
	repo.WriteFile("conflict.txt", "one\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "conflict one")
	side := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Checkout("main")
	repo.WriteFile("conflict.txt", "two\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "conflict two")
	if out, err := tryGitCommand(repo.Path(), "cherry-pick", side); err == nil {
		t.Fatalf("conflicting cherry-pick unexpectedly succeeded: %s", out)
	}
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.State; got != "cherry-pick" {
		t.Fatalf("fixture: state = %q, want cherry-pick", got)
	}

	clickCommitRow(t, h, c2, "m two")
	h.drain()
	cmdClickCommitRow(t, h, c3, "m three")
	h.ui.Frame()
	h.drain()
	for _, item := range []string{"Squash 2 Commits…", "Drop 2 Commits…"} {
		if err := h.ui.RightClick(commitRowLabel(c2, "m two")); err != nil {
			t.Fatalf("right-click during operation: %v", err)
		}
		err := h.ui.ChooseMenuItem(item)
		h.ui.CloseMenu()
		if err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q during an operation = %v, want a disabled error", item, err)
		}
	}
	repo.Git("cherry-pick", "--abort")
}
