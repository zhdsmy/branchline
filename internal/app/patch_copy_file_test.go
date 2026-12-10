package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitShowEmailPaths is the Git CLI oracle of the one-file patch copy:
// exactly the command FormatPatchFiles runs, kept to the paths given.
func gitShowEmailPaths(t *testing.T, dir, hash string, paths ...string) string {
	t.Helper()
	args := []string{"show", "--format=email", "--first-parent", hash, "--"}
	args = append(args, paths...)
	return runGitCommand(t, dir, args...)
}

// copyFileRowPatch clicks the commit's row, opens the context menu of the
// file row in its detail, chooses Copy as Patch and drains the read.
func copyFileRowPatch(t *testing.T, h *testHarness, hash, subject, path string) {
	t.Helper()
	clickCommitRow(t, h, hash, subject)
	h.drain()
	chooseFileMenuItem(t, h, fileRowLabel(path), "Copy as Patch")
	h.drain()
}

// Copy as Patch of a changed-file row copies the commit's patch kept to
// exactly that file — byte-identical with the CLI's path-limited output —
// and it sits in the file row's menu after Blame…, before the reset entries.
func TestPatchCopyFileRowContent(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-file")
	repo.WriteFile("one.txt", "one\n")
	repo.WriteFile("two.txt", "two\n")
	repo.Git("add", "--", "one.txt", "two.txt")
	repo.Git("commit", "-m", "both files")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "both files")
	h.drain()

	// The menu order: Copy as Patch after Blame…, before the separator of
	// the reset entries.
	if err := h.ui.RightClick(fileRowLabel("one.txt")); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", fileRowLabel("one.txt"), err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	blame := slices.Index(menu, "Blame…")
	copyIdx := slices.Index(menu, "Copy as Patch")
	if blame < 0 || copyIdx != blame+1 {
		t.Fatalf("file row menu %q: Copy as Patch at %d, want directly after Blame… at %d", menu, copyIdx, blame)
	}
	resetIdx := slices.Index(menu, "Reset File to State at Commit…")
	if resetIdx < 0 || copyIdx >= resetIdx {
		t.Fatalf("file row menu %q: Copy as Patch must sit before the reset entries at %d", menu, resetIdx)
	}
	if err := h.ui.ChooseMenuItem("Copy as Patch"); err != nil {
		t.Fatalf("choose Copy as Patch: %v", err)
	}
	h.drain()

	got := h.ui.Clipboard()
	want := gitShowEmailPaths(t, repo.Path(), head, "one.txt")
	if got != want {
		t.Fatalf("clipboard patch %d bytes, CLI %d bytes — not byte-identical\ngot head:  %q\nwant head: %q",
			len(got), len(want), firstLine(got), firstLine(want))
	}
	if !strings.Contains(got, "one.txt") {
		t.Fatalf("clipboard patch missing one.txt; head: %q", firstLine(got))
	}
	if strings.Contains(got, "two.txt") {
		t.Fatalf("clipboard patch of one.txt touches two.txt; head: %q", firstLine(got))
	}
	if !h.ui.HasText("Patch copied") {
		t.Fatalf("missing the copy toast; texts=%q", h.ui.Texts())
	}
}

// Copy as Patch of a renamed file copies the patch as a rename — both the
// old and the new path go into the read — so git apply --check accepts it on
// a clone checked out at the parent commit.
func TestPatchCopyFileRowRename(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-rename")
	repo.WriteFile("old.txt", "renamed\n")
	repo.WriteFile("other.txt", "other\n")
	repo.Git("add", "--", "old.txt", "other.txt")
	repo.Git("commit", "-m", "seed files")
	repo.Git("mv", "old.txt", "new.txt")
	repo.WriteFile("other.txt", "other v2\n")
	repo.Git("add", "--", "other.txt")
	repo.Git("commit", "-m", "rename old to new")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	h.ui.SetClipboard("")
	copyFileRowPatch(t, h, head, "rename old to new", "new.txt")

	got := h.ui.Clipboard()
	want := gitShowEmailPaths(t, repo.Path(), head, "old.txt", "new.txt")
	if got != want {
		t.Fatalf("rename patch %d bytes, CLI %d bytes — not byte-identical\ngot head:  %q\nwant head: %q",
			len(got), len(want), firstLine(got), firstLine(want))
	}
	if !strings.Contains(got, "rename from") || !strings.Contains(got, "rename to") {
		t.Fatalf("clipboard patch is not a rename patch:\n%s", got)
	}
	if strings.Contains(got, "other v2") {
		t.Fatalf("clipboard patch of the rename touches other.txt:\n%s", got)
	}

	// A clone at the parent commit takes the patch: git apply --check passes.
	cloneDir := filepath.Join(t.TempDir(), "clone")
	runGitCommand(t, "", "clone", "-q", repo.Path(), cloneDir)
	runGitCommand(t, cloneDir, "reset", "-q", "--hard", "HEAD~1")
	patchPath := filepath.Join(t.TempDir(), "rename.patch")
	if err := os.WriteFile(patchPath, []byte(got), 0o644); err != nil {
		t.Fatalf("write the copied patch: %v", err)
	}
	out, err := tryGitCommand(cloneDir, "apply", "--check", patchPath)
	if err != nil {
		t.Fatalf("git apply --check of the copied rename patch failed: %v\n%s", err, out)
	}
}

