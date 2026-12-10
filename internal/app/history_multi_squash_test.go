package app

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/rebaseplan"
)

// --- squash helpers ---

// openMultiSquash selects the commits through real clicks, right-clicks one
// of them and chooses the squash item through the real menu path.
func openMultiSquash(t *testing.T, h *testHarness, hashes []string, subjects []string) {
	t.Helper()
	multiSelectRows(t, h, hashes, subjects)
	row := commitRowLabel(hashes[0], subjects[0])
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	item := fmt.Sprintf("Squash %d Commits…", len(hashes))
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q: %v; menu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// drainMultiRead waits for the squash dialog's message read to land.
func drainMultiRead(t *testing.T, h *testHarness) {
	t.Helper()
	h.drain()
	st := multiRebaseUI(h.app)
	if st.loading {
		t.Fatal("multi-commit squash message read still in flight after drain")
	}
}

// assertMultiDialogClosed verifies no multi-commit rewrite draft survives.
func assertMultiDialogClosed(t *testing.T, h *testHarness) {
	t.Helper()
	if st := multiRebaseUI(h.app); st.open {
		t.Fatalf("multi-commit rewrite dialog still open: %+v", st)
	}
}

// cancelMultiDialog cancels the open dialog through its real Cancel button.
func cancelMultiDialog(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	assertMultiDialogClosed(t, h)
}

// assertMultiRefusal proves the write was refused and the dialog kept its
// draft with the error showing.
func assertMultiRefusal(t *testing.T, h *testHarness, fragment string) {
	t.Helper()
	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("expected an action error, got nil")
	}
	if !strings.Contains(err.Error(), fragment) {
		t.Fatalf("action error %q missing %q", err.Error(), fragment)
	}
	if st := multiRebaseUI(h.app); !st.open {
		t.Fatal("dialog closed on the refusal")
	}
	if !hasExactText(h.ui, err.Error()) {
		t.Fatalf("dialog does not display the refusal %q; texts=%q", err.Error(), h.ui.Texts())
	}
}

// assertNoBackupRef proves no backup ref was written, as a refused write must
// leave the refs exactly as they were.
func assertNoBackupRef(t *testing.T, repo *gitRepoFixture) {
	t.Helper()
	if out := strings.TrimSpace(repo.Git("for-each-ref", "refs/backup/")); out != "" {
		t.Fatalf("backup refs written by the refused write: %q", out)
	}
}

// assertBackupRef proves the backup ref of the rewrite names exactly the
// pre-rewrite HEAD: refs/backup/<branch>-<short head> resolving to it.
func assertBackupRef(t *testing.T, repo *gitRepoFixture, branch, head string) {
	t.Helper()
	ref := rebaseplan.BackupRefPreview(branch, head)
	if got := gitOutTrim(t, repo.Path(), "rev-parse", ref); got != head {
		t.Fatalf("backup ref %s = %q, want the pre-rewrite HEAD %q", ref, got, head)
	}
}

// multiCommitMsg commits one file with a subject and a multi-line body,
// returning the new commit hash.
func multiCommitMsg(t *testing.T, repo *gitRepoFixture, rel, content, subject, body string) string {
	t.Helper()
	repo.WriteFile(rel, content)
	repo.Git("add", "--", rel)
	repo.Git("commit", "-m", subject, "-m", body)
	return strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
}

// multiBackupSentence is the toast fragment of a finished multi-commit
// squash or drop.
func multiBackupSentence(branch, head string) string {
	return "backup at " + rebaseplan.BackupRefPreview(branch, head)
}

// --- squash dialog and execution ---

