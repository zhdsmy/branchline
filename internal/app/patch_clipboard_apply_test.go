package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// accessAllHasExact reports whether the last frame's accessibility tree
// holds a node whose name is exactly s. Unlike Texts, the tree of a frame
// with an open modal is cut to the modal and what sits on top of it, so a
// field label of a dialog cannot be confused with a text of the page.
func accessAllHasExact(tt *ui.Tester, s string) bool {
	for _, a := range tt.AccessAll() {
		if a.Name == s {
			return true
		}
	}
	return false
}

// clickClipboardPatchMenu chooses Apply Patch from Clipboard from the menu
// bar, then drains the clipboard read of the next frame and the first
// prediction of the dialog it opens.
func clickClipboardPatchMenu(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.ui.Frame()
	h.drain()
	if !patchDialogOpen(h) {
		t.Fatalf("the Apply Patch dialog did not open; texts=%q", h.ui.Texts())
	}
}

// Apply Patch from Clipboard sits directly after Apply Patch… in the
// Repository menu, ahead of Update Submodules.
func TestClipboardPatchMenuItemPosition(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)

	for _, top := range rig.menu.Items() {
		if top.Label != "Repository" {
			continue
		}
		var ids []string
		for _, it := range top.Submenu {
			if it.ID != "" {
				ids = append(ids, it.ID)
			}
		}
		apply := -1
		clip := -1
		subs := -1
		for i, id := range ids {
			switch id {
			case menuIDApplyPatch:
				apply = i
			case menuIDApplyPatchClipboard:
				clip = i
			case menuIDUpdateSubmodules:
				subs = i
			}
		}
		if apply < 0 || clip != apply+1 {
			t.Fatalf("Repository menu ids %v: apply-patch-clipboard at %d, want directly after apply-patch at %d", ids, clip, apply)
		}
		if subs < 0 || clip >= subs {
			t.Fatalf("Repository menu ids %v: apply-patch-clipboard must sit before update-submodules at %d", ids, subs)
		}
		return
	}
	t.Fatal("no Repository menu in the menu bar")
}

// Without a repository Apply Patch from Clipboard is disabled exactly as
// Apply Patch… is, and choosing it reads nothing and opens nothing.
func TestClipboardPatchDisabledWithoutRepo(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	if it := menuItem(t, rig, menuIDApplyPatchClipboard); it.IsEnabled() {
		t.Fatal("Apply Patch from Clipboard is enabled without a repository")
	}
	h.ui.SetClipboard("diff --git a/f.txt b/f.txt\n")
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("a click without a repository posted %d callback(s), want 0", ran)
	}
	h.ui.Frame()
	if patchDialogOpen(h) {
		t.Fatal("a click without a repository opened the dialog")
	}
	if h.ui.HasText("The clipboard holds no patch") {
		t.Fatalf("a click without a repository read the clipboard; texts=%q", h.ui.Texts())
	}
}

