package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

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
			got := multiReplayFeasible(commits, head, tc.state, tc.busy, tc.selected)
			if !slices.Equal(got.pickOrder, tc.want.pickOrder) {
				t.Errorf("pickOrder = %v, want %v (oldest first)", got.pickOrder, tc.want.pickOrder)
			}
			if !slices.Equal(got.revertOrder, tc.want.revertOrder) {
				t.Errorf("revertOrder = %v, want %v (newest first)", got.revertOrder, tc.want.revertOrder)
			}
			if got.pick != tc.want.pick {
				t.Errorf("pick = %v, want %v", got.pick, tc.want.pick)
			}
			if got.revert != tc.want.revert {
				t.Errorf("revert = %v, want %v", got.revert, tc.want.revert)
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
		got := multiReplayFeasible(rows, c5, "", false, []string{merge, c5})
		if got.pick || got.revert {
			t.Errorf("pick=%v revert=%v, want both disabled with the merge selected", got.pick, got.revert)
		}
	})

	t.Run("a merge below the selection does not matter", func(t *testing.T) {
		// One more commit on top so the pair above the merge excludes HEAD.
		rows3, chain3, _, _ := multiMergeCommits(3, 3)
		t4, t5, t6 := chain3[3], chain3[4], chain3[5]
		got := multiReplayFeasible(rows3, t6, "", false, []string{t4, t5})
		if !got.pick || !got.revert {
			t.Errorf("pick=%v revert=%v, want both offered for the pair above the merge", got.pick, got.revert)
		}
		if !slices.Equal(got.pickOrder, []string{t4, t5}) {
			t.Errorf("pickOrder = %v, want %v", got.pickOrder, []string{t4, t5})
		}
	})

	t.Run("a side-branch commit off the first-parent chain stays offered", func(t *testing.T) {
		got := multiReplayFeasible(rows, c5, "", false, []string{c2, side})
		if !got.pick || !got.revert {
			t.Errorf("pick=%v revert=%v, want both offered for a cross-branch pair", got.pick, got.revert)
		}
	})

	t.Run("loaded rows missing one chosen commit disable both", func(t *testing.T) {
		loaded := rows[:3]
		got := multiReplayFeasible(loaded, c5, "", false, []string{c2, c4})
		if got.pick || got.revert {
			t.Errorf("pick=%v revert=%v, want both disabled when a chosen commit is not loaded", got.pick, got.revert)
		}
		if len(got.pickOrder) != 0 || len(got.revertOrder) != 0 {
			t.Errorf("orders = %v / %v, want empty when the answer is impossible", got.pickOrder, got.revertOrder)
		}
	})
}

// --- menu items ---

