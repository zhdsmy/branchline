package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
)

// lineHistoryDiffCommits are the hashes of the shared fixture's commits.
type lineHistoryDiffCommits struct {
	c1, c2, c3, c4 string
}

// lineHistoryDiffFixture builds the repository the diff line history tests
// share. demo.txt is born 45 lines in the create commit; revise rewrites
// line 5 into two lines, drops lines 20–22 outright and rewrites line 40,
// the three edits far enough apart to difft as three separate hunks; rename
// moves the file to renamed.txt while rewriting line 8 and dropping line
// 33; binary adds a binary file. Every diff of the file's history then
// offers something the entry can act on: revisions apart, a pure deletion
// with an empty new side, and a rename whose old side reads another path.
func lineHistoryDiffFixture(t *testing.T, name string) (*gitRepoFixture, lineHistoryDiffCommits) {
	t.Helper()
	repo := newGitRepo(t, name)
	lines := make([]string, 0, 45)
	for i := 1; i <= 45; i++ {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	var fx lineHistoryDiffCommits
	fx.c1 = repo.CommitFile("demo.txt", linesText(lines...), "create demo")

	v2 := make([]string, 0, 46)
	for i, l := range lines {
		switch i {
		case 4:
			v2 = append(v2, "line 05 v2a", "line 05 v2b")
		case 19, 20, 21:
			// Lines 20, 21 and 22 are dropped outright.
		case 39:
			v2 = append(v2, "line 40 v2")
		default:
			v2 = append(v2, l)
		}
	}
	fx.c2 = repo.CommitFile("demo.txt", linesText(v2...), "revise demo")

	v3 := make([]string, 0, 42)
	for _, l := range v2 {
		switch l {
		case "line 08":
			v3 = append(v3, "line 08 v3")
		case "line 33":
			// Line 33 is dropped in the rename commit.
		default:
			v3 = append(v3, l)
		}
	}
	repo.WriteFile("demo.txt", linesText(v3...))
	repo.Git("mv", "demo.txt", "renamed.txt")
	repo.Git("add", "--", "renamed.txt")
	repo.Git("commit", "-m", "rename demo")
	fx.c3 = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	repo.WriteFile("bin.dat", string([]byte{0x00, 0x01, 0x02, 0x03, 0x89, 0x00, 0x04, 0x05}))
	repo.Git("add", "--", "bin.dat")
	repo.Git("commit", "-m", "add binary")
	fx.c4 = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return repo, fx
}

// diffLHInvocationCounters count the git invocations of one test's executor
// record by kind: the line history reads themselves (any argument opening
// with -L), the log of the file history, and the blame.
type diffLHInvocationCounters struct {
	lreads, logs, blames int
}

func diffLHCount(rec *commandRecorder) diffLHInvocationCounters {
	hasL := func(args []string) bool {
		for _, a := range args {
			if strings.HasPrefix(a, "-L") {
				return true
			}
		}
		return false
	}
	return diffLHInvocationCounters{
		lreads: rec.countInvocations(hasL),
		logs: rec.countInvocations(func(args []string) bool {
			return gitSubcommandIs(args, "log") && !hasL(args)
		}),
		blames: rec.countInvocations(func(args []string) bool {
			return gitSubcommandIs(args, "blame")
		}),
	}
}

// openRecordingHistoryHarness opens the fixture's repository with every
// executor invocation recorded, as openRecordingChangesHarness does for the
// working tree's tests, and lands on the History page.
func openRecordingHistoryHarness(t *testing.T, f *gitRepoFixture) (*testHarness, *commandRecorder) {
	t.Helper()
	rec := &commandRecorder{}
	h := newTestApp(t)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	openHistoryPage(t, h, f.StoreRepo())
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	// The detail pane of the History page is short: the fixture's whole-file
	// diff is taller than it, and a line below the fold is not rendered for
	// the tests to hover. The window grows and the commit list's share of
	// the split shrinks, both as the user's own controls do, so every line
	// of the diff is in view.
	h.ui.SetSize(1200, 1500)
	h.app.historyView.splitSize = 150
	h.ui.Frame()
	return h, rec
}

// Opening the inspector straight into the line history of a range reads
// exactly the one git log -L of the lines asked: neither the blame nor the
// file history's log runs, the bar names the range at the revision, the
// control gains its third segment, and the list matches git log -L.
func TestOpenLineHistoryAtReadsOnce(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-open-once")
	rec := &commandRecorder{}
	h := newTestApp(t)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	h.openRepo(repo.StoreRepo())
	h.drain()

	before := diffLHCount(rec)
	h.app.openLineHistoryAt(pageChanges, "demo.txt", fx.c2, 5, 6)
	h.drain()
	after := diffLHCount(rec)

	st := h.app.fileInspectorUI()
	if !st.open || st.mode != inspectorModeLines {
		t.Fatalf("inspector open=%v mode=%d, want open in Line History", st.open, st.mode)
	}
	if st.lines.rev != fx.c2 || st.lines.start != 5 || st.lines.end != 6 {
		t.Fatalf("line range = %d..%d at %q, want 5..6 at %q", st.lines.start, st.lines.end, st.lines.rev, fx.c2)
	}
	if st.path != "demo.txt" || st.blameRev != fx.c2 {
		t.Fatalf("inspector path=%q blameRev=%q, want demo.txt at %q", st.path, st.blameRev, fx.c2)
	}
	if got := after.lreads - before.lreads; got != 1 {
		t.Fatalf("git log -L invocations = %d, want exactly 1", got)
	}
	if got := after.logs - before.logs; got != 0 {
		t.Fatalf("git log invocations = %d, want none: the file history never reads", got)
	}
	if got := after.blames - before.blames; got != 0 {
		t.Fatalf("git blame invocations = %d, want none: the blame never reads", got)
	}
	if !h.ui.HasText("Lines 5–6 at " + short7(fx.c2)) {
		t.Fatalf("missing range badge; texts=%q", h.ui.Texts())
	}
	for _, seg := range []string{"File History", "Blame", "Line History"} {
		if _, ok := h.ui.AccessByRole(ui.RoleRadio, seg); !ok {
			t.Fatalf("segment %q missing; texts=%q", seg, h.ui.Texts())
		}
	}
	if seg, ok := h.ui.AccessByRole(ui.RoleRadio, "Line History"); !ok || !seg.Checked {
		t.Fatalf("Line History segment = %+v (found %v), want checked", seg, ok)
	}

	oracle := lineHistoryOracleApp(t, repo, "demo.txt", 5, 6, fx.c2)
	if len(oracle) == 0 {
		t.Fatal("fixture: git log -L lists nothing for lines 5..6")
	}
	if len(st.lines.commits) != len(oracle) {
		t.Fatalf("line history commits = %d, oracle = %d", len(st.lines.commits), len(oracle))
	}
	for i, hash := range oracle {
		if st.lines.commits[i].Hash != hash {
			t.Fatalf("commit %d = %q, oracle = %q", i, st.lines.commits[i].Hash, hash)
		}
	}
}

// assertNoLineHistoryButton fails when the action bar's history entry of
// any range shows: neither the button nor its text may render.
func assertNoLineHistoryButton(t *testing.T, h *testHarness, what string) {
	t.Helper()
	for _, a := range h.ui.AccessAll() {
		if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, "Show History of Line") {
			t.Fatalf("%s shows the history entry %q", what, a.Name)
		}
	}
	for _, txt := range h.ui.Texts() {
		if strings.HasPrefix(txt, "Show History of Line") {
			t.Fatalf("%s renders the history entry text %q", what, txt)
		}
	}
}