// An empty, whitespace-only or oversized clipboard never opens the dialog
// and never runs a single git command: the refusal is the toast alone.
func TestClipboardPatchRefusalsRunNoGit(t *testing.T) {
	repo := newGitRepo(t, "clippatch-refusal")
	repo.CommitFile("f.txt", "line\n", "base commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rec := installRecordingExecutor(t, h)

	// The empty clipboard and a whitespace-only one share the refusal.
	h.ui.SetClipboard("")
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.ui.Frame()
	if patchDialogOpen(h) {
		t.Fatal("an empty clipboard opened the dialog")
	}
	if !h.ui.HasText("The clipboard holds no patch") {
		t.Fatalf("missing the no-patch toast for the empty clipboard; texts=%q", h.ui.Texts())
	}

	h.ui.SetClipboard("   \n\t  \n")
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.ui.Frame()
	if patchDialogOpen(h) {
		t.Fatal("a whitespace-only clipboard opened the dialog")
	}
	if !h.ui.HasText("The clipboard holds no patch") {
		t.Fatalf("missing the no-patch toast for the whitespace clipboard; texts=%q", h.ui.Texts())
	}

	// Over the shared 16 MiB ceiling the refusal names the size instead.
	prev := patchFileSizeLimit
	patchFileSizeLimit = 32
	t.Cleanup(func() { patchFileSizeLimit = prev })
	h.ui.SetClipboard("diff --git a/f.txt b/f.txt\n" + strings.Repeat("x", 64))
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.ui.Frame()
	if patchDialogOpen(h) {
		t.Fatal("an oversized clipboard patch opened the dialog")
	}
	if !h.ui.HasText("The clipboard patch is larger than 16 MiB") {
		t.Fatalf("missing the over-limit toast; texts=%q", h.ui.Texts())
	}

	if got := rec.total(); got != 0 {
		t.Fatalf("the refused clipboards ran %d git command(s), want 0", got)
	}
}

// The clipboard flow and the file flow open the same dialog on the same
// patch: identical prediction lines, while the source row reads Clipboard
// under a Source: label instead of the file's name under File:.
func TestClipboardPatchDialogSourceAndParity(t *testing.T) {
	repo := newGitRepo(t, "clippatch-parity")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeChangePatch(t, repo, "f.txt", "patched\n")
	patchPath := writeTestPatchFile(t, "change.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// From the file: the file name under File:, and the prediction line.
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })
	clickApplyPatchMenu(t, h, rig)
	if !accessAllHasExact(h.ui, "File:") {
		t.Fatalf("the file flow does not show the File: label; texts=%q", h.ui.Texts())
	}
	if accessAllHasExact(h.ui, "Source:") {
		t.Fatal("the file flow shows the Source: label, which only the clipboard flow uses")
	}
	fileCheckLine := patchApplyUI(h.app).checkLine
	if fileCheckLine == "" {
		t.Fatalf("the file flow produced no prediction line; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("change.patch") {
		t.Fatalf("the file flow does not show the file name; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel the file dialog: %v", err)
	}
	h.ui.Frame()

	// From the clipboard: the same dialog, the same prediction, Clipboard
	// under Source:, and the File: label gone.
	h.ui.SetClipboard(patch)
	clickClipboardPatchMenu(t, h, rig)
	if !accessAllHasExact(h.ui, "Source:") {
		t.Fatalf("the clipboard flow does not show the Source: label; texts=%q", h.ui.Texts())
	}
	if accessAllHasExact(h.ui, "File:") {
		t.Fatal("the clipboard flow shows the File: label, which only the file flow uses")
	}
	if !h.ui.HasText("Clipboard") {
		t.Fatalf("the clipboard flow does not show Clipboard as the source; texts=%q", h.ui.Texts())
	}
	if got := patchApplyUI(h.app).checkLine; got != fileCheckLine {
		t.Fatalf("clipboard prediction = %q, want the file flow's %q", got, fileCheckLine)
	}
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the clipboard prediction is not clean; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel the clipboard dialog: %v", err)
	}
	h.ui.Frame()
}

// worktreeFiles captures the bytes of every file of dir outside .git, so
// two applications of one patch compare byte-exact.
func worktreeFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(dir, path)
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
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return files
}

