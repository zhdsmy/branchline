package app

// UI tests of the Git LFS dialog's files section: the Show Files button
// running ls-files and locks of the checked-out revision, the listing with
// both presence states and lock owners, the cap of two hundred rows, the
// empty and unborn states, the locks failure degrading to a note while the
// files still list, and the cancellation of the read on close and on a
// repository switch. The lock, unlock and force-unlock flow of the rows has
// its own tests further down. Every test runs the shell stand-in of
// lfs_ui_test.go under the PATH it controls.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// lfsFilesStateWrite writes content into the stand-in's state directory as
// name, changing what ls-files, locks or a lock answers on its next
// invocation.
func lfsFilesStateWrite(t *testing.T, name, content string) {
	t.Helper()
	state := os.Getenv("LFS_FAKE_STATE")
	if state == "" {
		t.Fatal("LFS_FAKE_STATE is not set: installLFSEnvironment did not run")
	}
	if err := os.WriteFile(filepath.Join(state, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lfsFileListing is the three-file listing most of the files-section tests
// work against: one downloaded file, one pointer-only file, and the
// downloaded one locked by Ada.
func lfsFileListing(t *testing.T) {
	t.Helper()
	lfsFilesStateWrite(t, "ls-files.txt", "aaaa1111 * assets/downloaded.bin\nbbbb2222 - assets/pointer.bin\ncccc3333 * assets/plain.bin\n")
	lfsFilesStateWrite(t, "locks.json", `[{"path":"assets/downloaded.bin","owner":{"name":"Ada"},"id":"42"}]`)
}

// lfsInvocationCount counts how many invocations of the stand-in start with
// the subcommand, for example "ls-files" or "locks".
func lfsInvocationCount(t *testing.T, log, subcommand string) int {
	t.Helper()
	n := 0
	for _, args := range lfsInvocations(t, log) {
		if len(args) > 0 && args[0] == subcommand {
			n++
		}
	}
	return n
}

// clickLFSShowFiles clicks the Show Files button of the initialized dialog.
func clickLFSShowFiles(t *testing.T, h *testHarness) {
	t.Helper()
	clickLFSButton(t, h, "Show Git LFS Files")
}

// lfsFilesHarness opens an initialized repository with the dialog up and
// the files listing of lfsFileListing installed, before Show Files is
// clicked.
func lfsFilesHarness(t *testing.T, name string) (*testHarness, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, log := openLFSHarness(t, repo, true)
	lfsFileListing(t)
	return h, log
}

// Show Files runs exactly one ls-files -l — of the checkout, never --all —
// and exactly one locks --json, the files first; before the click neither
// runs at all. The listing shows both presence states and the lock's owner
// in the rows' accessibility labels.
func TestLFSFilesShowRunsLsFilesAndLocks(t *testing.T) {
	h, log := lfsFilesHarness(t, "lfs-files-show")

	// Nothing of the files section ran before the click.
	for _, sub := range []string{"ls-files", "locks"} {
		if n := lfsInvocationCount(t, log, sub); n != 0 {
			t.Fatalf("%s ran %d times before Show Files was clicked", sub, n)
		}
	}

	clickLFSShowFiles(t, h)
	h.drain()

	if n := lfsInvocationCount(t, log, "ls-files"); n != 1 {
		t.Fatalf("ls-files ran %d times after one click, want 1", n)
	}
	lsfiles := -1
	locksAt := -1
	for i, args := range lfsInvocations(t, log) {
		if len(args) == 0 {
			continue
		}
		switch args[0] {
		case "ls-files":
			lsfiles = i
			if !equalArgs(args, []string{"ls-files", "-l"}) {
				t.Fatalf("the ls-files invocation = %v, want exactly [ls-files -l] without --all", args)
			}
		case "locks":
			locksAt = i
			if !equalArgs(args, []string{"locks", "--json"}) {
				t.Fatalf("the locks invocation = %v, want exactly [locks --json]", args)
			}
		}
	}
	if n := lfsInvocationCount(t, log, "locks"); n != 1 {
		t.Fatalf("locks ran %d times after one click, want 1", n)
	}
	if lsfiles < 0 || locksAt < 0 || lsfiles > locksAt {
		t.Fatalf("ls-files (%d) did not run before locks (%d)", lsfiles, locksAt)
	}

	for _, want := range []string{
		"assets/downloaded.bin, Downloaded, Locked by Ada",
		"assets/pointer.bin, Pointer only",
		"assets/plain.bin, Downloaded",
	} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Errorf("row %q is missing; texts=%q", want, h.ui.Texts())
		}
	}
	// The Show Files button is gone once the listing shows.
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Show Git LFS Files"); ok {
		t.Error("the Show Files button survives the listing")
	}
	if h.ui.HasText("Listing files…") {
		t.Error("the listing indicator survived the finished read")
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// More than two hundred tracked files cap the listing at two hundred rows
// with the count of the rest, and the locks line does not appear for a
// working lock server.
func TestLFSFilesCapsAtTwoHundred(t *testing.T) {
	repo := newGitRepo(t, "lfs-files-cap")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, _ := openLFSHarness(t, repo, true)

	var listing strings.Builder
	for i := 0; i < 230; i++ {
		fmt.Fprintf(&listing, "%040d * f%03d.bin\n", i+1, i)
	}
	lfsFilesStateWrite(t, "ls-files.txt", listing.String())

	clickLFSShowFiles(t, h)
	h.drain()

	if countAccessNamed(h.ui, "f199.bin, Downloaded") == 0 {
		t.Error("the two-hundredth file is missing from the capped listing")
	}
	if countAccessNamed(h.ui, "f200.bin, Downloaded") > 0 {
		t.Error("the two-hundred-first file shows in the capped listing")
	}
	if !h.ui.HasText("and 30 more") {
		t.Errorf("the overflow count is missing; texts=%q", h.ui.Texts())
	}
	for _, txt := range h.ui.Texts() {
		if strings.HasPrefix(txt, "Locks are unavailable:") {
			t.Errorf("the locks note shows for a working lock server: %q", txt)
		}
	}
}

// A checkout without LFS files reads as such, and a repository without any
// commit runs neither ls-files nor locks — the listing answers the unborn
// notice without asking git-lfs.
func TestLFSFilesEmptyAndUnborn(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		repo := newGitRepo(t, "lfs-files-empty")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
		h, log := openLFSHarness(t, repo, true)

		clickLFSShowFiles(t, h)
		h.drain()
		if !h.ui.HasText("No Git LFS files in this checkout.") {
			t.Errorf("the empty listing notice is missing; texts=%q", h.ui.Texts())
		}
		if n := lfsInvocationCount(t, log, "ls-files"); n != 1 {
			t.Errorf("ls-files ran %d times, want 1 for an initialized repository with commits", n)
		}
	})

	t.Run("unborn", func(t *testing.T) {
		repo := newGitRepo(t, "lfs-files-unborn")
		repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
		h, log := openLFSHarness(t, repo, true)

		clickLFSShowFiles(t, h)
		h.drain()
		if !h.ui.HasText("No commits yet.") {
			t.Errorf("the unborn notice is missing; texts=%q", h.ui.Texts())
		}
		for _, sub := range []string{"ls-files", "locks"} {
			if n := lfsInvocationCount(t, log, sub); n != 0 {
				t.Errorf("%s ran %d times for a repository without commits, want 0", sub, n)
			}
		}
	})
}

