package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// mergedDeleteFixture builds a repository whose main holds two commits:
// merged-one at the base, merged-two at the tip of a fast-forwarded topic,
// unmerged with a commit main does not contain, and pin-me at the base —
// the merged branch a pin must keep out of the deletion list.
func mergedDeleteFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CreateBranch("merged-one")
	repo.CreateBranch("pin-me")
	repo.Git("checkout", "-q", "-b", "merged-two")
	repo.CommitFile("b.txt", "two\n", "topic work")
	repo.Checkout("main")
	repo.Git("merge", "-q", "--ff-only", "merged-two")
	repo.Git("checkout", "-q", "-b", "unmerged", "HEAD~1")
	repo.CommitFile("c.txt", "three\n", "unmerged work")
	repo.Checkout("main")
	return repo
}

// assertBranchGone fails the test when the repository still has the branch,
// proven through git show-ref as the verification commands do.
func assertBranchGone(t *testing.T, repo *gitRepoFixture, name string) {
	t.Helper()
	out, err := tryGitCommand(repo.Path(), "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	if err == nil {
		t.Fatalf("refs/heads/%s still exists after the deletion: %s", name, out)
	}
}

// assertBranchPresent fails the test when the repository lost the branch.
func assertBranchPresent(t *testing.T, repo *gitRepoFixture, name string) {
	t.Helper()
	out, err := tryGitCommand(repo.Path(), "show-ref", "--verify", "--quiet", "refs/heads/"+name)
	if err != nil {
		t.Fatalf("refs/heads/%s missing: %v\n%s", name, err, out)
	}
}

// batchDeleteChecked fails the test unless the Delete Branches dialog is
// open with exactly the wanted branch names checked.
func wantBatchDeleteRows(t *testing.T, h *testHarness, want ...string) {
	t.Helper()
	if !hasExactText(h.ui, "Delete Branches") {
		t.Fatalf("Delete Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	for _, name := range want {
		if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, name); !ok {
			t.Fatalf("branch %q missing from the Delete Branches dialog; texts=%q", name, h.ui.Texts())
		}
	}
}

// chooseMergedDeleteItem right-clicks the Branches header and chooses the
// merged-deletion item of target, draining the background read afterwards.
func chooseMergedDeleteItem(t *testing.T, h *testHarness, target string) {
	t.Helper()
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete Branches Merged into " + target + "…"); err != nil {
		t.Fatalf("choose Delete Branches Merged into %s…: %v", target, err)
	}
	h.drain()
}

// The header menu names the target of the deletion: the repository's
// MainBranch setting when a branch of that name exists, main otherwise,
// master when there is no main, and a disabled item when none of them is a
// local branch.
func TestMergedDeleteMenuItemTargetSelection(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-target-main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	menu := h.ui.Menu()
	found := false
	for _, item := range menu {
		if item == "Delete Branches Merged into main…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Branches menu %q missing the main-targeted item", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// A repository with master and no main targets master.
	masterRepo := newGitRepo(t, "merged-target-master")
	masterRepo.CommitFile("a.txt", "one\n", "initial commit")
	masterRepo.Git("branch", "-m", "main", "master")
	h2 := newTestApp(t)
	h2.openRepo(masterRepo.StoreRepo())
	h2.drain()
	if err := h2.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h2.ui.Frame()
	menu = h2.ui.Menu()
	found = false
	for _, item := range menu {
		if item == "Delete Branches Merged into master…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Branches menu %q missing the master-targeted item", menu)
	}
	h2.ui.CloseMenu()
	h2.ui.Frame()

	// The MainBranch setting wins over main when its branch exists.
	settingRepo := mergedDeleteFixture(t, "merged-target-setting")
	h3 := newTestApp(t)
	saved3 := h3.openRepo(settingRepo.StoreRepo())
	local := saved3.Local
	local.MainBranch = "trunk"
	if err := h3.store.UpdateLocal(saved3.ID, local); err != nil {
		t.Fatalf("save MainBranch: %v", err)
	}
	h3.drain()
	settingRepo.Git("branch", "trunk")
	h3.app.session.Reload()
	h3.drain()
	if err := h3.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h3.ui.Frame()
	menu = h3.ui.Menu()
	found = false
	for _, item := range menu {
		if item == "Delete Branches Merged into trunk…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Branches menu %q missing the trunk-targeted item", menu)
	}
	h3.ui.CloseMenu()
	h3.ui.Frame()

	// Neither the setting nor main nor master: the item disables.
	plainRepo := newGitRepo(t, "merged-target-none")
	plainRepo.CommitFile("a.txt", "one\n", "initial commit")
	plainRepo.Git("branch", "-m", "main", "dev")
	h4 := newTestApp(t)
	h4.openRepo(plainRepo.StoreRepo())
	h4.drain()
	if err := h4.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h4.ui.Frame()
	err := h4.ui.ChooseMenuItem("Delete Branches Merged…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		menu = h4.ui.Menu()
		t.Fatalf("merged deletion without a target: err=%v, want a disabled refusal (menu %q)", err, menu)
	}
	dismissMenu(t, h4)
}

