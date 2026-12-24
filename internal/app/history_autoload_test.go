package app

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The tests in this file exercise the automatic loading of the next page
// when the user scrolls the History or File History list to its end. The
// fixtures hold more commits than one default page (500 for History, 100
// for File History) so pagination is observable without narrowing the page
// size, and fast-import keeps the commit count cheap.

// listCenter returns a point inside the named list, read from the
// accessibility tree's bounds of the last frame.
func listCenter(t *testing.T, h *testHarness, name string) (float32, float32) {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleList, name)
	if !ok {
		t.Fatalf("list %q missing; texts=%q", name, h.ui.Texts())
	}
	if info.Bounds.W == 0 || info.Bounds.H == 0 {
		t.Fatalf("list %q has empty bounds %+v", name, info.Bounds)
	}
	return info.Bounds.X + info.Bounds.W/2, info.Bounds.Y + info.Bounds.H/2
}

// scrollListStep scrolls the named list by dy with the touchpad, as a user
// scrolling does: positive dy moves toward the end of the list.
func scrollListStep(t *testing.T, h *testHarness, name string, dy float32) {
	t.Helper()
	cx, cy := listCenter(t, h, name)
	h.ui.Move(cx, cy)
	h.ui.Scroll(cx, cy, 0, dy)
}

// scrollHistoryStep scrolls the History page's commit list by dy.
func scrollHistoryStep(t *testing.T, h *testHarness, dy float32) {
	t.Helper()
	scrollListStep(t, h, "Commit History", dy)
}

// scrollHistoryToLoad scrolls the commit list toward its end in steps until
// a page read starts, returning true. It stops stepping the moment the read
// starts so no second read can queue behind it inside the same gesture, and
// it reports false when the list reaches its end without a read starting.
func scrollHistoryToLoad(t *testing.T, h *testHarness) bool {
	t.Helper()
	for step := 0; step < 200; step++ {
		if h.app.session.Loading() {
			return true
		}
		_, last := h.app.historyView.list.Visible()
		if last >= len(h.app.session.Snapshot().Commits)-1 {
			return false
		}
		scrollHistoryStep(t, h, 1500)
	}
	t.Fatalf("never reached the end of the commit list; texts=%q", h.ui.Texts())
	return false
}

// scrollFileHistoryToLoad is scrollHistoryToLoad for the file inspector's
// File History list, whose reads grow st.histLimit one page at a time.
func scrollFileHistoryToLoad(t *testing.T, h *testHarness) bool {
	t.Helper()
	st := h.app.fileInspectorUI()
	for step := 0; step < 200; step++ {
		if st.histLoading {
			return true
		}
		_, last := st.histList.Visible()
		if last >= len(st.histCommits)-1 {
			return false
		}
		scrollListStep(t, h, "File History", 240)
	}
	t.Fatalf("never reached the end of the file history list; texts=%q", h.ui.Texts())
	return false
}

// openAutoLoadHistory builds a repository of n commits (subjects "hist 1"
// through "hist n") and opens it on the History page.
func openAutoLoadHistory(t *testing.T, name string, n int) (*gitRepoFixture, *testHarness) {
	t.Helper()
	repo := newGitRepo(t, name)
	fastImportFileCommits(t, repo, "f.txt", "hist", n)
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	return repo, h
}

// historyAutoLoadState reports the pagination facts the assertions share.
func historyAutoLoadState(h *testHarness) (commits, logLimit int, more bool) {
	snap := h.app.session.Snapshot()
	return len(snap.Commits), h.app.session.LogLimit, snap.More
}

// Scrolling the commit list to its end — without ever clicking Load More —
// reads the second page: the commit count grows and the log limit steps
// exactly once.
func TestHistoryAutoLoadAtEnd(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-autoend", 700)

	commits, logLimit, more := historyAutoLoadState(h)
	if commits != 500 || logLimit != 500 || !more {
		t.Fatalf("first page = %d commits, logLimit %d (More=%v), want 500, 500 (More=true)", commits, logLimit, more)
	}

	if !scrollHistoryToLoad(t, h) {
		t.Fatal("reached the end of the commit list without a page read starting")
	}
	if _, last := h.app.historyView.list.Visible(); last >= 499 {
		t.Fatalf("page read waited until last visible row %d, want it to start in the near-end zone before row 499", last)
	}
	if got := h.app.session.LogLimit; got != 1000 {
		t.Fatalf("logLimit after reaching the end = %d, want 1000 (exactly one step)", got)
	}
	if !h.app.session.Loading() {
		t.Fatal("no page read in flight after reaching the end")
	}
	h.drain()

	commits, logLimit, more = historyAutoLoadState(h)
	if commits != 700 || logLimit != 1000 || more {
		t.Fatalf("after auto-load = %d commits, logLimit %d (More=%v), want 700, 1000 (More=false)", commits, logLimit, more)
	}
	// The list is virtualized, so the oldest commit shows only once the
	// user scrolls there; the snapshot data is what proves the page read.
	snap := h.app.session.Snapshot()
	if got := snap.Commits[len(snap.Commits)-1].Subject; got != "hist 1" {
		t.Fatalf("oldest loaded commit = %q, want %q", got, "hist 1")
	}
}