// When the lock server refuses, the files list all the same — without any
// owner — and one muted line under the list carries the first line of the
// failure. The rows still offer their Lock buttons: the user may want to
// try.
func TestLFSFilesLocksUnavailable(t *testing.T) {
	h, _ := lfsFilesHarness(t, "lfs-files-no-locks")
	lfsFilesStateWrite(t, "locks.fail", "x")

	clickLFSShowFiles(t, h)
	h.drain()

	want := "Locks are unavailable: git lfs: locks unsupported in the fixture"
	if !h.ui.HasText(want) {
		t.Errorf("the locks note %q is missing; texts=%q", want, h.ui.Texts())
	}
	for _, row := range []string{"assets/downloaded.bin, Downloaded", "assets/pointer.bin, Pointer only"} {
		if countAccessNamed(h.ui, row) == 0 {
			t.Errorf("row %q is missing with the locks down; texts=%q", row, h.ui.Texts())
		}
	}
	if countAccessNamed(h.ui, "assets/downloaded.bin, Downloaded, Locked by Ada") > 0 {
		t.Error("an owner shows on a row although the locks never answered")
	}
	btn := lfsButton(t, h, "Lock assets/plain.bin")
	if btn.Disabled {
		t.Error("the Lock button is disabled although locks are merely unreadable")
	}
}

