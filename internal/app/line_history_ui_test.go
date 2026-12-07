package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// lineHistoryCountExec counts git log invocations carrying a -L range spec
// while delegating everything to the real executor, so mode-switch tests
// can prove no re-read runs.
type lineHistoryCountExec struct {
	delegate git.Executor

	mu     sync.Mutex
	lruns  int
	largs  [][]string
	totalc int
}

func (e *lineHistoryCountExec) Describe() string { return e.delegate.Describe() }

func (e *lineHistoryCountExec) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	e.mu.Lock()
	e.totalc++
	// The defensive -c pairs of the line-history read lead the invocation,
	// so the range spec is not necessarily the first argument.
	for _, a := range args {
		if strings.HasPrefix(a, "-L") {
			e.lruns++
			e.largs = append(e.largs, append([]string(nil), args...))
			break
		}
	}
	e.mu.Unlock()
	return e.delegate.Run(ctx, stdin, args...)
}

func (e *lineHistoryCountExec) lcount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lruns
}

func (e *lineHistoryCountExec) totalCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.totalc
}

func (e *lineHistoryCountExec) lastLArgs() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.largs) == 0 {
		return nil
	}
	return append([]string(nil), e.largs[len(e.largs)-1]...)
}

// lineHistoryBlockerExecutor blocks the first git invocation carrying a -L
// range spec until release is closed or the command's context ends, and
// delegates everything — every later -L invocation included. entered closes
// when the first one starts, so a test knows the read reached git.
type lineHistoryBlockerExecutor struct {
	delegate    git.Executor
	release     chan struct{}
	entered     chan struct{}
	enteredOnce sync.Once
	releaseOnce sync.Once

	mu       sync.Mutex
	seenOnce bool
	firstCtx context.Context
}

func newLineHistoryBlockerExecutor(t *testing.T, delegate git.Executor) *lineHistoryBlockerExecutor {
	t.Helper()
	e := &lineHistoryBlockerExecutor{
		delegate: delegate,
		release:  make(chan struct{}),
		entered:  make(chan struct{}),
	}
	t.Cleanup(e.unblock)
	return e
}

func (e *lineHistoryBlockerExecutor) Describe() string { return e.delegate.Describe() }

func (e *lineHistoryBlockerExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	isL := false
	for _, a := range args {
		if strings.HasPrefix(a, "-L") {
			isL = true
		}
	}
	if isL {
		e.mu.Lock()
		first := !e.seenOnce
		e.seenOnce = true
		e.mu.Unlock()
		if first {
			e.mu.Lock()
			e.firstCtx = ctx
			e.mu.Unlock()
			e.enteredOnce.Do(func() { close(e.entered) })
			select {
			case <-e.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return e.delegate.Run(ctx, stdin, args...)
}

func (e *lineHistoryBlockerExecutor) unblock() {
	e.releaseOnce.Do(func() { close(e.release) })
}

func (e *lineHistoryBlockerExecutor) awaitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-e.entered:
	case <-time.After(queueTimeout):
		t.Fatal("timed out waiting for the line history command to start")
	}
}

// openBlameLinesHarness builds the app over the fixture, opens the blame of
// path, selects the contiguous range of lines first..last through real
// clicks, and opens the line history through the row's real context menu.
// Nothing is drained after the menu choice: the caller decides how the
// read's posts are consumed.
func openBlameLinesHarness(t *testing.T, h *testHarness, first, last int) {
	t.Helper()
	label := func(n int) string { return "Blame Line " + strconv.Itoa(n) }
	if err := h.ui.Click(label(first)); err != nil {
		t.Fatalf("click %s: %v\ntexts=%q", label(first), err, h.ui.Texts())
	}
	h.ui.Frame()
	if last != first {
		if err := h.ui.ClickWith(ui.Shift, label(last)); err != nil {
			t.Fatalf("shift-click %s: %v\ntexts=%q", label(last), err, h.ui.Texts())
		}
		h.ui.Frame()
	}
	if err := h.ui.RightClick(label(first)); err != nil {
		t.Fatalf("right-click %s: %v\ntexts=%q", label(first), err, h.ui.Texts())
	}
	h.ui.Frame()
	item := "Show History of Line " + strconv.Itoa(first)
	if last != first {
		item = "Show History of Lines " + strconv.Itoa(first) + "–" + strconv.Itoa(last)
	}
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q: %v; menu=%q", item, err, h.ui.Menu())
	}
}