// Applying the clipboard's patch leaves exactly the working tree the file
// flow leaves for the same patch: two clones of one repository, one applied
// each way, compare byte-exact — while the clipboard flow toasts its own
// words instead of the file name.
func TestClipboardPatchApplyMatchesFileApply(t *testing.T) {
	repo := newGitRepo(t, "clippatch-source")
	repo.CommitFile("f.txt", "line\n", "base commit")
	patch := makeChangePatch(t, repo, "f.txt", "patched\n")
	patch = patch + makeNewFilePatch(t, repo, "added.txt", "hello\n")
	patchPath := writeTestPatchFile(t, "change.patch", patch)

	cloneA := filepath.Join(t.TempDir(), "clone-file")
	cloneB := filepath.Join(t.TempDir(), "clone-clip")
	runGitCommand(t, "", "clone", "-q", repo.Path(), cloneA)
	runGitCommand(t, "", "clone", "-q", repo.Path(), cloneB)

	// The file flow on clone A.
	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(store.Repo{Kind: store.Local, Path: cloneA, Name: "clone-file"})
	h.drain()
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })
	clickApplyPatchMenu(t, h, rig)
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the file apply recorded an error: %v", err)
	}
	if !h.ui.HasText("Applied change.patch") {
		t.Fatalf("the file-flow toast is missing; texts=%q", h.ui.Texts())
	}

	// The clipboard flow on clone B.
	h2 := newTestApp(t)
	rig2 := installMenuBar(h2)
	h2.openRepo(store.Repo{Kind: store.Local, Path: cloneB, Name: "clone-clip"})
	h2.drain()
	h2.ui.SetClipboard(patch)
	clickClipboardPatchMenu(t, h2, rig2)
	confirmPatchApply(t, h2)
	if err := h2.app.session.ActionErr(); err != nil {
		t.Fatalf("the clipboard apply recorded an error: %v", err)
	}
	if !h2.ui.HasText("Applied the patch from the clipboard") {
		t.Fatalf("the clipboard-flow toast is missing; texts=%q", h2.ui.Texts())
	}
	if h2.ui.HasText("Applied change.patch") {
		t.Fatalf("the clipboard flow toasted the file flow's words; texts=%q", h2.ui.Texts())
	}

	want := worktreeFiles(t, cloneA)
	got := worktreeFiles(t, cloneB)
	if len(got) != len(want) {
		t.Fatalf("worktree file count: clipboard %d, file %d", len(got), len(want))
	}
	for rel, wb := range want {
		gb, ok := got[rel]
		if !ok {
			t.Fatalf("clipboard-applied clone missing %s", rel)
		}
		if gb != wb {
			t.Fatalf("%s: clipboard apply = %q, file apply = %q", rel, gb, wb)
		}
	}
	if got["f.txt"] != "patched\n" || got["added.txt"] != "hello\n" {
		t.Fatalf("applied content = %q / %q, want patched / hello", got["f.txt"], got["added.txt"])
	}
}

// Apply Patch from Clipboard shares the dialog gate of Apply Patch… in both
// the menu bar and Quick Launch: another open dialog greys it and blocks its
// click, opening it from the clipboard greys the menu bar, and Quick Launch
// disables it without a repository, runs it with one, and blocks it when
// another dialog draws in the same frame.
func TestClipboardPatchGatedByDialogAndQuickLaunch(t *testing.T) {
	repo := newGitRepo(t, "clippatch-gate")
	repo.CommitFile("f.txt", "line\n", "base commit")
	repo.AddBareRemote("origin")
	patch := makeChangePatch(t, repo, "f.txt", "patched\n")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	// Without a repository, Quick Launch disables the clipboard command row.
	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	foundNoRepo := false
	for _, it := range quickLaunchCommandRows(st.items) {
		if it.ID == "cmd:"+menuIDApplyPatchClipboard {
			foundNoRepo = true
			if !it.Disabled {
				t.Fatal("Quick Launch enabled Apply Patch from Clipboard without a repository")
			}
		}
	}
	if !foundNoRepo {
		t.Fatal("Apply Patch from Clipboard row missing from Quick Launch without a repository")
	}
	escapeCloses(t, h, func() bool { return !st.palette.Open })

	// Open the repository and capture the idle menu baseline.
	openSyncRepo(t, h, repo.StoreRepo())
	h.ui.Frame()
	baseline := menuGateStates(rig)
	if !baseline[menuIDApplyPatchClipboard] {
		t.Fatal("Apply Patch from Clipboard is disabled at rest with a repository open")
	}

	// Another modal dialog greys Apply Patch from Clipboard and blocks its click.
	openPushDialogFromToolbar(t, h)
	if it := menuItem(t, rig, menuIDApplyPatchClipboard); it.IsEnabled() {
		t.Fatal("Apply Patch from Clipboard stayed enabled while Push dialog was open")
	}
	h.ui.SetClipboard(patch)
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.ui.Frame()
	if patchDialogOpen(h) {
		t.Fatal("Apply Patch from Clipboard opened its dialog on top of Push")
	}
	if !pushDialogUI(h.app).open {
		t.Fatal("Push dialog did not survive the gated Apply Patch from Clipboard click")
	}
	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })
	if it := menuItem(t, rig, menuIDApplyPatchClipboard); !it.IsEnabled() {
		t.Fatal("Apply Patch from Clipboard did not re-enable after Push closed")
	}

	// Opening Apply Patch from the clipboard gates the menu bar and restores it on close.
	clickClipboardPatchMenu(t, h, rig)
	assertMenuGateDisabled(t, rig)
	escapeCloses(t, h, func() bool { return !patchApplyUI(h.app).open })
	after := menuGateStates(rig)
	for _, id := range rig.managedIDs {
		if after[id] != baseline[id] {
			t.Errorf("item %q enabled = %v after clipboard Apply Patch closed, want %v", id, after[id], baseline[id])
		}
	}

	// Choosing Apply Patch from Clipboard via Quick Launch opens the same dialog.
	h.ui.SetClipboard(patch)
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "apply patch from clipboard")
	h.ui.Frame()
	h.drain()
	if !patchDialogOpen(h) {
		t.Fatalf("Quick Launch did not open Apply Patch from Clipboard; texts=%q", h.ui.Texts())
	}
	if !accessAllHasExact(h.ui, "Source:") || !h.ui.HasText("Clipboard") {
		t.Fatalf("Quick Launch dialog missing Source: Clipboard; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !patchApplyUI(h.app).open })

	// Quick Launch blocks the command if another dialog draws in the same frame.
	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("apply patch from clipboard")
	h.app.openPushDialog()
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if patchDialogOpen(h) {
		t.Fatal("Quick Launch opened Apply Patch from Clipboard while Push drew in the same frame")
	}
	if !pushDialogUI(h.app).open {
		t.Fatal("Push dialog did not survive the blocked Quick Launch choice")
	}
	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })
}

