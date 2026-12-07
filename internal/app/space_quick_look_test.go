package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// assertNoOpenToast verifies no failure toast of opening a file shows: the
// pipeline surfaces every failure as one "Cannot open <name>:" toast, and
// the frame showing it consumes the app's toast field — so the toast's
// absence is only provable in the rendered texts, never in the field.
func assertNoOpenToast(t *testing.T, h *testHarness, name string) {
	t.Helper()
	joined := strings.Join(h.ui.Texts(), "\n")
	if strings.Contains(joined, "Cannot open "+name+":") {
		t.Fatalf("a failure toast for %q shows; texts=%q", name, joined)
	}
}

// pressSpaceQuickLook clicks the file row labeled rowLabel — focusing its
// list or row exactly as a user does — and presses Space on it, then drains
// the open pipeline's background read.
func pressSpaceQuickLook(t *testing.T, h *testHarness, rowLabel string) {
	t.Helper()
	mustClick(t, h, rowLabel)
	h.drain()
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()
}

// Space in the History detail flat list previews the selected row's committed
// version — matching the Quick Look menu entry byte for byte and falling back
// to the first parent for deleted files — while leaving the commit list, the
// sidebar filter, commit search, and open dialogs untouched.
func TestSpaceQuickLookHistoryFlatAndMenuParity(t *testing.T) {
	repo := newGitRepo(t, "sql-history-flat")
	repo.WriteFile("doomed.txt", "last words\n")
	repo.WriteFile("file.txt", "v1 line\n")
	repo.Git("add", "doomed.txt", "file.txt")
	repo.Git("commit", "-m", "first seed")
	first := headOf(t, repo)

	repo.Git("rm", "-q", "doomed.txt")
	repo.WriteFile("file.txt", "v1 line\nv2 line\n")
	repo.WriteFile("other.txt", "other line\n")
	repo.Git("add", "file.txt", "other.txt")
	repo.Git("commit", "-m", "second grow")
	second := headOf(t, repo)

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	if len(h.app.historyView.files) != 3 || h.app.historyView.files[0].Path != "doomed.txt" || h.app.historyView.files[1].Path != "file.txt" || h.app.historyView.files[2].Path != "other.txt" {
		t.Fatalf("fixture: files = %+v, want doomed.txt, file.txt, other.txt", h.app.historyView.files)
	}

	// Commit list holds focus right after clicking the commit row: Space
	// must stay silent rather than previewing the detail pane's file.
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()
	assertNoOpens(t, capture)
	assertNoOpenToast(t, h, "doomed.txt")

	// Menu Quick Look and Space on the same file row run the same pipeline
	// and write byte-identical snapshots of the commit's version.
	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Quick Look")
	h.drain()
	pressSpaceQuickLook(t, h, fileRowLabel("file.txt"))

	previewed := capture.previewedPaths()
	if len(previewed) != 2 {
		t.Fatalf("previews = %q, want menu and keyboard previews", previewed)
	}
	if previewed[0] == previewed[1] {
		t.Fatalf("both previews landed in the same snapshot %q, want one per preview", previewed[0])
	}
	assertSnapshotCopy(t, previewed[:1], snapParent, repo, second, "file.txt", "menu preview")
	assertSnapshotCopy(t, previewed[1:2], snapParent, repo, second, "file.txt", "space preview")

	// Only the focused list answers arrow navigation: Down moving the
	// selection from file.txt (1) to other.txt (2) proves focus rests on
	// the virtual list itself rather than on its bare rows.
	if h.app.historyView.fileSel != 1 {
		t.Fatalf("fileSel = %d after clicking file.txt, want 1", h.app.historyView.fileSel)
	}
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if h.app.historyView.fileSel != 2 {
		t.Fatalf("fileSel = %d after Down, want 2 — the file list did not hold focus", h.app.historyView.fileSel)
	}

	// Deleted file in the commit falls back to the first parent's version.
	pressSpaceQuickLook(t, h, fileRowLabel("doomed.txt"))
	previewed = capture.previewedPaths()
	if len(previewed) != 3 {
		t.Fatalf("previews after deleted row = %q, want 3", previewed)
	}
	assertSnapshotCopy(t, previewed[2:3], snapParent, repo, first, "doomed.txt", "deleted row preview")
	assertNoOpenExtras(t, capture, "preview")

	// A modal dialog opened while the file list holds focus swallows Space.
	mustClick(t, h, "New Branch")
	h.ui.Frame()
	if !h.ui.HasText("New Branch") {
		t.Fatalf("New Branch dialog did not open; texts=%q", h.ui.Texts())
	}
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	h.drain()
	if got := len(capture.previewedPaths()); got != 3 {
		t.Fatalf("previews while New Branch dialog open = %d, want 3", got)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()

	// Text inputs mounted alongside the file list (sidebar filter) and the
	// History commit search box still type spaces and never trigger preview.
	mustClick(t, h, "Filter Sidebar")
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	h.drain()
	if got := h.app.refsView.sidebarFilter; got != " " {
		t.Fatalf("sidebar filter = %q after typing space, want %q", got, " ")
	}
	if got := len(capture.previewedPaths()); got != 3 {
		t.Fatalf("previews while typing in sidebar filter = %d, want 3", got)
	}

	openSearchView(t, h)
	mustClick(t, h, "Search query")
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	h.drain()
	if got := h.app.searchUI().query; got != " " {
		t.Fatalf("search query = %q after typing space, want %q", got, " ")
	}
	if got := len(capture.previewedPaths()); got != 3 {
		t.Fatalf("previews while typing in History search = %d, want 3", got)
	}
}

// Space in the History detail tree previews a selected file row at the shown
// commit and keeps expanding and collapsing a selected folder row without
// opening anything.
func TestSpaceQuickLookHistoryTreeFileAndFolder(t *testing.T) {
	repo, one, _ := historyTreeFixture(t, "sql-history-tree")
	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "tree commit one")
	h.drain()
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if !h.app.historyView.treeMode {
		t.Fatal("clicking Show as Tree did not switch the view state")
	}

	alpha := "chain/deep/down/alpha.txt"
	pressSpaceQuickLook(t, h, fileRowLabel(alpha))
	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, one, alpha, "tree file preview")
	assertNoOpenExtras(t, capture, "preview")

	chain := "Folder chain/deep/down, 2 files"
	expanded := func(want bool) {
		t.Helper()
		info, ok := historyFolderShown(h, chain)
		if !ok {
			t.Fatalf("folder row %q missing; texts=%q", chain, h.ui.Texts())
		}
		if info.Expanded != want {
			t.Fatalf("folder row %q Expanded = %v, want %v", chain, info.Expanded, want)
		}
	}

	// Clicking the folder row collapses it and rests selection on it; Space
	// expands and collapses it again with no extra preview.
	mustClick(t, h, chain)
	h.ui.Frame()
	expanded(false)
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	expanded(true)
	if !historyFileRowShown(h, alpha) {
		t.Fatalf("chain file missing after Space expanded its folder; texts=%q", h.ui.Texts())
	}

	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	expanded(false)
	if historyFileRowShown(h, alpha) {
		t.Fatal("Space on the folder row left the chain file showing")
	}
	if got := len(capture.previewedPaths()); got != 1 {
		t.Fatalf("previews after folder Space toggles = %d, want 1", got)
	}
}

