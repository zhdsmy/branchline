package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// linuxCheckoutTreeState fingerprints the repository on the server: its HEAD
// hash and branch line, every reference with its object, the index entries,
// and the hash of every working tree file. A Cancel that truly writes
// nothing leaves two captures byte-identical.
func linuxCheckoutTreeState(t *testing.T, srv *sshtest.Target, repoDir string) string {
	t.Helper()
	q := git.ShellQuote(repoDir)
	return srv.RunShell(t, "cd "+q+" && export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C\n"+
		"printf 'head=%s sym=%s\\n' \"$(git rev-parse HEAD)\" \"$(git symbolic-ref -q HEAD || printf detached)\"\n"+
		"printf '%s\\n' '--refs--'\n"+
		"git for-each-ref\n"+
		"printf '%s\\n' '--index--'\n"+
		"git ls-files --stage\n"+
		"printf '%s\\n' '--worktree--'\n"+
		"find . -path ./.git -prune -o -type f -print | LC_ALL=C sort | xargs sha256sum\n")
}

// linuxCheckoutAssertDetached verifies on the server that HEAD is detached at
// exactly the wanted commit: rev-parse names it and symbolic-ref exits 1.
func linuxCheckoutAssertDetached(t *testing.T, srv *sshtest.Target, repoDir, wantHash string) {
	t.Helper()
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD")); got != wantHash {
		t.Fatalf("server HEAD = %q, want %q", got, wantHash)
	}
	probe := srv.RunShell(t, "cd "+git.ShellQuote(repoDir)+" && GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git symbolic-ref -q HEAD >/dev/null 2>&1; echo rc=$?")
	if !strings.Contains(probe, "rc=1") {
		t.Fatalf("server symbolic-ref probe = %q, want rc=1 (detached)", probe)
	}
}

// linuxCheckoutAssertOnBranch verifies on the server that HEAD is the wanted
// commit with the wanted branch checked out.
func linuxCheckoutAssertOnBranch(t *testing.T, srv *sshtest.Target, repoDir, branch, wantHash string) {
	t.Helper()
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD")); got != wantHash {
		t.Fatalf("server HEAD = %q, want %q", got, wantHash)
	}
	if got := srv.RunGit(t, repoDir, "symbolic-ref", "--short", "HEAD"); got != branch {
		t.Fatalf("server branch = %q, want %q", got, branch)
	}
}

