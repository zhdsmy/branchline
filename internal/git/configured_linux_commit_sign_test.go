package git_test

// The commit template and GPG signing main path on a configured Linux SSH
// host: the template is read and stripped on the server, and the fake gpg
// — the same POSIX sh script the local and loopback tests use — signs a
// commit there. Without a configured host the test skips as every
// TestConfiguredLinux* does.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

func TestConfiguredLinuxCommitSign(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	dir := srv.InitRepo(t, "csign-linux")
	r := srv.Repo(t, dir)

	// The template is the server's file, stripped where git runs.
	srv.WriteFile(t, dir, "template.txt", []byte("# server comment\nlinux subject\n\n# tail comment\n\n"))
	srv.RunGit(t, dir, "config", "commit.template", "template.txt")
	text, err := r.CommitTemplateText()
	if err != nil {
		t.Fatalf("Linux CommitTemplateText: %v", err)
	}
	if want := "linux subject"; text != want {
		t.Fatalf("Linux processed template = %q, want %q", text, want)
	}

	// The fake gpg runs on the Linux host through sh.
	bin := srv.TempDir(t, "csign-linux-bin")
	program := bin + "/fake gpg"
	logFile := bin + "/gpg.log"
	srv.WriteFile(t, bin, "fake gpg", []byte(commitSignFakeGPGScript(logFile, bin+"/gpg.fail")))
	srv.RunShell(t, "chmod 755 "+git.ShellQuote(program))
	srv.RunGit(t, dir, "config", "gpg.program", program)

	srv.WriteFile(t, dir, "linux-one.txt", []byte("linux one\n"))
	srv.RunGit(t, dir, "add", "--", "linux-one.txt")
	if err := r.CommitWith("linux signed", false, git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID}); err != nil {
		t.Fatalf("Linux CommitWith: %v", err)
	}
	if raw := srv.RunGit(t, dir, "cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the Linux commit carries no gpgsig header:\n%s", raw)
	}
	log := string(srv.ReadFile(t, bin, "gpg.log"))
	if !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("the Linux fake gpg invocations %q never name the chosen key", log)
	}
}