// Scrolling into the middle of the list — the end farther away than the
// near-end zone — starts no read; continuing to the end does.
func TestHistoryAutoLoadNotInMiddle(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-automid", 700)

	// Step in small scrolls so the rows in view pass through the middle:
	// with 500 rows loaded and a near-end zone of 100, the end is near only
	// once the last visible row reaches 399.
	for step := 0; step < 40; step++ {
		_, last := h.app.historyView.list.Visible()
		if last >= 60 {
			break
		}
		scrollHistoryStep(t, h, 240)
	}
	_, last := h.app.historyView.list.Visible()
	if last < 60 || last >= 399 {
		t.Fatalf("last visible row = %d, want the middle of the list (60..398)", last)
	}
	if h.app.session.Loading() {
		t.Fatal("a page read started while scrolled in the middle of the list")
	}
	if got := h.app.session.LogLimit; got != 500 {
		t.Fatalf("logLimit changed in the middle of the list: %d, want 500", got)
	}
	if commits, _, _ := historyAutoLoadState(h); commits != 500 {
		t.Fatalf("commits changed in the middle of the list: %d, want 500", commits)
	}

	// The list was scrollable and the zone works: continuing to the end
	// starts the read.
	if !scrollHistoryToLoad(t, h) {
		t.Fatal("continuing to the end started no page read")
	}
	h.drain()
	if commits, _, _ := historyAutoLoadState(h); commits != 700 {
		t.Fatalf("commits after scrolling on to the end = %d, want 700", commits)
	}
}

// Standing at the end after a page loaded reads nothing more no matter how
// many frames pass; scrolling on to the new end reads the next page.
func TestHistoryAutoLoadStopsAtEnd(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-autostop", 1300)

	if !scrollHistoryToLoad(t, h) {
		t.Fatal("scrolling to the end started no page read")
	}
	h.drain()
	commits, logLimit, more := historyAutoLoadState(h)
	if commits != 1000 || logLimit != 1000 || !more {
		t.Fatalf("after first auto-load = %d commits, logLimit %d (More=%v), want 1000, 1000 (More=true)", commits, logLimit, more)
	}

	// The rows stay where the user left them, at the end of what is loaded:
	// frames passing change nothing, and no second read starts by itself.
	for range 5 {
		h.ui.Frame()
	}
	commits, logLimit, _ = historyAutoLoadState(h)
	if commits != 1000 || logLimit != 1000 {
		t.Fatalf("frames at the end = %d commits, logLimit %d, want 1000, 1000 (no second read)", commits, logLimit)
	}

	// Scrolling on toward the end of the rows that just arrived reads the
	// next page — rows coming changed the count, so reaching the new end
	// fires again.
	if !scrollHistoryToLoad(t, h) {
		t.Fatal("scrolling to the new end started no page read")
	}
	h.drain()
	commits, logLimit, more = historyAutoLoadState(h)
	if commits != 1300 || logLimit != 1500 || more {
		t.Fatalf("after second auto-load = %d commits, logLimit %d (More=%v), want 1300, 1500 (More=false)", commits, logLimit, more)
	}
}

// Choosing the last row from the keyboard — End with the list focused —
// counts as the user scrolling there and starts the next page.
func TestHistoryAutoLoadEndKey(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-autokey", 700)

	snap := h.app.session.Snapshot()
	clickCommitRow(t, h, snap.Commits[0].Hash, snap.Commits[0].Subject)
	h.ui.Frame()
	h.drain()

	h.ui.Key(0, ui.KeyEnd)
	h.ui.Frame()

	if got := h.app.session.LogLimit; got != 1000 {
		t.Fatalf("logLimit after End at the last row = %d, want 1000", got)
	}
	if !h.app.session.Loading() {
		t.Fatal("no page read in flight after End at the last row")
	}
	if sel := h.app.historyView.listSel; sel != 499 {
		t.Fatalf("selection after End = row %d, want 499 (the last loaded row)", sel)
	}
	h.drain()
	if commits, _, _ := historyAutoLoadState(h); commits != 700 {
		t.Fatalf("commits after the End-key load = %d, want 700", commits)
	}
}