// openMultiReplay selects the commits through real clicks, right-clicks the
// first of them and chooses the replay item through the real menu path.
func openMultiReplay(t *testing.T, h *testHarness, hashes []string, subjects []string, kind string) {
	t.Helper()
	multiSelectRows(t, h, hashes, subjects)
	row := commitRowLabel(hashes[0], subjects[0])
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	item := replayMenuItem(len(hashes), kind)
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q: %v; menu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// replayMenuItem is the multi-commit replay menu label of the count and kind.
func replayMenuItem(n int, kind string) string {
	if kind == "revert" {
		return fmt.Sprintf("Revert %d Commits…", n)
	}
	return fmt.Sprintf("Cherry-pick %d Commits…", n)
}

// The multi-commit replay items sit on top of the menu after the rewrite
// items and before the separator: Squash, Drop, Cherry-pick, Revert, the
// separator, then the single-commit items. The count in their labels follows
// the selection size.
func TestMultiReplayMenuItemPositions(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-menu-pos", "m two", "m three", "m four", "m five")
	c2, c3 := chain[1], chain[2]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	multiSelectRows(t, h, []string{c3, c2}, []string{"m three", "m two"})
	if err := h.ui.RightClick(commitRowLabel(c3, "m three")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	menu := h.ui.Menu()
	if len(menu) < 6 {
		t.Fatalf("menu %q too short for the multi-commit items", menu)
	}
	want := []string{"Squash 2 Commits…", "Drop 2 Commits…", "Cherry-pick 2 Commits…", "Revert 2 Commits…", "-", "Checkout Commit…"}
	if !slices.Equal(menu[:6], want) {
		t.Fatalf("menu top = %q, want %q", menu[:min(8, len(menu))], want)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Choosing the cherry-pick item captures the selection oldest first — the
// execution order — and the revert choice captures it newest first, each
// independent of the order the rows were clicked in.
func TestMultiReplayMenuChooseCapturesOrder(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-menu-capture", "m two", "m three", "m four", "m five")
	c2, c3, c4 := chain[1], chain[2], chain[3]
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	// Click newest first so only the ordering rule can explain the capture.
	multiSelectRows(t, h, []string{c4, c3, c2}, []string{"m four", "m three", "m two"})

	if err := h.ui.RightClick(commitRowLabel(c3, "m three")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Cherry-pick 3 Commits…"); err != nil {
		t.Fatalf("choose Cherry-pick 3 Commits…: %v; menu=%q", err, h.ui.Menu())
	}
	st := commitReplayUI(h.app)
	if st.replayKind != "cherry-pick" {
		t.Fatalf("captured kind = %q, want cherry-pick", st.replayKind)
	}
	var got []string
	for _, cm := range st.replayMany {
		got = append(got, cm.Hash)
	}
	if want := []string{c2, c3, c4}; !slices.Equal(got, want) {
		t.Fatalf("cherry-pick capture = %v, want oldest first %v", got, want)
	}
	if st.replayExpectedHead != head {
		t.Fatalf("captured HEAD = %q, want %q", st.replayExpectedHead, head)
	}
	if st.replayExpectedBranch != "main" {
		t.Fatalf("captured branch = %q, want main", st.replayExpectedBranch)
	}
	// The captured commits are clones: mutating the snapshot's rows later can
	// never rewrite what the dialog shows or submits.
	for _, cm := range st.replayMany {
		if cm.Subject == "" {
			t.Fatalf("captured commit %s lost its subject", cm.Hash)
		}
	}
	commitReplayUI(h.app).clearReplayDraft()
	h.ui.Frame()

	multiSelectRows(t, h, []string{c4, c3, c2}, []string{"m four", "m three", "m two"})
	if err := h.ui.RightClick(commitRowLabel(c2, "m two")); err != nil {
		t.Fatalf("right-click selected row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Revert 3 Commits…"); err != nil {
		t.Fatalf("choose Revert 3 Commits…: %v; menu=%q", err, h.ui.Menu())
	}
	st = commitReplayUI(h.app)
	if st.replayKind != "revert" {
		t.Fatalf("captured kind = %q, want revert", st.replayKind)
	}
	got = nil
	for _, cm := range st.replayMany {
		got = append(got, cm.Hash)
	}
	if want := []string{c4, c3, c2}; !slices.Equal(got, want) {
		t.Fatalf("revert capture = %v, want newest first %v", got, want)
	}
	commitReplayUI(h.app).clearReplayDraft()
	h.ui.Frame()
}

// The menu-level disabled states mirror the replay feasibility rules: a
// merge commit inside the selection disables both items, HEAD inside the
// selection disables cherry-pick alone while revert stays offered, and an
// operation in progress disables both.
func TestMultiReplayMenuDisabledStates(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-menu-disabled", "m two", "m three", "m four", "m five")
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

	// HEAD inside the selection: cherry-pick disables, revert stays offered.
	multiSelectRows(t, h, []string{c4, c5}, []string{"m four", "m five"})
	rightClick(c4, "m four")
	if err := chooseErr("Cherry-pick 2 Commits…"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing cherry-pick with HEAD selected = %v, want a disabled error", err)
	}
	rightClick(c4, "m four")
	if err := chooseErr("Revert 2 Commits…"); err != nil {
		t.Fatalf("choosing revert with HEAD selected = %v, want offered", err)
	}
	commitReplayUI(h.app).clearReplayDraft()
	h.ui.Frame()

	// A merge commit inside the selection disables both. The merge lands on
	// top of the chain tip so the loaded rows carry it.
	repo.Git("checkout", "-qb", "side", c2)
	repo.WriteFile("side.txt", "side\n")
	repo.Git("add", "--", "side.txt")
	repo.Git("commit", "-m", "side commit")
	repo.Checkout("main")
	repo.Git("merge", "--no-ff", "-m", "merge side", "side")
	mergeHash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	h.app.session.Reload()
	h.drain()
	clickCommitRow(t, h, c3, "m three")
	h.drain()
	cmdClickCommitRow(t, h, mergeHash, "merge side")
	h.ui.Frame()
	h.drain()
	for _, item := range []string{"Cherry-pick 2 Commits…", "Revert 2 Commits…"} {
		rightClick(mergeHash, "merge side")
		if err := chooseErr(item); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q with a merge selected = %v, want a disabled error", item, err)
		}
	}

	// A conflicting cherry-pick in progress disables both.
	repo.Git("checkout", "-qb", "other", c2)
	repo.WriteFile("conflict.txt", "one\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "conflict one")
	sideHash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Checkout("main")
	repo.WriteFile("conflict.txt", "two\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "conflict two")
	if out, err := tryGitCommand(repo.Path(), "cherry-pick", sideHash); err == nil {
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
	for _, item := range []string{"Cherry-pick 2 Commits…", "Revert 2 Commits…"} {
		rightClick(c2, "m two")
		if err := chooseErr(item); err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q during an operation = %v, want a disabled error", item, err)
		}
	}
	repo.Git("cherry-pick", "--abort")
}

// --- dialog ---

// dialogRowY returns the Y positions of the commit subjects rendered inside
// the open dialog, in execution order per subject. The History rows carry
// the same subjects behind the dialog, so only the nodes inside the
// dialog's own bounds count.
func dialogRowY(t *testing.T, h *testHarness, subjects []string) []float32 {
	t.Helper()
	dlg, ok := h.ui.AccessByRole(ui.RoleDialog, "")
	if !ok {
		t.Fatalf("no dialog in the access tree; texts=%q", h.ui.Texts())
	}
	out := make([]float32, 0, len(subjects))
	for _, subject := range subjects {
		found := false
		for _, a := range h.ui.AccessAll() {
			if a.Name != subject {
				continue
			}
			cy := a.Bounds.Y + a.Bounds.H/2
			if cy >= dlg.Bounds.Y && cy <= dlg.Bounds.Y+dlg.Bounds.H {
				out = append(out, a.Bounds.Y)
				found = true
			}
		}
		if !found {
			t.Fatalf("commit row %q missing inside the dialog; texts=%q", subject, h.ui.Texts())
		}
	}
	return out
}

// The cherry-pick dialog of several commits titles itself with the count,
// lists the commits in the execution order — oldest first — under a Commits
// heading, keeps the commit and -x checkboxes at their defaults, offers no
// mainline parent group, and centers its buttons inside the dialog.
func TestMultiReplayDialogCherryPickContents(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-dialog-pick", "m two", "m three", "m four", "m five")
	c2, c3, c4 := chain[1], chain[2], chain[3]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{c4, c3, c2}, []string{"m four", "m three", "m two"}, "cherry-pick")

	if !hasExactText(h.ui, "Cherry-pick 3 Commits") {
		t.Fatalf("dialog title missing; texts=%q", h.ui.Texts())
	}
	if !hasExactText(h.ui, "Commits:") {
		t.Fatalf("commits heading missing; texts=%q", h.ui.Texts())
	}
	ys := dialogRowY(t, h, []string{"m two", "m three", "m four"})
	if !(ys[0] < ys[1] && ys[1] < ys[2]) {
		t.Fatalf("commit rows not oldest first: %v", ys)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleRadio, "Parent 1"); ok {
		t.Fatal("mainline parent group rendered for a multi-commit replay")
	}
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Commit the changes"); !ok || !box.Checked {
		t.Fatalf("Commit the changes = %+v found=%v, want present and checked", box, ok)
	}
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Append origin commit SHA (-x)"); !ok || box.Checked {
		t.Fatalf("Append origin commit SHA (-x) = %+v found=%v, want present and unchecked", box, ok)
	}
	assertDialogLayout(t, h, "Cancel", "Confirm Cherry-pick")
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// The revert dialog of several commits lists them newest first — the order
// the reversals apply in — and hides the cherry-pick-only -x checkbox.
func TestMultiReplayDialogRevertContents(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-dialog-revert", "m two", "m three", "m four", "m five")
	c2, c3, c4 := chain[1], chain[2], chain[3]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{c2, c3, c4}, []string{"m two", "m three", "m four"}, "revert")

	if !hasExactText(h.ui, "Revert 3 Commits") {
		t.Fatalf("dialog title missing; texts=%q", h.ui.Texts())
	}
	ys := dialogRowY(t, h, []string{"m two", "m three", "m four"})
	if !(ys[2] < ys[1] && ys[1] < ys[0]) {
		t.Fatalf("commit rows not newest first: %v", ys)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Append origin commit SHA (-x)"); ok {
		t.Fatal("revert dialog shows the cherry-pick-only -x checkbox")
	}
	assertDialogLayout(t, h, "Cancel", "Confirm Revert")
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// A selection of many more commits than fit caps the commit list in a scroll
// view instead of growing the dialog off the window: the scroll node's
// height stays bounded well below the window while every row still renders.
func TestMultiReplayDialogCommitListScrolls(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-dialog-scroll",
		"m 02", "m 03", "m 04", "m 05", "m 06", "m 07", "m 08", "m 09", "m 10", "m 11")
	subjects := make([]string, 0, len(chain)-2)
	var hashes []string
	// Nine rows, the tip excluded: picking HEAD onto itself is never offered.
	for i := 1; i < len(chain)-1; i++ {
		hashes = append(hashes, chain[i])
		subjects = append(subjects, fmt.Sprintf("m %02d", i+1))
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, hashes, subjects, "cherry-pick")

	dlg, ok := h.ui.AccessByRole(ui.RoleDialog, "")
	if !ok {
		t.Fatalf("no dialog in the access tree; texts=%q", h.ui.Texts())
	}
	scrolled := false
	for _, a := range h.ui.AccessAll() {
		if a.Role != ui.RoleScroll {
			continue
		}
		cy := a.Bounds.Y + a.Bounds.H/2
		if cy >= dlg.Bounds.Y && cy <= dlg.Bounds.Y+dlg.Bounds.H {
			scrolled = true
			if a.Bounds.H > 170 {
				t.Fatalf("commit list scroll height = %v, want capped near 160pt", a.Bounds.H)
			}
		}
	}
	if !scrolled {
		t.Fatalf("commit list scroll node missing inside the dialog; texts=%q", h.ui.Texts())
	}
	// The first and the last row both render inside the dialog: capping the
	// scroll must not drop rows of the list.
	ys := dialogRowY(t, h, []string{subjects[0], subjects[len(subjects)-1]})
	if !(ys[0] < ys[1]) {
		t.Fatalf("commit rows not oldest first: %v", ys)
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// Canceling the multi-commit dialog — however far the draft was driven —
// writes nothing and clears the draft, so reopening starts at the defaults.
func TestMultiReplayDialogCancelLeavesRepositoryUntouched(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-dialog-cancel", "m two", "m three", "m four")
	c2, c3 := chain[1], chain[2]
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{c2, c3}, []string{"m two", "m three"}, "cherry-pick")

	if err := h.ui.Click("Append origin commit SHA (-x)"); err != nil {
		t.Fatalf("tick -x checkbox: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Commit the changes"); err != nil {
		t.Fatalf("untick Commit the changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()

	if hasExactText(h.ui, "Cherry-pick 2 Commits") {
		t.Fatal("dialog still open after Cancel")
	}
	st := commitReplayUI(h.app)
	if len(st.replayMany) != 0 {
		t.Fatalf("replayMany survived Cancel: %v", st.replayMany)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD moved by a canceled dialog: %q, want %q", got, head)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("canceled dialog dirtied the working tree: %q", out)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Cancel produced an action error: %v", err)
	}

	// Reopening starts from a clean draft: committed and not recording origin.
	openMultiReplay(t, h, []string{c2, c3}, []string{"m two", "m three"}, "cherry-pick")
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Commit the changes"); !ok || !box.Checked {
		t.Fatalf("Commit the changes after reopen = %+v found=%v, want the checked default", box, ok)
	}
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Append origin commit SHA (-x)"); !ok || box.Checked {
		t.Fatalf("-x checkbox after reopen = %+v found=%v, want the unchecked default", box, ok)
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel again: %v", err)
	}
	h.ui.Frame()
}

// Switching the repository closes an open multi-commit replay dialog and
// clears the captured commits: they belong to the repository that is gone,
// and a late dialog must never open over the new one.
func TestMultiReplayDialogClosesOnRepoSwitch(t *testing.T) {
	repoA, chainA := multiChainRepo(t, "hmr-switch-a", "m two", "m three", "m four")
	c2, c3 := chainA[1], chainA[2]
	repoB := newGitRepo(t, "hmr-switch-b")
	repoB.CommitFile("b.txt", "b\n", "commit in beta")

	h := newTestApp(t, repoB.StoreRepo())
	openHistoryPage(t, h, repoA.StoreRepo())
	openMultiReplay(t, h, []string{c2, c3}, []string{"m two", "m three"}, "cherry-pick")
	if !hasExactText(h.ui, "Cherry-pick 2 Commits") {
		t.Fatalf("dialog did not open; texts=%q", h.ui.Texts())
	}

	saved, ok := h.store.Get(h.store.Repos()[0].ID)
	if !ok {
		t.Fatal("seeded repository missing from the store")
	}
	h.app.openRepo(saved)
	h.ui.Frame()
	h.drain()

	st := commitReplayUI(h.app)
	if st.replayOpen {
		t.Fatal("replay dialog still open after the repository switch")
	}
	if len(st.replayMany) != 0 {
		t.Fatalf("replayMany survived the switch: %v", st.replayMany)
	}
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History after switch: %v", err)
	}
	h.ui.Frame()
	if hasExactText(h.ui, "Cherry-pick 2 Commits") {
		t.Fatal("replay dialog rendered again after the repository switch")
	}
}

// --- execution and guards ---

// multiPickSideFixture builds the divergent history the multi-pick tests
// use: base seeds f.txt on main, the side branch adds s1.txt, rewrites
// f.txt and adds s3.txt in three commits, and main adds tip.txt on its own
// — every pick applies cleanly because only the f.txt rewrite touches a
// shared file and main never edits it. Returns the side commits oldest
// first and main's tip.
func multiPickSideFixture(t *testing.T, repo *gitRepoFixture) (side []string, tip string) {
	t.Helper()
	repo.CommitFile("f.txt", "line\n", "base commit")
	repo.CreateBranch("side")
	repo.Checkout("side")
	s1 := repo.CommitFile("s1.txt", "side one\n", "s1 add file")
	repo.WriteFile("f.txt", "side line\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "s2 rewrite f")
	s2 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	s3 := repo.CommitFile("s3.txt", "side three\n", "s3 add file")
	repo.Checkout("main")
	tip = repo.CommitFile("tip.txt", "tip\n", "add tip file")
	return []string{s1, s2, s3}, tip
}

// Cherry-picking three selected commits applies them oldest first: the log
// reads back in the reverse order, every diff lands byte-exact, and the
// dialog closes with no operation left behind.
func TestMultiReplayCherryPickThreeCommits(t *testing.T) {
	repo := newGitRepo(t, "hmr-pick-three")
	side, tip := multiPickSideFixture(t, repo)
	s1, s2, s3 := side[0], side[1], side[2]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{s3, s1, s2}, []string{"s3 add file", "s1 add file", "s2 rewrite f"}, "cherry-pick")
	if !hasExactText(h.ui, "Cherry-pick 3 Commits") {
		t.Fatalf("dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi cherry-pick failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"s3 add file", "s2 rewrite f", "s1 add file", "add tip file", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after multi cherry-pick = %v, want %v", subjects, want)
	}
	// Each pick replays its own diff exactly.
	for i, src := range side {
		landed := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD~"+fmt.Sprint(2-i))
		if got, want := repo.Git("diff", landed+"^", landed), repo.Git("diff", src+"^", src); got != want {
			t.Fatalf("landed diff of %s differs:\ngot  %q\nwant %q", src, got, want)
		}
	}
	// HEAD is not any of the original side commits: they are new commits.
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head == s3 || head == tip {
		t.Fatalf("HEAD after multi cherry-pick = %q, want a new commit", head)
	}
	assertFileBytes(t, repo, "s1.txt", "side one\n")
	assertFileBytes(t, repo, "s3.txt", "side three\n")
	assertFileBytes(t, repo, "f.txt", "side line\n")
	assertFileBytes(t, repo, "tip.txt", "tip\n")
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after clean multi cherry-pick = %q, want empty", got)
	}
	bannerGone(t, h)
}

// Reverting two selected commits applies the reversals newest first: the
// backouts land in that order and the content returns to what preceded the
// reverted range.
func TestMultiReplayRevertTwoCommits(t *testing.T) {
	repo := newGitRepo(t, "hmr-revert-two")
	repo.CommitFile("f.txt", "v0\n", "c0 v0")
	repo.WriteFile("f.txt", "v1\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "c1 v1")
	repo.WriteFile("f.txt", "v2\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "c2 v2")
	c2 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("f.txt", "v3\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "c3 v3")
	c3 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{c2, c3}, []string{"c2 v2", "c3 v3"}, "revert")
	if !hasExactText(h.ui, "Revert 2 Commits") {
		t.Fatalf("dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Revert"); err != nil {
		t.Fatalf("click Confirm Revert: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi revert failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{`Revert "c2 v2"`, `Revert "c3 v3"`, "c3 v3", "c2 v2", "c1 v1", "c0 v0"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after multi revert = %v, want %v", subjects, want)
	}
	assertFileBytes(t, repo, "f.txt", "v1\n")
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after clean multi revert = %q, want empty", got)
	}
	bannerGone(t, h)
}

// Unchecking Commit the changes applies every selected diff to the index
// and the working tree without committing: HEAD stays put and the files of
// both commits sit staged.
func TestMultiReplayCherryPickNoCommitStagesAll(t *testing.T) {
	repo := newGitRepo(t, "hmr-pick-nocommit")
	side, tip := multiPickSideFixture(t, repo)
	s1, s2 := side[0], side[1]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "cherry-pick")
	if err := h.ui.Click("Commit the changes"); err != nil {
		t.Fatalf("untick Commit the changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi cherry-pick --no-commit failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved by --no-commit picks: %q, want %q", head, tip)
	}
	staged := gitOutTrim(t, repo.Path(), "diff", "--cached", "--name-only")
	for _, rel := range []string{"s1.txt", "f.txt"} {
		if !strings.Contains(staged, rel) {
			t.Fatalf("staged after --no-commit picks = %q, want %s inside", staged, rel)
		}
	}
	assertFileBytes(t, repo, "s1.txt", "side one\n")
	assertFileBytes(t, repo, "f.txt", "side line\n")
	if count := gitOutTrim(t, repo.Path(), "rev-list", "--count", "HEAD"); count != "2" {
		t.Fatalf("--no-commit picks created commits: count %q, want 2", count)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after --no-commit picks = %q, want empty", got)
	}
}

// The -x option of a multi-commit cherry-pick appends the origin line to
// every new commit, each naming its own original.
func TestMultiReplayCherryPickRecordOriginAll(t *testing.T) {
	repo := newGitRepo(t, "hmr-pick-x")
	side, _ := multiPickSideFixture(t, repo)
	s1, s2 := side[0], side[1]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "cherry-pick")
	if err := h.ui.Click("Append origin commit SHA (-x)"); err != nil {
		t.Fatalf("tick -x checkbox: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi cherry-pick -x failed: %v", err)
	}
	for i, src := range []string{s1, s2} {
		landed := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD~"+fmt.Sprint(1-i))
		body := repo.Git("log", "-1", "--format=%B", landed)
		if !strings.Contains(body, "(cherry picked from commit "+src+")") {
			t.Fatalf("landed commit %d body missing origin line of %s: %q", i, src, body)
		}
	}
}

// An external commit after the dialog opened moves HEAD: the guard refuses
// the multi-commit replay with the same words the single-commit guard uses,
// and neither HEAD nor the index nor a byte of the working tree moves.
func TestMultiReplayGuardHeadMoved(t *testing.T) {
	repo := newGitRepo(t, "hmr-guard-head")
	side, _ := multiPickSideFixture(t, repo)
	s1, s2 := side[0], side[1]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "cherry-pick")

	repo.WriteFile("other.txt", "other\n")
	repo.Git("add", "--", "other.txt")
	repo.Git("commit", "-m", "external commit")
	moved := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	assertRepoErrorShown(t, h, "HEAD or the current branch changed")
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != moved {
		t.Fatalf("HEAD moved by the refused replay: %q, want %q", head, moved)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "s1.txt")); err == nil {
		t.Fatal("refused replay still created s1.txt")
	}
	if out := gitOutTrim(t, repo.Path(), "diff", "--cached", "--name-only"); out != "" {
		t.Fatalf("index touched by the refused replay: %q", out)
	}
}