// Opening the line history of the chosen blame lines switches the inspector
// to the third mode: the segmented control offers Line History from then
// on, the top bar names the range and the revision it is walked at, the
// list holds exactly the commits of git log -L, and the diff panel shows
// the patch of the chosen commit — the lines of the range alone. Before
// the mode was ever entered the control offers only the two modes.
func TestLineHistoryModeOpensWithThreeSegments(t *testing.T) {
	repo := blameStreamFixture(t, "lh-open")
	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Before anything was chosen, the control offers the two modes only.
	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	if _, ok := h.ui.AccessByRole(ui.RoleRadio, "Line History"); ok {
		t.Fatal("Line History segment rendered before the mode was ever entered")
	}
	for _, seg := range []string{"File History", "Blame"} {
		if _, ok := h.ui.AccessByRole(ui.RoleRadio, seg); !ok {
			t.Fatalf("segment %q missing; texts=%q", seg, h.ui.Texts())
		}
	}

	st := h.app.fileInspectorUI()
	head := headOf(t, repo)
	openBlameLinesHarness(t, h, 3, 5)
	h.drain()

	if st.mode != inspectorModeLines {
		t.Fatalf("mode = %d, want inspectorModeLines", st.mode)
	}
	// The control gained the third segment and it is the chosen one.
	seg, ok := h.ui.AccessByRole(ui.RoleRadio, "Line History")
	if !ok {
		t.Fatalf("Line History segment missing after entering; texts=%q", h.ui.Texts())
	}
	if !seg.Checked {
		t.Fatalf("Line History segment access = %+v, want Checked", seg)
	}
	// The bar names the range at the resolved revision: the blame from
	// Local Changes pins HEAD to the snapshot's commit, so the badge is
	// Lines 3–5 at its short hash.
	if !h.ui.HasText("Lines 3–5 at " + short7(head)) {
		t.Fatalf("missing range badge; texts=%q", h.ui.Texts())
	}

	// The list matches git log -L exactly. The blame fixture's range 3-5 —
	// lines 3, 4 and 5 — changed in three commits of the ten-line file.
	oracle := lineHistoryOracleApp(t, repo, "code.txt", 3, 5, head)
	if len(st.lines.commits) != len(oracle) {
		t.Fatalf("line history commits = %d, oracle = %d", len(st.lines.commits), len(oracle))
	}
	for i, hash := range oracle {
		if st.lines.commits[i].Hash != hash {
			t.Fatalf("commit %d = %q, oracle = %q", i, st.lines.commits[i].Hash, hash)
		}
	}

	// The range 3-5 covers lines 3, 4 and 5: of the fixture's commits only
	// the tweak of line 4 and the file's creation touch it — the tweak of
	// line 7 never enters the list.
	for _, cm := range st.lines.commits {
		if cm.Subject == "tweak seven" {
			t.Fatalf("commit outside the range listed: %+v", cm)
		}
	}

	// The newest commit of the range is auto-selected and its patch renders
	// in the diff panel: the tweak of line 4, one insertion and one
	// deletion, and nothing of the lines outside the range.
	if st.lines.sel != 0 {
		t.Fatalf("lines.sel = %d, want 0 (the newest commit)", st.lines.sel)
	}
	first := st.lines.commits[0]
	if first.Subject != "tweak four" {
		t.Fatalf("fixture: newest range commit = %q, want tweak four", first.Subject)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "line 4 tweaked") {
		t.Fatalf("diff insertions = %q, want line 4 tweaked", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); !containsString(del, "line 4") {
		t.Fatalf("diff deletions = %q, want line 4", del)
	}
	// The patch is of the range alone: line 7's tweak never shows, not even
	// as context.
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); containsString(ins, "line 7 tweaked") {
		t.Fatalf("diff shows the insertion of line 7, outside the range: %q", ins)
	}

	// Choosing the creation commit shows its patch instead: the lines of
	// the range arrive, all insertions.
	second := st.lines.commits[1]
	if second.Subject != "base" {
		t.Fatalf("fixture: oldest range commit = %q, want base", second.Subject)
	}
	if err := h.ui.Click("Line History Commit " + short7(second.Hash) + " " + second.Subject); err != nil {
		t.Fatalf("click second line-history row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "line 3") || !containsString(ins, "line 4") {
		t.Fatalf("diff insertions of the creation commit = %q, want the range's lines", ins)
	}
}

// lineHistoryOracleApp runs git log -L<start>,<end>:<path> --format=%H in
// the fixture and returns the commit hashes in order.
func lineHistoryOracleApp(t *testing.T, repo *gitRepoFixture, path string, start, end int, rev string) []string {
	t.Helper()
	spec := "-L" + strconv.Itoa(start) + "," + strconv.Itoa(end) + ":" + path
	out := repo.Git("log", spec, "--format=%H", rev)
	var hashes []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if len(line) == 40 || len(line) == 64 {
			hexOnly := true
			for _, c := range line {
				if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
					hexOnly = false
				}
			}
			if hexOnly {
				hashes = append(hashes, line)
			}
		}
	}
	return hashes
}

// While the read runs the pane reads Loading history…; a failed read shows
// the error with a retry that recovers; a range nothing ever changed reads
// No commits changed these lines; a walk hitting the limit notes it at the
// list's end.
func TestLineHistoryModeStates(t *testing.T) {
	t.Run("loading and error with retry", func(t *testing.T) {
		repo := blameStreamFixture(t, "lh-states")
		h := newTestApp(t)
		ex := newLineHistoryBlockerExecutor(t, &git.LocalExecutor{Dir: repo.Path()})
		h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(ex) }
		h.openRepo(repo.StoreRepo())
		h.drain()

		chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
		h.drain()
		openBlameLinesHarness(t, h, 3, 5)
		h.ui.Frame()
		if !h.ui.HasText("Loading history…") {
			t.Fatalf("missing loading state; texts=%q", h.ui.Texts())
		}
		ex.awaitEntered(t)
		ex.unblock()
		h.drain()
		st := h.app.fileInspectorUI()
		if len(st.lines.commits) == 0 {
			t.Fatal("line history did not load after the release")
		}
		if h.ui.HasText("Loading history…") {
			t.Fatal("loading state stuck after completion")
		}

		// A failed read: hide the objects and open another range.
		objects := repo.Path() + "/.git/objects"
		backup := repo.Path() + "/.git/objects-backup"
		if err := os.Rename(objects, backup); err != nil {
			t.Fatalf("hide objects: %v", err)
		}
		if err := h.ui.Click("Blame"); err != nil {
			t.Fatalf("click Blame segment: %v", err)
		}
		h.ui.Frame()
		openBlameLinesHarness(t, h, 6, 6)
		h.drain()
		if st.lines.err == nil {
			t.Fatal("expected a line history error with hidden objects")
		}
		if !h.ui.HasText("Failed to load line history") {
			t.Fatalf("missing failure message; texts=%q", h.ui.Texts())
		}
		if err := os.Rename(backup, objects); err != nil {
			t.Fatalf("restore objects: %v", err)
		}
		if err := h.ui.Click("Retry Line History"); err != nil {
			t.Fatalf("click Retry Line History: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.drain()
		if st.lines.err != nil {
			t.Fatalf("line history error after retry: %v", st.lines.err)
		}
		if len(st.lines.commits) == 0 {
			t.Fatal("no commits after retry")
		}
	})
}

// writeLineHistoryFakeGit writes a git answering any invocation holding a
// -L range spec itself, printing the canned output and exiting 0, while
// every other command reaches the real git.
func writeLineHistoryFakeGit(t *testing.T, output string) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		realGit = "/usr/bin/git"
	}
	outFile := filepath.Join(t.TempDir(), "line-history-out.txt")
	if err := os.WriteFile(outFile, []byte(output), 0o644); err != nil {
		t.Fatalf("write canned line history output: %v", err)
	}
	script := "#!/bin/sh\n" +
		"for _a in \"$@\"; do\n" +
		"  case \"$_a\" in -L*)\n" +
		"    cat " + git.ShellQuote(outFile) + "\n" +
		"    exit 0 ;;\n" +
		"  esac\n" +
		"done\n" +
		"exec " + git.ShellQuote(realGit) + " \"$@\"\n"
	dir := t.TempDir()
	fake := filepath.Join(dir, "git")
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatalf("write line history fake git: %v", err)
	}
	return fake
}

