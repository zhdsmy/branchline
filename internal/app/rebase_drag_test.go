package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/ops"
)

// --- drag helpers ---

// irDrag presses at (fromX, fromY), moves in four steps to (toX, toY) and
// releases there, the way a user drags a row across the plan list: the first
// step carries the press past the drag threshold, and every step settles a
// frame before the next event.
func irDrag(h *testHarness, fromX, fromY, toX, toY float32) {
	h.ui.Press(fromX, fromY)
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		h.ui.Move(fromX+(toX-fromX)*f, fromY+(toY-fromY)*f)
	}
	h.ui.Release(toX, toY)
}

// irSubjectRectInRow finds the bounds of the subject text inside the plan
// row whose action popup tops at selY. The rows are the only place inside
// the dialog the plan subjects render while the result preview stays
// collapsed, so the band alone disambiguates them.
func irSubjectRectInRow(t *testing.T, h *testHarness, selY float32, subject string) ui.Rect {
	t.Helper()
	for _, a := range h.ui.AccessAll() {
		if a.Name != subject {
			continue
		}
		cy := a.Bounds.Y + a.Bounds.H/2
		if cy >= selY-8 && cy <= selY+34 {
			return a.Bounds
		}
	}
	t.Fatalf("subject %q not found in the row band of y=%v; texts=%q", subject, selY, h.ui.Texts())
	return ui.Rect{}
}

// irSubjectPoint returns a point on the subject text of the plan row of
// hash: where a drag of the row begins, since the subject is part of the
// row's draggable face rather than one of its controls.
func irSubjectPoint(t *testing.T, h *testHarness, hash, subject string) (x, y float32) {
	t.Helper()
	sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "Action "+ops.IrShort(hash))
	if !ok {
		t.Fatalf("action choice of %s missing; texts=%q", ops.IrShort(hash), h.ui.Texts())
	}
	r := irSubjectRectInRow(t, h, sel.Bounds.Y, subject)
	return r.X + r.W/2, r.Y + r.H/2
}

// irSel returns the accessibility info of the action popup of the plan row
// of hash, the handle every drag target measurement shares.
func irSel(t *testing.T, h *testHarness, hash string) ui.AccessInfo {
	t.Helper()
	sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "Action "+ops.IrShort(hash))
	if !ok {
		t.Fatalf("action choice of %s missing; texts=%q", ops.IrShort(hash), h.ui.Texts())
	}
	return sel
}

// --- move-to-after pure function ---

// The insertion target of a drag drop is the hash of the display row below
// the insertion line, or empty for the line past the bottom row: the dragged
// commit lands right after that row in the execution order, and the empty
// target makes it the oldest commit of the replay. Dropping next to where
// the row already sits — right after its target, or already oldest against
// the empty target — changes nothing.
func TestInteractiveRebaseMoveRowAfter(t *testing.T) {
	rows := func() []*interactiveRebaseRow {
		return []*interactiveRebaseRow{
			{hash: "aaaaaaa1", subject: "alpha"},
			{hash: "bbbbbbb2", subject: "beta"},
			{hash: "ccccccc3", subject: "gamma"},
			{hash: "ddddddd4", subject: "delta"},
		}
	}
	hashes := func(rows []*interactiveRebaseRow) []string {
		out := make([]string, 0, len(rows))
		for _, row := range rows {
			out = append(out, row.hash)
		}
		return out
	}

	for _, tc := range []struct {
		name  string
		drag  string
		after string
		want  []string
		moved bool
	}{
		// Display index 0 is the newest commit: the insertion line before it
		// drops the dragged row so it executes right after the newest one,
		// becoming the newest itself.
		{"to the top", "aaaaaaa1", "ddddddd4", []string{"bbbbbbb2", "ccccccc3", "ddddddd4", "aaaaaaa1"}, true},
		// The empty target is the line below the bottom row: the dragged row
		// becomes the oldest commit of the replay.
		{"to the bottom", "ddddddd4", "", []string{"ddddddd4", "aaaaaaa1", "bbbbbbb2", "ccccccc3"}, true},
		{"to the middle", "aaaaaaa1", "ccccccc3", []string{"bbbbbbb2", "ccccccc3", "aaaaaaa1", "ddddddd4"}, true},
		{"adjacent upward", "bbbbbbb2", "ddddddd4", []string{"aaaaaaa1", "ccccccc3", "ddddddd4", "bbbbbbb2"}, true},
		// The row already executes right after the target: nothing to do.
		{"already after the target", "bbbbbbb2", "aaaaaaa1", nil, false},
		{"already the oldest", "aaaaaaa1", "", nil, false},
		{"target missing", "bbbbbbb2", "eeeeeee5", nil, false},
		{"target is the row itself", "bbbbbbb2", "bbbbbbb2", nil, false},
		{"row missing", "eeeeeee5", "aaaaaaa1", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs := rows()
			before := hashes(rs)
			moved := moveInteractiveRebaseRowAfter(rs, tc.drag, tc.after)
			if moved != tc.moved {
				t.Fatalf("moveInteractiveRebaseRowAfter moved = %v, want %v; order %v", moved, tc.moved, hashes(rs))
			}
			want := tc.want
			if !tc.moved {
				want = before
			}
			if !slices.Equal(hashes(rs), want) {
				t.Fatalf("order after the drop = %v, want %v", hashes(rs), want)
			}
		})
	}
}

