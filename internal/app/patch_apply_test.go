package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
)

// stubPatchPicker replaces the system open dialog of Apply Patch… with fn for
// the test and restores the production picker afterwards.
func stubPatchPicker(t *testing.T, fn func() (string, error)) {
	t.Helper()
	prev := pickPatchFileFn
	pickPatchFileFn = func(_ *mygo.Window, _ string) (string, error) { return fn() }
	t.Cleanup(func() { pickPatchFileFn = prev })
}

// writeTestPatchFile writes content to a patch file inside the test's temporary
// directory and returns its path.
func writeTestPatchFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write patch file %s: %v", name, err)
	}
	return path
}

// makeChangePatch diffs the worktree change of rel in repo into patch text
// and puts the file back, so the patch applies to the repository as it is.
func makeChangePatch(t *testing.T, repo *gitRepoFixture, rel, content string) string {
	t.Helper()
	repo.WriteFile(rel, content)
	patch := repo.Git("diff")
	repo.Git("checkout", "-q", "--", rel)
	if !strings.Contains(patch, "diff --git") {
		t.Fatalf("fixture: no diff produced for %s", rel)
	}
	return patch
}

// makeNewFilePatch diffs the new file rel of repo into patch text through
// intent-to-add and removes the file again, so the patch adds it cleanly.
func makeNewFilePatch(t *testing.T, repo *gitRepoFixture, rel, content string) string {
	t.Helper()
	repo.WriteFile(rel, content)
	repo.Git("add", "-N", "--", rel)
	patch := repo.Git("diff")
	repo.Git("reset", "-q", "--", rel)
	if err := os.Remove(filepath.Join(repo.Path(), rel)); err != nil {
		t.Fatalf("remove fixture file %s: %v", rel, err)
	}
	if !strings.Contains(patch, "new file mode") {
		t.Fatalf("fixture: no new-file diff produced for %s:\n%s", rel, patch)
	}
	return patch
}

// amConflictFixture builds base (f.txt "line") with a side branch whose one
// commit rewrites f.txt to "patched", exported as a mailbox patch, while main
// rewrites the same line to "diverged": applying the mailbox stops git am on
// a content conflict in f.txt.
func amConflictFixture(t *testing.T, repo *gitRepoFixture) string {
	t.Helper()
	repo.CommitFile("f.txt", "line\n", "base commit")
	repo.CreateBranch("side")
	repo.Checkout("side")
	repo.WriteFile("f.txt", "patched\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-m", "change f to patched")
	patch := repo.Git("format-patch", "--stdout", "-1")
	repo.Checkout("main")
	repo.CommitFile("f.txt", "diverged\n", "main diverges")
	if !strings.HasPrefix(patch, "From ") {
		t.Fatalf("fixture: no mailbox patch produced:\n%s", patch)
	}
	return patch
}

// patchDialogOpen reports whether the Apply Patch dialog is on screen.
func patchDialogOpen(h *testHarness) bool {
	_, ok := h.ui.AccessByRole(ui.RoleDialog, "Apply Patch")
	return ok
}

// clickApplyPatchMenu chooses Apply Patch… from the menu bar and drains until
// the picker, the file read and the first prediction are all done, then
// requires the dialog open.
func clickApplyPatchMenu(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, menuIDApplyPatch)
	h.drain()
	if !patchDialogOpen(h) {
		t.Fatalf("the Apply Patch dialog did not open; texts=%q", h.ui.Texts())
	}
}

// tickPatchOption clicks one checkbox of the dialog and drains the prediction
// the change starts.
func tickPatchOption(t *testing.T, h *testHarness, label string) {
	t.Helper()
	if err := h.ui.Click(label); err != nil {
		t.Fatalf("tick %q: %v\ntexts=%q", label, err, h.ui.Texts())
	}
	h.drain()
}