// A line history read answering with no commits at all — which real git
// produces only in constructions the UI cannot reach, since the file's own
// creation always walks with the range — shows the empty state. A walk
// filling the limit notes Showing the latest 200 commits under the list.
func TestLineHistoryModeEmptyAndLimitCopy(t *testing.T) {
	t.Run("empty result", func(t *testing.T) {
		repo := blameStreamFixture(t, "lh-empty-state")
		fake := writeLineHistoryFakeGit(t, "")
		ex := &git.LocalExecutor{Dir: repo.Path(), Git: fake}
		h := openBlameHarness(t, repo, "code.txt", ex)
		h.drain()
		openBlameLinesHarness(t, h, 3, 5)
		h.drain()
		if !h.ui.HasText("No commits changed these lines") {
			t.Fatalf("missing empty line history state; texts=%q", h.ui.Texts())
		}
	})

	t.Run("exact limit hides notice", func(t *testing.T) {
		repo := blameStreamFixture(t, "lh-limit-exact")
		// Exactly 200 commits: nothing was truncated, so the cap notice must
		// not appear even though the list holds the full 200 commits.
		var b strings.Builder
		for i := 1; i <= 200; i++ {
			hash := fmt.Sprintf("%040x", i)
			fmt.Fprintf(&b, "\x1e%s\x1f\x1fAda\x1fada@x.io\x1f1700000000\x1f\x1fchange %d\n\n", hash, i)
		}
		fake := writeLineHistoryFakeGit(t, b.String())
		ex := &git.LocalExecutor{Dir: repo.Path(), Git: fake}
		h := openBlameHarness(t, repo, "code.txt", ex)
		h.drain()
		openBlameLinesHarness(t, h, 3, 5)
		h.drain()
		st := h.app.fileInspectorUI()
		if len(st.lines.commits) != 200 {
			t.Fatalf("commits = %d, want the 200 canned records", len(st.lines.commits))
		}
		if h.ui.HasText("Showing the latest 200 commits") {
			t.Fatalf("limit notice rendered when commit count exactly equals limit; texts=%q", h.ui.Texts())
		}
	})

	t.Run("over limit truncates and shows notice", func(t *testing.T) {
		repo := blameStreamFixture(t, "lh-limit-over")
		// 201 records (limit+1): more commits exist past the cap, so the list
		// keeps only the newest 200 and renders the cap notice underneath.
		var b strings.Builder
		for i := 1; i <= 201; i++ {
			hash := fmt.Sprintf("%040x", i)
			fmt.Fprintf(&b, "\x1e%s\x1f\x1fAda\x1fada@x.io\x1f1700000000\x1f\x1fchange %d\n\n", hash, i)
		}
		fake := writeLineHistoryFakeGit(t, b.String())
		ex := &git.LocalExecutor{Dir: repo.Path(), Git: fake}
		h := openBlameHarness(t, repo, "code.txt", ex)
		h.drain()
		openBlameLinesHarness(t, h, 3, 5)
		h.drain()
		st := h.app.fileInspectorUI()
		if len(st.lines.commits) != 200 {
			t.Fatalf("commits = %d, want 200 (truncated from 201)", len(st.lines.commits))
		}
		if !h.ui.HasText("Showing the latest 200 commits") {
			t.Fatalf("missing the limit notice; texts=%q", h.ui.Texts())
		}
	})

	t.Run("real git requests limit+1 and distinguishes exact from truncated", func(t *testing.T) {
		origLimit := lineHistoryUILimit
		lineHistoryUILimit = 3
		t.Cleanup(func() { lineHistoryUILimit = origLimit })

		repo := newGitRepo(t, "lh-limit-real")
		repo.CommitFile("f.txt", "a\nv1\nc\n", "c1")
		repo.CommitFile("f.txt", "a\nv2\nc\n", "c2")
		repo.CommitFile("f.txt", "a\nv3\nc\n", "c3")
		repo.WriteFile("f.txt", "a\nv3\nc\ndirty\n")

		ex := &lineHistoryCountExec{delegate: &git.LocalExecutor{Dir: repo.Path()}}
		h := openBlameHarness(t, repo, "f.txt", ex)
		h.drain()
		openBlameLinesHarness(t, h, 2, 2)
		h.drain()

		// Exactly 3 commits with limit 3: git was asked for -n 4 (limit+1),
		// all 3 commits render, and no truncation notice appears.
		args := ex.lastLArgs()
		hasN4 := false
		for i := 0; i+1 < len(args); i++ {
			if args[i] == "-n" && args[i+1] == "4" {
				hasN4 = true
				break
			}
		}
		if !hasN4 {
			t.Fatalf("git log -L args = %q, want -n 4 (limit+1)", args)
		}
		st := h.app.fileInspectorUI()
		if len(st.lines.commits) != 3 {
			t.Fatalf("exact-limit commits = %d, want 3", len(st.lines.commits))
		}
		if h.ui.HasText("Showing the latest 3 commits") {
			t.Fatalf("limit notice rendered for exact 3-commit history; texts=%q", h.ui.Texts())
		}

		// Adding a 4th commit to line 2 pushes past the cap: the UI keeps
		// only the newest 3 commits and shows the truncation notice.
		closeInspector(t, h)
		repo.CommitFile("f.txt", "a\nv4\nc\n", "c4")
		repo.WriteFile("f.txt", "a\nv4\nc\ndirty\n")
		h.app.session.Reload()
		h.drain()
		chooseFileMenuItem(t, h, "Unstaged f.txt", "Blame…")
		h.drain()
		openBlameLinesHarness(t, h, 2, 2)
		h.drain()

		if len(st.lines.commits) != 3 {
			t.Fatalf("truncated commits = %d, want 3", len(st.lines.commits))
		}
		if st.lines.commits[0].Subject != "c4" || st.lines.commits[2].Subject != "c2" {
			t.Fatalf("truncated list = [%s..%s], want [c4..c2]", st.lines.commits[0].Subject, st.lines.commits[2].Subject)
		}
		if !h.ui.HasText("Showing the latest 3 commits") {
			t.Fatalf("missing truncation notice for 4-commit history with limit 3; texts=%q", h.ui.Texts())
		}
	})
}