// lineHistoryButton finds the action bar's history entry by its exact
// label, failing the test when it is missing.
func lineHistoryButton(t *testing.T, h *testHarness, label string) ui.AccessInfo {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no %q button; texts=%q", label, h.ui.Texts())
	}
	return info
}

// assertLineHistoryState verifies the inspector stands in Line History for
// the exact range, file and revision the click was to open, and that its
// list matches git log -L of them.
func assertLineHistoryState(t *testing.T, h *testHarness, repo *gitRepoFixture, path, rev string, start, end int) {
	t.Helper()
	st := h.app.fileInspectorUI()
	if !st.open || st.mode != inspectorModeLines {
		t.Fatalf("inspector open=%v mode=%d, want open in Line History", st.open, st.mode)
	}
	if !st.lines.active {
		t.Fatal("line history mode not active")
	}
	if st.lines.rev != rev || st.lines.start != start || st.lines.end != end {
		t.Fatalf("line range = %d..%d at %q, want %d..%d at %q", st.lines.start, st.lines.end, st.lines.rev, start, end, rev)
	}
	if st.path != path || st.blameRev != rev {
		t.Fatalf("inspector path=%q blameRev=%q, want %q at %q", st.path, st.blameRev, path, rev)
	}
	badge := "Lines " + itoa(start) + "–" + itoa(end) + " at " + short7(rev)
	if start == end {
		badge = "Line " + itoa(start) + " at " + short7(rev)
	}
	if !h.ui.HasText(badge) {
		t.Fatalf("missing badge %q; texts=%q", badge, h.ui.Texts())
	}
	oracle := lineHistoryOracleApp(t, repo, path, start, end, rev)
	if len(oracle) == 0 {
		t.Fatalf("oracle of %s %d..%d at %s lists nothing — the fixture cannot show a list", path, start, end, short7(rev))
	}
	if len(st.lines.commits) != len(oracle) {
		t.Fatalf("line history commits = %d, oracle = %d", len(st.lines.commits), len(oracle))
	}
	for i, hash := range oracle {
		if st.lines.commits[i].Hash != hash {
			t.Fatalf("commit %d = %q, oracle = %q", i, st.lines.commits[i].Hash, hash)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// Hovering a change of a commit's diff on the History page offers the
// history of the lines the change covers on its new side: the button reads
// the range in the commit's file lines, and clicking it opens the inspector
// straight into the line history of them at the commit — one git log -L
// and nothing else.
func TestDiffLineHistoryEntryHoverOpens(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-hover")
	h, rec := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c2, "revise demo")
	h.drain()
	hoverDiffLine(t, h, ui.RoleInsertion, "line 05 v2a", true)

	// The replacement rewrote line 5 into lines 5 and 6: the button reads
	// the new side's range in the commit's file lines.
	info := lineHistoryButton(t, h, "Show History of Lines 5–6")
	if info.Disabled {
		t.Fatal("history entry disabled over an ordinary change")
	}
	before := diffLHCount(rec)
	mustClick(t, h, "Show History of Lines 5–6")
	h.drain()

	assertLineHistoryState(t, h, repo, "demo.txt", fx.c2, 5, 6)
	st := h.app.fileInspectorUI()
	if st.originPage != pageHistory {
		t.Fatalf("origin page = %d, want pageHistory", st.originPage)
	}
	for _, seg := range []string{"File History", "Blame", "Line History"} {
		if _, ok := h.ui.AccessByRole(ui.RoleRadio, seg); !ok {
			t.Fatalf("segment %q missing; texts=%q", seg, h.ui.Texts())
		}
	}
	if seg, ok := h.ui.AccessByRole(ui.RoleRadio, "Line History"); !ok || !seg.Checked {
		t.Fatalf("Line History segment = %+v (found %v), want checked", seg, ok)
	}
	after := diffLHCount(rec)
	if got := after.lreads - before.lreads; got != 1 {
		t.Fatalf("git log -L invocations = %d, want exactly 1", got)
	}
	if got := after.logs - before.logs; got != 0 {
		t.Fatalf("git log invocations = %d, want none", got)
	}
	if got := after.blames - before.blames; got != 0 {
		t.Fatalf("git blame invocations = %d, want none", got)
	}
}

// A change whose new side is empty — a pure deletion — acts on its old
// side instead: the lines it removed, in the file as the parent commit had
// it, walked at the parent.
func TestDiffLineHistoryEntryPureDeletion(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-deletion")
	h, _ := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c2, "revise demo")
	h.drain()
	// The deletion of lines 20–22 leaves no lines on the new side: the
	// pointer rests on the unchanged line at the deletion's place, which
	// counts as the same change.
	hoverDiffLine(t, h, ui.RoleText, "line 23", true)

	info := lineHistoryButton(t, h, "Show History of Lines 20–22")
	if info.Disabled {
		t.Fatal("history entry disabled over a pure deletion")
	}
	mustClick(t, h, "Show History of Lines 20–22")
	h.drain()

	assertLineHistoryState(t, h, repo, "demo.txt", fx.c1, 20, 22)
}

// With lines selected, the button acts on the selection rather than the
// change under the pointer: the selection's own range in the lines of its
// side, new or old.
func TestDiffLineHistoryEntrySelectionRange(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-sel")
	h, _ := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c2, "revise demo")
	h.drain()

	// Select context line 4 through the first added line (file lines 4–5) on
	// the new side: the range differs from the change itself (5–6), proving
	// an overlapping new-side selection overrides the hunk's own span.
	node := diffAccessNode(t, h, ui.RoleText, "line 04", true)
	h.ui.ClickAt(node.Bounds.X-3, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()
	clickDiffLineGutter(t, h, ui.RoleInsertion, "line 05 v2a", true)
	hoverDiffLine(t, h, ui.RoleInsertion, "line 05 v2a", true)
	info := lineHistoryButton(t, h, "Show History of Lines 4–5")
	if info.Disabled {
		t.Fatal("history entry disabled over an overlapping new-side selection")
	}

	// Hovering a separate change that does not overlap the 4–5 selection
	// falls back to that change's own range (file line 38) rather than
	// acting on the unrelated selection.
	hoverDiffLine(t, h, ui.RoleInsertion, "line 40 v2", true)
	if other := lineHistoryButton(t, h, "Show History of Line 38"); other.Disabled {
		t.Fatal("history entry disabled over a non-overlapping change")
	}

	// Returning to the overlapped change restores the 4–5 selection range
	// and opens its line history.
	hoverDiffLine(t, h, ui.RoleInsertion, "line 05 v2a", true)
	mustClick(t, h, "Show History of Lines 4–5")
	h.drain()
	assertLineHistoryState(t, h, repo, "demo.txt", fx.c2, 4, 5)

	closeInspector(t, h)
	h.ui.Frame()

	// Two of the three deleted lines selected on the old side: the button
	// leaves out the third, proving the selection acts in place of the
	// change — the hunk alone would read Lines 20–22.
	clickDiffLineGutter(t, h, ui.RoleDeletion, "line 20", false)
	clickDiffLineGutter(t, h, ui.RoleDeletion, "line 21", true)
	// The clicks leave the pointer in the old side's gutter, where no
	// change activates for the bar; crossing the window first walks it
	// onto the text as a user's does.
	h.ui.Move(600, 500)
	h.ui.Frame()
	hoverDiffLine(t, h, ui.RoleText, "line 23", true)
	info = lineHistoryButton(t, h, "Show History of Lines 20–21")
	if info.Disabled {
		t.Fatal("history entry disabled over an overlapping old-side selection")
	}
	mustClick(t, h, "Show History of Lines 20–21")
	h.drain()
	assertLineHistoryState(t, h, repo, "demo.txt", fx.c1, 20, 21)
}

// A selection spanning two separate changes of the diff is never a
// contiguous range of the file: the button still shows, reading the outer
// lines, but disabled, exactly as a disjoint choice in the blame is.
func TestDiffLineHistoryEntryCrossHunkDisabled(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-cross")
	h, rec := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c2, "revise demo")
	h.drain()
	// Whole-file diffs are one hunk top to bottom: separate changes need
	// the changes-only view, whose hunks end where the file has no edits.
	mustClick(t, h, "Show Entire File")
	h.drain()

	clickDiffLineGutter(t, h, ui.RoleInsertion, "line 05 v2b", false)
	clickDiffLineGutter(t, h, ui.RoleInsertion, "line 40 v2", true)
	hoverDiffLine(t, h, ui.RoleInsertion, "line 40 v2", true)

	// The outer lines are file lines 6 and 38 of the new side.
	info := lineHistoryButton(t, h, "Show History of Lines 6–38")
	if !info.Disabled {
		t.Fatalf("cross-hunk selection enabled the history entry: %+v", info)
	}
	before := diffLHCount(rec)
	st := h.app.fileInspectorUI()
	wasOpen := st.open
	if err := h.ui.Click("Show History of Lines 6–38"); err == nil {
		h.ui.Frame()
	}
	h.drain()
	if after := diffLHCount(rec); after.lreads != before.lreads {
		t.Fatalf("clicking the disabled entry ran git log -L: %d -> %d", before.lreads, after.lreads)
	}
	if st.open != wasOpen {
		t.Fatal("clicking the disabled entry moved the inspector")
	}
}