// confirmPatchApply clicks the dialog's Apply button and drains the write and
// the reload after it.
func confirmPatchApply(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("Confirm Apply Patch"); err != nil {
		t.Fatalf("click Apply: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
}

// treeSnapshot captures the index entry list and the bytes of every file in
// the working tree except .git, so a failed apply can be proven byte-exact
// against what was there before.
func treeSnapshot(t *testing.T, repo *gitRepoFixture) (lsFiles, porcelain string, files map[string][]byte) {
	t.Helper()
	lsFiles = repo.Git("ls-files", "-s")
	porcelain = repo.Git("status", "--porcelain")
	files = map[string][]byte{}
	root := repo.Path()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		if rel == ".git" || strings.HasPrefix(rel, ".git"+string(os.PathSeparator)) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info.IsDir() {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		files[rel] = data
		return nil
	})
	if err != nil {
		t.Fatalf("walk working tree: %v", err)
	}
	return lsFiles, porcelain, files
}

// requireTreeUnchanged requires the repository's index list, status output
// and every captured working-tree file byte-exactly as the snapshot, with no
// file added or missing.
func requireTreeUnchanged(t *testing.T, repo *gitRepoFixture, lsFiles, porcelain string, files map[string][]byte) {
	t.Helper()
	if got := repo.Git("ls-files", "-s"); got != lsFiles {
		t.Fatalf("git ls-files -s changed:\nwas %q\nnow %q", lsFiles, got)
	}
	if got := repo.Git("status", "--porcelain"); got != porcelain {
		t.Fatalf("git status --porcelain changed:\nwas %q\nnow %q", porcelain, got)
	}
	afterLs, afterPorcelain, afterFiles := treeSnapshot(t, repo)
	_ = afterLs
	_ = afterPorcelain
	if len(afterFiles) != len(files) {
		t.Fatalf("working tree file count changed: was %d, now %d", len(files), len(afterFiles))
	}
	for rel, want := range files {
		got, ok := afterFiles[rel]
		if !ok {
			t.Fatalf("working tree file %s missing after the failed apply", rel)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("working tree file %s changed:\nwas %q\nnow %q", rel, want, got)
		}
	}
}

// serverPatchText restores the trailing newline RunGit strips from the end of
// the command output: a patch file must end in a newline or git reads it as
// corrupt.
func serverPatchText(out string) string {
	if !strings.HasSuffix(out, "\n") {
		return out + "\n"
	}
	return out
}

// Choosing Apply Patch… and canceling the system open dialog runs no git
// command and opens nothing.
func TestPatchApplyCancelPickerRunsNothing(t *testing.T) {
	repo := newGitRepo(t, "patchapply-cancel")
	repo.CommitFile("f.txt", "line\n", "base commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rec := installGitRecorder(t, h)

	stubPatchPicker(t, func() (string, error) { return "", nil })
	clickMenuItem(t, rig, menuIDApplyPatch)
	h.drain()

	if patchDialogOpen(h) {
		t.Fatal("a canceled picker opened the Apply Patch dialog")
	}
	if got := rec.mark(); got != 0 {
		t.Fatalf("a canceled picker ran %d git command(s), want 0", got)
	}
	if patchApplyUI(h.app).open {
		t.Fatal("the dialog state opened after a canceled picker")
	}
}

// Without a repository the item is disabled and choosing it starts no picker
// and opens nothing.
func TestPatchApplyDisabledWithoutRepo(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	if it := menuItem(t, rig, menuIDApplyPatch); it.IsEnabled() {
		t.Fatal("Apply Patch… is enabled without a repository")
	}
	calls := 0
	stubPatchPicker(t, func() (string, error) {
		calls++
		return "", nil
	})
	clickMenuItem(t, rig, menuIDApplyPatch)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("a click without a repository posted %d callback(s), want 0", ran)
	}
	if calls != 0 {
		t.Fatalf("the picker ran %d time(s) without a repository, want 0", calls)
	}
	if patchDialogOpen(h) {
		t.Fatal("a click without a repository opened the dialog")
	}
}

// The Apply button waits for the first prediction: while the check is still
// out the button is disabled, and once it answers the button is enabled —
// even when the answer is a conflict, because git itself decides the apply.
func TestPatchApplyButtonFollowsCheck(t *testing.T) {
	repo := newGitRepo(t, "patchapply-button")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeChangePatch(t, repo, "f.txt", "patched\n")
	patchPath := writeTestPatchFile(t, "change.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	h.queue.PauseWorkers()
	clickMenuItem(t, rig, menuIDApplyPatch)
	picker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(picker)
	h.queue.RunNext(t) // the picker's completion opens the dialog and starts the check
	checkWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !patchDialogOpen(h) {
		t.Fatalf("the dialog did not open behind the paused check; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Apply Patch"); !ok || !btn.Disabled {
		t.Fatalf("Apply before the first check = %+v found=%v, want present and disabled", btn, ok)
	}
	if !h.ui.HasText("Checking…") {
		t.Fatalf("the pending check does not read as Checking…; texts=%q", h.ui.Texts())
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(checkWorker)
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Apply Patch"); !ok || btn.Disabled {
		t.Fatalf("Apply after the first check = %+v found=%v, want present and enabled", btn, ok)
	}
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the prediction line missing; texts=%q", h.ui.Texts())
	}

	// Close the dialog so its generation does not leak into other state.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// A patch adding a file applies cleanly to the working tree: the file
// appears, nothing is staged, the toast names the file, and applying the same
// patch reversed takes the file back out exactly as it was.
func TestPatchApplyCleanWorktreeAndReverse(t *testing.T) {
	repo := newGitRepo(t, "patchapply-clean")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeNewFilePatch(t, repo, "added.txt", "hello\n")
	patchPath := writeTestPatchFile(t, "add.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	if !h.ui.HasText("add.patch") {
		t.Fatalf("the dialog does not show the file name; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the first prediction is not clean; texts=%q", h.ui.Texts())
	}
	for _, label := range []string{"Stage changes", "Three-way merge", "Reverse", "Create commits"} {
		box, ok := h.ui.AccessByRole(ui.RoleCheckBox, label)
		if !ok {
			t.Fatalf("checkbox %q missing; texts=%q", label, h.ui.Texts())
		}
		if box.Checked {
			t.Errorf("checkbox %q is ticked by default", label)
		}
	}
	if box, _ := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !box.Disabled {
		t.Error("Create commits is enabled on a plain diff without a commit header")
	}

	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the clean apply recorded an error: %v", err)
	}
	if patchDialogOpen(h) {
		t.Fatal("the dialog stayed open after a successful apply")
	}
	if !h.ui.HasText("Applied add.patch") {
		t.Fatalf("the success toast is missing; texts=%q", h.ui.Texts())
	}
	assertFileBytes(t, repo, "added.txt", "hello\n")
	if out := strings.TrimSpace(repo.Git("diff", "--cached", "--name-only")); out != "" {
		t.Fatalf("the plain apply staged files: %q", out)
	}

	// Reopen and apply the same patch reversed: the file leaves again.
	clickApplyPatchMenu(t, h, rig)
	tickPatchOption(t, h, "Reverse")
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the reverse prediction is not clean; texts=%q", h.ui.Texts())
	}
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the reverse apply recorded an error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "added.txt")); !os.IsNotExist(err) {
		t.Fatalf("added.txt survived the reverse apply: err=%v", err)
	}
	assertFileBytes(t, repo, "f.txt", "line\n")
}

