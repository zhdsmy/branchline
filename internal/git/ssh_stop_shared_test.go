package git_test

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// sharedMasterPID asks the shared connection's master for its process id
// through ssh -O check, failing the test when no master answers.
func sharedMasterPID(t *testing.T, srv *sshtest.Target, ex *git.SSHExecutor) int {
	t.Helper()
	out, err := exec.Command(srv.SSHProgram(), "-o", "ControlPath="+ex.ControlPath(), "-p", strconv.Itoa(srv.Port), "-O", "check", srv.User+"@"+srv.Host).CombinedOutput()
	m := regexp.MustCompile(`pid=(\d+)`).FindSubmatch(out)
	if err != nil || m == nil {
		t.Fatalf("no shared connection master answers: %v %q", err, out)
	}
	pid, _ := strconv.Atoi(string(m[1]))
	return pid
}

// waitGone polls until cond reports true, failing the test after timeout.
func waitGone(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(timeout); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s still there after %v", what, timeout)
		}
	}
}

func socketGone(path string) func() bool {
	return func() bool {
		_, err := os.Stat(path)
		return errors.Is(err, fs.ErrNotExist)
	}
}

func processGone(pid int) func() bool {
	return func() bool { return syscall.Kill(pid, 0) != nil }
}

// TestSSHStopSharedKeepsRidingSession stops the shared connection while a
// login rides it, as Open in Terminal's does: the socket goes at once, the
// riding session runs to its end, the master leaves after it, and the next
// command opens a fresh connection.
func TestSSHStopSharedKeepsRidingSession(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "stop-shared")
	ex := srv.Executor(t, dir)
	ctx := context.Background()
	if _, err := ex.Run(ctx, nil, "status"); err != nil {
		t.Fatalf("first command: %v", err)
	}
	master := sharedMasterPID(t, srv, ex)

	ride := exec.Command(srv.SSHProgram(), "-o", "ControlMaster=no", "-o", "ControlPath="+ex.ControlPath(), "-p", strconv.Itoa(srv.Port), srv.User+"@"+srv.Host, "echo started; sleep 1; echo alive")
	stdout, err := ride.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := ride.Start(); err != nil {
		t.Fatalf("start the riding session: %v", err)
	}
	lines := bufio.NewScanner(stdout)
	if !lines.Scan() || lines.Text() != "started" {
		t.Fatalf("riding session did not start: %q %v", lines.Text(), lines.Err())
	}

	if err := ex.StopShared(ctx); err != nil {
		t.Fatalf("StopShared: %v", err)
	}
	waitGone(t, "control socket", time.Second, socketGone(ex.ControlPath()))
	var rest []string
	for lines.Scan() {
		rest = append(rest, lines.Text())
	}
	if err := ride.Wait(); err != nil || strings.Join(rest, "\n") != "alive" {
		t.Fatalf("riding session after StopShared: err %v, output %q; want it to run to its end", err, rest)
	}
	waitGone(t, "master process", 3*time.Second, processGone(master))

	// Nothing to stop now: no ssh runs, no error.
	if err := ex.StopShared(ctx); err != nil {
		t.Fatalf("StopShared without a master: %v", err)
	}
	if _, err := ex.Run(ctx, nil, "status"); err != nil {
		t.Fatalf("command after StopShared: %v", err)
	}
	if next := sharedMasterPID(t, srv, ex); next == master {
		t.Fatalf("the command after StopShared reused master %d", master)
	}
}

// TestSSHStopSharedIdleMasterLeaves stops a shared connection nothing
// rides: the master leaves at once instead of lingering for ControlPersist.
func TestSSHStopSharedIdleMasterLeaves(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "stop-idle")
	ex := srv.Executor(t, dir)
	if _, err := ex.Run(context.Background(), nil, "status"); err != nil {
		t.Fatalf("first command: %v", err)
	}
	master := sharedMasterPID(t, srv, ex)
	if err := ex.StopShared(context.Background()); err != nil {
		t.Fatalf("StopShared: %v", err)
	}
	waitGone(t, "control socket", time.Second, socketGone(ex.ControlPath()))
	waitGone(t, "master process", 3*time.Second, processGone(master))
}

// TestSSHStopSharedWithoutSharing runs nothing for an executor that shares
// no connection.
func TestSSHStopSharedWithoutSharing(t *testing.T) {
	ex := &git.SSHExecutor{Host: "devbox.invalid", Dir: "/srv/repo", SSH: "/nonexistent/ssh", NoMultiplex: true}
	if err := ex.StopShared(context.Background()); err != nil {
		t.Fatalf("StopShared without sharing: %v", err)
	}
}