// Space on a two-commit comparison file row previews the target commit's
// version in both flat and tree modes, and falls back to the base version for
// a file the target deleted.
func TestSpaceQuickLookCompareFlatTreeAndDeleted(t *testing.T) {
	repo, fx := newCompareRepo(t, "sql-compare")
	repo.WriteFile("alpha.txt", "alpha v4\n")
	repo.Git("add", "alpha.txt")
	repo.Git("rm", "-q", "beta.txt")
	repo.Git("commit", "-m", "fourth update alpha and remove beta")
	c4 := headOf(t, repo)

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, c4, "fourth update alpha and remove beta", fx.c3, "third shrink")
	cmp := &h.app.historyView.compare
	if cmp.base.Hash != fx.c3 || cmp.target.Hash != c4 {
		t.Fatalf("fixture: base = %q target = %q, want c3 then c4", cmp.base.Hash, cmp.target.Hash)
	}

	pressSpaceQuickLook(t, h, fileRowLabel("alpha.txt"))
	pressSpaceQuickLook(t, h, fileRowLabel("beta.txt"))
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	pressSpaceQuickLook(t, h, fileRowLabel("alpha.txt"))

	previewed := capture.previewedPaths()
	if len(previewed) != 3 {
		t.Fatalf("previews = %q, want flat target, flat deleted base, and tree target", previewed)
	}
	assertSnapshotCopy(t, previewed[0:1], snapParent, repo, c4, "alpha.txt", "compare flat target")
	assertSnapshotCopy(t, previewed[1:2], snapParent, repo, fx.c3, "beta.txt", "compare deleted base")
	assertSnapshotCopy(t, previewed[2:3], snapParent, repo, c4, "alpha.txt", "compare tree target")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on Local Changes unstaged and staged file rows focuses the row button