// Ticking Stage applies the patch to the index as well as the working tree:
// the added file is staged.
func TestPatchApplyStageStagesIndex(t *testing.T) {
	repo := newGitRepo(t, "patchapply-stage")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeNewFilePatch(t, repo, "added.txt", "hello\n")
	patchPath := writeTestPatchFile(t, "add.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	tickPatchOption(t, h, "Stage changes")
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the staged apply recorded an error: %v", err)
	}
	assertFileBytes(t, repo, "added.txt", "hello\n")
	if out := strings.TrimSpace(repo.Git("diff", "--cached", "--name-only")); out != "added.txt" {
		t.Fatalf("staged files = %q, want added.txt", out)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "A  added.txt" {
		t.Fatalf("status = %q, want the added file staged", out)
	}
}

// Changing the options re-runs the prediction, and a check finishing late
// never overwrites the answer of the newer one: the prediction of the final
// options is what the dialog shows.
func TestPatchApplyRechecksAndDropsStaleResults(t *testing.T) {
	repo := newGitRepo(t, "patchapply-stale")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeNewFilePatch(t, repo, "added.txt", "hello\n")
	patchPath := writeTestPatchFile(t, "add.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rec := installGitRecorder(t, h)
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("fixture: the first prediction is not clean; texts=%q", h.ui.Texts())
	}
	checksAfterOpen := rec.countInvocations(gitCall("apply"))

	// Ticking Reverse re-checks: the reverse of an add cannot apply to a tree
	// without the file, so the line reports the failure instead of the clean
	// answer the forward prediction had.
	tickPatchOption(t, h, "Reverse")
	if !h.ui.HasText("Cannot apply:") {
		t.Fatalf("the reverse prediction does not report the failure; texts=%q", h.ui.Texts())
	}
	if rec.countInvocations(gitCall("apply")) <= checksAfterOpen {
		t.Fatal("ticking Reverse did not re-run the prediction")
	}
	tickPatchOption(t, h, "Reverse")
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("unticking Reverse did not return the prediction to clean; texts=%q", h.ui.Texts())
	}

	// Stale drop: hold every worker, drive two checks, and let the newer one
	// land first. The older answer arriving afterwards must be dropped.
	h.queue.PauseWorkers()
	if err := h.ui.Click("Reverse"); err != nil {
		t.Fatalf("tick Reverse for the stale sequence: %v", err)
	}
	h.ui.Frame()
	older := h.queue.WaitWorker(t)
	if err := h.ui.Click("Reverse"); err != nil {
		t.Fatalf("untick Reverse for the stale sequence: %v", err)
	}
	h.ui.Frame()
	newer := h.queue.WaitWorker(t)

	h.queue.ReleaseWorker(newer)
	h.queue.RunNext(t)
	h.ui.Frame()
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the newer prediction did not land; texts=%q", h.ui.Texts())
	}

	h.queue.ReleaseWorker(older)
	h.queue.RunNext(t)
	h.ui.Frame()
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the late older prediction overwrote the newer one; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Cannot apply:") {
		t.Fatalf("the stale failure answer survived; texts=%q", h.ui.Texts())
	}
	h.queue.ResumeWorkers()

	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// A patch that cannot apply predicts the conflict, and applying it without
