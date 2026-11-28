package exttool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The FileMerge preset pipes opendiff into cat so the command stays alive
// until the user closes the FileMerge window, but the pipe must not decide
// the command's exit status: opendiff failing to start — exiting 127 with
// its complaint on standard error, as it does on a Mac whose FileMerge is
// missing — is an *ExitError carrying that status and message, for the diff
// command and for the merge command alike.
func TestExternalToolFixFileMergePipeKeepsToolFailure(t *testing.T) {
	dir := t.TempDir()
	program := writeFakeTool(t, dir, "opendiff", "#!/bin/sh\necho 'opendiff: FileMerge: no such file or directory' >&2\nexit 127\n")
	find := func(candidates []string, prog string) string { return program }

	tool, err := ResolveDiff("FileMerge", "", "", find)
	if err != nil {
		t.Fatalf("ResolveDiff: %v", err)
	}
	err = RunDiff(context.Background(), tool, Vars{Local: "l", Remote: "r"})
	var exitErr *ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("diff of a failing opendiff = %v, want *ExitError", err)
	}
	if exitErr.ExitCode != 127 {
		t.Errorf("diff ExitCode = %d, want the opendiff status 127", exitErr.ExitCode)
	}
	if !strings.Contains(exitErr.Stderr, "no such file or directory") {
		t.Errorf("diff Stderr = %q, want the opendiff complaint", exitErr.Stderr)
	}

	tool, err = ResolveMerge("FileMerge", "", "", find)
	if err != nil {
		t.Fatalf("ResolveMerge: %v", err)
	}
	err = RunMerge(context.Background(), tool, Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"})
	if !errors.As(err, &exitErr) {
		t.Fatalf("merge of a failing opendiff = %v, want *ExitError", err)
	}
	if exitErr.ExitCode != 127 {
		t.Errorf("merge ExitCode = %d, want the opendiff status 127", exitErr.ExitCode)
	}
	if !strings.Contains(exitErr.Stderr, "no such file or directory") {
		t.Errorf("merge Stderr = %q, want the opendiff complaint", exitErr.Stderr)
	}
}