// A merge commit whose resolution edited the tracked lines lists in the
// walk — git log -L prints no patch for it — and the diff panel of a
// non-merge commit of the range still parses fine.
func TestLineHistoryMergeCommitInList(t *testing.T) {
	repo := newGitRepo(t, "lh-merge")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CommitFile("f.txt", "a\nb\nc\n", "create f")
	repo.Git("checkout", "-q", "-b", "side")
	repo.WriteFile("f.txt", "a\nBSIDE\nc\n")
	repo.Git("commit", "-qam", "side edit")
	repo.Checkout("main")
	repo.WriteFile("f.txt", "a\nb\nc\nd\n")
	repo.Git("commit", "-qam", "main appends")
	repo.Git("merge", "--no-ff", "--no-commit", "side")
	repo.WriteFile("f.txt", "a\nBMERGED\nc\nd\n")
	repo.Git("add", "f.txt")
	repo.Git("commit", "-m", "merge resolves line two")
	repo.WriteFile("f.txt", "a\nBMERGED\nc\nd\nuncommitted\n")

	h := openBlameHarness(t, repo, "f.txt", nil)
	h.drain()
	openBlameLinesHarness(t, h, 2, 2)
	h.drain()

	st := h.app.fileInspectorUI()
	if st.lines.err != nil {
		t.Fatalf("line history errored: %v", st.lines.err)
	}
	var mergeIdx = -1
	for i, cm := range st.lines.commits {
		if cm.Subject == "merge resolves line two" {
			mergeIdx = i
		}
	}
	if mergeIdx < 0 {
		t.Fatalf("the merge commit missing from the line history: %+v", st.lines.commits)
	}
	mc := st.lines.commits[mergeIdx]
	if len(mc.Parents) != 2 {
		t.Fatalf("merge commit parents = %q, want 2", mc.Parents)
	}
	if mc.Patch != "" {
		t.Fatalf("merge commit patch = %q, want empty: git prints no patch for it", mc.Patch)
	}
	// Selecting the merge shows the diff panel's empty state, not an error
	// or a stale patch of another commit.
	if err := h.ui.Click("Line History Commit " + short7(mc.Hash) + " " + mc.Subject); err != nil {
		t.Fatalf("click merge row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if h.ui.HasText("Failed to load diff") {
		t.Fatal("the merge's empty patch rendered as a diff failure")
	}
	if !h.ui.HasText("No diff to display") || !h.ui.HasText("This file has no textual changes.") {
		t.Fatalf("merge commit diff state missing its empty copy; texts=%q", h.ui.Texts())
	}
	for _, txt := range h.ui.Texts() {
		lower := strings.ToLower(txt)
		if strings.Contains(lower, "error") || strings.Contains(lower, "failed") {
			t.Fatalf("merge commit empty diff state contains error-like wording %q; texts=%q", txt, h.ui.Texts())
		}
	}
}

// Switching between Line History and the other modes never re-reads: the
// data loaded for the range survives the round trip and git log -L runs
// exactly once, and switching back to Line History shows the chosen commit
// and its patch as they were left.
func TestLineHistoryModeSwitchDoesNotReRead(t *testing.T) {
	repo := blameStreamFixture(t, "lh-noreload")
	ex := &lineHistoryCountExec{delegate: &git.LocalExecutor{Dir: repo.Path()}}
	h := newTestApp(t)
	h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(ex) }
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	openBlameLinesHarness(t, h, 3, 5)
	h.drain()

	st := h.app.fileInspectorUI()
	if len(st.lines.commits) == 0 {
		t.Fatal("setup: line history empty")
	}
	if n := ex.lcount(); n != 1 {
		t.Fatalf("git log -L invocations after opening = %d, want 1", n)
	}
	loaded := len(st.lines.commits)

	// Choose the oldest commit so the restoration is observable, then leave
	// for File History and Blame.
	last := len(st.lines.commits) - 1
	lastRow := st.lines.commits[last]
	if err := h.ui.Click("Line History Commit " + short7(lastRow.Hash) + " " + lastRow.Subject); err != nil {
		t.Fatalf("click oldest line-history row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.lines.sel != last {
		t.Fatalf("setup: lines.sel = %d, want %d", st.lines.sel, last)
	}

	if err := h.ui.Click("File History"); err != nil {
		t.Fatalf("click File History segment: %v", err)
	}
	h.drain()
	if st.mode != inspectorModeHistory {
		t.Fatalf("mode after File History click = %d", st.mode)
	}
	// File History's own read runs — the log and the diff it chains — but
	// no line history read.
	if err := h.ui.Click("Blame"); err != nil {
		t.Fatalf("click Blame segment: %v", err)
	}
	h.drain()
	if st.mode != inspectorModeBlame {
		t.Fatalf("mode after Blame click = %d", st.mode)
	}

	if err := h.ui.Click("Line History"); err != nil {
		t.Fatalf("click Line History segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.mode != inspectorModeLines {
		t.Fatalf("mode after Line History click = %d", st.mode)
	}
	if len(st.lines.commits) != loaded {
		t.Fatalf("commits after the round trip = %d, want the %d already loaded", len(st.lines.commits), loaded)
	}
	if st.lines.sel != last {
		t.Fatalf("selection after the round trip = %d, want the %d left behind", st.lines.sel, last)
	}
	// The diff panel shows the chosen commit's patch again, not the file
	// history's or nothing.
	if st.diff.req.Kind != diffLineHistory {
		t.Fatalf("diff kind after switching back = %d, want diffLineHistory", st.diff.req.Kind)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) == 0 {
		t.Fatal("diff panel empty after switching back to Line History")
	}
	if n := ex.lcount(); n != 1 {
		t.Fatalf("git log -L invocations across the round trip = %d, want exactly 1", n)
	}
}

// Entering another range while the first read is in flight cancels it: the
// blocked command's context dies, its late completion changes nothing, and
// the new range's commits land.
func TestLineHistoryRangeChangeCancelsRead(t *testing.T) {
	repo := blameStreamFixture(t, "lh-cancel-range")
	h := newTestApp(t)
	ex := newLineHistoryBlockerExecutor(t, &git.LocalExecutor{Dir: repo.Path()})
	h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(ex) }
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	st := h.app.fileInspectorUI()

	// Open lines 3-5; the read hangs in the blocked command.
	openBlameLinesHarness(t, h, 3, 5)
	ex.awaitEntered(t)

	// Switch back to blame and open a different range: the blocked read is
	// canceled, and the new read — not blocked, the blocker only holds the
	// first invocation — completes.
	if err := h.ui.Click("Blame"); err != nil {
		t.Fatalf("click Blame segment: %v", err)
	}
	h.ui.Frame()
	openBlameLinesHarness(t, h, 6, 8)
	// Entering the other range cancels the blocked read: its command's
	// context ends, so the git log -L it hung in is killed rather than left
	// running, and nothing it can still post is applied.
	ex.mu.Lock()
	firstCtx := ex.firstCtx
	ex.mu.Unlock()
	if firstCtx == nil {
		t.Fatal("the blocker never saw the first line-history command")
	}
	select {
	case <-firstCtx.Done():
	case <-time.After(queueTimeout):
		t.Fatal("the canceled read's context never ended after the range change")
	}
	h.drain()

	if st.lines.start != 6 || st.lines.end != 8 {
		t.Fatalf("range = %d..%d, want 6..8", st.lines.start, st.lines.end)
	}
	// The oracle of the new range must be what landed, never the old read's.
	oracle := lineHistoryOracleApp(t, repo, "code.txt", 6, 8, headOf(t, repo))
	if len(st.lines.commits) != len(oracle) {
		t.Fatalf("commits of the new range = %d, oracle = %d — a late result of the canceled read may have overwritten it", len(st.lines.commits), len(oracle))
	}
	for i, hash := range oracle {
		if st.lines.commits[i].Hash != hash {
			t.Fatalf("commit %d = %q, oracle = %q — late result pollution", i, st.lines.commits[i].Hash, hash)
		}
	}
	if st.lines.err != nil {
		t.Fatalf("the canceled read left its cancellation as an error: %v", st.lines.err)
	}
	if h.ui.HasText("Lines 3–5") {
		t.Fatalf("the old range's badge survived the range change; texts=%q", h.ui.Texts())
	}
}

// Closing the inspector cancels the in-flight line history read: the
// blocked command's context ends, and reopening starts over cleanly.
func TestLineHistoryCloseCancelsRead(t *testing.T) {
	repo := blameStreamFixture(t, "lh-cancel-close")
	h := newTestApp(t)
	ex := newLineHistoryBlockerExecutor(t, &git.LocalExecutor{Dir: repo.Path()})
	h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(ex) }
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	openBlameLinesHarness(t, h, 3, 5)
	ex.awaitEntered(t)

	closeInspector(t, h)
	// The cancellation must end the blocked command's context immediately,
	// without waiting for unblock to release it.
	ex.mu.Lock()
	firstCtx := ex.firstCtx
	ex.mu.Unlock()
	if firstCtx == nil {
		t.Fatal("the blocker never saw the line-history command")
	}
	select {
	case <-firstCtx.Done():
	case <-time.After(queueTimeout):
		t.Fatal("closing the inspector did not cancel the in-flight line-history command's context")
	}
	ex.unblock()
	h.drain()
	st := h.app.fileInspectorUI()
	if st.open {
		t.Fatal("inspector open after Close")
	}

	// Reopening selects a range afresh: the third segment is gone with the
	// old inspector state, and the new read completes.
	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	if _, ok := h.ui.AccessByRole(ui.RoleRadio, "Line History"); ok {
		t.Fatal("Line History segment survived the close into the reopened inspector")
	}
	openBlameLinesHarness(t, h, 3, 5)
	h.drain()
	if len(st.lines.commits) == 0 {
		t.Fatal("line history did not load after reopening")
	}
	if st.lines.err != nil {
		t.Fatalf("line history error after reopening: %v", st.lines.err)
	}
}

