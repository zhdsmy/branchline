package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/zhdsmy/branchline/internal/git"
)

// The hunk cards, the k/N count and the Previous/Next navigation of the
// merge view are views of the result draft as it is now: the complete
// conflict blocks parsed out of the draft, in the draft's own order. The
// tests here drive the real interface — the action bars of the result
// editor, the buttons of the cards, typing into the result — never the
// draft field directly, and check the cards and the count follow every
// edit of the draft.

// navDisabled reports the disabled state of a navigation button.
func navDisabled(t *testing.T, h *testHarness, label string) bool {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("navigation button %q missing; texts=%q", label, h.ui.Texts())
	}
	return btn.Disabled
}

// mergeViewCount is the exact progress count of the merge toolbar, or ""
// when the toolbar shows none.
func mergeViewCount(t *testing.T, h *testHarness) string {
	t.Helper()
	for _, tx := range h.ui.Texts() {
		if len(tx) >= 3 && tx[1] == '/' && tx[0] >= '0' && tx[0] <= '9' && tx[2] >= '0' && tx[2] <= '9' {
			return tx
		}
	}
	return ""
}

// draftClosingMarkerLine returns the draft line of the closing marker of
// the draft's n-th complete conflict block, 1-based.
func draftClosingMarkerLine(t *testing.T, h *testHarness, n int) int {
	t.Helper()
	st := editorState(t, h)
	hunks := git.ParseConflictHunks(st.draft)
	if n < 1 || n > len(hunks) {
		t.Fatalf("draft carries %d blocks, want the closing marker of block %d", len(hunks), n)
	}
	return hunks[n-1].End - 1
}

// TestConflictMergeDraftActionBarFollowsCards resolves the first block
// through the action bar of the result editor — the resolution path that
// never touched the cards before — and checks the card list, the count
// and the navigation follow: one card left, numbered by the draft,
// carrying the lines of the block the draft keeps, the count at 1/1, the
// navigation disabled. LF and CRLF files alike.
func TestConflictMergeDraftActionBarFollowsCards(t *testing.T) {
	for _, eol := range []struct {
		name string
		eol  string
	}{
		{"lf", "\n"},
		{"crlf", "\r\n"},
	} {
		t.Run(eol.name, func(t *testing.T) {
			repo := newGitRepo(t, "cmerge-action-cards-"+eol.name)
			twoHunkEOLMergeFixture(t, repo, eol.eol, false)

			h := openConflictedMerge(t, repo)
			selectConflictRow(t, h, "f.txt")
			openMergeHunks(t, h)

			if got := countExactText(h.ui, "Conflict 1"); got != 1 {
				t.Fatalf("initial Conflict 1 cards = %d, want 1", got)
			}
			if got := countExactText(h.ui, "Conflict 2"); got != 1 {
				t.Fatalf("initial Conflict 2 cards = %d, want 1", got)
			}
			if got := mergeViewCount(t, h); got != "1/2" {
				t.Fatalf("initial count = %q, want 1/2", got)
			}

			mustClick(t, h, "Conflict result")
			revealConflictHunk(t, h, 1)
			mustClick(t, h, "Use Theirs 1")
			h.ui.Frame()

			if got := countExactText(h.ui, "Conflict 1"); got != 1 {
				t.Fatalf("Conflict 1 cards after Use Theirs 1 = %d, want 1; texts=%q", got, h.ui.Texts())
			}
			if got := countExactText(h.ui, "Conflict 2"); got != 0 {
				t.Fatalf("Conflict 2 cards after Use Theirs 1 = %d, want 0; texts=%q", got, h.ui.Texts())
			}
			if !h.ui.HasText("main-mid2") || !h.ui.HasText("side-mid2") {
				t.Fatalf("the remaining card lost the second block's lines; texts=%q", h.ui.Texts())
			}
			if h.ui.HasText("main-mid1") {
				t.Fatalf("a card still carries the resolved first block's lines; texts=%q", h.ui.Texts())
			}
			if got := mergeViewCount(t, h); got != "1/1" {
				t.Fatalf("count after Use Theirs 1 = %q, want 1/1", got)
			}
			for _, label := range []string{"Previous Conflict", "Next Conflict"} {
				if !navDisabled(t, h, label) {
					t.Fatalf("%s enabled with one block left", label)
				}
			}
		})
	}
}

// TestConflictMergeDraftManualEditShowsOnCard edits one line of the first
// block's ours section by hand in the result editor: the card of that
// block shows the line as edited, because the cards are the draft's view,
// not the inspection's.
func TestConflictMergeDraftManualEditShowsOnCard(t *testing.T) {
	repo := newGitRepo(t, "cmerge-manual-card")
	twoHunkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	st := editorState(t, h)
	hunks := git.ParseConflictHunks(st.draft)
	if len(hunks) != 2 {
		t.Fatalf("fixture: draft carries %d blocks, want 2", len(hunks))
	}
	if h.ui.HasText("hand-ours") {
		t.Fatal("fixture: card already shows the hand edit")
	}

	mustClick(t, h, "Conflict result")
	st.resultEditor.GoTo(editor.Pos{Line: hunks[0].Start + 1, Col: 0})
	h.ui.Type("hand-ours\n")
	h.ui.Frame()

	if !h.ui.HasText("hand-ours") {
		t.Fatalf("the hand-edited line missing from the card; texts=%q", h.ui.Texts())
	}
	st = editorState(t, h)
	if !strings.Contains(st.draft, "hand-ours\nmain-mid1") {
		t.Fatalf("the typed line did not land before the ours line: %q", st.draft)
	}
}