// the three-way option fails: the working tree and the index stay byte-exact
// as before, the dialog stays open with git's own words, and nothing is
// staged. Applying it with Three-way merge leaves the conflict in the file.
func TestPatchApplyConflictFailureAndThreeWay(t *testing.T) {
	repo := newGitRepo(t, "patchapply-conflict")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeChangePatch(t, repo, "f.txt", "patched\n")
	patchPath := writeTestPatchFile(t, "conflict.patch", patch)
	repo.CommitFile("f.txt", "diverged\n", "main diverges")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	lsFiles, porcelain, files := treeSnapshot(t, repo)
	indexBytes, err := os.ReadFile(filepath.Join(repo.Path(), ".git", "index"))
	if err != nil {
		t.Fatalf("read .git/index: %v", err)
	}

	clickApplyPatchMenu(t, h, rig)
	if !h.ui.HasText("Conflicts:") {
		t.Fatalf("the prediction does not report the conflict; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("three-way") {
		t.Fatalf("the conflict line misses the three-way hint; texts=%q", h.ui.Texts())
	}
	// A conflict does not disable Apply: git decides.
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Apply Patch"); !ok || btn.Disabled {
		t.Fatalf("Apply with a conflicting patch = %+v found=%v, want enabled", btn, ok)
	}

	confirmPatchApply(t, h)
	if !patchDialogOpen(h) {
		t.Fatal("the dialog closed after the failed apply")
	}
	if !h.ui.HasText("patch does not apply") {
		t.Fatalf("the dialog does not show git's own words; texts=%q", h.ui.Texts())
	}
	requireTreeUnchanged(t, repo, lsFiles, porcelain, files)
	if after, err := os.ReadFile(filepath.Join(repo.Path(), ".git", "index")); err != nil || !bytes.Equal(after, indexBytes) {
		t.Fatalf(".git/index changed across the failed apply: err=%v same=%v", err, bytes.Equal(after, indexBytes))
	}

	// The same patch with Three-way merge leaves the conflict in the file.
	tickPatchOption(t, h, "Three-way merge")
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the three-way conflict apply recorded no error, though git reports the conflict as failure")
	}
	content, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("read f.txt: %v", err)
	}
	if !strings.Contains(string(content), "<<<<<<<") {
		t.Fatalf("f.txt holds no conflict markers after the three-way apply: %q", content)
	}
	if out := repo.Git("ls-files", "-u"); !strings.Contains(out, "f.txt") {
		t.Fatalf("no conflict stages for f.txt after the three-way apply: %q", out)
	}
	if !h.app.session.Snapshot().Status.Conflicted() {
		t.Fatalf("session status did not refresh to conflicted after three-way apply: %+v", h.app.session.Snapshot().Status)
	}

	// Dismissing the dialog reveals the refreshed conflicted file in Local
	// Changes so the user can resolve it immediately.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Mark Resolved f.txt"); !ok {
		t.Fatalf("conflicted f.txt is not visible in Local Changes after three-way apply; texts=%q", h.ui.Texts())
	}

	// Restore the repository so the harness cleanup sees no half state.
	repo.Git("reset", "--hard", "-q")
	h.app.session.Reload()
	h.drain()
}

