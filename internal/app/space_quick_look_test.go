package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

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
