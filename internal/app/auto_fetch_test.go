package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// The automatic background fetch: once per fetch interval the open
// repository fetches its included remotes through the session's write path,
// without ever asking the user anything and without surfacing failures.
// These tests drive the scheduler through the refresh tick and the rig's
// fake clock, exactly as the automatic refresh tests do; the fetch interval
// counts in minutes, so the advances are minutes where theirs are seconds.

// autoFetchEntries returns the Activity entries opened by the automatic
// fetch, oldest first.
func autoFetchEntries(h *testHarness) []*activityEntry {
	var out []*activityEntry
	for _, e := range h.app.session.activity.entries {
		if e.label == "Auto-fetching" {
			out = append(out, e)
		}
	}
	return out
}

// fetchRecords collects the git fetch invocations recorded in one Activity
// entry's command log.
func fetchRecords(e *activityEntry) []git.CommandRecord {
	records, _ := e.commands()
	var out []git.CommandRecord
	for _, r := range records {
		if len(r.Args) > 0 && r.Args[0] == "fetch" {
			out = append(out, r)
		}
	}
	return out
}

// autoFetchCount answers how many git fetch invocations every automatic
// fetch of the app ran so far.
func autoFetchCount(h *testHarness) int {
	n := 0
	for _, e := range autoFetchEntries(h) {
		n += len(fetchRecords(e))
	}
	return n
}

// openAutoFetchRepo opens the repository in a rigged harness and primes the
// automatic fetch's timer: the first tick after opening stamps the opening
// time, and no automatic fetch may run inside the first interval.
func openAutoFetchRepo(t *testing.T, h *testHarness, rig *autoRefreshRig, meta store.Repo) {
	t.Helper()
	h.openRepo(meta)
	h.drain()
	primeAutoFetch(t, h, rig)
}

// primeAutoFetch runs the tick that stamps the repository's opening time and
// fails when that tick fetched anything: an automatic fetch before the first
// full interval is the one behavior every scenario here depends on.
func primeAutoFetch(t *testing.T, h *testHarness, rig *autoRefreshRig) {
	t.Helper()
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("the priming tick ran %d automatic fetch command(s), want 0 — the opening must only stamp the clock", got)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("snapshot load failed: %v", err)
	}
}

// peerPushMain clones the bare repository, commits file on top of main and
// pushes, returning the new head the bare repository's main points to. It is
// the outside world advancing the remote behind the open repository's back.
func peerPushMain(t *testing.T, bareDir, file, content, message string) string {
	t.Helper()
	peerDir := filepath.Join(t.TempDir(), "peer")
	runGitCommand(t, "", "clone", "-q", bareDir, peerDir)
	runGitCommand(t, peerDir, "config", "user.name", "Peer")
	runGitCommand(t, peerDir, "config", "user.email", "peer@branchline.local")
	runGitCommand(t, peerDir, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(peerDir, file), []byte(content), 0o644); err != nil {
		t.Fatalf("write peer file: %v", err)
	}
	runGitCommand(t, peerDir, "add", "--", file)
	runGitCommand(t, peerDir, "commit", "-q", "-m", message)
	runGitCommand(t, peerDir, "push", "-q", "origin", "main")
	return strings.TrimSpace(runGitCommand(t, peerDir, "rev-parse", "HEAD"))
}

// trackingRef reads a remote-tracking reference of the fixture repository.
func trackingRef(t *testing.T, repo *gitRepoFixture, remote, branch string) string {
	t.Helper()
	return strings.TrimSpace(repo.Git("rev-parse", "refs/remotes/"+remote+"/"+branch))
}

// excludeRemote saves the repository's settings with the remote left out of
// automatic fetching, exactly as the remote menu's toggle writes it.
func excludeRemote(t *testing.T, h *testHarness, remote string) {
	t.Helper()
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatalf("repository %q missing from the store", id)
	}
	if err := h.store.UpdateLocal(id, meta.Local.WithAutoFetch(remote, false)); err != nil {
		t.Fatalf("exclude %s from automatic fetching: %v", remote, err)
	}
}