// Squashing three adjacent commits in the middle of the chain folds them
// into the oldest one with the edited multi-line message: the pre-fill joins
// the complete messages oldest first, one commit fewer sits in the log, the
// replayed commits after it keep their subjects and bytes, HEAD's tree is
// exactly as before the rewrite, and the backup ref points at the old HEAD.
func TestHistoryMultiSquashMiddleCommits(t *testing.T) {
	repo := newGitRepo(t, "hms-middle")
	repo.CommitFile("base.txt", "base\n", "base commit")
	multiCommitMsg(t, repo, "q1.txt", "q one\n", "q one subject", "q one body")
	q2 := multiCommitMsg(t, repo, "q2.txt", "q two\n", "q two subject", "q two body one\nq two body two")
	q3 := multiCommitMsg(t, repo, "q3.txt", "q three\n", "q three subject", "q three body")
	q4 := multiCommitMsg(t, repo, "q4.txt", "q four\n", "q four subject", "q four body")
	repo.CommitFile("q5.txt", "q five\n", "q five")
	headBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	treeBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD^{tree}")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiSquash(t, h, []string{q2, q3, q4}, []string{"q two subject", "q three subject", "q four subject"})
	if !hasExactText(h.ui, "Squash 3 Commits") {
		t.Fatalf("squash dialog title missing; texts=%q", h.ui.Texts())
	}
	// The commit list shows the three rows oldest first. The History rows
	// carry the same subjects behind the dialog, so only the nodes inside
	// the dialog's own bounds count.
	rowY := func(subject string) float32 {
		t.Helper()
		dlg, ok := h.ui.AccessByRole(ui.RoleDialog, "")
		if !ok {
			t.Fatalf("no dialog in the access tree; texts=%q", h.ui.Texts())
		}
		found := false
		var y float32
		for _, a := range h.ui.AccessAll() {
			if a.Name != subject {
				continue
			}
			cy := a.Bounds.Y + a.Bounds.H/2
			if cy >= dlg.Bounds.Y && cy <= dlg.Bounds.Y+dlg.Bounds.H {
				y, found = a.Bounds.Y, true
			}
		}
		if !found {
			t.Fatalf("commit row %q missing inside the dialog; texts=%q", subject, h.ui.Texts())
		}
		return y
	}
	y2, y3, y4 := rowY("q two subject"), rowY("q three subject"), rowY("q four subject")
	if !(y2 < y3 && y3 < y4) {
		t.Fatalf("commit rows not oldest first: y2=%v y3=%v y4=%v", y2, y3, y4)
	}
	// The explanation names the fold target and the backup ref.
	if !h.ui.HasText("folded into " + short7(q2)) {
		t.Fatalf("fold-target explanation missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText(rebaseplan.BackupRefPreview("main", headBefore)) {
		t.Fatalf("backup ref preview missing; texts=%q", h.ui.Texts())
	}
	if !hasExactText(h.ui, "Loading messages…") {
		t.Fatalf("loading line missing at the first frame; texts=%q", h.ui.Texts())
	}
	drainMultiRead(t, h)

	prefill := "q two subject\n\nq two body one\nq two body two\n\nq three subject\n\nq three body\n\nq four subject\n\nq four body"
	if got := multiRebaseUI(h.app).message; got != prefill {
		t.Fatalf("squash pre-fill = %q, want %q", got, prefill)
	}
	assertDialogLayout(t, h, "Cancel", "Squash")

	edited := "folded subject\n\nfolded body one\nfolded body two"
	if err := h.ui.Click("Commit message"); err != nil {
		t.Fatalf("click Commit message: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Command("selectAll")
	h.ui.Type(edited)
	h.ui.Frame()
	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi-commit squash failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"q five", "folded subject", "q one subject", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after squash = %v, want %v", subjects, want)
	}
	folded := quickHashBySubject(t, repo.Path(), "folded subject")
	if msg := strings.TrimSpace(repo.Git("log", "-1", "--format=%B", folded)); msg != edited {
		t.Fatalf("folded commit message = %q, want %q", msg, edited)
	}
	// All three files sit in the folded commit's tree; the replayed q five
	// keeps its content and its subject.
	for rel, content := range map[string]string{"q2.txt": "q two", "q3.txt": "q three", "q4.txt": "q four"} {
		if got := strings.TrimSpace(repo.Git("show", folded+":"+rel)); got != content {
			t.Fatalf("%s at the folded commit = %q, want %q", rel, got, content)
		}
	}
	assertFileBytes(t, repo, "q5.txt", "q five\n")
	assertFileBytes(t, repo, "q1.txt", "q one\n")
	// HEAD's tree is exactly as before the rewrite: folding and replaying
	// changes nothing about the final content.
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD^{tree}"); got != treeBefore {
		t.Fatalf("HEAD tree after squash = %q, want unchanged %q", got, treeBefore)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-list", "--count", "main"); got != "4" {
		t.Fatalf("commit count after squash = %q, want 4", got)
	}
	assertBackupRef(t, repo, "main", headBefore)
	if !hasToastAccessNode(h.ui, "Squashed 3 commits; "+multiBackupSentence("main", headBefore)) {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
	// The rewritten rows leave the selection with the reload.
	if n := h.app.historyView.selection.Len(); n != 0 {
		t.Fatalf("selection after the rewrite = %d rows, want none", n)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after squash = %q, want empty", got)
	}
}

// Squashing a run that includes HEAD works the same way: the rewritten tip
// carries the edited message, and the tree is untouched.
func TestHistoryMultiSquashIncludingHead(t *testing.T) {
	repo := newGitRepo(t, "hms-head")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CommitFile("q1.txt", "q one\n", "q one")
	q4 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q5 := repo.CommitFile("q3.txt", "q three\n", "q three")
	headBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	treeBefore := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD^{tree}")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiSquash(t, h, []string{q4, q5}, []string{"q two", "q three"})
	if !hasExactText(h.ui, "Squash 2 Commits") {
		t.Fatalf("squash dialog title missing; texts=%q", h.ui.Texts())
	}
	drainMultiRead(t, h)
	if got, want := multiRebaseUI(h.app).message, "q two\n\nq three"; got != want {
		t.Fatalf("pre-fill = %q, want %q", got, want)
	}
	if err := h.ui.Click("Commit message"); err != nil {
		t.Fatalf("click Commit message: %v", err)
	}
	h.ui.Command("selectAll")
	h.ui.Type("tip folded")
	h.ui.Frame()
	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("squash including HEAD failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"tip folded", "q one", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after squash = %v, want %v", subjects, want)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD^{tree}"); got != treeBefore {
		t.Fatalf("HEAD tree after squash = %q, want unchanged %q", got, treeBefore)
	}
	assertBackupRef(t, repo, "main", headBefore)
	assertFileBytes(t, repo, "q3.txt", "q three\n")
}

// Cmd+Enter in the message editor confirms exactly like the Squash button:
// one write runs, and the folded commit carries the edited message.
func TestHistoryMultiSquashCmdEnterConfirms(t *testing.T) {
	repo := newGitRepo(t, "hms-cmdenter")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiSquash(t, h, []string{q2, q3}, []string{"q two", "q three"})
	drainMultiRead(t, h)

	h.ui.Command("selectAll")
	h.ui.Type("cmd folded")
	h.ui.Frame()
	if box, ok := h.ui.AccessByRole(ui.RoleTextField, "Commit message"); !ok || !box.Focused {
		t.Fatalf("editor not focused before Cmd+Enter: %+v found=%v — the test would measure the window path, not the in-editor one", box, ok)
	}

	h.queue.PauseWorkers()
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the write is held")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("squash by Cmd+Enter failed: %v", err)
	}
	assertMultiDialogClosed(t, h)
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"cmd folded", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after squash = %v, want %v", subjects, want)
	}
}

