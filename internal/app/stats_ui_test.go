package app

// UI tests of the Statistics dialog: the menu item, the streaming read of
// both scopes, the period switching, the read cache, cancellation on close,
// the empty and the failed read. Every test uses throwaway repositories;
// nothing touches the real user configuration.

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// statsUICommit writes and stages a file unique to the sequence number n
// and commits it with the given author and author time, as statsCommit does
// for the git package's own tests.
func statsUICommit(t *testing.T, r *gitRepoFixture, name, email string, unix int64, message string, n int) {
	t.Helper()
	r.WriteFile(fmt.Sprintf("file-%d.txt", n), fmt.Sprintf("content %d\n", n))
	r.Git("add", "-A")
	when := time.Unix(unix, 0).UTC().Format(time.RFC3339)
	t.Setenv("GIT_AUTHOR_NAME", name)
	t.Setenv("GIT_AUTHOR_EMAIL", email)
	t.Setenv("GIT_AUTHOR_DATE", when)
	r.Git("commit", "-q", "-m", message)
}

// statsUIFixture builds the small shared repository of the dialog tests:
// Ann's two commits a year apart, Zoe's one, all on main.
func statsUIFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	r := newGitRepo(t, name)
	base := time.Date(2024, 3, 10, 12, 0, 0, 0, time.UTC).Unix()
	statsUICommit(t, r, "Ann Example", "ann@example.com", base, "one", 1)
	statsUICommit(t, r, "Zoë Wǔ", "zoe@example.com", base+3600, "two", 2)
	statsUICommit(t, r, "Ann Example", "ann@example.com", base+400*24*3600, "three", 3)
	return r
}

// statsStateOf returns the app's statistics dialog state.
func statsStateOf(h *testHarness) *statsUIState {
	return statsUI(h.app)
}

// openStatisticsThroughMenu opens the Statistics dialog through the real
// menu item, requiring it open. The read has not necessarily finished: the
// caller drains when it wants the result.
func openStatisticsThroughMenu(t *testing.T, h *testHarness) *menuBarRig {
	t.Helper()
	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDStatistics)
	h.ui.Frame()
	if !statsStateOf(h).open {
		t.Fatalf("Statistics… did not open the dialog; texts=%q", h.ui.Texts())
	}
	return rig
}

// statsSummaryText composes the dialog's summary line for counts and
// dates, the expectation every summary assertion shares.
func statsSummaryText(commits, authors int, earliest, latest string) string {
	authorWord := "authors"
	if authors == 1 {
		authorWord = "author"
	}
	commitWord := "commits"
	if commits == 1 {
		commitWord = "commit"
	}
	dates := earliest
	if latest != earliest {
		dates = earliest + " – " + latest
	}
	return fmt.Sprintf("%d %s by %d %s, %s", commits, commitWord, authors, authorWord, dates)
}

// statsFixtureSummary is the expected summary of the shared fixture in
// All Time: every commit counts, and the dates are the earliest and latest
// author dates in the machine's local timezone.
func statsFixtureSummary() string {
	earliest := time.Unix(time.Date(2024, 3, 10, 12, 0, 0, 0, time.UTC).Unix(), 0).Format("2006-01-02")
	latest := time.Unix(time.Date(2024, 3, 10, 12, 0, 0, 0, time.UTC).Unix()+400*24*3600, 0).Format("2006-01-02")
	return statsSummaryText(3, 2, earliest, latest)
}