// A mailbox patch of two commits applies as two commits with their original
// authors and subjects when Create commits is ticked; the checkbox excludes
// Reverse in both directions.
func TestPatchApplyCreateCommits(t *testing.T) {
	repo := newGitRepo(t, "patchapply-commits")
	repo.CommitFile("f.txt", "line\n", "base commit")
	repo.CreateBranch("side")
	repo.Checkout("side")
	repo.WriteFile("g.txt", "l1\n")
	repo.Git("add", "--", "g.txt")
	repo.Git("-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-m", "add g file")
	repo.WriteFile("g.txt", "l1\nl2\n")
	repo.Git("-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-a", "-m", "extend g file")
	patch := repo.Git("format-patch", "--stdout", "main")
	repo.Checkout("main")
	patchPath := writeTestPatchFile(t, "series.patch", patch)
	headBefore := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits")
	if !ok || box.Disabled {
		t.Fatalf("Create commits = %+v found=%v, want present and enabled on a mailbox patch", box, ok)
	}

	// Ticking Reverse disables Create commits; unticking Reverse and ticking
	// Create commits disables Reverse in turn.
	tickPatchOption(t, h, "Reverse")
	if box, _ := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !box.Disabled {
		t.Fatal("Create commits is enabled while Reverse is ticked")
	}
	tickPatchOption(t, h, "Reverse")
	tickPatchOption(t, h, "Create commits")
	if box, _ := h.ui.AccessByRole(ui.RoleCheckBox, "Reverse"); !box.Disabled {
		t.Fatal("Reverse is enabled while Create commits is ticked")
	}
	if box, _ := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !box.Checked {
		t.Fatal("Create commits did not stay ticked")
	}

	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the mailbox apply recorded an error: %v", err)
	}
	if patchDialogOpen(h) {
		t.Fatal("the dialog stayed open after the mailbox apply")
	}
	log := repo.Git("log", "-2", "--format=%an|%ae|%s")
	want := "Patch Author|patch.author@example.com|extend g file\nPatch Author|patch.author@example.com|add g file\n"
	if log != want {
		t.Fatalf("git log -2 = %q, want the patch authors and subjects:\n%q", log, want)
	}
	committer := strings.TrimSpace(repo.Git("log", "-1", "--format=%cn"))
	if committer != "Branchline Test" {
		t.Fatalf("committer of the applied commits = %q, want the repository's own user", committer)
	}
	if head := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); head == headBefore {
		t.Fatalf("HEAD did not move: %q", head)
	}
	assertFileBytes(t, repo, "g.txt", "l1\nl2\n")
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the mailbox apply = %q, want empty", got)
	}
}

