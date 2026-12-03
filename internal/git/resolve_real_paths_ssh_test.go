package git_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// resolveCountingSSH writes an ssh wrapper that appends one line per
// invocation to logFile and then delegates to the loopback target's own ssh
// program, so a test can count how many remote commands an operation ran.
func resolveCountingSSH(t *testing.T, srv *sshtest.Target, logFile string) string {
	t.Helper()
	wrapper := filepath.Join(t.TempDir(), "ssh-counting")
	script := "#!/bin/sh\n" +
		"printf x >> " + git.ShellQuote(logFile) + "\n" +
		"exec " + git.ShellQuote(srv.SSHProgram()) + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatalf("write counting ssh wrapper: %v", err)
	}
	return wrapper
}

func resolveCountSSH(t *testing.T, logFile string) int {
	t.Helper()
	data, err := os.ReadFile(logFile)
	if errors.Is(err, os.ErrNotExist) {
		// Nothing ever invoked the wrapper: zero remote commands.
		return 0
	}
	if err != nil {
		t.Fatalf("read ssh count log: %v", err)
	}
	return len(strings.TrimRight(string(data), "\n"))
}

// resolveServerFixture builds the resolution's tree on the server and
// answers the physical spelling of its root as the server resolves it: the
// root of a loopback target is itself reached through links on macOS.
func resolveServerFixture(t *testing.T, srv *sshtest.Target) (real, link string) {
	t.Helper()
	parent := srv.TempDir(t, "resolve")
	real = parent + "/real"
	srv.RunShell(t, "mkdir -p -- "+
		git.ShellQuote(real+"/alpha")+" "+
		git.ShellQuote(real+"/space dir")+" "+
		git.ShellQuote(real+"/café")+" "+
		git.ShellQuote(real+"/trail\n")+" "+
		git.ShellQuote(real+"/-leading"))
	srv.RunShell(t, "printf x > "+git.ShellQuote(real+"/plain-file"))
	link = parent + "/link"
	srv.RunShell(t, "ln -s "+git.ShellQuote(real)+" "+git.ShellQuote(link))
	t.Cleanup(func() {
		srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
	})
	real = strings.TrimSpace(srv.RunShell(t, "cd "+git.ShellQuote(real)+" && pwd -P"))
	return real, link
}

// Over a real loopback SSH connection the resolution answers in one remote
// command: paths through the server's symbolic link come back at their
// physical spelling, already-physical paths come back unchanged, difficult
// names survive whole — a trailing newline among them — and missing paths
// and plain files are left out without error.
func TestResolveRealPathsLoopbackSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	real, link := resolveServerFixture(t, srv)

	paths := []string{
		link + "/alpha",
		link + "/space dir",
		link + "/café",
		link + "/trail\n",
		link + "/-leading",
		real + "/alpha",
		real + "/missing",
		real + "/plain-file",
		"",
	}
	got, err := git.ResolveRealPaths(context.Background(), srv.Executor(t, "/"), paths)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	want := map[string]string{
		link + "/alpha":     real + "/alpha",
		link + "/space dir": real + "/space dir",
		link + "/café":      real + "/café",
		link + "/trail\n":   real + "/trail\n",
		link + "/-leading":  real + "/-leading",
		real + "/alpha":     real + "/alpha",
	}
	if len(got) != len(want) {
		t.Fatalf("resolved %d paths %+v, want %d %+v", len(got), got, len(want), want)
	}
	for p, w := range want {
		if got[p] != w {
			t.Fatalf("real path of %q = %q, want %q", p, got[p], w)
		}
	}
	for _, p := range []string{real + "/missing", real + "/plain-file", ""} {
		if _, ok := got[p]; ok {
			t.Fatalf("unresolvable path %q resolved to %q", p, got[p])
		}
	}

	// A canceled context ends the resolution with the context's error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := git.ResolveRealPaths(ctx, srv.Executor(t, "/"), []string{real + "/alpha"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled resolution: %v, want context.Canceled", err)
	}
}