// Copy as Patch of a file row shares the copy queue of the commit menu's
// entry: the write happens once, and a copy of another file replaces it.
func TestPatchCopyFileRowWritesClipboardOnce(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-file-once")
	repo.WriteFile("one.txt", "one\n")
	repo.WriteFile("two.txt", "two\n")
	repo.Git("add", "--", "one.txt", "two.txt")
	repo.Git("commit", "-m", "both files")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	copyFileRowPatch(t, h, head, "both files", "one.txt")
	want := gitShowEmailPaths(t, repo.Path(), head, "one.txt")
	if got := h.ui.Clipboard(); got != want {
		t.Fatalf("clipboard after the copy = %d bytes, want the %d-byte file patch", len(got), len(want))
	}

	h.ui.SetClipboard("typed by the user")
	h.ui.Frame()
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "typed by the user" {
		t.Fatalf("clipboard overwritten by a later frame: got %d bytes, want the user's text", len(got))
	}

	copyFileRowPatch(t, h, head, "both files", "two.txt")
	want2 := gitShowEmailPaths(t, repo.Path(), head, "two.txt")
	if got := h.ui.Clipboard(); got != want2 {
		t.Fatalf("clipboard after the second copy = %d bytes, want the %d-byte patch of two.txt", len(got), len(want2))
	}
}

// Copy as Patch on a changed-file row is disabled while a repository write is
// in flight and before the first snapshot loads, matching the commit context
// menu's guard.
func TestPatchCopyFileRowDisabledWhileBusyAndUnloaded(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-file-busy")
	repo.WriteFile("one.txt", "one\n")
	repo.Git("add", "--", "one.txt")
	repo.Git("commit", "-m", "add one")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "add one")
	h.drain()

	// Real write in flight: Quick Fetch held by paused workers while staying on
	// the History page with the changed-file row visible.
	h.ui.SetClipboard("")
	h.queue.PauseWorkers()
	clickMenuItem(t, rig, menuIDQuickFetch)
	fetchWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while Quick Fetch worker is held")
	}

	if err := h.ui.RightClick(fileRowLabel("one.txt")); err != nil {
		t.Fatalf("right-click %q while busy: %v", fileRowLabel("one.txt"), err)
	}
	if err := h.ui.ChooseMenuItem("Copy as Patch"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing file row Copy as Patch while busy = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(fetchWorker)
	h.drain()
	if got := h.ui.Clipboard(); got != "" {
		t.Fatalf("disabled busy file-row copy wrote %d bytes to the clipboard, want none", len(got))
	}

	// Before the first snapshot is marked loaded the file row's item is disabled too.
	h.app.session.SetLoadedForTest(false)
	h.ui.Frame()
	if err := h.ui.RightClick(fileRowLabel("one.txt")); err != nil {
		t.Fatalf("right-click %q while unloaded: %v", fileRowLabel("one.txt"), err)
	}
	if err := h.ui.ChooseMenuItem("Copy as Patch"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing file row Copy as Patch while unloaded = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()
	h.app.session.SetLoadedForTest(true)
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "" {
		t.Fatalf("disabled unloaded file-row copy wrote %d bytes to the clipboard, want none", len(got))
	}
}