// In a rename commit, the two sides are different files: a change's new
// lines walk at the commit under the new name, and the lines it removed
// walk at the parent under the name the file then had.
func TestDiffLineHistoryEntryRenameSides(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-rename")
	h, _ := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c3, "rename demo")
	h.drain()
	// The diff of the rename with edits shows the change of line 8.
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "line 08 v3") {
		t.Fatalf("fixture: rename diff insertions = %q, want line 08 v3", ins)
	}

	// New side: the modification of line 8 walks at the rename commit in
	// renamed.txt.
	hoverDiffLine(t, h, ui.RoleInsertion, "line 08 v3", true)
	// v2 grew one line at line 5: the edit stands at file line 9 of v3.
	info := lineHistoryButton(t, h, "Show History of Line 9")
	if info.Disabled {
		t.Fatal("history entry disabled over the rename's edit")
	}
	mustClick(t, h, "Show History of Line 9")
	h.drain()
	assertLineHistoryState(t, h, repo, "renamed.txt", fx.c3, 9, 9)

	closeInspector(t, h)
	h.ui.Frame()

	// Old side: the line dropped in the rename commit — v2's line 31, its
	// text line 33 — walks at the parent in demo.txt, the name the file
	// carried there.
	hoverDiffLine(t, h, ui.RoleText, "line 34", true)
	info = lineHistoryButton(t, h, "Show History of Line 31")
	if info.Disabled {
		t.Fatal("history entry disabled over the rename's deletion")
	}
	mustClick(t, h, "Show History of Line 31")
	h.drain()
	assertLineHistoryState(t, h, repo, "demo.txt", fx.c2, 31, 31)
}

