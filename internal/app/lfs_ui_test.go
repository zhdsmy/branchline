package app

// UI tests of the Git LFS dialog: the menu item, the three states of the
// status read, the setup, the tracked patterns with their preview, the
// fetch, pull and prune of the objects section, cancellation on close and
// on a repository switch. Every test runs a shell stand-in for git-lfs
// under a PATH the test controls, so they answer the same whether or not a
// real git-lfs is installed on the machine; nothing touches the user's real
// global configuration.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// fakeGitLFSAppScript is the git-lfs stand-in of the dialog tests: a shell
// program, since the loopback server is this same machine. It records every
// invocation's arguments NUL-separated and newline-terminated into
// $LFS_FAKE_LOG, answers version with the fixed 3.6.1 line, writes the
// filter configuration of a real install into the global configuration
// $GIT_CONFIG_GLOBAL names, and appends the tracked lines of track to the
// working tree's .gitattributes. ls-files, locks, lock and unlock read their
// answers from files of the state directory $LFS_FAKE_STATE names —
// ls-files.txt for the listing, locks.json for the locks, and the presence
// of ls-files.fail, locks.fail or lock.fail failing the command — so a test
// can change the answers mid-run by rewriting the files. A plain lock or
// unlock fails while lock.fail exists; the --force form does not.
const fakeGitLFSAppScript = `#!/bin/sh
printf '%s\0' "$@" >> "$LFS_FAKE_LOG"
printf '\n' >> "$LFS_FAKE_LOG"
state=${LFS_FAKE_STATE:-/dev/null}
case "$1" in
  version)
    printf '%s\n' 'git-lfs/3.6.1 (fixture; test fake) linux/amd64; go 1.25'
    ;;
  install)
    shift
    for a in "$@"; do
      case "$a" in
        --local) scope=--local ;;
        --worktree) scope=--worktree ;;
      esac
    done
    if [ -n "$scope" ]; then
      git config "$scope" filter.lfs.clean "git-lfs clean -- %f"
    else
      git config --global filter.lfs.clean "git-lfs clean -- %f"
    fi
    ;;
  track)
    shift
    if [ "$1" = "--" ]; then shift; fi
    for p in "$@"; do printf '%s filter=lfs diff=lfs merge=lfs -text\n' "$p" >> .gitattributes; done
    ;;
  ls-files)
    if [ -f "$state/ls-files.fail" ]; then
      printf '%s\n' "ls-files unsupported in the fixture" >&2
      exit 3
    fi
    if [ -f "$state/ls-files.txt" ]; then
      printf '%s' "$(cat "$state/ls-files.txt")"
    fi
    ;;
  locks)
    if [ -f "$state/locks.fail" ]; then
      printf '%s\n' "locks unsupported in the fixture" >&2
      exit 3
    fi
    if [ -f "$state/locks.json" ]; then
      printf '%s' "$(cat "$state/locks.json")"
    else
      printf '%s' '[]'
    fi
    ;;
  lock|unlock)
    force=no
    for a in "$@"; do
      if [ "$a" = "--force" ]; then force=yes; fi
    done
    if [ -f "$state/lock.fail" ] && [ "$force" = "no" ]; then
      printf '%s\n' "lock rejected in the fixture" >&2
      exit 3
    fi
    ;;
  fetch|pull|prune)
    ;;
  *)
    printf '%s\n' "git-lfs fixture: unexpected command $1" >&2
    exit 2
    ;;
esac
`

// lfsAppPATH is a PATH that certainly holds no git-lfs: /usr/bin and /bin
// are the system directories macOS protects, where neither Homebrew nor a
// user can install one. The test's own bin directory comes first.
func lfsAppPATH(binDir string) string {
	return binDir + string(os.PathListSeparator) + "/usr/bin" + string(os.PathListSeparator) + "/bin"
}

// installLFSEnvironment puts the dialog tests in control of everything the
// git-lfs lookup reads: the stand-in in a disposable bin directory when the
// test wants git-lfs present, a PATH of exactly that directory and the
// protected system ones, an isolated global configuration the install
// writes, and an openRepoFn that keeps the process PATH instead of adding
// the Homebrew directories. It returns the path of the stand-in's log.
func installLFSEnvironment(t *testing.T, h *testHarness, installed bool) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "lfs-invocations.log")
	if installed {
		if err := os.WriteFile(filepath.Join(bin, "git-lfs"), []byte(fakeGitLFSAppScript), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LFS_FAKE_LOG", log)
	t.Setenv("LFS_FAKE_STATE", t.TempDir())
	t.Setenv("PATH", lfsAppPATH(bin))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return git.New(meta.ExecutorWith("", git.Trace{}, string(git.PathProcess)))
	}
	return log
}

// lfsInvocations parses the stand-in's log: one record per invocation, the
// arguments without the program name.
func lfsInvocations(t *testing.T, log string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		return nil
	}
	var out [][]string
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		var args []string
		for _, a := range strings.Split(line, "\x00") {
			if a != "" {
				args = append(args, a)
			}
		}
		out = append(out, args)
	}
	return out
}

// lfsStateOf returns the app's Git LFS dialog state.
func lfsStateOf(h *testHarness) *lfsUIState {
	return lfsUI(h.app)
}

