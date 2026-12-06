package app

// Loopback-SSH test of the commit box's Options menu: over the disposable
// sshd the failing pre-commit hook on the server blocks the commit, Skip
// Hooks carries the commit past it, and Push After Commit publishes the
// branch to the server's bare remote — all of it verified on the server.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

func TestCommitOptionsSkipHooksAndPushLoopbackSSH(t *testing.T) {
	srv := startLoopbackForApp(t)
	dir := srv.InitRepo(t, "commit-options-ssh")
	bareDir := srv.InitBareRepo(t, "origin-commit-options")
	srv.RunGit(t, dir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, dir, "push", "-u", "origin", "main")
	srv.WriteFile(t, dir, "work.txt", []byte("work\n"))
	// The fixture pins hooks away; this repository needs its real hooks.
	srv.RunGit(t, dir, "config", "--unset", "core.hooksPath")
	srv.RunShell(t, "cat > "+git.ShellQuote(dir)+`/.git/hooks/pre-commit <<'HOOK'
#!/bin/sh
printf '%s\n' 'pre-commit refusing' >&2
exit 1
HOOK
chmod +x `+git.ShellQuote(dir)+`/.git/hooks/pre-commit`)

	repo := sshStoreRepo(t, srv, dir)
	h, rec := newRecordedCommitOptionsApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	h.drain()
	bareBefore := strings.TrimSpace(srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"))

	// The hook blocks the commit through the box: error in the UI, nothing
	// pushes, the server side never moves.
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "blocked work")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the failing pre-commit hook did not block the commit over SSH")
	} else if !strings.Contains(err.Error(), "pre-commit refusing") {
		t.Fatalf("the hook's output is missing from the error: %v", err)
	}

	// Skip Hooks ticks and the same draft commits; Push After Commit sends
	// it to the server's bare remote.
	toggleSkipHooks(t, h)
	togglePushAfterCommit(t, h)
	mustClick(t, h, "Commit and Push")
	h.drain()
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the skip-hooks commit with push failed: %v", err)
	}
	head := strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "HEAD"))
	if subject := strings.TrimSpace(srv.RunGit(t, dir, "log", "-1", "--format=%s")); subject != "blocked work" {
		t.Fatalf("the commit did not land on the server: HEAD %q", subject)
	}
	if got := strings.TrimSpace(srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("server bare refs/heads/main = %q, want the pushed %q (before %q) — the push behind the commit never ran", got, head, bareBefore)
	}
	pushes := pushInvocationArgs(rec)
	if len(pushes) != 1 {
		t.Fatalf("recorded %d pushes, want exactly one: %v", len(pushes), pushes)
	}
	for _, arg := range pushes[0] {
		if strings.HasPrefix(arg, "--force") {
			t.Fatalf("the push behind the commit forced: %q", strings.Join(pushes[0], " "))
		}
	}
	if got := h.app.changesView.skipHooks; got {
		t.Fatal("Skip Hooks did not clear after the successful commit")
	}
}