// Switching repositories with a line history read in flight closes the
// inspector and drops the read: nothing of the old repository's range
// survives, and the blocked command's context ends with the session's
// cancellation.
func TestLineHistoryRepoSwitchClosesAndCancels(t *testing.T) {
	repoA := blameStreamFixture(t, "lh-swap-a")
	repoB := newGitRepo(t, "lh-swap-b")
	repoB.CommitFile("b.txt", "b1\n", "commit in beta")

	h := newTestApp(t, repoB.StoreRepo())
	ex := newLineHistoryBlockerExecutor(t, &git.LocalExecutor{Dir: repoA.Path()})
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		if meta.Path == repoA.Path() {
			return git.New(ex)
		}
		return git.New(&git.LocalExecutor{Dir: meta.Path})
	}
	h.openRepo(repoA.StoreRepo())
	h.drain()

	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()
	openBlameLinesHarness(t, h, 3, 5)
	ex.awaitEntered(t)

	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("lh-swap-b"); err != nil {
		t.Fatalf("select lh-swap-b: %v", err)
	}
	h.ui.Frame()
	// Switching repositories must cancel the old session's in-flight line
	// history command before unblock releases it.
	ex.mu.Lock()
	firstCtx := ex.firstCtx
	ex.mu.Unlock()
	if firstCtx == nil {
		t.Fatal("the blocker never saw the line-history command")
	}
	select {
	case <-firstCtx.Done():
	case <-time.After(queueTimeout):
		t.Fatal("switching repositories did not cancel the in-flight line-history command's context")
	}
	ex.unblock()
	h.drain()

	st := h.app.fileInspectorUI()
	if st.open {
		t.Fatalf("inspector still open after the repository switch: path=%q", st.path)
	}
	if len(st.lines.commits) != 0 {
		t.Fatalf("line history commits survived the switch: %+v", st.lines.commits)
	}
	if h.app.session.Meta().Path != repoB.Path() || !h.app.session.Loaded() {
		t.Fatalf("session after switch = %q (loaded=%v), want lh-swap-b loaded", h.app.session.Meta().Path, h.app.session.Loaded())
	}
}

