package git_test

// The commit template and GPG signing main path on a configured Linux SSH
// host: the template is read and stripped on the server, and the fake gpg
// — the same POSIX sh script the local and loopback tests use — signs a
// commit there. Without a configured host the test skips as every
// TestConfiguredLinux* does.

import (
	"context"
	"strings"
	"testing"
	"time"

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

	// Non-regular targets (directory, FIFO) and oversized files (> 64 KiB)
	// fail fast on Ubuntu and Alpine/BusyBox alike.
	srv.RunShell(t, "mkdir -p "+git.ShellQuote(dir+"/tdir")+" && mkfifo "+git.ShellQuote(dir+"/tfifo"))
	srv.WriteFile(t, dir, "big.txt", []byte(strings.Repeat("x", (64<<10)+1)))
	for _, tc := range []struct {
		name string
		path string
	}{
		{"dir", "tdir"},
		{"fifo", "tfifo"},
		{"oversized", "big.txt"},
	} {
		srv.RunGit(t, dir, "config", "commit.template", tc.path)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		got, err := r.WithContext(ctx).CommitTemplateText()
		ctxErr := ctx.Err()
		cancel()
		if ctxErr != nil {
			t.Fatalf("Linux CommitTemplateText(%s) timed out: %v", tc.name, err)
		}
		if err == nil || got != "" {
			t.Fatalf("Linux CommitTemplateText(%s) = (len=%d, %v), want error and empty text", tc.name, len(got), err)
		}
	}

	// The fake gpg runs on the Linux host through sh: key listing, -S with
	// key, -S default key, and --no-gpg-sign over commit.gpgsign=true.
	bin := srv.TempDir(t, "csign-linux-bin")
	program := bin + "/fake gpg"
	logFile := bin + "/gpg.log"
	srv.WriteFile(t, bin, "fake gpg", []byte(commitSignFakeGPGScript(logFile, bin+"/gpg.fail")))
	srv.RunShell(t, "chmod 755 "+git.ShellQuote(program))
	srv.RunGit(t, dir, "config", "gpg.program", program)

	keys, err := r.GPGKeys()
	if err != nil {
		t.Fatalf("Linux GPGKeys: %v", err)
	}
	if len(keys) != 2 || keys[0].ID != commitSignKeyID || keys[0].Unusable || !keys[1].Unusable {
		t.Fatalf("Linux GPGKeys = %+v, want usable %s and expired %s", keys, commitSignKeyID, commitSignExpiredKeyID)
	}

	// 1. -S --gpg-sign=<key>
	srv.WriteFile(t, dir, "linux-one.txt", []byte("linux one\n"))
	srv.RunGit(t, dir, "add", "--", "linux-one.txt")
	if err := r.CommitWith("linux signed with key", false, git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID}); err != nil {
		t.Fatalf("Linux CommitWith(SignYes+key): %v", err)
	}
	if raw := srv.RunGit(t, dir, "cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the Linux commit carries no gpgsig header:\n%s", raw)
	}
	log := string(srv.ReadFile(t, bin, "gpg.log"))
	if !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("the Linux fake gpg invocations %q never name the chosen key", log)
	}

	// 2. -S (default key)
	srv.WriteFile(t, dir, "linux-two.txt", []byte("linux two\n"))
	srv.RunGit(t, dir, "add", "--", "linux-two.txt")
	if err := r.CommitWith("linux signed default", false, git.CommitOptions{Sign: git.CommitSignYes}); err != nil {
		t.Fatalf("Linux CommitWith(SignYes): %v", err)
	}
	if raw := srv.RunGit(t, dir, "cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the Linux default-key commit carries no gpgsig header:\n%s", raw)
	}

	// 3. --no-gpg-sign overrides commit.gpgsign=true.
	srv.RunGit(t, dir, "config", "commit.gpgsign", "true")
	if !r.CommitGPGSign() {
		t.Fatal("Linux CommitGPGSign = false, want true")
	}
	srv.WriteFile(t, dir, "linux-three.txt", []byte("linux three\n"))
	srv.RunGit(t, dir, "add", "--", "linux-three.txt")
	if err := r.CommitWith("linux unsigned override", false, git.CommitOptions{Sign: git.CommitSignNo}); err != nil {
		t.Fatalf("Linux CommitWith(SignNo): %v", err)
	}
	if raw := srv.RunGit(t, dir, "cat-file", "commit", "HEAD"); strings.Contains(raw, "gpgsig") {
		t.Fatalf("Linux CommitSignNo signed over commit.gpgsign=true:\n%s", raw)
	}
}
