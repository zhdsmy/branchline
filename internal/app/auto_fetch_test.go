package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/activity"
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
func autoFetchEntries(h *testHarness) []*activity.Entry {
	var out []*activity.Entry
	for _, e := range h.app.session.Activity.Entries {
		if e.Label == "Auto-fetching" {
			out = append(out, e)
		}
	}
	return out
}

// fetchRecords collects the git fetch invocations recorded in one Activity
// entry's command log, failing when the log dropped records.
func fetchRecords(t *testing.T, e *activity.Entry) []git.CommandRecord {
	t.Helper()
	records := entryCommands(t, e)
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
		n += len(fetchRecords(h.t, e))
	}
	return n
}

// openAutoFetchRepo opens the repository in a rigged harness, registers
// sync/askpass teardown, and primes the automatic fetch's timer: the first
// tick after opening stamps the opening time, and no automatic fetch may run
// inside the first interval.
func openAutoFetchRepo(t *testing.T, h *testHarness, rig *autoRefreshRig, meta store.Repo) {
	t.Helper()
	closeSync(t, h)
	h.openRepo(meta)
	h.drain()
	primeAutoFetch(t, h, rig)
}

// userFetchedBefore makes the open repository one the user has fetched in,
// as they have in any they work with. A repository new in the list waits for
// that, so the tests of the manual fetches and pulls go without it.
func userFetchedBefore(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.store.MarkFetched(h.app.session.Meta().ID); err != nil {
		t.Fatal(err)
	}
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
	userFetchedBefore(t, h)

	// A peer advances the remote behind the repository's back.
	peerHead := pushPeerCommit(t, bareDir, "main", "peer.txt", "peer\n", "peer commit")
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
	if status := entries[0].Status(); status != activity.Succeeded {
		t.Fatalf("automatic fetch entry status = %q, want %q", status, activity.Succeeded)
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
	userFetchedBefore(t, h)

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
	userFetchedBefore(t, h)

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
	userFetchedBefore(t, h)

	originPeer := pushPeerCommit(t, originBare, "main", "o.txt", "o\n", "origin peer commit")
	upstreamPeer := pushPeerCommit(t, upstreamBare, "main", "u.txt", "u\n", "upstream peer commit")
	originBefore := trackingRef(t, repo, "origin", "main")
	upstreamBefore := trackingRef(t, repo, "upstream", "main")

	excludeRemote(t, h, "origin")

	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)

	entries := autoFetchEntries(h)
	if len(entries) != 1 {
		t.Fatalf("automatic Activity entries = %d, want exactly 1", len(entries))
	}
	fetches := fetchRecords(t, entries[0])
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
	userFetchedBefore(t, h)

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
	if status := entries[0].Status(); status != activity.Failed {
		t.Fatalf("automatic fetch entry status = %q, want %q", status, activity.Failed)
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
	userFetchedBefore(t, h)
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
	userFetchedBefore(t, h)

	// Peer-advance repo B's remote. Inside the fresh interval no automatic
	// fetch runs for B — the dropped fetch of A must not count as B's — and
	// past it the fetch picks the peer commit up.
	peerHead := pushPeerCommit(t, bareB, "main", "peer.txt", "peer\n", "peer commit")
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

// A manual operation's failure leaves its error message in the session's
// action error, and an automatic fetch due afterward must neither clear nor
// overwrite it: the scheduler stays idle until the user dismisses the error,
// after which the very next due tick fetches as usual.
func TestAutoFetchPreservesManualActionErr(t *testing.T) {
	repo := newGitRepo(t, "af-action-err")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	originBare := repo.AddBareRemote("origin")
	brokenBare := repo.AddBareRemote("broken")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())
	userFetchedBefore(t, h)

	peerHead := pushPeerCommit(t, originBare, "main", "peer.txt", "peer\n", "peer commit")
	excludeRemote(t, h, "broken")
	if err := os.RemoveAll(brokenBare); err != nil {
		t.Fatalf("remove broken bare remote: %v", err)
	}

	// Trigger a real manual fetch failure on the broken remote through the
	// sidebar remote menu so a genuine ActionErr lands in the toolbar.
	chooseRemoteFetch(t, h, "broken")
	h.drain()
	h.ui.Frame()
	if h.app.session.ActionErr() == nil {
		t.Fatal("fixture: manual fetch of the removed remote produced no ActionErr")
	}
	wantErr := h.app.session.ActionErr().Error()

	// Past the full interval the manual error must remain untouched and no
	// automatic fetch may run beneath it.
	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)
	if got := h.app.session.ActionErr(); got == nil || got.Error() != wantErr {
		t.Fatalf("ActionErr after the due tick = %v, want preserved %q", got, wantErr)
	}
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("due tick while a manual ActionErr was showing ran %d automatic fetch command(s), want 0", got)
	}
	if got := trackingRef(t, repo, "origin", "main"); got == peerHead {
		t.Fatal("origin tracking ref moved while the manual ActionErr was still showing")
	}

	// Dismissing the error clears ActionErr and lets the very next tick fetch.
	if err := h.ui.Click("Dismiss Error"); err != nil {
		t.Fatalf("click Dismiss Error: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ActionErr lingered after Dismiss Error: %v", err)
	}
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick after Dismiss Error ran %d automatic fetch command(s), want 1", got)
	}
	if got := trackingRef(t, repo, "origin", "main"); got != peerHead {
		t.Fatalf("origin tracking ref after Dismiss Error = %q, want %q", got, peerHead)
	}
}