// lfsAccessHas reports whether the accessibility tree — cut at the open
// dialog, so the repository page behind it never answers — carries a node
// named exactly s. File names the preview asserts on live in the page's
// changes list as well as in the dialog, so only the tree cut apart them.
func lfsAccessHas(h *testHarness, s string) bool {
	for _, info := range h.ui.AccessAll() {
		if info.Name == s {
			return true
		}
	}
	return false
}

// openLFSThroughMenu opens the Git LFS dialog through the real menu item,
// requiring it open. The status read has not necessarily finished: the
// caller drains when it wants the result.
func openLFSThroughMenu(t *testing.T, h *testHarness) {
	t.Helper()
	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDLFS)
	h.ui.Frame()
	if !lfsStateOf(h).open {
		t.Fatalf("Git LFS… did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// openLFSHarness opens repo in a harness with the LFS environment installed
// and the dialog open through the menu, drained.
func openLFSHarness(t *testing.T, f *gitRepoFixture, installed bool) (*testHarness, string) {
	t.Helper()
	h := newTestApp(t)
	log := installLFSEnvironment(t, h, installed)
	h.openRepo(f.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	openLFSThroughMenu(t, h)
	h.drain()
	return h, log
}

// clickLFSButton clicks the dialog's button with the exact accessibility
// label, requiring it present and enabled.
func clickLFSButton(t *testing.T, h *testHarness, label string) {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no button %q; texts=%q", label, h.ui.Texts())
	}
	if btn.Disabled {
		t.Fatalf("button %q is disabled; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	h.ui.Frame()
}

// lfsButton reports the state of the button with the exact accessibility
// label.
func lfsButton(t *testing.T, h *testHarness, label string) ui.AccessInfo {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no button %q; texts=%q", label, h.ui.Texts())
	}
	return btn
}

// typeInLFSField replaces the content of the dialog's text field with text,
// as a user selecting everything and typing over it.
func typeInLFSField(t *testing.T, h *testHarness, label, text string) {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no text field labeled %q; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	h.ui.Frame()
	h.ui.Command("selectAll")
	h.ui.Type(text)
	h.ui.Frame()
}

// The Git LFS… menu item sits in the Repository menu right before
// Statistics… in the group after Custom Commands, carries no shortcut, is
// disabled without a repository and enabled with one, and its click opens
// the dialog.
func TestLFSMenuItemPositionAndEnablement(t *testing.T) {
	repo := newGitRepo(t, "lfs-menu")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	installLFSEnvironment(t, h, true)
	rig := installMenuBar(h)
	h.ui.Frame()

	if state, applied := rig.states[menuIDLFS]; !applied {
		t.Fatal("Git LFS… was never synced to the menu; the test proves nothing")
	} else if state {
		t.Error("Git LFS… is enabled without a repository")
	}
	clickMenuItem(t, rig, menuIDLFS)
	h.ui.Frame()
	if lfsStateOf(h).open {
		t.Fatal("the dialog opened without a repository")
	}

	it := menuItem(t, rig, menuIDLFS)
	if it.Label != "Git LFS…" {
		t.Errorf("item label = %q, want %q", it.Label, "Git LFS…")
	}
	if it.Accelerator != "" {
		t.Errorf("item accelerator = %q, want none", it.Accelerator)
	}

	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	if !rig.states[menuIDLFS] {
		t.Error("Git LFS… is disabled with a repository open")
	}
	clickMenuItem(t, rig, menuIDLFS)
	h.ui.Frame()
	if !lfsStateOf(h).open {
		t.Fatalf("the menu click did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// A repository without git-lfs — the PATH the test controls holds none —
// reads as not installed: the dialog says so for this Mac, tells the user
// to install git-lfs and open the dialog again, and shows nothing else.
func TestLFSNotInstalled(t *testing.T) {
	repo := newGitRepo(t, "lfs-not-installed")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	h, _ := openLFSHarness(t, repo, false)

	if h.ui.HasText("Checking Git LFS…") {
		t.Fatalf("the checking line survived the drain; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Git LFS is not installed on this Mac.") {
		t.Errorf("the not-installed line is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Install git-lfs, then open this dialog again.") {
		t.Errorf("the install advice is missing; texts=%q", h.ui.Texts())
	}
	for _, absent := range []string{"Tracked Patterns", "Objects", "Set Up Git LFS"} {
		if h.ui.HasText(absent) {
			t.Errorf("%q shows without git-lfs; texts=%q", absent, h.ui.Texts())
		}
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// An installed git-lfs in a repository without the filter configuration
// reads as not set up: the dialog shows the version, the explanation, and
// the Set Up Git LFS button.
func TestLFSInstalledNotInitialized(t *testing.T) {
	repo := newGitRepo(t, "lfs-not-initialized")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	h, _ := openLFSHarness(t, repo, true)

	if !h.ui.HasText("git-lfs/3.6.1") {
		t.Errorf("the version is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Git LFS is not set up for this repository.") {
		t.Errorf("the not-set-up line is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Adds the Git LFS filters to your global Git configuration and the Git LFS hooks to this repository.") {
		t.Errorf("the setup explanation is missing; texts=%q", h.ui.Texts())
	}
	btn := lfsButton(t, h, "Set Up Git LFS")
	if btn.Disabled {
		t.Error("Set Up Git LFS is disabled in the not-set-up state")
	}
	if h.ui.HasText("Tracked Patterns") {
		t.Error("Tracked Patterns shows before the setup")
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// An initialized repository shows its tracked patterns — or the empty
// notice — and the objects section, and the setup button is gone.
func TestLFSInitializedShowsSections(t *testing.T) {
	repo := newGitRepo(t, "lfs-initialized")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, _ := openLFSHarness(t, repo, true)

	if !h.ui.HasText("git-lfs/3.6.1") {
		t.Errorf("the version is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("No patterns are tracked yet.") {
		t.Errorf("the empty patterns notice is missing; texts=%q", h.ui.Texts())
	}
	for _, want := range []string{"Tracked Patterns", "Objects", "Default"} {
		if !h.ui.HasText(want) {
			t.Errorf("%q is missing in the initialized state; texts=%q", want, h.ui.Texts())
		}
	}
	if h.ui.HasText("Set Up Git LFS") {
		t.Error("the setup button survives in the initialized state")
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// A failed status read — here the version command dying of something other
// than git-lfs missing — shows the error, not one of the states.
func TestLFSReadFailure(t *testing.T) {
	repo := newGitRepo(t, "lfs-read-failure")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	h, _ := openLFSHarness(t, repo, true)

	repoGit := h.app.session.Repo()
	repoGit.Exec = &lfsFailExecutor{real: repoGit.Exec}
	t.Cleanup(func() {
		if fail, ok := repoGit.Exec.(*lfsFailExecutor); ok {
			repoGit.Exec = fail.real
		}
	})

	// The read of this opening already finished; open the dialog again so
	// the failing executor answers it.
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
	openLFSThroughMenu(t, h)
	h.drain()

	if h.ui.HasText("Checking Git LFS…") {
		t.Fatal("the checking line survived the failed read")
	}
	found := false
	for _, txt := range h.ui.Texts() {
		if strings.Contains(txt, "fixture version failure") {
			found = true
		}
	}
	if !found {
		t.Errorf("the read failure is not on screen; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Git LFS is not installed on this Mac.") {
		t.Error("an ordinary failure reads as not installed")
	}
}

// lfsFailExecutor fails git lfs version with an error that is not the
// not-a-git-command one.
type lfsFailExecutor struct {
	real git.Executor
}

func (e *lfsFailExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) >= 2 && args[0] == "lfs" && args[1] == "version" {
		return nil, &git.Error{Args: args, ExitCode: 2, Stderr: "fixture version failure\n"}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *lfsFailExecutor) Describe() string { return e.real.Describe() }

// Set Up Git LFS runs git lfs install — without --local, so the filters
// land in the global configuration — and the dialog re-reads into the
// initialized state without touching the user's real ~/.gitconfig.
func TestLFSSetupRunsInstallWithoutLocal(t *testing.T) {
	realHome, homeErr := os.UserHomeDir()
	realConfig := filepath.Join(realHome, ".gitconfig")
	var before []byte
	beforeExisted := false
	if homeErr == nil {
		if raw, err := os.ReadFile(realConfig); err == nil {
			before = raw
			beforeExisted = true
		}
	}

	repo := newGitRepo(t, "lfs-setup")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	h, log := openLFSHarness(t, repo, true)
	h.drain()

	if !h.ui.HasText("Git LFS is not set up for this repository.") {
		t.Fatalf("the dialog does not start in the not-set-up state; texts=%q", h.ui.Texts())
	}

	clickLFSButton(t, h, "Set Up Git LFS")
	h.drain()

	installSeen := false
	for _, args := range lfsInvocations(t, log) {
		if len(args) > 0 && args[0] == "install" {
			installSeen = true
			for _, a := range args[1:] {
				if a == "--local" {
					t.Fatalf("the install ran with --local: %v", args)
				}
			}
		}
	}
	if !installSeen {
		t.Fatalf("no install invocation recorded: %v", lfsInvocations(t, log))
	}
	if globalRaw, err := os.ReadFile(os.Getenv("GIT_CONFIG_GLOBAL")); err != nil || !strings.Contains(string(globalRaw), "filter") || !strings.Contains(string(globalRaw), "lfs") {
		t.Fatalf("isolated global config = %q, %v, want lfs filter", globalRaw, err)
	}
	if homeErr == nil {
		if beforeExisted {
			after, err := os.ReadFile(realConfig)
			if err != nil {
				t.Fatalf("real ~/.gitconfig unreadable after setup: %v", err)
			}
			if string(after) != string(before) {
				t.Fatal("real ~/.gitconfig changed during Set Up Git LFS")
			}
		} else if _, err := os.Stat(realConfig); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Set Up Git LFS created real ~/.gitconfig (stat err=%v)", err)
		}
	}
	if !lfsStateOf(h).initialized {
		t.Error("the dialog did not re-read into the initialized state")
	}
	if !h.ui.HasText("No patterns are tracked yet.") {
		t.Errorf("the initialized state is missing after the setup; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Set Up Git LFS") {
		t.Error("the setup button survives the setup")
	}
}

// lfsLogCount is how many invocations the stand-in recorded.
func lfsLogCount(t *testing.T, log string) int {
	t.Helper()
	return len(lfsInvocations(t, log))
}

// lfsLastInvocation is the most recent invocation of the stand-in.
func lfsLastInvocation(t *testing.T, log string) []string {
	t.Helper()
	calls := lfsInvocations(t, log)
	if len(calls) == 0 {
		t.Fatal("the stand-in recorded nothing")
	}
	return calls[len(calls)-1]
}

// equalArgs compares two argument lists exactly.
func equalArgs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// lfsBlockingExecutor blocks git commands carrying any of the needles until
// released or canceled. entered reports the first block beginning, so the
// test waits for the read in flight instead of racing it.
type lfsBlockingExecutor struct {
	real     git.Executor
	needles  []string
	release  chan struct{}
	canceled chan struct{}
	entered  chan struct{}
	once     sync.Once
}

func (e *lfsBlockingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	for _, needle := range e.needles {
		for _, a := range args {
			if strings.Contains(a, needle) {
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
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *lfsBlockingExecutor) Describe() string { return e.real.Describe() }

// installLFSBlockingExecutor wraps the open repository's executor so the
// status read blocks inside its first git-lfs probe.
func installLFSBlockingExecutor(t *testing.T, h *testHarness) *lfsBlockingExecutor {
	t.Helper()
	repoGit := h.app.session.Repo()
	blocking := &lfsBlockingExecutor{
		real:     repoGit.Exec,
		needles:  []string{"lfs"},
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
	return blocking
}

// Closing the dialog while the status read is in flight cancels it: the
// cancellation reaches the git command, and the late completion never
// touches the state — reopening afterwards shows nothing of the old read.
func TestLFSCloseCancelsRead(t *testing.T) {
	repo := newGitRepo(t, "lfs-cancel")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	installLFSEnvironment(t, h, true)
	h.openRepo(repo.StoreRepo())
	h.drain()
	blocking := installLFSBlockingExecutor(t, h)

	openLFSThroughMenu(t, h)
	if !h.ui.HasText("Checking Git LFS…") {
		t.Fatalf("the dialog is not reading; texts=%q", h.ui.Texts())
	}
	select {
	case <-blocking.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the read never reached a git-lfs probe")
	}

	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
	select {
	case <-blocking.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("closing the dialog never canceled the read in flight")
	}
	h.drain()
	if lfsStateOf(h).open {
		t.Fatal("the dialog reopened itself after the late completion")
	}
	if lfsStateOf(h).initialized || lfsStateOf(h).version != "" {
		t.Error("the late completion landed in the closed dialog's state")
	}
	if h.ui.HasText("git-lfs/3.6.1") {
		t.Error("the late completion is on screen after the close")
	}
}

// Switching repositories while the read is in flight cancels it, closes the
// dialog, and drops the late completion.
func TestLFSRepoSwitchCancelsRead(t *testing.T) {
	repoA := newGitRepo(t, "lfs-switch-a")
	repoA.CommitFile("a.txt", "one\n", "initial commit")
	repoB := newGitRepo(t, "lfs-switch-b")
	repoB.CommitFile("b.txt", "b\n", "repo b initial")

	h := newTestApp(t)
	installLFSEnvironment(t, h, true)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	blocking := installLFSBlockingExecutor(t, h)

	openLFSThroughMenu(t, h)
	select {
	case <-blocking.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the read never reached a git-lfs probe")
	}

	h.openRepo(repoB.StoreRepo())
	select {
	case <-blocking.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("switching repositories did not cancel the in-flight read")
	}
	h.drain()
	if lfsStateOf(h).open {
		t.Fatal("the dialog remained open after switching repositories")
	}
	if lfsStateOf(h).version != "" || lfsStateOf(h).initialized {
		t.Error("the late completion of the old repository landed in the new one's state")
	}
}

// While a write is in flight the objects buttons, the setup button and the
// track buttons are disabled.
func TestLFSButtonsDisabledWhileBusy(t *testing.T) {
	t.Run("initialized", func(t *testing.T) {
		repo := newGitRepo(t, "lfs-busy")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
		h, _ := openLFSHarness(t, repo, true)
		h.drain()

		typeInLFSField(t, h, "Pattern to Track", "*.bin")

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

		labels := []string{"Preview Matches", "Track Pattern", "Fetch Git LFS Objects", "Pull Git LFS Objects", "Prune Git LFS Objects"}
		for _, label := range labels {
			if btn := lfsButton(t, h, label); !btn.Disabled {
				t.Errorf("%q is enabled while a write is busy", label)
			}
		}
		h.queue.ReleaseWorker(w)
		h.queue.ResumeWorkers()
		h.drain()
		for _, label := range labels {
			if btn := lfsButton(t, h, label); btn.Disabled {
				t.Errorf("%q is still disabled after the write finished", label)
			}
		}
	})

	t.Run("not set up", func(t *testing.T) {
		repo := newGitRepo(t, "lfs-busy-setup")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		h, _ := openLFSHarness(t, repo, true)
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
		if btn := lfsButton(t, h, "Set Up Git LFS"); !btn.Disabled {
			t.Error("Set Up Git LFS is enabled while a write is busy")
		}
		h.queue.ReleaseWorker(w)
		h.queue.ResumeWorkers()
		h.drain()
		if btn := lfsButton(t, h, "Set Up Git LFS"); btn.Disabled {
			t.Error("Set Up Git LFS is still disabled after the write finished")
		}
	})
}

// Quick Launch lists the Git LFS… command of the Repository menu, and
// choosing it opens the dialog.
func TestLFSQuickLaunchFindsCommand(t *testing.T) {
	repo := newGitRepo(t, "lfs-quicklaunch")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	h := newTestApp(t)
	installLFSEnvironment(t, h, true)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rig := installMenuBar(h)

	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("Git LFS")
	rows := quickLaunchCommandRows(quickLaunchStateOf(h).items)
	found := false
	for _, it := range rows {
		if it.ID == "cmd:"+menuIDLFS {
			found = true
		}
	}
	if !found {
		t.Fatalf("Git LFS… is not in the palette rows: %q", quickLaunchTitles(rows))
	}
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !lfsStateOf(h).open {
		t.Fatalf("choosing Git LFS… in the palette did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// Track writes the pattern into .gitattributes and stages it, the patterns
// list gains the line, and the input clears. An input of whitespace alone
// disables both the preview and the track button.
func TestLFSTrackWritesAttributesAndStages(t *testing.T) {
	repo := newGitRepo(t, "lfs-track")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, _ := openLFSHarness(t, repo, true)
	h.drain()

	// Whitespace alone disables both buttons.
	typeInLFSField(t, h, "Pattern to Track", "   ")
	preview := lfsButton(t, h, "Preview Matches")
	track := lfsButton(t, h, "Track Pattern")
	if !preview.Disabled {
		t.Error("Preview is enabled for a whitespace-only pattern")
	}
	if !track.Disabled {
		t.Error("Track is enabled for a whitespace-only pattern")
	}

	typeInLFSField(t, h, "Pattern to Track", "*.bin")
	track = lfsButton(t, h, "Track Pattern")
	if track.Disabled {
		t.Fatal("Track is disabled for a real pattern")
	}
	clickLFSButton(t, h, "Track Pattern")
	h.drain()

	attributes, err := os.ReadFile(filepath.Join(repo.Path(), ".gitattributes"))
	if err != nil {
		t.Fatalf(".gitattributes was not written: %v", err)
	}
	if !strings.Contains(string(attributes), "*.bin filter=lfs") {
		t.Fatalf(".gitattributes = %q, want the tracked line", attributes)
	}
	staged := repo.Git("diff", "--cached", "--name-only")
	if !strings.Contains(staged, ".gitattributes") {
		t.Fatalf(".gitattributes is not staged: %q", staged)
	}
	found := false
	for _, pattern := range lfsStateOf(h).patterns {
		if pattern == "*.bin" {
			found = true
		}
	}
	if !found {
		t.Errorf("the patterns state did not gain *.bin: %v", lfsStateOf(h).patterns)
	}
	if !h.ui.HasText("*.bin") {
		t.Errorf("the patterns list did not gain *.bin; texts=%q", h.ui.Texts())
	}
	if draft := lfsStateOf(h).trackDraft; draft != "" {
		t.Errorf("the input kept %q after the track", draft)
	}
}

// Preview lists the working-tree files the pattern would put in Git LFS —
// capped at twenty with the count of the rest — and no matches reads as
// such.
func TestLFSPreviewListsMatches(t *testing.T) {
	repo := newGitRepo(t, "lfs-preview")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	for _, name := range []string{"art/one.bin", "art/two.bin", "notes.txt"} {
		repo.WriteFile(name, "x\n")
	}
	repo.Git("add", "-A")
	h, _ := openLFSHarness(t, repo, true)
	h.drain()

	typeInLFSField(t, h, "Pattern to Track", "*.bin")
	clickLFSButton(t, h, "Preview Matches")
	h.drain()

	for _, want := range []string{"art/one.bin", "art/two.bin"} {
		if !lfsAccessHas(h, want) {
			t.Errorf("preview missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if lfsAccessHas(h, "notes.txt") {
		t.Error("a non-matching file is in the preview")
	}

	// No match.
	typeInLFSField(t, h, "Pattern to Track", "*.zzz")
	clickLFSButton(t, h, "Preview Matches")
	h.drain()
	if !h.ui.HasText("No files match yet.") {
		t.Errorf("the empty preview notice is missing; texts=%q", h.ui.Texts())
	}
	if lfsAccessHas(h, "art/one.bin") {
		t.Error("the stale preview survived a new pattern")
	}
}

// More than twenty matches cap the listing and count the rest.
func TestLFSPreviewCapsAtTwenty(t *testing.T) {
	repo := newGitRepo(t, "lfs-preview-cap")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	for i := 0; i < 25; i++ {
		repo.WriteFile(fmt.Sprintf("f%02d.bin", i), "x\n")
	}
	repo.Git("add", "-A")
	h, _ := openLFSHarness(t, repo, true)
	h.drain()

	typeInLFSField(t, h, "Pattern to Track", "*.bin")
	clickLFSButton(t, h, "Preview Matches")
	h.drain()

	if !h.ui.HasText("and 5 more") {
		t.Errorf("the overflow count is missing; texts=%q", h.ui.Texts())
	}
	if lfsAccessHas(h, "f20.bin") {
		t.Error("the twenty-first file shows in the capped preview")
	}
	if !lfsAccessHas(h, "f19.bin") {
		t.Error("the twentieth file is missing from the preview")
	}
}

// selectLFSRemote switches the dialog's remote drop-down to name through
// the real select control.
func selectLFSRemote(t *testing.T, h *testHarness, name string) {
	t.Helper()
	st := lfsStateOf(h)
	from, to := -1, -1
	options := append([]string{"Default"}, st.remotes...)
	for i, r := range options {
		if r == st.remote {
			from = i
		}
		if r == name {
			to = i
		}
	}
	if from < 0 || to < 0 {
		t.Fatalf("cannot switch remote %q -> %q in %v", st.remote, name, options)
	}
	driveSelect(t, h, "LFS Remote", from, to)
	if got := lfsStateOf(h).remote; got != name {
		t.Fatalf("dialog remote = %q, want %q", got, name)
	}
}

// Fetch and pull pass the remote the drop-down holds — nothing for
// Default — and finish with their toasts.
func TestLFSObjectsFetchAndPull(t *testing.T) {
	repo := newGitRepo(t, "lfs-objects")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	repo.AddBareRemote("origin")
	repo.AddBareRemote("upstream")
	h, log := openLFSHarness(t, repo, true)
	h.drain()

	// The Default choice passes no remote.
	clickLFSButton(t, h, "Fetch Git LFS Objects")
	h.drain()
	if got := lfsLastInvocation(t, log); !equalArgs(got, []string{"fetch", "--all"}) {
		t.Fatalf("the Default fetch ran %v, want [fetch --all]", got)
	}
	if !h.ui.HasText("Git LFS fetch finished") {
		t.Errorf("the fetch toast is missing; texts=%q", h.ui.Texts())
	}

	// A chosen remote travels with the fetch and the pull.
	selectLFSRemote(t, h, "upstream")
	clickLFSButton(t, h, "Fetch Git LFS Objects")
	h.drain()
	if got := lfsLastInvocation(t, log); !equalArgs(got, []string{"fetch", "--all", "upstream"}) {
		t.Fatalf("the upstream fetch ran %v, want [fetch --all upstream]", got)
	}
	clickLFSButton(t, h, "Pull Git LFS Objects")
	h.drain()
	if got := lfsLastInvocation(t, log); !equalArgs(got, []string{"pull", "upstream"}) {
		t.Fatalf("the upstream pull ran %v, want [pull upstream]", got)
	}
	if !h.ui.HasText("Git LFS pull finished") {
		t.Errorf("the pull toast is missing; texts=%q", h.ui.Texts())
	}

	// Back on Default the pull passes no remote either.
	selectLFSRemote(t, h, "Default")
	clickLFSButton(t, h, "Pull Git LFS Objects")
	h.drain()
	if got := lfsLastInvocation(t, log); !equalArgs(got, []string{"pull"}) {
		t.Fatalf("the Default pull ran %v, want [pull]", got)
	}
}

// Prune arms nothing without the confirmation: clicking it replaces the
// dialog body with the warning alone (hiding Tracked Patterns and Objects),
// Confirm Prune carries the destructive danger fill and never holds focus,
// focus sits on Cancel, Enter, Space and Escape cancel back into the dialog
// without running (preserving any draft) while a second Escape closes the
// dialog, and only clicking Confirm Prune runs git lfs prune.
func TestLFSPruneConfirmation(t *testing.T) {
	repo := newGitRepo(t, "lfs-prune")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, log := openLFSHarness(t, repo, true)
	h.drain()

	base := lfsLogCount(t, log)

	// Seed a draft so Escape canceling the prune confirmation proves the
	// dialog stays open with its draft intact.
	typeInLFSField(t, h, "Pattern to Track", "*.keep")

	clickLFSButton(t, h, "Prune Git LFS Objects")
	if !lfsStateOf(h).pruneConfirming {
		t.Fatalf("the dialog did not enter the prune confirmation; texts=%q", h.ui.Texts())
	}
	warning := "Prune deletes local copies of Git LFS objects that recent commits no longer need. Git LFS keeps objects that have not been pushed."
	if !h.ui.HasText(warning) {
		t.Errorf("the prune warning is missing; texts=%q", h.ui.Texts())
	}
	// While confirming, the body shows only the warning: Tracked Patterns
	// and Objects do not show.
	for _, hidden := range []string{"Tracked Patterns", "Objects"} {
		if h.ui.HasText(hidden) {
			t.Errorf("%q still shows during the prune confirmation; texts=%q", hidden, h.ui.Texts())
		}
	}
	for _, hiddenBtn := range []string{"Fetch Git LFS Objects", "Pull Git LFS Objects", "Prune Git LFS Objects"} {
		if _, ok := h.ui.AccessByRole(ui.RoleButton, hiddenBtn); ok {
			t.Errorf("button %q still shows during the prune confirmation", hiddenBtn)
		}
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("the prune click alone ran %d invocation(s)", got-base)
	}
	assertDestructiveFill(t, h.ui, "Confirm Prune")
	if btn := lfsButton(t, h, "Confirm Prune"); btn.Focused {
		t.Fatal("the destructive Confirm Prune button holds focus at open")
	}
	requireCancelFocused(t, h)

	// Enter is the focused Cancel: back to the dialog, nothing ran, and the
	// confirmation is gone.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if lfsStateOf(h).pruneConfirming {
		t.Fatal("Enter did not cancel the prune confirmation")
	}
	if !lfsStateOf(h).open {
		t.Fatal("canceling the confirmation closed the whole dialog")
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("Enter ran %d invocation(s)", got-base)
	}
	if h.ui.HasText(warning) {
		t.Error("the prune warning survived canceling the confirmation")
	}

	// Space cancels the same way.
	clickLFSButton(t, h, "Prune Git LFS Objects")
	requireCancelFocused(t, h)
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	if lfsStateOf(h).pruneConfirming {
		t.Fatal("Space did not cancel the prune confirmation")
	}
	if !lfsStateOf(h).open {
		t.Fatal("Space closed the whole dialog instead of returning to it")
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("Space ran %d invocation(s)", got-base)
	}

	// Escape during confirmation cancels back into the Git LFS dialog
	// (preserving the draft), matching Cancel; a second Escape closes the
	// dialog.
	clickLFSButton(t, h, "Prune Git LFS Objects")
	requireCancelFocused(t, h)
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if lfsStateOf(h).pruneConfirming {
		t.Fatal("Escape did not cancel the prune confirmation")
	}
	if !lfsStateOf(h).open {
		t.Fatal("Escape closed the whole dialog instead of returning to it")
	}
	if got := lfsStateOf(h).trackDraft; got != "*.keep" {
		t.Errorf("draft after Escape from prune confirmation = %q, want %q", got, "*.keep")
	}
	if got := lfsLogCount(t, log); got != base {
		t.Fatalf("Escape ran %d invocation(s)", got-base)
	}

	// The destructive confirm runs the prune.
	clickLFSButton(t, h, "Prune Git LFS Objects")
	assertDestructiveFill(t, h.ui, "Confirm Prune")
	requireCancelFocused(t, h)
	clickLFSButton(t, h, "Confirm Prune")
	h.drain()
	if got := lfsLastInvocation(t, log); !equalArgs(got, []string{"prune"}) {
		t.Fatalf("the confirmed prune ran %v, want [prune]", got)
	}
	if lfsStateOf(h).pruneConfirming {
		t.Error("the confirmation survived the confirmed prune")
	}
	if !h.ui.HasText("Git LFS prune finished") {
		t.Errorf("the prune toast is missing; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// lfsStaleReadExecutor holds the first .gitattributes read after it is
// installed so a test can finish a second Track while the first Track's
// status re-read is still in flight, observe the first read's cancellation,
// let the second re-read finish first, and then release the superseded
// read's stale output to prove late completions are discarded.
type lfsStaleReadExecutor struct {
	real         git.Executor
	mu           sync.Mutex
	reads        int
	firstEntered chan struct{}
	firstCancel  chan struct{}
	secondDone   chan struct{}
	release      chan struct{}
	releaseOnce  sync.Once
}

func (e *lfsStaleReadExecutor) releaseFirst() {
	e.releaseOnce.Do(func() { close(e.release) })
}

func (e *lfsStaleReadExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	isAttrRead := false
	for _, a := range args {
		if strings.Contains(a, ".gitattributes") && strings.Contains(a, "branchlinescript") {
			isAttrRead = true
			break
		}
	}
	if !isAttrRead {
		return e.real.Run(ctx, stdin, args...)
	}

	e.mu.Lock()
	e.reads++
	n := e.reads
	e.mu.Unlock()

	if n == 1 {
		// Capture the stale .gitattributes (before the second track writes)
		// and pause in flight until superseded and explicitly released.
		out, err := e.real.Run(ctx, stdin, args...)
		close(e.firstEntered)
		select {
		case <-ctx.Done():
			close(e.firstCancel)
		case <-e.release:
			return out, err
		}
		<-e.release
		return out, err
	}

	out, err := e.real.Run(ctx, stdin, args...)
	if n == 2 {
		close(e.secondDone)
	}
	return out, err
}

func (e *lfsStaleReadExecutor) Describe() string { return e.real.Describe() }

// Tracking a second pattern while the first track's status re-read is still
// in flight unconditionally restarts the status read (canceling the first),
// refreshes the list with both patterns, and discards the superseded read's
// stale completion when it arrives late.
func TestLFSTrackSupersedesInFlightStatusRead(t *testing.T) {
	repo := newGitRepo(t, "lfs-track-supersede")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	h, _ := openLFSHarness(t, repo, true)
	h.drain()

	repoGit := h.app.session.Repo()
	stale := &lfsStaleReadExecutor{
		real:         repoGit.Exec,
		firstEntered: make(chan struct{}),
		firstCancel:  make(chan struct{}),
		secondDone:   make(chan struct{}),
		release:      make(chan struct{}),
	}
	repoGit.Exec = stale
	t.Cleanup(func() {
		stale.releaseFirst()
		if repoGit.Exec == stale {
			repoGit.Exec = stale.real
		}
	})

	// First track finishes its write; its post-track status re-read pauses
	// with only *.one captured.
	typeInLFSField(t, h, "Pattern to Track", "*.one")
	clickLFSButton(t, h, "Track Pattern")
	for h.app.session.Busy() {
		h.queue.RunNext(t)
	}
	select {
	case <-stale.firstEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("first post-track status re-read never entered .gitattributes read")
	}
	h.ui.Frame()
	if !lfsStateOf(h).reading {
		t.Fatal("status re-read is not in flight after first track")
	}

	// Second track runs and finishes while the first re-read is still in
	// flight. It must supersede the first read and start a fresh one.
	typeInLFSField(t, h, "Pattern to Track", "*.two")
	clickLFSButton(t, h, "Track Pattern")
	for h.app.session.Busy() {
		h.queue.RunNext(t)
	}

	select {
	case <-stale.firstCancel:
	case <-time.After(5 * time.Second):
		stale.releaseFirst()
		h.drain()
		t.Fatalf("second track did not supersede the in-flight status read; patterns=%q", lfsStateOf(h).patterns)
	}
	select {
	case <-stale.secondDone:
	case <-time.After(10 * time.Second):
		t.Fatal("second post-track status re-read never completed")
	}
	for lfsStateOf(h).reading {
		h.queue.RunNext(t)
	}
	h.ui.Frame()

	want := []string{"*.one", "*.two"}
	if got := lfsStateOf(h).patterns; !reflect.DeepEqual(got, want) {
		t.Fatalf("patterns after second track = %q, want %q", got, want)
	}

	// Now let the superseded first read finish late with its stale ["*.one"]
	// output; sessionRead must discard it so the list stays ["*.one", "*.two"].
	stale.releaseFirst()
	h.drain()
	if got := lfsStateOf(h).patterns; !reflect.DeepEqual(got, want) {
		t.Fatalf("late superseded status read overwrote patterns = %q, want %q", got, want)
	}
	for _, pat := range want {
		if !h.ui.HasText(pat) {
			t.Errorf("pattern %q missing on screen after consecutive tracks; texts=%q", pat, h.ui.Texts())
		}
	}
}

// The dialog of a loopback SSH repository whose server PATH holds no
// git-lfs reads as not installed on the server host. The test controls the
// server's PATH through the loopback authorized_keys environment, so the
// answer does not depend on whether this Mac has git-lfs installed.
func TestLFSLoopbackSSHNotInstalled(t *testing.T) {
	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("PATH", "/usr/bin:/bin"),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
	)
	remoteDir := srv.InitRepo(t, "repo")
	if got := srv.RunShell(t, `printf '%s' "$(command -v git-lfs || printf none)"`); got != "none" {
		t.Fatalf("the controlled server PATH unexpectedly finds git-lfs: %q", got)
	}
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

	want := "Git LFS is not installed on " + repo.Host + "."
	if !h.ui.HasText(want) {
		t.Errorf("the server not-installed line is missing %q; texts=%q", want, h.ui.Texts())
	}
	if h.ui.HasText("on this Mac") {
		t.Error("an SSH repository reads as not installed on this Mac")
	}
}

// The dialog of a loopback SSH repository whose server PATH holds the
// stand-in runs the whole flow on the server: not set up first, the setup
// initializing the server's global configuration, then a track writing the
// server's .gitattributes and staging it there.
func TestLFSLoopbackSSHSetupAndTrack(t *testing.T) {
	serverBin := t.TempDir()
	log := filepath.Join(t.TempDir(), "lfs-server-invocations.log")
	serverGlobal := filepath.Join(t.TempDir(), "server-gitconfig")
	if err := os.WriteFile(filepath.Join(serverBin, "git-lfs"), []byte(fakeGitLFSAppScript), 0o755); err != nil {
		t.Fatal(err)
	}

	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("PATH", serverBin+":/usr/bin:/bin"),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
		sshtest.WithServerEnv("GIT_CONFIG_GLOBAL", serverGlobal),
		sshtest.WithServerEnv("LFS_FAKE_LOG", log),
	)
	remoteDir := srv.InitRepo(t, "repo")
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
	if !h.ui.HasText("git-lfs/3.6.1") {
		t.Fatalf("the stand-in's version is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Git LFS is not set up for this repository.") {
		t.Fatalf("the server repository does not start uninitialized; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Adds the Git LFS filters to the global Git configuration on " + repo.Host + " and the Git LFS hooks to this repository.") {
		t.Errorf("the SSH setup explanation is missing; texts=%q", h.ui.Texts())
	}

	clickLFSButton(t, h, "Set Up Git LFS")
	h.drain()
	if !lfsStateOf(h).initialized {
		t.Fatalf("the server setup did not initialize the dialog; texts=%q", h.ui.Texts())
	}
	raw, err := os.ReadFile(serverGlobal)
	if err != nil || !strings.Contains(string(raw), "lfs") {
		t.Fatalf("the server's isolated global configuration = %q, %v, want the lfs filters", raw, err)
	}

	typeInLFSField(t, h, "Pattern to Track", "*.dat")
	clickLFSButton(t, h, "Track Pattern")
	h.drain()

	attributes := srv.ReadFile(t, repo.Path, ".gitattributes")
	if !strings.Contains(string(attributes), "*.dat filter=lfs") {
		t.Fatalf("the server's .gitattributes = %q, want the tracked line", attributes)
	}
	staged := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only")
	if !strings.Contains(staged, ".gitattributes") {
		t.Fatalf(".gitattributes is not staged on the server: %q", staged)
	}
	if !h.ui.HasText("*.dat") {
		t.Errorf("the patterns list did not gain *.dat; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}
