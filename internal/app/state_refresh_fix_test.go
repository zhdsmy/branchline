package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/repository"
	"github.com/zhdsmy/branchline/internal/store"
)

// pollFixtureState is the one metadata record the samePollState unit checks
// build from: snapshot and poll both derive from it, so the field under test
// is the only difference between them.
func pollFixtureState() repository.State {
	return repository.State{
		Status: git.Status{
			Branch: "main",
			Head:   "1111111111111111111111111111111111111111",
		},
		Refs:       git.Refs{Branches: []git.Branch{{FullName: "refs/heads/main", Hash: "1111111111111111111111111111111111111111"}}},
		Stashes:    []git.Stash{{Index: 0, Name: "stash@{0}", Hash: "2222222222222222222222222222222222222222"}},
		RemoteURLs: map[string]string{"origin": "https://example.com/one/repo.git"},
	}
}

// A remote URL the poll fails to read arrives as a nil map, and the check
// must not reload for it: the snapshot's verified URLs stay authoritative.
// A poll that reads a URL differing from the snapshot's is a real change.
func TestStateRefreshFixRemoteURLReadFailureKeepsSnapshot(t *testing.T) {
	state := pollFixtureState()
	snap := repository.Snapshot{State: state}

	// The poll failed its URL read: nil RemoteURLs, everything else equal.
	failed := state
	failed.RemoteURLs = nil
	if !samePollState(snap, failed) {
		t.Fatal("a nil URL map — the read failed — compared different, want unchanged")
	}

	// The poll read a changed URL: the comparison must see it.
	moved := state
	moved.RemoteURLs = map[string]string{"origin": "https://example.com/moved/repo.git"}
	if samePollState(snap, moved) {
		t.Fatal("a changed remote URL compared equal, want a difference the check reloads for")
	}

	// The poll read the same URLs: unchanged.
	if !samePollState(snap, state) {
		t.Fatal("identical state compared different, want unchanged")
	}
}

// A bisecting snapshot with another operation in progress — a merge — reads
// unchanged when the poll reports that other operation, because the full
// load derives its bisect marker from a probe the poll does not run. When
// the poll reports no operation at all the bisect is gone and the states
// differ.
func TestStateRefreshFixBisectWithMergeReadsUnchanged(t *testing.T) {
	state := pollFixtureState()
	bisectSnap := repository.Snapshot{State: state}
	bisectSnap.Status.State = "bisect"

	pollMerge := state
	pollMerge.Status.State = "merge"
	if !samePollState(bisectSnap, pollMerge) {
		t.Fatal("bisecting snapshot against a merging poll compared different, want unchanged")
	}

	pollBisect := state
	pollBisect.Status.State = "bisect"
	if !samePollState(bisectSnap, pollBisect) {
		t.Fatal("bisecting snapshot against a bisecting poll compared different, want unchanged")
	}

	pollNone := state
	pollNone.Status.State = ""
	if samePollState(bisectSnap, pollNone) {
		t.Fatal("bisecting snapshot against a poll with no operation compared equal — the ended bisect must differ")
	}
}

// Changing a remote's URL in a terminal must reach the app at the next
// automatic refresh: only .git/config changes — no reference, no status
// letter, no stash — so the URL comparison of the poll is the only thing
// that can notice.
func TestStateRefreshFixRemoteURLChangeReloads(t *testing.T) {
	repo := newGitRepo(t, "srf-remoteurl")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bare := repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())
	if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != bare {
		t.Fatalf("fixture: snapshot URL = %q, want %q", got, bare)
	}

	// The user repoints origin in a terminal.
	repo.Git("remote", "set-url", "origin", "https://example.com/moved/repo.git")

	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the tick past the interval")

	if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != "https://example.com/moved/repo.git" {
		t.Fatalf("remote URL after the refresh = %q, want the new %q — the refresh never noticed the change", got, "https://example.com/moved/repo.git")
	}
}

