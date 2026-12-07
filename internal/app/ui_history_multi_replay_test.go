package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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