// Create commits stopping on a conflict shows the patch-apply banner: Abort
// restores the branch and the working tree exactly, and doing it again with
// the conflict resolved through the real UI finishes the commit on Continue.
func TestPatchApplyAmConflictAbortAndContinue(t *testing.T) {
	repo := newGitRepo(t, "patchapply-am")
	patch := amConflictFixture(t, repo)
	patchPath := writeTestPatchFile(t, "conflict-series.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })
	headBefore := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	// First application: conflict, abort.
	clickApplyPatchMenu(t, h, rig)
	tickPatchOption(t, h, "Create commits")
	confirmPatchApply(t, h)
	if st := h.app.session.Snapshot().Status; st.State != "am" {
		t.Fatalf("state after the conflicting am = %q, want am", st.State)
	}
	if !patchDialogOpen(h) {
		t.Fatal("the dialog closed after git am stopped on the conflict")
	}
	if !h.ui.HasText("Failed to merge in the changes") {
		t.Fatalf("the dialog does not show git am's own words; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel the dialog: %v", err)
	}
	h.ui.Frame()

	if !hasExactText(h.ui, "Patch apply in progress. Resolve conflicts and stage the files to continue, or skip/abort.") {
		t.Fatalf("the patch-apply conflict banner is missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Continue Operation"); !ok || !btn.Disabled {
		t.Fatalf("Continue during the conflict = %+v found=%v, want present and disabled", btn, ok)
	}
	for _, label := range []string{"Skip Commit", "Abort Operation"} {
		if btn, ok := h.ui.AccessByRole(ui.RoleButton, label); !ok || btn.Disabled {
			t.Fatalf("%s during the conflict = %+v found=%v, want present and enabled", label, btn, ok)
		}
	}

	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Abort patch apply?") {
		t.Fatalf("the abort confirmation is missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the abort recorded an error: %v", err)
	}
	if head := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); head != headBefore {
		t.Fatalf("HEAD after the abort = %q, want the pre-apply %q", head, headBefore)
	}
	if out := strings.TrimSpace(repo.Git("status", "--porcelain")); out != "" {
		t.Fatalf("working tree dirty after the abort: %q", out)
	}
	assertFileBytes(t, repo, "f.txt", "diverged\n")
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the abort = %q, want empty", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Operation in progress"); ok {
		t.Fatalf("the banner survived the abort; texts=%q", h.ui.Texts())
	}

	// Second application: conflict again, resolve on disk, stage through the
	// real UI, and Continue finishes the patch's commit.
	clickApplyPatchMenu(t, h, rig)
	tickPatchOption(t, h, "Create commits")
	confirmPatchApply(t, h)
	if st := h.app.session.Snapshot().Status; st.State != "am" {
		t.Fatalf("state after the second conflicting am = %q, want am", st.State)
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel the dialog after the second stop: %v", err)
	}
	h.ui.Frame()

	repo.WriteFile("f.txt", "resolved\n")
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Mark Resolved f.txt"); err != nil {
		t.Fatalf("click Mark Resolved f.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Continue Operation"); !ok || btn.Disabled {
		t.Fatalf("Continue after staging = %+v found=%v, want enabled", btn, ok)
	}
	if err := h.ui.Click("Continue Operation"); err != nil {
		t.Fatalf("click Continue Operation: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the continue recorded an error: %v", err)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the continue = %q, want empty", got)
	}
	log := strings.TrimSpace(repo.Git("log", "-1", "--format=%an|%ae|%s"))
	if log != "Patch Author|patch.author@example.com|change f to patched" {
		t.Fatalf("the continued commit = %q, want the patch's author and subject", log)
	}
	assertFileBytes(t, repo, "f.txt", "resolved\n")
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Operation in progress"); ok {
		t.Fatalf("the banner survived the finished am; texts=%q", h.ui.Texts())
	}
}

