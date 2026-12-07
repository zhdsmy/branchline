package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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

// With the focus inside the diff — where clicking a line leaves it — ⌘↓
// and ⌘↑ walk the same changes as in a list: the caret lands at the start
// of the change it jumps to, not at the end or the start of the document
// the editor would move it to. ⇧⌘↓ still selects to the end of the
// document, the editor's own binding the navigation leaves alone.
func TestDiffNavKeysInDiffFocus(t *testing.T) {
	h, _, _ := openNavKeysHistoryDiff(t, "diffnavkeys-diff")
	st := h.app.historyView.diff.state
	hunks := st.Hunks()

	// Clicking the text of a context line puts the caret of the new side
	// there, inside the first change, and the count follows it.
	clickDiffLine(t, h, ui.RoleText, "row 07", true)
	requireDiffNavCounter(t, h, "1 / 3")

	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "2 / 3")
	if got, want := st.CursorPos().Line, hunks[1].NewStart; got != want {
		t.Fatalf("caret line after ⌘↓ = %d, want the second change's start %d: the key went to the end of the document instead of the change", got, want)
	}

	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "3 / 3")
	if got, want := st.CursorPos().Line, hunks[2].NewStart; got != want {
		t.Fatalf("caret line after the second ⌘↓ = %d, want the third change's start %d", got, want)
	}
	pressNavKey(h, ui.KeyUp)
	requireDiffNavCounter(t, h, "2 / 3")
	if got, want := st.CursorPos().Line, hunks[1].NewStart; got != want {
		t.Fatalf("caret line after ⌘↑ = %d, want the second change's start %d: the key went to the start of the document instead of the change", got, want)
	}

	// ⇧⌘↓ is untouched: it still selects to the end of the document, the
	// editor's own binding, rather than walking the changes.
	pressNavKey(h, ui.KeyDown) // back to the third change
	requireDiffNavCounter(t, h, "3 / 3")
	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyDown)
	h.ui.Frame()
	if got, want := st.CursorPos().Line, st.New.LineCount()-1; got != want {
		t.Fatalf("caret line after ⇧⌘↓ = %d, want the document's last line %d: the editor lost its own binding", got, want)
	}
}

// ⌘F8 and ⇧⌘F8 keep mygo's own behavior with the focus in the diff: they
// walk the changes, and past the last one they wrap around to the first —
// the walk the change navigation's keys deliberately do not share.
func TestDiffNavKeysF8Unchanged(t *testing.T) {
	h, _, _ := openNavKeysHistoryDiff(t, "diffnavkeys-f8")
	clickDiffLine(t, h, ui.RoleText, "row 07", true)
	requireDiffNavCounter(t, h, "1 / 3")

	h.ui.Key(ui.Cmd, ui.KeyF8)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "2 / 3")
	h.ui.Key(ui.Cmd, ui.KeyF8)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "3 / 3")
	// Past the last change ⌘F8 wraps to the first, where ⌘↓ would stop.
	h.ui.Key(ui.Cmd, ui.KeyF8)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 3")

	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyF8)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "3 / 3")
}

// The diff editors bind ⌘↑ and ⌘↓ to no command, taking the keys the
// navigation owns away from the editor's caret commands. The binding is on
// the panel's state for every diff it loads; with no window shortcut in
// reach — a bare tester shows the keys' own effect — ⌘↓ leaves the caret
// where it is, while a key the editor still owns (⇧⌘↓) moves it.
func TestDiffNavKeysEditorBindings(t *testing.T) {
	h, _, _ := openNavKeysHistoryDiff(t, "diffnavkeys-bindings")
	st := h.app.historyView.diff.state

	hasBinding := func(key ui.Key) bool {
		for _, b := range st.Bindings {
			if b.Mods == ui.Cmd && b.Key == key && b.Command == editor.NoCommand {
				return true
			}
		}
		return false
	}
	if !hasBinding(ui.KeyUp) {
		t.Fatalf("the diff state's bindings lack {Cmd, KeyUp, NoCommand}; bindings = %+v", st.Bindings)
	}
	if !hasBinding(ui.KeyDown) {
		t.Fatalf("the diff state's bindings lack {Cmd, KeyDown, NoCommand}; bindings = %+v", st.Bindings)
	}

	// The keys' effect without the navigation's window shortcut: a fresh
	// diff state with the same bindings in a bare tester, where nothing
	// registers them for the window. ⌘↓ must not reach the editor's
	// caret-at-end command.
	still := &editor.DiffState{
		Old:             editor.NewBuffer(navRowsContent(40, nil)),
		New:             editor.NewBuffer(navRowsContent(40, map[int]string{10: "row 10 edited", 30: "row 30 edited"})),
		Layout:          editor.DiffUnified,
		ExpandUnchanged: true,
		Bindings:        st.Bindings,
	}
	tt := ui.NewTester(func(c *ui.Context) {
		editor.DiffView(c.Key("probe-diff"), still).Grow(1).FillWidth()
	}, 400, 400)
	tt.Frame()
	node, ok := tt.Access("row 02")
	if !ok {
		t.Fatalf("no row access node in the bare diff; texts=%q", tt.Texts())
	}
	tt.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	tt.Frame()
	before := still.CursorPos().Line
	tt.Key(ui.Cmd, ui.KeyDown)
	tt.Frame()
	if got := still.CursorPos().Line; got != before {
		t.Fatalf("⌘↓ moved the caret of a bound editor from line %d to %d: the NoCommand binding does not take the key away", before, got)
	}
	// Positive control: the same editor still answers a key it owns —
	// without it a caret that never moves would pass vacuously.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyDown)
	tt.Frame()
	if got, want := still.CursorPos().Line, still.New.LineCount()-1; got != want {
		t.Fatalf("⇧⌘↓ moved the bare editor's caret to line %d, want the document's last line %d", got, want)
	}
}
