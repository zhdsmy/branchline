package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The diff header's change navigation answers ⌘↑ and ⌘↓ as its buttons
// answer clicks: wherever the focus is — in a list, in the diff, or
// nowhere — except inside text input, which keeps the keys for its own
// caret. Neither key wraps around at an end, and jumping never takes the
// focus away from where it is.

// navKeysHistoryFixture commits a rows file and an edit of three rows
// apart, so the file's diff in the second commit shows three changes. It
// returns the fixture with the hashes of the two commits.
func navKeysHistoryFixture(t *testing.T, name string) (*gitRepoFixture, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	base := repo.CommitFile("rows.txt", navRowsContent(40, nil), "base rows")
	edited := repo.CommitFile("rows.txt", navRowsContent(40, map[int]string{
		5:  "row 05 edited",
		18: "row 18 edited",
		31: "row 31 edited",
	}), "edit rows")
	return repo, base, edited
}

// openNavKeysHistoryDiff opens the diff of rows.txt in the second commit
// of the fixture on the History page, the commit list row clicked last.
func openNavKeysHistoryDiff(t *testing.T, name string) (*testHarness, string, string) {
	t.Helper()
	repo, base, edited := navKeysHistoryFixture(t, name)
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, edited, "edit rows")
	h.drain()
	st := h.app.historyView.diff.state
	if st == nil {
		t.Fatal("diff state missing")
	}
	if hunks := st.Hunks(); len(hunks) != 3 {
		t.Fatalf("fixture hunks = %+v, want 3 changes", hunks)
	}
	requireDiffNavCounter(t, h, "– / 3")
	return h, base, edited
}

// pressNavKey presses one navigation key and renders the frame applying it.
func pressNavKey(h *testHarness, key ui.Key) {
	h.ui.Key(ui.Cmd, key)
	h.ui.Frame()
}

// With the focus in the commit list, ⌘↓ steps the count to the last change
// and stops there rather than wrapping to the first, ⌘↑ steps back and
// stops at the first, and the jumping never takes the focus: pressing ↓
// afterwards chooses the next row of the commit list, as if the navigation
// keys had never been pressed.
func TestDiffNavKeysFromCommitList(t *testing.T) {
	h, _, _ := openNavKeysHistoryDiff(t, "diffnavkeys-list")

	if hv := &h.app.historyView; hv.listSel != 0 {
		t.Fatalf("setup: list selection = row %d, want the newest commit at row 0", hv.listSel)
	}

	for _, want := range []string{"1 / 3", "2 / 3", "3 / 3"} {
		pressNavKey(h, ui.KeyDown)
		requireDiffNavCounter(t, h, want)
	}
	// At the last change ⌘↓ does nothing: the count stays, as the disabled
	// Next Change button cannot be clicked either.
	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "3 / 3")

	pressNavKey(h, ui.KeyUp)
	requireDiffNavCounter(t, h, "2 / 3")
	pressNavKey(h, ui.KeyUp)
	requireDiffNavCounter(t, h, "1 / 3")
	// At the first change ⌘↑ does nothing either: no wrap to the last.
	pressNavKey(h, ui.KeyUp)
	requireDiffNavCounter(t, h, "1 / 3")

	// The focus never left the commit list: the selection is still the row
	// the user clicked, and pressing ↓ chooses the row below it.
	if hv := &h.app.historyView; hv.listSel != 0 {
		t.Fatalf("list selection after the navigation keys = row %d, want the unchanged row 0", hv.listSel)
	}
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if hv := &h.app.historyView; hv.listSel != 1 {
		t.Fatalf("list selection after ↓ = row %d, want row 1: the navigation keys took the focus", hv.listSel)
	}
}
