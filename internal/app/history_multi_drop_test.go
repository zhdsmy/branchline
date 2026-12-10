package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/rebaseplan"
)

// openMultiDrop selects the commits through real clicks, right-clicks one of
// them and chooses the drop item through the real menu path.
func openMultiDrop(t *testing.T, h *testHarness, hashes []string, subjects []string) {
	t.Helper()
	multiSelectRows(t, h, hashes, subjects)
	row := commitRowLabel(hashes[0], subjects[0])
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	item := fmt.Sprintf("Drop %d Commits…", len(hashes))
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q: %v; menu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// --- destructive confirmation ---

// The drop confirmation is destructive: its primary paints in the danger
// accent, the focus sits on Cancel, and Enter or Space is the cancel click —
// the dialog closes with every commit, ref and byte exactly as before. Only
// the real button click starts the rewrite.
func TestHistoryMultiDropDestructiveConfirm(t *testing.T) {
	repo := newGitRepo(t, "hmd-destructive")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q4 := repo.CommitFile("q4.txt", "q four\n", "q four")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiDrop(t, h, []string{q2, q4}, []string{"q two", "q four"})
	if !hasExactText(h.ui, "Drop 2 Commits?") {
		t.Fatalf("drop dialog title missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("The commits are removed from the current branch. Later commits are replayed. The branch is backed up first to " + rebaseplan.BackupRefPreview("main", head) + ".") {
		t.Fatalf("drop explanation missing; texts=%q", h.ui.Texts())
	}
	assertDialogLayout(t, h, "Cancel", "Drop 2 Commits")
	requireCancelFocused(t, h)
	assertDestructiveFill(t, h.ui, "Drop 2 Commits")

	// Enter closes the dialog through the focused Cancel: nothing runs.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	requireDialogClosed(t, h, "the drop confirmation")
	assertQuickRepoUnchanged(t, repo, head, "3")
	assertNoBackupRef(t, repo)

	// Space is the cancel click too.
	openMultiDrop(t, h, []string{q2, q4}, []string{"q two", "q four"})
	requireCancelFocused(t, h)
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	requireDialogClosed(t, h, "the drop confirmation")
	assertQuickRepoUnchanged(t, repo, head, "3")
	assertNoBackupRef(t, repo)

	// The positive control: the real button starts the rewrite.
	openMultiDrop(t, h, []string{q2, q4}, []string{"q two", "q four"})
	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi-commit drop failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	if !slices.Equal(subjects, []string{"base commit"}) {
		t.Fatalf("log after the control drop = %v, want [base commit]", subjects)
	}
}

// --- drop execution ---

// Dropping two non-adjacent commits removes exactly them: the commits in
// between and above replay with their subjects and their bytes intact, the
// dropped files are gone, and the backup ref points at the old HEAD.
func TestHistoryMultiDropNonAdjacent(t *testing.T) {
	repo := newGitRepo(t, "hmd-nonadjacent")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CommitFile("q1.txt", "q one\n", "q one")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	repo.CommitFile("q3.txt", "q three\n", "q three")
	q4 := repo.CommitFile("q4.txt", "q four\n", "q four")
	repo.CommitFile("q5.txt", "q five\n", "q five")
	headBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiDrop(t, h, []string{q2, q4}, []string{"q two", "q four"})
	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi-commit drop failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"q five", "q three", "q one", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after drop = %v, want %v", subjects, want)
	}
	for _, rel := range []string{"q2.txt", "q4.txt"} {
		if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "HEAD:"+rel); err == nil {
			t.Fatalf("%s of a dropped commit survived: %s", rel, out)
		}
	}
	for rel, content := range map[string]string{"q1.txt": "q one\n", "q3.txt": "q three\n", "q5.txt": "q five\n"} {
		assertFileBytes(t, repo, rel, content)
	}
	assertBackupRef(t, repo, "main", headBefore)
	if !hasToastAccessNode(h.ui, "Dropped 2 commits; "+multiBackupSentence("main", headBefore)) {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after drop = %q, want empty", got)
	}
}

