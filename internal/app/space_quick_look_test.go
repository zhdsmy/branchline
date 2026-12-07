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

// Space on a file row of the History detail's flat list previews exactly the
// version the commit holds for the file — the same pipeline the row's Quick
// Look menu entry runs.
func TestSpaceQuickLookHistoryFlatRow(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "sql-history-flat")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	pressSpaceQuickLook(t, h, fileRowLabel("file.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, second, "file.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on the row of a file the shown commit deleted previews the version
// of the commit's first parent — the last version that exists — exactly as
// the menu entry does.
func TestSpaceQuickLookHistoryDeletedRowReadsParent(t *testing.T) {
	repo := newGitRepo(t, "sql-history-deleted")
	repo.CommitFile("doomed.txt", "last words\n", "create doomed")
	repo.Git("rm", "-q", "doomed.txt")
	repo.Git("commit", "-m", "remove doomed")
	head := headOf(t, repo)
	parent := strings.TrimSpace(repo.Git("rev-parse", head+"^"))

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "remove doomed")
	h.drain()

	pressSpaceQuickLook(t, h, fileRowLabel("doomed.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, parent, "doomed.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a file row of the History detail's tree list previews the same
// committed version as the flat list does.
func TestSpaceQuickLookHistoryTreeRow(t *testing.T) {
	repo := newGitRepo(t, "sql-history-tree")
	repo.CommitFile("dir/sub.txt", "nested v1\n", "seed nested")
	second := repo.CommitFile("dir/sub.txt", "nested v1\nnested v2\n", "grow nested")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "grow nested")
	h.drain()
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if !h.app.historyView.treeMode {
		t.Fatal("clicking Show as Tree did not switch the view state")
	}

	pressSpaceQuickLook(t, h, fileRowLabel("dir/sub.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, second, "dir/sub.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a folder row of the History detail's tree still expands and
// collapses the folder, never opening anything.
func TestSpaceQuickLookHistoryTreeFolderToggles(t *testing.T) {
	repo, one, _ := historyTreeFixture(t, "sql-history-folder")
	h := newTestApp(t)
	capture, _ := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "tree commit one")
	h.drain()
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	chain := "Folder chain/deep/down, 2 files"
	alpha := "chain/deep/down/alpha.txt"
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

	// A click on the folder row rests the selection on it while collapsing
	// it; Space expands it again, exactly as clicking it does.
	mustClick(t, h, chain)
	h.ui.Frame()
	expanded(false)
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	expanded(true)
	if !historyFileRowShown(h, alpha) {
		t.Fatalf("chain file missing after Space expanded its folder; texts=%q", h.ui.Texts())
	}

	// Space on the expanded folder collapses it again.
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	expanded(false)
	if historyFileRowShown(h, alpha) {
		t.Fatal("Space on the folder row left the chain file showing")
	}
	assertNoOpens(t, capture)
}

// Space on a file row of the two-commit comparison's flat list previews the
// file's version at the comparison's target.
func TestSpaceQuickLookCompareFlatRow(t *testing.T) {
	repo, fx := newCompareRepo(t, "sql-compare-flat")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, fx.c2, "second grow", fx.c1, "first seed")
	cmp := &h.app.historyView.compare
	if cmp.base.Hash != fx.c1 || cmp.target.Hash != fx.c2 {
		t.Fatalf("fixture: base = %q target = %q, want c1 then c2", cmp.base.Hash, cmp.target.Hash)
	}

	pressSpaceQuickLook(t, h, fileRowLabel("alpha.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, fx.c2, "alpha.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a comparison file row the target deleted previews the base
// version, where the file last existed.
func TestSpaceQuickLookCompareDeletedInTargetReadsBase(t *testing.T) {
	repo, fx := newCompareRepo(t, "sql-compare-deleted")
	repo.Git("rm", "-q", "beta.txt")
	repo.Git("commit", "-m", "fourth remove beta")
	c4 := headOf(t, repo)

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, c4, "fourth remove beta", fx.c3, "third shrink")
	cmp := &h.app.historyView.compare
	if cmp.base.Hash != fx.c3 || cmp.target.Hash != c4 {
		t.Fatalf("fixture: base = %q target = %q, want c3 then c4", cmp.base.Hash, cmp.target.Hash)
	}

	pressSpaceQuickLook(t, h, fileRowLabel("beta.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, fx.c3, "beta.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a file row of the comparison's tree list previews the target
// version exactly as the flat list does.
func TestSpaceQuickLookCompareTreeRow(t *testing.T) {
	repo, fx := newCompareRepo(t, "sql-compare-tree")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, fx.c2, "second grow", fx.c1, "first seed")
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	pressSpaceQuickLook(t, h, fileRowLabel("alpha.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, fx.c2, "alpha.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// The keyboard shortcut and the menu entry of one row run the same open
// pipeline: the two previews land in snapshots whose bytes are identical.
func TestSpaceQuickLookMatchesMenuPreview(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "sql-menu-parity")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Quick Look")
	h.drain()
	pressSpaceQuickLook(t, h, fileRowLabel("file.txt"))

	previewed := capture.previewedPaths()
	if len(previewed) != 2 {
		t.Fatalf("previews = %q, want the menu's and the keyboard's", previewed)
	}
	if previewed[0] == previewed[1] {
		t.Fatalf("both previews landed in the same snapshot %q, want one per preview", previewed[0])
	}
	menu := assertSnapshotFile(t, previewed[:1], snapParent, "file.txt", repo.Git("show", second+":file.txt"), "menu preview")
	keyboard := assertSnapshotFile(t, previewed[1:], snapParent, "file.txt", repo.Git("show", second+":file.txt"), "keyboard preview")
	if menu == "" || keyboard == "" {
		t.Fatal("unreachable: the assertions above return the snapshot paths")
	}
}

// Space on a file row of Local Changes previews the working-tree file
// itself — never a snapshot copy — whether the change is staged or not.
func TestSpaceQuickLookChangesRowsPreviewWorktreeFile(t *testing.T) {
	repo := newGitRepo(t, "sql-changes-local")
	repo.CommitFile("mod.txt", "base mod\n", "initial mod")
	repo.CommitFile("staged.txt", "base staged\n", "initial staged")
	repo.WriteFile("mod.txt", "base mod\nunstaged\n")
	repo.WriteFile("staged.txt", "base staged\nstaged\n")
	repo.Git("add", "staged.txt")

	h := openChangesHarness(t, repo)
	capture, snapParent := installOpenFileSeams(t, h)

	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	for _, row := range []string{"Unstaged mod.txt", "Staged staged.txt"} {
		pressSpaceQuickLook(t, h, row)
	}

	previewed := capture.previewedPaths()
	if len(previewed) != 2 {
		t.Fatalf("previews = %q, want one per row", previewed)
	}
	for i, want := range []string{filepath.Join(root, "mod.txt"), filepath.Join(root, "staged.txt")} {
		if previewed[i] != want {
			t.Fatalf("preview %d = %q, want the working-tree file %q itself, not a copy", i, previewed[i], want)
		}
		if strings.HasPrefix(previewed[i], snapParent) {
			t.Fatalf("preview %d is inside the snapshot parent: a copy was made for a local repository", i)
		}
	}
	if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
		t.Fatalf("snapshot folders after the space previews = %v, want none", got)
	}
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a row of a file the working tree no longer has does nothing: its
// open entries are disabled in the menu, so the key is as silent as they
// are — no preview and no toast.
func TestSpaceQuickLookChangesDeletedRowSilent(t *testing.T) {
	repo := newGitRepo(t, "sql-changes-deleted")
	repo.CommitFile("gone.txt", "was here\n", "seed gone")
	if err := os.Remove(filepath.Join(repo.Path(), "gone.txt")); err != nil {
		t.Fatalf("delete gone.txt: %v", err)
	}

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)
	snap := h.app.session.Snapshot().Status
	var deleted bool
	for _, f := range snap.Unstaged {
		if f.Status == 'D' {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("fixture: unstaged = %+v, want a deletion", snap.Unstaged)
	}

	pressSpaceQuickLook(t, h, "Unstaged gone.txt")

	assertNoOpens(t, capture)
	assertNoOpenToast(t, h, "gone.txt")
}

// Space on a conflicted file's row previews exactly what the row's Quick
// Look menu entry previews: the working-tree file the conflict left behind.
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

	pressSpaceQuickLook(t, h, "Conflicted conflict.txt")

	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	previewed := capture.previewedPaths()
	want := filepath.Join(root, "conflict.txt")
	if len(previewed) != 1 || previewed[0] != want {
		t.Fatalf("previews = %q, want exactly the working-tree file %q", previewed, want)
	}
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a file row of the all-files tree previews the file's version at
// the commit the tree lists.
func TestSpaceQuickLookAllFilesRow(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "sql-allfiles")
	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "files commit one")
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	pressSpaceQuickLook(t, h, fileRowLabel("root.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, one, "root.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a file nested in the tree's folders previews the same committed
// version once its folder shows it.
func TestSpaceQuickLookAllFilesNestedRow(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "sql-allfiles-nested")
	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "files commit one")
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	for _, folder := range []string{"Folder chain", "Folder chain/deep", "Folder chain/deep/down"} {
		mustClick(t, h, folder)
		h.ui.Frame()
	}
	if !historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatalf("alpha.txt missing with every level expanded; texts=%q", h.ui.Texts())
	}

	pressSpaceQuickLook(t, h, fileRowLabel("chain/deep/down/alpha.txt"))

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, one, "chain/deep/down/alpha.txt", "space preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Space on a submodule row of the all-files tree does nothing: the entry is
// a commit object, not a blob, so its open entries are disabled and the key
// is as silent as they are.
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

// Space with the focus in the History commit list previews nothing: the
// shortcut belongs to the file lists alone, and a commit row has no Quick
// Look at all.
func TestSpaceQuickLookCommitListSilent(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "sql-commitlist")

	h := newTestApp(t)
	capture, _ := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	// The commit list holds the focus after its row's click; Space there
	// must not reach the file the detail shows.
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()

	assertNoOpens(t, capture)
	assertNoOpenToast(t, h, "file.txt")
}

// Space typed into the commit message box is text, exactly as before the
// file rows learned their shortcut: the box gains a space and nothing
// previews.
func TestSpaceQuickLookCommitMessageTypesSpace(t *testing.T) {
	repo := newGitRepo(t, "sql-message")
	repo.CommitFile("mod.txt", "base\n", "initial mod")
	repo.WriteFile("mod.txt", "base\ndirty\n")

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)
	typeCommitMessage(t, h, "wip")
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()

	if got := h.app.changesView.message; got != "wip " {
		t.Fatalf("commit message = %q after typing a space, want %q", got, "wip ")
	}
	h.drain()
	assertNoOpens(t, capture)
}

// Space pressed while a dialog is open never reaches the file rows behind
// it: nothing previews, and the dialog's own input takes the key as text.
func TestSpaceQuickLookDialogOpenSilent(t *testing.T) {
	repo := newGitRepo(t, "sql-dialog")
	repo.CommitFile("mod.txt", "base\n", "initial mod")
	repo.WriteFile("mod.txt", "base\ndirty\n")

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)
	// Focus rests on a file row before the dialog opens: if the key could
	// slip past the dialog at all, this is the shape it would slip through.
	mustClick(t, h, "Unstaged mod.txt")
	h.drain()

	h.app.openSaveStashDialog()
	h.ui.Frame()
	if !h.ui.HasText("Save Stash") {
		t.Fatalf("the Save Stash dialog did not open; texts=%q", h.ui.Texts())
	}

	// The dialog's message field is focused, so the space lands in it as
	// text; behind the dialog nothing may answer the key either way.
	h.ui.TypeKey(0, ui.KeySpace, " ")
	h.ui.Frame()
	h.drain()

	assertNoOpens(t, capture)
	st := h.app.stashUI()
	if st.saveMessage != " " {
		t.Fatalf("stash message = %q after typing a space, want a single space", st.saveMessage)
	}
	if !h.ui.HasText("Save Stash") {
		t.Fatal("the dialog closed on Space")
	}
}

// The focus the file rows' shortcut answers really is what the tests click:
// a click on a History flat-list row leaves the keyboard focus on the file
// list itself — the list's own arrow keys move the selection afterwards,
// which only the focused list answers — and a click on a Changes row
// focuses its button, whose accessibility node reports the focus itself
// rather than through the rows a list describes.
func TestSpaceQuickLookFocusRestsWhereRowsAnswer(t *testing.T) {
	repo := newGitRepo(t, "sql-focus")
	repo.CommitFile("base.txt", "base\n", "base commit")
	pair := historyTreeCommit(repo, "seed pair", map[string]string{
		"one.txt": "one v1\n",
		"two.txt": "two v1\n",
	})

	h := newTestApp(t)
	installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, pair, "seed pair")
	h.drain()
	if len(h.app.historyView.files) != 2 || h.app.historyView.files[0].Path != "one.txt" || h.app.historyView.files[1].Path != "two.txt" {
		t.Fatalf("fixture: files = %+v, want one.txt then two.txt", h.app.historyView.files)
	}

	mustClick(t, h, fileRowLabel("one.txt"))
	h.ui.Frame()
	if h.app.historyView.fileSel != 0 {
		t.Fatalf("fileSel = %d after the click, want 0", h.app.historyView.fileSel)
	}
	// Only the focused list answers its navigation keys: Down moving the
	// selection to the next row proves the focus is the list's, since its
	// rows are bare text and can never take it.
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if h.app.historyView.fileSel != 1 {
		t.Fatalf("fileSel = %d after Down, want 1 — the list did not hold the focus", h.app.historyView.fileSel)
	}

	repo.WriteFile("one.txt", "one v1\ndirty\n")
	h2 := openChangesHarness(t, repo)
	installOpenFileSeams(t, h2)
	mustClick(t, h2, "Unstaged one.txt")
	h2.ui.Frame()
	row, ok := h2.ui.AccessByRole(ui.RoleButton, "Unstaged one.txt")
	if !ok {
		t.Fatalf("the changes row is missing; texts=%q", h2.ui.Texts())
	}
	if !row.Focused {
		t.Fatalf("the changes row's button does not hold the focus after its click; info=%+v", row)
	}
}