// lfsStaleFilesExecutor holds the first ls-files command it sees until
// released or canceled: it captures the command's real output first, then
// waits, answering with the captured output even when the read's context is
// canceled — the shape of a read whose git did not stop, so the discard of
// late completions is what protects the dialog's state.
type lfsStaleFilesExecutor struct {
	real        git.Executor
	out         []byte
	entered     chan struct{}
	canceled    chan struct{}
	release     chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once
	mu          sync.Mutex
	held        int
}

func (e *lfsStaleFilesExecutor) releaseFirst() {
	e.releaseOnce.Do(func() { close(e.release) })
}

func (e *lfsStaleFilesExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	lsfiles := false
	for _, a := range args {
		if a == "ls-files" {
			lsfiles = true
		}
	}
	if !lsfiles {
		return e.real.Run(ctx, stdin, args...)
	}
	e.mu.Lock()
	e.held++
	first := e.held == 1
	e.mu.Unlock()
	if !first {
		return e.real.Run(ctx, stdin, args...)
	}
	out, err := e.real.Run(ctx, stdin, args...)
	e.enterOnce.Do(func() {
		e.out = out
		close(e.entered)
	})
	select {
	case <-ctx.Done():
		select {
		case e.canceled <- struct{}{}:
		default:
		}
	case <-e.release:
		return e.out, err
	}
	<-e.release
	return e.out, err
}

func (e *lfsStaleFilesExecutor) Describe() string { return e.real.Describe() }

// installLFSStaleFilesExecutor wraps the open repository's executor so the
// first ls-files of the files read holds in flight.
func installLFSStaleFilesExecutor(t *testing.T, h *testHarness) *lfsStaleFilesExecutor {
	t.Helper()
	repoGit := h.app.session.Repo()
	stale := &lfsStaleFilesExecutor{
		real:     repoGit.Exec,
		entered:  make(chan struct{}),
		canceled: make(chan struct{}, 1),
		release:  make(chan struct{}),
	}
	repoGit.Exec = stale
	t.Cleanup(func() {
		stale.releaseFirst()
		if repoGit.Exec == stale {
			repoGit.Exec = stale.real
		}
	})
	return stale
}

// Closing the dialog while the files read is in flight cancels it, and the
// stale completion of the superseded read arriving after the dialog has
// reopened and loaded fresh rows never overwrites the reopened dialog.
func TestLFSFilesCloseCancelsRead(t *testing.T) {
	h, _ := lfsFilesHarness(t, "lfs-files-cancel")
	stale := installLFSStaleFilesExecutor(t, h)

	clickLFSShowFiles(t, h)
	h.ui.Frame()
	if !h.ui.HasText("Listing files…") {
		t.Fatalf("the listing indicator is missing; texts=%q", h.ui.Texts())
	}
	select {
	case <-stale.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the files read never reached ls-files")
	}

	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
	select {
	case <-stale.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("closing the dialog never canceled the files read in flight")
	}
	if lfsStateOf(h).open {
		t.Fatal("the dialog reopened itself after the close")
	}

	// Reopen while the canceled first worker is still held in flight, load
	// a fresh listing, and then release the stale worker to prove its late
	// completion does not overwrite the reopened dialog.
	repoGit := h.app.session.Repo()
	if repoGit.Exec == stale {
		repoGit.Exec = stale.real
	}
	openLFSThroughMenu(t, h)
	for lfsStateOf(h).reading {
		h.queue.RunNext(t)
	}
	h.ui.Frame()
	lfsFilesStateWrite(t, "ls-files.txt", "dddd4444 * assets/fresh.bin\n")
	lfsFilesStateWrite(t, "locks.json", "[]")
	clickLFSShowFiles(t, h)
	for lfsStateOf(h).filesReading {
		h.queue.RunNext(t)
	}
	h.ui.Frame()
	if countAccessNamed(h.ui, "assets/fresh.bin, Downloaded") == 0 {
		t.Errorf("the fresh listing is missing after reopening; texts=%q", h.ui.Texts())
	}

	stale.releaseFirst()
	h.drain()
	if countAccessNamed(h.ui, "assets/fresh.bin, Downloaded") == 0 {
		t.Errorf("the late stale completion replaced the fresh listing; texts=%q", h.ui.Texts())
	}
	if countAccessNamed(h.ui, "assets/downloaded.bin, Downloaded, Locked by Ada") > 0 {
		t.Error("the stale listing of the closed dialog landed in the reopened one")
	}
}