// Dropping the top commits of the branch lands it on the commit below them:
// no replay is needed at all, and the backup still records the old HEAD.
func TestHistoryMultiDropTopCommits(t *testing.T) {
	repo := newGitRepo(t, "hmd-top")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CommitFile("q1.txt", "q one\n", "q one")
	repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")
	q4 := repo.CommitFile("q4.txt", "q four\n", "q four")
	headBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	below := strings.TrimSpace(repo.Git("rev-parse", "HEAD~2"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiDrop(t, h, []string{q3, q4}, []string{"q three", "q four"})
	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("drop of the top commits failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	if got := gitOutTrim(t, repo.Path(), "rev-parse", "main"); got != below {
		t.Fatalf("main after dropping the top two = %q, want the commit below them %q", got, below)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != below {
		t.Fatalf("HEAD after dropping the top two = %q, want %q", got, below)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"q two", "q one", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after dropping the top two = %v, want %v", subjects, want)
	}
	assertBackupRef(t, repo, "main", headBefore)
}

// Dropping every commit from the root to HEAD would empty the branch, which
// git answers with a rootless empty commit: the guard refuses it outright —
// directly, because the menu already disables the item — and no ref, no byte
// and no backup moves.
func TestHistoryMultiDropAllRefused(t *testing.T) {
	repo := newGitRepo(t, "hmd-dropall")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")
	c2 := repo.CommitFile("q1.txt", "q one\n", "q one")
	c3 := repo.CommitFile("q2.txt", "q two\n", "q two")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	live := git.New(&git.LocalExecutor{Dir: repo.Path()})
	stopped, err := ops.MultiRebaseWithGuard(live, "drop", head, "main", []string{c1, c2, c3}, "")
	if stopped {
		t.Fatal("refused whole-branch drop reported conflict stop")
	}
	if err == nil || !strings.Contains(err.Error(), "cannot drop every commit of the branch") {
		t.Fatalf("guarded drop of the whole branch = %v, want the drop-everything refusal", err)
	}
	assertQuickRepoUnchanged(t, repo, head, "3")
	assertNoBackupRef(t, repo)
}

// Dropping a commit a later one depends on stops the rebase on the conflict:
// the dialog closes so the rebase banner takes over, the toast reports the
// conflict stop with the backup ref (not the finished-rewrite copy), the
// repository carries the rebase state with the backup ref already written, and
// aborting through the existing banner returns the branch to exactly what it
// was.
func TestHistoryMultiDropConflictStopAndAbort(t *testing.T) {
	repo := newGitRepo(t, "hmd-conflict")
	repo.CommitFile("f.txt", "base\n", "base commit")
	c2 := repo.CommitFile("f.txt", "base\nline two\n", "add line two")
	// The next commit edits the line the dropped one introduces, so replaying
	// it without its base conflicts.
	repo.CommitFile("f.txt", "base\nline two\nline three\n", "add line three")
	c4 := repo.CommitFile("g.txt", "g\n", "add g")
	headBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiDrop(t, h, []string{c2, c4}, []string{"add line two", "add g"})
	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()

	// The rebase stopped on the conflict: no error stays on the session, the
	// dialog closes so the rebase banner takes over, and the toast reports the
	// stop with the backup ref rather than the finished-rewrite copy.
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("conflict stop set an action error: %v", err)
	}
	assertMultiDialogClosed(t, h)
	requireDialogClosed(t, h, "the drop confirmation")
	wantToast := "Stopped on a conflict; " + multiBackupSentence("main", headBefore)
	if !hasToastAccessNode(h.ui, wantToast) {
		t.Fatalf("conflict-stop toast %q missing; texts=%q", wantToast, h.ui.Texts())
	}
	if hasToastAccessNode(h.ui, "Dropped 2 commits") {
		t.Fatalf("conflict stop showed the finished-drop toast; texts=%q", h.ui.Texts())
	}
	st := h.app.session.Snapshot().Status
	if st.State != "rebase" {
		t.Fatalf("state after the conflict stop = %q, want rebase", st.State)
	}
	if !hasExactText(h.ui, "Rebase in progress. Resolve conflicts and stage the files to continue, or skip/abort.") {
		t.Fatalf("rebase conflict banner copy missing; texts=%q", h.ui.Texts())
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); !strings.Contains(out, "f.txt") {
		t.Fatalf("no conflict stages for f.txt: %q", out)
	}
	assertBackupRef(t, repo, "main", headBefore)

	// Aborting through the banner returns the branch to exactly what it was;
	// the backup ref stays, as the record of the rewrite that ran.
	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("rebase abort failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("HEAD after abort = %q, want the pre-rewrite %q", got, headBefore)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "main"); got != headBefore {
		t.Fatalf("main after abort = %q, want the pre-rewrite %q", got, headBefore)
	}
	assertQuickRepoUnchanged(t, repo, headBefore, "4")
	assertBackupRef(t, repo, "main", headBefore)
}

// If reading the repository state after the rebase itself fails, the error is
// returned to the session and the dialog stays open displaying it instead of
// closing as a silent success.
func TestHistoryMultiDropPostWriteStatusFailureKeepsDialogOpen(t *testing.T) {
	repo := newGitRepo(t, "hmd-poststatus-err")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiDrop(t, h, []string{q2, q3}, []string{"q two", "q three"})

	var sawRebase atomic.Bool
	installFailFirstExecutor(t, h, func(args []string) bool {
		if slices.Contains(args, "rebase") {
			sawRebase.Store(true)
			return false
		}
		return sawRebase.Load() && isStatusCommand(args)
	}, errors.New("injected post-write status failure"))

	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()

	assertMultiRefusal(t, h, "cannot read the repository state after the rebase")
	if !hasExactText(h.ui, "Drop 2 Commits?") {
		t.Fatalf("drop dialog closed on post-write status failure; texts=%q", h.ui.Texts())
	}
	cancelMultiDialog(t, h)
}