// Partial-remote automatic fetching continues past a single failing remote so
// one unreachable remote never starves the healthy ones, and skips a remote
// deleted between the scheduling tick and execution without failing.
func TestAutoFetchPartialRemoteFailureContinuesAndSkipsDeleted(t *testing.T) {
	t.Run("failing-remote-continues", func(t *testing.T) {
		repo := newGitRepo(t, "af-partial-fail")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		excludedBare := repo.AddBareRemote("excluded")
		brokenBare := repo.AddBareRemote("broken")
		upstreamBare := repo.AddBareRemote("upstream")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())
		userFetchedBefore(t, h)

		excludedPeer := pushPeerCommit(t, excludedBare, "main", "e.txt", "e\n", "excluded peer")
		upstreamPeer := pushPeerCommit(t, upstreamBare, "main", "u.txt", "u\n", "upstream peer")
		excludedBefore := trackingRef(t, repo, "excluded", "main")
		if excludedBefore == excludedPeer {
			t.Fatal("fixture: excluded tracking ref already carries the peer commit")
		}
		if err := os.RemoveAll(brokenBare); err != nil {
			t.Fatalf("remove broken bare remote: %v", err)
		}
		excludeRemote(t, h, "excluded")

		rig.clock.advance(11 * time.Minute)
		tickAutoRefresh(t, h)

		entries := autoFetchEntries(h)
		if len(entries) != 1 {
			t.Fatalf("automatic Activity entries = %d, want 1", len(entries))
		}
		if status := entries[0].Status(); status != activity.Failed {
			t.Fatalf("Activity status with one broken remote = %q, want %q", status, activity.Failed)
		}
		fetches := fetchRecords(t, entries[0])
		if len(fetches) != 2 {
			t.Fatalf("fetch commands = %d, want 2 (broken and upstream)", len(fetches))
		}
		if got := trackingRef(t, repo, "upstream", "main"); got != upstreamPeer {
			t.Fatalf("upstream tracking ref = %q, want %q — failing broken remote must not starve upstream", got, upstreamPeer)
		}
		if got := trackingRef(t, repo, "excluded", "main"); got != excludedBefore {
			t.Fatalf("excluded tracking ref moved from %q to %q", excludedBefore, got)
		}
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("failed partial automatic fetch surfaced in ActionErr: %v", err)
		}
	})

	t.Run("deleted-remote-skipped", func(t *testing.T) {
		repo := newGitRepo(t, "af-partial-deleted")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.AddBareRemote("excluded")
		repo.AddBareRemote("vanished")
		upstreamBare := repo.AddBareRemote("upstream")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())
		userFetchedBefore(t, h)

		upstreamPeer := pushPeerCommit(t, upstreamBare, "main", "u.txt", "u\n", "upstream peer")
		excludeRemote(t, h, "excluded")

		// Pause the worker after the tick schedules [upstream, vanished],
		// delete vanished from git before the worker executes, then release.
		rig.clock.advance(11 * time.Minute)
		h.queue.PauseWorkers()
		autoRefreshTick(h.app)
		w := h.queue.WaitWorker(t)
		repo.Git("remote", "remove", "vanished")
		h.queue.ResumeWorkers()
		h.queue.ReleaseWorker(w)
		h.drain()

		entries := autoFetchEntries(h)
		if len(entries) != 1 {
			t.Fatalf("automatic Activity entries = %d, want 1", len(entries))
		}
		if status := entries[0].Status(); status != activity.Succeeded {
			t.Fatalf("Activity status when a scheduled remote vanished = %q, want %q", status, activity.Succeeded)
		}
		fetches := fetchRecords(t, entries[0])
		if len(fetches) != 1 {
			t.Fatalf("fetch commands = %d, want 1 (only upstream)", len(fetches))
		}
		if !containsString(fetches[0].Args, "upstream") || containsString(fetches[0].Args, "vanished") {
			t.Fatalf("fetch args = %q, want only upstream", fetches[0].Args)
		}
		if got := trackingRef(t, repo, "upstream", "main"); got != upstreamPeer {
			t.Fatalf("upstream tracking ref = %q, want %q", got, upstreamPeer)
		}
	})
}