// Lock runs git lfs lock -- <path> exactly — never with --force — finishes
// with the Locked toast, and re-reads the listing; the read is the
// superseding kind, so consecutive operations never strand the rows.
func TestLFSFilesLockRunsAndReReads(t *testing.T) {
	h, log := lfsFilesHarness(t, "lfs-files-lock")

	clickLFSShowFiles(t, h)
	h.drain()
	base := lfsLogCount(t, log)

	clickLFSButton(t, h, "Lock assets/plain.bin")
	h.drain()

	lockSeen := false
	for _, args := range lfsInvocations(t, log)[base:] {
		if len(args) > 0 && args[0] == "lock" {
			lockSeen = true
			if !equalArgs(args, []string{"lock", "--", "assets/plain.bin"}) {
				t.Fatalf("the lock invocation = %v, want exactly [lock -- assets/plain.bin]", args)
			}
			for _, a := range args {
				if a == "--force" {
					t.Fatalf("a plain lock ran with --force: %v", args)
				}
			}
		}
	}
	if !lockSeen {
		t.Fatalf("no lock invocation recorded: %v", lfsInvocations(t, log)[base:])
	}
	if !h.ui.HasText("Locked assets/plain.bin") {
		t.Errorf("the locked toast is missing; texts=%q", h.ui.Texts())
	}
	if n := lfsInvocationCount(t, log, "ls-files"); n != 2 {
		t.Errorf("ls-files ran %d times, want 2: the click and the re-read after the lock", n)
	}
}

// Unlock runs git lfs unlock -- <path> exactly — never with --force —
// finishes with the Unlocked toast, and re-reads the listing.
func TestLFSFilesUnlockRunsAndReReads(t *testing.T) {
	h, log := lfsFilesHarness(t, "lfs-files-unlock")

	clickLFSShowFiles(t, h)
	h.drain()

	clickLFSButton(t, h, "Unlock assets/downloaded.bin")
	h.drain()

	unlockSeen := false
	for _, args := range lfsInvocations(t, log) {
		if len(args) > 0 && args[0] == "unlock" {
			unlockSeen = true
			if !equalArgs(args, []string{"unlock", "--", "assets/downloaded.bin"}) {
				t.Fatalf("the unlock invocation = %v, want exactly [unlock -- assets/downloaded.bin]", args)
			}
			for _, a := range args {
				if a == "--force" {
					t.Fatalf("a plain unlock ran with --force: %v", args)
				}
			}
		}
	}
	if !unlockSeen {
		t.Fatal("no unlock invocation recorded")
	}
	if !h.ui.HasText("Unlocked assets/downloaded.bin") {
		t.Errorf("the unlocked toast is missing; texts=%q", h.ui.Texts())
	}
	if n := lfsInvocationCount(t, log, "ls-files"); n != 2 {
		t.Errorf("ls-files ran %d times, want 2: the click and the re-read after the unlock", n)
	}
}

// While a write is in flight every row's Lock and Unlock button is
// disabled.
func TestLFSFilesButtonsDisabledWhileBusy(t *testing.T) {
	h, _ := lfsFilesHarness(t, "lfs-files-busy")

	clickLFSShowFiles(t, h)
	h.drain()

	h.queue.PauseWorkers()
	started := h.app.session.do("Test write", func(*git.Repo) error { return nil })
	if !started {
		t.Fatal("could not start the write")
	}
	w := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("the session is not busy")
	}
	for _, label := range []string{"Lock assets/pointer.bin", "Unlock assets/downloaded.bin"} {
		if btn := lfsButton(t, h, label); !btn.Disabled {
			t.Errorf("%q is enabled while a write is busy", label)
		}
	}
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()
	for _, label := range []string{"Lock assets/pointer.bin", "Unlock assets/downloaded.bin"} {
		if btn := lfsButton(t, h, label); btn.Disabled {
			t.Errorf("%q is still disabled after the write finished", label)
		}
	}
}