// Resolving nothing runs no remote command at all: the ssh process count of
// an empty input stays zero.
func TestResolveRealPathsLoopbackSSHEmptyRunsNothing(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	logFile := filepath.Join(t.TempDir(), "ssh-count.log")
	ex := srv.Executor(t, "/")
	ex.SSH = resolveCountingSSH(t, srv, logFile)

	got, err := git.ResolveRealPaths(context.Background(), ex, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty input: %+v %v, want an empty result without error", got, err)
	}
	got, err = git.ResolveRealPaths(context.Background(), ex, []string{"", ""})
	if err != nil || len(got) != 0 {
		t.Fatalf("blank-path input: %+v %v, want an empty result without error", got, err)
	}
	if n := resolveCountSSH(t, logFile); n != 0 {
		t.Fatalf("empty/blank inputs ran %d remote commands, want 0", n)
	}
}

// More than one batch of paths resolves over several remote commands — one
// per batch — with every input present in the merged result.
func TestResolveRealPathsLoopbackSSHBatches(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	parent := srv.TempDir(t, "resolvebatch")
	const count = 205
	var build strings.Builder
	build.WriteString("mkdir -p")
	var paths []string
	for i := 0; i < count; i++ {
		p := parent + "/d" + strconv.Itoa(i)
		paths = append(paths, p)
		build.WriteString(" " + git.ShellQuote(p))
	}
	srv.RunShell(t, build.String())
	realParent := strings.TrimSpace(srv.RunShell(t, "cd "+git.ShellQuote(parent)+" && pwd -P"))

	logFile := filepath.Join(t.TempDir(), "ssh-count.log")
	ex := srv.Executor(t, "/")
	ex.SSH = resolveCountingSSH(t, srv, logFile)

	got, err := git.ResolveRealPaths(context.Background(), ex, paths)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(got) != count {
		t.Fatalf("resolved %d of %d paths", len(got), count)
	}
	for _, p := range paths {
		base := p[len(parent):]
		if got[p] != realParent+base {
			t.Fatalf("real path of %q = %q, want %q", p, got[p], realParent+base)
		}
	}
	if n := resolveCountSSH(t, logFile); n != 2 {
		t.Fatalf("%d paths ran %d remote commands, want 2 (batches of at most 200)", count, n)
	}
}

// On the configured Linux host (sshlab) the resolution follows the server's
// symbolic links exactly as on loopback, dash and BusyBox shells alike,
// including dash-led names, trailing newlines, tilde home, and blank paths.
func TestConfiguredLinuxResolveRealPaths(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	real, link := resolveServerFixture(t, srv)
	wantHome := strings.TrimSpace(srv.RunShell(t, "cd -P ~ && pwd -P"))
	if !strings.HasPrefix(wantHome, "/") {
		t.Fatalf("unexpected remote home physical path %q", wantHome)
	}

	paths := []string{
		link + "/alpha",
		link + "/space dir",
		link + "/café",
		link + "/trail\n",
		link + "/-leading",
		real + "/alpha",
		"~",
		"-no-such-dash-path",
		real + "/missing",
		real + "/plain-file",
		"",
	}
	got, err := git.ResolveRealPaths(context.Background(), srv.Executor(t, "/"), paths)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	want := map[string]string{
		link + "/alpha":     real + "/alpha",
		link + "/space dir": real + "/space dir",
		link + "/café":      real + "/café",
		link + "/trail\n":   real + "/trail\n",
		link + "/-leading":  real + "/-leading",
		real + "/alpha":     real + "/alpha",
		"~":                 wantHome,
	}
	if len(got) != len(want) {
		t.Fatalf("resolved %d paths %+v, want %d %+v", len(got), got, len(want), want)
	}
	for p, w := range want {
		if got[p] != w {
			t.Fatalf("real path of %q = %q, want %q", p, got[p], w)
		}
	}
	for _, p := range []string{"-no-such-dash-path", real + "/missing", real + "/plain-file", ""} {
		if _, ok := got[p]; ok {
			t.Fatalf("unresolvable path %q resolved to %q", p, got[p])
		}
	}
}
