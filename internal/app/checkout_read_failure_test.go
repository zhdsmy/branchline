package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// checkoutReadFailureFixture builds a repository with feature diverged from
// its upstream, plus a local modification and an untracked file the Reset
// action would destroy if it ever ran.
func checkoutReadFailureFixture(t *testing.T, name string) (repo *gitRepoFixture, featureTip, mainTip string) {
	t.Helper()
	repo, _ = checkoutSyncBase(t, name)
	featureTip, _ = featureDivergedFromUpstream(t, repo)
	mainTip = gitOutTrim(t, repo.Path(), "rev-parse", "main")
	repo.WriteFile("a.txt", "local edit\n")
	repo.WriteFile("untracked.txt", "untracked\n")
	return repo, featureTip, mainTip
}

// assertCheckoutResetRefused checks that the refused Checkout-and-Reset
// changed nothing: HEAD and the current branch still on main, the feature
// branch unmoved, the local edit and the untracked file byte-exact.
func assertCheckoutResetRefused(t *testing.T, repo *gitRepoFixture, featureTip, mainTip string) {
	t.Helper()
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("current branch after the refused checkout = %q, want main", got)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != mainTip {
		t.Fatalf("HEAD after the refused checkout = %q, want %q", got, mainTip)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "feature"); got != featureTip {
		t.Fatalf("feature moved to %q despite the refused checkout, want %q", got, featureTip)
	}
	assertFileBytes(t, repo, "a.txt", "local edit\n")
	assertFileBytes(t, repo, "untracked.txt", "untracked\n")
	if got := repo.Git("status", "--porcelain"); !strings.Contains(got, " M a.txt") || !strings.Contains(got, "?? untracked.txt") {
		t.Fatalf("status after the refused checkout = %q, want the local edit and the untracked file", got)
	}
}

// Confirming Checkout and… > Reset while the worker's status read fails
// reports the read error and changes nothing: HEAD, the branches, the local
// modification and the untracked file are exactly as they were.
func TestCheckoutReadFailureSyncResetStatusLocal(t *testing.T) {
	repo, featureTip, mainTip := checkoutReadFailureFixture(t, "crf-sync-status")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	chooseCheckoutAnd(t, h, "feature", "Reset…")
	assertCheckoutSyncDialog(t, h, "feature", "origin/feature")

	injected := fmt.Errorf("injected status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	confirmCheckoutSync(t, h)

	assertRepoErrorShown(t, h, "reading the repository state failed")
	assertCheckoutResetRefused(t, repo, featureTip, mainTip)
}

// Confirming Checkout and… > Reset while the worker's refs read fails
// reports the read error and changes nothing, the same as the status read.
func TestCheckoutReadFailureSyncResetRefsLocal(t *testing.T) {
	repo, featureTip, mainTip := checkoutReadFailureFixture(t, "crf-sync-refs")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	chooseCheckoutAnd(t, h, "feature", "Reset…")
	assertCheckoutSyncDialog(t, h, "feature", "origin/feature")

	injected := fmt.Errorf("injected refs read failure")
	installFailFirstExecutor(t, h, isRefsCommand, injected)
	confirmCheckoutSync(t, h)

	assertRepoErrorShown(t, h, "reading repository references failed")
	assertCheckoutResetRefused(t, repo, featureTip, mainTip)
}

// sshCheckoutResetFixture builds the diverged feature repository of the
// Checkout-and-Reset tests on the loopback SSH server, with a local
// modification and an untracked file in its working tree.
func sshCheckoutResetFixture(t *testing.T, srv *sshtest.Target, repoDir string) (featureTip, mainTip string) {
	t.Helper()
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "main")

	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "feature")
	srv.WriteFile(t, repoDir, "ups.txt", []byte("ups\n"))
	srv.RunGit(t, repoDir, "add", "--", "ups.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "upstream work")
	srv.RunGit(t, repoDir, "push", "-q", "origin", "feature")
	srv.RunGit(t, repoDir, "reset", "-q", "--hard", "HEAD~1")
	srv.WriteFile(t, repoDir, "feat.txt", []byte("feat\n"))
	srv.RunGit(t, repoDir, "add", "--", "feat.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature work")
	featureTip = strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "feature"))
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	mainTip = strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "main"))

	// a.txt is tracked since the initial commit on both branches; edit it and
	// add an untracked file, so a Reset that ran would visibly destroy both —
	// the hard reset restoring a.txt, whatever the target holds of it.
	srv.WriteFile(t, repoDir, "a.txt", []byte("local edit\n"))
	srv.WriteFile(t, repoDir, "untracked.txt", []byte("untracked\n"))
	return featureTip, mainTip
}

