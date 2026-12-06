package git_test

// The .gitignore write path on the configured Linux targets: WriteFile and
// ReadFile carry the bytes across the SSH connection exactly — CRLF line
// endings, a missing final newline — and the rules IgnoreRules generates
// for names with brackets and spaces stand up to the server's own git
// check-ignore.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

func TestConfiguredLinuxGitignore(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	workDir := srv.InitRepo(t, "gitignore")
	repo := srv.Repo(t, workDir)

	version, err := repo.Version()
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	t.Logf("remote git: %s", version)

	// checkRemote answers the server's own git check-ignore for path: exit
	// 0 names it ignored, exit 1 not.
	checkRemote := func(path string) bool {
		t.Helper()
		q := git.ShellQuote
		out := srv.RunShell(t, "cd "+q(workDir)+" && export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C; if git check-ignore -- "+q(path)+" >/dev/null 2>&1; then echo ignored; else echo free; fi")
		switch strings.TrimSpace(out) {
		case "ignored":
			return true
		case "free":
			return false
		default:
			t.Fatalf("unexpected probe output %q for %q", out, path)
			return false
		}
	}

	// A CRLF file with no trailing newline gains exactly one newline before
	// the new rule, the new line itself follows the file's CRLF endings,
	// and the bytes already in the file never move.
	srv.WriteFile(t, workDir, ".gitignore", []byte("*.log\r\nbuild/\r\n"))
	n, err := repo.AddToGitignore("out/\n")
	if err != nil || n != 1 {
		t.Fatalf("AddToGitignore CRLF: %d, err %v", n, err)
	}
	if got := string(srv.ReadFile(t, workDir, ".gitignore")); got != "*.log\r\nbuild/\r\nout/\r\n" {
		t.Fatalf("CRLF .gitignore = %q, want CRLF throughout", got)
	}

	srv.WriteFile(t, workDir, ".gitignore", []byte("*.log"))
	if n, err := repo.AddToGitignore("out/\n"); err != nil || n != 1 {
		t.Fatalf("AddToGitignore without trailing newline: %d, err %v", n, err)
	}
	if got := string(srv.ReadFile(t, workDir, ".gitignore")); got != "*.log\nout/\n" {
		t.Fatalf("unterminated .gitignore = %q, want one newline filled", got)
	}

	// The write never stages the file: the server's index stays empty of
	// .gitignore however often rules go in.
	if staged := srv.RunGit(t, workDir, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf(".gitignore staged on the server: %q", staged)
	}

	// A name with a bracket and a space: the exact file rule stands on the
	// server, while the lookalike the glob would catch without the escaping
	// stays free.
	srv.WriteFile(t, workDir, ".gitignore", nil)
	srv.WriteFile(t, workDir, "a[1] x.log", []byte("x\n"))
	srv.WriteFile(t, workDir, "a1 x.log", []byte("x\n"))
	rules := git.IgnoreRules("a[1] x.log")
	if len(rules) < 2 {
		t.Fatalf("IgnoreRules of a[1] x.log = %+v, want at least file and extension", rules)
	}
	if n, err := repo.AddToGitignore(rules[0].Pattern); err != nil || n != 1 {
		t.Fatalf("AddToGitignore of the bracketed rule: %d, err %v, want 1", n, err)
	}
	if !checkRemote("a[1] x.log") {
		t.Error("the server's check-ignore does not ignore a[1] x.log under its own rule")
	}
	if checkRemote("a1 x.log") {
		t.Error("the server's check-ignore ignores the unescaped lookalike a1 x.log")
	}

	// A name ending in a space keeps its escaped trailing space through
	// AddToGitignore on the server.
	srv.WriteFile(t, workDir, ".gitignore", nil)
	srv.WriteFile(t, workDir, "trail.txt ", []byte("x\n"))
	srv.WriteFile(t, workDir, "trail.txt", []byte("x\n"))
	trailRules := git.IgnoreRules("trail.txt ")
	if len(trailRules) < 2 {
		t.Fatalf("IgnoreRules of trail.txt  = %+v, want file and extension", trailRules)
	}
	if n, err := repo.AddToGitignore(trailRules[0].Pattern); err != nil || n != 1 {
		t.Fatalf("AddToGitignore of trailing-space rule: %d, err %v, want 1", n, err)
	}
	if !checkRemote("trail.txt ") {
		t.Error("the server's check-ignore does not ignore trail.txt  under its escaped rule")
	}
	if checkRemote("trail.txt") {
		t.Error("the server's check-ignore ignores trail.txt under the trailing-space rule")
	}
	if staged := srv.RunGit(t, workDir, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf(".gitignore staged on the server after the rules: %q", staged)
	}
}