// A finished pull re-reads the files listing — its objects can turn
// pointer-only rows into downloaded ones — but only once the listing was
// asked for: before the first Show Files a pull reads nothing.
func TestLFSFilesPullReReadsFiles(t *testing.T) {
	repo := newGitRepo(t, "lfs-files-pull")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	repo.AddBareRemote("origin")
	h, log := openLFSHarness(t, repo, true)
	lfsFileListing(t)

	// Before Show Files a pull does not read the listing.
	clickLFSButton(t, h, "Pull Git LFS Objects")
	h.drain()
	for _, sub := range []string{"ls-files", "locks"} {
		if n := lfsInvocationCount(t, log, sub); n != 0 {
			t.Fatalf("%s ran %d times although the listing was never shown", sub, n)
		}
	}

	clickLFSShowFiles(t, h)
	h.drain()
	clickLFSButton(t, h, "Pull Git LFS Objects")
	h.drain()
	if !h.ui.HasText("Git LFS pull finished") {
		t.Fatalf("the pull toast is missing; texts=%q", h.ui.Texts())
	}
	if n := lfsInvocationCount(t, log, "ls-files"); n != 2 {
		t.Errorf("ls-files ran %d times, want 2: the click and the re-read after the pull", n)
	}
	if n := lfsInvocationCount(t, log, "locks"); n != 2 {
		t.Errorf("locks ran %d times, want 2: the click and the re-read after the pull", n)
	}
}

// A loopback SSH repository reads its files and locks on the server: the
// stand-in in the server's PATH answers ls-files and locks there, the rows
// show with the owner, and locking a file runs git lfs lock on the server —
// the stand-in's server-side log is the proof.
func TestLFSFilesLoopbackSSH(t *testing.T) {
	serverBin := t.TempDir()
	log := filepath.Join(t.TempDir(), "lfs-server-invocations.log")
	stateDir := t.TempDir()
	serverGlobal := filepath.Join(t.TempDir(), "server-gitconfig")
	if err := os.WriteFile(filepath.Join(serverBin, "git-lfs"), []byte(fakeGitLFSAppScript), 0o755); err != nil {
		t.Fatal(err)
	}
	writeServerState := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeServerState("ls-files.txt", "aaaa1111 * assets/downloaded.bin\nbbbb2222 - assets/pointer.bin\n")
	writeServerState("locks.json", `[{"path":"assets/downloaded.bin","owner":{"name":"Ada"},"id":"42"}]`)

	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("PATH", serverBin+":/usr/bin:/bin"),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
		sshtest.WithServerEnv("GIT_CONFIG_GLOBAL", serverGlobal),
		sshtest.WithServerEnv("LFS_FAKE_LOG", log),
		sshtest.WithServerEnv("LFS_FAKE_STATE", stateDir),
	)
	remoteDir := srv.InitRepo(t, "repo")
	srv.RunGit(t, remoteDir, "config", "filter.lfs.clean", "git-lfs clean -- %f")
	repo, err := store.ParseAddress(srv.Address(remoteDir))
	if err != nil {
		t.Fatalf("parse loopback address: %v", err)
	}
	repo.Name = store.DefaultName(repo.Path)
	repo.Identity = srv.Identity
	if binDir := srv.BinDir(); binDir != "" {
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	openLFSThroughMenu(t, h)
	h.drain()

	clickLFSShowFiles(t, h)
	h.drain()

	for _, want := range []string{
		"assets/downloaded.bin, Downloaded, Locked by Ada",
		"assets/pointer.bin, Pointer only",
	} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Errorf("row %q is missing on the server listing; texts=%q", want, h.ui.Texts())
		}
	}
	serverCount := 0
	for _, args := range lfsInvocations(t, log) {
		if len(args) > 0 && args[0] == "ls-files" {
			serverCount++
			if !equalArgs(args, []string{"ls-files", "-l"}) {
				t.Fatalf("the server's ls-files invocation = %v, want [ls-files -l]", args)
			}
		}
	}
	if serverCount != 1 {
		t.Fatalf("the server ran ls-files %d times, want 1", serverCount)
	}

	clickLFSButton(t, h, "Lock assets/pointer.bin")
	h.drain()
	lockSeen := false
	for _, args := range lfsInvocations(t, log) {
		if len(args) > 0 && args[0] == "lock" {
			lockSeen = true
			if !equalArgs(args, []string{"lock", "--", "assets/pointer.bin"}) {
				t.Fatalf("the server's lock invocation = %v, want [lock -- assets/pointer.bin]", args)
			}
		}
	}
	if !lockSeen {
		t.Fatalf("no lock invocation on the server's log: %v", lfsInvocations(t, log))
	}
	if !h.ui.HasText("Locked assets/pointer.bin") {
		t.Errorf("the locked toast is missing; texts=%q", h.ui.Texts())
	}
}