// The surviving pipe keeps the established exit-status contract of both
// commands: exit 0 succeeds everywhere, exit 1 is a successful diff —
// differences found — but a failed merge.
func TestExternalToolFixFileMergePipeKeepsStatusContract(t *testing.T) {
	dir := t.TempDir()
	find := func(program string) Finder {
		return func(candidates []string, prog string) string { return program }
	}
	writeExitTool := func(name string, code int) string {
		return writeFakeTool(t, dir, name, fmt.Sprintf("#!/bin/sh\nexit %d\n", code))
	}
	vars := Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"}
	ctx := context.Background()

	tool, err := ResolveDiff("FileMerge", "", "", find(writeExitTool("opendiff0", 0)))
	if err != nil {
		t.Fatal(err)
	}
	if err := RunDiff(ctx, tool, vars); err != nil {
		t.Errorf("diff exit 0: %v", err)
	}
	tool, err = ResolveMerge("FileMerge", "", "", find(writeExitTool("opendiffm0", 0)))
	if err != nil {
		t.Fatal(err)
	}
	if err := RunMerge(ctx, tool, vars); err != nil {
		t.Errorf("merge exit 0: %v", err)
	}

	tool, err = ResolveDiff("FileMerge", "", "", find(writeExitTool("opendiff1", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := RunDiff(ctx, tool, vars); err != nil {
		t.Errorf("diff exit 1 must stay a successful diff: %v", err)
	}
	tool, err = ResolveMerge("FileMerge", "", "", find(writeExitTool("opendiffm1", 1)))
	if err != nil {
		t.Fatal(err)
	}
	err = RunMerge(ctx, tool, vars)
	var exitErr *ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode != 1 {
		t.Errorf("merge exit 1 = %v, want *ExitError with code 1", err)
	}
}

// Everything opendiff writes to its standard output still flows through the
// pipe to the command's own standard output, unchanged: the status recovery
// happens on a file descriptor of its own, never in the data stream.
func TestExternalToolFixFileMergePipePassesOutputThrough(t *testing.T) {
	dir := t.TempDir()
	payload := "opendiff output line one\nopendiff output line two\n"
	program := writeFakeTool(t, dir, "opendiff", "#!/bin/sh\nprintf '%s\\n%s\\n' 'opendiff output line one' 'opendiff output line two'\nexit 0\n")
	find := func(candidates []string, prog string) string { return program }

	for _, resolve := range []struct {
		name string
		tool func() (Tool, error)
	}{
		{"diff", func() (Tool, error) { return ResolveDiff("FileMerge", "", "", find) }},
		{"merge", func() (Tool, error) { return ResolveMerge("FileMerge", "", "", find) }},
	} {
		tool, err := resolve.tool()
		if err != nil {
			t.Fatal(err)
		}
		// The command is the one /bin/sh -c receives; run it the same way to
		// observe its standard output, which RunDiff deliberately does not
		// return to its caller.
		cmd := exec.Command("/bin/sh", "-c", tool.Command)
		cmd.Env = toolEnv(Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"})
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s command: %v", resolve.name, err)
		}
		if string(out) != payload {
			t.Errorf("%s command stdout = %q, want the opendiff output %q verbatim", resolve.name, out, payload)
		}
	}
}

// A missing opendiff binary reports exit status 127 and a tool terminated by
// a signal reports its signal status (>128) through the FileMerge wrapper,
// for both diff and merge commands.
func TestExternalToolFixFileMergeMissingProgramAndSignal(t *testing.T) {
	dir := t.TempDir()
	vars := Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"}
	ctx := context.Background()

	missing := filepath.Join(dir, "no-such-opendiff")
	findMissing := func([]string, string) string { return missing }
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"diff missing", func() error {
			tool, err := ResolveDiff("FileMerge", "", "", findMissing)
			if err != nil {
				return err
			}
			return RunDiff(ctx, tool, vars)
		}},
		{"merge missing", func() error {
			tool, err := ResolveMerge("FileMerge", "", "", findMissing)
			if err != nil {
				return err
			}
			return RunMerge(ctx, tool, vars)
		}},
	} {
		err := tc.run()
		var exitErr *ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("%s = %v, want *ExitError", tc.name, err)
		}
		if exitErr.ExitCode != 127 {
			t.Errorf("%s ExitCode = %d, want 127", tc.name, exitErr.ExitCode)
		}
	}

	signalled := writeFakeTool(t, dir, "opendiff-term", "#!/bin/sh\nkill -TERM $$\n")
	findSignalled := func([]string, string) string { return signalled }
	wantCode := 128 + int(syscall.SIGTERM)
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"diff signal", func() error {
			tool, err := ResolveDiff("FileMerge", "", "", findSignalled)
			if err != nil {
				return err
			}
			return RunDiff(ctx, tool, vars)
		}},
		{"merge signal", func() error {
			tool, err := ResolveMerge("FileMerge", "", "", findSignalled)
			if err != nil {
				return err
			}
			return RunMerge(ctx, tool, vars)
		}},
	} {
		err := tc.run()
		var exitErr *ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("%s = %v, want *ExitError", tc.name, err)
		}
		if exitErr.ExitCode != wantCode {
			t.Errorf("%s ExitCode = %d, want %d", tc.name, exitErr.ExitCode, wantCode)
		}
	}
}