// and previews the working-tree file directly without creating a snapshot,
// while staying completely silent on a deleted row.
func TestSpaceQuickLookChangesRowsDeletedAndFocus(t *testing.T) {
	repo := newGitRepo(t, "sql-changes-local")
	repo.CommitFile("mod.txt", "base mod\n", "initial mod")
	repo.CommitFile("staged.txt", "base staged\n", "initial staged")
	repo.CommitFile("gone.txt", "was here\n", "seed gone")
	repo.WriteFile("mod.txt", "base mod\nunstaged\n")
	repo.WriteFile("staged.txt", "base staged\nstaged\n")
	repo.Git("add", "staged.txt")
	if err := os.Remove(filepath.Join(repo.Path(), "gone.txt")); err != nil {
		t.Fatalf("delete gone.txt: %v", err)
	}

	h := openChangesHarness(t, repo)
	capture, snapParent := installOpenFileSeams(t, h)
	snap := h.app.session.Snapshot().Status
	var hasDeleted bool
	for _, f := range snap.Unstaged {
		if f.Path == "gone.txt" && f.Status == 'D' {
			hasDeleted = true
		}
	}
	if !hasDeleted {
		t.Fatalf("fixture: unstaged = %+v, want deleted gone.txt", snap.Unstaged)
	}

	// Clicking a Changes file row focuses its own ButtonBase directly.
	mustClick(t, h, "Unstaged mod.txt")
	h.drain()
	row, ok := h.ui.AccessByRole(ui.RoleButton, "Unstaged mod.txt")
	if !ok || !row.Focused {
		t.Fatalf("Unstaged mod.txt button focus = %+v (found=%v), want focused", row, ok)
	}
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()

	pressSpaceQuickLook(t, h, "Staged staged.txt")
	pressSpaceQuickLook(t, h, "Unstaged gone.txt")

	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	previewed := capture.previewedPaths()
	if len(previewed) != 2 {
		t.Fatalf("previews = %q, want mod.txt and staged.txt only", previewed)
	}
	for i, want := range []string{filepath.Join(root, "mod.txt"), filepath.Join(root, "staged.txt")} {
		if previewed[i] != want {
			t.Fatalf("preview %d = %q, want working-tree file %q", i, previewed[i], want)
		}
		if strings.HasPrefix(previewed[i], snapParent) {
			t.Fatalf("preview %d is inside the snapshot parent: a copy was made for a local repo", i)
		}
	}
	if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
		t.Fatalf("snapshot folders after local previews = %v, want none", got)
	}
	assertNoOpenExtras(t, capture, "preview")
	assertNoOpenToast(t, h, "gone.txt")
}

// Space typed into the Changes filter box, the commit message box, or a modal
// dialog opened over a focused file row inserts text as usual and never
// triggers a preview.
func TestSpaceQuickLookChangesInputsAndDialogSilent(t *testing.T) {
	repo := newGitRepo(t, "sql-changes-inputs")
	repo.CommitFile("mod.txt", "base\n", "initial mod")
	repo.WriteFile("mod.txt", "base\ndirty\n")

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)
	mustClick(t, h, "Unstaged mod.txt")
	h.drain()

	// Changes filter input.
	mustClick(t, h, "Filter Changes")
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	if got := h.app.changesView.filter; got != " " {
		t.Fatalf("changes filter = %q after typing space, want %q", got, " ")
	}
	mustClick(t, h, "Clear Filter")
	h.ui.Frame()

	// Commit message box.
	typeCommitMessage(t, h, "wip")
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	if got := h.app.changesView.message; got != "wip " {
		t.Fatalf("commit message = %q after typing space, want %q", got, "wip ")
	}

	// Open a modal dialog while a file row holds focus.
	mustClick(t, h, "Unstaged mod.txt")
	h.drain()
	mustClick(t, h, "Save Stash")
	h.ui.Frame()
	if !h.ui.HasText("Save Stash") {
		t.Fatalf("Save Stash dialog did not open; texts=%q", h.ui.Texts())
	}
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	h.drain()

	assertNoOpens(t, capture)
	if got := h.app.stashUI().saveMessage; got != " " {
		t.Fatalf("stash message = %q after typing space, want a single space", got)
	}
	if !h.ui.HasText("Save Stash") {
		t.Fatal("the Save Stash dialog closed on Space")
	}
}