// assertSSHCheckoutResetRefused checks on the server what
// assertCheckoutResetRefused checks locally.
func assertSSHCheckoutResetRefused(t *testing.T, srv *sshtest.Target, repoDir, featureTip, mainTip string) {
	t.Helper()
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Fatalf("server branch after the refused checkout = %q, want main", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD")); got != mainTip {
		t.Fatalf("server HEAD after the refused checkout = %q, want %q", got, mainTip)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "feature")); got != featureTip {
		t.Fatalf("server feature moved to %q despite the refused checkout, want %q", got, featureTip)
	}
	if got := string(srv.ReadFile(t, repoDir, "a.txt")); got != "local edit\n" {
		t.Fatalf("server a.txt overwritten despite the refused checkout: %q", got)
	}
	if got := string(srv.ReadFile(t, repoDir, "untracked.txt")); got != "untracked\n" {
		t.Fatalf("server untracked.txt deleted despite the refused checkout: %q", got)
	}
}

// sshCheckoutSyncHarness opens the loopback SSH repository in a test app on
// the default page and returns the harness.
func sshCheckoutSyncHarness(t *testing.T, repo store.Repo) *testHarness {
	t.Helper()
	h := newTestApp(t, repo)
	closeSync(t, h)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	return h
}

// Over loopback SSH, confirming Checkout and… > Reset while the worker's
// status read fails reports the read error and the server repository is
// exactly as it was: HEAD on main, feature unmoved, the local edit and the
// untracked file intact.
func TestCheckoutReadFailureSyncResetStatusLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	featureTip, mainTip := sshCheckoutResetFixture(t, srv, repo.Path)
	h := sshCheckoutSyncHarness(t, repo)

	chooseCheckoutAnd(t, h, "feature", "Reset…")
	assertCheckoutSyncDialog(t, h, "feature", "origin/feature")

	injected := fmt.Errorf("injected SSH status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	confirmCheckoutSync(t, h)

	assertRepoErrorShown(t, h, "reading the repository state failed")
	assertSSHCheckoutResetRefused(t, srv, repo.Path, featureTip, mainTip)
}

// Over loopback SSH, confirming Checkout and… > Reset while the worker's
// refs read fails reports the read error and the server repository is
// exactly as it was.
func TestCheckoutReadFailureSyncResetRefsLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	featureTip, mainTip := sshCheckoutResetFixture(t, srv, repo.Path)
	h := sshCheckoutSyncHarness(t, repo)

	chooseCheckoutAnd(t, h, "feature", "Reset…")
	assertCheckoutSyncDialog(t, h, "feature", "origin/feature")

	injected := fmt.Errorf("injected SSH refs read failure")
	installFailFirstExecutor(t, h, isRefsCommand, injected)
	confirmCheckoutSync(t, h)

	assertRepoErrorShown(t, h, "reading repository references failed")
	assertSSHCheckoutResetRefused(t, srv, repo.Path, featureTip, mainTip)
}

// checkoutBlockedCommitFixture builds a repository whose checkout of the
// first commit is blocked: shared.txt gained a line in the second commit
// and carries a local edit on main.
func checkoutBlockedCommitFixture(t *testing.T, name string) (repo *gitRepoFixture, c1, head string) {
	t.Helper()
	repo = newGitRepo(t, name)
	c1 = repo.CommitFile("shared.txt", "l1\nl2\nl3\nl4\nl5\nl6\n", "add shared")
	head = repo.CommitFile("shared.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\n", "extend shared")
	repo.WriteFile("shared.txt", "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\n")
	return repo, c1, head
}

// Confirming Discard and Checkout while the retry's status re-read fails
// reports the read error and discards nothing: HEAD stays on main's tip, the
// local edit is intact byte for byte, and no stash entry appears.
func TestCheckoutReadFailureDiscardAndCheckoutLocal(t *testing.T) {
	repo, c1, head := checkoutBlockedCommitFixture(t, "crf-discard-checkout")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openCheckoutModal(t, h, c1, "add shared")
	if err := h.ui.Click("Confirm Checkout Commit"); err != nil {
		t.Fatalf("click Confirm Checkout Commit: %v", err)
	}
	h.drain()
	assertCheckoutBlockedPanel(t, h, shortTagHash(c1), []string{"shared.txt"}, nil)

	injected := fmt.Errorf("injected status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	chooseDiscardAndConfirm(t, h)

	assertRepoErrorShown(t, h, "reading the repository state failed")
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("branch after the refused discard and checkout = %q, want main", got)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD after the refused discard and checkout = %q, want %q — the checkout must not have run", got, head)
	}
	assertFileBytes(t, repo, "shared.txt", "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\n")
	if out := strings.TrimSpace(repo.Git("stash", "list")); out != "" {
		t.Fatalf("stash list after the refused retry = %q, want empty", out)
	}
	if got := repo.Git("diff"); !strings.Contains(got, "dirty-l1") {
		t.Fatalf("the local edit no longer reads in the unstaged diff: %q", got)
	}
}