// A plain unlock the server refuses arms only that row's Force Unlock
// button instead of re-reading: the failure shows as the ordinary write
// error, nothing of the listing reloads, another locked row keeps its plain
// Unlock, and both a re-read (from Pull) and closing/reopening the dialog
// revert the row to its plain Unlock.
func TestLFSFilesUnlockFailureArmsForceUnlock(t *testing.T) {
	h, log := lfsFilesHarness(t, "lfs-files-arm-force")
	lfsFilesStateWrite(t, "ls-files.txt", "aaaa1111 * assets/downloaded.bin\nbbbb2222 * assets/other-locked.bin\ncccc3333 * assets/plain.bin\n")
	lfsFilesStateWrite(t, "locks.json", `[{"path":"assets/downloaded.bin","owner":{"name":"Ada"},"id":"42"},{"path":"assets/other-locked.bin","owner":{"name":"Bea"},"id":"43"}]`)
	lfsFilesStateWrite(t, "lock.fail", "x")

	clickLFSShowFiles(t, h)
	h.drain()

	clickLFSButton(t, h, "Unlock assets/downloaded.bin")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Error("the refused unlock left no write error")
	}
	if n := lfsInvocationCount(t, log, "ls-files"); n != 1 {
		t.Errorf("ls-files ran %d times, want 1: a failed unlock re-reads nothing", n)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Force Unlock assets/downloaded.bin"); !ok {
		t.Fatalf("the Force Unlock button is missing after the refusal; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Unlock assets/downloaded.bin"); ok {
		t.Error("the plain Unlock button survives its refusal")
	}
	// Only the failed row arms: the other locked row keeps its plain Unlock
	// and the unlocked row keeps its Lock.
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Unlock assets/other-locked.bin"); !ok {
		t.Error("the other locked row lost its plain Unlock button after an unrelated refusal")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Force Unlock assets/other-locked.bin"); ok {
		t.Error("an unrelated locked row was armed for Force Unlock")
	}
	if btn := lfsButton(t, h, "Lock assets/plain.bin"); btn.Disabled {
		t.Error("an unrelated row's Lock button changed after the refusal")
	}

	// A finished pull re-reads the listing, and the re-read reverts the
	// armed row to its plain Unlock.
	clickLFSButton(t, h, "Pull Git LFS Objects")
	h.drain()
	if n := lfsInvocationCount(t, log, "ls-files"); n != 2 {
		t.Fatalf("ls-files ran %d times, want 2 after the pull's re-read", n)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Unlock assets/downloaded.bin"); !ok {
		t.Error("the re-read did not restore the plain Unlock button")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Force Unlock assets/downloaded.bin"); ok {
		t.Error("the Force Unlock button survives the re-read")
	}

	// Re-arm and close the dialog: reopening also reverts to plain Unlock.
	clickLFSButton(t, h, "Unlock assets/downloaded.bin")
	h.drain()
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Force Unlock assets/downloaded.bin"); !ok {
		t.Fatal("re-arming Force Unlock failed")
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
	openLFSThroughMenu(t, h)
	h.drain()
	clickLFSShowFiles(t, h)
	h.drain()
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Unlock assets/downloaded.bin"); !ok {
		t.Error("closing and reopening the dialog did not restore the plain Unlock button")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Force Unlock assets/downloaded.bin"); ok {
		t.Error("the Force Unlock button survived closing and reopening the dialog")
	}
}

// clickLFSForceUnlock clicks the armed row's Force Unlock button, requiring
// the confirmation open with its warning.
func clickLFSForceUnlock(t *testing.T, h *testHarness, label string) {
	t.Helper()
	clickLFSButton(t, h, label)
	if lfsStateOf(h).forceConfirm == nil {
		t.Fatalf("the force-unlock confirmation did not open; texts=%q", h.ui.Texts())
	}
}