// Pull and the sidebar's per-remote Fetch both restart the automatic fetch
// interval from their completion, and closing and reopening the same
// repository starts a fresh interval from the reopening time.
func TestAutoFetchPullSidebarAndReopenTimers(t *testing.T) {
	t.Run("pull-restarts-timer", func(t *testing.T) {
		repo := newGitRepo(t, "af-pull-reset")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.AddBareRemote("origin")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())

		rig.clock.advance(5 * time.Minute)
		clickPull(t, h)
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("manual pull failed: %v", err)
		}

		rig.clock.advance(5*time.Minute + time.Second)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 0 {
			t.Fatalf("tick ten minutes after opening ran %d automatic fetch command(s), want 0 — pull must restart the interval", got)
		}
		rig.clock.advance(5 * time.Minute)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 1 {
			t.Fatalf("tick past the restarted interval ran %d automatic fetch command(s), want 1", got)
		}
	})

	t.Run("sidebar-fetch-restarts-timer", func(t *testing.T) {
		repo := newGitRepo(t, "af-sidebar-reset")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.AddBareRemote("origin")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())

		rig.clock.advance(5 * time.Minute)
		chooseRemoteFetch(t, h, "origin")
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("sidebar remote fetch failed: %v", err)
		}

		rig.clock.advance(5*time.Minute + time.Second)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 0 {
			t.Fatalf("tick ten minutes after opening ran %d automatic fetch command(s), want 0 — sidebar remote fetch must restart the interval", got)
		}
		rig.clock.advance(5 * time.Minute)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 1 {
			t.Fatalf("tick past the restarted interval ran %d automatic fetch command(s), want 1", got)
		}
	})

	t.Run("close-and-reopen-resets-timer", func(t *testing.T) {
		repo := newGitRepo(t, "af-reopen-reset")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.AddBareRemote("origin")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())
		userFetchedBefore(t, h)

		rig.clock.advance(8 * time.Minute)
		h.app.session.Close()
		tickAutoRefresh(t, h)

		h.openRepo(repo.StoreRepo())
		h.drain()
		primeAutoFetch(t, h, rig)

		// Five minutes after reopening (thirteen after the first open):
		// still inside the fresh interval.
		rig.clock.advance(5 * time.Minute)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 0 {
			t.Fatalf("tick five minutes after reopening ran %d automatic fetch command(s), want 0", got)
		}
		rig.clock.advance(5*time.Minute + time.Second)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 1 {
			t.Fatalf("tick past the reopened interval ran %d automatic fetch command(s), want 1", got)
		}
	})
}

// Automatic fetch runs even when the application is in the background with
// automatic status refresh disabled, and touches only remote-tracking refs:
// HEAD, local branches, staged and unstaged working-tree edits, untracked
// files and stashes stay identical.
func TestAutoFetchBackgroundAndDataSafety(t *testing.T) {
	repo := newGitRepo(t, "af-bg-safety")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.CreateBranch("feature")

	// Create a stash, then a staged file, an unstaged edit, and an untracked
	// file so every working-tree surface is populated before automatic fetch.
	if err := os.WriteFile(filepath.Join(repo.Path(), "a.txt"), []byte("stashed\n"), 0o644); err != nil {
		t.Fatalf("write file to stash: %v", err)
	}
	repo.Git("stash", "push", "-m", "keep-me")
	if err := os.WriteFile(filepath.Join(repo.Path(), "staged.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatalf("write staged file: %v", err)
	}
	repo.Git("add", "staged.txt")
	if err := os.WriteFile(filepath.Join(repo.Path(), "a.txt"), []byte("unstaged\n"), 0o644); err != nil {
		t.Fatalf("write unstaged edit: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo.Path(), "untracked.txt"), []byte("untracked\n"), 0o644); err != nil {
		t.Fatalf("write untracked file: %v", err)
	}

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())
	userFetchedBefore(t, h)

	// Put the app in the background and turn status refresh off: automatic
	// fetch must still fire on its own interval.
	rig.state.foreground = false
	prefs := h.store.Settings()
	prefs.DisableStatusUpdate = true
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("disable status refresh: %v", err)
	}

	peerHead := pushPeerCommit(t, bareDir, "main", "peer.txt", "peer\n", "peer commit")
	headBefore := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	headsBefore := repo.Git("for-each-ref", "refs/heads")
	statusBefore := repo.Git("status", "--porcelain")
	stashBefore := repo.Git("stash", "list")

	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)

	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("background tick ran %d automatic fetch command(s), want 1", got)
	}
	if got := trackingRef(t, repo, "origin", "main"); got != peerHead {
		t.Fatalf("origin tracking ref = %q, want %q", got, peerHead)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != headBefore {
		t.Fatalf("HEAD changed: got %q, want %q", got, headBefore)
	}
	if got := repo.Git("for-each-ref", "refs/heads"); got != headsBefore {
		t.Fatalf("local branches changed:\ngot:\n%s\nwant:\n%s", got, headsBefore)
	}
	if got := repo.Git("status", "--porcelain"); got != statusBefore {
		t.Fatalf("working tree/index status changed:\ngot:\n%s\nwant:\n%s", got, statusBefore)
	}
	if got := repo.Git("stash", "list"); got != stashBefore {
		t.Fatalf("stash list changed:\ngot:\n%s\nwant:\n%s", got, stashBefore)
	}
}