// The comparison of two commits reads its old side at the base and its new
// side at the target: the same entry on the same file walks a different
// revision on either side of the range diff.
func TestDiffLineHistoryEntryCompareRevisions(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-compare")
	h, _ := openRecordingHistoryHarness(t, repo)

	selectComparePair(t, h, fx.c3, "rename demo", fx.c1, "create demo")
	h.drain()

	// The range c1..c3 diffs demo.txt into renamed.txt: the edit of line 8
	// walks the new side at the target commit under the new name.
	hoverDiffLine(t, h, ui.RoleInsertion, "line 08 v3", true)
	info := lineHistoryButton(t, h, "Show History of Line 9")
	if info.Disabled {
		t.Fatal("history entry disabled over the comparison's edit")
	}
	mustClick(t, h, "Show History of Line 9")
	h.drain()
	assertLineHistoryState(t, h, repo, "renamed.txt", fx.c3, 9, 9)

	closeInspector(t, h)
	h.ui.Frame()

	// The lines the range dropped walk the old side at the base commit —
	// c1, never c2 — under the name the file then had. Lines 20 and 21 are
	// the first two of the three the range drops together.
	hoverDiffLine(t, h, ui.RoleText, "line 23", true)
	info = lineHistoryButton(t, h, "Show History of Lines 20–22")
	if info.Disabled {
		t.Fatal("history entry disabled over the comparison's deletion")
	}
	mustClick(t, h, "Show History of Lines 20–22")
	h.drain()
	assertLineHistoryState(t, h, repo, "demo.txt", fx.c1, 20, 22)
}

