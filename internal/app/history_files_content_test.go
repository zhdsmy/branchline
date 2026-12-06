package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// openAllFilesAtCommit opens the fixture repository on the History page,
// chooses the commit and switches the detail to All Files, the tree read
// drained.
func openAllFilesAtCommit(t *testing.T, repo *gitRepoFixture, hash, subject string) *testHarness {
	t.Helper()
	h := openHistoryFilesCommit(t, repo, hash, subject)
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	return h
}

// catFileCountingExecutor counts cat-file invocations at the executor,
// where nothing caps or truncates the record.
type catFileCountingExecutor struct {
	real git.Executor
	mu   sync.Mutex
	cat  int
}

func (e *catFileCountingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if gitSubcommandIs(args, "cat-file") {
		e.mu.Lock()
		e.cat++
		e.mu.Unlock()
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *catFileCountingExecutor) Describe() string { return e.real.Describe() }

func (e *catFileCountingExecutor) catFiles() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cat
}

// installCatFileCounter wraps the open repository's executor with the
// cat-file counter.
func installCatFileCounter(t *testing.T, h *testHarness) *catFileCountingExecutor {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("cannot count cat-file without an open repository")
	}
	counting := &catFileCountingExecutor{real: repo.Exec}
	real := repo.Exec
	repo.Exec = counting
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		repo.Exec = real
	})
	return counting
}

// historyContentTexts joins the text nodes of the frame for substring
// assertions on the content pane.
func historyContentTexts(h *testHarness) string {
	return strings.Join(h.ui.Texts(), "\n")
}

// The content pane of a text file shows its lines with their numbers: CRLF
// endings lose the carriage return, bytes that are not valid UTF-8 become
// replacement characters, and a missing trailing newline ends the file
// exactly where the bytes end.
func TestHistoryAllFilesContentTextAndLineNumbers(t *testing.T) {
	repo := newGitRepo(t, "hfiles-content-text")
	// Lines: plain CRLF, a tab line without trailing newline at the end,
	// and invalid UTF-8 bytes in the middle. Written as bytes so the
	// fixture carries exactly these.
	content := "alpha one\r\nbeta two\r\nbad \xff\xfe utf8\r\nlast no newline"
	repo.WriteFile("notes.txt", content)
	repo.Git("add", "--", "notes.txt")
	repo.Git("commit", "-m", "text with edge cases")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openAllFilesAtCommit(t, repo, head, "text with edge cases")
	mustClick(t, h, fileRowLabel("notes.txt"))
	h.drain()

	texts := historyContentTexts(h)
	for _, want := range []string{"alpha one", "beta two", "last no newline"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("content missing %q; texts=%q", want, texts)
		}
	}
	// The carriage returns are stripped: no line ends with one.
	for _, text := range h.ui.Texts() {
		if strings.HasSuffix(text, "\r") {
			t.Fatalf("line %q keeps its carriage return", text)
		}
	}
	// The invalid bytes read as replacement characters, never dropped or
	// passed through raw.
	if !strings.Contains(texts, "bad �") {
		t.Fatalf("the invalid UTF-8 line is missing or not replaced; texts=%q", texts)
	}
	if strings.Contains(texts, "\xff") || strings.Contains(texts, "\xfe") {
		t.Fatal("raw invalid bytes leaked into the view")
	}
	// Line numbers: 1 and 4 show beside the lines.
	for _, want := range []string{"1", "4"} {
		found := false
		for _, node := range h.ui.AccessAll() {
			if node.Name == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("line number %q missing; texts=%q", want, texts)
		}
	}
	// The file is exactly four lines: no fifth line number anywhere in
	// the content pane, and the missing trailing newline adds none.
	if !strings.Contains(texts, "notes.txt") {
		t.Fatalf("the header missing the file path; texts=%q", texts)
	}
	st := &h.app.historyView.filesView
	if len(st.contentLines) != 4 {
		t.Fatalf("content lines = %d, want exactly 4", len(st.contentLines))
	}
	if st.contentLines[0] != "alpha one" || st.contentLines[3] != "last no newline" {
		t.Fatalf("content lines = %q", st.contentLines)
	}
}

