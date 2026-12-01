package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// readTestFile returns the exact bytes of one file of a fixture repository.
func readTestFile(t *testing.T, dir, rel string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(body)
}

// resetConflictFixture builds a repository whose main and side branches edit
// conflict.txt in incompatible ways, with main checked out and no merge
// started: merging side is guaranteed to conflict when the test starts it.
// It returns the base commit c1 (the reset target) and the tip of main.
func resetConflictFixture(t *testing.T, repo *gitRepoFixture) (c1, c2 string) {
	t.Helper()
	c1 = repo.CommitFile("conflict.txt", "base\n", "base commit")
	repo.CreateBranch("side")
	c2 = repo.CommitFile("conflict.txt", "main\n", "main edits")
	repo.Checkout("side")
	repo.CommitFile("conflict.txt", "side\n", "side edits")
	repo.Checkout("main")
	return c1, c2
}

// armResetModalHard opens the Reset dialog for c1 through the commit row's
// context menu, picks Hard and ticks the agreement, leaving the dialog open
// and ready for its confirm click.
func armResetModalHard(t *testing.T, h *testHarness, c1 string) {
	t.Helper()
	openResetModalOnMain(t, h, c1, "base commit")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement: %v", err)
	}
	h.ui.Frame()
	if btn := confirmResetButton(t, h); btn.Disabled {
		t.Fatal("Confirm Reset disabled after ticking the Hard agreement")
	}
}

// resetMergeStateOf captures what a hard reset would destroy while a merge is
// in progress: HEAD, the unmerged index entries and the conflicted bytes.
func resetMergeStateOf(t *testing.T, dir string) string {
	t.Helper()
	return strings.Join([]string{
		"head=" + gitOutTrim(t, dir, "rev-parse", "HEAD"),
		"unmerged=" + gitOutTrim(t, dir, "ls-files", "-u"),
	}, "\n")
}

// confirmResetExpectRefusal clicks Confirm Reset and verifies the worker
// refused with an in-progress error naming the operation, shown both in the
// session and in the toolbar's Repository Error status.
func confirmResetExpectRefusal(t *testing.T, h *testHarness, operation string) {
	t.Helper()
	if err := h.ui.Click("Confirm Reset"); err != nil {
		t.Fatalf("click Confirm Reset: %v", err)
	}
	h.drain()
	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("reset during an in-progress operation produced no error")
	}
	if !strings.Contains(err.Error(), "in progress") {
		t.Fatalf("reset error %q missing the in-progress reason", err)
	}
	if !strings.Contains(err.Error(), operation) {
		t.Fatalf("reset error %q does not name the %s", err, operation)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("Repository Error status missing; texts=%q", h.ui.Texts())
	}
}