// setupScreenshotLineHistory captures the Line History mode of the file
// inspector: the bar naming the range and revision, the commit of the
// range chosen, and the head of its patch below. Every pixel-moving input
// is pinned — fixed authors, fixed timestamps — and the fixture's texts
// are short: glyphs dominate the baseline's size, so the capture stays
// within its budget only while the rows carry little of them.
func setupScreenshotLineHistory(t *testing.T) *testHarness {
	t.Helper()
	repo := newDetGitRepo(t, "line-history-fixture")
	repo.Git("config", "user.name", "A")
	repo.Git("config", "user.email", "a@x.io")
	base := screenshotFixtureTime
	detCommitFile(t, repo, base, "f", "a\nb\nc\n", "write f")
	detCommitFile(t, repo, base.Add(time.Hour), "f", "a\nb2\nc\n", "edit b")
	repo.WriteFile("f", "a\nb2\nc\nx\n")

	h := newSnapshotApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	chooseFileMenuItem(t, h, "Unstaged f", "Blame…")
	h.drain()
	openBlameLinesHarness(t, h, 2, 2)
	h.drain()

	// The capture keeps the bar, the list and the head of the patch: the
	// split moves up so the diff joins them without a band of empty list in
	// between. It is the user's own control, dragged here as a user would.
	st0 := h.app.fileInspectorUI()
	st0.splitSize = 60
	// The unified layout is the user's own choice: the patch's lines render
	// once instead of side by side, and the capture of them costs less.
	st0.diff.SetLayout(1) // editor.DiffUnified
	h.ui.Frame()

	st := h.app.fileInspectorUI()
	if st.mode != inspectorModeLines {
		t.Fatalf("line-history state mode = %d (open=%v), want lines", st.mode, st.open)
	}
	if len(st.lines.commits) == 0 {
		t.Fatal("line-history state has no commits")
	}
	if !h.ui.HasText("Line 2 at ") {
		t.Fatalf("line-history state missing the range badge; texts=%q", h.ui.Texts())
	}
	return h
}