// A file past the inline size limit never reads its blob: the pane says it
// is too large to show and the executor counts zero cat-file invocations.
func TestHistoryAllFilesContentTooLargeNeverReads(t *testing.T) {
	repo := newGitRepo(t, "hfiles-content-large")
	// Just past 2 MiB: one line repeated until the entry's size crosses
	// the limit.
	line := strings.Repeat("x", 1024)
	var b strings.Builder
	for b.Len() <= 2<<20 {
		b.WriteString(line)
		b.WriteString("\n")
	}
	repo.WriteFile("huge.log", b.String())
	repo.Git("add", "--", "huge.log")
	repo.Git("commit", "-m", "add huge log")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openAllFilesAtCommit(t, repo, head, "add huge log")
	counting := installCatFileCounter(t, h)
	mustClick(t, h, fileRowLabel("huge.log"))
	h.drain()

	if !h.ui.HasText("This file is too large to show.") {
		t.Fatalf("the too-large text is missing; texts=%q", historyContentTexts(h))
	}
	if got := counting.catFiles(); got != 0 {
		t.Fatalf("cat-file invocations = %d, want 0: a file past the limit must never read its blob", got)
	}
	st := &h.app.historyView.filesView
	if st.contentKind != historyContentTooLarge {
		t.Fatalf("content kind = %v, want too large", st.contentKind)
	}
}

// Binary, empty, submodule and symlink entries each show their own text:
// the submodule never reads, the binary file shows no content, the symlink
// names its target.
func TestHistoryAllFilesContentEntryKinds(t *testing.T) {
	repo := newGitRepo(t, "hfiles-content-kinds")
	// The binary file carries a NUL well inside the first 8000 bytes.
	bin := []byte{'P', 'K', 0, 1, 2, 3, 0, 4}
	if err := os.WriteFile(filepath.Join(repo.Path(), "bin.dat"), bin, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.Path(), "empty.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// A symlink entry: its blob is the target path itself.
	repo.WriteFile("target-real.txt", "the real file\n")
	if err := os.Symlink("target-real.txt", filepath.Join(repo.Path(), "link-to-it.txt")); err != nil {
		t.Fatal(err)
	}
	repo.Git("add", "--", "bin.dat", "empty.txt", "link-to-it.txt", "target-real.txt")
	repo.Git("commit", "-m", "entry kinds")

	// The submodule entry joins through the plumbing index update: no
	// working-tree checkout needed.
	sub := newGitRepo(t, "hfiles-kinds-subsrc")
	subHead := sub.CommitFile("inner.txt", "inner\n", "inner commit")
	repo.Git("update-index", "--add", "--cacheinfo", "160000,"+subHead+",libs/libsub")
	repo.Git("commit", "-m", "add submodule entry")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openAllFilesAtCommit(t, repo, head, "add submodule entry")
	counting := installCatFileCounter(t, h)

	mustClick(t, h, fileRowLabel("bin.dat"))
	h.drain()
	if !h.ui.HasText("Binary file") {
		t.Fatalf("the binary text is missing; texts=%q", historyContentTexts(h))
	}
	if strings.Contains(historyContentTexts(h), "PK") {
		t.Fatal("binary content leaked into the view")
	}

	mustClick(t, h, fileRowLabel("empty.txt"))
	h.drain()
	if !h.ui.HasText("Empty file") {
		t.Fatalf("the empty text is missing; texts=%q", historyContentTexts(h))
	}

	mustClick(t, h, fileRowLabel("link-to-it.txt"))
	h.drain()
	if !h.ui.HasText("Symbolic link to target-real.txt") {
		t.Fatalf("the symlink text is missing; texts=%q", historyContentTexts(h))
	}

	// The submodule row sits inside libs: expand the folder first.
	mustClick(t, h, "Folder libs")
	h.ui.Frame()
	before := counting.catFiles()
	mustClick(t, h, fileRowLabel("libs/libsub"))
	h.drain()
	if !h.ui.HasText("Submodule at " + subHead[:7]) {
		t.Fatalf("the submodule text is missing; texts=%q", historyContentTexts(h))
	}
	if got := counting.catFiles() - before; got != 0 {
		t.Fatalf("cat-file invocations for the submodule = %d, want 0: a submodule never reads", got)
	}
}

// blobGateExecutor blocks cat-file invocations on per-invocation release
// channels, so a test can hold one file's content read in flight while
// letting another complete first. entered closes on the first cat-file
// invocation and enteredAgain on the second.
type blobGateExecutor struct {
	real git.Executor

	mu           sync.Mutex
	release      chan struct{}
	entered      chan struct{}
	enteredAgain chan struct{}
	seen         int
	released     bool
}

func newBlobGateExecutor(real git.Executor) *blobGateExecutor {
	return &blobGateExecutor{
		real:         real,
		release:      make(chan struct{}),
		entered:      make(chan struct{}),
		enteredAgain: make(chan struct{}),
	}
}

func (g *blobGateExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if !gitSubcommandIs(args, "cat-file") {
		return g.real.Run(ctx, stdin, args...)
	}
	g.mu.Lock()
	g.seen++
	switch g.seen {
	case 1:
		close(g.entered)
	case 2:
		close(g.enteredAgain)
	}
	release := g.release
	released := g.released
	g.mu.Unlock()
	if !released {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.real.Run(ctx, stdin, args...)
}

func (g *blobGateExecutor) Describe() string { return g.real.Describe() }

// unblock lets every cat-file invocation pass, the ones already waiting and
// the ones still to come.
func (g *blobGateExecutor) unblock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.released {
		g.released = true
		close(g.release)
	}
}

// installBlobGate wraps the open repository's executor with the blob gate.
// The cleanup unblocks every read still waiting inside it before the
// harness drains its workers.
func installBlobGate(t *testing.T, h *testHarness) *blobGateExecutor {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("cannot install the blob gate without an open repository")
	}
	gate := newBlobGateExecutor(repo.Exec)
	real := repo.Exec
	repo.Exec = gate
	t.Cleanup(func() {
		gate.unblock()
		h.queue.releaseAllAndWait()
		repo.Exec = real
	})
	return gate
}

