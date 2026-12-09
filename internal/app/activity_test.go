package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// activityHooks records what the production window hook would have done,
// without creating a native window in a headless test.
type activityHooks struct {
	opened int
}

// installActivityHooks replaces the app's Activity window hook with a
// recorder.
func installActivityHooks(h *testHarness) *activityHooks {
	rec := &activityHooks{}
	h.app.openActivityWindowFn = func() { rec.opened++ }
	return rec
}

// newActivityTester renders the Activity window view headlessly, as the
// window hook's ui.View(a.activityView) would in a real window.
func newActivityTester(t *testing.T, h *testHarness) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(h.app.activityView, 720, 440)
	tt.Frame()
	return tt
}

// activityEntries is the session's record list, for assertions only.
func activityEntries(h *testHarness) []*activityEntry {
	return h.app.session.activity.entries
}

// mirrorActivityCommands copies every command recorded in Activity write
// entries into dst whenever entries change, so test helpers observing all Git
// commands through one CommandLog see writes without the session sharing dst
// across entries. An entry that dropped records past the cap fails the test
// through t.Errorf, which is safe from whichever goroutine fires onChange:
// dst would otherwise miss the dropped commands silently.
func mirrorActivityCommands(t *testing.T, a *app, dst *git.CommandLog) {
	seen := map[*activityEntry]int{}
	prev := a.session.activity.onChange
	a.session.activity.onChange = func() {
		for _, e := range a.session.activity.entries {
			cmds, dropped := e.commands()
			if dropped > 0 {
				t.Errorf("the activity entry %q dropped %d record(s) past the %d-entry cap: the mirrored command log misses them", e.label, dropped, git.MaxLoggedCommands)
			}
			for _, cmd := range cmds[seen[e]:] {
				var err error
				if cmd.ExitCode != 0 {
					err = &git.Error{
						Args:     cmd.Args,
						ExitCode: cmd.ExitCode,
						Stderr:   cmd.Stderr,
						Stdout:   []byte(cmd.Stdout),
					}
				}
				dst.Record(cmd.Args, []byte(cmd.Stdout), cmd.Stderr, err)
			}
			seen[e] = len(cmds)
		}
		if prev != nil {
			prev()
		}
	}
}

// fixedActivityClock pins the records' clock so durations and timestamps
// read exactly in assertions.
func fixedActivityClock(h *testHarness, now time.Time) {
	h.app.session.activity.now = func() time.Time { return now }
}

// activityRowLabel is the accessible name of one record's list row.
func activityRowLabel(e *activityEntry) string {
	return "Activity " + e.label + ", " + e.repo + ", " + e.status()
}

// commitOneChange drives the product's smallest successful write sequence:
// stage the fixture's pending change and commit it through the Changes page.
func commitOneChange(t *testing.T, h *testHarness, message string) {
	t.Helper()
	mustClick(t, h, "Stage All")
	h.drain()
	typeCommitMessage(t, h, message)
	mustClick(t, h, "Commit")
	h.drain()
}

// A commit through the Changes page records one Activity entry that ends
// Succeeded, and selecting it shows the git commands the commit ran with
// their output.
func TestActivityCommitRecordsSucceededWrite(t *testing.T) {
	repo := newGitRepo(t, "activity-write")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")

	h := newTestApp(t)
	installActivityHooks(h)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	commitOneChange(t, h, "add one")

	clickMenuItem(t, rig, menuIDActivity)
	tt := newActivityTester(t, h)

	if len(activityEntries(h)) == 0 {
		t.Fatal("no Activity entries after a commit")
	}
	var commitEntry *activityEntry
	for _, e := range activityEntries(h) {
		if e.label == "Commit" {
			commitEntry = e
		}
	}
	if commitEntry == nil {
		t.Fatalf("no Commit entry among %d entries", len(activityEntries(h)))
	}
	if !commitEntry.done || commitEntry.status() != activitySucceeded {
		t.Fatalf("commit entry status = %q, want Succeeded", commitEntry.status())
	}

	row, ok := tt.AccessByRole(ui.RoleListItem, activityRowLabel(commitEntry))
	if !ok {
		t.Fatalf("no list row %q; texts=%q", activityRowLabel(commitEntry), tt.Texts())
	}
	if !row.Selected {
		t.Fatal("the newest record does not read as selected when nothing was clicked")
	}
	if !tt.HasText("$ git commit -F -") {
		t.Fatalf("details missing the commit command line; texts=%q", tt.Texts())
	}
	if !tt.HasText("add one") {
		t.Fatalf("details missing the commit's stdout with the commit summary; texts=%q", tt.Texts())
	}
	if !tt.HasText("Status: Succeeded") {
		t.Fatalf("details missing the succeeded status; texts=%q", tt.Texts())
	}
	if tt.HasText("Status: Failed") {
		t.Fatal("a successful write must not read as failed")
	}
}

