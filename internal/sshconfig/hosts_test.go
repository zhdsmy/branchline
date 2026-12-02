package sshconfig

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantHosts(t *testing.T, path string, want ...string) {
	t.Helper()
	got, err := Hosts(path)
	if err != nil {
		t.Fatalf("Hosts: %v", err)
	}
	if len(want) == 0 {
		if len(got) != 0 {
			t.Fatalf("Hosts = %q, want none", got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Hosts = %q, want %q", got, want)
	}
}

// Host lines list their aliases in the order they first appear: lowercase
// and uppercase keywords, the = and = with spaces spellings, several
// patterns on one line, indentation, comments and empty lines skipped, and
// duplicates listed once.
func TestSSHConfigHostsBasics(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, `
# a comment

Host alpha beta
  gamma
host delta
HOST=epsilon
Host = zeta
  Host  alpha eta alpha
   # indented comment
Host	theta
`)
	wantHosts(t, cfg, "alpha", "beta", "delta", "epsilon", "zeta", "eta", "theta")
}

// Patterns that cannot name one host are skipped: wildcards, negations and
// whitespace inside double quotes; Host lines inside a Match block still
// count, as the reader keeps no state.
func TestSSHConfigHostsSkips(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, "Host *.example.com\n"+
		"Host !forbidden\n"+
		"Host \"two words\"\n"+
		"Host \"nb\u00a0sp\"\n"+
		"Host keep *.drop !also drop2* keep2\n"+
		"Match user ada\n"+
		"  Host inside-match\n"+
		"Host \"\"\n"+
		"Host \"quoted\"\n")
	wantHosts(t, cfg, "keep", "keep2", "inside-match", "quoted")
}

// Inline comments follow OpenSSH's token rule: an unquoted # at the start of
// an argument comments out the rest of a Host or Include line, while #
// inside quotes or inside a word stays part of the pattern.
func TestSSHConfigHostsInlineComments(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, filepath.Join(dir, "ok.conf"), "Host from-inc\n")
	writeConfig(t, filepath.Join(dir, "ignored.conf"), "Host from-comment\n")
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, `Host foo # bar
Host x #y z
Host = m1 # m2
Host #onlycomment
Host plain#hash d#e f
Host "#leading" "a # b" kept # dropped
Host ""#c
Include ok.conf # ignored.conf
`)
	wantHosts(t, cfg, "foo", "x", "m1", "plain#hash", "d#e", "f", "#leading", "kept", "#c", "from-inc")
}

// Include arguments sit in the listing where the Include line is: files
// expand sorted by name, several arguments on one line all expand, wildcards
// match, and an argument that matches nothing is silent.
func TestSSHConfigHostsIncludeOrder(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, `Host first
Include inc-b.conf inc-a.conf
Include glob-*.conf nothing-here-*
Host last
`)
	writeConfig(t, filepath.Join(dir, "inc-b.conf"), "Host bee\n")
	writeConfig(t, filepath.Join(dir, "inc-a.conf"), "Host aye\n")
	writeConfig(t, filepath.Join(dir, "glob-z.conf"), "Host zed\n")
	writeConfig(t, filepath.Join(dir, "glob-m.conf"), "Host em\n")
	wantHosts(t, cfg, "first", "bee", "aye", "em", "zed", "last")
}

// A relative Include counts from the directory of the main file — the way
// OpenSSH counts from ~/.ssh — even when the Include line itself sits in a
// file in a subdirectory: the grandchild next to the main file is read, not
// a same-named one beside the child.
func TestSSHConfigHostsIncludeBaseDir(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, "Include sub/child.conf\n")
	writeConfig(t, filepath.Join(dir, "sub", "child.conf"), "Include grandchild.conf\n")
	writeConfig(t, filepath.Join(dir, "grandchild.conf"), "Host correct\n")
	writeConfig(t, filepath.Join(dir, "sub", "grandchild.conf"), "Host wrong\n")
	wantHosts(t, cfg, "correct")
}

// A leading ~/ in an Include is the home directory.
func TestSSHConfigHostsIncludeHome(t *testing.T) {
	home := t.TempDir()
	dir := t.TempDir()
	t.Setenv("HOME", home)
	writeConfig(t, filepath.Join(home, "tilde.conf"), "Host from-home\n")
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, "Include ~/tilde.conf\n")
	wantHosts(t, cfg, "from-home")
}

// An Include cycle is cut: a file already on the reading path is not read
// again, so the aliases it holds still appear once.
func TestSSHConfigHostsIncludeCycle(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, "Host top\nInclude loop.conf\nHost bottom\n")
	writeConfig(t, filepath.Join(dir, "loop.conf"), "Include config loop.conf\nHost looped\n")
	wantHosts(t, cfg, "top", "looped", "bottom")
}

