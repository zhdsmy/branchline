package app

import (
	"os"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/store"
)

// primeSSHAutoFetch opens an SSH repository in a rigged harness and primes
// the automatic fetch's timer, exactly as the local prime does — except the
// opening goes through the Repository Switcher, the path SSH repositories
// take.
func primeSSHAutoFetch(t *testing.T, h *testHarness, rig *autoRefreshRig, repo store.Repo) {
	t.Helper()
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial SSH load failed: %v", err)
	}
	primeAutoFetch(t, h, rig)
}

// Over a loopback SSH connection the automatic fetch runs on the same
// interval it does locally: a commit a peer pushes to the server's bare
// origin moves the server repository's tracking ref only once the interval
// has fully passed, never before.
func TestAutoFetchLoopbackSSHInterval(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-u", "origin", "main")

	h := newTestApp(t, repo)
	rig := installAutoRefresh(t, h)
	closeSync(t, h)
	primeSSHAutoFetch(t, h, rig, repo)
	userFetchedBefore(t, h)

	peerHead := remoteBranchLinuxPushPeer(t, srv, bareDir, "main", "peer.txt", "server peer commit")
	headBefore := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	rig.clock.advance(10*time.Minute - time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 0 {
		t.Fatalf("tick inside the SSH interval ran %d automatic fetch command(s), want 0", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got == peerHead {
		t.Fatal("the server tracking ref moved inside the interval")
	}

	rig.clock.advance(2 * time.Second)
	tickAutoRefresh(t, h)
	if got := autoFetchCount(h); got != 1 {
		t.Fatalf("tick past the SSH interval ran %d automatic fetch command(s), want exactly 1", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != peerHead {
		t.Fatalf("server tracking ref after the automatic fetch = %q, want %q", got, peerHead)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("the automatic fetch moved the server HEAD: got %q, want unchanged %q", got, headBefore)
	}
}

// Over SSH the per-remote exclusion holds exactly as it does locally: with
// origin excluded the automatic fetch fetches only upstream, and origin's
// tracking ref never moves.
func TestAutoFetchLoopbackSSHExcludedRemote(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path
	originBare := srv.InitBareRepo(t, "origin")
	upstreamBare := srv.InitBareRepo(t, "upstream")
	srv.RunGit(t, repoDir, "remote", "add", "origin", originBare)
	srv.RunGit(t, repoDir, "push", "-u", "origin", "main")
	srv.RunGit(t, repoDir, "remote", "add", "upstream", upstreamBare)
	srv.RunGit(t, repoDir, "push", "-q", "upstream", "main")

	h := newTestApp(t, repo)
	rig := installAutoRefresh(t, h)
	closeSync(t, h)
	primeSSHAutoFetch(t, h, rig, repo)
	userFetchedBefore(t, h)

	originPeer := remoteBranchLinuxPushPeer(t, srv, originBare, "main", "origin-peer.txt", "origin peer commit")
	upstreamPeer := remoteBranchLinuxPushPeer(t, srv, upstreamBare, "main", "upstream-peer.txt", "upstream peer commit")
	originBefore := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main")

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
	if args := fetches[0].Args; !containsString(args, "upstream") || containsString(args, "--all") {
		t.Fatalf("automatic fetch args = %q, want exactly upstream, never --all", args)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/upstream/main"); got != upstreamPeer {
		t.Fatalf("upstream tracking ref = %q, want the peer's %q", got, upstreamPeer)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != originBefore {
		t.Fatalf("excluded origin tracking ref moved from %q to %q", originBefore, got)
	}
	if originBefore == originPeer {
		t.Fatal("fixture: origin's tracking ref already carried the peer commit")
	}
}

// The automatic fetch never asks: behind the password gate every question
// the fetch's ssh asks is cancelled before any dialog opens, the fetch ends
// as a silent failure, and the same question during a manual Fetch opens the
// password dialog exactly as it always did.
func TestAutoFetchNeverPromptsLoopbackSSH(t *testing.T) {
	const password = "hunter2t0ps3cret"
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-u", "origin", "main")

	h := newTestApp(t, repo)
	rig := installAutoRefresh(t, h)
	closeSync(t, h)
	primeSSHAutoFetch(t, h, rig, repo)
	userFetchedBefore(t, h)

	// Only now does the password gate step in front of ssh: the repository
	// is loaded, and every further ssh — the automatic fetch's included —
	// meets the gate.
	gateDir := passwordGateWrapper(t, srv.SSHProgram(), password)
	t.Setenv("PATH", gateDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	rig.clock.advance(11 * time.Minute)
	tickAutoRefresh(t, h)

	entries := autoFetchEntries(h)
	if len(entries) != 1 {
		t.Fatalf("automatic Activity entries = %d, want exactly 1 — the fetch must run and fail", len(entries))
	}
	if status := entries[0].Status(); status != activity.Failed {
		t.Fatalf("automatic fetch entry status = %q, want %q — the cancelled question must fail it", status, activity.Failed)
	}
	if h.ui.HasText("The remote host requires password") {
		t.Fatalf("the automatic fetch opened the password dialog; texts=%q", h.ui.Texts())
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancelled automatic fetch surfaced in ActionErr: %v", err)
	}

	// A manual Fetch meets the same gate through the same dialog the user
	// has always seen: the question arrives, and the correct password lets
	// the fetch through.
	peerHead := remoteBranchLinuxPushPeer(t, srv, bareDir, "main", "manual-peer.txt", "manual proof commit")
	clickFetch(t, h)
	h.ui.Frame()
	waitAskPass(t, h)
	if !h.ui.HasText("The remote host requires password") {
		t.Fatalf("password dialog title missing for the manual fetch; texts=%q", h.ui.Texts())
	}
	h.ui.Type(password)
	h.ui.Frame()
	if err := h.ui.Click("OK"); err != nil {
		t.Fatalf("click OK in password dialog: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("manual fetch with the answered password failed: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != peerHead {
		t.Fatalf("tracking ref after the manual fetch = %q, want %q", got, peerHead)
	}
}

// Automatic fetch's non-interactive askpass is isolated from the interactive
// passDialog: even while an automatic fetch worker of repo A is actively in
// flight, switching to a password-gated SSH repo B and starting a manual Fetch
// opens the password dialog and completes once answered, instead of having its
// question silently cancelled.
func TestAutoFetchSilenceDoesNotAffectConcurrentPromptLoopbackSSH(t *testing.T) {
	const password = "hunter2t0ps3cret"
	repoA := newGitRepo(t, "af-concurrent-a")
	repoA.CommitFile("a.txt", "a\n", "commit a")
	repoA.AddBareRemote("origin")

	repoB, srv := loopbackSSHRepo(t)
	bareB := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoB.Path, "remote", "add", "origin", bareB)
	srv.RunGit(t, repoB.Path, "push", "-u", "origin", "main")
	peerHead := remoteBranchLinuxPushPeer(t, srv, bareB, "main", "peer.txt", "concurrent peer commit")

	h := newTestApp(t, repoA.StoreRepo(), repoB)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repoA.StoreRepo())
	userFetchedBefore(t, h)

	// Install the password gate before starting repo A's worker so no
	// background goroutine races on process environment.
	gateDir := passwordGateWrapper(t, srv.SSHProgram(), password)
	t.Setenv("PATH", gateDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// Hold repo A's automatic fetch worker deterministically inside its git
	// execution while we switch to repo B and trigger a manual Fetch.
	gating := newGatingExecutor(nil)
	t.Cleanup(gating.unblock)
	curRepo := h.app.session.Repo()
	realExec := curRepo.Exec
	gating.arm(realExec)
	curRepo.Exec = gating

	rig.clock.advance(11 * time.Minute)
	autoRefreshTick(h.app)
	select {
	case <-gating.entered:
	case <-time.After(queueTimeout):
		t.Fatal("repo A's automatic fetch worker did not enter git execution")
	}

	// Switch to repo B while repo A's automatic fetch is still in flight; its
	// initial promptless load fails immediately at the password gate.
	clickSwitch(t, h, repoB.Name)
	h.queue.RunNext(t)
	h.ui.Frame()
	if h.app.session.LoadErr() == nil {
		t.Fatal("fixture: repo B initial promptless load succeeded behind the password gate")
	}

	// Start a manual Fetch on repo B while repo A's automatic fetch is still
	// held inside its worker: the interactive password dialog must open.
	clickFetch(t, h)
	h.ui.Frame()
	waitAskPass(t, h)
	if !h.ui.HasText("The remote host requires password") {
		t.Fatalf("password dialog title missing during concurrent automatic fetch; texts=%q", h.ui.Texts())
	}
	h.ui.Type(password)
	h.ui.Frame()
	if err := h.ui.Click("OK"); err != nil {
		t.Fatalf("click OK in password dialog: %v", err)
	}
	h.ui.Frame()

	// Release repo A's automatic fetch and drain everything cleanly.
	gating.unblock()
	h.drain()
	curRepo.Exec = realExec

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("manual fetch during concurrent automatic fetch failed: %v", err)
	}
	if got := srv.RunGit(t, repoB.Path, "rev-parse", "refs/remotes/origin/main"); got != peerHead {
		t.Fatalf("repo B tracking ref = %q, want %q", got, peerHead)
	}
}
