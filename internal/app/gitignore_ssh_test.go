package app

// The Ignore submenu and the Add .gitignore Template dialog over a real
// SSH connection: the writes land in the server repository's .gitignore
// byte for byte, nothing is staged there, and the ignored files leave the
// change list. Every server-side assertion reads the repository through a
// second SSH channel.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// Over a real loopback SSH connection, choosing a rule of the Ignore
// submenu appends it to the server repository's .gitignore — never staging
// it — and the file leaves the Unstaged list; adding the Go template
// through the dialog appends its rules the same way.
func TestGitignoreMenuAndTemplateLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "gen.out", []byte("generated\n"))
	srv.WriteFile(t, repo.Path, "coverage.txt", []byte("coverage\n"))
	srv.WriteFile(t, repo.Path, "notes.txt", []byte("plain\n"))

	h := newTestApp(t, repo)
	openSSHRepoInApp(t, h, repo)

	// The Ignore submenu of the server's untracked file: the extension
	// rule lands in the server's .gitignore, and the file is gone from the
	// change list.
	chooseIgnoreRule(t, h, "Unstaged gen.out", "*.out")
	h.ui.Frame()

	if got := string(srv.ReadFile(t, repo.Path, ".gitignore")); got != "*.out\n" {
		t.Fatalf("server .gitignore = %q, want exactly *.out", got)
	}
	if staged := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf("server .gitignore is staged: %q", staged)
	}
	if h.ui.HasText("Unstaged gen.out") {
		t.Fatalf("the ignored file still lists over SSH; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged coverage.txt") {
		t.Fatalf("the file the rule does not cover vanished too; texts=%q", h.ui.Texts())
	}
	if !hasToastAccessNode(h.ui, "Added *.out to .gitignore") {
		t.Fatalf("the added toast is missing over SSH; texts=%q", h.ui.Texts())
	}

	// The template dialog over SSH: the count reads the server's untracked
	// files, and Add appends the rules on the server.
	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDGitignoreTemplate)
	h.ui.Frame()
	if !gitignoreTemplateStateOf(h).open {
		t.Fatalf("the template dialog did not open over SSH; texts=%q", h.ui.Texts())
	}
	selectGitignoreTemplate(t, h, "Go")
	// coverage.txt is the one untracked file the Go rules cover now: gen.out
	// is already ignored and lists nowhere, notes.txt matches nothing.
	if !h.ui.HasText("Ignores 1 untracked file.") {
		t.Fatalf("the server count is missing or wrong; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add")
	h.drain()
	h.ui.Frame()

	serverContent := string(srv.ReadFile(t, repo.Path, ".gitignore"))
	for _, want := range []string{"*.out\n", "*.exe\n", "coverage.txt\n", "vendor/\n", "go.work\n"} {
		if !strings.Contains(serverContent, want) {
			t.Errorf("server .gitignore misses %q: %q", want, serverContent)
		}
	}
	if staged := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf("server .gitignore is staged after the template: %q", staged)
	}
	if h.ui.HasText("Unstaged coverage.txt") {
		t.Fatalf("coverage.txt still lists after the template over SSH; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged notes.txt") {
		t.Fatalf("notes.txt vanished with the ignored files; texts=%q", h.ui.Texts())
	}

	// git check-ignore on the server agrees: the two covered files ignore.
	ignored := srv.RunShell(t, "cd "+git.ShellQuote(repo.Path)+` && git check-ignore -- gen.out coverage.txt notes.txt 2>/dev/null | sort | tr '\n' ' ' || true`)
	if strings.Contains(ignored, "notes.txt") || !strings.Contains(ignored, "gen.out") || !strings.Contains(ignored, "coverage.txt") {
		t.Fatalf("server check-ignore = %q, want gen.out and coverage.txt only", ignored)
	}
}

// Over SSH a byte-exact .gitignore round trip: the file already on the
// server keeps every byte — CRLF endings, no trailing newline — and the
// new lines follow its own line endings.
func TestGitignorePreservesServerBytesLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, ".gitignore", []byte("*.log\r\n"))
	srv.WriteFile(t, repo.Path, "gen.out", []byte("generated\n"))

	h := newTestApp(t, repo)
	openSSHRepoInApp(t, h, repo)

	chooseIgnoreRule(t, h, "Unstaged gen.out", "*.out")

	if got := string(srv.ReadFile(t, repo.Path, ".gitignore")); got != "*.log\r\n*.out\r\n" {
		t.Fatalf("server .gitignore = %q, want the CRLF bytes preserved", got)
	}

	// A file with no trailing newline gains exactly one before the new rule.
	srv.WriteFile(t, repo.Path, ".gitignore", []byte("*.out"))
	srv.WriteFile(t, repo.Path, "trace.exe", []byte("binary\n"))
	h.app.session.Reload()
	h.drain()
	chooseIgnoreRule(t, h, "Unstaged trace.exe", "*.exe")
	if got := string(srv.ReadFile(t, repo.Path, ".gitignore")); got != "*.out\n*.exe\n" {
		t.Fatalf("server .gitignore without trailing newline = %q, want one filled", got)
	}
}