// Over loopback SSH the same protection holds for Discard and Checkout: the
// failed status re-read surfaces as the error and the server repository
// keeps HEAD, the branch and the local edit exactly as they were.
func TestCheckoutReadFailureDiscardAndCheckoutLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path

	srv.WriteFile(t, repoDir, "shared.txt", []byte("l1\nl2\nl3\nl4\nl5\nl6\n"))
	srv.RunGit(t, repoDir, "add", "--", "shared.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "add shared")
	c1 := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.WriteFile(t, repoDir, "shared.txt", []byte("l1\nl2\nl3\nl4\nl5\nl6\nl7\n"))
	srv.RunGit(t, repoDir, "add", "--", "shared.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "extend shared")
	head := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.WriteFile(t, repoDir, "shared.txt", []byte("dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\n"))

	h := newTestApp(t, repo)
	closeSync(t, h)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()
	h.drain()

	openCheckoutModal(t, h, c1, "add shared")
	if err := h.ui.Click("Confirm Checkout Commit"); err != nil {
		t.Fatalf("click Confirm Checkout Commit: %v", err)
	}
	h.drain()
	assertCheckoutBlockedPanel(t, h, shortTagHash(c1), []string{"shared.txt"}, nil)

	injected := fmt.Errorf("injected SSH status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	chooseDiscardAndConfirm(t, h)

	assertRepoErrorShown(t, h, "reading the repository state failed")
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Fatalf("server branch after the refused discard and checkout = %q, want main", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD")); got != head {
		t.Fatalf("server HEAD after the refused discard and checkout = %q, want %q — the checkout must not have run", got, head)
	}
	if got := string(srv.ReadFile(t, repoDir, "shared.txt")); got != "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\n" {
		t.Fatalf("server shared.txt overwritten despite the refused retry: %q", got)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repoDir, "stash", "list")); out != "" {
		t.Fatalf("server stash list after the refused retry = %q, want empty", out)
	}
}

// Confirming Discard and Checkout of a sidebar branch checkout while the
// retry's status re-read fails reports the error and discards nothing: the
// dialog lists only the files the first attempt named, so re-validating
// before forcing the checkout is the one thing standing between the user
// and losing edits the dialog never mentioned — a regression test for the
// unguarded retry that once ran git checkout -f with no read at all.
func TestCheckoutReadFailureDiscardAndCheckoutBranchLocal(t *testing.T) {
	repo := checkoutBlockedFixture(t, "crf-discard-branch")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)

	injected := fmt.Errorf("injected status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	chooseDiscardAndConfirm(t, h)

	assertRepoErrorShown(t, h, "reading the repository state failed")
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("branch after the refused discard and checkout = %q, want main", got)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD after the refused discard and checkout = %q, want %q — the checkout must not have run", got, head)
	}
	assertFileBytes(t, repo, "shared.txt", "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n")
}

// Over loopback SSH the guarded retry protects the branch checkout the same
// way: the failed status re-read surfaces as the error and the server
// repository keeps HEAD, the branch and the local edit exactly as they were.
func TestCheckoutReadFailureDiscardAndCheckoutBranchLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path

	srv.WriteFile(t, repoDir, "shared.txt", []byte("l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n"))
	srv.RunGit(t, repoDir, "add", "--", "shared.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "add shared")
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.WriteFile(t, repoDir, "shared.txt", []byte("l1\nl2\nl3\nl4\nl5\nfeature-l6\nl7\nl8\n"))
	srv.RunGit(t, repoDir, "add", "--", "shared.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature edits line six")
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	head := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.WriteFile(t, repoDir, "shared.txt", []byte("dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n"))

	h := newTestApp(t, repo)
	closeSync(t, h)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)

	injected := fmt.Errorf("injected SSH status read failure")
	installFailFirstExecutor(t, h, isStatusCommand, injected)
	chooseDiscardAndConfirm(t, h)

	assertRepoErrorShown(t, h, "reading the repository state failed")
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Fatalf("server branch after the refused discard and checkout = %q, want main", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD")); got != head {
		t.Fatalf("server HEAD after the refused discard and checkout = %q, want %q — the checkout must not have run", got, head)
	}
	if got := string(srv.ReadFile(t, repoDir, "shared.txt")); got != "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n" {
		t.Fatalf("server shared.txt overwritten despite the refused retry: %q", got)
	}
}