// TestConflictMergeDraftBrokenBlocks deletes the closing marker of the
// first block in the result editor: that block stops being complete, so
// its card leaves the list and the surviving block keeps the count, while
// the save stays disabled for the leftover markers. Deleting the last
// closing marker too leaves no complete block at all: the card list is
// one grey note, the count is gone, and the save is still disabled.
func TestConflictMergeDraftBrokenBlocks(t *testing.T) {
	repo := newGitRepo(t, "cmerge-broken-blocks")
	twoHunkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Conflict result")

	// Deleting the first block's closing marker breaks exactly that block:
	// the second block still parses, renumbered as the draft's first.
	st := editorState(t, h)
	st.resultEditor.GoTo(editor.Pos{Line: draftClosingMarkerLine(t, h, 1), Col: 0})
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyK)
	h.ui.Frame()
	st = editorState(t, h)
	if !git.HasConflictMarkers(st.draft) {
		t.Fatal("fixture: deleting a closing marker dropped every marker")
	}
	if got := countExactText(h.ui, "Conflict 1"); got != 1 {
		t.Fatalf("Conflict 1 cards with a broken first block = %d, want 1; texts=%q", got, h.ui.Texts())
	}
	if got := countExactText(h.ui, "Conflict 2"); got != 0 {
		t.Fatalf("Conflict 2 cards with a broken first block = %d, want 0; texts=%q", got, h.ui.Texts())
	}
	if h.ui.HasText("No complete conflict block is left.") {
		t.Fatalf("grey note shown although one complete block survives; texts=%q", h.ui.Texts())
	}
	if btn := saveButton(t, h); !btn.Disabled {
		t.Fatal("save enabled with a broken first block")
	}

	// Deleting the surviving block's closing marker leaves no complete
	// block at all: the card area is the grey note and the count is gone.
	st = editorState(t, h)
	st.resultEditor.GoTo(editor.Pos{Line: draftClosingMarkerLine(t, h, 1), Col: 0})
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyK)
	h.ui.Frame()
	if !h.ui.HasText("No complete conflict block is left. Fix the remaining markers in the result.") {
		t.Fatalf("grey note missing with no complete block left; texts=%q", h.ui.Texts())
	}
	if got := countExactText(h.ui, "Conflict 1"); got != 0 {
		t.Fatalf("a card survived the last closing marker; texts=%q", h.ui.Texts())
	}
	if got := mergeViewCount(t, h); got != "" {
		t.Fatalf("count with no complete block = %q, want none", got)
	}
	if h.ui.HasText("All conflicts resolved") {
		t.Fatalf("all-resolved text shown with broken markers; texts=%q", h.ui.Texts())
	}
	// The toolbar omits the progress text node altogether when no complete
	// block remains: no blank text node appears in the accessibility tree, and
	// Previous sits flush with the second row's first button instead of after
	// an empty gap.
	for _, node := range h.ui.AccessAll() {
		if node.Role == ui.RoleText && node.Name == "" {
			t.Fatalf("empty text accessibility node left in tree: %+v", node)
		}
	}
	prevBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Previous Conflict")
	if !ok || !prevBtn.Disabled {
		t.Fatalf("Previous Conflict = %+v found=%v, want disabled", prevBtn, ok)
	}
	allOursBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Use Ours for All Conflicts")
	if !ok || !allOursBtn.Disabled {
		t.Fatalf("Use Ours for All Conflicts = %+v found=%v, want disabled", allOursBtn, ok)
	}
	allTheirsBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Use Theirs for All Conflicts")
	if !ok || !allTheirsBtn.Disabled {
		t.Fatalf("Use Theirs for All Conflicts = %+v found=%v, want disabled", allTheirsBtn, ok)
	}
	if prevBtn.Bounds.X != allOursBtn.Bounds.X {
		t.Fatalf("Previous Conflict left edge = %v, want flush with All Ours at %v (count text left an empty slot)", prevBtn.Bounds.X, allOursBtn.Bounds.X)
	}
	if !navDisabled(t, h, "Next Conflict") {
		t.Fatal("Next Conflict enabled with no complete block")
	}
	if btn := saveButton(t, h); !btn.Disabled {
		t.Fatal("save enabled with only broken markers left")
	}
}

// TestConflictMergeDraftFocusFollowsResolution resolves the block the
// navigation focuses while it is the last one: the focus moves to the
// block that remains, so the count reads 1/1 over the surviving card.
func TestConflictMergeDraftFocusFollowsResolution(t *testing.T) {
	repo := newGitRepo(t, "cmerge-focus-follow")
	twoHunkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Next Conflict")
	h.ui.Frame()
	st := editorState(t, h)
	if st.activeHunk != 1 {
		t.Fatalf("fixture: focus after next = %d, want 1", st.activeHunk)
	}
	if got := mergeViewCount(t, h); got != "2/2" {
		t.Fatalf("fixture: count after next = %q, want 2/2", got)
	}

	mustClick(t, h, "Conflict result")
	revealConflictHunk(t, h, 2)
	mustClick(t, h, "Use Theirs 2")
	h.ui.Frame()

	if got := mergeViewCount(t, h); got != "1/1" {
		t.Fatalf("count after resolving the focused last block = %q, want 1/1", got)
	}
	st = editorState(t, h)
	if st.activeHunk != 0 {
		t.Fatalf("focus after resolving the last block = %d, want 0 on the surviving block", st.activeHunk)
	}
	if got := countExactText(h.ui, "Conflict 1"); got != 1 {
		t.Fatalf("surviving card not renumbered to Conflict 1; texts=%q", h.ui.Texts())
	}
}
