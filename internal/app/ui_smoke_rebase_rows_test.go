package app

// The author column alignment of the interactive rebase plan rows: rows
// offering an Edit Message button and rows without one start their author
// text at the same x.

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/ops"
)

// --- plan row author alignment ---

// irAuthorXsInBand returns the left edges of every author text rendering
// inside the plan row whose action popup tops at selY.
func irAuthorXsInBand(t *testing.T, h *testHarness, selY float32) []float32 {
	t.Helper()
	var xs []float32
	for _, a := range h.ui.AccessAll() {
		if a.Name != "Branchline Test" {
			continue
		}
		cy := a.Bounds.Y + a.Bounds.H/2
		if cy >= selY-8 && cy <= selY+34 {
			xs = append(xs, a.Bounds.X)
		}
	}
	return xs
}

// Every plan row of the interactive rebase form starts its author column at
// the same x, whether or not the row offers an Edit Message button and
// however the button reads: a Pick row, a plain Reword row, a Reword row
// holding a draft and the head of a squash chain all line up, and the button
// of a Reword row still opens the message editor.
func TestRebaseInteractiveRowAlignmentAuthorColumn(t *testing.T) {
	repo := newGitRepo(t, "ir-align")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irMessageFixture(t, repo, "ir one", "ir two", "ir three", "ir four", "ir five")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	// ir one stays Pick; ir two rewords unedited, ir three rewords holding a
	// custom draft, ir four keeps its action as the head of the squash chain
	// ir five joins.
	chooseIRAction(t, h, hashes[1], "Pick", "Reword")
	drainIRMessages(t, h)
	if err := h.ui.Click("Done"); err != nil {
		t.Fatalf("close the first reword editor: %v; texts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	chooseIRAction(t, h, hashes[2], "Pick", "Reword")
	drainIRMessages(t, h)
	replaceIRMessage(t, h, "drafted subject\n\ndrafted body")
	if err := h.ui.Click("Done"); err != nil {
		t.Fatalf("close the drafted editor: %v; texts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	chooseIRAction(t, h, hashes[4], "Pick", "Squash")
	drainIRMessages(t, h)

	// The row arrangement is the one the alignment question is about: the
	// button sits on both Reword rows and on the chain head, marked on the
	// drafted one, and on no other row.
	if count := countExactText(h.ui, "Edit Message"); count != 2 {
		t.Fatalf("plain Edit Message buttons = %d, want 2 (chain head and unedited reword); texts=%q", count, h.ui.Texts())
	}
	if count := countExactText(h.ui, "Edit Message •"); count != 1 {
		t.Fatalf("drafted Edit Message buttons = %d, want 1; texts=%q", count, h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Edit Message "+ops.IrShort(hashes[3])); !ok {
		t.Fatalf("chain head button missing; texts=%q", h.ui.Texts())
	}
	for _, hash := range []string{hashes[0], hashes[4]} {
		if _, ok := h.ui.AccessByRole(ui.RoleButton, "Edit Message "+ops.IrShort(hash)); ok {
			t.Fatalf("Edit Message button present on the row of %s, which owns no message", ops.IrShort(hash))
		}
	}

	// Every row's author text starts at the same x.
	var reference float32
	for i, hash := range hashes {
		xs := irAuthorXsInBand(t, h, irSel(t, h, hash).Bounds.Y)
		if len(xs) != 1 {
			t.Fatalf("author texts in the row band of %s = %d, want exactly 1; texts=%q", ops.IrShort(hash), len(xs), h.ui.Texts())
		}
		if i == 0 {
			reference = xs[0]
			continue
		}
		if xs[0] != reference {
			t.Fatalf("author x of %s = %v, want the aligned %v of the first row", ops.IrShort(hash), xs[0], reference)
		}
	}

	// The button still opens and closes the message editor of its row.
	if err := h.ui.Click("Edit Message " + ops.IrShort(hashes[2])); err != nil {
		t.Fatalf("click Edit Message of the drafted reword row: %v; texts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	ms := irMessagesState(t, h)
	if ms.editingHash != hashes[2] {
		t.Fatalf("editor target = %q, want the drafted row %q", ms.editingHash, hashes[2])
	}
	if !hasExactText(h.ui, "Message for "+ops.IrShort(hashes[2])) {
		t.Fatalf("editor title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Edit Message " + ops.IrShort(hashes[2])); err != nil {
		t.Fatalf("click Edit Message again to close editor: %v; texts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if ms.editingHash != "" {
		t.Fatalf("editor target after second Edit Message click = %q, want closed", ms.editingHash)
	}
	if hasExactText(h.ui, "Message for "+ops.IrShort(hashes[2])) {
		t.Fatalf("editor title still shown after second Edit Message click; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}