// The dialog lists exactly the branches merged into the target — the
// hidden ones included — excluding the target itself, the checked-out
// branch and the pinned ones; confirming deletes the checked rows only.
func TestMergedDeleteDialogListsAndDeletes(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-dialog")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Pin one merged branch and hide another: the pin excludes, the hide
	// does not — hidden branches join the list exactly as visible ones do.
	chooseRefMenuItem(t, h, "pin-me", "Pin")
	chooseRefMenuItem(t, h, "merged-two", "Hide")

	chooseMergedDeleteItem(t, h, "main")

	wantBatchDeleteRows(t, h, "merged-one", "merged-two")
	for _, absent := range []string{"main", "unmerged", "pin-me"} {
		if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, absent); ok {
			t.Fatalf("%s is listed in the Delete Branches dialog; texts=%q", absent, h.ui.Texts())
		}
	}

	// Uncheck merged-two: it survives the deletion the confirm runs.
	if err := h.ui.Click("merged-two"); err != nil {
		t.Fatalf("uncheck merged-two: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	clickDialogButton(t, h, "Confirm Delete Branches")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected deletion error: %v", err)
	}
	assertBranchGone(t, repo, "merged-one")
	assertBranchPresent(t, repo, "merged-two")
	assertBranchPresent(t, repo, "unmerged")
	assertBranchPresent(t, repo, "pin-me")
	assertBranchPresent(t, repo, "main")
}

// With nothing merged into the target beyond the exclusions the choice
// answers with the toast instead of opening the dialog.
func TestMergedDeleteNothingMergedToast(t *testing.T) {
	repo := newGitRepo(t, "merged-none")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("checkout", "-q", "-b", "unmerged")
	repo.CommitFile("b.txt", "two\n", "unmerged work")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseMergedDeleteItem(t, h, "main")

	if !h.ui.HasText("No other branches are merged into main.") {
		t.Fatalf("empty-result toast missing; texts=%q", h.ui.Texts())
	}
	if hasExactText(h.ui, "Delete Branches") {
		t.Fatal("Delete Branches dialog opened with nothing to delete")
	}
}

// A branch that moved after the snapshot — its hash no longer the one the
// read reports — never joins the list: the deletion confirms only what the
// repository still verifies.
func TestMergedDeleteStaleHashExcluded(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-stale")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Move merged-one onto main's tip outside the app, after the snapshot:
	// the read reports the new commit, the snapshot still the old one, and
	// the mismatch keeps the branch out of the list. The branch stays
	// merged either way — only the staleness decides.
	repo.Git("branch", "-f", "merged-one", "main")

	chooseMergedDeleteItem(t, h, "main")

	wantBatchDeleteRows(t, h, "merged-two")
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "merged-one"); ok {
		t.Fatalf("stale merged-one is listed in the Delete Branches dialog; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel dialog: %v", err)
	}
	h.ui.Frame()
}

