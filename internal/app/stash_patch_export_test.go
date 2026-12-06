package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// saveStashPatchAs opens the stash entry's context menu and chooses Save as
// Patch…, failing the test when the item is missing or disabled.
func saveStashPatchAs(t *testing.T, h *testHarness, rowName string) {
	t.Helper()
	if err := h.ui.RightClick("Stash " + rowName); err != nil {
		t.Fatalf("right-click stash row %q: %v\ntexts=%q", rowName, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Save as Patch…"); err != nil {
		t.Fatalf("choose Save as Patch…: %v; menu=%q", err, h.ui.Menu())
	}
}

// cliStashPatch is the oracle the exported stash patch compares against:
// exactly what the git layer's StashPatch reads for the commit.
func cliStashPatch(t *testing.T, dir, hash string) string {
	t.Helper()
	patch, err := git.New(&git.LocalExecutor{Dir: dir}).StashPatch(hash)
	if err != nil {
		t.Fatalf("oracle StashPatch(%s): %v", hash, err)
	}
	return patch
}

// The save panel of a stash entry's Save as Patch… is titled Save Stash as
// Patch, filters to .patch files, and offers the file name the entry
// message slugs into, without the series number of a commit patch.
func TestStashPatchExportSavePanelTitleAndDefaultFileName(t *testing.T) {
	repo := newGitRepo(t, "stash-patch-name")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "changed\n")
	pushStashCLI(t, repo, "wip login")

	h := openStashApp(t, repo)

	// The picker answers canceled, so the test reads the options without any
	// file or git read happening.
	capture := installPatchSavePicker(t, func() (string, error) { return "", nil })
	saveStashPatchAs(t, h, "stash@{0}")
	h.drain()

	if capture.count() != 1 {
		t.Fatalf("picker ran %d times, want 1", capture.count())
	}
	opts := capture.first()
	if opts.Title != "Save Stash as Patch" {
		t.Fatalf("dialog title = %q, want Save Stash as Patch", opts.Title)
	}
	if want := "stash-On-main-wip-login.patch"; opts.DefaultPath != want {
		t.Fatalf("default file name = %q, want %q", opts.DefaultPath, want)
	}
	if want := git.StashPatchFileName("On main: wip login"); opts.DefaultPath != want {
		t.Fatalf("default file name = %q, want the StashPatchFileName answer %q", opts.DefaultPath, want)
	}
	if len(opts.Filters) != 1 || opts.Filters[0].Name != "Patches" {
		t.Fatalf("filters = %+v, want the .patch filter", opts.Filters)
	}
}

// Exporting a stash entry writes a file whose bytes are exactly what the
// git layer reads for the entry's commit — the tracked changes and the
// untracked files — and the toast reports the save.
func TestStashPatchExportWritesPatchBytes(t *testing.T) {
	repo := newGitRepo(t, "stash-patch-bytes")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "one\nstashed work\n")
	repo.WriteFile("untracked.txt", "untracked bytes\n")
	hash := pushStashCLI(t, repo, "export me")

	h := openStashApp(t, repo)

	path := filepath.Join(t.TempDir(), "stash-out.patch")
	installPatchSavePicker(t, func() (string, error) { return path, nil })
	saveStashPatchAs(t, h, "stash@{0}")
	h.drain()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the exported patch: %v", err)
	}
	want := cliStashPatch(t, repo.Path(), hash)
	if string(got) != want {
		t.Fatalf("exported patch bytes differ from the git layer's StashPatch\nsaved head: %q\nread head:  %q\nsaved %d bytes, read %d bytes",
			firstLine(string(got)), firstLine(want), len(got), len(want))
	}
	if !strings.Contains(string(got), "untracked.txt") {
		t.Error("the exported patch does not carry the untracked file")
	}
	if !h.ui.HasText("Saved stash-out.patch") {
		t.Fatalf("missing the success toast; texts=%q", h.ui.Texts())
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the export recorded an error: %v", err)
	}
}

// Canceling the save panel ends the flow before anything ran: no file is
// written and no toast claims a save.
func TestStashPatchExportCancelWritesNothing(t *testing.T) {
	repo := newGitRepo(t, "stash-patch-cancel")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "changed\n")
	pushStashCLI(t, repo, "cancel candidate")

	h := openStashApp(t, repo)

	dir := t.TempDir()
	capture := installPatchSavePicker(t, func() (string, error) { return "", nil })
	saveStashPatchAs(t, h, "stash@{0}")
	h.drain()

	if capture.count() != 1 {
		t.Fatalf("picker ran %d times, want 1", capture.count())
	}
	if entries := readDirEntries(t, dir); len(entries) != 0 {
		t.Fatalf("the canceled export wrote %v into the target directory", entries)
	}
	if h.ui.HasText("Saved ") {
		t.Fatalf("a save toast appeared for a canceled export; texts=%q", h.ui.Texts())
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the canceled export recorded an error: %v", err)
	}
}

// While a repository write is in flight the stash entry's Save as Patch… is
// disabled, as the commit's is: the read would race the write.
func TestStashPatchExportMenuItemDisabledWhileBusy(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-patch-busy")
	h := openStashApp(t, repo)

	clickStashRow(t, h, "stash@{0}")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Pop"); err != nil {
		t.Fatalf("click inline Pop: %v", err)
	}
	worker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy with the pop held")
	}

	if err := h.ui.RightClick("Stash stash@{1}"); err != nil {
		t.Fatalf("right-click stash row while busy: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Save as Patch…"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Save as Patch… while busy = %v, want a disabled refusal", err)
	}
	h.ui.CloseMenu()

	h.queue.ReleaseWorker(worker)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected held pop error: %v", err)
	}
}

// A successful export reads the patch by the entry's commit hash, never by
// a positional reflog name: pushing another entry on top while the system
// panel waits cannot make the export read a different stash.
func TestStashPatchExportReadsByHashNotPosition(t *testing.T) {
	repo := newGitRepo(t, "stash-patch-hash")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "target work\n")
	targetHash := pushStashCLI(t, repo, "target patch")

	h := openStashApp(t, repo)

	path := filepath.Join(t.TempDir(), "byhash.patch")
	installPatchSavePicker(t, func() (string, error) { return path, nil })

	// The panel blocks while a second writer pushes on top: the entry the
	// menu captured slips to stash@{1}.
	h.queue.PauseWorkers()
	saveStashPatchAs(t, h, "stash@{0}")
	picker := h.queue.WaitWorker(t)
	repo.WriteFile("a.txt", "interloper work\n")
	pushStashCLI(t, repo, "interloper patch")
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(picker)
	h.drain()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the exported patch: %v", err)
	}
	want := cliStashPatch(t, repo.Path(), targetHash)
	if string(got) != want {
		t.Fatalf("the export read a positional stash instead of the captured commit\nsaved head: %q\nwant head:  %q", firstLine(string(got)), firstLine(want))
	}
	if !strings.Contains(string(got), "target work") {
		t.Error("the exported patch does not carry the target entry's change")
	}
	if strings.Contains(string(got), "interloper work") {
		t.Error("the exported patch carries the interloper entry's change")
	}
}