// Switching the branch after the dialog opened — without moving HEAD's hash
// — refuses the replay, and uncommitted tracked changes refuse it with the
// single-commit guard's own words.
func TestMultiReplayGuardBranchAndDirty(t *testing.T) {
	repo := newGitRepo(t, "hmr-guard-branch")
	side, tip := multiPickSideFixture(t, repo)
	s1, s2 := side[0], side[1]
	repo.CreateBranch("feature")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Round 1: the branch switched under the open dialog.
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "cherry-pick")
	repo.Checkout("feature")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	assertRepoErrorShown(t, h, "HEAD or the current branch changed")
	if got := gitOutTrim(t, repo.Path(), "symbolic-ref", "--short", "HEAD"); got != "feature" {
		t.Fatalf("the refused replay switched back: %q, want feature", got)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved by the refused replay: %q, want %q", head, tip)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "s1.txt")); err == nil {
		t.Fatal("refused replay still created s1.txt")
	}

	// Round 2: a staged tracked change refuses the revert.
	repo.Checkout("main")
	repo.WriteFile("tip.txt", "tip\nstaged\n")
	repo.Git("add", "--", "tip.txt")
	h.app.session.Reload()
	h.drain()
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "revert")
	if err := h.ui.Click("Confirm Revert"); err != nil {
		t.Fatalf("click Confirm Revert: %v", err)
	}
	h.drain()
	assertRepoErrorShown(t, h, "cannot revert with uncommitted local changes")
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved by the refused revert: %q, want %q", head, tip)
	}
	assertFileBytes(t, repo, "tip.txt", "tip\nstaged\n")
	if out := gitOutTrim(t, repo.Path(), "diff", "--cached", "--name-only"); !strings.Contains(out, "tip.txt") {
		t.Fatalf("staged change lost by the refused revert: %q", out)
	}
}