// Switching repositories while the read runs drops its answer: the new
// repository shows neither the dialog nor a toast of the old one.
func TestMergedDeleteRepoSwitchDropsResult(t *testing.T) {
	repoA := mergedDeleteFixture(t, "merged-switch-a")
	repoB := newGitRepo(t, "merged-switch-b")
	repoB.CommitFile("b.txt", "b\n", "b commit")

	h := newTestApp(t, repoB.StoreRepo())
	h.openRepo(repoA.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete Branches Merged into main…"); err != nil {
		t.Fatalf("choose merged deletion: %v", err)
	}
	read := h.queue.WaitWorker(t)

	h.openRepo(repoB.StoreRepo())
	load := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(read)
	h.queue.ReleaseWorker(load)
	h.queue.ResumeWorkers()
	h.drain()

	if hasExactText(h.ui, "Delete Branches") {
		t.Fatal("Delete Branches dialog opened in the new repository")
	}
	if h.ui.HasText("No other branches are merged into") {
		t.Fatalf("merged-deletion toast leaked into the new repository; texts=%q", h.ui.Texts())
	}
	if !h.app.session.Loaded() {
		t.Fatal("new repository did not load after the switch")
	}
}

// While a write runs the item disables; when no operation is in progress
// it answers the read's failure with the error's own text.
func TestMergedDeleteDisabledWhileBusy(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-busy")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	doubleClick(t, h.ui, "merged-one")
	write := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the checkout worker is held")
	}

	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	err := h.ui.ChooseMenuItem("Delete Branches Merged into main…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("merged deletion while busy: err=%v, want a disabled refusal", err)
	}
	dismissMenu(t, h)

	h.queue.ReleaseWorker(write)
	h.queue.ResumeWorkers()
	h.drain()
}

// A read that fails — the target verified at menu time is gone when the
// scan runs — surfaces as the error's own text, never as an empty list.
func TestMergedDeleteReadFailureToast(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-failure")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Rename main away outside the app after the snapshot: the menu still
	// offers the deletion of its staleness, and the read must fail rather
	// than answer an empty list.
	repo.Git("branch", "-m", "main", "renamed-main")

	chooseMergedDeleteItem(t, h, "main")

	if !h.ui.HasText("verify branch main") {
		t.Fatalf("read failure toast missing the error's own text; texts=%q", h.ui.Texts())
	}
	if hasExactText(h.ui, "Delete Branches") {
		t.Fatal("Delete Branches dialog opened on a failed read")
	}
}

// A failed merged-branch read redacts embedded credentials before surfacing
// the error in the toast.
func TestMergedDeleteReadFailureRedactsCredentials(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-redact")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	r := h.app.session.Repo()
	if r == nil {
		t.Fatal("no open repository to wrap")
	}
	orig := r.Exec
	const secret = "top-secret-merged-token"
	r.Exec = &failFirstRunExecutor{
		real: orig,
		args: func(args []string) bool {
			return len(args) > 0 && args[0] == "show-ref"
		},
		err: errors.New("fatal: unable to access 'https://alice:" + secret + "@example.com/repo.git': failed"),
	}
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		r.Exec = orig
	})

	chooseMergedDeleteItem(t, h, "main")

	for _, txt := range h.ui.Texts() {
		if strings.Contains(txt, secret) || strings.Contains(txt, "alice:") {
			t.Fatalf("read failure toast leaked credential secret: %q", txt)
		}
	}
	if !h.ui.HasText("https://example.com/repo.git") {
		t.Fatalf("read failure toast missing redacted error text; texts=%q", h.ui.Texts())
	}
	if hasExactText(h.ui, "Delete Branches") {
		t.Fatal("Delete Branches dialog opened on a failed read")
	}
}