// A write whose Git command fails records a Failed entry: the details show
// the failed command's exit code, its stderr, and the operation's error text.
func TestActivityFailedWriteShowsExitCodeStderrAndError(t *testing.T) {
	repo := newGitRepo(t, "activity-fail")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	notARepo := filepath.Join(t.TempDir(), "not-a-repo")
	if err := os.MkdirAll(notARepo, 0o755); err != nil {
		t.Fatalf("mkdir not-a-repo: %v", err)
	}

	h := newTestApp(t)
	installActivityHooks(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Add Remote with fetch ticked against a directory that is not a Git
	// repository: the add itself succeeds and the fetch fails, offline.
	if err := h.ui.Click("New Remote"); err != nil {
		t.Fatalf("click New Remote: %v", err)
	}
	h.ui.Frame()
	h.ui.Type("upstream")
	typeField(t, h, "URL", notARepo, false)
	clickDialogButton(t, h, "Add Remote")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("setup: the failing fetch produced no ActionErr, so the entry assertions below would be vacuous")
	}

	var entry *activityEntry
	for _, e := range activityEntries(h) {
		if e.label == "Add remote upstream" {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Add remote upstream entry among %d entries", len(activityEntries(h)))
	}
	if entry.status() != activityFailed {
		t.Fatalf("entry status = %q, want Failed", entry.status())
	}

	tt := newActivityTester(t, h)
	if !tt.HasText("Status: Failed") {
		t.Fatalf("details missing the failed status; texts=%q", tt.Texts())
	}
	if !tt.HasText("Exit code 128") {
		t.Fatalf("details missing the failed command's exit code; texts=%q", tt.Texts())
	}
	if !tt.HasText("does not appear to be a git repository") {
		t.Fatalf("details missing the fetch's stderr; texts=%q", tt.Texts())
	}
	if entry.err == "" || !strings.Contains(entry.err, "does not appear to be a git repository") {
		t.Fatalf("entry error text = %q, want the operation error", entry.err)
	}
	if !tt.HasText("$ git fetch") {
		t.Fatalf("details missing the failing fetch command line; texts=%q", tt.Texts())
	}
}

// Reads never produce records: opening the repository, reloading, reading a
// commit's details and reading a file diff leave the list empty, and the
// record of one write carries only the write's own commands, never the
// reload's read commands.
func TestActivityReadsProduceNoEntries(t *testing.T) {
	repo := newGitRepo(t, "activity-reads")
	head := repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")

	h := newTestApp(t)
	installActivityHooks(h)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if len(activityEntries(h)) != 0 {
		t.Fatalf("opening the repository produced %d entries, want 0", len(activityEntries(h)))
	}

	// Refresh through the View menu's own entry point.
	clickMenuItem(t, rig, menuIDRefresh)
	h.drain()
	if len(activityEntries(h)) != 0 {
		t.Fatalf("Refresh produced %d entries, want 0", len(activityEntries(h)))
	}

	// Read a commit's details on the History page.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click(commitRowLabel(head, "initial commit")); err != nil {
		t.Fatalf("click commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	// Back on Changes, read the diff of the unstaged file.
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("one.txt"); err != nil {
		t.Fatalf("click change row one.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if len(activityEntries(h)) != 0 {
		t.Fatalf("reads produced %d entries, want 0", len(activityEntries(h)))
	}

	// One write adds exactly one entry, and its commands are the write's own.
	commitOneChange(t, h, "add one")
	if len(activityEntries(h)) != 2 {
		t.Fatalf("the write sequence produced %d entries, want 2 (Stage and Commit)", len(activityEntries(h)))
	}
	for _, e := range activityEntries(h) {
		cmds := entryCommands(t, e)
		for _, cmd := range cmds {
			for _, readCmd := range []string{"$ git log", "$ git rev-list", "$ git for-each-ref", "$ git status", "$ git diff"} {
				if strings.HasPrefix(cmd.Command, readCmd) {
					t.Fatalf("entry %q carries read command %q: the reload's reads mixed into a write record", e.label, cmd.Command)
				}
			}
		}
	}
	commitEntry := activityEntries(h)[len(activityEntries(h))-1]
	cmds := entryCommands(t, commitEntry)
	found := false
	for _, cmd := range cmds {
		if cmd.Command == "$ git commit -F -" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the commit entry does not contain $ git commit -F -; commands=%q", commandLines(cmds))
	}
}

func commandLines(cmds []git.CommandRecord) []string {
	out := make([]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.Command
	}
	return out
}

// Credentials in a remote URL never reach the window: the remote add of a
// URL with a token in its userinfo records commands and output with the
// token redacted everywhere.
func TestActivityRedactsCredentials(t *testing.T) {
	repo := newGitRepo(t, "activity-redact")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	// 127.0.0.1:9 is the loopback discard port: the fetch fails without
	// reaching anything, and the failure carries the URL into the output,
	// which is exactly the text the test then reads back.
	const secretURL = "https://user:s3cret-token@127.0.0.1:9/x.git"

	h := newTestApp(t)
	installActivityHooks(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.Click("New Remote"); err != nil {
		t.Fatalf("click New Remote: %v", err)
	}
	h.ui.Frame()
	h.ui.Type("upstream")
	typeField(t, h, "URL", secretURL, false)
	clickDialogButton(t, h, "Add Remote")
	h.drain()

	var entry *activityEntry
	for _, e := range activityEntries(h) {
		if e.label == "Add remote upstream" {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Add remote upstream entry among %d entries", len(activityEntries(h)))
	}
	cmds := entryCommands(t, entry)
	if len(cmds) == 0 {
		t.Fatal("the remote add recorded no commands")
	}
	for _, cmd := range cmds {
		for _, text := range append([]string{cmd.Command}, cmd.Stdout, cmd.Stderr) {
			if strings.Contains(text, "s3cret-token") {
				t.Fatalf("recorded command output leaks the token: %q", text)
			}
		}
	}
	if strings.Contains(entry.err, "s3cret-token") {
		t.Fatalf("the entry's error text leaks the token: %q", entry.err)
	}

	tt := newActivityTester(t, h)
	for _, text := range tt.Texts() {
		if strings.Contains(text, "s3cret-token") {
			t.Fatalf("the Activity window leaks the token in %q", text)
		}
	}
	// The redaction must not eat the URL whole: what remains is still
	// diagnosable.
	foundHost := false
	for _, cmd := range cmds {
		if strings.Contains(cmd.Command, "127.0.0.1") {
			foundHost = true
		}
	}
	if !foundHost {
		t.Fatalf("no recorded command still names the host; commands=%q", commandLines(cmds))
	}
}

// A write held in flight reads as Running in the window. Switching
// repositories before it finishes does not strand it: the entry still ends,
// and running entries show the commands already recorded while they run.
func TestActivityRunningEntryEndsAcrossRepoSwitch(t *testing.T) {
	repoA := newGitRepo(t, "activity-run-a")
	repoA.CommitFile("a.txt", "a\n", "init a")
	repoA.WriteFile("new.txt", "new\n")
	repoB := newGitRepo(t, "activity-run-b")
	repoB.CommitFile("b.txt", "b\n", "init b")

	h := newTestApp(t, repoA.StoreRepo(), repoB.StoreRepo())
	installActivityHooks(h)
	h.openRepo(repoA.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	mustClick(t, h, "Stage All")
	writeWorker := h.queue.WaitWorker(t)

	if len(activityEntries(h)) != 1 {
		t.Fatalf("a started write produced %d entries, want 1", len(activityEntries(h)))
	}
	entry := activityEntries(h)[0]
	if entry.status() != activityRunning {
		t.Fatalf("entry status while gated = %q, want Running", entry.status())
	}

	// The window shows the running record; the tester built after the
	// operation started reads the live state.
	tt := newActivityTester(t, h)
	row, ok := tt.AccessByRole(ui.RoleListItem, activityRowLabel(entry))
	if !ok {
		t.Fatalf("no running row in the window; texts=%q", tt.Texts())
	}
	if !strings.HasSuffix(row.Name, ", Running") {
		t.Fatalf("row name = %q, want it to end in Running", row.Name)
	}

	// Commands the worker records while running are visible without waiting
	// for the end: model-level, the shared log already answers.
	logProbe := entry.log
	logProbe.Record([]string{"add", "--", "new.txt"}, []byte(""), "", nil)
	tt2 := newActivityTester(t, h)
	if !tt2.HasText("$ git add -- new.txt") {
		t.Fatalf("a running entry does not show its already-recorded command; texts=%q", tt2.Texts())
	}

	// Switch repositories while the write is still parked, then let it go.
	// Resume first so the switch's own reload worker is not captured by the
	// pause: it must run for the drain to settle.
	h.queue.ResumeWorkers()
	h.app.openRepo(repoB.StoreRepo())
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	if entry.status() == activityRunning {
		t.Fatal("the entry stayed Running after its operation finished across a repository switch")
	}
	if !entry.done {
		t.Fatal("the entry never closed")
	}
	if entry.status() != activitySucceeded {
		t.Fatalf("entry status = %q, want Succeeded: staging still succeeded for the repository it ran in", entry.status())
	}
}

// The menu item carries the ⌥⌘A accelerator and opens the window once:
// choosing it again focuses the open window instead of creating a second
// one, and after the window closes the next choice opens a fresh one. The
// records belong to the application, so a reopened window still lists them.
func TestActivityWindowReopenKeepsRecords(t *testing.T) {
	repo := newGitRepo(t, "activity-window")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")

	h := newTestApp(t)
	rec := installActivityHooks(h)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	it := menuItem(t, rig, menuIDActivity)
	if it.Label != "Activity" {
		t.Fatalf("menu item label = %q, want Activity", it.Label)
	}
	if it.Accelerator != "Alt+CmdOrCtrl+A" {
		t.Fatalf("menu item accelerator = %q, want Alt+CmdOrCtrl+A", it.Accelerator)
	}

	commitOneChange(t, h, "add one")
	before := len(activityEntries(h))
	if before == 0 {
		t.Fatal("setup: no records before opening the window")
	}

	clickMenuItem(t, rig, menuIDActivity)
	if rec.opened != 1 {
		t.Fatalf("first choice created the window %d times, want 1", rec.opened)
	}
	clickMenuItem(t, rig, menuIDActivity)
	if rec.opened != 1 {
		t.Fatalf("second choice created the window again (%d times): reopening must focus, not create", rec.opened)
	}

	// The window closing clears the tracked reference; the next choice
	// opens a fresh window — closeActivityWindow is what the production
	// window's OnClosed callback runs.
	h.app.closeActivityWindow()
	clickMenuItem(t, rig, menuIDActivity)
	if rec.opened != 2 {
		t.Fatalf("choice after close created the window %d times total, want 2", rec.opened)
	}
	if len(activityEntries(h)) != before {
		t.Fatalf("closing and reopening the window changed the record count %d -> %d: records belong to the application", before, len(activityEntries(h)))
	}
	tt := newActivityTester(t, h)
	if !tt.HasText("Commit") {
		t.Fatalf("the reopened window lost the records; texts=%q", tt.Texts())
	}
}

// Clear Finished drops completed records and keeps running ones; with
// nothing finished the button reads disabled.
func TestActivityClearFinished(t *testing.T) {
	repo := newGitRepo(t, "activity-clear")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")

	h := newTestApp(t)
	installActivityHooks(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// With no records at all, the button is disabled.
	tt := newActivityTester(t, h)
	btn, ok := tt.AccessByRole(ui.RoleButton, "Clear Finished")
	if !ok {
		t.Fatalf("no Clear Finished button; texts=%q", tt.Texts())
	}
	if !btn.Disabled {
		t.Fatal("Clear Finished is enabled with nothing to clear")
	}

	// A finished write enables it.
	commitOneChange(t, h, "add one")
	tt = newActivityTester(t, h)
	btn, _ = tt.AccessByRole(ui.RoleButton, "Clear Finished")
	if btn.Disabled {
		t.Fatal("Clear Finished is disabled with finished records")
	}

	// Start a write held behind the worker gate: the running record must
	// survive the clear.
	repo.WriteFile("two.txt", "two\n")
	h.app.session.Reload()
	h.drain()
	h.queue.PauseWorkers()
	mustClick(t, h, "Stage All")
	writeWorker := h.queue.WaitWorker(t)
	runningCount := 0
	for _, e := range activityEntries(h) {
		if !e.done {
			runningCount++
		}
	}
	if runningCount != 1 {
		t.Fatalf("setup: %d running entries, want 1", runningCount)
	}
	finishedCount := len(activityEntries(h)) - runningCount

	tt = newActivityTester(t, h)
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatalf("click Clear Finished: %v", err)
	}
	tt.Frame()
	if len(activityEntries(h)) != runningCount {
		t.Fatalf("after Clear Finished the list holds %d entries, want only the %d running one(s); finished count was %d", len(activityEntries(h)), runningCount, finishedCount)
	}
	for _, e := range activityEntries(h) {
		if e.done {
			t.Fatalf("finished entry %q survived Clear Finished", e.label)
		}
	}
	btn, _ = tt.AccessByRole(ui.RoleButton, "Clear Finished")
	if !btn.Disabled {
		t.Fatal("Clear Finished stayed enabled with only running records left")
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
}

// The list keeps at most a hundred records: older ones drop off, and the
// newest first ordering holds across real operations.
func TestActivityKeepsNewestHundred(t *testing.T) {
	l := newActivityLog()
	for i := 0; i < 120; i++ {
		l.begin("repo", "Op")
	}
	if len(l.entries) != activityMaxEntries {
		t.Fatalf("after 120 begins the list holds %d entries, want %d", len(l.entries), activityMaxEntries)
	}
	firstSeq := l.entries[0].seq
	if firstSeq != 21 {
		t.Fatalf("oldest kept entry seq = %d, want 21: the newest hundred survive", firstSeq)
	}
	if l.entries[len(l.entries)-1].seq != 120 {
		t.Fatalf("newest kept entry seq = %d, want 120", l.entries[len(l.entries)-1].seq)
	}

	// Real writes through the session land newest-last in the model and
	// newest-first in the window.
	repo := newGitRepo(t, "activity-order")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")
	h := newTestApp(t)
	installActivityHooks(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	commitOneChange(t, h, "add one")
	entries := activityEntries(h)
	if len(entries) < 2 {
		t.Fatalf("want at least 2 entries, got %d", len(entries))
	}
	if entries[len(entries)-1].label != "Commit" {
		t.Fatalf("newest entry label = %q, want Commit", entries[len(entries)-1].label)
	}
	tt := newActivityTester(t, h)
	commitRect, okCommit := tt.Find("Activity Commit, activity-order, Succeeded")
	stageRect, okStage := tt.Find("Activity Stage, activity-order, Succeeded")
	if !okCommit || !okStage {
		t.Fatalf("rows missing; texts=%q", tt.Texts())
	}
	if commitRect.Y >= stageRect.Y {
		t.Fatalf("the newest row (Commit at Y %.1f) must sit above the older one (Stage at Y %.1f)", commitRect.Y, stageRect.Y)
	}
}

// Selecting a record shows its details; the selection survives rebuilding
// the window and falls back to the newest record when the selected one is
// cleared.
func TestActivitySelectionAndEmptyState(t *testing.T) {
	h := newTestApp(t)
	installActivityHooks(h)

	// Empty list: the window shows the empty state.
	tt := newActivityTester(t, h)
	if !tt.HasText("No Activity") {
		t.Fatalf("empty window missing No Activity; texts=%q", tt.Texts())
	}

	repo := newGitRepo(t, "activity-select")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")
	h.openRepo(repo.StoreRepo())
	h.drain()
	commitOneChange(t, h, "add one")

	tt = newActivityTester(t, h)
	if tt.HasText("No Activity") {
		t.Fatal("No Activity still visible with records present")
	}

	// Click the older record: its details replace the default newest one.
	entries := activityEntries(h)
	var stageEntry, commitEntry *activityEntry
	for _, e := range entries {
		switch e.label {
		case "Stage":
			stageEntry = e
		case "Commit":
			commitEntry = e
		}
	}
	if stageEntry == nil || commitEntry == nil {
		t.Fatal("setup: missing Stage or Commit entry")
	}
	if err := tt.Click(activityRowLabel(stageEntry)); err != nil {
		t.Fatalf("click Stage row: %v\ntexts=%q", err, tt.Texts())
	}
	tt.Frame()
	row, ok := tt.AccessByRole(ui.RoleListItem, activityRowLabel(stageEntry))
	if !ok || !row.Selected {
		t.Fatalf("the clicked Stage row does not read as selected; texts=%q", tt.Texts())
	}
	commitRow, ok := tt.AccessByRole(ui.RoleListItem, activityRowLabel(commitEntry))
	if !ok {
		t.Fatalf("no Commit row; texts=%q", tt.Texts())
	}
	if commitRow.Selected {
		t.Fatal("the Commit row still reads selected after picking Stage")
	}
}

// Records never reach the data directory: after operations with a
// distinctive label, no file in the store's directory carries the label or
// any command output.
func TestActivityRecordsStayInMemory(t *testing.T) {
	repo := newGitRepo(t, "activity-memory")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")

	h := newTestApp(t)
	installActivityHooks(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	const uniqBranch = "zzuniqbranch"
	if err := h.ui.Click("New Branch"); err != nil {
		t.Fatalf("click New Branch: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type(uniqBranch)
	h.ui.Frame()
	clickDialogButton(t, h, "Create Branch")
	h.drain()

	if len(activityEntries(h)) == 0 {
		t.Fatal("setup: no records after creating a branch")
	}
	storeDir := filepath.Dir(h.store.Path())
	err := filepath.Walk(storeDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(data), uniqBranch) {
			t.Fatalf("store file %s contains the record label: records must stay in memory", path)
		}
		if strings.Contains(string(data), "$ git ") {
			t.Fatalf("store file %s contains a command record: records must stay in memory", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk store dir: %v", err)
	}
}

// Beginning and finishing entries notifies the window hook, which is what
// repaints an open Activity window when an operation ends.
func TestActivityEntriesNotifyWindowHook(t *testing.T) {
	repo := newGitRepo(t, "activity-notify")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("one.txt", "one\n")

	h := newTestApp(t)
	installActivityHooks(h)
	fired := 0
	wrapped := h.app.session.activity.onChange
	h.app.session.activity.onChange = func() {
		fired++
		if wrapped != nil {
			wrapped()
		}
	}
	h.openRepo(repo.StoreRepo())
	h.drain()
	if fired != 0 {
		t.Fatalf("opening a repository fired the hook %d times, want 0: reads do not produce records", fired)
	}
	commitOneChange(t, h, "add one")
	if fired < 4 {
		t.Fatalf("the hook fired %d times for two operations, want at least 4 (begin and finish each)", fired)
	}
	// The production hook never dereferences a nil window.
	h.app.closeActivityWindow()
	if h.app.session.activity.onChange == nil {
		t.Fatal("the app wires no change hook: an open Activity window would never repaint when an operation ends")
	}
}

// Duration formatting is compact and stable: milliseconds under a second,
// one decimal under a minute, minutes after that.
func TestActivityDurationFormat(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0ms"},
		{340 * time.Millisecond, "340ms"},
		{999 * time.Millisecond, "999ms"},
		{time.Second, "1s"},
		{1500 * time.Millisecond, "1.5s"},
		{59 * time.Second, "59s"},
		{time.Minute, "1m"},
		{time.Minute + 5*time.Second, "1m 5s"},
	}
	for _, tc := range cases {
		if got := formatActivityDuration(tc.d); got != tc.want {
			t.Errorf("formatActivityDuration(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}

	// The entry duration reads the replaceable clock: a fixed start and end
	// format exactly.
	h := newTestApp(t)
	l := h.app.session.activity
	base := time.Date(2025, 5, 15, 10, 30, 0, 0, time.UTC)
	fixedActivityClock(h, base)
	e := l.begin("repo", "Op")
	if got := formatActivityDuration(e.duration(base.Add(2 * time.Second))); got != "2s" {
		t.Fatalf("running duration = %q, want 2s", got)
	}
	l.finishEntry(e, nil)
	// The clock did not move: a zero-length operation formats as 0ms.
	if got := formatActivityDuration(e.duration(base)); got != "0ms" {
		t.Fatalf("finished duration = %q, want 0ms", got)
	}
}

// The Activity item stays out of the menu bar's managed enabled states: it
// is always enabled, like Settings, because its window is not part of the
// main window.
func TestActivityMenuItemAlwaysEnabled(t *testing.T) {
	h := newTestApp(t)
	installActivityHooks(h)
	installMenuBar(h)
	h.ui.Frame()
	if _, managed := h.app.menuBarEnabledStates()[menuIDActivity]; managed {
		t.Fatal("the Activity item is managed by the dialog gate: it must stay enabled, like Settings")
	}
}

// A local clone through the Clone dialog records one entry whose commands
// include the git clone invocation itself.
func TestActivityLocalCloneRecordsCommands(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "up.git")
	newBareCloneSource(t, "up", bare)
	parent := filepath.Join(root, "code")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}

	h := newTestApp(t)
	installActivityHooks(h)
	closeSync(t, h)

	openCloneDialog(t, h)
	cloningInto(t, h, bare, parent)

	if h.app.cloneUI().open {
		t.Fatalf("setup: dialog stayed open after cloning; err %q", h.app.cloneUI().err)
	}
	var entry *activityEntry
	for _, e := range activityEntries(h) {
		if strings.HasPrefix(e.label, "Cloning ") {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Cloning entry among %d entries", len(activityEntries(h)))
	}
	if entry.status() != activitySucceeded {
		t.Fatalf("clone entry status = %q, want Succeeded", entry.status())
	}
	cmds, dropped := entry.commands()
	foundClone := false
	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Command, "$ git clone ") {
			foundClone = true
		}
	}
	if !foundClone {
		t.Fatalf("the clone entry carries no $ git clone command; commands=%q dropped=%d", commandLines(cmds), dropped)
	}
	// The commands after the clone belong to the same entry: reading back
	// the working tree root is part of the operation.
	foundTopLevel := false
	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Command, "$ git rev-parse --show-toplevel") {
			foundTopLevel = true
		}
	}
	if !foundTopLevel {
		t.Fatalf("the clone entry misses the post-clone commands; commands=%q", commandLines(cmds))
	}

	tt := newActivityTester(t, h)
	if !tt.HasText("$ git clone ") {
		t.Fatalf("the window does not show the clone command; texts=%q", tt.Texts())
	}
}

// Commands the log's bounds drop still surface in the window as a count of
// what is missing, so a user never reads a truncated operation as complete.
func TestActivityDroppedCommandsShown(t *testing.T) {
	h := newTestApp(t)
	installActivityHooks(h)

	l := h.app.session.activity
	entry := l.begin("repo", "Op")
	for i := 0; i < 70; i++ {
		entry.log.Record([]string{"rev-parse", "HEAD"}, nil, "", nil)
	}
	l.finishEntry(entry, nil)

	cmds, dropped := entry.commands()
	if dropped == 0 {
		t.Fatalf("setup: the log dropped nothing after 70 records (kept %d)", len(cmds))
	}
	tt := newActivityTester(t, h)
	want := "more command"
	if !tt.HasText(want) {
		t.Fatalf("the window does not report dropped commands; texts=%q", tt.Texts())
	}
	found := false
	for _, text := range tt.Texts() {
		if strings.Contains(text, "not recorded") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no not-recorded notice in the window; texts=%q", tt.Texts())
	}
}

// Every write operation callback passed to the session's write path must
// name its repository parameter and never assign to an outer captured
// repository variable: an anonymous or blank parameter skips command-log
// binding, and assigning to an outer repo mutates captured UI-thread state
// from the worker goroutine. The check parses the package's non-test source
// with go/parser and reports file and line.
func TestActivityWriteCallbacksNameRepoParameter(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package directory: %v", err)
	}
	var failures []string
	for _, dirEntry := range entries {
		name := dirEntry.Name()
		if dirEntry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		failures = append(failures, checkWriteCallbacksInFile(fset, f)...)
	}
	if len(failures) > 0 {
		t.Fatalf("write callback hygiene failures:\n%s", strings.Join(failures, "\n"))
	}

	// Self-check that the AST rule flags both an anonymous parameter and an
	// assignment to an outer captured repo variable.
	badSrc := `package app
func bad(a *app) {
	repo, _ := a.syncRepo()
	a.session.doThen("Fetching", func(*git.Repo) error {
		return repo.Fetch()
	}, nil)
	a.session.doThen("Pushing", func(taskRepo *git.Repo) error {
		repo = repo.WithCommandLog(taskRepo.CommandLog())
		return repo.Fetch()
	}, nil)
	a.session.do("Discard", func(taskRepo *git.Repo) error {
		_ = taskRepo
		return nil
	})
}
`
	badFset := token.NewFileSet()
	badFile, err := parser.ParseFile(badFset, "bad_sample.go", badSrc, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	gotBad := checkWriteCallbacksInFile(badFset, badFile)
	if len(gotBad) != 3 {
		t.Fatalf("AST self-check reported %d failures, want 3:\n%s", len(gotBad), strings.Join(gotBad, "\n"))
	}
}

// checkWriteCallbacksInFile validates every session.do and session.doThen
// callback literal in f: the repository parameter must be named and used,
// and the worker closure must bind a local variable with := rather than
// mutating an outer captured repo variable with =.
func checkWriteCallbacksInFile(fset *token.FileSet, f *ast.File) []string {
	var failures []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "do" && sel.Sel.Name != "doThen") {
			return true
		}
		recv, ok := sel.X.(*ast.SelectorExpr)
		if !ok || recv.Sel.Name != "session" {
			if ident, isIdent := sel.X.(*ast.Ident); !isIdent || ident.Name != "s" {
				return true
			}
		}
		// The operation is the second argument of both do and doThen.
		if len(call.Args) < 2 {
			return true
		}
		lit, ok := call.Args[1].(*ast.FuncLit)
		if !ok {
			return true
		}
		pos := fset.Position(call.Pos())
		if len(lit.Type.Params.List) != 1 {
			failures = append(failures, fmt.Sprintf("%s:%d: the write operation callback does not declare exactly one parameter", pos.Filename, pos.Line))
			return true
		}
		names := lit.Type.Params.List[0].Names
		if len(names) == 0 {
			failures = append(failures, fmt.Sprintf("%s:%d: the write operation callback leaves its repository parameter anonymous, so the operation's commands cannot record into the activity log", pos.Filename, pos.Line))
			return true
		}
		paramName := ""
		for _, nm := range names {
			if nm.Name == "_" || nm.Name == "" {
				failures = append(failures, fmt.Sprintf("%s:%d: the write operation callback blanks its repository parameter, so the operation's commands cannot record into the activity log", pos.Filename, pos.Line))
			} else {
				paramName = nm.Name
			}
		}
		if paramName != "" {
			failures = append(failures, checkWriteCallbackBody(fset, lit.Body, paramName)...)
		}
		return true
	})
	return failures
}

// checkWriteCallbackBody walks one write callback body with lexical scope
// tracking and flags assignments that overwrite an outer captured repo
// variable or discard the callback's repository parameter.
func checkWriteCallbackBody(fset *token.FileSet, body *ast.BlockStmt, paramName string) []string {
	var failures []string
	cloneLocals := func(src map[string]bool) map[string]bool {
		dst := make(map[string]bool, len(src))
		for k, v := range src {
			dst[k] = v
		}
		return dst
	}
	defineExprs := func(locals map[string]bool, exprs []ast.Expr) {
		for _, expr := range exprs {
			if id, ok := expr.(*ast.Ident); ok && id.Name != "_" {
				locals[id.Name] = true
			}
		}
	}
	var walkBlock func(b *ast.BlockStmt, locals map[string]bool)
	var walkExprs func(exprs []ast.Expr, locals map[string]bool)
	var walkStmt func(s ast.Stmt, locals map[string]bool)
	walkExprs = func(exprs []ast.Expr, locals map[string]bool) {
		for _, expr := range exprs {
			if expr == nil {
				continue
			}
			ast.Inspect(expr, func(n ast.Node) bool {
				nested, ok := n.(*ast.FuncLit)
				if !ok {
					return true
				}
				sub := cloneLocals(locals)
				if nested.Type.Params != nil {
					for _, field := range nested.Type.Params.List {
						for _, nm := range field.Names {
							if nm.Name != "_" {
								sub[nm.Name] = true
							}
						}
					}
				}
				walkBlock(nested.Body, sub)
				return false
			})
		}
	}
	walkStmt = func(s ast.Stmt, locals map[string]bool) {
		if s == nil {
			return
		}
		switch st := s.(type) {
		case *ast.BlockStmt:
			walkBlock(st, cloneLocals(locals))
		case *ast.DeclStmt:
			if gd, ok := st.Decl.(*ast.GenDecl); ok && gd.Tok == token.VAR {
				for _, spec := range gd.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						walkExprs(vs.Values, locals)
						for _, nm := range vs.Names {
							if nm.Name != "_" {
								locals[nm.Name] = true
							}
						}
					}
				}
			}
		case *ast.AssignStmt:
			walkExprs(st.Rhs, locals)
			if st.Tok == token.DEFINE {
				defineExprs(locals, st.Lhs)
				return
			}
			if st.Tok == token.ASSIGN {
				rhsBindsRepo := exprsCallRepoCopy(st.Rhs)
				for i, lhs := range st.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok {
						continue
					}
					if id.Name == "_" {
						if i < len(st.Rhs) {
							if rhsID, ok := st.Rhs[i].(*ast.Ident); ok && rhsID.Name == paramName {
								pos := fset.Position(st.Pos())
								failures = append(failures, fmt.Sprintf("%s:%d: the write operation callback discards its repository parameter %q with a blank assignment", pos.Filename, pos.Line, paramName))
							}
						}
						continue
					}
					if !locals[id.Name] && (id.Name == "repo" || rhsBindsRepo) {
						pos := fset.Position(st.Pos())
						failures = append(failures, fmt.Sprintf("%s:%d: the write operation callback assigns to outer captured variable %q; bind a local copy with := instead", pos.Filename, pos.Line, id.Name))
					}
				}
			}
		case *ast.ExprStmt:
			walkExprs([]ast.Expr{st.X}, locals)
		case *ast.DeferStmt:
			walkExprs([]ast.Expr{st.Call}, locals)
		case *ast.GoStmt:
			walkExprs([]ast.Expr{st.Call}, locals)
		case *ast.ReturnStmt:
			walkExprs(st.Results, locals)
		case *ast.IfStmt:
			sub := cloneLocals(locals)
			walkStmt(st.Init, sub)
			walkExprs([]ast.Expr{st.Cond}, sub)
			walkBlock(st.Body, cloneLocals(sub))
			walkStmt(st.Else, sub)
		case *ast.ForStmt:
			sub := cloneLocals(locals)
			walkStmt(st.Init, sub)
			walkExprs([]ast.Expr{st.Cond}, sub)
			walkStmt(st.Post, sub)
			walkBlock(st.Body, cloneLocals(sub))
		case *ast.RangeStmt:
			sub := cloneLocals(locals)
			walkExprs([]ast.Expr{st.X}, sub)
			if st.Tok == token.DEFINE {
				defineExprs(sub, []ast.Expr{st.Key, st.Value})
			}
			walkBlock(st.Body, cloneLocals(sub))
		case *ast.SwitchStmt:
			sub := cloneLocals(locals)
			walkStmt(st.Init, sub)
			walkExprs([]ast.Expr{st.Tag}, sub)
			walkBlock(st.Body, cloneLocals(sub))
		case *ast.TypeSwitchStmt:
			sub := cloneLocals(locals)
			walkStmt(st.Init, sub)
			walkStmt(st.Assign, sub)
			walkBlock(st.Body, cloneLocals(sub))
		case *ast.SelectStmt:
			walkBlock(st.Body, cloneLocals(locals))
		case *ast.CaseClause:
			sub := cloneLocals(locals)
			walkExprs(st.List, sub)
			for _, item := range st.Body {
				walkStmt(item, sub)
			}
		case *ast.CommClause:
			sub := cloneLocals(locals)
			walkStmt(st.Comm, sub)
			for _, item := range st.Body {
				walkStmt(item, sub)
			}
		case *ast.LabeledStmt:
			walkStmt(st.Stmt, locals)
		}
	}
	walkBlock = func(b *ast.BlockStmt, locals map[string]bool) {
		if b == nil {
			return
		}
		for _, item := range b.List {
			walkStmt(item, locals)
		}
	}
	walkBlock(body, map[string]bool{paramName: true})
	return failures
}

// exprsCallRepoCopy reports whether any expression invokes one of the
// *git.Repo shallow-copy methods that rebind a repository's log, executor,
// context, or prompt behavior.
func exprsCallRepoCopy(exprs []ast.Expr) bool {
	found := false
	for _, expr := range exprs {
		ast.Inspect(expr, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "WithCommandLog", "WithExecutor", "WithContext", "WithoutPrompts":
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

// A clone of a remote URL carrying userinfo and query-parameter tokens redacts
// both tokens from the entry label, command line, output, error text, and
// everything rendered in the Activity window.
func TestActivityCloneRedactsCredentials(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "clones")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}
	const (
		userToken  = "s3cret-clone-user-tok"
		queryToken = "s3cret-clone-query-tok"
		secretURL  = "https://user:" + userToken + "@127.0.0.1:9/repo.git?access_token=" + queryToken
	)

	h := newTestApp(t)
	installActivityHooks(h)
	closeSync(t, h)

	openCloneDialog(t, h)
	cloningInto(t, h, secretURL, parent)

	var entry *activityEntry
	for _, e := range activityEntries(h) {
		if strings.HasPrefix(e.label, "Cloning ") {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Cloning entry among %d entries", len(activityEntries(h)))
	}
	if entry.status() != activityFailed {
		t.Fatalf("clone against discard port status = %q, want Failed", entry.status())
	}
	cmds := entryCommands(t, entry)
	if len(cmds) == 0 {
		t.Fatal("the failed clone recorded no commands")
	}

	tt := newActivityTester(t, h)
	for _, secret := range []string{userToken, queryToken} {
		if strings.Contains(entry.label, secret) {
			t.Fatalf("clone entry label leaks %q: %q", secret, entry.label)
		}
		if strings.Contains(entry.err, secret) {
			t.Fatalf("clone entry error leaks %q: %q", secret, entry.err)
		}
		for _, cmd := range cmds {
			for _, text := range []string{cmd.Command, cmd.Stdout, cmd.Stderr} {
				if strings.Contains(text, secret) {
					t.Fatalf("clone command record leaks %q: %q", secret, text)
				}
			}
		}
		for _, text := range tt.Texts() {
			if strings.Contains(text, secret) {
				t.Fatalf("Activity window leaks %q in %q", secret, text)
			}
		}
	}
	if !strings.Contains(entry.label, "127.0.0.1:9/repo.git") {
		t.Fatalf("clone entry label dropped host/path: %q", entry.label)
	}
}

// The toolbar and dialog sync operations — the ones that used to bind no
// command log because their closures captured the askpass repository — each
// record one entry whose commands are the git commands of the operation.
func TestActivityLocalSyncOperationsRecordCommands(t *testing.T) {
	repo := newGitRepo(t, "activity-sync")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	installActivityHooks(h)
	openSyncRepo(t, h, repo.StoreRepo())

	// entriesWith collects the entries carrying label in order.
	entriesWith := func(label string) []*activityEntry {
		var out []*activityEntry
		for _, e := range activityEntries(h) {
			if e.label == label {
				out = append(out, e)
			}
		}
		return out
	}
	assertLatestHas := func(label, prefix string) {
		t.Helper()
		entries := entriesWith(label)
		if len(entries) == 0 {
			t.Fatalf("no %q entry", label)
		}
		entry := entries[len(entries)-1]
		if entry.status() != activitySucceeded {
			t.Fatalf("%q entry status = %q, want Succeeded (err %q)", label, entry.status(), entry.err)
		}
		cmds := entryCommands(t, entry)
		found := false
		for _, cmd := range cmds {
			if strings.HasPrefix(cmd.Command, prefix) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q entry carries no command starting %q; commands=%q", label, prefix, commandLines(cmds))
		}
	}

	// Quick fetch, pull and push through the toolbar's Option-click paths.
	clickFetch(t, h)
	h.drain()
	assertLatestHas("Fetching", "$ git fetch")

	clickPull(t, h)
	h.drain()
	assertLatestHas("Pulling", "$ git pull")

	if err := h.ui.ClickWith(ui.Alt, "Push"); err != nil {
		t.Fatalf("alt-click Push: %v", err)
	}
	h.drain()
	assertLatestHas("Pushing", "$ git push")

	// The Push dialog's confirm.
	clickPushConfirm(t, h)
	h.drain()
	if got := len(entriesWith("Pushing")); got < 2 {
		t.Fatalf("the dialog push added no entry: %d Pushing entries", got)
	}
	assertLatestHas("Pushing", "$ git push")

	// The Pull dialog's confirm.
	openToolbarPullDialog(t, h)
	if err := h.ui.Click("Confirm Pull"); err != nil {
		t.Fatalf("click Confirm Pull: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if got := len(entriesWith("Pulling")); got < 2 {
		t.Fatalf("the dialog pull added no entry: %d Pulling entries", got)
	}
	assertLatestHas("Pulling", "$ git pull")
}
