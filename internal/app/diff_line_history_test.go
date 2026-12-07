package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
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