// A clipboard-apply click whose repository switches or closes before the next
// frame drops its pending read instead of opening a dialog on the wrong or
// absent repository.
func TestClipboardPatchDropsReadIntentOnRepoSwitchOrClose(t *testing.T) {
	repoA := newGitRepo(t, "clippatch-switch-a")
	repoA.CommitFile("a.txt", "a\n", "commit a")
	patch := makeChangePatch(t, repoA, "a.txt", "a2\n")
	repoB := newGitRepo(t, "clippatch-switch-b")
	repoB.CommitFile("b.txt", "b\n", "commit b")

	h := newTestApp(t, repoA.StoreRepo(), repoB.StoreRepo())
	rig := installMenuBar(h)
	h.openRepo(repoA.StoreRepo())
	h.drain()

	// Switch repository before the next frame consumes readIntent.
	h.ui.SetClipboard(patch)
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.openRepo(repoB.StoreRepo())
	h.drain()
	if patchDialogOpen(h) {
		t.Fatal("switching repository before the frame opened Apply Patch on the new repository")
	}

	// Close repository before the next frame consumes readIntent.
	h.ui.SetClipboard(patch)
	clickMenuItem(t, rig, menuIDApplyPatchClipboard)
	h.app.session.Close()
	h.ui.Frame()
	if patchDialogOpen(h) {
		t.Fatal("closing repository before the frame still opened Apply Patch without a repository")
	}
}

// Non-patch text on the clipboard opens the dialog with Clipboard as its
// source and lets the existing git apply --check surface git's error.
func TestClipboardPatchNonPatchShowsGitError(t *testing.T) {
	repo := newGitRepo(t, "clippatch-garbage")
	repo.CommitFile("f.txt", "line\n", "base commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	h.ui.SetClipboard("this is definitely not a unified diff\n")
	clickClipboardPatchMenu(t, h, rig)
	if !accessAllHasExact(h.ui, "Source:") || !h.ui.HasText("Clipboard") {
		t.Fatalf("garbage clipboard dialog missing Source: Clipboard; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Cannot apply:") {
		t.Fatalf("garbage clipboard text did not show git's Cannot apply prediction; texts=%q", h.ui.Texts())
	}
	escapeCloses(t, h, func() bool { return !patchApplyUI(h.app).open })
}