// Checkout Commit on a configured Linux SSH container (sshlab): canceling the
// dialog leaves the server's HEAD, references, index and working tree
// byte-identical, while confirming detaches HEAD at the target commit with
// the working tree following it; a checkout that would overwrite a local
// modification is refused with every byte intact, and succeeds once the
// conflict is resolved on the server. Every server-side assertion reads the
// repository through a second SSH channel.
func TestConfiguredLinuxCheckoutCommit(t *testing.T) {
	t.Run("confirm", func(t *testing.T) {
		// Canceling the Checkout Commit dialog writes nothing on the server;
		// confirming it afterwards detaches HEAD at the target commit, the
		// working tree bytes follow the commit, the branches stay put, and
		// the reloaded snapshot reads detached.
		repo, srv := configuredLinuxRepo(t)
		c1 := remoteCommitFile(t, srv, repo.Path, "f.txt", "v1\n", "f version v1")
		remoteCommitFile(t, srv, repo.Path, "f.txt", "v2\n", "f version v2")

		h := newTestApp(t)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}
		mustClick(t, h, "History")
		h.ui.Frame()

		before := linuxCheckoutTreeState(t, srv, repo.Path)
		refsBefore := srv.RunGit(t, repo.Path, "for-each-ref", "refs/heads")
		openCheckoutModal(t, h, c1, "f version v1")
		if err := h.ui.Click("Cancel"); err != nil {
			t.Fatalf("click Cancel: %v", err)
		}
		h.ui.Frame()
		if hasExactText(h.ui, "Checkout Commit") {
			t.Fatal("checkout dialog still open after Cancel")
		}
		if got := linuxCheckoutTreeState(t, srv, repo.Path); got != before {
			t.Fatalf("Cancel changed the server repository:\nbefore:\n%s\nafter:\n%s", before, got)
		}

		openCheckoutModal(t, h, c1, "f version v1")
		if err := h.ui.Click("Confirm Checkout Commit"); err != nil {
			t.Fatalf("click Confirm Checkout Commit: %v", err)
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("Linux SSH checkout failed: %v", err)
		}

		linuxCheckoutAssertDetached(t, srv, repo.Path, c1)
		if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "v1\n" {
			t.Fatalf("server f.txt after checkout = %q, want v1", string(got))
		}
		// main keeps pointing at the tip commit: the checkout moved HEAD alone.
		if refsAfter := srv.RunGit(t, repo.Path, "for-each-ref", "refs/heads"); refsAfter != refsBefore {
			t.Fatalf("server branch references changed while detaching HEAD:\nbefore=%q\nafter=%q", refsBefore, refsAfter)
		}
		if got := h.app.session.Snapshot().Status.Branch; got != "" {
			t.Fatalf("snapshot branch = %q, want detached", got)
		}
		if got := h.app.session.Snapshot().Status.Head; got != c1 {
			t.Fatalf("snapshot HEAD = %q, want %q", got, c1)
		}
		if row, ok := h.ui.Access("main"); ok && row.Selected {
			t.Fatal("sidebar still selects main while HEAD is detached")
		}
		if !h.ui.HasText("HEAD") {
			t.Fatalf("missing detached HEAD badge; texts=%q", h.ui.Texts())
		}
		if h.ui.HasText("HEAD → main") {
			t.Fatal("attached HEAD → main badge rendered while detached")
		}
	})

	t.Run("refused", func(t *testing.T) {
		// Checking out a commit whose version of a locally modified file
		// differs opens the blocked dialog on the server repository instead
		// of an error banner. Canceling it keeps HEAD and the branch where
		// they were with every byte of the local modification intact; once
		// the conflicting edit is reverted on the server, the same checkout
		// detaches at the target.
		repo, srv := configuredLinuxRepo(t)
		c1 := remoteCommitFile(t, srv, repo.Path, "f.txt", "v1\n", "f version v1")
		remoteCommitFile(t, srv, repo.Path, "f.txt", "v2\n", "f version v2")
		head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
		srv.WriteFile(t, repo.Path, "f.txt", []byte("local edits\n"))

		h := newTestApp(t)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}
		mustClick(t, h, "History")
		h.ui.Frame()

		openCheckoutModal(t, h, c1, "f version v1")
		if err := h.ui.Click("Confirm Checkout Commit"); err != nil {
			t.Fatalf("click Confirm Checkout Commit: %v", err)
		}
		h.drain()

		// The dialog opens with the file in the way, instead of an error banner.
		assertCheckoutBlockedPanel(t, h, shortTagHash(c1), []string{"f.txt"}, nil)
		cancelCheckoutBlocked(t, h)
		h.drain()

		linuxCheckoutAssertOnBranch(t, srv, repo.Path, "main", head)
		if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "local edits\n" {
			t.Fatalf("server f.txt after the canceled checkout = %q, want the local edits intact", string(got))
		}
		if got := h.app.session.Snapshot().Status.Branch; got != "main" {
			t.Fatalf("snapshot branch after the canceled checkout = %q, want main", got)
		}

		// Once the user discards the conflicting edit themselves, the same
		// checkout detaches at the target.
		srv.RunGit(t, repo.Path, "checkout", "--", "f.txt")
		openCheckoutModal(t, h, c1, "f version v1")
		if err := h.ui.Click("Confirm Checkout Commit"); err != nil {
			t.Fatalf("click Confirm Checkout Commit again: %v", err)
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("Linux SSH checkout after resolving the conflict failed: %v", err)
		}
		linuxCheckoutAssertDetached(t, srv, repo.Path, c1)
		if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "v1\n" {
			t.Fatalf("server f.txt after checkout = %q, want v1", string(got))
		}
	})
}