// Nesting stops at 16 levels of Include under the main file: a directly
// included file is level 1, and the chain here reaches level 16 through
// inc15 — still read — while inc16 at level 17 is not.
func TestSSHConfigHostsIncludeDepth(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i <= 17; i++ {
		body := fmt.Sprintf("Host level%d\n", i)
		if i < 17 {
			body += fmt.Sprintf("Include inc%d.conf\n", i+1)
		}
		writeConfig(t, filepath.Join(dir, fmt.Sprintf("inc%d.conf", i)), body)
	}
	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, "Include inc0.conf\n")
	got, err := Hosts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := make([]string, 0, 16)
	for i := 0; i <= 15; i++ {
		want = append(want, fmt.Sprintf("level%d", i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Hosts = %q, want %q", got, want)
	}
}

// A missing configuration file is an empty list without error.
func TestSSHConfigHostsMissing(t *testing.T) {
	got, err := Hosts(filepath.Join(t.TempDir(), "not-there"))
	if err != nil || len(got) != 0 {
		t.Fatalf("missing: %q %v", got, err)
	}
}

// An unreadable main file is an error, and an unreadable included file is
// skipped. Running as root nothing is unreadable, so this test skips.
func TestSSHConfigHostsUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: permission bits are not enforced")
	}
	dir := t.TempDir()
	blocked := filepath.Join(dir, "blocked")
	writeConfig(t, blocked, "Host never\n")
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(blocked, 0o644) }()
	if _, err := Hosts(blocked); err == nil {
		t.Fatal("an unreadable main file was no error")
	}

	cfg := filepath.Join(dir, "config")
	writeConfig(t, cfg, "Include blocked missing.conf\nHost kept\n")
	wantHosts(t, cfg, "kept")
}

// The reading bounds hold: a file is read only for its first mebibyte, at
// most 256 files are read, and at most 2000 aliases are listed.
func TestSSHConfigHostsBounds(t *testing.T) {
	dir := t.TempDir()

	big := filepath.Join(dir, "big")
	writeConfig(t, big, "Host good\nHost "+strings.Repeat("x", hostFileBytes)+"\nHost past-the-cut\n")
	got, err := Hosts(big)
	if err != nil {
		t.Fatal(err)
	}
	// The mebibyte cut can land inside the long line, so a truncated piece
	// of it may be listed; what lies wholly past the cut never is.
	if slices.Contains(got, "past-the-cut") {
		t.Fatal("a host past the first mebibyte was listed")
	}
	if len(got) == 0 || got[0] != "good" {
		t.Fatalf("Hosts[0] = %q, want good", got)
	}

	many := filepath.Join(dir, "many")
	var m strings.Builder
	for i := 0; i < 260; i++ {
		writeConfig(t, filepath.Join(dir, fmt.Sprintf("f%03d.conf", i)), fmt.Sprintf("Host file%d\n", i))
		fmt.Fprintf(&m, "Include f%03d.conf\n", i)
	}
	writeConfig(t, many, m.String())
	got, err = Hosts(many)
	if err != nil {
		t.Fatal(err)
	}
	// The main file counts as one of the 256 files, so 255 includes read.
	if len(got) != 255 {
		t.Fatalf("listed %d files' hosts, want 255", len(got))
	}
	if slices.Contains(got, "file255") || !slices.Contains(got, "file254") {
		t.Fatalf("the cut sits wrong: first %q last %q", got[0], got[len(got)-1])
	}

	aliases := filepath.Join(dir, "aliases")
	var a strings.Builder
	for i := 0; i < 2100; i++ {
		fmt.Fprintf(&a, "Host a%04d\n", i)
	}
	writeConfig(t, aliases, a.String())
	got, err = Hosts(aliases)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2000 || got[0] != "a0000" || got[1999] != "a1999" {
		t.Fatalf("listed %d aliases, first %q last in window %q", len(got), got[0], got[len(got)-1])
	}
}

// sshBinary finds the ssh of this machine or skips the tests that need a
// real one.
func sshBinary(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("ssh"); err == nil {
		return p
	}
	if st, err := os.Stat("/usr/bin/ssh"); err == nil && !st.IsDir() {
		return "/usr/bin/ssh"
	}
	t.Skip("no ssh program on this machine")
	return ""
}

// Resolve reads hostname, user and port out of ssh -G run against a
// temporary configuration, never touching the user's own.
func TestSSHConfigResolve(t *testing.T) {
	ssh := sshBinary(t)
	cfg := filepath.Join(t.TempDir(), "config")
	writeConfig(t, cfg, "Host devbox\n  HostName dev.example.com\n  User ada\n  Port 2207\n")
	host, err := Resolve(context.Background(), ssh, cfg, "devbox")
	if err != nil {
		t.Fatal(err)
	}
	if host.Alias != "devbox" || host.HostName != "dev.example.com" || host.User != "ada" || host.Port != 2207 {
		t.Fatalf("resolved %+v", host)
	}
}

// Without a user or a port in the output of ssh -G they stay empty and 22.
func TestSSHConfigResolveDefaults(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\nprintf 'hostname plain.example.com\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	host, err := Resolve(context.Background(), bin, "", "plain")
	if err != nil {
		t.Fatal(err)
	}
	if host.HostName != "plain.example.com" || host.User != "" || host.Port != 22 {
		t.Fatalf("resolved %+v", host)
	}
}