// The FileMerge wrapper still waits until a child holding stdout closes it
// (the window stays open) and returns promptly once stdout closes even if a
// resident background child stays alive (because descriptors 3 and 4 are not
// inherited by opendiff).
func TestExternalToolFixFileMergePipeFDInheritance(t *testing.T) {
	vars := Vars{Local: "l", Remote: "r", Base: "b", Merged: "m"}

	// Wait for pidfile to hold a positive PID and ensure the process is gone
	// when the subtest ends.
	readPID := func(t *testing.T, pidfile string) int {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			data, err := os.ReadFile(pidfile)
			if err == nil {
				if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil && pid > 0 {
					return pid
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("child never wrote its PID to %s", pidfile)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	t.Run("waits while child holds stdout", func(t *testing.T) {
		dir := t.TempDir()
		gate := filepath.Join(dir, "gate")
		if err := syscall.Mkfifo(gate, 0o600); err != nil {
			t.Fatalf("mkfifo: %v", err)
		}
		pidfile := filepath.Join(dir, "pid")
		script := fmt.Sprintf("#!/bin/sh\nsh -c 'read _ < \"$1\"' _ %q </dev/null &\necho \"$!\" > %q\nexit 0\n", gate, pidfile)
		program := writeFakeTool(t, dir, "opendiff-wait", script)
		find := func([]string, string) string { return program }
		tool, err := ResolveDiff("FileMerge", "", "", find)
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- RunDiff(ctx, tool, vars) }()

		pid := readPID(t, pidfile)
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

		select {
		case err := <-done:
			t.Fatalf("RunDiff returned before the child closed stdout: %v", err)
		case <-time.After(150 * time.Millisecond):
		}

		// Closing the gate lets the child exit and close stdout.
		f, err := os.OpenFile(gate, os.O_WRONLY, 0)
		if err != nil {
			t.Fatalf("open gate: %v", err)
		}
		_, _ = f.WriteString("\n")
		_ = f.Close()

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("RunDiff after child closed stdout: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("RunDiff did not return after child closed stdout")
		}
	})

	t.Run("returns when resident child closes stdout", func(t *testing.T) {
		for _, mode := range []string{"diff", "merge"} {
			t.Run(mode, func(t *testing.T) {
				dir := t.TempDir()
				gate := filepath.Join(dir, "gate")
				if err := syscall.Mkfifo(gate, 0o600); err != nil {
					t.Fatalf("mkfifo: %v", err)
				}
				pidfile := filepath.Join(dir, "pid")
				// The child closes stdin/stdout/stderr as a resident app does
				// when its diff window closes, then stays alive waiting on the
				// gate. Any inherited descriptor 3 or 4 would hold the wrapper
				// open until the timeout cancels it.
				script := fmt.Sprintf("#!/bin/sh\nsh -c 'read _ < \"$1\"' _ %q </dev/null >/dev/null 2>&1 &\necho \"$!\" > %q\nexit 0\n", gate, pidfile)
				program := writeFakeTool(t, dir, "opendiff-resident", script)
				find := func([]string, string) string { return program }
				var tool Tool
				var err error
				if mode == "diff" {
					tool, err = ResolveDiff("FileMerge", "", "", find)
				} else {
					tool, err = ResolveMerge("FileMerge", "", "", find)
				}
				if err != nil {
					t.Fatal(err)
				}

				t.Cleanup(func() {
					if data, rerr := os.ReadFile(pidfile); rerr == nil {
						if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); perr == nil && pid > 0 {
							_ = syscall.Kill(pid, syscall.SIGKILL)
						}
					}
				})

				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if mode == "diff" {
					err = RunDiff(ctx, tool, vars)
				} else {
					err = RunMerge(ctx, tool, vars)
				}
				if err != nil {
					t.Fatalf("%s hung or failed while resident child stayed open: %v", mode, err)
				}

				pid := readPID(t, pidfile)
				if kerr := syscall.Kill(pid, 0); kerr != nil {
					t.Errorf("resident child %d already exited before cleanup (%v); test did not exercise an open background process", pid, kerr)
				}
				// Release the resident child cleanly via the gate.
				f, oerr := os.OpenFile(gate, os.O_WRONLY, 0)
				if oerr == nil {
					_, _ = f.WriteString("\n")
					_ = f.Close()
				}
			})
		}
	})
}