// While a write holds the session busy, scrolling to the end starts no
// read and the log limit does not move; once the write finishes the Load
// More button reads as before.
func TestHistoryAutoLoadSkippedWhileBusy(t *testing.T) {
	repo := newGitRepo(t, "hist-autobusy")
	fastImportFileCommits(t, repo, "f.txt", "hist", 1200)
	repo.WriteFile("pending.txt", "pending\n")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()

	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage pending.txt"); err != nil {
		t.Fatalf("click Stage pending.txt: %v", err)
	}
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() || h.app.session.Loading() {
		t.Fatalf("session state busy=%v loading=%v, want busy=true loading=false", h.app.session.Busy(), h.app.session.Loading())
	}

	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History while busy: %v", err)
	}
	h.ui.Frame()

	// Scroll to the end, away from it, and back: reaching it while busy must
	// not start a read, however often the user comes near.
	for range 3 {
		if scrollHistoryToLoad(t, h) {
			t.Fatal("a page read started while a write was busy")
		}
		scrollHistoryStep(t, h, -1500)
	}
	if got := h.app.session.LogLimit; got != 500 {
		t.Fatalf("logLimit grew while busy: %d, want 500", got)
	}
	if commits, _, _ := historyAutoLoadState(h); commits != 500 {
		t.Fatalf("commits changed while busy: %d, want 500", commits)
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	for range 3 {
		h.ui.Frame()
	}
	if h.app.session.Loading() {
		t.Fatal("a queued page read started after the busy write finished")
	}
	if got := h.app.session.LogLimit; got != 500 {
		t.Fatalf("logLimit changed after the busy write finished = %d, want 500", got)
	}

	// The button still reads once the write is done.
	if err := h.ui.Click("Load More"); err != nil {
		t.Fatalf("click Load More after the write: %v\ntexts=%q", err, h.ui.Texts())
	}
	if got := h.app.session.LogLimit; got != 1000 {
		t.Fatalf("logLimit after clicking Load More = %d, want 1000", got)
	}
	h.drain()
	if commits, _, _ := historyAutoLoadState(h); commits != 1000 {
		t.Fatalf("commits after the button load = %d, want 1000", commits)
	}
}