// An automatic fetch runs once the full interval passed since the repository
// opened, never before: the tick short of the interval runs no git fetch at
// all, the one past it fetches exactly once through an Activity entry of its
// own label and updates the remote-tracking reference — never HEAD.
func TestAutoFetchInterval(t *testing.T) {
	repo := newGitRepo(t, "af-interval")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())

	// A peer advances the remote behind the repository's back.
	peerHead := peerPushMain(t, bareDir, "peer.txt", "peer\n", "peer commit")
	before := trackingRef(t, repo, "origin", "main")
	if before == peerHead {
		t.Fatal("fixture: the tracking ref already carries the peer commit")
	}
	headBefore := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	// One second short of the ten-minute interval: nothing fetches.
	rig.clock.advance(10*time.Minute - time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick inside the interval ran %d automatic fetch command(s), want 0", got)
	}
	if got := trackingRef(t, repo, "origin", "main"); got != before {
		t.Fatalf("tracking ref moved to %q inside the interval", got)
	}

	// Past the interval the tick fetches once and the tracking ref updates.
	rig.clock.advance(2 * time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick past the interval ran %d automatic fetch command(s), want exactly 1", got)
	}
	if got := trackingRef(t, repo, "origin", "main"); got != peerHead {
		t.Fatalf("tracking ref after the automatic fetch = %q, want the peer's %q", got, peerHead)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != headBefore {
		t.Fatalf("the automatic fetch moved HEAD: got %q, want unchanged %q", got, headBefore)
	}
	entries := autoFetchEntries(h)
	if len(entries) != 1 {
		t.Fatalf("automatic Activity entries = %d, want exactly 1", len(entries))
	}
	if status := entries[0].status(); status != activitySucceeded {
		t.Fatalf("automatic fetch entry status = %q, want %q", status, activitySucceeded)
	}
}

// A manual fetch restarts the interval: the automatic fetch comes a full
// interval after the manual one finished, not after the repository opened.
func TestAutoFetchManualFetchRestartsTimer(t *testing.T) {
	repo := newGitRepo(t, "af-manual-reset")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())
	closeSync(t, h)

	// Five minutes in, a manual fetch runs; its completion restarts the clock.
	rig.clock.advance(5 * time.Minute)
	clickFetch(t, h)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("manual fetch failed: %v", err)
	}

	// Ten minutes after opening — five after the manual fetch — nothing
	// runs: had the clock kept counting from the opening, the fetch would
	// fire here.
	rig.clock.advance(5*time.Minute + time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick ten minutes after opening ran %d automatic fetch command(s), want 0 — the manual fetch must restart the interval", got)
	}

	// One second short of a full interval after the manual fetch: still
	// nothing.
	rig.clock.advance(5*time.Minute - 2*time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick inside the restarted interval ran %d automatic fetch command(s), want 0", got)
	}

	// A full interval after the manual fetch the automatic one runs.
	rig.clock.advance(2 * time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick past the restarted interval ran %d automatic fetch command(s), want exactly 1", got)
	}
}

// With automatic fetching off no tick ever fetches; after re-enabling it
// with a one-minute interval the due tick fetches at once, and the next one
// follows one minute later rather than ten.
func TestAutoFetchDisabledAndIntervalChange(t *testing.T) {
	repo := newGitRepo(t, "af-disabled")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())

	prefs := h.store.Settings()
	prefs.AutoFetch = false
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("disable automatic fetching: %v", err)
	}

	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick with automatic fetching off ran %d fetch command(s), want 0", got)
	}

	// Re-enabled with a one-minute interval: already past it, the next tick
	// fetches at once.
	prefs = h.store.Settings()
	prefs.AutoFetch = true
	prefs.FetchMinutes = 1
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("re-enable automatic fetching: %v", err)
	}
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick after re-enabling ran %d automatic fetch command(s), want exactly 1", got)
	}

	// The new interval rules the next round: thirty seconds short nothing
	// runs, past the minute the fetch repeats.
	rig.clock.advance(30 * time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick inside the one-minute interval ran %d total automatic fetch command(s), want still 1", got)
	}
	rig.clock.advance(31 * time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 2 {
		t.Fatalf("tick past the one-minute interval ran %d total automatic fetch command(s), want exactly 2", got)
	}
}