// Space on a conflicted file row previews the exact same working-tree file
// that its Quick Look context menu entry opens.
func TestSpaceQuickLookConflictRow(t *testing.T) {
	repo := newGitRepo(t, "sql-conflict")
	repo.CommitFile("conflict.txt", "base\n", "initial conflict")
	repo.Git("checkout", "-q", "-b", "side")
	repo.CommitFile("conflict.txt", "side\n", "side change")
	repo.Git("checkout", "-q", "main")
	repo.CommitFile("conflict.txt", "main\n", "main change")
	if _, err := tryGitCommand(repo.Path(), "merge", "side"); err == nil {
		t.Fatal("fixture broken: the merge of side did not conflict")
	}

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)
	if len(h.app.session.Snapshot().Status.Conflicts) == 0 {
		t.Fatal("fixture broken: no conflicted files in the snapshot")
	}

	chooseFileMenuItem(t, h, "Conflicted conflict.txt", "Quick Look")
	h.drain()
	pressSpaceQuickLook(t, h, "Conflicted conflict.txt")

	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	want := filepath.Join(root, "conflict.txt")
	previewed := capture.previewedPaths()
	if len(previewed) != 2 || previewed[0] != want || previewed[1] != want {
		t.Fatalf("previews = %q, want [%q %q]", previewed, want, want)
	}
	assertNoOpenExtras(t, capture, "preview")
}

// Space in the All Files tree previews both root and nested files at the shown
// commit while keeping Space on folder rows toggling expansion without opening
// anything.
func TestSpaceQuickLookAllFilesTreeRows(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "sql-allfiles")
	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "files commit one")
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	pressSpaceQuickLook(t, h, fileRowLabel("root.txt"))

	for _, folder := range []string{"Folder chain", "Folder chain/deep", "Folder chain/deep/down"} {
		mustClick(t, h, folder)
		h.ui.Frame()
	}
	if !historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatalf("alpha.txt missing with every level expanded; texts=%q", h.ui.Texts())
	}
	pressSpaceQuickLook(t, h, fileRowLabel("chain/deep/down/alpha.txt"))

	// Folder row Space still collapses/expands and never previews.
	mustClick(t, h, "Folder chain/deep/down")
	h.ui.Frame()
	if historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatal("clicking Folder chain/deep/down did not collapse it")
	}
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()
	if !historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatalf("Space on Folder chain/deep/down did not expand it; texts=%q", h.ui.Texts())
	}

	previewed := capture.previewedPaths()
	if len(previewed) != 2 {
		t.Fatalf("previews = %q, want root.txt and nested alpha.txt only", previewed)
	}
	assertSnapshotCopy(t, previewed[0:1], snapParent, repo, one, "root.txt", "all-files root preview")
	assertSnapshotCopy(t, previewed[1:2], snapParent, repo, one, "chain/deep/down/alpha.txt", "all-files nested preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a submodule row of the All Files tree does nothing: the entry is a
// commit object, not a blob, so its open entries are disabled and Space stays
// silent with no preview and no toast.
func TestSpaceQuickLookAllFilesSubmoduleSilent(t *testing.T) {
	src := newGitRepo(t, "sql-allfiles-sub-src")
	src.CommitFile("inner.txt", "inner\n", "inner commit")
	repo := newGitRepo(t, "sql-allfiles-sub")
	repo.Git("-c", "protocol.file.allow=always", "submodule", "add", "--", src.Path(), "sub")
	repo.Git("commit", "-m", "add submodule")
	head := headOf(t, repo)

	h := newTestApp(t)
	capture, _ := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "add submodule")
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	if !historyFileRowShown(h, "sub") {
		t.Fatalf("submodule row missing; texts=%q", h.ui.Texts())
	}

	pressSpaceQuickLook(t, h, fileRowLabel("sub"))

	assertNoOpens(t, capture)
	assertNoOpenToast(t, h, "sub")
}