// An operation that starts after the dialog opened refuses the multi-commit
// replay: the replay must never stack onto the unfinished operation, and the
// conflict it would corrupt survives untouched.
func TestMultiReplayGuardOperationInProgress(t *testing.T) {
	repo := newGitRepo(t, "hmr-guard-op")
	side, tip := multiPickSideFixture(t, repo)
	s1, s2 := side[0], side[1]
	repo.CommitFile("g.txt", "main line\n", "main g")
	repo.Git("checkout", "-qb", "other", tip)
	repo.CommitFile("g.txt", "other line\n", "other g")
	other := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Checkout("main")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "cherry-pick")

	// An external actor starts a conflicting cherry-pick before the click.
	headBefore := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	if out, err := tryGitCommand(repo.Path(), "cherry-pick", other); err == nil {
		t.Fatalf("conflicting cherry-pick unexpectedly succeeded: %s", out)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD"); strings.TrimSpace(got) != other {
		t.Fatalf("fixture: no conflicting cherry-pick in progress: %q", got)
	}

	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	assertRepoErrorShown(t, h, "finish or abort it first")
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != headBefore {
		t.Fatalf("HEAD moved by the refused replay: %q, want %q", head, headBefore)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "CHERRY_PICK_HEAD"); got != other {
		t.Fatalf("operation destroyed by the refused replay: %q, want %q", got, other)
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out == "" {
		t.Fatal("conflict stages lost under the refused replay")
	}
	repo.Git("cherry-pick", "--abort")
}