// --- real drags through the form ---

// Dragging the bottom row of the plan to the top and another row into the
// middle through real pointer presses reorders the plan exactly as the move
// buttons do: the display order follows each drop, and the rebase replays
// the commits in the order the form showed, verified against the independent
// git log.
func TestRebaseInteractiveDragReorderReplaysFormOrder(t *testing.T) {
	repo := newGitRepo(t, "ir-drag-replay")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irLinearFixture(t, repo, "ir one", "ir two", "ir three", "ir four")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	// Drag the bottom row — ir one, the oldest commit — onto the top row's
	// upper half: the insertion line lands before the first display row, and
	// ir one becomes the newest commit of the replay.
	px, py := irSubjectPoint(t, h, hashes[0], "ir one")
	top := irSel(t, h, hashes[3])
	irDrag(h, px, py, px, top.Bounds.Y+2)

	order := irExecOrder(t, h)
	wantOrder := []string{hashes[1], hashes[2], hashes[3], hashes[0]}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("execution order after dragging ir one to the top = %v, want %v", shortAll(order), shortAll(wantOrder))
	}
	topY := irRowY(t, h, hashes[0])
	for _, other := range []string{hashes[1], hashes[2], hashes[3]} {
		if y := irRowY(t, h, other); y <= topY {
			t.Fatalf("row of %s at y=%v not below the dragged-to-top row at y=%v", ops.IrShort(other), y, topY)
		}
	}

	// Display order is now ir one, ir four, ir three, ir two. Dragging ir
	// two onto the upper half of ir three's row inserts it before ir three:
	// execution order ir three, ir two, ir four, ir one.
	px, py = irSubjectPoint(t, h, hashes[1], "ir two")
	three := irSel(t, h, hashes[2])
	irDrag(h, px, py, px, three.Bounds.Y+2)

	order = irExecOrder(t, h)
	wantOrder = []string{hashes[2], hashes[1], hashes[3], hashes[0]}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("execution order after dragging ir two into the middle = %v, want %v", shortAll(order), shortAll(wantOrder))
	}
	if yTwo, yThree := irRowY(t, h, hashes[1]), irRowY(t, h, hashes[2]); yTwo >= yThree {
		t.Fatalf("ir two at y=%v not above ir three at y=%v after the middle drop", yTwo, yThree)
	}

	if err := h.ui.Click("Rebase"); err != nil {
		t.Fatalf("click Rebase: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("drag-reordered rebase failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"ir one", "ir four", "ir two", "ir three", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after drag-reordered rebase = %v, want %v", subjects, want)
	}
	assertIRDialogClosed(t, h)
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the drag-reordered rebase = %q, want empty", got)
	}
}

func shortAll(hashes []string) []string {
	out := make([]string, 0, len(hashes))
	for _, hash := range hashes {
		out = append(out, ops.IrShort(hash))
	}
	return out
}