// A blank message disables the confirmation, and Cmd+Enter does nothing at
// all: the dialog stays open and no write touches the repository.
func TestHistoryMultiSquashBlankMessageDisabled(t *testing.T) {
	repo := newGitRepo(t, "hms-blank")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiSquash(t, h, []string{q2, q3}, []string{"q two", "q three"})
	drainMultiRead(t, h)

	if err := h.ui.Click("Commit message"); err != nil {
		t.Fatalf("click Commit message: %v", err)
	}
	h.ui.Command("selectAll")
	h.ui.Type("   ")
	h.ui.Frame()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Squash"); !ok || !btn.Disabled {
		t.Fatalf("Squash with a blank message = %+v found=%v, want disabled", btn, ok)
	}
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.drain()
	if st := multiRebaseUI(h.app); !st.open {
		t.Error("Cmd+Enter with a blank message closed the dialog")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Cmd+Enter with a blank message ran a write that failed: %v", err)
	}
	assertQuickRepoUnchanged(t, repo, head, "3")
	assertNoBackupRef(t, repo)
	cancelMultiDialog(t, h)
}

// A failed message read shows the error and keeps the confirmation disabled —
// a rewrite must never start from messages the user did not see.
func TestHistoryMultiSquashMessageReadFailure(t *testing.T) {
	repo := newGitRepo(t, "hms-readfail")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := multiCommitMsg(t, repo, "q2.txt", "q two\n", "q two", "the body")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	isMessageLog := func(args []string) bool {
		return len(args) >= 2 && args[0] == "log" && args[1] == "-1"
	}
	installFailFirstExecutor(t, h, isMessageLog, errors.New("injected message read failure"))

	openMultiSquash(t, h, []string{q2, q3}, []string{"q two", "q three"})
	drainMultiRead(t, h)
	if !hasExactText(h.ui, "injected message read failure") {
		t.Fatalf("read error text missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Squash"); !ok || !btn.Disabled {
		t.Fatalf("Squash after the failed read = %+v found=%v, want disabled", btn, ok)
	}
	cancelMultiDialog(t, h)
	assertQuickRepoUnchanged(t, repo, head, "3")
	assertNoBackupRef(t, repo)
}

// Switching the repository closes the dialog and discards its message read:
// the read's late result — held back until after the switch — never lands in
// the draft, and reopening the dialog in the other repository reads its
// messages, never a leftover of the first one.
func TestHistoryMultiSquashLateMessageReadDiscardedOnRepoSwitch(t *testing.T) {
	repoA := newGitRepo(t, "hms-switch-a")
	repoA.CommitFile("base.txt", "base\n", "base commit")
	qa1 := multiCommitMsg(t, repoA, "qa1.txt", "alpha one\n", "alpha one", "alpha body one")
	qa2 := multiCommitMsg(t, repoA, "qa2.txt", "alpha two\n", "alpha two", "alpha body two")
	repoB := newGitRepo(t, "hms-switch-b")
	repoB.CommitFile("b.txt", "b\n", "commit in beta")
	qb1 := multiCommitMsg(t, repoB, "qb1.txt", "beta one\n", "beta one", "beta body one")
	qb2 := multiCommitMsg(t, repoB, "qb2.txt", "beta two\n", "beta two", "beta body two")

	h := newTestApp(t, repoB.StoreRepo())
	openHistoryPage(t, h, repoA.StoreRepo())

	// Select the pair first, then pause the workers so the only worker the
	// dialog spawns is its message read — the entered signal is the worker
	// itself.
	multiSelectRows(t, h, []string{qa1, qa2}, []string{"alpha one", "alpha two"})
	h.queue.PauseWorkers()
	row := commitRowLabel(qa1, "alpha one")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Squash 2 Commits…"); err != nil {
		t.Fatalf("choose Squash 2 Commits…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	readWorker := h.queue.WaitWorker(t)

	// Switch the repository while the read is in flight: resume first so the
	// switch's own load workers are never gated, then release the held
	// message read — its result can only land after the generation moved
	// past it.
	h.queue.ResumeWorkers()
	var savedID string
	for _, r := range h.store.Repos() {
		if r.Name == repoB.StoreRepo().Name {
			savedID = r.ID
		}
	}
	saved, ok := h.store.Get(savedID)
	if !ok {
		t.Fatal("seeded repository B missing from the store")
	}
	h.app.openRepo(saved)
	h.ui.Frame()
	h.queue.ReleaseWorker(readWorker)
	h.drain()

	st := multiRebaseUI(h.app)
	if st.open {
		t.Fatal("dialog still open after the repository switch")
	}
	if st.message != "" || len(st.hashes) != 0 {
		t.Fatalf("the late read landed in the draft: message=%q hashes=%v", st.message, st.hashes)
	}

	// Reopening the dialog in the other repository reads its messages.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History after switch: %v", err)
	}
	h.ui.Frame()
	openMultiSquash(t, h, []string{qb1, qb2}, []string{"beta one", "beta two"})
	drainMultiRead(t, h)
	if got, want := multiRebaseUI(h.app).message, "beta one\n\nbeta body one\n\nbeta two\n\nbeta body two"; got != want {
		t.Fatalf("message after reopening = %q, want %q", got, want)
	}
	cancelMultiDialog(t, h)
}

// --- squash guards ---

// openMultiSquashReady opens the squash dialog of the pair and waits for the
// messages, ready for the confirmation click.
func openMultiSquashReady(t *testing.T, h *testHarness, hashes []string, subjects []string) {
	t.Helper()
	openMultiSquash(t, h, hashes, subjects)
	drainMultiRead(t, h)
}

// An external commit after the dialog opened moves HEAD: the guard refuses
// the rebase, the dialog keeps its draft with the error showing, no backup
// ref is written, and every ref and byte of the repository is exactly as the
// external commit left it.
func TestHistoryMultiSquashGuardHeadMoved(t *testing.T) {
	repo := newGitRepo(t, "hms-guard-head")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiSquashReady(t, h, []string{q2, q3}, []string{"q two", "q three"})

	repo.WriteFile("other.txt", "other\n")
	repo.Git("add", "--", "other.txt")
	repo.Git("commit", "-m", "external commit")
	moved := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	assertMultiRefusal(t, h, "HEAD or the current branch changed")
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != moved {
		t.Fatalf("HEAD moved by the refused rebase: %q, want the external commit %q", got, moved)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-list", "--count", "main"); got != "4" {
		t.Fatalf("commit count after the refusal = %q, want 4", got)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree touched by the refused rebase: %q", out)
	}
	assertNoBackupRef(t, repo)
	cancelMultiDialog(t, h)
}

// Switching to another branch without moving HEAD still refuses the rebase:
// HEAD and the branch must both be exactly what the dialog captured.
func TestHistoryMultiSquashGuardBranchSwitched(t *testing.T) {
	repo := newGitRepo(t, "hms-guard-branch")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openMultiSquashReady(t, h, []string{q2, q3}, []string{"q two", "q three"})

	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	repo.Git("checkout", "-q", "-b", "other")
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != head {
		t.Fatal("fixture: checkout -b moved HEAD")
	}

	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	assertMultiRefusal(t, h, "HEAD or the current branch changed")
	if got := gitOutTrim(t, repo.Path(), "symbolic-ref", "--short", "HEAD"); got != "other" {
		t.Fatalf("the refused rebase switched back: %q, want other", got)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree touched by the refused rebase: %q", out)
	}
	assertNoBackupRef(t, repo)
	cancelMultiDialog(t, h)
}

// Uncommitted tracked changes refuse the rebase before Git runs: these
// actions offer no autostash choice, and every byte of the working tree and
// the index is exactly as before.
func TestHistoryMultiSquashGuardTrackedChanges(t *testing.T) {
	repo := newGitRepo(t, "hms-guard-dirty")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	repo.WriteFile("base.txt", "base\ndirty\n")
	openMultiSquashReady(t, h, []string{q2, q3}, []string{"q two", "q three"})
	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	assertMultiRefusal(t, h, "cannot rebase with uncommitted local changes")
	assertQuickRefsUnmoved(t, repo, head, "3")
	assertFileBytes(t, repo, "base.txt", "base\ndirty\n")
	assertNoBackupRef(t, repo)
	cancelMultiDialog(t, h)
}

// A chosen commit that is not on the current branch refuses the write —
// directly at the guard, because the menu never offers it: the live plan of
// the branch never contains it, and no ref, no byte and no backup moves.
func TestHistoryMultiSquashGuardCommitNotOnBranch(t *testing.T) {
	repo := newGitRepo(t, "hms-guard-fork")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	repo.CommitFile("q3.txt", "q three\n", "q three")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	repo.Git("checkout", "-qb", "side", q2)
	repo.WriteFile("side.txt", "side\n")
	repo.Git("add", "--", "side.txt")
	repo.Git("commit", "-m", "side only commit")
	sideHash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Checkout("main")

	live := git.New(&git.LocalExecutor{Dir: repo.Path()})
	stopped, err := ops.MultiRebaseWithGuard(live, "squash", head, "main", []string{q2, sideHash}, "folded")
	if stopped {
		t.Fatal("refused off-branch squash reported conflict stop")
	}
	if err == nil || !strings.Contains(err.Error(), "no longer on the current branch") {
		t.Fatalf("guarded squash of an off-branch commit = %v, want a not-on-branch refusal", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "main"); got != head {
		t.Fatalf("main moved by the refused rebase: %q, want %q", got, head)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "side"); got != sideHash {
		t.Fatalf("side moved by the refused rebase: %q, want %q", got, sideHash)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree touched by the refused rebase: %q", out)
	}
	assertNoBackupRef(t, repo)
}

// A non-adjacent pair fed straight to the guard refuses the write: the menu
// never offers it, but the guard is the second line and its live-plan
// adjacency check must hold on its own — a squashed pair split across
// unrelated commits would fold them together.
func TestHistoryMultiSquashGuardNonAdjacentRefused(t *testing.T) {
	repo := newGitRepo(t, "hms-guard-nonadjacent")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CommitFile("q1.txt", "q one\n", "q one")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	repo.CommitFile("q3.txt", "q three\n", "q three")
	q4 := repo.CommitFile("q4.txt", "q four\n", "q four")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	live := git.New(&git.LocalExecutor{Dir: repo.Path()})
	stopped, err := ops.MultiRebaseWithGuard(live, "squash", head, "main", []string{q2, q4}, "folded")
	if stopped {
		t.Fatal("refused non-adjacent squash reported conflict stop")
	}
	if err == nil || !strings.Contains(err.Error(), "no longer adjacent") {
		t.Fatalf("guarded squash of a non-adjacent pair = %v, want an adjacency refusal", err)
	}
	assertQuickRepoUnchanged(t, repo, head, "5")
	assertNoBackupRef(t, repo)
}

// A merge commit inside the range the rewrite would replay refuses the
// write — directly at the guard, because the menu disables the pair before
// the dialog can open — and the history stays exactly as it was.
func TestHistoryMultiSquashGuardMergeInRange(t *testing.T) {
	repo := newGitRepo(t, "hms-guard-merge")
	repo.CommitFile("base.txt", "base\n", "base commit")
	q2 := repo.CommitFile("q2.txt", "q two\n", "q two")
	// The merge lands above the chosen pair, inside the replay range.
	repo.Git("checkout", "-qb", "side", q2)
	repo.WriteFile("side.txt", "side\n")
	repo.Git("add", "--", "side.txt")
	repo.Git("commit", "-m", "side commit")
	repo.Checkout("main")
	repo.Git("merge", "--no-ff", "-m", "merge side", "side")
	q3 := repo.CommitFile("q3.txt", "q three\n", "q three")
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	logBefore := repo.Git("log", "--format=%H", "main")

	// The pair q2 + q three sandwiches the merge: the live range plan fails.
	live := git.New(&git.LocalExecutor{Dir: repo.Path()})
	stopped, err := ops.MultiRebaseWithGuard(live, "squash", head, "main", []string{q2, q3}, "folded")
	if stopped {
		t.Fatal("refused merge-in-range squash reported conflict stop")
	}
	if err == nil || !strings.Contains(err.Error(), "merge commit") {
		t.Fatalf("guarded squash across a merge = %v, want a merge refusal", err)
	}
	if got := repo.Git("log", "--format=%H", "main"); got != logBefore {
		t.Fatalf("history changed by the refused rebase:\nbefore %q\nafter  %q", logBefore, got)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree touched by the refused rebase: %q", out)
	}
	assertNoBackupRef(t, repo)
}