// Over a real loopback SSH connection the line history of a range chosen in
// the blame of a server-side repository lists exactly the commits of the
// server's own git log -L, and the chosen commit's patch renders in the
// diff panel.
func TestLineHistoryLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	sshHistoryFixture(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHRepoInApp(t, h, repo)

	chooseFileMenuItem(t, h, "Unstaged history.txt", "Blame…")
	h.drain()
	openBlameLinesHarness(t, h, 2, 3)
	h.drain()

	st := h.app.fileInspectorUI()
	if st.mode != inspectorModeLines {
		t.Fatalf("mode over SSH = %d, want inspectorModeLines", st.mode)
	}
	if st.lines.err != nil {
		t.Fatalf("SSH line history errored: %v", st.lines.err)
	}

	// The list matches the server's own git log -L exactly. Lines 2-3 of
	// the fixture changed in two commits: their creation, and nothing else —
	// line one and line four changed in the others, outside the range.
	wantOut := srv.RunGit(t, repo.Path, "log", "-L2,3:history.txt", "--format=%H", "HEAD")
	var oracle []string
	for _, line := range strings.Split(wantOut, "\n") {
		line = strings.TrimSpace(line)
		if len(line) == 40 || len(line) == 64 {
			hexOnly := true
			for _, c := range line {
				if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
					hexOnly = false
				}
			}
			if hexOnly {
				oracle = append(oracle, line)
			}
		}
	}
	if len(oracle) == 0 {
		t.Fatal("fixture: the server's git log -L lists no commits")
	}
	if len(st.lines.commits) != len(oracle) {
		t.Fatalf("SSH line history commits = %d, server oracle = %d", len(st.lines.commits), len(oracle))
	}
	for i, hash := range oracle {
		if st.lines.commits[i].Hash != hash {
			t.Fatalf("SSH commit %d = %q, oracle = %q", i, st.lines.commits[i].Hash, hash)
		}
	}

	// The newest commit of the range is the file's creation: its patch adds
	// lines two and three, and choosing it renders exactly them — nothing of
	// the lines outside the range.
	if st.lines.commits[0].Subject != "create history" {
		t.Fatalf("newest range commit over SSH = %q, want create history", st.lines.commits[0].Subject)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "two") || !containsString(ins, "three") {
		t.Fatalf("SSH diff insertions = %q, want the range's lines two and three", ins)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); containsString(ins, "one") || containsString(ins, "four") {
		t.Fatalf("SSH diff leaks lines outside the range: %q", ins)
	}

	// The badge names the range at the revision the blame resolved to: the
	// server-side HEAD commit.
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	if !h.ui.HasText("Lines 2–3 at " + short7(head)) {
		t.Fatalf("missing the SSH range badge; texts=%q", h.ui.Texts())
	}
}