// Even when the checked-out branch is not the target branch and is itself
// merged into the target, it is excluded from the merged-branch deletion
// list; when it is the only other merged branch, the empty-result toast
// appears instead of opening or silently skipping the dialog.
func TestMergedDeleteExcludesCurrentNonTargetBranch(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-current-nontarget")
	repo.Checkout("merged-one")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// merged-one is checked out and merged into main: it must not appear
	// alongside merged-two and pin-me.
	chooseMergedDeleteItem(t, h, "main")
	wantBatchDeleteRows(t, h, "merged-two", "pin-me")
	for _, absent := range []string{"merged-one", "main", "unmerged"} {
		if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, absent); ok {
			t.Fatalf("%s is listed in the Delete Branches dialog; texts=%q", absent, h.ui.Texts())
		}
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel dialog: %v", err)
	}
	h.ui.Frame()

	// Pin the other two merged branches so only the checked-out merged-one
	// remains merged into main: choosing the action must toast the empty
	// remainder rather than passing the current branch to the dialog.
	chooseRefMenuItem(t, h, "merged-two", "Pin")
	chooseRefMenuItem(t, h, "pin-me", "Pin")
	chooseMergedDeleteItem(t, h, "main")

	if !h.ui.HasText("No other branches are merged into main.") {
		t.Fatalf("empty-result toast missing when only the checked-out branch is merged; texts=%q", h.ui.Texts())
	}
	if hasExactText(h.ui, "Delete Branches") {
		t.Fatal("Delete Branches dialog opened when only the checked-out branch was merged")
	}
}

// While a merge is in progress, the Branches header menu disables the
// merged-branch deletion item.
func TestMergedDeleteDisabledDuringMerge(t *testing.T) {
	repo := newGitRepo(t, "merged-in-progress")
	repo.CommitFile("conflict.txt", "base\n", "base commit")
	repo.Git("checkout", "-q", "-b", "side")
	repo.CommitFile("conflict.txt", "side\n", "side change")
	repo.Checkout("main")
	repo.CommitFile("conflict.txt", "main\n", "main change")
	if _, err := tryGitCommand(repo.Path(), "merge", "side"); err == nil {
		t.Fatal("expected merge conflict fixture to fail git merge")
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if state := h.app.session.Snapshot().Status.State; state != "merge" {
		t.Fatalf("fixture status state = %q, want merge", state)
	}
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	err := h.ui.ChooseMenuItem("Delete Branches Merged into main…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("merged deletion during merge: err=%v, want a disabled refusal", err)
	}
	dismissMenu(t, h)
}

// A merged branch that another worktree has checked out stays out of the
// list: git refuses to delete it, and one refused branch in a list the app
// put together itself reads as an error of the user's choice.
func TestMergedDeleteExcludesBranchOfOtherWorktree(t *testing.T) {
	repo := mergedDeleteFixture(t, "merged-worktree")
	repo.Git("worktree", "add", "-q", filepath.Join(t.TempDir(), "wt"), "merged-one")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseMergedDeleteItem(t, h, "main")
	wantBatchDeleteRows(t, h, "merged-two", "pin-me")
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "merged-one"); ok {
		t.Fatalf("merged-one is checked out in another worktree and listed in the Delete Branches dialog; texts=%q", h.ui.Texts())
	}
	clickDialogButton(t, h, "Confirm Delete Branches")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected deletion error: %v", err)
	}
	assertBranchGone(t, repo, "merged-two")
	assertBranchGone(t, repo, "pin-me")
	assertBranchPresent(t, repo, "merged-one")

	// merged-one is all that is left: nothing to offer.
	chooseMergedDeleteItem(t, h, "main")
	if !h.ui.HasText("No other branches are merged into main.") {
		t.Fatalf("empty-result toast missing when only the worktree's branch is merged; texts=%q", h.ui.Texts())
	}
	if hasExactText(h.ui, "Delete Branches") {
		t.Fatal("Delete Branches dialog opened when only the worktree's branch was merged")
	}
}
