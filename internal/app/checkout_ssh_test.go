package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// cbsshFixture builds the checkout-blocked fixture on the server: shared.txt
// differs on feature in line six and carries the local edit of edit on main,
// so checking feature out refuses to overwrite it.
func cbsshFixture(t *testing.T, srv *sshtest.Target, repoDir, edit string) {
	t.Helper()
	srv.WriteFile(t, repoDir, "shared.txt", []byte("l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n"))
	srv.RunGit(t, repoDir, "add", "--", "shared.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "shared base")
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.WriteFile(t, repoDir, "shared.txt", []byte("l1\nl2\nl3\nl4\nl5\nfeature-l6\nl7\nl8\n"))
	srv.RunGit(t, repoDir, "add", "--", "shared.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature edits line six")
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	srv.WriteFile(t, repoDir, "shared.txt", []byte(edit))
}

// Over a real loopback SSH connection, a blocked checkout confirmed with
// Stash and Checkout switches the server repository to the branch and holds
// the local edit in the stash list when reapplying it conflicts: the stash
// entry carries exactly the bytes the user had, and the unmerged index
// entries show why the entry was kept.
func TestCheckoutBlockedLoopbackSSHStashAndCheckout(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	// The local edit touches line six as well as line one, so reapplying it
	// over feature's line six collides and the changes stay stashed.
	dirty := "dirty-l1\nl2\nl3\nl4\nl5\ndirty-l6\nl7\nl8\n"
	cbsshFixture(t, srv, repo.Path, dirty)

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("server branch after the blocked checkout = %q, want main — nothing moved yet", got)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "stash", "list")); out != "" {
		t.Fatalf("server stash list before the checkout = %q, want empty", out)
	}

	clickStashAndCheckout(t, h)

	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("server branch after stash and checkout = %q, want feature", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "shared.txt")); !strings.Contains(got, "feature-l6") {
		t.Fatalf("server shared.txt = %q, want the checkout's line six in it", got)
	}
	// The reapply collided on line six: the entry stays in the server's stash
	// list with exactly the bytes the user had on main — compared byte for
	// byte through the untrimmed shell oracle, because the file ends in a
	// newline — and the unmerged index entries of the conflicted reapply are
	// there to show why it stayed.
	stashList := strings.TrimSpace(srv.RunGit(t, repo.Path, "stash", "list"))
	if stashList == "" || len(strings.Split(stashList, "\n")) != 1 {
		t.Fatalf("server stash list after conflicted reapply = %q, want exactly 1 entry", stashList)
	}
	stashBytes := srv.RunShell(t, "GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+
		git.ShellQuote(repo.Path)+" show refs/stash:shared.txt")
	if stashBytes != dirty {
		t.Fatalf("server stash entry shared.txt = %q, want exactly the saved edit %q", stashBytes, dirty)
	}
	if unmerged := srv.RunGit(t, repo.Path, "ls-files", "-u", "--", "shared.txt"); strings.TrimSpace(unmerged) == "" {
		t.Fatalf("server ls-files -u of shared.txt is empty although the reapply conflicted; stash=%q",
			srv.RunGit(t, repo.Path, "stash", "list"))
	}
	// The dialog is closed and the failure of the reapply surfaces as the
	// action error, telling the user the changes are still stashed.
	if hasExactText(h.ui, "Local Changes Would Be Overwritten") {
		t.Fatalf("checkout-blocked dialog still open; texts=%q", h.ui.Texts())
	}
	if err := h.app.session.ActionErr(); err == nil || !strings.Contains(err.Error(), "could not be fully restored") {
		t.Fatalf("action error after the conflicted reapply = %v, want it to say the changes remain stashed", err)
	}
}