// An unreadable, empty or oversized patch file shows the toast and never
// opens the dialog or runs git.
func TestPatchApplyFileErrors(t *testing.T) {
	repo := newGitRepo(t, "patchapply-fileerr")
	repo.CommitFile("f.txt", "line\n", "base commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rec := installGitRecorder(t, h)

	picked := ""
	stubPatchPicker(t, func() (string, error) { return picked, nil })

	// A file that does not exist.
	picked = filepath.Join(t.TempDir(), "missing.patch")
	clickMenuItem(t, rig, menuIDApplyPatch)
	h.drain()
	if patchDialogOpen(h) {
		t.Fatal("an unreadable file opened the dialog")
	}
	if !h.ui.HasText("Cannot apply patch: ") {
		t.Fatalf("the read-failure toast is missing; texts=%q", h.ui.Texts())
	}

	// An empty file.
	picked = writeTestPatchFile(t, "empty.patch", "")
	clickMenuItem(t, rig, menuIDApplyPatch)
	h.drain()
	if patchDialogOpen(h) {
		t.Fatal("an empty file opened the dialog")
	}
	if !h.ui.HasText("Cannot apply patch: the file is empty") {
		t.Fatalf("the empty-file toast is missing; texts=%q", h.ui.Texts())
	}

	// A file over the 16 MiB limit.
	big := filepath.Join(t.TempDir(), "big.patch")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), (16<<20)+1), 0o644); err != nil {
		t.Fatalf("write big patch: %v", err)
	}
	picked = big
	clickMenuItem(t, rig, menuIDApplyPatch)
	h.drain()
	if patchDialogOpen(h) {
		t.Fatal("an oversized file opened the dialog")
	}
	if !h.ui.HasText("Cannot apply patch: the file is larger than 16 MiB") {
		t.Fatalf("the oversized-file toast is missing; texts=%q", h.ui.Texts())
	}

	if got := rec.mark(); got != 0 {
		t.Fatalf("the refused files ran %d git command(s), want 0", got)
	}
}

// The Apply Patch dialog counts as a dialog of the main window: while it is
// open every gated menu item is disabled, the new item included, and closing
// it restores them.
func TestPatchApplyDialogGatesMenuBar(t *testing.T) {
	repo := newGitRepo(t, "patchapply-gate")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeNewFilePatch(t, repo, "added.txt", "hello\n")
	patchPath := writeTestPatchFile(t, "add.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	baseline := menuGateStates(rig)
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	assertMenuGateDisabled(t, rig)

	escapeCloses(t, h, func() bool { return !patchApplyUI(h.app).open })
	after := menuGateStates(rig)
	for _, id := range rig.managedIDs {
		if after[id] != baseline[id] {
			t.Errorf("item %q enabled = %v after the dialog closed, want the pre-dialog state %v", id, after[id], baseline[id])
		}
	}
}

// The apply records one Activity entry whose commands are the git apply
// invocations of the operation.
func TestPatchApplyActivityRecordsCommands(t *testing.T) {
	repo := newGitRepo(t, "patchapply-activity")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeNewFilePatch(t, repo, "added.txt", "hello\n")
	patchPath := writeTestPatchFile(t, "add.patch", patch)

	h := newTestApp(t)
	installActivityHooks(h)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	confirmPatchApply(t, h)

	var entry *activity.Entry
	for _, e := range activityEntries(h) {
		if e.Label == "Applying patch" {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Applying patch entry among %d entries", len(activityEntries(h)))
	}
	if entry.Status() != activity.Succeeded {
		t.Fatalf("entry status = %q, want Succeeded", entry.Status())
	}
	cmds := entryCommands(t, entry)
	found := false
	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Command, "$ git apply") || strings.HasPrefix(cmd.Command, "$ git am") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the entry carries no $ git apply or $ git am command; commands=%q", commandLines(cmds))
	}
}