// Choosing another file while its predecessor's content is still reading
// drops the late result: the newer file's content is what shows, and the
// first file's lines never surface in its pane.
func TestHistoryAllFilesContentLateReadDiscarded(t *testing.T) {
	repo := newGitRepo(t, "hfiles-content-late")
	repo.WriteFile("x.txt", "first file unique line\n")
	repo.WriteFile("y.txt", "second file unique line\n")
	repo.Git("add", "--", "x.txt", "y.txt")
	repo.Git("commit", "-m", "two files")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openAllFilesAtCommit(t, repo, head, "two files")
	gate := installBlobGate(t, h)

	// x.txt's read reaches the executor and blocks inside the gate.
	mustClick(t, h, fileRowLabel("x.txt"))
	h.ui.Frame()
	waitLsTreeEntered(t, gate.entered, "the first file's content read to reach the executor")

	// Choosing y.txt starts its own read behind the first in the gate.
	mustClick(t, h, fileRowLabel("y.txt"))
	h.ui.Frame()
	waitLsTreeEntered(t, gate.enteredAgain, "the second file's content read to reach the executor")
	gate.unblock()
	h.drain()

	// Only y.txt's content shows: x.txt's late read was dropped.
	texts := historyContentTexts(h)
	if strings.Contains(texts, "first file unique line") {
		t.Fatalf("the late content of x.txt surfaced; texts=%q", texts)
	}
	if !strings.Contains(texts, "second file unique line") {
		t.Fatalf("y.txt's content missing; texts=%q", texts)
	}
	st := &h.app.historyView.filesView
	if st.contentPath != "y.txt" {
		t.Fatalf("contentPath = %q, want y.txt", st.contentPath)
	}
}

