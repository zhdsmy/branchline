package app

import (
	"testing"
	"time"
)

// The three remaining pull entries — the toolbar Pull dialog, the remote
// branch row's Pull into dialog, and the local branch row's Pull item — each
// fetch before they merge, so their completion restarts the automatic fetch
// interval exactly as the quick pull's does. The first four subtests follow
// the pull-restarts-timer shape of TestAutoFetchPullSidebarAndReopenTimers:
// a pull ending five minutes after the repository opened means the tick ten
// minutes after the opening is still inside the restarted interval, and the
// automatic fetch fires only once a full interval passed since the pull.
// Their repository is new in the list, so they also show that the pull is
// what lets the automatic fetch start.

// assertAutoFetchRestartedAt proves the timer restarted where the pull
// completed: five minutes and a second after that completion — ten after the
// repository opened — no automatic fetch may have run yet, and a full
// interval after it exactly one has. It assumes the completion happened five
// minutes after opening, as every scenario of this file arranges.
func assertAutoFetchRestartedAt(t *testing.T, h *testHarness, rig *autoRefreshRig, entry string) {
	t.Helper()
	rig.clock.advance(5*time.Minute + time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick ten minutes after opening ran %d automatic fetch command(s), want 0 — the %s must restart the interval", got, entry)
	}
	rig.clock.advance(5 * time.Minute)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick past the restarted interval ran %d automatic fetch command(s), want 1", got)
	}
}

func TestAutoFetchPullEntryCompletionTimers(t *testing.T) {
	t.Run("pull-dialog-restarts-timer", func(t *testing.T) {
		repo, _ := pullDialogFixture(t, "af-pulldlg-reset")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())

		rig.clock.advance(5 * time.Minute)
		openToolbarPullDialog(t, h)
		if err := h.ui.Click("Confirm Pull"); err != nil {
			t.Fatalf("click Confirm Pull: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("pull dialog pull failed: %v", err)
		}

		assertAutoFetchRestartedAt(t, h, rig, "pull dialog pull")
	})

	t.Run("remote-branch-pull-restarts-timer", func(t *testing.T) {
		repo, _ := remotePullFixture(t, "af-rbpull-reset")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())

		rig.clock.advance(5 * time.Minute)
		chooseRemotePullInto(t, h, "origin/feature", "main")
		confirmRemotePull(t, h)
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("remote branch pull failed: %v", err)
		}

		assertAutoFetchRestartedAt(t, h, rig, "remote branch pull")
	})

	t.Run("branch-menu-pull-restarts-timer", func(t *testing.T) {
		repo, _ := pullDialogFixture(t, "af-branchpull-reset")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())

		rig.clock.advance(5 * time.Minute)
		if err := h.ui.RightClick("main"); err != nil {
			t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
		}
		if err := h.ui.ChooseMenuItem("Pull 'origin/main'"); err != nil {
			t.Fatalf("choose Pull 'origin/main': %v", err)
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("branch menu pull failed: %v", err)
		}

		assertAutoFetchRestartedAt(t, h, rig, "branch menu pull")
	})

	// A pull the guard refuses still ends: its completion restarts the
	// interval like every other. The refusal leaves its error in the toolbar,
	// which holds the automatic fetch back by itself until the user dismisses
	// it — so the timing assertions run after the dismissal.
	t.Run("guard-rejected-pull-restarts-timer", func(t *testing.T) {
		repo, _ := pullDialogFixture(t, "af-guard-reset")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())

		rig.clock.advance(5 * time.Minute)
		openToolbarPullDialog(t, h)
		// A commit landing behind the open dialog moves HEAD, so the worker's
		// guard refuses the pull before anything is fetched or merged.
		repo.CommitFile("ext.txt", "ext\n", "external commit")
		if err := h.ui.Click("Confirm Pull"); err != nil {
			t.Fatalf("click Confirm Pull: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.drain()

		assertRepoErrorShown(t, h, "changed after the dialog opened")
		if err := h.ui.Click("Dismiss Error"); err != nil {
			t.Fatalf("click Dismiss Error: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("ActionErr lingered after Dismiss Error: %v", err)
		}

		assertAutoFetchRestartedAt(t, h, rig, "guard-rejected pull")
	})

	// A completion arriving after the repository switched away is dropped
	// before the timer is restamped: the old repository's pull must never
	// touch the new repository's interval, which counts from the new
	// repository's first tick (autoFetchTick primes the stamp on a new
	// generation). The dropped completion lands five minutes after repo A
	// opened and repo B's priming tick comes two minutes later, so a stamp
	// from the dropped completion would let the automatic fetch fire a full
	// two minutes early.
	t.Run("stale-pull-completion-does-not-restart-timer", func(t *testing.T) {
		repoA, _ := pullDialogFixture(t, "af-stale-pull-a")
		repoB, _ := pullDialogFixture(t, "af-stale-pull-b")

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repoA.StoreRepo())
		userFetchedBefore(t, h)

		// Start the branch menu pull of repo A behind the worker gate and
		// switch to repo B before the pull can finish.
		rig.clock.advance(5 * time.Minute)
		h.queue.PauseWorkers()
		if err := h.ui.RightClick("main"); err != nil {
			t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
		}
		if err := h.ui.ChooseMenuItem("Pull 'origin/main'"); err != nil {
			t.Fatalf("choose Pull 'origin/main': %v", err)
		}
		pullWorker := h.queue.WaitWorker(t)
		h.openRepo(repoB.StoreRepo())
		loadWorker := h.queue.WaitWorker(t)
		h.queue.ResumeWorkers()
		h.queue.ReleaseWorker(pullWorker)
		h.queue.ReleaseWorker(loadWorker)
		h.drain()

		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("repo B load failed: %v", err)
		}
		if got := h.app.session.Meta().Path; got != repoB.Path() {
			t.Fatalf("active repository = %q, want %q", got, repoB.Path())
		}
		userFetchedBefore(t, h)

		// The dropped completion of repo A's pull landed five minutes after
		// repo A opened. Repo B's timer is stamped at its first tick, two
		// minutes later (seven minutes after repo A opened).
		rig.clock.advance(2 * time.Minute)
		tickAutoRefresh(t, h) // primes repo B's timer
		if got := autoFetchCount(h); got != 0 {
			t.Fatalf("the priming tick ran %d automatic fetch command(s), want 0", got)
		}

		// Ten minutes and one second after the dropped completion — eight
		// minutes and one second into repo B's ten-minute interval (1m59s
		// short of one): a stamp from the dropped completion would fire here,
		// whereas repo B's priming stamp must not.
		rig.clock.advance(8*time.Minute + time.Second)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 0 {
			t.Fatalf("tick ten minutes and one second after the dropped completion (8m01s into repo B's interval) ran %d automatic fetch command(s), want 0 — a stale pull completion must not restamp the timer", got)
		}
		rig.clock.advance(2 * time.Minute)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 1 {
			t.Fatalf("tick past repo B's interval ran %d automatic fetch command(s), want 1", got)
		}
	})
}
