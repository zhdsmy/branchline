package app

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// blameSelectionKeys returns the line numbers the blame list's selection
// holds, in ascending order.
func blameSelectionKeys(st *fileInspectorState) []int {
	var keys []int
	for n := range st.blameSelection.All() {
		keys = append(keys, n)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	return keys
}

func keysEqual(got []int, want ...int) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func keysString(keys []int) string {
	var parts []string
	for _, k := range keys {
		parts = append(parts, strconv.Itoa(k))
	}
	return strings.Join(parts, ",")
}

// Blame line rows choose several lines: a plain click chooses one as it
// always did, shift-click extends the choice from the line last chosen to
// the one clicked, cmd-click adds a line or takes it out, and cmd-A while
// the list has the focus chooses every line.
func TestFileBlameSelectionMouseAndKeys(t *testing.T) {
	repo := blameStreamFixture(t, "fbsel-mouse")
	h := openBlameHarness(t, repo, "code.txt", nil)
	h.drain()

	st := h.app.fileInspectorUI()
	if len(st.blameLines) != 10 {
		t.Fatalf("fixture: blame lines = %d, want 10", len(st.blameLines))
	}

	// A plain click chooses exactly the clicked line, and the single
	// selection keeps blameSel as before.
	if err := h.ui.Click("Blame Line 2"); err != nil {
		t.Fatalf("click Blame Line 2: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2) {
		t.Fatalf("selection after click = %s, want 2", keysString(got))
	}
	if st.blameSel != 1 {
		t.Fatalf("blameSel after click = %d, want 1 (row of line 2)", st.blameSel)
	}

	// Shift-click extends from the clicked line to a contiguous range.
	if err := h.ui.ClickWith(ui.Shift, "Blame Line 5"); err != nil {
		t.Fatalf("shift-click Blame Line 5: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2, 3, 4, 5) {
		t.Fatalf("selection after shift-click = %s, want 2,3,4,5", keysString(got))
	}
	if st.blameSel != 4 {
		t.Fatalf("blameSel after shift-click = %d, want 4 (row of line 5)", st.blameSel)
	}

	// Cmd-click adds a separate line, making the selection non-contiguous,
	// and cmd-clicking it again takes it out.
	if err := h.ui.ClickWith(ui.Cmd, "Blame Line 8"); err != nil {
		t.Fatalf("cmd-click Blame Line 8: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2, 3, 4, 5, 8) {
		t.Fatalf("selection after cmd-click = %s, want 2,3,4,5,8", keysString(got))
	}
	if err := h.ui.ClickWith(ui.Cmd, "Blame Line 8"); err != nil {
		t.Fatalf("cmd-click Blame Line 8 again: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2, 3, 4, 5) {
		t.Fatalf("selection after cmd-toggle-off = %s, want 2,3,4,5", keysString(got))
	}

	// Shift with the arrow keys extends the choice while the list has the
	// keyboard focus. The pivot is the line the last click led to — line 8,
	// where the cmd-toggle left it — so the shift extends from there,
	// adding lines 8-9 beside the contiguous choice, as mygo's multi-select
	// means extension to work; cmd-A then chooses every line.
	h.ui.Key(ui.Shift, ui.KeyDown)
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2, 3, 4, 5, 8, 9) {
		t.Fatalf("selection after shift-down = %s, want 2,3,4,5,8,9", keysString(got))
	}
	h.ui.Key(ui.Cmd, ui.KeyA)
	h.ui.Frame()
	if got := blameSelectionKeys(st); len(got) != 10 {
		t.Fatalf("selection after cmd-A = %d lines, want all 10", len(got))
	}

	// A plain click collapses the choice back to the one line.
	if err := h.ui.Click("Blame Line 3"); err != nil {
		t.Fatalf("click Blame Line 3: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 3) {
		t.Fatalf("selection after collapsing click = %s, want 3", keysString(got))
	}
}

// openBlameRowMenu right-clicks the blame row of line n and returns the
// menu's item texts, leaving the menu open for the caller to choose from or
// close.
func openBlameRowMenu(t *testing.T, h *testHarness, n int) []string {
	t.Helper()
	label := "Blame Line " + strconv.Itoa(n)
	if err := h.ui.RightClick(label); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", label, err, h.ui.Texts())
	}
	h.ui.Frame()
	return h.ui.Menu()
}

// The blame row's context menu offers the line history of the chosen lines:
// one line reads "Show History of Line N", a contiguous choice "Show History
// of Lines A–B" with the en dash, and a non-contiguous choice shows the same
// item disabled. Right-clicking a line outside the choice first collapses
// the choice to that line, as Finder does.
func TestFileBlameRowMenuLabelsAndEnablement(t *testing.T) {
	repo := blameStreamFixture(t, "fbsel-menu")
	h := openBlameHarness(t, repo, "code.txt", nil)
	h.drain()
	st := h.app.fileInspectorUI()

	// One line chosen: the item names exactly it.
	if err := h.ui.Click("Blame Line 3"); err != nil {
		t.Fatalf("click Blame Line 3: %v", err)
	}
	h.ui.Frame()
	menu := openBlameRowMenu(t, h, 3)
	found := false
	for _, item := range menu {
		if item == "Show History of Line 3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("menu of one chosen line = %q, want Show History of Line 3", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// A contiguous choice of lines 3-5: the item names the range with an en
	// dash, choosing from the smallest to the largest line.
	if err := h.ui.ClickWith(ui.Shift, "Blame Line 5"); err != nil {
		t.Fatalf("shift-click Blame Line 5: %v", err)
	}
	h.ui.Frame()
	menu = openBlameRowMenu(t, h, 4)
	if err := h.ui.ChooseMenuItem("Show History of Lines 3–5"); err != nil {
		t.Fatalf("menu of a contiguous choice = %q: %v (want the item choosable)", menu, err)
	}
	// Choosing it must not fail the test here; the mode switch is item 3's
	// subject, so close whatever state it left before the next probe.
	h.ui.CloseMenu()
	h.ui.Frame()

	// Back in blame with lines 3-5 plus 8 chosen — non-contiguous — the item
	// still names the outer lines but is disabled.
	if err := h.ui.Click("Blame"); err != nil {
		t.Fatalf("click Blame segment: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ClickWith(ui.Cmd, "Blame Line 8"); err != nil {
		t.Fatalf("cmd-click Blame Line 8: %v", err)
	}
	h.ui.Frame()
	menu = openBlameRowMenu(t, h, 5)
	hasRangeItem := false
	for _, item := range menu {
		if item == "Show History of Lines 3–8" {
			hasRangeItem = true
		}
	}
	if !hasRangeItem {
		t.Fatalf("menu of a non-contiguous choice = %q, want Show History of Lines 3–8", menu)
	}
	if err := h.ui.ChooseMenuItem("Show History of Lines 3–8"); err == nil {
		t.Fatal("the line-history item of a non-contiguous choice is not disabled")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Right-clicking line 1 — outside the choice — collapses the choice to
	// it first, so the menu offers exactly its single line.
	menu = openBlameRowMenu(t, h, 1)
	if got := blameSelectionKeys(st); !keysEqual(got, 1) {
		t.Fatalf("selection after right-clicking an unchosen line = %s, want 1", keysString(got))
	}
	foundSingle := false
	for _, item := range menu {
		if item == "Show History of Line 1" {
			foundSingle = true
		}
	}
	if !foundSingle {
		t.Fatalf("menu after right-clicking line 1 = %q, want Show History of Line 1", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// The choice of blame lines belongs to the content it was made in: closing
// and reopening the inspector, and re-reading the blame after a failure,
// both drop it, while a single click on a line behaves exactly as it did
// before the multi-selection existed.
func TestFileBlameSelectionClearsOnReload(t *testing.T) {
	repo := blameStreamFixture(t, "fbsel-clear")
	// A second file, never blamed in this test: the failure phase reads it,
	// so the blame cache of the first file's finished read cannot serve it.
	repo.CommitFile("other.txt", blameLinesText("o1", "o2", "o3"), "add other")
	repo.WriteFile("other.txt", blameLinesText("o1", "o2", "o3", "o4 dirty"))
	h := openBlameHarness(t, repo, "code.txt", nil)
	h.drain()
	st := h.app.fileInspectorUI()

	if err := h.ui.Click("Blame Line 2"); err != nil {
		t.Fatalf("click Blame Line 2: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ClickWith(ui.Shift, "Blame Line 4"); err != nil {
		t.Fatalf("shift-click Blame Line 4: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2, 3, 4) {
		t.Fatalf("setup: selection = %s, want 2,3,4", keysString(got))
	}

	// Closing the inspector ends its state; the blame of the reopened
	// inspector — served from the cache or re-read — starts with no choice.
	closeInspector(t, h)
	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	if got := blameSelectionKeys(st); len(got) != 0 {
		t.Fatalf("selection after reopening = %s, want none", keysString(got))
	}

	// A failed read that is retried re-reads the blame: the choice of the
	// old content is gone with it. The failure is arranged by hiding the
	// objects directory before other.txt's first read, so nothing cached
	// can serve it.
	closeInspector(t, h)
	objects := repo.Path() + "/.git/objects"
	backup := repo.Path() + "/.git/objects-backup"
	if err := os.Rename(objects, backup); err != nil {
		t.Fatalf("hide objects: %v", err)
	}
	chooseFileMenuItem(t, h, "Unstaged other.txt", "Blame…")
	h.drain()
	if st.blameErr == nil {
		t.Fatalf("setup: blame error missing with hidden objects: %+v", st.blameErr)
	}
	if err := os.Rename(backup, objects); err != nil {
		t.Fatalf("restore objects: %v", err)
	}

	// Choose lines before the retry settles, then retry: the fresh content
	// batch of the new read drops the choice.
	if err := h.ui.Click("Retry Blame"); err != nil {
		t.Fatalf("click Retry Blame: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.blameErr != nil {
		t.Fatalf("blame error after retry: %v", st.blameErr)
	}
	if got := blameSelectionKeys(st); len(got) != 0 {
		t.Fatalf("selection after the re-read = %s, want none", keysString(got))
	}

	// A plain click still chooses exactly the one line and fills the bottom
	// bar with its commit, as it did before multi-selection.
	if err := h.ui.Click("Blame Line 3"); err != nil {
		t.Fatalf("click Blame Line 3: %v", err)
	}
	h.ui.Frame()
	if st.blameSel != 2 {
		t.Fatalf("blameSel = %d, want 2 (row of line 3)", st.blameSel)
	}
	if got := blameSelectionKeys(st); !keysEqual(got, 3) {
		t.Fatalf("selection after plain click = %s, want 3", keysString(got))
	}
	if !h.ui.HasText(short7(st.blameLines[2].Hash)) {
		t.Fatalf("bottom bar missing the commit of line 3; texts=%q", h.ui.Texts())
	}
}
