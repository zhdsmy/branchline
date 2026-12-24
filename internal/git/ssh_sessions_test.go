package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// waitingSSH is an ssh program whose commands run until the test lets them
// end or is over, except a shell script that says it must not wait.
type waitingSSH struct{ dir, prog string }

func newWaitingSSH(t *testing.T) waitingSSH {
	t.Helper()
	dir := t.TempDir()
	w := waitingSSH{dir: dir, prog: filepath.Join(dir, "ssh")}
	script := "#!/bin/sh\ncase \"$*\" in *'at once'*) exit 0;; esac\ncd " + ShellQuote(dir) + " || exit 1\n: >run.$$\nwhile [ -e ssh ] && [ ! -e end ]; do sleep 0.02; done\n"
	must(t, os.WriteFile(w.prog, []byte(script), 0o755))
	return w
}

// started counts the commands that got as far as running.
func (w waitingSSH) started(t *testing.T) int {
	t.Helper()
	runs, err := filepath.Glob(filepath.Join(w.dir, "run.*"))
	must(t, err)
	return len(runs)
}

func (w waitingSSH) waitStarted(t *testing.T, n int) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); w.started(t) < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d commands started, want %d", w.started(t), n)
		}
	}
}

// An SSH server refuses a session above its limit. The commands of one shared
// connection wait for each other instead, except what must not wait: another
// connection, and the scripts that answer a password prompt or stop a command.
func TestSSHExecutorLimitsSessions(t *testing.T) {
	ssh := newWaitingSSH(t)
	ex := &SSHExecutor{Host: "sessions.invalid", Dir: "/srv/repo", SSH: ssh.prog}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	run := func(ctx context.Context, ex *SSHExecutor) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := ex.Run(ctx, nil, "status")
			done <- err
		}()
		return done
	}

	var all []<-chan error
	for range 3 * maxSessions {
		all = append(all, run(ctx, ex))
	}
	ssh.waitStarted(t, maxSessions)
	time.Sleep(300 * time.Millisecond) // for one more to start, if nothing holds it
	if n := ssh.started(t); n != maxSessions {
		t.Fatalf("%d commands run on one connection, want %d", n, maxSessions)
	}

	// A canceled command leaves the line and never starts.
	waiting, stop := context.WithCancel(ctx)
	done := run(waiting, ex)
	stop()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("a command canceled in the line: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a canceled command still waits in the line")
	}

	if _, err := ex.RunShell(ctx, "echo at once"); err != nil {
		t.Fatalf("a shell script next to a full connection: %v", err)
	}
	others := []*SSHExecutor{
		{Host: "other.invalid", Dir: "/srv/repo", SSH: ssh.prog},
		{Host: "sessions.invalid", Dir: "/srv/repo", SSH: ssh.prog, NoMultiplex: true},
	}
	for i, other := range others {
		all = append(all, run(ctx, other))
		ssh.waitStarted(t, maxSessions+1+i)
	}

	must(t, os.WriteFile(filepath.Join(ssh.dir, "end"), nil, 0o600))
	for _, done := range all {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n, want := ssh.started(t), 3*maxSessions+len(others); n != want {
		t.Fatalf("%d commands ran in all, want %d", n, want)
	}
}
