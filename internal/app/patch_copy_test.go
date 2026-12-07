package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// chooseCopyAsPatch right-clicks the commit row and chooses Copy as Patch,
// failing the test when the item is missing or disabled.
func chooseCopyAsPatch(t *testing.T, h *testHarness, hash, subject string) {
	t.Helper()
	row := commitRowLabel(hash, subject)
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Copy as Patch"); err != nil {
		t.Fatalf("choose Copy as Patch: %v; menu=%q", err, h.ui.Menu())
	}
}

// Choosing Copy as Patch on a commit puts exactly what Save as Patch would
// write to the file — the output of git show --format=email --first-parent —
// on the clipboard: byte-identical for a plain commit, the root commit and a
// merge commit.
func TestPatchCopyCommitContent(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-content")
	root := repo.CommitFile("base.txt", "base\n", "base commit")
	plain := repo.CommitFile("feature.txt", "feature v1\n", "add the feature")
	repo.CommitFile("main.txt", "main\n", "main edits")
	repo.Git("checkout", "-q", "-b", "side", root)
	repo.CommitFile("side.txt", "side\n", "side edits")
	repo.Checkout("main")
	repo.Git("merge", "--no-edit", "side")
	merge := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	if len(strings.Fields(repo.Git("rev-list", "--parents", "-1", merge))) != 3 {
		t.Fatalf("fixture: %s is not a merge commit", merge)
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	for _, tc := range []struct {
		hash    string
		subject string
	}{
		{plain, "add the feature"},
		{root, "base commit"},
		{merge, "Merge branch 'side'"},
	} {
		h.ui.SetClipboard("")
		chooseCopyAsPatch(t, h, tc.hash, tc.subject)
		h.drain()
		got := h.ui.Clipboard()
		want := gitShowEmail(t, repo.Path(), tc.hash)
		if got != want {
			t.Fatalf("subject %q: clipboard patch %d bytes, CLI %d bytes — not byte-identical\ngot head:  %q\nwant head: %q",
				tc.subject, len(got), len(want), firstLine(got), firstLine(want))
		}
		if !strings.HasPrefix(got, "From "+tc.hash) {
			t.Fatalf("subject %q: clipboard patch does not start with the From line of %s: %q", tc.subject, tc.hash, firstLine(got))
		}
		if !h.ui.HasText("Patch copied") {
			t.Fatalf("subject %q: missing the copy toast; texts=%q", tc.subject, h.ui.Texts())
		}
	}
}

// Copy as Patch sits directly after Save as Patch… in the commit context
// menu, and before the separator of the copy items.
func TestPatchCopyMenuItemPosition(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-menu")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(c1, "base commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	menu := h.ui.Menu()
	save := slices.Index(menu, "Save as Patch…")
	copyIdx := slices.Index(menu, "Copy as Patch")
	if save < 0 || copyIdx != save+1 {
		t.Fatalf("menu %q: Copy as Patch at %d, want directly after Save as Patch… at %d", menu, copyIdx, save)
	}
	tail := menu[len(menu)-4:]
	if tail[0] != "-" || tail[1] != "Copy Commit SHA" || tail[2] != "Copy Commit Subject" || tail[3] != "Copy Commit Info" {
		t.Fatalf("menu %q does not end with separator + the three copy items", menu)
	}
	if copyIdx >= len(menu)-4 {
		t.Fatalf("Copy as Patch sits in the copy tail of menu %q", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// While a repository write is in flight Copy as Patch is disabled exactly as
// Save as Patch… is: the read would race the write.
func TestPatchCopyMenuItemDisabledWhileBusy(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-busy")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	row := commitRowLabel(c1, "base commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row while busy: %v", err)
	}
	err := h.ui.ChooseMenuItem("Copy as Patch")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Copy as Patch while busy = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()
	h.app.session.busy = false
	h.app.session.busyLabel = ""
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "" {
		t.Fatalf("a disabled copy wrote %d bytes to the clipboard, want none", len(got))
	}
}

// A copied patch reaches the clipboard exactly once: frames after the write
// do not overwrite what the user has since put there, and a copy of a second
// commit replaces the first one — the last copy wins.
func TestPatchCopyWritesClipboardOnce(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-once")
	c1 := repo.CommitFile("one.txt", "one\n", "first commit")
	c2 := repo.CommitFile("two.txt", "two\n", "second commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	chooseCopyAsPatch(t, h, c1, "first commit")
	h.drain()
	want := gitShowEmail(t, repo.Path(), c1)
	if got := h.ui.Clipboard(); got != want {
		t.Fatalf("clipboard after the copy = %d bytes, want the %d-byte patch of c1", len(got), len(want))
	}

	// Frames after the write must not replay it over a newer clipboard value.
	h.ui.SetClipboard("typed by the user")
	h.ui.Frame()
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "typed by the user" {
		t.Fatalf("clipboard overwritten by a later frame: got %d bytes, want the user's text", len(got))
	}

	// Copying another commit replaces the clipboard with its patch.
	chooseCopyAsPatch(t, h, c2, "second commit")
	h.drain()
	want2 := gitShowEmail(t, repo.Path(), c2)
	if got := h.ui.Clipboard(); got != want2 {
		t.Fatalf("clipboard after the second copy = %d bytes, want the %d-byte patch of c2", len(got), len(want2))
	}
}

// A copy superseded by a second copy before its read finished never writes:
// the second copy's result is the only one reaching the clipboard.
func TestPatchCopySupersededCopyNeverWrites(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-supersede")
	c1 := repo.CommitFile("one.txt", "one\n", "first commit")
	c2 := repo.CommitFile("two.txt", "two\n", "second commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	h.queue.PauseWorkers()
	chooseCopyAsPatch(t, h, c1, "first commit")
	read1 := h.queue.WaitWorker(t)
	chooseCopyAsPatch(t, h, c2, "second commit")
	read2 := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(read2)
	h.queue.ReleaseWorker(read1)
	h.drain()

	want2 := gitShowEmail(t, repo.Path(), c2)
	if got := h.ui.Clipboard(); got != want2 {
		t.Fatalf("clipboard after a superseded copy = %d bytes, want the %d-byte patch of the second copy", len(got), len(want2))
	}
	want1 := gitShowEmail(t, repo.Path(), c1)
	if h.ui.Clipboard() == want1 {
		t.Fatal("the superseded first copy wrote its patch to the clipboard")
	}
}

// When git cannot read the commit the copy reports the failure and the
// clipboard keeps whatever it held.
func TestPatchCopyReadFailureKeepsClipboard(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-readfail")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c2 := repo.CommitFile("f.txt", "v1\n", "add f v1")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	obj := filepath.Join(repo.Path(), ".git", "objects", c2[:2], c2[2:])
	if err := os.Remove(obj); err != nil {
		t.Fatalf("remove the commit object %s: %v", obj, err)
	}
	if _, err := tryGitCommand(repo.Path(), "cat-file", "-e", c2); err == nil {
		t.Fatalf("fixture: commit object %s still readable after removal", c2)
	}

	h.ui.SetClipboard("keep me")
	chooseCopyAsPatch(t, h, c2, "add f v1")
	h.drain()

	if !h.ui.HasText("Cannot copy patch: ") {
		t.Fatalf("missing the failure toast; texts=%q", h.ui.Texts())
	}
	if got := h.ui.Clipboard(); got != "keep me" {
		t.Fatalf("clipboard after the failed copy = %d bytes, want the untouched content", len(got))
	}
}

// A patch over the size limit never reaches the clipboard: the copy reports
// the limit instead, with the same ceiling the Apply Patch file read enforces.
func TestPatchCopyOverLimitWritesNothing(t *testing.T) {
	repo := newGitRepo(t, "patch-copy-overlimit")
	c1 := repo.CommitFile("big.txt", strings.Repeat("12345678\n", 64), "big commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	prev := patchFileSizeLimit
	patchFileSizeLimit = 128
	t.Cleanup(func() { patchFileSizeLimit = prev })
	if got := len(gitShowEmail(t, repo.Path(), c1)); got <= int(patchFileSizeLimit) {
		t.Fatalf("fixture: patch of %d bytes does not exceed the %d-byte test limit; the test proves nothing", got, patchFileSizeLimit)
	}

	h.ui.SetClipboard("keep me")
	chooseCopyAsPatch(t, h, c1, "big commit")
	h.drain()

	if !h.ui.HasText("Cannot copy patch: it is larger than 16 MiB") {
		t.Fatalf("missing the over-limit toast; texts=%q", h.ui.Texts())
	}
	if got := h.ui.Clipboard(); got != "keep me" {
		t.Fatalf("clipboard after the over-limit copy = %d bytes, want the untouched content", len(got))
	}
}

// Switching repositories while the copy's read is still out discards the
// result: nothing of the old repository's patch reaches the clipboard.
func TestPatchCopyRepoSwitchDropsLateResult(t *testing.T) {
	repoA := newGitRepo(t, "patch-copy-repo-a")
	cA := repoA.CommitFile("a.txt", "a\n", "commit in a")
	repoB := newGitRepo(t, "patch-copy-repo-b")
	repoB.CommitFile("b.txt", "b\n", "commit in b")

	h := newTestApp(t, repoA.StoreRepo(), repoB.StoreRepo())
	openHistoryPage(t, h, repoA.StoreRepo())

	h.ui.SetClipboard("sentinel")
	h.queue.PauseWorkers()
	chooseCopyAsPatch(t, h, cA, "commit in a")
	copyRead := h.queue.WaitWorker(t)

	h.openRepo(repoB.StoreRepo())
	reloadB := h.queue.WaitWorker(t)

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(reloadB)
	h.queue.ReleaseWorker(copyRead)
	h.drain()

	if got := h.ui.Clipboard(); got != "sentinel" {
		t.Fatalf("clipboard after the repo switch = %d bytes, want the untouched sentinel", len(got))
	}
}
