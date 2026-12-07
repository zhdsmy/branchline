package app

import (
	"fmt"
	"slices"
	"strings"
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

// The Changes page's diff answers ⌘↓ and ⌘↑ the same way the History
// page's does: the navigation is the shared diff panel's, wherever it
// renders.
func TestDiffNavKeysChangesPage(t *testing.T) {
	_, h := openNavRowsDiff(t, "diffnavkeys-changes", "rows.txt", 40, 10, 30)
	requireDiffNavCounter(t, h, "– / 2")

	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "1 / 2")
	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "2 / 2")
	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "2 / 2")
	pressNavKey(h, ui.KeyUp)
	requireDiffNavCounter(t, h, "1 / 2")
}

// Text input keeps ⌘↑ and ⌘↓ for its own caret: with the commit message
// box focused and two lines typed, ⌘↑ moves the caret to the start of the
// text — typing there prepends — and the diff on the page does not walk.
func TestDiffNavKeysInCommitMessageInput(t *testing.T) {
	_, h := openNavRowsDiff(t, "diffnavkeys-input", "rows.txt", 40, 10, 30)
	requireDiffNavCounter(t, h, "– / 2")

	mustClick(t, h, "Commit message")
	h.ui.Type("first line")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Type("second line")
	h.ui.Frame()
	if got, want := h.app.changesView.message, "first line\nsecond line"; got != want {
		t.Fatalf("setup: commit message = %q, want %q", got, want)
	}

	h.ui.Key(ui.Cmd, ui.KeyUp)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "– / 2")
	// The caret answering ⌘↑ is what the key is for: typing lands at the
	// start of the text now, not at the end where typing left it.
	h.ui.Type("X")
	h.ui.Frame()
	if got, want := h.app.changesView.message, "Xfirst line\nsecond line"; got != want {
		t.Fatalf("commit message after typing = %q, want %q: ⌘↑ did not reach the input's caret", got, want)
	}

	h.ui.Key(ui.Cmd, ui.KeyDown)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "– / 2")
}

// While a dialog is open the navigation's window shortcuts wait behind it:
// pressing ⌘↓ with the discard confirmation up moves nothing in the diff,
// and closing the dialog hands the keys back. The modal hides the page
// from the accessibility tree, counter included, so the diff's state
// itself is the record of the keys doing nothing.
func TestDiffNavKeysWhileDialogOpen(t *testing.T) {
	_, h := openNavRowsDiff(t, "diffnavkeys-dialog", "rows.txt", 40, 10, 30)
	requireDiffNavCounter(t, h, "– / 2")
	st := h.app.changesView.diff.state
	if st == nil {
		t.Fatal("diff state missing")
	}
	requireUnmovedDiff := func() {
		t.Helper()
		if i, inside := st.CurrentHunk(); i != -1 || inside {
			t.Fatalf("the diff moved behind the dialog: hunk (%d, inside %v), want untouched (-1, false)", i, inside)
		}
	}

	mustClick(t, h, "Discard All")
	h.ui.Frame()
	if !h.ui.HasText("Discard changes?") {
		t.Fatalf("the discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	pressNavKey(h, ui.KeyDown)
	requireUnmovedDiff()
	pressNavKey(h, ui.KeyDown)
	requireUnmovedDiff()

	// Cancelling the dialog reopens the keys to the page behind it.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "1 / 2")
}

// A diff without changes of its own — the navigation does not render for
// it — leaves ⌘↓ free to fall wherever it falls, and nothing visible
// answers it: no count appears, and the page is exactly as before.
func TestDiffNavKeysWithoutNavigation(t *testing.T) {
	repo := newGitRepo(t, "diffnavkeys-nonav")
	commitImageFile(t, repo, "logo.png", pngImageBytes(t, 32, 32, diffImgRed), "add logo")
	writeImageFile(t, repo, "logo.png", pngImageBytes(t, 32, 32, diffImgBlue))

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Unstaged logo.png")
	h.drain()
	requireNoDiffNav(t, h)
	textsBefore := h.ui.Texts()

	pressNavKey(h, ui.KeyDown)
	pressNavKey(h, ui.KeyUp)
	requireNoDiffNav(t, h)
	if got := h.ui.Texts(); !slices.Equal(got, textsBefore) {
		t.Fatalf("the page changed with no navigation to answer the keys: before %q after %q", textsBefore, got)
	}
}

// Only one diff panel ever renders in a frame — every page renders its own
// in place of every other, the file inspector in place of its origin
// page's split, and the inspector's modes share the one panel of the
// inspector — so no two change navigations ever race for the keys. The pin
// for it: with the inspector open over the page's diff, ⌘↓ walks the
// inspector's diff, and the page's own diff state — kept, though unrendered
// — does not move.
func TestDiffNavKeysOnlyInspectorAnswers(t *testing.T) {
	repo := newGitRepo(t, "diffnavkeys-inspector")
	repo.CommitFile("rows.txt", navRowsContent(40, nil), "base rows")
	edited := repo.CommitFile("rows.txt", navRowsContent(40, map[int]string{
		10: "row 10 edited",
		30: "row 30 edited",
	}), "edit rows")
	// The working tree's own edit of two other rows is the page's diff.
	repo.WriteFile("rows.txt", navRowsContent(40, map[int]string{
		10: "row 10 edited",
		20: "row 20 edited again",
		30: "row 30 edited",
		35: "row 35 edited again",
	}))

	h := openChangesHarness(t, repo)

	// The page's own diff: the unstaged edit of the rows file, walked once.
	mustClick(t, h, "Unstaged rows.txt")
	h.drain()
	pageState := h.app.changesView.diff.state
	if pageState == nil {
		t.Fatal("the page's diff state missing")
	}
	requireDiffNavCounter(t, h, "– / 2")
	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "1 / 2")
	pageHunk, pageInside := pageState.CurrentHunk()

	// The inspector opens over the page for the same file: its own diff of
	// the file's history commit renders instead of the page's.
	chooseFileMenuItem(t, h, "Unstaged rows.txt", "File History…")
	h.drain()
	st := h.app.fileInspectorUI()
	if !st.open || st.originPage != pageChanges {
		t.Fatalf("inspector did not open over the changes page: open=%v origin=%v", st.open, st.originPage)
	}
	inspectorState := h.app.fileInspectorUI().diff.state
	if inspectorState == nil {
		t.Fatal("the inspector's diff state missing")
	}
	if inspectorState == pageState {
		t.Fatal("setup flaw: the inspector and the page share one diff state")
	}
	if len(inspectorState.Hunks()) == 0 {
		t.Fatalf("the inspector's diff of commit %s has no changes", short7(edited))
	}
	requireDiffNavCounter(t, h, "– / 2")

	// ⌘↓ walks the inspector's diff; the page's diff state does not move.
	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "1 / 2")
	if i, inside := inspectorState.CurrentHunk(); i != 0 || !inside {
		t.Fatalf("the inspector's diff hunk after ⌘↓ = (%d, inside %v), want inside the first change (0, true)", i, inside)
	}
	if i, inside := pageState.CurrentHunk(); i != pageHunk || inside != pageInside {
		t.Fatalf("the page's diff moved behind the inspector: hunk (%d, inside %v) became (%d, inside %v)",
			pageHunk, pageInside, i, inside)
	}
}