// Clicking the entry in the diff of the inspector's own File History closes
// and reopens the inspector straight into the line history: the panel the
// click came from is gone with the old inspector, the walk reads once, and
// switching to Blame afterwards reads the file at the same revision.
func TestDiffLineHistoryEntryFromInspectorFileHistory(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-inspector")
	h, rec := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c3, "rename demo")
	h.drain()
	chooseFileMenuItem(t, h, fileRowLabel("renamed.txt"), "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if st.mode != inspectorModeHistory || st.diff.req.Kind != diffview.KindCommitFile {
		t.Fatalf("fixture: inspector mode=%d diff kind=%d, want File History's commit diff", st.mode, st.diff.req.Kind)
	}
	// The newest commit of the file's list is auto-selected: the rename
	// commit's own diff, with the edit of line 8.
	hoverDiffLine(t, h, ui.RoleInsertion, "line 08 v3", true)
	info := lineHistoryButton(t, h, "Show History of Line 9")
	if info.Disabled {
		t.Fatal("history entry disabled in the inspector's File History diff")
	}

	before := diffLHCount(rec)
	mustClick(t, h, "Show History of Line 9")
	h.drain()

	assertLineHistoryState(t, h, repo, "renamed.txt", fx.c3, 9, 9)
	if st.histCommits != nil {
		t.Fatalf("reopening into Line History left %d File History commits behind", len(st.histCommits))
	}
	after := diffLHCount(rec)
	if after.lreads-before.lreads != 1 {
		t.Fatalf("git log -L invocations = %d, want exactly 1", after.lreads-before.lreads)
	}
	if after.logs-before.logs != 0 {
		t.Fatalf("git log invocations = %d, want none", after.logs-before.logs)
	}
	if after.blames-before.blames != 0 {
		t.Fatalf("git blame invocations = %d, want none", after.blames-before.blames)
	}

	// Switching to Blame reads the same revision: the file at the commit
	// the entry pinned, lines carrying the blame of the rename commit.
	if err := h.ui.Click("Blame"); err != nil {
		t.Fatalf("click Blame segment: %v", err)
	}
	h.drain()
	if st.mode != inspectorModeBlame {
		t.Fatalf("mode after Blame click = %d, want blame", st.mode)
	}
	if st.blameRev != fx.c3 {
		t.Fatalf("blameRev = %q, want the entry's revision %q", st.blameRev, fx.c3)
	}
	if len(st.blameLines) == 0 || st.blameErr != nil {
		t.Fatalf("blame at the entry's revision: lines=%d err=%v", len(st.blameLines), st.blameErr)
	}

	// Switch back to File History and click the pure deletion in the rename
	// commit: both path (demo.txt) and revision (c2) change from the
	// inspector's previous (renamed.txt, c3), proving the reopen updates the
	// inspector's path and blame revision rather than keeping stale ones.
	if err := h.ui.Click("File History"); err != nil {
		t.Fatalf("click File History segment: %v", err)
	}
	h.drain()
	hoverDiffLine(t, h, ui.RoleText, "line 34", true)
	info = lineHistoryButton(t, h, "Show History of Line 31")
	if info.Disabled {
		t.Fatal("history entry disabled over pure deletion in inspector File History diff")
	}
	before = diffLHCount(rec)
	mustClick(t, h, "Show History of Line 31")
	h.drain()
	assertLineHistoryState(t, h, repo, "demo.txt", fx.c2, 31, 31)
	if st.histCommits != nil {
		t.Fatalf("reopening on old side left %d File History commits behind", len(st.histCommits))
	}
	after = diffLHCount(rec)
	if after.lreads-before.lreads != 1 || after.logs-before.logs != 0 || after.blames-before.blames != 0 {
		t.Fatalf("reopen on old side invocations = %+v (before %+v), want 1 log -L and 0 log/blame", after, before)
	}
	if err := h.ui.Click("Blame"); err != nil {
		t.Fatalf("click Blame segment after old-side reopen: %v", err)
	}
	h.drain()
	if st.mode != inspectorModeBlame || st.path != "demo.txt" || st.blameRev != fx.c2 {
		t.Fatalf("after Blame click: mode=%d path=%q rev=%q, want blame demo.txt@%q", st.mode, st.path, st.blameRev, fx.c2)
	}
	if len(st.blameLines) == 0 || st.blameErr != nil {
		t.Fatalf("blame at reopened old revision: lines=%d err=%v", len(st.blameLines), st.blameErr)
	}
}