// Escape mid-drag gives the reorder up: the pointer release drops nothing,
// the execution order and the plan version stay exactly as they were.
func TestRebaseInteractiveDragEscapeKeepsOrder(t *testing.T) {
	repo := newGitRepo(t, "ir-drag-escape")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irLinearFixture(t, repo, "ir one", "ir two", "ir three", "ir four")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	before := irExecOrder(t, h)
	beforeVersion := interactiveRebaseUI(h.app).planVersion

	px, py := irSubjectPoint(t, h, hashes[0], "ir one")
	top := irSel(t, h, hashes[3])
	h.ui.Press(px, py)
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		h.ui.Move(px, py+(top.Bounds.Y+2-py)*f)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Release(px, top.Bounds.Y+2)
	h.ui.Frame()

	if got := irExecOrder(t, h); !slices.Equal(got, before) {
		t.Fatalf("execution order after Escape mid-drag = %v, want unchanged %v", shortAll(got), shortAll(before))
	}
	if got := interactiveRebaseUI(h.app).planVersion; got != beforeVersion {
		t.Fatalf("planVersion after Escape mid-drag = %d, want unchanged %d", got, beforeVersion)
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// A drag that turns the oldest kept commit into a squash — here the squashed
// row dropped past the bottom, so it has no previous commit to fold into —
// shows the validation error, disables the start button and hides the result
// preview; dragging the row back clears all three.
func TestRebaseInteractiveDragOldestSquashProblem(t *testing.T) {
	repo := newGitRepo(t, "ir-drag-problem")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irLinearFixture(t, repo, "ir one", "ir two", "ir three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	chooseIRAction(t, h, hashes[1], "Pick", "Squash")
	drainIRMessages(t, h)
	// A valid squash plan shows the result preview.
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Result"); !ok {
		t.Fatalf("result summary missing on the valid squash plan; texts=%q", h.ui.Texts())
	}

	// Drag ir two below ir one: dropping in the lower half of the bottom
	// row's band puts the insertion line past the end, so ir two becomes the
	// oldest commit of the replay — a squash folding into nothing.
	px, py := irSubjectPoint(t, h, hashes[1], "ir two")
	bottom := irSel(t, h, hashes[0])
	irDrag(h, px, py, px, bottom.Bounds.Y+bottom.Bounds.H-2)

	order := irExecOrder(t, h)
	if len(order) == 0 || order[0] != hashes[1] {
		t.Fatalf("execution order after the drop = %v, want ir two oldest", shortAll(order))
	}
	if !hasExactText(h.ui, "The oldest kept commit cannot be squashed: it has no previous commit to fold into.") {
		t.Fatalf("fold validation error missing after the drag; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Rebase"); !ok || !btn.Disabled {
		t.Fatalf("Rebase with the invalid drag = %+v found=%v, want present and disabled", btn, ok)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Result"); ok {
		t.Fatalf("result summary rendered while the plan is invalid; texts=%q", h.ui.Texts())
	}

	// Dragging ir two back above ir one restores a valid plan: the error and
	// the disabled state clear, and the preview returns.
	px, py = irSubjectPoint(t, h, hashes[1], "ir two")
	bottom = irSel(t, h, hashes[0])
	irDrag(h, px, py, px, bottom.Bounds.Y+2)

	if hasExactText(h.ui, "The oldest kept commit cannot be squashed: it has no previous commit to fold into.") {
		t.Fatalf("fold validation error survived the restoring drag; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Rebase"); !ok || btn.Disabled {
		t.Fatalf("Rebase after the restoring drag = %+v found=%v, want enabled", btn, ok)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Rebase Result"); !ok {
		t.Fatalf("result summary missing again after the restoring drag; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// The row controls keep working with row dragging enabled: a press that does
// not move clicks the control under it, so the move buttons still shift rows
// one position at a time and the action choice still changes the action.
func TestRebaseInteractiveRowControlsWorkWithReorder(t *testing.T) {
	repo := newGitRepo(t, "ir-drag-controls")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irLinearFixture(t, repo, "ir one", "ir two", "ir three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	if err := h.ui.Click("Move Up " + ops.IrShort(hashes[1])); err != nil {
		t.Fatalf("click Move Up: %v", err)
	}
	h.ui.Frame()
	order := irExecOrder(t, h)
	wantOrder := []string{hashes[0], hashes[2], hashes[1]}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("execution order after the button move = %v, want %v", shortAll(order), shortAll(wantOrder))
	}

	chooseIRAction(t, h, hashes[2], "Pick", "Drop")
	if !hasExactText(h.ui, "1 commit(s) will be dropped.") {
		t.Fatalf("drop notice missing after choosing Drop; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}