// Over a loopback SSH connection the patch read on this Mac applies to the
// server's repository through the same connection: the file lands in the
// server's working tree, verified with the server's own git.
func TestPatchApplyLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	// The patch is built on the server so its context matches the server's
	// repository, and read back onto this Mac for the picker.
	srv.WriteFile(t, repo.Path, "f.txt", []byte("line\n"))
	srv.RunGit(t, repo.Path, "add", "--", "f.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "base content")
	srv.WriteFile(t, repo.Path, "f.txt", []byte("patched\n"))
	patch := serverPatchText(srv.RunGit(t, repo.Path, "diff"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "--", "f.txt")
	if !strings.Contains(patch, "diff --git") {
		t.Fatalf("fixture: no diff produced on the server:\n%s", patch)
	}
	patchPath := writeTestPatchFile(t, "ssh-change.patch", patch)

	h := newTestApp(t, repo)
	rig := installMenuBar(h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the SSH prediction is not clean; texts=%q", h.ui.Texts())
	}
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the SSH apply recorded an error: %v", err)
	}
	if got := string(srv.ReadFile(t, repo.Path, "f.txt")); got != "patched\n" {
		t.Fatalf("server f.txt = %q, want patched", got)
	}
	if out := srv.RunGit(t, repo.Path, "status", "--porcelain"); strings.TrimSpace(out) != "M f.txt" {
		t.Fatalf("server status = %q, want f.txt modified in the working tree", out)
	}
}

// Over a loopback SSH connection a mailbox patch applies as commits on the
// server, with the authors and subjects of the original commits.
func TestPatchApplyLoopbackSSHCreateCommits(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "side")
	srv.WriteFile(t, repo.Path, "g.txt", []byte("l1\n"))
	srv.RunGit(t, repo.Path, "add", "--", "g.txt")
	srv.RunGit(t, repo.Path, "-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-m", "add g file")
	srv.WriteFile(t, repo.Path, "g.txt", []byte("l1\nl2\n"))
	srv.RunGit(t, repo.Path, "-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-a", "-m", "extend g file")
	patch := serverPatchText(srv.RunGit(t, repo.Path, "format-patch", "--stdout", "main"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	patchPath := writeTestPatchFile(t, "ssh-series.patch", patch)

	h := newTestApp(t, repo)
	rig := installMenuBar(h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !ok || box.Disabled {
		t.Fatalf("Create commits = %+v found=%v, want enabled on the mailbox patch", box, ok)
	}
	tickPatchOption(t, h, "Create commits")
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the SSH mailbox apply recorded an error: %v", err)
	}
	log := srv.RunGit(t, repo.Path, "log", "-2", "--format=%an|%ae|%s")
	want := "Patch Author|patch.author@example.com|extend g file\nPatch Author|patch.author@example.com|add g file"
	if strings.TrimSpace(log) != want {
		t.Fatalf("server git log -2 = %q, want the patch authors and subjects:\n%s", log, want)
	}
	if got := string(srv.ReadFile(t, repo.Path, "g.txt")); got != "l1\nl2\n" {
		t.Fatalf("server g.txt = %q, want the applied content", got)
	}
}

// Clicking Apply while a subsequent option re-check is still in flight drops
// that re-check cleanly: if the apply fails and keeps the dialog open, the
// dialog shows git's error and does not stay stuck on "Checking…".
func TestPatchApplyFailureClearsInterruptedRecheck(t *testing.T) {
	repo := newGitRepo(t, "patchapply-recheck-fail")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeChangePatch(t, repo, "f.txt", "patched\n")
	patchPath := writeTestPatchFile(t, "conflict.patch", patch)
	repo.CommitFile("f.txt", "diverged\n", "main diverges")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	if !h.ui.HasText("Conflicts:") {
		t.Fatalf("fixture: initial prediction is not a conflict; texts=%q", h.ui.Texts())
	}

	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage changes"); err != nil {
		t.Fatalf("tick Stage changes: %v", err)
	}
	h.ui.Frame()
	recheckWorker := h.queue.WaitWorker(t)
	if !h.ui.HasText("Checking…") {
		t.Fatalf("re-check did not enter Checking…; texts=%q", h.ui.Texts())
	}

	if err := h.ui.Click("Confirm Apply Patch"); err != nil {
		t.Fatalf("click Confirm Apply Patch while re-check is running: %v", err)
	}
	h.ui.Frame()
	applyWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(recheckWorker)
	h.queue.ReleaseWorker(applyWorker)
	h.drain()

	if !patchDialogOpen(h) {
		t.Fatal("the dialog closed after the failed apply")
	}
	if !h.ui.HasText("patch does not apply") {
		t.Fatalf("the dialog does not show git's error; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Checking…") {
		t.Fatalf("Checking… stayed stuck after the apply failed; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}