// Opening Blame from History's All Files view pins the blame at that
// commit rather than HEAD; entering Line History from that blame walks
// git log -L at that pinned revision (excluding newer commits) and shows
// its short hash in the top bar. Reopening Blame at a different commit
// clears any prior line selection.
func TestLineHistoryFromHistoryAllFilesBlame(t *testing.T) {
	repo := newGitRepo(t, "lh-all-files")
	c1 := repo.CommitFile("tracked.txt", "l1\nl2\nl3 v1\nl4\nl5\n", "create tracked")
	c2 := repo.CommitFile("tracked.txt", "l1\nl2\nl3 v2\nl4\nl5\n", "edit line 3 v2")
	c3 := repo.CommitFile("tracked.txt", "l1\nl2\nl3 v3\nl4\nl5\n", "edit line 3 v3")

	// Select the older commit c2 in History and switch its detail pane to
	// All Files, then open Blame on tracked.txt from the tree's row menu.
	h := openAllFilesAtCommit(t, repo, c2, "edit line 3 v2")
	if err := h.ui.RightClick(fileRowLabel("tracked.txt")); err != nil {
		t.Fatalf("right-click tracked.txt in All Files: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Blame…"); err != nil {
		t.Fatalf("choose Blame… from All Files: %v", err)
	}
	h.drain()

	st := h.app.fileInspectorUI()
	if st.mode != inspectorModeBlame || st.blameRev != c2 {
		t.Fatalf("inspector mode=%d rev=%q, want blame at %s", st.mode, st.blameRev, c2)
	}

	// Open Line History of lines 2-4 from this commit-pinned Blame.
	openBlameLinesHarness(t, h, 2, 4)
	h.drain()

	if st.mode != inspectorModeLines || st.lines.rev != c2 {
		t.Fatalf("line history mode=%d rev=%q, want lines at %s", st.mode, st.lines.rev, c2)
	}
	if !h.ui.HasText("Lines 2–4 at " + short7(c2)) {
		t.Fatalf("top bar missing pinned range badge Lines 2–4 at %s; texts=%q", short7(c2), h.ui.Texts())
	}
	oracleC2 := lineHistoryOracleApp(t, repo, "tracked.txt", 2, 4, c2)
	if len(oracleC2) != 2 || oracleC2[0] != c2 || oracleC2[1] != c1 {
		t.Fatalf("fixture oracle at c2 = %v, want [%s %s]", oracleC2, c2, c1)
	}
	if len(st.lines.commits) != len(oracleC2) {
		t.Fatalf("line history commits at c2 = %d, want %d (must not include newer c3)", len(st.lines.commits), len(oracleC2))
	}
	for i, hash := range oracleC2 {
		if st.lines.commits[i].Hash != hash {
			t.Fatalf("commit %d at c2 = %q, want %q", i, st.lines.commits[i].Hash, hash)
		}
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "l3 v2") || containsString(ins, "l3 v3") {
		t.Fatalf("diff insertions at c2 = %q, want l3 v2 and not l3 v3", ins)
	}

	// Switching back to Blame still has lines 2-4 chosen; closing and
	// opening Blame on the newer commit c3 clears the selection and walks
	// from c3 instead.
	if err := h.ui.Click("Blame"); err != nil {
		t.Fatalf("click Blame segment: %v", err)
	}
	h.ui.Frame()
	if got := blameSelectionKeys(st); !keysEqual(got, 2, 3, 4) {
		t.Fatalf("blame selection before version switch = %s, want 2,3,4", keysString(got))
	}
	closeInspector(t, h)
	if err := h.ui.Click("Commit " + short7(c3) + " edit line 3 v3"); err != nil {
		t.Fatalf("select commit c3: %v", err)
	}
	h.drain()
	if err := h.ui.RightClick(fileRowLabel("tracked.txt")); err != nil {
		t.Fatalf("right-click tracked.txt at c3: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Blame…"); err != nil {
		t.Fatalf("choose Blame… at c3: %v", err)
	}
	h.drain()
	if st.blameRev != c3 {
		t.Fatalf("blameRev after switching commit = %q, want %s", st.blameRev, c3)
	}
	if got := blameSelectionKeys(st); len(got) != 0 {
		t.Fatalf("blame selection survived revision change: %s", keysString(got))
	}
	openBlameLinesHarness(t, h, 2, 4)
	h.drain()
	if !h.ui.HasText("Lines 2–4 at " + short7(c3)) {
		t.Fatalf("top bar missing badge Lines 2–4 at %s; texts=%q", short7(c3), h.ui.Texts())
	}
	if len(st.lines.commits) != 3 || st.lines.commits[0].Hash != c3 {
		t.Fatalf("line history commits at c3 = %d (first=%v), want 3 starting at %s", len(st.lines.commits), st.lines.commits, c3)
	}
}

// Line History shares the file inspector's diff panel with File History:
// selecting commits in Line History runs no git command and shows no
// Stage/Unstage/Discard actions; returning to an already-loaded File History
// restores File History's diff rather than leaving Line History's patch on
// screen; and starting a fresh Line History read clears any stale diff while
// loading.
func TestLineHistorySharedDiffSyncAndReadOnly(t *testing.T) {
	t.Run("zero git on diff selection, no stage buttons, and File History diff restored", func(t *testing.T) {
		repo := blameStreamFixture(t, "lh-shared-diff")
		ex := &lineHistoryCountExec{delegate: &git.LocalExecutor{Dir: repo.Path()}}
		h := newTestApp(t)
		h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(ex) }
		h.openRepo(repo.StoreRepo())
		h.drain()

		// Load File History first so its commits and full-file diff are loaded.
		chooseFileMenuItem(t, h, "Unstaged code.txt", "File History…")
		h.drain()
		st := h.app.fileInspectorUI()
		if st.diff.req.Kind != diffCommitFile {
			t.Fatalf("setup: File History diff kind = %d, want diffCommitFile", st.diff.req.Kind)
		}
		if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "line 7 tweaked") {
			t.Fatalf("setup: File History diff insertions = %q, want line 7 tweaked", ins)
		}

		// Enter Blame, then Line History for lines 3-5.
		if err := h.ui.Click("Blame"); err != nil {
			t.Fatalf("click Blame segment: %v", err)
		}
		h.drain()
		openBlameLinesHarness(t, h, 3, 5)
		h.drain()
		if st.diff.req.Kind != diffLineHistory {
			t.Fatalf("Line History diff kind = %d, want diffLineHistory", st.diff.req.Kind)
		}
		if st.diff.state == nil || st.diff.state.HunkActions {
			t.Fatalf("diffLineHistory must not enable HunkActions; state=%+v", st.diff.state)
		}
		for _, forbidden := range []string{"Stage Hunk", "Stage Lines", "Unstage Hunk", "Unstage Lines", "Discard Hunk", "Discard Lines"} {
			if h.ui.HasText(forbidden) {
				t.Fatalf("diffLineHistory showed forbidden action %q; texts=%q", forbidden, h.ui.Texts())
			}
		}

		// Switching between commits in Line History must parse cached patches
		// without running any git command.
		before := ex.totalCount()
		second := st.lines.commits[1]
		if err := h.ui.Click("Line History Commit " + short7(second.Hash) + " " + second.Subject); err != nil {
			t.Fatalf("click second Line History commit: %v", err)
		}
		h.drain()
		if after := ex.totalCount(); after != before {
			t.Fatalf("selecting a Line History commit ran %d git commands, want 0", after-before)
		}
		if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "line 3") {
			t.Fatalf("second Line History commit diff insertions = %q, want line 3", ins)
		}

		// Returning to the already-loaded File History must restore File
		// History's commit diff instead of leaving diffLineHistory on screen.
		if err := h.ui.Click("File History"); err != nil {
			t.Fatalf("click File History segment: %v", err)
		}
		h.drain()
		if st.diff.req.Kind != diffCommitFile {
			t.Fatalf("diff kind after returning to File History = %d, want diffCommitFile", st.diff.req.Kind)
		}
		if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "line 7 tweaked") {
			t.Fatalf("File History diff insertions after return = %q, want line 7 tweaked", ins)
		}
	})

	t.Run("opening a fresh line range clears stale diff while loading", func(t *testing.T) {
		repo := blameStreamFixture(t, "lh-clear-diff")
		h := newTestApp(t)
		ex := newLineHistoryBlockerExecutor(t, &git.LocalExecutor{Dir: repo.Path()})
		h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(ex) }
		h.openRepo(repo.StoreRepo())
		h.drain()

		chooseFileMenuItem(t, h, "Unstaged code.txt", "File History…")
		h.drain()
		st := h.app.fileInspectorUI()
		if st.diff.req.Kind != diffCommitFile {
			t.Fatalf("setup: File History diff kind = %d, want diffCommitFile", st.diff.req.Kind)
		}
		if err := h.ui.Click("Blame"); err != nil {
			t.Fatalf("click Blame segment: %v", err)
		}
		h.drain()
		openBlameLinesHarness(t, h, 3, 5)
		ex.awaitEntered(t)
		h.ui.Frame()
		if st.diff.req.Kind != diffNone {
			t.Fatalf("stale diff remained while Line History was loading: kind=%d", st.diff.req.Kind)
		}
		ex.unblock()
		h.drain()
		if st.diff.req.Kind != diffLineHistory {
			t.Fatalf("diff kind after load finished = %d, want diffLineHistory", st.diff.req.Kind)
		}
	})
}