// The entry belongs to the commit diffs of the History page and the
// inspector's File History alone. Every other diff keeps its bars as they
// were: the search results' commit diff — the search page has no inspector
// — the comparison against the working tree, whose new side is not a
// commit at all, the line history's own patches, and the working-tree
// diffs of Local Changes, whose action bar stays Stage and Discard.
func TestDiffLineHistoryEntryAbsentElsewhere(t *testing.T) {
	t.Run("search page commit diff", func(t *testing.T) {
		repo, fx := lineHistoryDiffFixture(t, "lh-absent-search")
		h, _ := openRecordingHistoryHarness(t, repo)

		openSearchView(t, h)
		submitSearchQuery(t, h, "revise")
		if err := h.ui.Click(searchRowLabel(fx.c2, "revise demo")); err != nil {
			t.Fatalf("click search result: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.drain()
		hoverDiffLine(t, h, ui.RoleInsertion, "line 05 v2a", true)
		assertNoLineHistoryButton(t, h, "the search page's commit diff")
	})

	t.Run("compare with local", func(t *testing.T) {
		repo, fx := lineHistoryDiffFixture(t, "lh-absent-local")
		h, _ := openRecordingHistoryHarness(t, repo)

		// The working tree moves renamed.txt so the comparison shows a diff.
		repo.WriteFile("renamed.txt", linesText(append([]string{"worktree head"}, strings.Split(strings.TrimSuffix(repo.Git("show", "HEAD:renamed.txt"), "\n"), "\n")...)...))
		h.app.session.Reload()
		h.drain()
		enterCompareLocal(t, h, fx.c1, "create demo")
		h.drain()
		hv := &h.app.historyView
		if hv.mode != historyCompareLocal {
			t.Fatalf("fixture: mode = %d, want compare with local", hv.mode)
		}
		// The file list selects the binary addition first: choose the text
		// file so its diff shows.
		mustClick(t, h, fileRowLabel("renamed.txt"))
		h.drain()
		if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) == 0 {
			t.Fatalf("fixture: compare-local diff shows no insertions; texts=%q", h.ui.Texts())
		}
		hoverDiffLine(t, h, ui.RoleInsertion, "worktree head", true)
		assertNoLineHistoryButton(t, h, "the compare-with-local diff")
	})

	t.Run("line history patch", func(t *testing.T) {
		repo, fx := lineHistoryDiffFixture(t, "lh-absent-patch")
		h, _ := openRecordingHistoryHarness(t, repo)

		h.app.openLineHistoryAt(pageHistory, "demo.txt", fx.c2, 5, 6)
		h.drain()
		st := h.app.fileInspectorUI()
		if st.diff.req.Kind != diffview.KindLineHistory {
			t.Fatalf("fixture: diff kind = %d, want the line history's own patch", st.diff.req.Kind)
		}
		if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) == 0 {
			t.Fatalf("fixture: line history patch shows no insertions; texts=%q", h.ui.Texts())
		}
		hoverDiffLine(t, h, ui.RoleInsertion, "line 05 v2a", true)
		assertNoLineHistoryButton(t, h, "the line history's own patch")
	})

	t.Run("local changes keep only the stage actions", func(t *testing.T) {
		repo, _ := lineHistoryDiffFixture(t, "lh-absent-changes")
		repo.WriteFile("renamed.txt", strings.Replace(repo.Git("show", "HEAD:renamed.txt"), "line 08 v3", "line 08 dirty", 1))

		h := openChangesHarness(t, repo)
		mustClick(t, h, "Unstaged renamed.txt")
		h.drain()
		hoverDiffLine(t, h, ui.RoleInsertion, "line 08 dirty", true)
		if _, ok := h.ui.AccessByRole(ui.RoleButton, "Stage Hunk"); !ok {
			t.Fatalf("the working-tree diff lost its Stage Hunk button; texts=%q", h.ui.Texts())
		}
		assertNoLineHistoryButton(t, h, "the working-tree diff")
	})

	t.Run("binary diff", func(t *testing.T) {
		repo, fx := lineHistoryDiffFixture(t, "lh-absent-binary")
		h, _ := openRecordingHistoryHarness(t, repo)

		clickCommitRow(t, h, fx.c4, "add binary")
		h.drain()
		if !h.ui.HasText("Binary file") {
			t.Fatalf("fixture: binary diff did not show its placeholder; texts=%q", h.ui.Texts())
		}
		h.ui.Move(600, 700)
		h.ui.Frame()
		assertNoLineHistoryButton(t, h, "the binary diff")
	})

	t.Run("mode change with edits", func(t *testing.T) {
		repo := newGitRepo(t, "lh-absent-mode")
		repo.CommitFile("script.sh", "echo one\necho two\n", "add script")
		repo.WriteFile("script.sh", "echo one\necho two updated\n")
		repo.Git("add", "--chmod=+x", "--", "script.sh")
		repo.Git("commit", "-m", "chmod and edit")
		hash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

		h, _ := openRecordingHistoryHarness(t, repo)
		clickCommitRow(t, h, hash, "chmod and edit")
		h.drain()
		if h.app.historyView.diff.state == nil {
			t.Fatal("fixture: mode-change-with-edits diff did not render a text diff state")
		}
		hoverDiffLine(t, h, ui.RoleInsertion, "echo two updated", true)
		assertNoLineHistoryButton(t, h, "the mode-change commit diff")
	})

	t.Run("symlink change", func(t *testing.T) {
		repo := newGitRepo(t, "lh-absent-link")
		repo.CommitFile("base.txt", "base\n", "initial")
		link := filepath.Join(repo.Path(), "link1")
		if err := os.Symlink("base.txt", link); err != nil {
			t.Fatal(err)
		}
		repo.Git("add", "--", "link1")
		repo.Git("commit", "-m", "add symlink")
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other-target", link); err != nil {
			t.Fatal(err)
		}
		repo.Git("add", "--", "link1")
		repo.Git("commit", "-m", "retarget symlink")
		hash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

		h, _ := openRecordingHistoryHarness(t, repo)
		clickCommitRow(t, h, hash, "retarget symlink")
		h.drain()
		if h.app.historyView.diff.state == nil {
			t.Fatal("fixture: symlink diff did not render a diff state")
		}
		hoverDiffLine(t, h, ui.RoleInsertion, "other-target", true)
		assertNoLineHistoryButton(t, h, "the symlink commit diff")
	})

	t.Run("submodule change", func(t *testing.T) {
		repo := newGitRepo(t, "lh-absent-sub")
		c1 := repo.CommitFile("base.txt", "one\n", "first")
		c2 := repo.CommitFile("base.txt", "two\n", "second")
		repo.Git("update-index", "--add", "--cacheinfo", "160000,"+c1+",sub")
		repo.Git("commit", "-m", "add sub")
		repo.Git("update-index", "--cacheinfo", "160000,"+c2+",sub")
		repo.Git("commit", "-m", "move sub")
		hash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

		h, _ := openRecordingHistoryHarness(t, repo)
		clickCommitRow(t, h, hash, "move sub")
		h.drain()
		if h.app.historyView.diff.state == nil {
			t.Fatal("fixture: submodule diff did not render a diff state")
		}
		hoverDiffLine(t, h, ui.RoleInsertion, "Subproject commit "+c2, true)
		assertNoLineHistoryButton(t, h, "the submodule commit diff")
	})
}