// Dismissing a modal that was opened while the diff held focus restores
// focus to the diff editor on a frame whose prior frame did not register
// the page's window shortcuts. Pressing ⌘↓ immediately afterwards delivers
// the key to the diff editor's input handler first; the NoCommand bindings
// make the editor decline it so it falls through to the navigation shortcut
// instead of jumping the caret to the end of the document.
func TestDiffNavKeysAfterModalDismissedFromDiff(t *testing.T) {
	h, _, _ := openNavKeysHistoryDiff(t, "diffnavkeys-modal-dismiss")
	rig := installMenuBar(h)
	st := h.app.historyView.diff.state
	hunks := st.Hunks()

	clickDiffLine(t, h, ui.RoleText, "row 07", true)
	requireDiffNavCounter(t, h, "1 / 3")

	openQuickLaunchThroughMenu(t, h, rig)
	// Settle one frame with the modal active so the window shortcut registry
	// drops the page's ⌘↑/⌘↓ shortcuts behind the modal.
	h.ui.Frame()
	// Clicking outside the palette dismisses it on pointer release; focus
	// returns to the diff editor before the next frame re-registers the
	// page's window shortcuts.
	h.ui.ClickAt(2, 2)
	if quickLaunchStateOf(h).palette.Open {
		t.Fatal("clicking the backdrop did not dismiss Quick Launch")
	}

	pressNavKey(h, ui.KeyDown)
	requireDiffNavCounter(t, h, "2 / 3")
	if got, want := st.CursorPos().Line, hunks[1].NewStart; got != want {
		t.Fatalf("caret line after dismissing modal and pressing ⌘↓ = %d, want second change %d (doc end %d)",
			got, want, st.New.LineCount()-1)
	}
}