// While a page read is in flight, scrolling away from the end and back to
// it starts no second read; once the read lands the button still reads.
func TestHistoryAutoLoadSkippedWhileLoading(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-autoloading", 1200)

	h.queue.PauseWorkers()
	if !scrollHistoryToLoad(t, h) {
		h.queue.ResumeWorkers()
		t.Fatal("scrolling to the end started no page read")
	}
	worker := h.queue.WaitWorker(t)
	if got := h.app.session.LogLimit; got != 1000 {
		t.Fatalf("logLimit after the first read started = %d, want 1000", got)
	}
	if !h.app.session.Loading() {
		t.Fatal("no read in flight while its worker is paused")
	}

	// Away from the end and back to it while the read is in flight: the
	// second arrival must not pile another page onto the read.
	for range 3 {
		scrollHistoryStep(t, h, -1500)
	}
	if _, last := h.app.historyView.list.Visible(); last >= 399 {
		t.Fatalf("scrolling away left last visible row = %d, want outside the near-end zone (< 399)", last)
	}
	for step := 0; step < 200; step++ {
		_, last := h.app.historyView.list.Visible()
		if last >= len(h.app.session.Snapshot().Commits)-1 {
			break
		}
		scrollHistoryStep(t, h, 1500)
	}
	if got := h.app.session.LogLimit; got != 1000 {
		t.Fatalf("logLimit grew during the in-flight read: %d, want 1000", got)
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(worker)
	h.drain()
	commits, logLimit, more := historyAutoLoadState(h)
	if commits != 1000 || logLimit != 1000 || !more {
		t.Fatalf("after the first read = %d commits, logLimit %d (More=%v), want 1000, 1000 (More=true)", commits, logLimit, more)
	}

	if err := h.ui.Click("Load More"); err != nil {
		t.Fatalf("click Load More after the read: %v\ntexts=%q", err, h.ui.Texts())
	}
	if got := h.app.session.LogLimit; got != 1500 {
		t.Fatalf("logLimit after clicking Load More = %d, want 1500", got)
	}
	h.drain()
	if commits, _, _ := historyAutoLoadState(h); commits != 1200 {
		t.Fatalf("commits after the button load = %d, want 1200", commits)
	}
}

// A program scroll — Show in History centering a commit already in the
// loaded rows, deep inside the near-end zone — starts no read: automatic
// loading answers the user's scrolling only.
func TestHistoryAutoLoadNotByProgramScroll(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-autoprog", 600)

	openSearchView(t, h)
	submitSearchQuery(t, h, "hist 150")
	st := searchState(h)
	if len(st.results) != 1 || st.results[0].Subject != "hist 150" {
		t.Fatalf("results = %q, want the single commit hist 150", searchResultSubjects(st))
	}
	target := st.results[0].Hash

	// Commit 150 of 600 is row 450 of the first page (rows newest-first),
	// inside the first page and inside the near-end zone once centered.
	if err := h.ui.Click("Show in History"); err != nil {
		t.Fatalf("click Show in History: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.drain()

	if hv := &h.app.historyView; hv.sel != target {
		t.Fatalf("history selection = %q, want the revealed commit %q", hv.sel, target)
	}
	// The reveal centered row 450: the rows in view reach into the near-end
	// zone (last visible row at or past 399 of 500), so a user scroll here
	// would load — and the program scroll must not.
	_, last := h.app.historyView.list.Visible()
	if last < 399 {
		t.Fatalf("last visible row after the reveal = %d, want inside the near-end zone (>= 399)", last)
	}
	if h.app.session.Loading() {
		t.Fatal("a page read started from the program scroll of Show in History")
	}
	commits, logLimit, _ := historyAutoLoadState(h)
	if commits != 500 || logLimit != 500 {
		t.Fatalf("after the reveal = %d commits, logLimit %d, want 500, 500 (no automatic read)", commits, logLimit)
	}
	for range 3 {
		h.ui.Frame()
	}
	commits, logLimit, _ = historyAutoLoadState(h)
	if commits != 500 || logLimit != 500 {
		t.Fatalf("frames after the reveal = %d commits, logLimit %d, want 500, 500", commits, logLimit)
	}
}

// With every commit already loaded (More false) the end of the list starts
// no read: there is nothing more to load.
func TestHistoryAutoLoadSkippedWhenFullyLoaded(t *testing.T) {
	_, h := openAutoLoadHistory(t, "hist-autofull", 150)

	commits, logLimit, more := historyAutoLoadState(h)
	if commits != 150 || logLimit != 500 || more {
		t.Fatalf("fixture = %d commits, logLimit %d (More=%v), want 150, 500 (More=false)", commits, logLimit, more)
	}

	stepUntil(t, h, 60, func() bool {
		_, last := h.app.historyView.list.Visible()
		return last >= len(h.app.session.Snapshot().Commits)-1
	}, func() { scrollHistoryStep(t, h, 600) }, "the last History row coming into view")
	for range 3 {
		h.ui.Frame()
	}
	if h.app.session.Loading() {
		t.Fatal("a page read started although every commit is loaded")
	}
	commits, logLimit, more = historyAutoLoadState(h)
	if commits != 150 || logLimit != 500 || more {
		t.Fatalf("after scrolling the fully loaded list = %d commits, logLimit %d (More=%v), want 150, 500 (More=false)", commits, logLimit, more)
	}
}

// openAutoLoadFileHistory builds a repository whose one file has n commits
// and opens its File History inspector from Local Changes.
func openAutoLoadFileHistory(t *testing.T, name string, n int) *testHarness {
	t.Helper()
	repo := newGitRepo(t, name)
	fastImportFileCommits(t, repo, "f.txt", "imp", n)
	// fast-import updates refs without the index; reset it to HEAD so the
	// working-tree modification below reads as an unstaged change.
	repo.Git("reset")
	repo.WriteFile("f.txt", "imp content "+strconv.Itoa(n)+"\ndirty\n")

	h := openChangesHarness(t, repo)
	chooseFileMenuItem(t, h, "Unstaged f.txt", "File History…")
	h.drain()
	return h
}

// Scrolling the File History list near its end reads the next page of the
// file's commits ahead of the last row without the Load More button;
// standing at the end starts no further read until the user scrolls on to
// the new end.
func TestFileHistoryAutoLoadNextPage(t *testing.T) {
	h := openAutoLoadFileHistory(t, "fh-autoload", 250)

	st := h.app.fileInspectorUI()
	if len(st.histCommits) != 100 || st.histLimit != 100 {
		t.Fatalf("first page = %d commits, histLimit %d, want 100, 100", len(st.histCommits), st.histLimit)
	}

	if !scrollFileHistoryToLoad(t, h) {
		t.Fatal("reached the end of the file history list without a page read starting")
	}
	if _, last := st.histList.Visible(); last >= 99 {
		t.Fatalf("file history read waited until last visible row %d, want it to start in the near-end zone before row 99", last)
	}
	if got := st.histLimit; got != 200 {
		t.Fatalf("histLimit after reaching the end = %d, want 200 (exactly one step)", got)
	}
	h.drain()

	if len(st.histCommits) != 200 {
		t.Fatalf("commits after auto-load = %d, want 200", len(st.histCommits))
	}
	if st.histLimit != 200 {
		t.Fatalf("histLimit after auto-load = %d, want 200 (no second read)", st.histLimit)
	}

	// Standing still after the page arrived reads nothing more.
	for range 5 {
		h.ui.Frame()
	}
	if len(st.histCommits) != 200 || st.histLimit != 200 || st.histLoading {
		t.Fatalf("frames after first auto-load = %d commits, histLimit %d (loading=%v), want 200, 200 (loading=false)", len(st.histCommits), st.histLimit, st.histLoading)
	}

	// Scrolling on to the new end reads the third and final page.
	if !scrollFileHistoryToLoad(t, h) {
		t.Fatal("scrolling to the new file history end started no page read")
	}
	h.drain()
	if len(st.histCommits) != 250 || st.histLimit != 300 {
		t.Fatalf("after second auto-load = %d commits, histLimit %d, want 250, 300", len(st.histCommits), st.histLimit)
	}
}

// Moving to the second commit or scrolling into the middle of the File
// History list — farther from the end than the near-end zone — starts no
// page read; continuing into the near-end zone does.
func TestFileHistoryAutoLoadNotInMiddle(t *testing.T) {
	h := openAutoLoadFileHistory(t, "fh-automid", 250)

	st := h.app.fileInspectorUI()
	firstCommit := st.histCommits[0]
	if err := h.ui.Click(fileCommitRowLabel(firstCommit.Hash, firstCommit.Subject)); err != nil {
		t.Fatalf("click first file commit row: %v", err)
	}
	h.ui.Frame()
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if st.histLoading || st.histLimit != 100 {
		t.Fatalf("pressing Down from the first row started a read: loading=%v histLimit=%d, want false, 100", st.histLoading, st.histLimit)
	}

	for step := 0; step < 20; step++ {
		_, last := st.histList.Visible()
		if last >= 30 {
			break
		}
		scrollListStep(t, h, "File History", 240)
	}
	_, last := st.histList.Visible()
	if last < 30 || last >= 79 {
		t.Fatalf("last visible row = %d, want the middle of the first page (30..78)", last)
	}
	if st.histLoading || st.histLimit != 100 || len(st.histCommits) != 100 {
		t.Fatalf("middle of file history started a read: loading=%v histLimit=%d commits=%d", st.histLoading, st.histLimit, len(st.histCommits))
	}

	if !scrollFileHistoryToLoad(t, h) {
		t.Fatal("continuing to the file history end started no page read")
	}
	h.drain()
	if len(st.histCommits) != 200 || st.histLimit != 200 {
		t.Fatalf("after scrolling to end = %d commits, histLimit %d, want 200, 200", len(st.histCommits), st.histLimit)
	}
}

// With every commit of the file already loaded (fewer commits than
// histLimit), scrolling File History to the end starts no read.
func TestFileHistoryAutoLoadSkippedWhenFullyLoaded(t *testing.T) {
	h := openAutoLoadFileHistory(t, "fh-autofull", 50)

	st := h.app.fileInspectorUI()
	if len(st.histCommits) != 50 || st.histLimit != 100 {
		t.Fatalf("fixture = %d commits, histLimit %d, want 50, 100", len(st.histCommits), st.histLimit)
	}

	stepUntil(t, h, 40, func() bool {
		_, last := st.histList.Visible()
		return last >= len(st.histCommits)-1
	}, func() { scrollListStep(t, h, "File History", 240) }, "the last File History row coming into view")
	for range 3 {
		h.ui.Frame()
	}
	if st.histLoading {
		t.Fatal("a file history read started although every commit is loaded")
	}
	if len(st.histCommits) != 50 || st.histLimit != 100 {
		t.Fatalf("after scrolling fully loaded file history = %d commits, histLimit %d, want 50, 100", len(st.histCommits), st.histLimit)
	}
}

// While a File History read is in flight, scrolling away from the end and
// back to it starts no second read.
func TestFileHistoryAutoLoadSkippedWhileLoading(t *testing.T) {
	h := openAutoLoadFileHistory(t, "fh-autoloading", 250)

	st := h.app.fileInspectorUI()
	h.queue.PauseWorkers()
	if !scrollFileHistoryToLoad(t, h) {
		h.queue.ResumeWorkers()
		t.Fatal("scrolling to the end started no page read")
	}
	worker := h.queue.WaitWorker(t)
	if got := st.histLimit; got != 200 {
		t.Fatalf("histLimit after the first read started = %d, want 200", got)
	}

	// Away from the end and back while the read is in flight: no second
	// page piles on.
	for range 3 {
		scrollListStep(t, h, "File History", -600)
	}
	if _, last := st.histList.Visible(); last >= 79 {
		t.Fatalf("scrolling away left last visible row = %d, want outside the near-end zone (< 79)", last)
	}
	for step := 0; step < 100; step++ {
		_, last := st.histList.Visible()
		if last >= len(st.histCommits)-1 {
			break
		}
		scrollListStep(t, h, "File History", 240)
	}
	if got := st.histLimit; got != 200 {
		t.Fatalf("histLimit grew during the in-flight read: %d, want 200", got)
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(worker)
	h.drain()
	if len(st.histCommits) != 200 {
		t.Fatalf("commits after the read = %d, want 200", len(st.histCommits))
	}
	if st.histLimit != 200 {
		t.Fatalf("histLimit after the read = %d, want 200 (no second read)", st.histLimit)
	}
}

// Choosing the last File History row from the keyboard starts the next page
// and leaves the list as tall as it was, while the read runs and after it:
// a list that shrinks under a chosen last row hides that row.
func TestFileHistoryLoadMoreKeepsListHeight(t *testing.T) {
	h := openAutoLoadFileHistory(t, "fh-autoheight", 250)

	st := h.app.fileInspectorUI()
	first := st.histCommits[0]
	if err := h.ui.Click(fileCommitRowLabel(first.Hash, first.Subject)); err != nil {
		t.Fatalf("click first file commit row: %v", err)
	}
	h.ui.Frame()
	h.drain()

	listBounds := func(when string) ui.Rect {
		t.Helper()
		info, ok := h.ui.AccessByRole(ui.RoleList, "File History")
		if !ok {
			t.Fatalf("%s: list %q missing; texts=%q", when, "File History", h.ui.Texts())
		}
		return info.Bounds
	}
	before := listBounds("before the read")

	h.queue.PauseWorkers()
	h.ui.Key(0, ui.KeyEnd)
	// The page read, and the diff of the row End chose.
	workers := []*gatedWorker{h.queue.WaitWorker(t), h.queue.WaitWorker(t)}
	h.ui.Frame()
	if !st.histLoading || st.histSel != 99 {
		t.Fatalf("after End: loading=%v, chosen row %d, want a read in flight and row 99", st.histLoading, st.histSel)
	}
	if got := listBounds("during the read"); got != before {
		t.Errorf("list bounds during the read = %+v, want %+v", got, before)
	}

	h.queue.ResumeWorkers()
	for _, worker := range workers {
		h.queue.ReleaseWorker(worker)
	}
	h.drain()
	h.ui.Frame()
	if len(st.histCommits) != 200 {
		t.Fatalf("commits after the read = %d, want 200", len(st.histCommits))
	}
	after := listBounds("after the read")
	if after != before {
		t.Errorf("list bounds after the read = %+v, want %+v", after, before)
	}
	last := st.histCommits[99]
	row, ok := h.ui.Find(fileCommitRowLabel(last.Hash, last.Subject))
	if !ok {
		t.Fatalf("the chosen row is out of view after the read; texts=%q", h.ui.Texts())
	}
	if row.H < historyRowHeight || row.Y+row.H > after.Y+after.H {
		t.Errorf("chosen row %+v does not lie fully in the list %+v", row, after)
	}
}