// An empty alias, one starting with - and one with whitespace never reach
// ssh: a recording stand-in proves it did not run.
func TestSSHConfigResolveRejectsAlias(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "trace")
	bin := filepath.Join(dir, "ssh")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + trace + "\nprintf 'hostname x\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"", "-oProxyCommand=x", "two words", "tab\ttab", "new\nline", "nbsp\u00a0space", "bell\x07bell"} {
		if _, err := Resolve(context.Background(), bin, "", alias); err == nil {
			t.Errorf("alias %q was accepted", alias)
		}
	}
	if _, err := os.Stat(trace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ssh ran for a rejected alias: %v", err)
	}
}

// A failing ssh -G answers with its standard error in the error.
func TestSSHConfigResolveFailure(t *testing.T) {
	ssh := sshBinary(t)
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	_, err := Resolve(context.Background(), ssh, missing, "devbox")
	if err == nil {
		t.Fatal("a missing config file resolved")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Can't open user config file") && !strings.Contains(msg, "missing") {
		t.Fatalf("the error lacks ssh's stderr: %v", err)
	}

	bin := filepath.Join(dir, "ssh")
	script := "#!/bin/sh\nprintf 'custom complaint\\n' >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(context.Background(), bin, "", "devbox"); err == nil || !strings.Contains(err.Error(), "custom complaint") {
		t.Fatalf("the stand-in's stderr was lost: %v", err)
	}
}

// A canceled context ends the resolve.
func TestSSHConfigResolveCanceled(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\nsleep 5\nprintf 'hostname x\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Resolve(ctx, bin, "", "devbox"); err == nil {
		t.Fatal("a canceled resolve returned a host")
	}
}

// A slow Match exec command inside the SSH configuration cannot hang Resolve
// past its deadline or leave its child process alive holding stdout/stderr
// open: canceling or timing out ends the entire process group promptly.
func TestSSHConfigResolveMatchExecTimeout(t *testing.T) {
	ssh := sshBinary(t)
	quote := func(p string) string {
		return "'" + strings.ReplaceAll(p, "'", `'"'"'`) + "'"
	}
	writeSlowConfig := func(dir string) (cfg, pidFile string) {
		cfg = filepath.Join(dir, "config")
		pidTmp := filepath.Join(dir, "child.pid.tmp")
		pidFile = filepath.Join(dir, "child.pid")
		cmd := fmt.Sprintf("echo $$ > %s && mv %s %s && exec sleep 60", quote(pidTmp), quote(pidTmp), quote(pidFile))
		writeConfig(t, cfg, "Host slowhost\n  HostName slow.example.com\n  User alice\n  Port 2222\n\nMatch exec \""+cmd+"\"\n  User bob\n")
		return cfg, pidFile
	}
	readPID := func(path string) (int, bool) {
		data, err := os.ReadFile(path)
		if err != nil {
			return 0, false
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		return pid, err == nil && pid > 0
	}
	assertGone := func(t *testing.T, pid int) {
		t.Helper()
		proc, err := os.FindProcess(pid)
		if err != nil {
			return
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if proc.Signal(syscall.Signal(0)) != nil {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("Match exec child process %d is still alive after Resolve ended", pid)
	}

	t.Run("active child killed on cancel", func(t *testing.T) {
		cfg, pidFile := writeSlowConfig(t.TempDir())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		done := make(chan error, 1)
		go func() {
			_, err := Resolve(ctx, ssh, cfg, "slowhost")
			done <- err
		}()

		var pid int
		waitDeadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(waitDeadline) {
			if p, ok := readPID(pidFile); ok {
				pid = p
				break
			}
			select {
			case err := <-done:
				t.Fatalf("Resolve ended before Match exec started: %v", err)
			default:
			}
			time.Sleep(10 * time.Millisecond)
		}
		if pid == 0 {
			t.Fatal("Match exec child never wrote its pid file")
		}
		t.Cleanup(func() {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		})

		canceledAt := time.Now()
		cancel()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Resolve succeeded after cancel")
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Resolve err = %v, want context.Canceled", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("Resolve hung for %v after cancel; Match exec child %d still holding pipes", time.Since(canceledAt).Round(time.Millisecond), pid)
		}
		assertGone(t, pid)
	})

	t.Run("short deadline ends promptly", func(t *testing.T) {
		cfg, pidFile := writeSlowConfig(t.TempDir())
		t.Cleanup(func() {
			if pid, ok := readPID(pidFile); ok {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
				}
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		started := time.Now()
		done := make(chan error, 1)
		go func() {
			_, err := Resolve(ctx, ssh, cfg, "slowhost")
			done <- err
		}()

		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Resolve err = %v, want context.DeadlineExceeded", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("Resolve did not return within %v on a 200ms deadline", time.Since(started).Round(time.Millisecond))
		}
		if pid, ok := readPID(pidFile); ok {
			assertGone(t, pid)
		}
	})
}