// A busy session and an open dialog each hold the automatic fetch back; once
// the operation finishes and the dialog closes, the next due tick fetches.
func TestAutoFetchBusyAndDialogGate(t *testing.T) {
	repo := newGitRepo(t, "af-gates")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())
	closeSync(t, h)

	// A manual fetch in flight makes the session busy; the due tick starts
	// nothing of its own.
	rig.clock.advance(11 * time.Minute)
	h.queue.PauseWorkers()
	clickFetch(t, h)
	manualWorker := h.queue.WaitWorker(t)
	autoRefreshTick(h.app)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick while the session was busy ran %d automatic fetch command(s), want 0", got)
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(manualWorker)
	h.drain()
	// The manual fetch restamped the clock: measure the interval fresh.
	rig.clock.advance(11 * time.Minute)

	// With the Fetch dialog open the due tick stays silent; the dialog
	// closing lets the very next tick fetch.
	if err := h.ui.Click("Fetch"); err != nil {
		t.Fatalf("open the Fetch dialog: %v", err)
	}
	h.ui.Frame()
	if framedDialogs == 0 {
		t.Fatal("fixture: no dialog counted in the frame the Fetch dialog shows in")
	}
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick with a dialog open ran %d automatic fetch command(s), want 0", got)
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("close the Fetch dialog: %v", err)
	}
	h.ui.Frame()
	if framedDialogs != 0 {
		t.Fatal("fixture: the dialog count did not return to zero after Cancel")
	}
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick after the dialog closed ran %d automatic fetch command(s), want exactly 1", got)
	}
}

// With one of two remotes excluded the automatic fetch fetches only the
// other — the excluded one's tracking ref never moves — and with every
// remote excluded no git fetch runs at all.
func TestAutoFetchExcludedRemotes(t *testing.T) {
	repo := newGitRepo(t, "af-excluded")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	originBare := repo.AddBareRemote("origin")
	upstreamBare := repo.AddBareRemote("upstream")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())

	originPeer := peerPushMain(t, originBare, "o.txt", "o\n", "origin peer commit")
	upstreamPeer := peerPushMain(t, upstreamBare, "u.txt", "u\n", "upstream peer commit")
	originBefore := trackingRef(t, repo, "origin", "main")
	upstreamBefore := trackingRef(t, repo, "upstream", "main")

	excludeRemote(t, h, "origin")

	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)

	entries := autoFetchEntries(h)
	if len(entries) != 1 {
		t.Fatalf("automatic Activity entries = %d, want exactly 1", len(entries))
	}
	fetches := fetchRecords(entries[0])
	if len(fetches) != 1 {
		t.Fatalf("automatic fetch commands = %d, want exactly the one remote's", len(fetches))
	}
	args := fetches[0].Args
	if !containsString(args, "upstream") {
		t.Fatalf("automatic fetch args = %q, want upstream named", args)
	}
	if containsString(args, "origin") || containsString(args, "--all") {
		t.Fatalf("automatic fetch args = %q, want neither origin nor --all", args)
	}
	if got := trackingRef(t, repo, "upstream", "main"); got != upstreamPeer {
		t.Fatalf("upstream tracking ref = %q, want the peer's %q", got, upstreamPeer)
	}
	if got := trackingRef(t, repo, "origin", "main"); got != originBefore {
		t.Fatalf("excluded origin tracking ref moved from %q to %q", originBefore, got)
	}
	if upstreamBefore == upstreamPeer || originBefore == originPeer {
		t.Fatal("fixture: a tracking ref already carried its peer commit")
	}

	// Excluding the second remote too silences the fetch entirely.
	excludeRemote(t, h, "upstream")
	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick with every remote excluded ran %d total automatic fetch command(s), want still 1", got)
	}
	if got := len(autoFetchEntries(h)); got != 1 {
		t.Fatalf("automatic Activity entries with every remote excluded = %d, want still 1", got)
	}
}