// A merge started externally while the checkout-blocked dialog is open stops
// Discard and Checkout: the retry's re-validation reports the operation in
// progress, and the merge state, the conflicted file and the local edit stay
// exactly as the merge left them.
func TestCheckoutReadFailureDiscardAndCheckoutBranchMergeInProgress(t *testing.T) {
	repo := newGitRepo(t, "crf-discard-merge")
	repo.CommitFile("shared.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n", "add shared")
	repo.CommitFile("c.txt", "base\n", "add c")
	repo.CheckoutNewBranch("feature")
	repo.CommitFile("shared.txt", "l1\nl2\nl3\nl4\nl5\nfeature-l6\nl7\nl8\n", "feature edits line six")
	repo.Checkout("main")
	// side diverges on c.txt so merging it conflicts there alone; shared.txt is
	// identical on side and main, so the merge is not stopped by the dirty file.
	repo.CheckoutNewBranch("side")
	repo.CommitFile("c.txt", "side\n", "side edit")
	repo.Checkout("main")
	repo.CommitFile("c.txt", "main\n", "main edit")
	repo.WriteFile("shared.txt", "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	doubleClickCheckout(t, h, "feature")
	assertCheckoutBlockedPanel(t, h, "feature", []string{"shared.txt"}, nil)

	// The merge starts while the dialog waits, exactly what the re-validation
	// exists to catch.
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side"); err == nil {
		t.Fatalf("conflicting merge unexpectedly succeeded: %s", out)
	}
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	conflicted := readWorktreeFile(t, repo, "c.txt")
	if !strings.Contains(conflicted, "<<<<<<< HEAD") {
		t.Fatalf("fixture: c.txt carries no conflict markers: %q", conflicted)
	}

	chooseDiscardAndConfirm(t, h)

	assertRepoErrorShown(t, h, "a merge is in progress")
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("branch after the refused discard and checkout = %q, want main", got)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD after the refused discard and checkout = %q, want %q — the merge must be undisturbed", got, head)
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err != nil {
		t.Fatalf("MERGE_HEAD gone after the refused retry: %v\n%s", err, out)
	}
	if got := readWorktreeFile(t, repo, "c.txt"); got != conflicted {
		t.Fatalf("conflicted c.txt disturbed by the refused retry: before %q after %q", conflicted, got)
	}
	unmerged := repo.Git("ls-files", "-u", "--", "c.txt")
	if strings.Count(unmerged, "c.txt") != 3 {
		t.Fatalf("c.txt no longer unmerged in three stages: %q", unmerged)
	}
	assertFileBytes(t, repo, "shared.txt", "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n")
}

// Checking out an existing local branch whose name starts with "-" still works
// through the guarded sidebar paths — both plain right-click Checkout and a
// blocked double-click resolved by Discard and Checkout — because git checkout
// receives the branch behind --end-of-options.
func TestCheckoutReadFailureDashBranchLocal(t *testing.T) {
	repo := newGitRepo(t, "crf-dash-branch")
	repo.CommitFile("shared.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n", "add shared")
	repo.CheckoutNewBranch("seed")
	dashTip := repo.CommitFile("shared.txt", "l1\nl2\nl3\nl4\nl5\ndash-l6\nl7\nl8\n", "dash edits line six")
	repo.Checkout("main")
	repo.Git("update-ref", "refs/heads/-foo", dashTip)
	repo.Git("branch", "-D", "seed")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Plain checkout via the sidebar context menu switches to -foo.
	if err := h.ui.RightClick("-foo"); err != nil {
		t.Fatalf("right-click -foo: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Checkout"); err != nil {
		t.Fatalf("choose Checkout on -foo: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("plain checkout of -foo failed: %v", err)
	}
	if got := currentBranch(t, repo); got != "-foo" {
		t.Fatalf("current branch after plain checkout = %q, want -foo", got)
	}

	// Switch back to main, dirty shared.txt, and force-checkout -foo through
	// the checkout-blocked dialog's Discard and Checkout path.
	doubleClickCheckout(t, h, "main")
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("checkout back to main failed: %v", err)
	}
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("current branch after switching back = %q, want main", got)
	}
	repo.WriteFile("shared.txt", "dirty-l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\n")

	doubleClickCheckout(t, h, "-foo")
	assertCheckoutBlockedPanel(t, h, "-foo", []string{"shared.txt"}, nil)
	chooseDiscardAndConfirm(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("discard and checkout of -foo failed: %v", err)
	}
	if got := currentBranch(t, repo); got != "-foo" {
		t.Fatalf("current branch after discard and checkout = %q, want -foo", got)
	}
	assertFileBytes(t, repo, "shared.txt", "l1\nl2\nl3\nl4\nl5\ndash-l6\nl7\nl8\n")
}