// A merge that starts externally while the Reset dialog is open must stop the
// reset when its confirm is clicked: the worker's state check refuses because
// the operation is in progress, and HEAD, the unmerged index entries and the
// conflicted working tree bytes are exactly what they were before the click.
func TestResetGuardStateMergeInProgress(t *testing.T) {
	repo := newGitRepo(t, "reset-guard-merge")
	c1, c2 := resetConflictFixture(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	armResetModalHard(t, h, c1)

	// The dialog is open and armed when an external merge starts and
	// conflicts: the snapshot the dialog captured knows nothing about it.
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side"); err == nil {
		t.Fatalf("fixture: merge unexpectedly succeeded: %s", out)
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out == "" {
		t.Fatal("fixture: merge produced no unmerged entries")
	}
	before := resetMergeStateOf(t, repo.Path())
	if !strings.Contains(before, "head="+c2) {
		t.Fatalf("fixture: HEAD = %q, want the main tip %q", before, c2)
	}
	conflicted := readTestFile(t, repo.Path(), "conflict.txt")

	confirmResetExpectRefusal(t, h, "merge")

	if got := resetMergeStateOf(t, repo.Path()); got != before {
		t.Fatalf("the refused reset changed the repository:\n got %q\nwant %q", got, before)
	}
	if got := readTestFile(t, repo.Path(), "conflict.txt"); got != conflicted {
		t.Fatalf("conflicted bytes changed by the refused reset: %q, want %q", got, conflicted)
	}
	if _, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err != nil {
		t.Fatalf("MERGE_HEAD gone after the refused reset: the merge itself was destroyed")
	}
}

// A cherry-pick that stops on a conflict after the Reset dialog opened is
// guarded the same way: the reset is refused with the in-progress error and
// nothing moves.
func TestResetGuardStateCherryPickInProgress(t *testing.T) {
	repo := newGitRepo(t, "reset-guard-cherrypick")
	c1, c2 := resetConflictFixture(t, repo)
	sideHash := strings.TrimSpace(repo.Git("rev-parse", "side"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	armResetModalHard(t, h, c1)

	// Cherry-picking the side edit onto main conflicts in conflict.txt and
	// stops with CHERRY_PICK_HEAD recorded.
	if out, err := tryGitCommand(repo.Path(), "cherry-pick", sideHash); err == nil {
		t.Fatalf("fixture: cherry-pick unexpectedly applied: %s", out)
	}
	if _, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD"); err != nil {
		t.Fatalf("fixture: no CHERRY_PICK_HEAD after the conflicting cherry-pick: %v", err)
	}
	before := resetMergeStateOf(t, repo.Path())
	conflicted := readTestFile(t, repo.Path(), "conflict.txt")

	confirmResetExpectRefusal(t, h, "cherry-pick")

	if got := resetMergeStateOf(t, repo.Path()); got != before {
		t.Fatalf("the refused reset changed the repository:\n got %q\nwant %q", got, before)
	}
	if got := readTestFile(t, repo.Path(), "conflict.txt"); got != conflicted {
		t.Fatalf("conflicted bytes changed by the refused reset: %q, want %q", got, conflicted)
	}
	if _, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD"); err != nil {
		t.Fatalf("CHERRY_PICK_HEAD gone after the refused reset: the cherry-pick itself was destroyed")
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != c2 {
		t.Fatalf("HEAD moved by the refused reset: %q, want %q", head, c2)
	}
}

// resetSSHConflictFixture builds the same two-branch conflict setup on the
// server: side and main edit conflict.txt incompatibly, main is checked out,
// and merging side will conflict. Returns the base commit and the main tip.
func resetSSHConflictFixture(t *testing.T, srv *sshtest.Target, dir string) (c1, c2 string) {
	t.Helper()
	srv.WriteFile(t, dir, "conflict.txt", []byte("base\n"))
	srv.RunGit(t, dir, "add", "--", "conflict.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "base commit")
	c1 = strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "HEAD"))
	srv.RunGit(t, dir, "branch", "side")
	srv.WriteFile(t, dir, "conflict.txt", []byte("main\n"))
	srv.RunGit(t, dir, "commit", "-q", "-am", "main edits")
	c2 = strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "HEAD"))
	srv.RunGit(t, dir, "checkout", "-q", "side")
	srv.WriteFile(t, dir, "conflict.txt", []byte("side\n"))
	srv.RunGit(t, dir, "commit", "-q", "-am", "side edits")
	srv.RunGit(t, dir, "checkout", "-q", "main")
	return c1, c2
}

// Over SSH the same race is refused: the merge starts on the server after the
// Reset dialog opened, the confirm runs the guard through the real SSH
// executor, and the server's HEAD, unmerged index entries and conflicted
// bytes are exactly as before the click.
func TestResetGuardStateMergeInProgressLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	c1, c2 := resetSSHConflictFixture(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)
	armResetModalHard(t, h, c1)

	// The merge starts on the server while the armed dialog waits: the guard
	// reads the state only when the write worker runs.
	q := git.ShellQuote
	script := `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
cd ` + q(repo.Path) + `
if git merge --no-edit side > merge.out 2>&1; then
  echo "merge unexpectedly succeeded" >&2
  exit 1
fi
grep -q CONFLICT merge.out
rm merge.out
`
	srv.RunShell(t, script)
	before := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	if before != c2 {
		t.Fatalf("fixture: remote HEAD = %q, want the main tip %q", before, c2)
	}
	unmergedBefore := srv.RunGit(t, repo.Path, "ls-files", "-u")
	if unmergedBefore == "" {
		t.Fatal("fixture: remote merge produced no unmerged entries")
	}
	conflicted := string(srv.ReadFile(t, repo.Path, "conflict.txt"))

	confirmResetExpectRefusal(t, h, "merge")

	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c2 {
		t.Fatalf("remote HEAD moved by the refused reset: %q, want %q", got, c2)
	}
	if got := srv.RunGit(t, repo.Path, "ls-files", "-u"); got != unmergedBefore {
		t.Fatalf("remote unmerged entries changed by the refused reset:\n got %q\nwant %q", got, unmergedBefore)
	}
	if got := string(srv.ReadFile(t, repo.Path, "conflict.txt")); got != conflicted {
		t.Fatalf("remote conflicted bytes changed by the refused reset: %q, want %q", got, conflicted)
	}
	srv.RunGit(t, repo.Path, "rev-parse", "--verify", "--quiet", "MERGE_HEAD")
}
