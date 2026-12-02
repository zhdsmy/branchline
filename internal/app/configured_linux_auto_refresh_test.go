package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// clarOpenBaseline opens an SSH repository through the Repository Switcher,
// the path a user takes, and runs the first refresh tick, which the zero
// last-success time makes due. After it the last success stamps the rig
// clock's start, so every later deadline is measured from a controlled
// baseline.
func clarOpenBaseline(t *testing.T, h *testHarness, rig *autoRefreshRig, repo store.Repo) {
	t.Helper()
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial SSH load failed: %v", err)
	}
	tickAutoRefresh(t, h)
	if !rig.state.lastSuccess.Equal(rig.clock.now) {
		t.Fatalf("baseline check did not stamp the clock start: %v, want %v", rig.state.lastSuccess, rig.clock.now)
	}
}

// Automatic refresh on a configured Linux SSH container (sshlab), driven by
// the fake clock the loopback tests use. The subtests cover what the
// interval check must pick up from the server: a commit, a repointed remote
// URL, and the start and end of a bisect.
func TestConfiguredLinuxAutoRefresh(t *testing.T) {

	// On the SSH repository the interval check picks up a commit made on
	// the server: a tick inside the interval checks nothing and the
	// snapshot does not move, a tick past it reloads to the server's HEAD
	// and History shows the commit. The poll never asks for credentials:
	// with an AskPass-bearing executor — as a sync operation leaves behind
	// — the check is the only ssh traffic allowed BatchMode=yes. The
	// wrapper logging BatchMode delegates to the ssh wrapper already on
	// PATH (the sshlab one) and is injected through the executor's SSH
	// program field, so PATH itself is never touched. The SSH repository
	// never gets a file watch.
	t.Run("commit", func(t *testing.T) {
		repo, srv := configuredLinuxRepo(t)

		realSSH, err := exec.LookPath("ssh")
		if err != nil {
			t.Fatalf("ssh on PATH: %v", err)
		}
		// Log the BatchMode option of every ssh invocation; the wrapper
		// then delegates to the target's own ssh. ssh receives
		// BatchMode=no exactly when the executor carries an AskPass, so a
		// "yes" line is a promptless invocation.
		logFile := filepath.Join(t.TempDir(), "ssh-batch.log")
		wrapper := "#!/bin/sh\n" +
			"_bm=none\n" +
			"for _arg in \"$@\"; do\n" +
			"  case \"$_arg\" in\n" +
			"    BatchMode=*) _bm=${_arg#BatchMode=} ;;\n" +
			"  esac\n" +
			"done\n" +
			"printf '%s\\n' \"$_bm\" >> " + git.ShellQuote(logFile) + "\n" +
			"exec " + git.ShellQuote(realSSH) + " \"$@\"\n"
		binDir := filepath.Join(t.TempDir(), "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatalf("mkdir ssh wrapper bin: %v", err)
		}
		wrapperPath := filepath.Join(binDir, "ssh-batch-log")
		if err := os.WriteFile(wrapperPath, []byte(wrapper), 0o755); err != nil {
			t.Fatalf("write ssh wrapper: %v", err)
		}

		// The repositories this app opens carry an AskPass, as they do
		// once the sync path has lent one to the executor chain; the
		// refresh's copy must strip it, or every ssh of a check would go
		// out capable of asking. The copy the override makes keeps every
		// other executor field and only adds the AskPass and the logging
		// ssh program.
		ask := git.NewAskPass(func(prompt string) (string, bool) { return "", false })
		h := newTestApp(t, repo)
		rig := installAutoRefresh(t, h)
		h.app.openRepoFn = func(meta store.Repo) *git.Repo {
			base := buildAutoRefreshRepo(h.app, meta)
			if ex, ok := base.Exec.(*git.SSHExecutor); ok {
				copy := *ex
				copy.AskPass = ask
				copy.SSH = wrapperPath
				return base.WithExecutor(&copy)
			}
			return base
		}
		t.Cleanup(func() {
			teardownSync(h)
			ask.Close()
		})

		clarOpenBaseline(t, h, rig, repo)
		openHistoryPageAfterLoad(t, h)

		// An SSH repository builds no file watch.
		if got := rig.factory.count(); got != 0 {
			t.Fatalf("watches created for an SSH repository = %d, want 0", got)
		}

		// A commit lands on the server through the shell, invisible to the
		// client.
		srv.WriteFile(t, repo.Path, "server.txt", []byte("server side\n"))
		srv.RunGit(t, repo.Path, "add", "--", "server.txt")
		srv.RunGit(t, repo.Path, "commit", "-q", "-m", "server side commit")
		serverHead := srv.RunGit(t, repo.Path, "rev-parse", "HEAD")
		if h.app.session.Snapshot().Status.Head == serverHead {
			t.Fatal("fixture: the snapshot already carries the server commit before any check")
		}

		// The check below is the only git traffic of the window.
		if err := os.WriteFile(logFile, nil, 0o600); err != nil {
			t.Fatalf("reset ssh batch log: %v", err)
		}

		// A tick inside the interval checks nothing: the stamp, snapshot HEAD,
		// History list, and ssh log all stay where the baseline left them.
		rig.clock.advance(time.Second)
		stamp := rig.state.lastSuccess
		tickAutoRefresh(t, h)
		if !rig.state.lastSuccess.Equal(stamp) {
			t.Fatal("a check ran inside the interval — the tick must not be due yet")
		}
		if got := h.app.session.Snapshot().Status.Head; got == serverHead {
			t.Fatalf("snapshot HEAD moved to %q before any check ran", got)
		}
		if h.ui.HasText("server side commit") {
			t.Fatal("server commit showed before any check ran")
		}
		if earlyLog, err := os.ReadFile(logFile); err != nil {
			t.Fatalf("read ssh batch log inside interval: %v", err)
		} else if len(strings.TrimSpace(string(earlyLog))) != 0 {
			t.Fatalf("tick inside the interval ran ssh (%q), want none", strings.TrimSpace(string(earlyLog)))
		}

		// Once the interval passes the tick picks the commit up: the
		// snapshot HEAD is the server's and History shows the subject.
		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, "the SSH interval check")
		if got := h.app.session.Snapshot().Status.Head; got != serverHead {
			t.Fatalf("snapshot HEAD after the interval check = %q, want the server's %q", got, serverHead)
		}
		if !h.ui.HasText("server side commit") {
			t.Fatalf("server commit missing in History after the interval check; texts=%q", h.ui.Texts())
		}

		// The poll that saw the new commit went out promptless first: ssh
		// invocations with BatchMode=yes exist and lead the check window. Had
		// the check kept the AskPass, every ssh of the window would read
		// BatchMode=no like the reload's do.
		data, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read ssh batch log: %v", err)
		}
		var lines []string
		yes := 0
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			lines = append(lines, line)
			if line == "yes" {
				yes++
			}
		}
		if yes == 0 || lines[0] != "yes" {
			t.Fatalf("expected promptless poll ssh (BatchMode=yes) at start of check window, got %q", lines)
		}
	})

	// Changing a remote's URL in the server's shell must reach the app at
	// the next automatic refresh: only .git/config changes — no reference,
	// no status letter, no stash — so the URL comparison of the poll is the
	// only thing that can notice.
	t.Run("remote-url", func(t *testing.T) {
		repo, srv := configuredLinuxRepo(t)
		srv.RunGit(t, repo.Path, "remote", "add", "origin", "https://example.com/original/repo.git")

		h := newTestApp(t, repo)
		rig := installAutoRefresh(t, h)
		clarOpenBaseline(t, h, rig, repo)
		headBefore := h.app.session.Snapshot().Status.Head
		if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != "https://example.com/original/repo.git" {
			t.Fatalf("fixture: snapshot URL = %q, want %q", got, "https://example.com/original/repo.git")
		}

		srv.RunGit(t, repo.Path, "remote", "set-url", "origin", "https://example.com/moved/repo.git")
		// The server's own view of the remote is the oracle for what the
		// snapshot must hold once the interval check runs.
		wantURL := srv.RunGit(t, repo.Path, "remote", "get-url", "origin")
		if wantURL != "https://example.com/moved/repo.git" {
			t.Fatalf("server remote URL = %q, want %q", wantURL, "https://example.com/moved/repo.git")
		}

		// A tick inside the interval checks nothing: the snapshot keeps the
		// original URL until the fake clock passes the interval.
		rig.clock.advance(time.Second)
		stamp := rig.state.lastSuccess
		tickAutoRefresh(t, h)
		if !rig.state.lastSuccess.Equal(stamp) {
			t.Fatal("a check ran inside the interval — remote-url tick must not be due yet")
		}
		if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != "https://example.com/original/repo.git" {
			t.Fatalf("remote URL changed to %q before the interval check ran", got)
		}

		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, "the SSH tick past the interval")

		if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != wantURL {
			t.Fatalf("remote URL after the SSH refresh = %q, want the server's %q — the refresh never noticed the change", got, wantURL)
		}
		if got := h.app.session.Snapshot().Status.Head; got != headBefore {
			t.Fatalf("snapshot HEAD moved from %q to %q during remote-url test", headBefore, got)
		}
	})

	// A bisect started and later reset in the server's shell must reach
	// the app at the next interval checks: the operation state changes
	// without moving HEAD, so only the poll's own status read can notice.
	t.Run("bisect", func(t *testing.T) {
		repo, srv := configuredLinuxRepo(t)
		srv.WriteFile(t, repo.Path, "a.txt", []byte("two\n"))
		srv.RunGit(t, repo.Path, "add", "--", "a.txt")
		srv.RunGit(t, repo.Path, "commit", "-q", "-m", "second commit")

		h := newTestApp(t, repo)
		rig := installAutoRefresh(t, h)
		clarOpenBaseline(t, h, rig, repo)
		headBefore := h.app.session.Snapshot().Status.Head

		// The bisect starts on the server and stops before moving HEAD.
		srv.RunGit(t, repo.Path, "bisect", "start")
		srv.RunGit(t, repo.Path, "bisect", "bad")
		if !remotePathExists(t, srv, repo.Path, ".git/BISECT_START") {
			t.Fatal("fixture: server .git/BISECT_START missing after git bisect start")
		}
		if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD"); got != headBefore {
			t.Fatal("fixture: the bisect moved HEAD — the proof needs it unmoved")
		}

		// Inside the interval nothing changes.
		rig.clock.advance(time.Second)
		stamp := rig.state.lastSuccess
		tickAutoRefresh(t, h)
		if !rig.state.lastSuccess.Equal(stamp) {
			t.Fatal("a check ran inside the interval before bisect start check was due")
		}
		if got := h.app.session.Snapshot().Status.State; got != "" {
			t.Fatalf("state became %q before the interval check ran", got)
		}

		// Past the interval the check picks up the bisect state.
		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, "the SSH tick after bisect start")
		if got := h.app.session.Snapshot().Status.State; got != "bisect" {
			t.Fatalf("the refresh did not pick up the bisect; state = %q", got)
		}

		srv.RunGit(t, repo.Path, "bisect", "reset")
		if remotePathExists(t, srv, repo.Path, ".git/BISECT_START") {
			t.Fatal("fixture: server .git/BISECT_START still present after git bisect reset")
		}
		if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD"); got != headBefore {
			t.Fatalf("fixture: bisect reset moved HEAD from %q to %q", headBefore, got)
		}

		// Inside the interval the snapshot still reports bisect until the next
		// scheduled check runs.
		rig.clock.advance(time.Second)
		stamp = rig.state.lastSuccess
		tickAutoRefresh(t, h)
		if !rig.state.lastSuccess.Equal(stamp) {
			t.Fatal("a check ran inside the interval before bisect reset check was due")
		}
		if got := h.app.session.Snapshot().Status.State; got != "bisect" {
			t.Fatalf("state changed to %q before the interval check ran after bisect reset", got)
		}

		rig.clock.advance(61 * time.Second)
		tickAutoRefresh(t, h)
		checkStamped(t, rig, "the SSH tick after bisect reset")

		if got := h.app.session.Snapshot().Status.State; got != "" {
			t.Fatalf("state after the SSH refresh = %q, want the bisect gone — the refresh never noticed git bisect reset", got)
		}
	})
}