// Ending a bisect in a terminal must reach the app at the next automatic
// refresh. The bisect never moved HEAD, so no reference, no status letter
// and no stash changed: only the operation state itself differs.
func TestStateRefreshFixBisectResetReloads(t *testing.T) {
	repo := newGitRepo(t, "srf-bisect")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CommitFile("a.txt", "two\n", "second commit")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())

	// A bisect starts in the terminal and stops before moving HEAD: the bad
	// commit is HEAD itself and no good commit is marked, so nothing checks
	// anything out.
	repo.Git("bisect", "start")
	repo.Git("bisect", "bad")
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != h.app.session.Snapshot().Status.Head {
		t.Fatal("fixture: the bisect moved HEAD — the proof needs it unmoved")
	}
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("fixture: the refresh did not pick up the bisect; state = %q", got)
	}

	// The user abandons the bisect in the terminal.
	repo.Git("bisect", "reset")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the tick after bisect reset")

	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the refresh = %q, want the bisect gone — the refresh never noticed git bisect reset", got)
	}
}

// A bisect in progress with nothing changing must not reload: the refresh
// keeps noticing the bisect — which the poll's own status text reads — as
// unchanged, exactly as a quiet repository does, so consecutive checks past
// the interval never advance the load generation.
func TestStateRefreshFixBisectInProgressStaysQuiet(t *testing.T) {
	repo := newGitRepo(t, "srf-bisectquiet")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CommitFile("a.txt", "two\n", "second commit")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())

	// Start the bisect in the terminal and let the refresh pick it up once.
	repo.Git("bisect", "start")
	repo.Git("bisect", "bad")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("fixture: the refresh did not pick up the bisect; state = %q", got)
	}

	// Two consecutive checks past the interval with nothing changed: the
	// load generation must never advance, as it does not for a quiet
	// repository.
	for i := 1; i <= 2; i++ {
		genBefore := h.app.session.LoadGeneration()
		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, fmt.Sprintf("quiet bisect check %d", i))
		if got := h.app.session.LoadGeneration() - genBefore; got != 0 {
			t.Fatalf("quiet bisect check %d advanced the load generation by %d, want 0 — an unchanged bisect must not reload", i, got)
		}
		if got := h.app.session.Snapshot().Status.State; got != "bisect" {
			t.Fatalf("quiet bisect check %d lost the bisect state; state = %q", i, got)
		}
	}
}

// Changing the git program in Settings rebuilds the open repository's
// executor at once, and the capability probe must start over for the new
// program: a user switching to an older git must not keep the operations
// only the replaced git supports.
func TestStateRefreshFixRebuildExecutorReprobes(t *testing.T) {
	requireHostGitVersion(t, 2, 38)
	root := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git on PATH: %v", err)
	}
	// A git answering version 2.30.0 — no rebase --update-refs — and
	// otherwise working as the real one.
	oldGit := filepath.Join(root, "oldgit")
	script := "#!/bin/sh\n" +
		"isversion=\"\"\nfor a do [ \"$a\" = \"--version\" ] && isversion=yes; done\n" +
		"if [ -n \"$isversion\" ]; then echo 'git version 2.30.0'; exit 0; fi\n" +
		"exec " + shellQ(realGit) + " \"$@\"\n"
	if err := os.WriteFile(oldGit, []byte(script), 0o755); err != nil {
		t.Fatalf("write old git: %v", err)
	}

	repo := newGitRepo(t, "srf-toolchain")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if caps, ok := h.app.session.GitCapabilities(); !ok || !caps.RebaseUpdateRefs {
		t.Fatalf("fixture: capabilities = %+v ok %v, want a modern git verified", caps, ok)
	}
	if !h.app.session.SupportsRebaseUpdateRefs() {
		t.Fatal("fixture: the modern git does not support rebase --update-refs")
	}

	// The user points Settings at the older git; the open repository's
	// executor is rebuilt for it.
	if err := h.app.saveGitToolchainSettings(oldGit, "parent", git.Trace{}); err != nil {
		t.Fatalf("save toolchain settings: %v", err)
	}
	h.app.session.RebuildExecutor()
	h.drain()

	if h.app.session.SupportsRebaseUpdateRefs() {
		t.Fatal("rebase --update-refs still reads as supported after switching to git 2.30.0 — the capability answer of the replaced program survived")
	}
	caps, ok := h.app.session.GitCapabilities()
	if !ok {
		t.Fatal("capabilities unverified after the rebuild's reprobe")
	}
	if got := fmt.Sprintf("%d.%d.%d", caps.Version.Major, caps.Version.Minor, caps.Version.Patch); got != "2.30.0" {
		t.Fatalf("version after the rebuild = %q, want the new program's 2.30.0", got)
	}
}