// clickStatsRadio presses the segment of the dialog carrying the exact
// label, through its accessibility node.
func clickStatsRadio(t *testing.T, h *testHarness, label string) {
	t.Helper()
	node, ok := h.ui.AccessByRole(ui.RoleRadio, label)
	if !ok {
		t.Fatalf("no radio %q; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()
}

// The Statistics menu item carries no shortcut, is disabled without a
// repository and enabled with one, and its click opens the dialog.
func TestStatisticsMenuItemPositionAndEnablement(t *testing.T) {
	repo := newGitRepo(t, "stats-menu")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	if state, applied := rig.states[menuIDStatistics]; !applied {
		t.Fatal("Statistics… was never synced to the menu; the test proves nothing")
	} else if state {
		t.Error("Statistics… is enabled without a repository")
	}
	clickMenuItem(t, rig, menuIDStatistics)
	h.ui.Frame()
	if statsStateOf(h).open {
		t.Fatal("the dialog opened without a repository")
	}

	it := menuItem(t, rig, menuIDStatistics)
	if it.Label != "Statistics…" {
		t.Errorf("item label = %q, want %q", it.Label, "Statistics…")
	}
	if it.Accelerator != "" {
		t.Errorf("item accelerator = %q, want none", it.Accelerator)
	}

	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	if !rig.states[menuIDStatistics] {
		t.Error("Statistics… is disabled with a repository open")
	}
	clickMenuItem(t, rig, menuIDStatistics)
	h.ui.Frame()
	if !statsStateOf(h).open {
		t.Fatalf("the menu click did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// Opening the dialog reads the current branch in the background: first the
// counting line shows, then the summary names the totals and the dates,
// the merge note follows, and the author rows carry their counts and
// shares.
func TestStatisticsOpenReadsCurrentBranch(t *testing.T) {
	repo := statsUIFixture(t, "stats-open")
	h := openChangesHarness(t, repo)

	openStatisticsThroughMenu(t, h)
	if !h.ui.HasText("Counting commits…") {
		t.Fatalf("the dialog never showed the counting state; texts=%q", h.ui.Texts())
	}
	h.drain()

	if h.ui.HasText("Counting commits…") {
		t.Fatal("the counting state survived the completed read")
	}
	want := statsFixtureSummary()
	if !h.ui.HasText(want) {
		t.Errorf("summary missing %q; texts=%q", want, h.ui.Texts())
	}
	if !h.ui.HasText("Merge commits are not counted.") {
		t.Errorf("merge note missing; texts=%q", h.ui.Texts())
	}
	for _, row := range [][2]string{
		{"Ann Example <ann@example.com>", "2 commits · 66.7%"},
		{"Zoë Wǔ <zoe@example.com>", "1 commit · 33.3%"},
	} {
		for _, part := range row {
			if !h.ui.HasText(part) {
				t.Errorf("author row part %q missing; texts=%q", part, h.ui.Texts())
			}
		}
	}
	// The activity rows carry their accessible line, singular and plural.
	if _, ok := h.ui.AccessByRole(ui.RoleGroup, "2024: 2 commits"); !ok {
		t.Errorf("activity row 2024 missing; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleGroup, "2025: 1 commit"); !ok {
		t.Errorf("activity row 2025 missing; texts=%q", h.ui.Texts())
	}
}

// statsLogCounter counts git log invocations. The mutex covers the counter
// against the session's other background traffic on loaded machines.
type statsLogCounter struct {
	real git.Executor
	mu   sync.Mutex
	logs int
}

func (e *statsLogCounter) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "log" {
		e.mu.Lock()
		e.logs++
		e.mu.Unlock()
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *statsLogCounter) Describe() string { return e.real.Describe() }

func (e *statsLogCounter) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.logs
}

// installStatsLogCounter wraps the open repository's executor so every git
// log invocation counts, and returns the counter.
func installStatsLogCounter(t *testing.T, h *testHarness) *statsLogCounter {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("no open repository to wrap")
	}
	counting := &statsLogCounter{real: repo.Exec}
	repo.Exec = counting
	t.Cleanup(func() {
		if repo.Exec == counting {
			repo.Exec = counting.real
		}
	})
	return counting
}

// Switching the scope to All Branches reads once; switching back to the
// already-read Current Branch runs no git log at all, and neither does
// moving between the periods. Closing and reopening reads again.
func TestStatisticsScopeCacheAndPeriodSwitch(t *testing.T) {
	repo := statsUIFixture(t, "stats-cache")
	h := openChangesHarness(t, repo)
	counting := installStatsLogCounter(t, h)

	openStatisticsThroughMenu(t, h)
	h.drain()
	if got := counting.count(); got != 1 {
		t.Fatalf("opening the dialog ran %d log commands, want 1", got)
	}

	// Switching to All Branches reads the other scope.
	clickStatsRadio(t, h, "All Branches")
	h.drain()
	if got := counting.count(); got != 2 {
		t.Fatalf("switching to All Branches read %d logs total, want 2", got)
	}
	if st := statsStateOf(h); st.scope != 1 {
		t.Fatalf("scope after All Branches = %d, want 1", st.scope)
	}

	// Switching back runs no git: the current branch's data is cached for
	// this opening.
	clickStatsRadio(t, h, "Current Branch")
	h.drain()
	if got := counting.count(); got != 2 {
		t.Fatalf("switching back to Current Branch read again: %d logs, want 2", got)
	}

	// Switching periods never runs git, and the numbers change: Last 30
	// Days drops the fixture's old commits.
	before := counting.count()
	clickStatsRadio(t, h, "Last 30 Days")
	h.ui.Frame()
	if got := counting.count(); got != before {
		t.Fatalf("switching the period ran %d extra log commands, want none", got-before)
	}
	if h.ui.HasText(statsFixtureSummary()) {
		t.Error("the All Time summary survived the period switch")
	}
	if !h.ui.HasText("No commits in this period.") {
		t.Errorf("the fixture's old commits should be outside Last 30 Days; texts=%q", h.ui.Texts())
	}
	clickStatsRadio(t, h, "Last 12 Months")
	h.ui.Frame()
	if got := counting.count(); got != before {
		t.Fatalf("switching to Last 12 Months ran git: %d logs, want %d", got, before)
	}
	clickStatsRadio(t, h, "All Time")
	h.ui.Frame()
	if got := counting.count(); got != before {
		t.Fatalf("switching back to All Time ran git: %d logs, want %d", got, before)
	}
	if !h.ui.HasText(statsFixtureSummary()) {
		t.Errorf("the All Time summary did not come back; texts=%q", h.ui.Texts())
	}

	// Closing and reopening reads again: the cache is per opening.
	escapeCloses(t, h, func() bool { return !statsStateOf(h).open })
	clickMenuItem(t, installMenuBar(h), menuIDStatistics)
	h.ui.Frame()
	h.drain()
	if got := counting.count(); got != 3 {
		t.Fatalf("reopening the dialog read %d logs total, want 3", got)
	}
}

// statsBlockingAppExecutor blocks every git log invocation until released
// or its context ends, mirroring the git package's cancellation probe at
// the UI level. entered reports the block beginning, so the test waits
// for the read in flight instead of racing it.
type statsBlockingAppExecutor struct {
	real     git.Executor
	release  chan struct{}
	canceled chan struct{}
	entered  chan struct{}
	once     sync.Once
}

func (e *statsBlockingAppExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "log" {
		e.once.Do(func() { close(e.entered) })
		select {
		case <-e.release:
			return nil, nil
		case <-ctx.Done():
			select {
			case e.canceled <- struct{}{}:
			default:
			}
			return nil, ctx.Err()
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *statsBlockingAppExecutor) Describe() string { return e.real.Describe() }

// Closing the dialog while the read is in flight cancels it: the
// cancellation reaches the git command, and the late completion never
// touches the dialog's state.
func TestStatisticsCloseCancelsRead(t *testing.T) {
	repo := statsUIFixture(t, "stats-cancel")
	h := openChangesHarness(t, repo)

	repoGit := h.app.session.Repo()
	blocking := &statsBlockingAppExecutor{
		real:     repoGit.Exec,
		release:  make(chan struct{}),
		canceled: make(chan struct{}, 1),
		entered:  make(chan struct{}),
	}
	repoGit.Exec = blocking
	t.Cleanup(func() {
		close(blocking.release)
		if repoGit.Exec == blocking {
			repoGit.Exec = blocking.real
		}
	})

	openStatisticsThroughMenu(t, h)
	if !h.ui.HasText("Counting commits…") {
		t.Fatalf("the dialog is not reading; texts=%q", h.ui.Texts())
	}

	// The read is in flight only once its git log is actually blocked:
	// closing earlier would race ahead of the command and cancel nothing.
	select {
	case <-blocking.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the read never reached its git log")
	}

	// Escape closes the dialog: the in-flight read is canceled.
	escapeCloses(t, h, func() bool { return !statsStateOf(h).open })
	select {
	case <-blocking.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("closing the dialog never canceled the read in flight")
	}
	h.drain()
	st := statsStateOf(h)
	if st.open {
		t.Fatal("the dialog reopened itself after the late completion")
	}
	if len(st.cache) != 0 {
		t.Error("the late completion landed in the cache of the closed dialog")
	}
	if h.ui.HasText(statsFixtureSummary()) {
		t.Error("the late completion is on screen after the close")
	}
}

// An empty repository — its HEAD unborn — reads as no commits at all: the
// summary line says so, and no author rows or activity show.
func TestStatisticsEmptyRepository(t *testing.T) {
	repo := newGitRepo(t, "stats-empty")
	h := openChangesHarness(t, repo)

	openStatisticsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("No commits yet.") {
		t.Errorf("the empty repository does not read No commits yet.; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Merge commits are not counted.") {
		t.Error("the merge note shows without commits")
	}
	if h.ui.HasText("Counting commits…") {
		t.Error("the counting state survived the empty read")
	}
}

// A period nothing falls in reads its own line instead of the summary.
func TestStatisticsEmptyPeriod(t *testing.T) {
	repo := statsUIFixture(t, "stats-empty-period")
	h := openChangesHarness(t, repo)

	openStatisticsThroughMenu(t, h)
	h.drain()
	// The fixture's commits are years old, so Last 30 Days holds nothing.
	clickStatsRadio(t, h, "Last 30 Days")
	h.ui.Frame()

	if !h.ui.HasText("No commits in this period.") {
		t.Errorf("the empty period does not read No commits in this period.; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText(statsFixtureSummary()) {
		t.Error("the All Time summary shows for an empty period")
	}
}

// statsFailExecutor fails every git log invocation with the fixture error,
// the read failure the dialog shows.
type statsFailExecutor struct {
	real git.Executor
}

func (e *statsFailExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "log" {
		return nil, &git.Error{Args: args, ExitCode: 128, Stderr: "fatal: broken stats fixture\n"}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *statsFailExecutor) Describe() string { return e.real.Describe() }

// A failed read shows git's own error text, and the dialog still offers
// nothing but Close.
func TestStatisticsReadFailure(t *testing.T) {
	repo := statsUIFixture(t, "stats-failure")
	h := openChangesHarness(t, repo)

	repoGit := h.app.session.Repo()
	repoGit.Exec = &statsFailExecutor{real: repoGit.Exec}
	t.Cleanup(func() {
		if fail, ok := repoGit.Exec.(*statsFailExecutor); ok {
			repoGit.Exec = fail.real
		}
	})

	openStatisticsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("git log: fatal: broken stats fixture") {
		t.Errorf("the read failure is not on screen; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText(statsFixtureSummary()) {
		t.Error("a summary shows for the failed read")
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Close")
	if !ok || btn.Disabled {
		t.Errorf("the Close button = %+v found=%v, want present and enabled", btn, ok)
	}
	escapeCloses(t, h, func() bool { return !statsStateOf(h).open })
}

// Quick Launch lists the Statistics… command of the Repository menu, and
// choosing it opens the dialog.
func TestStatisticsQuickLaunchFindsCommand(t *testing.T) {
	repo := statsUIFixture(t, "stats-quicklaunch")
	h := openChangesHarness(t, repo)
	rig := installMenuBar(h)

	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("Statistics")
	rows := quickLaunchCommandRows(quickLaunchStateOf(h).items)
	found := false
	for _, it := range rows {
		if it.ID == "cmd:"+menuIDStatistics {
			found = true
		}
	}
	if !found {
		t.Fatalf("Statistics… is not in the palette rows: %q", quickLaunchTitles(rows))
	}
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !statsStateOf(h).open {
		t.Fatalf("choosing Statistics… in the palette did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// statsSSHCommit commits everything staged on the server repository with
// the given author and author time, through git's own configuration and
// --date.
func statsSSHCommit(t *testing.T, srv *sshtest.Target, dir, name, email string, unix int64, message string) {
	t.Helper()
	when := time.Unix(unix, 0).UTC().Format(time.RFC3339)
	srv.RunGit(t, dir, "-c", "user.name="+name, "-c", "user.email="+email,
		"commit", "-q", "--date="+when, "-m", message)
}

// The statistics dialog of a loopback SSH repository reads both scopes:
// the current branch counts the branch's commits, all branches count the
// tagged-only commit too, each summary naming totals, authors and dates.
func TestStatisticsLoopbackSSHScopes(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	// The initial commit is Branchline Test's, authored when the fixture
	// was created; the fixture's own commits follow it hour by hour.
	initialAt, err := strconv.ParseInt(srv.RunGit(t, repo.Path, "log", "-1", "--format=%at", "HEAD"), 10, 64)
	if err != nil {
		t.Fatalf("parse initial commit time: %v", err)
	}
	day := initialAt + 3600

	srv.WriteFile(t, repo.Path, "one.txt", []byte("one\n"))
	srv.RunGit(t, repo.Path, "add", "one.txt")
	statsSSHCommit(t, srv, repo.Path, "Zoë Wǔ", "zoe@example.com", day+3600, "zoe one")
	srv.WriteFile(t, repo.Path, "two.txt", []byte("two\n"))
	srv.RunGit(t, repo.Path, "add", "two.txt")
	statsSSHCommit(t, srv, repo.Path, "Ann Example", "ann@example.com", day+7200, "ann two")
	srv.WriteFile(t, repo.Path, "three.txt", []byte("three\n"))
	srv.RunGit(t, repo.Path, "add", "three.txt")
	srv.RunGit(t, repo.Path, "checkout", "-q", "--detach", "HEAD")
	statsSSHCommit(t, srv, repo.Path, "Ann Example", "ann@example.com", day+10800, "ann tagged only")
	srv.RunGit(t, repo.Path, "tag", "tagged-only")
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	earliest := time.Unix(initialAt, 0).Format("2006-01-02")
	latest := time.Unix(day+7200, 0).Format("2006-01-02")
	openStatisticsThroughMenu(t, h)
	h.drain()

	want := statsSummaryText(3, 3, earliest, latest)
	if !h.ui.HasText(want) {
		t.Errorf("SSH current-branch summary missing %q; texts=%q", want, h.ui.Texts())
	}

	clickStatsRadio(t, h, "All Branches")
	h.drain()
	wantAll := statsSummaryText(4, 3, earliest, time.Unix(day+10800, 0).Format("2006-01-02"))
	if !h.ui.HasText(wantAll) {
		t.Errorf("SSH all-branches summary missing %q; texts=%q", wantAll, h.ui.Texts())
	}
}