// The force-unlock confirmation mirrors the prune one: the body is the
// warning alone, the destructive Confirm Force Unlock never holds focus and
// paints the danger fill, focus sits on Cancel, Enter, Space and Escape
// cancel back into the dialog without running — a second Escape closing
// it — and only clicking Confirm Force Unlock runs git lfs unlock --force.
func TestLFSFilesForceUnlockConfirmation(t *testing.T) {
	h, log := lfsFilesHarness(t, "lfs-files-force")
	lfsFilesStateWrite(t, "lock.fail", "x")

	clickLFSShowFiles(t, h)
	h.drain()
	clickLFSButton(t, h, "Unlock assets/downloaded.bin")
	h.drain()

	warning := "Force unlocking removes Ada's lock on assets/downloaded.bin. If they are still editing the file, their changes may conflict with yours."
	clickLFSForceUnlock(t, h, "Force Unlock assets/downloaded.bin")
	if !h.ui.HasText(warning) {
		t.Errorf("the force-unlock warning is missing; texts=%q", h.ui.Texts())
	}
	// While confirming, the body shows only the warning: the sections and
	// the rows are gone.
	for _, hidden := range []string{"Tracked Patterns", "Objects", "Files"} {
		if h.ui.HasText(hidden) {
			t.Errorf("%q still shows during the force-unlock confirmation; texts=%q", hidden, h.ui.Texts())
		}
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Unlock assets/downloaded.bin"); ok {
		t.Error("a row button survives the confirmation swap")
	}
	base := lfsLogCount(t, log)
	assertDestructiveFill(t, h.ui, "Confirm Force Unlock")
	if btn := lfsButton(t, h, "Confirm Force Unlock"); btn.Focused {
		t.Fatal("the destructive Confirm Force Unlock button holds focus at open")
	}
	requireCancelFocused(t, h)

	// Enter is the focused Cancel: back to the dialog, nothing ran.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if lfsStateOf(h).forceConfirm != nil {
		t.Fatal("Enter did not cancel the force-unlock confirmation")
	}
	if !lfsStateOf(h).open {
		t.Fatal("canceling the confirmation closed the whole dialog")
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("Enter ran %d invocation(s)", got-base)
	}
	if h.ui.HasText(warning) {
		t.Error("the warning survived canceling the confirmation")
	}

	// Space cancels the same way; the row is still armed.
	clickLFSForceUnlock(t, h, "Force Unlock assets/downloaded.bin")
	requireCancelFocused(t, h)
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	if lfsStateOf(h).forceConfirm != nil {
		t.Fatal("Space did not cancel the force-unlock confirmation")
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("Space ran %d invocation(s)", got-base)
	}

	// Escape cancels the confirmation alone; a second Escape closes the
	// dialog.
	clickLFSForceUnlock(t, h, "Force Unlock assets/downloaded.bin")
	requireCancelFocused(t, h)
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if lfsStateOf(h).forceConfirm != nil {
		t.Fatal("Escape did not cancel the force-unlock confirmation")
	}
	if !lfsStateOf(h).open {
		t.Fatal("Escape closed the whole dialog instead of returning to it")
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("Escape ran %d invocation(s)", got-base)
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })

	// Reopen and re-arm: closing the dialog discarded everything.
	openLFSThroughMenu(t, h)
	h.drain()
	clickLFSShowFiles(t, h)
	h.drain()
	clickLFSButton(t, h, "Unlock assets/downloaded.bin")
	h.drain()

	// The destructive confirm runs git lfs unlock --force -- <path>.
	clickLFSForceUnlock(t, h, "Force Unlock assets/downloaded.bin")
	assertDestructiveFill(t, h.ui, "Confirm Force Unlock")
	requireCancelFocused(t, h)
	readsBefore := lfsInvocationCount(t, log, "ls-files")
	clickLFSButton(t, h, "Confirm Force Unlock")
	h.drain()

	forceSeen := false
	for _, args := range lfsInvocations(t, log) {
		if len(args) > 0 && args[0] == "unlock" {
			if equalArgs(args, []string{"unlock", "--force", "--", "assets/downloaded.bin"}) {
				forceSeen = true
			}
		}
	}
	if !forceSeen {
		t.Fatalf("no [unlock --force -- assets/downloaded.bin] invocation recorded: %v", lfsInvocations(t, log))
	}
	if lfsStateOf(h).forceConfirm != nil {
		t.Error("the confirmation survived the confirmed force unlock")
	}
	if !h.ui.HasText("Unlocked assets/downloaded.bin") {
		t.Errorf("the unlocked toast is missing; texts=%q", h.ui.Texts())
	}
	if n := lfsInvocationCount(t, log, "ls-files"); n != readsBefore+1 {
		t.Errorf("ls-files ran %d times, want %d: exactly one re-read after the force unlock", n, readsBefore+1)
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// A lock the server reports without an owner still locks the file: the row
// says Locked without a name, the plain unlock offers and arms the same
// way, and the confirmation's warning speaks of the lock instead of an
// owner.
func TestLFSFilesForceUnlockUnknownOwner(t *testing.T) {
	repo := newGitRepo(t, "lfs-files-force-ownerless")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, _ := openLFSHarness(t, repo, true)
	lfsFilesStateWrite(t, "ls-files.txt", "aaaa1111 * assets/downloaded.bin\n")
	lfsFilesStateWrite(t, "locks.json", `[{"path":"assets/downloaded.bin","owner":{"name":""},"id":"42"}]`)
	lfsFilesStateWrite(t, "lock.fail", "x")

	clickLFSShowFiles(t, h)
	h.drain()
	if countAccessNamed(h.ui, "assets/downloaded.bin, Downloaded, Locked") == 0 {
		t.Fatalf("the ownerless locked row is missing; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Unlock assets/downloaded.bin"); !ok {
		t.Fatal("an ownerless lock offers no Unlock button")
	}
	clickLFSButton(t, h, "Unlock assets/downloaded.bin")
	h.drain()
	clickLFSForceUnlock(t, h, "Force Unlock assets/downloaded.bin")
	warning := "Force unlocking removes the lock on assets/downloaded.bin. If they are still editing the file, their changes may conflict with yours."
	if !h.ui.HasText(warning) {
		t.Errorf("the ownerless warning is missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("removes 's lock") {
		t.Error("an empty owner name leaked into the warning")
	}
}

// Switching repositories while the files read is in flight cancels it,
// closes the dialog, and drops the late completion.
func TestLFSFilesRepoSwitchCancelsRead(t *testing.T) {
	repoB := newGitRepo(t, "lfs-files-switch-b")
	repoB.CommitFile("b.txt", "b\n", "repo b initial")
	h, _ := lfsFilesHarness(t, "lfs-files-switch-a")
	stale := installLFSStaleFilesExecutor(t, h)

	clickLFSShowFiles(t, h)
	select {
	case <-stale.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the files read never reached ls-files")
	}

	h.openRepo(repoB.StoreRepo())
	select {
	case <-stale.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("switching repositories did not cancel the files read in flight")
	}
	for h.app.session.Loading() {
		h.queue.RunNext(t)
	}
	h.ui.Frame()
	if lfsStateOf(h).open {
		t.Fatal("the dialog remained open after switching repositories")
	}
	// Release the canceled repo A worker after repo B is loaded: its late
	// completion must not land in repo B's dialog state.
	stale.releaseFirst()
	h.drain()
	if lfsStateOf(h).open {
		t.Fatal("the dialog reopened itself when the stale read finished")
	}
	if len(lfsStateOf(h).files) != 0 {
		t.Error("the late completion of the old repository landed in the new one's state")
	}
}

// When git lfs ls-files fails, the files section displays the error instead
// of an empty listing and does not run git lfs locks.
func TestLFSFilesReadFailure(t *testing.T) {
	h, log := lfsFilesHarness(t, "lfs-files-read-err")
	lfsFilesStateWrite(t, "ls-files.fail", "x")

	clickLFSShowFiles(t, h)
	h.drain()

	if !h.ui.HasText("git lfs: ls-files unsupported in the fixture") {
		t.Errorf("the ls-files failure is missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("No Git LFS files in this checkout.") {
		t.Error("a failed ls-files rendered the empty-checkout notice")
	}
	if n := lfsInvocationCount(t, log, "locks"); n != 0 {
		t.Errorf("locks ran %d times after ls-files failed, want 0", n)
	}
}