// Committing to another commit while a content read is in flight drops the
// late result even when no newer read of the same file supersedes it: the
// commit switch clears the pane, and the read applying afterwards would
// resurrect the file of the commit before.
func TestHistoryAllFilesContentLateReadDiscardedOnCommitSwitch(t *testing.T) {
	repo := newGitRepo(t, "hfiles-content-latecommit")
	repo.WriteFile("shared.txt", "version one unique line\n")
	repo.Git("add", "--", "shared.txt")
	repo.Git("commit", "-m", "shared one")
	one := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("shared.txt", "version two unique line\n")
	repo.Git("add", "--", "shared.txt")
	repo.Git("commit", "-m", "shared two")
	two := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openAllFilesAtCommit(t, repo, two, "shared two")
	gate := installBlobGate(t, h)

	// shared.txt at the second commit reads and blocks inside the gate.
	mustClick(t, h, fileRowLabel("shared.txt"))
	h.ui.Frame()
	waitLsTreeEntered(t, gate.entered, "the content read to reach the executor")

	// Flip to Changes and choose the first commit: no new content read
	// starts in Changes, so the read in flight is never superseded.
	clickHistoryFilesView(t, h, "Changes")
	h.ui.Frame()
	clickCommitRow(t, h, one, "shared one")
	h.ui.Frame()
	gate.unblock()
	h.drain()

	// Back in All Files the tree of the first commit reads: while it is
	// still in flight the pane shows loading, and the stale version of the
	// second commit must not surface. The assertion runs before any drain,
	// so the tree read cannot have completed yet.
	clickHistoryFilesView(t, h, "All Files")
	early := historyContentTexts(h)
	if strings.Contains(early, "version two unique line") {
		t.Fatalf("the stale content of the second commit resurrected while the new tree was reading; texts=%q", early)
	}
	if !h.ui.HasText("Loading…") {
		t.Fatalf("the pane does not show loading while the tree reads; texts=%q", early)
	}
	h.drain()
	mustClick(t, h, fileRowLabel("shared.txt"))
	h.drain()
	texts := historyContentTexts(h)
	if strings.Contains(texts, "version two unique line") {
		t.Fatalf("the stale content of the second commit surfaced for the first; texts=%q", texts)
	}
	if !strings.Contains(texts, "version one unique line") {
		t.Fatalf("the first commit's content missing; texts=%q", texts)
	}
}

// Leaving single-commit mode for comparison while a file content read is in
// flight cancels and discards the late content so returning to single-commit
// mode never resurfaces lines from before the mode switch.
func TestHistoryAllFilesLateContentDiscardedAcrossCompareRoundTrip(t *testing.T) {
	repo := newGitRepo(t, "hfiles-content-cmprt")
	repo.WriteFile("shared.txt", "version one unique line\n")
	repo.Git("add", "--", "shared.txt")
	repo.Git("commit", "-m", "shared one")
	one := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("shared.txt", "version two unique line\n")
	repo.Git("add", "--", "shared.txt")
	repo.Git("commit", "-m", "shared two")
	two := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openAllFilesAtCommit(t, repo, two, "shared two")
	gate := installBlobGate(t, h)

	mustClick(t, h, fileRowLabel("shared.txt"))
	h.ui.Frame()
	waitLsTreeEntered(t, gate.entered, "the content read to reach the executor")

	// Enter comparison mode while the blob read is blocked in flight.
	cmdClickCommitRow(t, h, one, "shared one")
	h.ui.Frame()
	if h.app.historyView.mode != historyCompare {
		t.Fatalf("mode = %d, want historyCompare", h.app.historyView.mode)
	}
	gate.unblock()
	h.drain()

	// Returning to the second commit shows the unselected placeholder, never
	// the canceled read's content.
	clickCommitRow(t, h, two, "shared two")
	h.drain()
	texts := historyContentTexts(h)
	if strings.Contains(texts, "version two unique line") {
		t.Fatalf("late content resurfaced after compare round trip; texts=%q", texts)
	}
	if !h.ui.HasText("Select a file to view its contents") {
		t.Fatalf("unselected placeholder missing after compare round trip; texts=%q", texts)
	}
}