// Over a real loopback SSH connection, a blocked checkout confirmed with
// Stash and Checkout when the local edit does not collide with the target
// branch switches to the branch, reapplies the edit cleanly into the server
// working tree, and drops the temporary stash entry.
func TestCheckoutBlockedLoopbackSSHStashAndCheckoutCleanReapply(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	// Only line one is modified on main while feature modifies line six, so
	// reapplying the stashed edit over feature succeeds cleanly and drops the
	// stash entry.
	cbsshFixture(t, srv, repo.Path, "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("server branch after the blocked checkout = %q, want main — nothing moved yet", got)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "stash", "list")); out != "" {
		t.Fatalf("server stash list before the checkout = %q, want empty", out)
	}

	clickStashAndCheckout(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH clean stash and checkout failed: %v", err)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("server branch after clean stash and checkout = %q, want feature", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "shared.txt")); got != "dirty-l1\nl2\nl3\nl4\nl5\nfeature-l6\nl7\nl8\n" {
		t.Fatalf("server shared.txt = %q, want the reapplied line one over feature's line six", got)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "stash", "list")); out != "" {
		t.Fatalf("server stash list after clean reapply = %q, want empty", out)
	}
	syncRef := strings.TrimSpace(srv.RunShell(t,
		"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(repo.Path)+
			" show-ref --verify --quiet refs/worktree/branchline-sync-stash && printf present || printf absent"))
	if syncRef != "absent" {
		t.Fatalf("temporary sync stash ref still present on server after clean reapply: %q", syncRef)
	}
	assertNoCheckoutBlockedPanel(t, h)
}

// Over a real loopback SSH connection, canceling a blocked checkout leaves
// HEAD, the branch, and every byte on the server untouched; confirming
// Discard and Checkout switches the server repository to the branch, drops
// the blocking tracked edit, preserves unrelated untracked files, and leaves
// the stash list empty.
func TestCheckoutBlockedLoopbackSSHDiscardAndCheckout(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	dirty := "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n"
	cbsshFixture(t, srv, repo.Path, dirty)
	srv.WriteFile(t, repo.Path, "keep-untracked.txt", []byte("keep\n"))
	mainHead := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "stash", "list")); out != "" {
		t.Fatalf("server stash list before the checkout = %q, want empty", out)
	}

	// Cancel first: nothing on the server may move or lose bytes.
	cancelCheckoutBlocked(t, h)
	assertNoCheckoutBlockedPanel(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("canceling blocked SSH checkout left an action error: %v", err)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("server branch after Cancel = %q, want main", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != mainHead {
		t.Fatalf("server HEAD after Cancel = %q, want %q", got, mainHead)
	}
	if got := string(srv.ReadFile(t, repo.Path, "shared.txt")); got != dirty {
		t.Fatalf("server shared.txt after Cancel = %q, want %q", got, dirty)
	}
	if got := string(srv.ReadFile(t, repo.Path, "keep-untracked.txt")); got != "keep\n" {
		t.Fatalf("server keep-untracked.txt after Cancel = %q, want keep\\n", got)
	}

	// Confirm Discard and Checkout: branch switches, shared.txt becomes
	// feature's bytes, unrelated untracked file stays intact, stash stays empty.
	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)
	chooseDiscardAndConfirm(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH discard and checkout failed: %v", err)
	}
	if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature" {
		t.Fatalf("server branch after discard and checkout = %q, want feature", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "shared.txt")); got != "l1\nl2\nl3\nl4\nl5\nfeature-l6\nl7\nl8\n" {
		t.Fatalf("server shared.txt = %q, want exactly what feature carries", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "keep-untracked.txt")); got != "keep\n" {
		t.Fatalf("server unrelated keep-untracked.txt changed = %q, want keep\\n", got)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "stash", "list")); out != "" {
		t.Fatalf("server stash list after discard and checkout = %q, want empty — discarding stashes nothing", out)
	}
	if unmerged := srv.RunGit(t, repo.Path, "ls-files", "-u"); strings.TrimSpace(unmerged) != "" {
		t.Fatalf("server unmerged entries after discard and checkout = %q, want none", unmerged)
	}
	assertNoCheckoutBlockedPanel(t, h)
}