// At the first and last change, pressing ⌘↑ and ⌘↓ keeps the navigation
// shortcuts registered so they do nothing rather than leaking to macOS
// scroll containers: neither the selection nor the visible scroll window of
// the Changes file list, the History commit list, or the History file list
// jumps to the top or bottom.
func TestDiffNavKeysAtEndsKeepListsStill(t *testing.T) {
	repo := newGitRepo(t, "diffnavkeys-list-ends")
	baseRows := navRowsContent(40, nil)
	editedRows := navRowsContent(40, map[int]string{
		10: "row 10 edited",
		30: "row 30 edited",
	})
	const fileCount = 24
	for i := 0; i < fileCount; i++ {
		repo.WriteFile(fmt.Sprintf("file-%02d.txt", i), baseRows)
	}
	repo.Git("add", "-A")
	repo.Git("commit", "-m", "base files")

	var midHash string
	for c := 1; c <= 10; c++ {
		if c == 5 {
			for i := 0; i < fileCount; i++ {
				repo.WriteFile(fmt.Sprintf("file-%02d.txt", i), editedRows)
			}
			repo.Git("add", "-A")
			repo.Git("commit", "-m", "mid many files")
			midHash = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
			continue
		}
		repo.CommitFile("log.txt", fmt.Sprintf("entry %02d\n", c), fmt.Sprintf("commit %02d", c))
	}

	// Leave every tracked file modified in the working tree so the Changes
	// file list also overflows and scrolls.
	unstagedRows := navRowsContent(40, map[int]string{
		10: "row 10 unstaged",
		30: "row 30 unstaged",
	})
	for i := 0; i < fileCount; i++ {
		repo.WriteFile(fmt.Sprintf("file-%02d.txt", i), unstagedRows)
	}

	assertListStaysPut := func(h *testHarness, name string, list *ui.ListState, total int, checkSel func()) {
		t.Helper()
		first, last := list.Visible()
		if first <= 0 || last >= total-1 {
			t.Fatalf("%s: setup visible window = [%d,%d] of %d rows, want strictly inside the list so top/bottom scroll would move it",
				name, first, last, total)
		}
		assertUnchanged := func(step string) {
			t.Helper()
			checkSel()
			gotFirst, gotLast := list.Visible()
			if gotFirst != first || gotLast != last {
				t.Fatalf("%s (%s): visible window moved from [%d,%d] to [%d,%d]",
					name, step, first, last, gotFirst, gotLast)
			}
		}

		// Before first change: ⌘↑ is at the start end.
		requireDiffNavCounter(t, h, "– / 2")
		pressNavKey(h, ui.KeyUp)
		requireDiffNavCounter(t, h, "– / 2")
		assertUnchanged("⌘↑ before first change")

		// Walk to the last change and press ⌘↓ past the end.
		pressNavKey(h, ui.KeyDown)
		requireDiffNavCounter(t, h, "1 / 2")
		pressNavKey(h, ui.KeyDown)
		requireDiffNavCounter(t, h, "2 / 2")
		pressNavKey(h, ui.KeyDown)
		requireDiffNavCounter(t, h, "2 / 2")
		assertUnchanged("⌘↓ at last change")

		// Walk back to the first change and press ⌘↑ past the start.
		pressNavKey(h, ui.KeyUp)
		requireDiffNavCounter(t, h, "1 / 2")
		pressNavKey(h, ui.KeyUp)
		requireDiffNavCounter(t, h, "1 / 2")
		assertUnchanged("⌘↑ at first change")
	}

	// 1. Changes page file list.
	h := openChangesHarness(t, repo)
	h.app.changesView.list.ScrollTo(13, ui.Center)
	h.ui.Frame()
	mustClick(t, h, "Unstaged file-12.txt")
	h.drain()
	changesRows := len(h.app.changesView.listCache.rows)
	assertListStaysPut(h, "changes file list", &h.app.changesView.list, changesRows, func() {
		if got := h.app.changesView.selectedPath; got != "file-12.txt" || h.app.changesView.selectedStaged {
			t.Fatalf("changes selection = (%q, staged=%v), want (file-12.txt, false)", got, h.app.changesView.selectedStaged)
		}
	})

	// 2. History commit list.
	mustClick(t, h, "History")
	h.drain()
	hv := &h.app.historyView
	hv.splitSize = 110
	hv.list.ScrollTo(5, ui.Center)
	h.ui.Frame()
	clickCommitRow(t, h, midHash, "mid many files")
	h.drain()
	wantCommitSel := hv.listSel
	commitCount := len(h.app.session.Snapshot().Commits)
	assertListStaysPut(h, "history commit list", &hv.list, commitCount, func() {
		if hv.listSel != wantCommitSel {
			t.Fatalf("history commit selection = %d, want %d", hv.listSel, wantCommitSel)
		}
	})

	// 3. History file list.
	hv.fileList.ScrollTo(12, ui.Center)
	h.ui.Frame()
	mustClick(t, h, "File file-12.txt")
	h.drain()
	wantFileSel := hv.fileSel
	assertListStaysPut(h, "history file list", &hv.fileList, len(hv.files), func() {
		if hv.fileSel != wantFileSel {
			t.Fatalf("history file selection = %d, want %d", hv.fileSel, wantFileSel)
		}
	})
}