// When the background guard cannot even read the repository state, the
// multi-commit replay never runs: HEAD, the index and every byte of the
// working tree are exactly as before, and the failure shows in the toolbar.
func TestMultiReplayGuardStatusFailure(t *testing.T) {
	repo := newGitRepo(t, "hmr-guard-status")
	side, tip := multiPickSideFixture(t, repo)
	s1, s2 := side[0], side[1]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiReplay(t, h, []string{s1, s2}, []string{"s1 add file", "s2 rewrite f"}, "cherry-pick")

	installFailFirstExecutor(t, h, isStatusCommand, errors.New("injected status failure"))
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	assertRepoErrorShown(t, h, "reading the repository state failed")
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved after a failed status read: %q, want %q", head, tip)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "s1.txt")); err == nil {
		t.Fatal("cherry-pick ran despite the failed status read")
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree touched after a failed status read: %q", out)
	}
	if count := gitOutTrim(t, repo.Path(), "rev-list", "--count", "HEAD"); count != "2" {
		t.Fatalf("commit count after failed status read = %q, want 2", count)
	}
}

// A target commit that no longer exists refuses the write before Git runs —
// driven directly at the guard because no UI path can capture a commit that
// is not in the loaded rows — and the refusal names it exactly as the
// single-commit guard does. Every other target checked before it still
// survives uncommitted: no partial replay ever started.
func TestMultiReplayGuardTargetMissing(t *testing.T) {
	repo := newGitRepo(t, "hmr-guard-missing")
	side, tip := multiPickSideFixture(t, repo)
	s1, s2, s3 := side[0], side[1], side[2]
	gone := strings.Repeat("f", len(s1))

	live := git.New(&git.LocalExecutor{Dir: repo.Path()})
	err := ops.ReplayManyWithGuard(live, "cherry-pick", tip, "main", []string{s1, gone, s3}, git.ReplayOptions{})
	if err == nil || !strings.Contains(err.Error(), "the target commit "+gone+" no longer exists") {
		t.Fatalf("guarded replay with a missing target = %v, want a no-longer-exists refusal", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved by the refused replay: %q, want %q", head, tip)
	}
	if count := gitOutTrim(t, repo.Path(), "rev-list", "--count", "HEAD"); count != "2" {
		t.Fatalf("the refused replay committed before the missing target: count %q, want 2", count)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "s1.txt")); err == nil {
		t.Fatal("the refused replay applied the targets before the missing one")
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree touched by the refused replay: %q", out)
	}

	// Revert answers the same refusal for a missing target.
	err = ops.ReplayManyWithGuard(live, "revert", tip, "main", []string{s2, gone}, git.ReplayOptions{})
	if err == nil || !strings.Contains(err.Error(), "the target commit "+gone+" no longer exists") {
		t.Fatalf("guarded revert with a missing target = %v, want a no-longer-exists refusal", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved by the refused revert: %q, want %q", head, tip)
	}
}

// --- conflicts ---

// multiPickConflictFixture builds the conflict history: base seeds f.txt on
// main, the side branch adds s1.txt, rewrites f.txt and adds s3.txt, and
// main rewrites f.txt its own way — the middle pick always conflicts, the
// other two apply cleanly. Returns the side commits oldest first and main's
// tip.
func multiPickConflictFixture(t *testing.T, repo *gitRepoFixture) (side []string, tip string) {
	t.Helper()
	repo.CommitFile("f.txt", "line\n", "base commit")
	repo.CreateBranch("side")
	repo.Checkout("side")
	s1 := repo.CommitFile("s1.txt", "side one\n", "s1 add file")
	repo.WriteFile("f.txt", "picked\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "s2 rewrite f")
	s2 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	s3 := repo.CommitFile("s3.txt", "side three\n", "s3 add file")
	repo.Checkout("main")
	repo.WriteFile("f.txt", "diverged\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "main diverges")
	tip = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return []string{s1, s2, s3}, tip
}

// triggerMultiPickConflict cherry-picks the three side commits through the
// real UI entry: the first applies, the second conflicts in f.txt, and the
// banner takes over with Continue disabled and the third commit still
// waiting in the sequence.
func triggerMultiPickConflict(t *testing.T, h *testHarness, repo *gitRepoFixture, side []string) {
	t.Helper()
	openMultiReplay(t, h, side, []string{"s1 add file", "s2 rewrite f", "s3 add file"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	st := h.app.session.Snapshot().Status
	if st.State != "cherry-pick" {
		t.Fatalf("state after conflicting multi cherry-pick = %q, want cherry-pick", st.State)
	}
	if !st.Conflicted() {
		t.Fatalf("fixture: the middle pick did not conflict: %+v", st)
	}
	if st.Operation != side[1] {
		t.Fatalf("operation target = %q, want the middle commit %q", st.Operation, side[1])
	}
	if !hasExactText(h.ui, "Cherry-pick in progress. Resolve conflicts and stage the files to continue, or abort.") {
		t.Fatalf("conflict banner copy missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Continue Operation"); !ok || !btn.Disabled {
		t.Fatalf("Continue Operation = %+v found=%v, want present and disabled during conflict", btn, ok)
	}
	// The first pick already committed before the conflict stopped the rest.
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "s1 add file" {
		t.Fatalf("first pick missing before the conflict: subject %q", subject)
	}
}

// Resolving the conflict and continuing finishes the whole sequence: the
// middle commit lands with its own message and the resolution bytes, and the
// third commit applies on top — the sequencer never needed another click.
func TestMultiReplayConflictContinueFinishesRest(t *testing.T) {
	repo := newGitRepo(t, "hmr-conflict-continue")
	side, _ := multiPickConflictFixture(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	triggerMultiPickConflict(t, h, repo, side)

	repo.WriteFile("f.txt", "resolved\n")
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Mark Resolved f.txt"); err != nil {
		t.Fatalf("click Mark Resolved f.txt: %v", err)
	}
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Continue Operation"); !ok || btn.Disabled {
		t.Fatalf("Continue Operation after staging = %+v found=%v, want enabled", btn, ok)
	}
	if err := h.ui.Click("Continue Operation"); err != nil {
		t.Fatalf("click Continue Operation: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("continue of the multi cherry-pick failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"s3 add file", "s2 rewrite f", "s1 add file", "main diverges", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after continue = %v, want %v", subjects, want)
	}
	assertFileBytes(t, repo, "f.txt", "resolved\n")
	assertFileBytes(t, repo, "s3.txt", "side three\n")
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after continue = %q, want empty", got)
	}
	bannerGone(t, h)
}

// Skipping the conflicted commit drops it alone: the sequence goes on, the
// third commit still applies, and no trace of the middle one's diff
// survives — the file keeps main's own bytes.
func TestMultiReplayConflictSkipContinuesRest(t *testing.T) {
	repo := newGitRepo(t, "hmr-conflict-skip")
	side, _ := multiPickConflictFixture(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	triggerMultiPickConflict(t, h, repo, side)

	if err := h.ui.Click("Skip Commit"); err != nil {
		t.Fatalf("click Skip Commit: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("skip of the conflicted pick failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"s3 add file", "s1 add file", "main diverges", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after skip = %v, want %v", subjects, want)
	}
	assertFileBytes(t, repo, "f.txt", "diverged\n")
	assertFileBytes(t, repo, "s1.txt", "side one\n")
	assertFileBytes(t, repo, "s3.txt", "side three\n")
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after skip = %q, want empty", got)
	}
	bannerGone(t, h)
}

// Aborting the conflicted sequence returns the repository to exactly the
// pre-pick state: the first commit's pick is undone with the rest, HEAD sits
// where it did before the dialog ran, and the working tree is clean.
func TestMultiReplayConflictAbortRestoresHead(t *testing.T) {
	repo := newGitRepo(t, "hmr-conflict-abort")
	side, tip := multiPickConflictFixture(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	triggerMultiPickConflict(t, h, repo, side)

	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("abort of the multi cherry-pick failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after abort = %q, want pre-pick %q", head, tip)
	}
	assertFileBytes(t, repo, "f.txt", "diverged\n")
	if _, err := os.Stat(filepath.Join(repo.Path(), "s1.txt")); err == nil {
		t.Fatal("the first pick survived the abort")
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "s3.txt")); err == nil {
		t.Fatal("the third pick survived the abort")
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree dirty after abort: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after abort = %q, want empty", got)
	}
	bannerGone(t, h)
}

// A multi-commit revert hits its conflict the same way: reverting two
// non-consecutive edits of the same line reverses the newer one cleanly and
// then conflicts inside the older one, because its base content no longer
// matches. Aborting returns the repository to before the whole sequence —
// the first reversal is undone with it.
func TestMultiReplayRevertConflictAbortRestoresHead(t *testing.T) {
	repo := newGitRepo(t, "hmr-revert-conflict")
	repo.CommitFile("f.txt", "v0\n", "c0 v0")
	repo.WriteFile("f.txt", "v1\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "c1 v1")
	c1 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("f.txt", "v2\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "c2 v2")
	repo.WriteFile("f.txt", "v3\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "c3 v3")
	c3 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	tip := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	// Non-consecutive selection c3 + c1: the c3 reversal applies cleanly and
	// the c1 reversal then conflicts, its base v1 no longer matching.
	openMultiReplay(t, h, []string{c3, c1}, []string{"c3 v3", "c1 v1"}, "revert")
	if err := h.ui.Click("Confirm Revert"); err != nil {
		t.Fatalf("click Confirm Revert: %v", err)
	}
	h.drain()

	st := h.app.session.Snapshot().Status
	if st.State != "revert" {
		t.Fatalf("state after conflicting multi revert = %q, want revert", st.State)
	}
	if !st.Conflicted() {
		t.Fatalf("fixture: the c1 reversal did not conflict: %+v", st)
	}
	if st.Operation != c1 {
		t.Fatalf("operation target = %q, want %q", st.Operation, c1)
	}
	if !hasExactText(h.ui, "Revert in progress. Resolve conflicts and stage the files to continue, or abort.") {
		t.Fatalf("revert conflict banner copy missing; texts=%q", h.ui.Texts())
	}
	// The c3 reversal already committed before the conflict stopped the rest.
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != `Revert "c3 v3"` {
		t.Fatalf("first reversal missing before the conflict: subject %q", subject)
	}

	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Abort revert?") {
		t.Fatalf("revert abort title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("abort of the multi revert failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after revert abort = %q, want pre-revert %q", head, tip)
	}
	assertFileBytes(t, repo, "f.txt", "v3\n")
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree dirty after revert abort: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after revert abort = %q, want empty", got)
	}
	bannerGone(t, h)
}

// Cherry-picking ancestors already in HEAD's history stops on an empty
// commit with the operation banner offering Skip and Abort: skipping walks
// past each empty pick (and applies any non-empty pick that follows), while
// aborting restores HEAD, the index and every working-tree file byte-exact.
func TestMultiReplayEmptyAncestorCherryPickRecoverable(t *testing.T) {
	repo, chain := multiChainRepo(t, "hmr-empty-ancestors", "m two", "m three", "m four", "m five")
	c2, c3 := chain[1], chain[2]
	tip := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	treeBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD^{tree}")
	wantFiles := map[string]string{
		"base.txt": "base\n",
		"f1.txt":   "m two\n",
		"f2.txt":   "m three\n",
		"f3.txt":   "m four\n",
		"f4.txt":   "m five\n",
	}
	assertUntouched := func(stage string) {
		t.Helper()
		if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
			t.Fatalf("HEAD after %s = %q, want %q", stage, head, tip)
		}
		if tree := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD^{tree}"); tree != treeBefore {
			t.Fatalf("HEAD tree after %s = %q, want %q", stage, tree, treeBefore)
		}
		if out := gitOutTrim(t, repo.Path(), "diff", "--cached"); out != "" {
			t.Fatalf("index dirty after %s: %q", stage, out)
		}
		if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
			t.Fatalf("working tree dirty after %s: %q", stage, out)
		}
		for rel, content := range wantFiles {
			assertFileBytes(t, repo, rel, content)
		}
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Round 1: pick two ancestors of HEAD (excluding HEAD) and recover via Skip.
	openMultiReplay(t, h, []string{c2, c3}, []string{"m two", "m three"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	st := h.app.session.Snapshot().Status
	if st.State != "cherry-pick" || st.Operation != c2 || st.Conflicted() {
		t.Fatalf("after empty pick: State=%q Operation=%q Conflicted=%v, want cherry-pick / %q / false", st.State, st.Operation, st.Conflicted(), c2)
	}
	if err := h.app.session.ActionErr(); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("action error after empty pick = %v, want empty cherry-pick message", err)
	}
	if !hasExactText(h.ui, "Cherry-pick in progress.") {
		t.Fatalf("operation banner text missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Skip Commit"); !ok || btn.Disabled {
		t.Fatalf("Skip Commit = %+v found=%v, want enabled", btn, ok)
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Abort Operation"); !ok || btn.Disabled {
		t.Fatalf("Abort Operation = %+v found=%v, want enabled", btn, ok)
	}

	// First Skip discards c2 and stops on empty c3.
	if err := h.ui.Click("Skip Commit"); err != nil {
		t.Fatalf("click Skip Commit (1): %v", err)
	}
	h.drain()
	st = h.app.session.Snapshot().Status
	if st.State != "cherry-pick" || st.Operation != c3 || st.Conflicted() {
		t.Fatalf("after first skip: State=%q Operation=%q Conflicted=%v, want cherry-pick / %q / false", st.State, st.Operation, st.Conflicted(), c3)
	}
	if !hasExactText(h.ui, "Cherry-pick in progress.") {
		t.Fatalf("operation banner missing after first skip; texts=%q", h.ui.Texts())
	}

	// Second Skip discards c3 and ends the sequence cleanly.
	if err := h.ui.Click("Skip Commit"); err != nil {
		t.Fatalf("click Skip Commit (2): %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("second skip failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after second skip = %q, want empty", got)
	}
	bannerGone(t, h)
	assertUntouched("skipping both ancestors")

	// Round 2: pick the same two ancestors again and recover via Abort.
	openMultiReplay(t, h, []string{c2, c3}, []string{"m two", "m three"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick (abort): %v", err)
	}
	h.drain()
	if st := h.app.session.Snapshot().Status; st.State != "cherry-pick" || st.Operation != c2 {
		t.Fatalf("abort round setup: State=%q Operation=%q, want cherry-pick / %q", st.State, st.Operation, c2)
	}
	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Abort cherry-pick?") {
		t.Fatalf("abort confirmation title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("abort of empty multi cherry-pick failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after abort = %q, want empty", got)
	}
	bannerGone(t, h)
	assertUntouched("aborting empty picks")

	// Round 3: an ancestor followed by a non-ancestor commit (branched from c3
	// so c2 is strictly older in every DAG ordering) stops on empty c2; a
	// single Skip discards c2 and applies the side commit cleanly.
	repo.Git("checkout", "-qb", "side", c3)
	s1 := repo.CommitFile("side.txt", "side payload\n", "side add")
	repo.Checkout("main")
	h.app.session.Reload()
	h.drain()
	openMultiReplay(t, h, []string{c2, s1}, []string{"m two", "side add"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick (mixed): %v", err)
	}
	h.drain()
	if st := h.app.session.Snapshot().Status; st.State != "cherry-pick" || st.Operation != c2 {
		t.Fatalf("mixed empty pick: State=%q Operation=%q, want cherry-pick / %q", st.State, st.Operation, c2)
	}
	if err := h.ui.Click("Skip Commit"); err != nil {
		t.Fatalf("click Skip Commit (mixed): %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("skipping empty ancestor before side commit failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after mixed skip = %q, want empty", got)
	}
	bannerGone(t, h)
	subjects := irLogSubjects(t, repo.Path(), "main")
	if !slices.Equal(subjects[:2], []string{"side add", "m five"}) {
		t.Fatalf("log after mixed skip = %v, want side add on top of m five", subjects)
	}
	assertFileBytes(t, repo, "side.txt", "side payload\n")
}

// --- SSH loopback ---

// remoteMultiPickSide builds the divergent side-branch fixture on the
// server: side adds s1.txt, rewrites f.txt and adds s3.txt, main adds
// tip.txt on its own. Returns the side commits oldest first.
func remoteMultiPickSide(t *testing.T, srv *sshtest.Target, dir string) []string {
	t.Helper()
	srv.WriteFile(t, dir, "f.txt", []byte("line\n"))
	srv.RunGit(t, dir, "add", "--", "f.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "base commit")
	srv.RunGit(t, dir, "checkout", "-q", "-b", "side")
	s1 := remoteCommitFile(t, srv, dir, "s1.txt", "side one\n", "s1 add file")
	srv.WriteFile(t, dir, "f.txt", []byte("side line\n"))
	srv.RunGit(t, dir, "add", "--", "f.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "s2 rewrite f")
	s2 := strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "HEAD"))
	s3 := remoteCommitFile(t, srv, dir, "s3.txt", "side three\n", "s3 add file")
	srv.RunGit(t, dir, "checkout", "-q", "main")
	remoteCommitFile(t, srv, dir, "tip.txt", "tip\n", "add tip file")
	return []string{s1, s2, s3}
}

// remoteMultiPickConflict builds the conflict fixture on the server: the
// same side branch, but main rewrites f.txt its own way so the middle pick
// conflicts. Returns the side commits oldest first and main's tip.
func remoteMultiPickConflict(t *testing.T, srv *sshtest.Target, dir string) ([]string, string) {
	t.Helper()
	srv.WriteFile(t, dir, "f.txt", []byte("line\n"))
	srv.RunGit(t, dir, "add", "--", "f.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "base commit")
	srv.RunGit(t, dir, "checkout", "-q", "-b", "side")
	s1 := remoteCommitFile(t, srv, dir, "s1.txt", "side one\n", "s1 add file")
	srv.WriteFile(t, dir, "f.txt", []byte("picked\n"))
	srv.RunGit(t, dir, "add", "--", "f.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "s2 rewrite f")
	s2 := strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "HEAD"))
	s3 := remoteCommitFile(t, srv, dir, "s3.txt", "side three\n", "s3 add file")
	srv.RunGit(t, dir, "checkout", "-q", "main")
	srv.WriteFile(t, dir, "f.txt", []byte("diverged\n"))
	srv.RunGit(t, dir, "add", "--", "f.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "main diverges")
	tip := strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "HEAD"))
	return []string{s1, s2, s3}, tip
}

// Over a real SSH connection the multi-commit cherry-pick applies the three
// selected commits oldest first on the server: the log reads back in reverse
// order, every file lands byte-exact, and no operation state survives —
// every assertion read back off the server through a second SSH channel.
func TestMultiReplayCherryPickLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	side := remoteMultiPickSide(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)
	openMultiReplay(t, h, side, []string{"s1 add file", "s2 rewrite f", "s3 add file"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH multi cherry-pick failed: %v", err)
	}
	subjects := quickRemoteSubjects(t, srv, repo.Path)
	want := []string{"s3 add file", "s2 rewrite f", "s1 add file", "add tip file", "base commit", "initial commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("remote log after multi cherry-pick = %v, want %v", subjects, want)
	}
	for rel, content := range map[string]string{"s1.txt": "side one\n", "s3.txt": "side three\n", "f.txt": "side line\n"} {
		if got := srv.ReadFile(t, repo.Path, rel); string(got) != content {
			t.Fatalf("remote %s after pick = %q, want %q", rel, string(got), content)
		}
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("remote working tree dirty after pick: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after clean multi cherry-pick = %q, want empty", got)
	}
	bannerGone(t, h)
}

// Over SSH the conflicted middle pick stops the sequence with the first
// commit already applied, and aborting through the banner returns the
// server's repository to exactly the pre-pick state.
func TestMultiReplayConflictAbortLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	side, tip := remoteMultiPickConflict(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)
	openMultiReplay(t, h, side, []string{"s1 add file", "s2 rewrite f", "s3 add file"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()

	st := h.app.session.Snapshot().Status
	if st.State != "cherry-pick" {
		t.Fatalf("state after conflicting multi cherry-pick = %q, want cherry-pick", st.State)
	}
	if !st.Conflicted() {
		t.Fatalf("fixture: the middle pick did not conflict: %+v", st)
	}
	if st.Operation != side[1] {
		t.Fatalf("operation target = %q, want the middle commit %q", st.Operation, side[1])
	}
	if subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s")); subject != "s1 add file" {
		t.Fatalf("first pick missing before the conflict: subject %q", subject)
	}
	if !hasExactText(h.ui, "Cherry-pick in progress. Resolve conflicts and stage the files to continue, or abort.") {
		t.Fatalf("conflict banner copy missing; texts=%q", h.ui.Texts())
	}

	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH abort of the multi cherry-pick failed: %v", err)
	}
	if head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); head != tip {
		t.Fatalf("remote HEAD after abort = %q, want pre-pick %q", head, tip)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "diverged\n" {
		t.Fatalf("remote f.txt after abort = %q, want diverged", string(got))
	}
	if out := srv.RunShell(t, "ls "+git.ShellQuote(repo.Path)+"/s1.txt 2>/dev/null && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("the first pick survived the abort on the server: %q", out)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("remote working tree dirty after abort: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after abort = %q, want empty", got)
	}
	bannerGone(t, h)
}