// A failing automatic fetch disturbs nothing: no error reaches the toolbar
// or the sync error of a manual operation, no toast shows, and the Activity
// records the failure under the automatic label. The next interval tries
// again exactly once — no retry storm.
func TestAutoFetchFailureSilent(t *testing.T) {
	repo := newGitRepo(t, "af-failure")
	head := repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())
	closeSync(t, h)

	// Seed a manual operation's validation error: detaching HEAD and clicking
	// Push leaves its pre-flight message in the sync error the automatic
	// fetch must never clear or overwrite.
	repo.Git("checkout", head)
	h.app.session.Reload()
	h.drain()
	clickPush(t, h)
	h.ui.Frame()
	wantErr := "HEAD is detached: check out a branch to push it."
	if got := syncStateFor(h.app).syncErr; got != wantErr {
		t.Fatalf("fixture: syncErr = %q, want the seeded %q", got, wantErr)
	}

	// Break the remote so the automatic fetch fails for real.
	if err := os.RemoveAll(bareDir); err != nil {
		t.Fatalf("remove the bare origin: %v", err)
	}

	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)

	entries := autoFetchEntries(h)
	if len(entries) != 1 {
		t.Fatalf("automatic Activity entries = %d, want exactly 1", len(entries))
	}
	if status := entries[0].status(); status != activityFailed {
		t.Fatalf("automatic fetch entry status = %q, want %q", status, activityFailed)
	}
	if got := syncStateFor(h.app).syncErr; got != wantErr {
		t.Fatalf("the failed automatic fetch touched the manual sync error: got %q, want unchanged %q", got, wantErr)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the failed automatic fetch surfaced in ActionErr: %v", err)
	}
	if h.ui.HasText("cannot fetch") || h.ui.HasText("Could not resolve hostname") {
		t.Fatalf("the automatic fetch failure is visible in the window; texts=%q", h.ui.Texts())
	}

	// The failure does not retry inside the interval; the next interval ends
	// in exactly one more failed attempt.
	rig.clock.advance(5 * time.Minute)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick inside the interval after the failure ran %d total automatic fetch command(s), want still 1", got)
	}
	rig.clock.advance(6 * time.Minute)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 2 {
		t.Fatalf("tick past the next interval ran %d total automatic fetch command(s), want exactly 2", got)
	}
}

// Switching repositories while an automatic fetch is in flight drops its
// completion: the new repository loads untouched, and its own interval
// starts from the moment it opened — a full interval passes before its
// first automatic fetch.
func TestAutoFetchSwitchRepoDuringFetch(t *testing.T) {
	repoA := newGitRepo(t, "af-switch-a")
	repoA.CommitFile("a.txt", "a\n", "commit a")
	repoA.AddBareRemote("origin")
	repoB := newGitRepo(t, "af-switch-b")
	repoB.CommitFile("b.txt", "b\n", "commit b")
	bareB := repoB.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repoA.StoreRepo())
	closeSync(t, h)
	if _, err := h.store.Add(repoB.StoreRepo()); err != nil {
		t.Fatalf("add repo B: %v", err)
	}

	// Start the automatic fetch of repo A behind the worker gate and switch
	// to repo B before the fetch can finish.
	rig.clock.advance(11 * time.Minute)
	h.queue.PauseWorkers()
	autoRefreshTick(h.app)
	fetchWorker := h.queue.WaitWorker(t)
	if !h.app.session.Busy() {
		t.Fatal("fixture: the automatic fetch did not mark the session busy")
	}
	if label := h.app.session.BusyLabel(); label != "Auto-fetching" {
		t.Fatalf("busy label = %q, want Auto-fetching", label)
	}
	h.openRepo(repoB.StoreRepo())
	loadWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(fetchWorker)
	h.queue.ReleaseWorker(loadWorker)
	h.drain()

	// Repo B loads as itself: no error from repo A's dropped fetch touches it.
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("repo B load failed: %v", err)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("repo A's dropped automatic fetch left an error on repo B: %v", err)
	}
	if got := h.app.session.Meta().Path; got != repoB.Path() {
		t.Fatalf("active repository = %q, want %q", got, repoB.Path())
	}

	// Peer-advance repo B's remote. Inside the fresh interval no automatic
	// fetch runs for B — the dropped fetch of A must not count as B's — and
	// past it the fetch picks the peer commit up.
	peerHead := peerPushMain(t, bareB, "peer.txt", "peer\n", "peer commit")
	tickAutoRefresh(t, h) // primes repo B's timer
	rig.clock.advance(10*time.Minute - time.Second)
	tickAutoRefresh(t, h)
	if got := trackingRef(t, repoB, "origin", "main"); got == peerHead {
		t.Fatal("repo B's tracking ref updated inside its first interval")
	}
	rig.clock.advance(2 * time.Second)
	tickAutoRefresh(t, h)
	if got := trackingRef(t, repoB, "origin", "main"); got != peerHead {
		t.Fatalf("repo B tracking ref after its first automatic fetch = %q, want %q", got, peerHead)
	}
}