// A fresh diff replaces the viewer wholesale: lines selected in one
// commit's diff do not survive into the next one's.
func TestDiffLineHistoryEntrySelectionDiesWithDiff(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-seldie")
	h, _ := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c2, "revise demo")
	h.drain()
	clickDiffLineGutter(t, h, ui.RoleInsertion, "line 05 v2a", false)
	if st := h.app.historyView.diff.state; st == nil {
		t.Fatal("diff state missing after loading")
	} else if _, ok := st.SelectedLines(); !ok {
		t.Fatal("fixture: the gutter click selected no lines")
	}

	clickCommitRow(t, h, fx.c3, "rename demo")
	h.drain()
	st := h.app.historyView.diff.state
	if st == nil {
		t.Fatal("diff state missing after switching commits")
	}
	if _, ok := st.SelectedLines(); ok {
		t.Fatal("the line selection survived into another commit's diff")
	}
}

// A root commit's diff is against the empty tree: its changes are additions
// with no old side, and the entry walks them at the commit itself.
func TestDiffLineHistoryEntryRootCommit(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-root")
	h, _ := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c1, "create demo")
	h.drain()
	hoverDiffLine(t, h, ui.RoleInsertion, "line 05", true)

	// The creation adds the file whole: the change covers every line.
	info := lineHistoryButton(t, h, "Show History of Lines 1–45")
	if info.Disabled {
		t.Fatal("history entry disabled over the root commit's addition")
	}
	mustClick(t, h, "Show History of Lines 1–45")
	h.drain()
	assertLineHistoryState(t, h, repo, "demo.txt", fx.c1, 1, 45)
}

// Steady frames on a commit diff must not allocate per frame to wire the line
// history action bar: once the panel caches its renderer closure, repeated
// syncLineActions calls do zero heap allocations.
func TestDiffLineHistoryEntrySyncAllocatesNothing(t *testing.T) {
	repo, fx := lineHistoryDiffFixture(t, "lh-entry-sync-alloc")
	h, _ := openRecordingHistoryHarness(t, repo)

	clickCommitRow(t, h, fx.c2, "revise demo")
	h.drain()

	d := &h.app.historyView.diff
	if d.state == nil || !diffLineHistoryEntryEligible(d) {
		t.Fatal("fixture: commit diff is not eligible for line history actions")
	}
	// Warm the panel's cached renderer once, as the first rendered frame does.
	d.syncLineActions(h.app.session, "history-diff", h.app.pal)
	allocs := testing.AllocsPerRun(100, func() {
		d.syncLineActions(h.app.session, "history-diff", h.app.pal)
	})
	if allocs != 0 {
		t.Fatalf("syncLineActions allocates %.1f per frame on a commit diff, want 0", allocs)
	}
}