// probeScriptExecutor delegates every Git command to the real executor of
// the repository and scripts only the bare "--version" probe: probe number
// n waits on the n-th gate before answering with the n-th script entry.
// The executor instance survives the session's executor rebuilds, and every
// probe indexes the same script in order, so the test controls exactly which
// probe answers what and when.
type probeScriptExecutor struct {
	git.Executor

	mu      sync.Mutex
	probes  int
	entries []probeScriptEntry
	started chan int
}

type probeScriptEntry struct {
	gate chan struct{}
	out  string
	err  error
}

func newProbeScriptExecutor(entries []probeScriptEntry) *probeScriptExecutor {
	return &probeScriptExecutor{
		entries: entries,
		started: make(chan int, 16),
	}
}

func (p *probeScriptExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) != 1 || args[0] != "--version" {
		p.mu.Lock()
		base := p.Executor
		p.mu.Unlock()
		return base.Run(ctx, stdin, args...)
	}
	p.mu.Lock()
	n := p.probes
	p.probes++
	var entry probeScriptEntry
	if n < len(p.entries) {
		entry = p.entries[n]
	}
	started := p.started
	base := p.Executor
	p.mu.Unlock()
	select {
	case started <- n:
	default:
	}
	if entry.gate != nil {
		select {
		case <-entry.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if entry.out == "" && entry.err == nil {
		return base.Run(ctx, stdin, args...)
	}
	if entry.err != nil {
		return nil, entry.err
	}
	return []byte(entry.out), nil
}

// awaitProbe waits until the executor observed probe n entering its gate.
func (p *probeScriptExecutor) awaitProbe(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(queueTimeout)
	for {
		select {
		case got := <-p.started:
			if got == n {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for version probe %d to start", n)
		}
	}
}

// closeGates releases every scripted probe, the failure-path counterpart of
// the test's ordered releases: a test bailing out midway must not strand a
// worker behind a gate no step reaches.
func closeGates(entries []probeScriptEntry) {
	for _, e := range entries {
		if e.gate != nil {
			select {
			case <-e.gate:
			default:
				close(e.gate)
			}
		}
	}
}

// A version probe retry issued before the executor rebuild completes after
// it: the answer belongs to the program the rebuild replaced, so it must be
// dropped — never overwriting the probe the rebuilt executor ran for the
// new program.
func TestStateRefreshFixRebuildDropsInflightProbe(t *testing.T) {
	requireHostGitVersion(t, 2, 25)
	repo := newGitRepo(t, "srf-proberace")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	// Probe 0 (the initial load) fails, probe 1 (the retry) is held at its
	// gate and answers git 2.24.1 — the program about to be replaced — and
	// probe 2 (the reload after the rebuild) answers git 2.38.0, the new
	// program.
	entries := []probeScriptEntry{
		{err: errors.New("git --version: broken installation")},
		{gate: make(chan struct{}), out: "git version 2.24.1"},
		{out: "git version 2.38.0"},
	}
	probes := newProbeScriptExecutor(entries)

	h := newTestApp(t, repo.StoreRepo())
	// Registered after newTestApp so it runs before the harness's worker
	// drain: a test bailing out midway releases the parked probe first,
	// instead of the drain waiting on a probe no step reaches.
	t.Cleanup(func() { closeGates(entries) })
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		base := meta.Executor()
		probes.mu.Lock()
		probes.Executor = base
		probes.mu.Unlock()
		return git.New(probes)
	}
	openRepoViaSwitcher(t, h, "srf-proberace")
	if err := h.app.session.GitCapabilitiesErr(); err == nil {
		t.Fatal("fixture: the scripted probe failure did not land")
	}

	// Start the retry behind the queue gate, then let it run until its probe
	// is parked: the probe is in flight for everything that follows.
	h.queue.PauseWorkers()
	if err := h.ui.Click("Retry Git Version Check"); err != nil {
		t.Fatalf("click Retry: %v", err)
	}
	retryWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(retryWorker)
	probes.awaitProbe(t, 1)

	// The settings save rebuilds the executor while the retry's probe is
	// still parked. The reload it starts stays behind the queue gate.
	h.app.session.RebuildExecutor()
	reloadWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	// The reload completes first: the rebuilt executor's probe answers the
	// new program, and its completion applies before the stale probe moves.
	h.queue.ReleaseWorker(reloadWorker)
	h.queue.RunNext(t)
	caps, ok := h.app.session.GitCapabilities()
	if !ok {
		t.Fatal("capabilities unverified after the rebuild's reload completed")
	}
	if got := fmt.Sprintf("%d.%d.%d", caps.Version.Major, caps.Version.Minor, caps.Version.Patch); got != "2.38.0" {
		t.Fatalf("version after the reload = %q, want the new program's 2.38.0", got)
	}

	// Now the parked retry probe answers with the old program's version.
	// Whatever it read belongs to the replaced executor and must not apply.
	close(entries[1].gate)
	h.drain()

	caps, ok = h.app.session.GitCapabilities()
	if !ok {
		t.Fatal("capabilities unverified after the stale probe completed")
	}
	if got := fmt.Sprintf("%d.%d.%d", caps.Version.Major, caps.Version.Minor, caps.Version.Patch); got != "2.38.0" {
		t.Fatalf("version after the stale probe completed = %q, want the new program's 2.38.0 — the probe of the replaced executor leaked", got)
	}
}

// On an SSH repository the terminal means the server's shell: a remote URL
// repointed there reaches the app at the next interval check exactly as it
// does for a local repository.
func TestStateRefreshFixRemoteURLChangeReloadsSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.RunGit(t, repo.Path, "remote", "add", "origin", "https://example.com/original/repo.git")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo)
	if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != "https://example.com/original/repo.git" {
		t.Fatalf("fixture: snapshot URL = %q, want %q", got, "https://example.com/original/repo.git")
	}

	srv.RunGit(t, repo.Path, "remote", "set-url", "origin", "https://example.com/moved/repo.git")

	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the SSH tick past the interval")

	if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != "https://example.com/moved/repo.git" {
		t.Fatalf("remote URL after the SSH refresh = %q, want the new %q — the refresh never noticed the change", got, "https://example.com/moved/repo.git")
	}
}

// A bisect ended on the server of an SSH repository must reach the app at
// the next interval check exactly as it does for a local repository.
func TestStateRefreshFixBisectResetReloadsSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "a.txt", []byte("two\n"))
	srv.RunGit(t, repo.Path, "add", "--", "a.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "second commit")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo)

	// The bisect starts on the server and stops before moving HEAD.
	srv.RunGit(t, repo.Path, "bisect", "start")
	srv.RunGit(t, repo.Path, "bisect", "bad")
	if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD"); got != h.app.session.Snapshot().Status.Head {
		t.Fatal("fixture: the bisect moved HEAD — the proof needs it unmoved")
	}
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("fixture: the refresh did not pick up the bisect; state = %q", got)
	}

	srv.RunGit(t, repo.Path, "bisect", "reset")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the SSH tick after bisect reset")

	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the SSH refresh = %q, want the bisect gone — the refresh never noticed git bisect reset", got)
	}
}
