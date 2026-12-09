package app

import (
	"slices"
	"strings"
	"testing"
)

// historyFilesMenuFixture builds one commit with a plain file inside a
// folder and a submodule entry beside it, returning the fixture, the
// commit hash and the submodule's commit hash.
func historyFilesMenuFixture(t *testing.T, name string) (*gitRepoFixture, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.WriteFile("docs/guide.txt", "guide v1\n")
	repo.WriteFile("plain.txt", "plain v1\n")
	repo.Git("add", "--", "docs/guide.txt", "plain.txt")
	repo.Git("commit", "-m", "seed files")
	sub := newGitRepo(t, name+"-subsrc")
	subHead := sub.CommitFile("inner.txt", "inner\n", "inner commit")
	repo.Git("update-index", "--add", "--cacheinfo", "160000,"+subHead+",libs/libsub")
	repo.Git("commit", "-m", "menu fixture")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return repo, head, subHead
}

// rightClickAllFilesRow opens the context menu of the all-files row.
func rightClickAllFilesRow(t *testing.T, h *testHarness, rowLabel string) []string {
	t.Helper()
	if err := h.ui.RightClick(rowLabel); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", rowLabel, err, h.ui.Texts())
	}
	return h.ui.Menu()
}

// The file row's menu is Open, Open With…, Quick Look, a separator, File
// History…, Blame…, a separator, Copy Path — nothing else.
// This is the only shape pin of the All Files file row menu: adding an item there updates it here.
func TestHistoryAllFilesFileRowMenuOrder(t *testing.T) {
	repo, head, _ := historyFilesMenuFixture(t, "hfiles-menu-order")
	h := openAllFilesAtCommit(t, repo, head, "menu fixture")
	installOpenFileSeams(t, h)

	menu := rightClickAllFilesRow(t, h, fileRowLabel("plain.txt"))
	want := []string{"Open", "Open With…", "Quick Look", "-", "File History…", "Blame…", "-", "Copy Path"}
	if !slices.Equal(menu, want) {
		t.Fatalf("file row menu = %q, want %q", menu, want)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Open of a file row reads the file's version at the commit the tree
// belongs to into the read-only snapshot, never the working-tree version.
func TestHistoryAllFilesFileRowOpenReadsCommittedVersion(t *testing.T) {
	repo, head, _ := historyFilesMenuFixture(t, "hfiles-menu-open")
	// Dirty the working tree: the open must still deliver the committed
	// bytes, proving the revision is the commit.
	repo.WriteFile("plain.txt", "plain v1\nworktree dirt\n")

	h := openAllFilesAtCommit(t, repo, head, "menu fixture")
	capture, snapParent := installOpenFileSeams(t, h)

	if err := h.ui.RightClick(fileRowLabel("plain.txt")); err != nil {
		t.Fatalf("right-click file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v", err)
	}
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, head, "plain.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// File History… opens the inspector for the row's file, and Blame… pins it
// at the commit the tree belongs to rather than at HEAD.
func TestHistoryAllFilesFileRowHistoryAndBlame(t *testing.T) {
	repo := newGitRepo(t, "hfiles-menu-inspect")
	first := repo.CommitFile("tracked.txt", "l1\n", "first tracked")
	second := repo.CommitFile("tracked.txt", "l1\nl2\n", "second tracked")
	third := repo.CommitFile("other.txt", "other\n", "third other")

	h := openAllFilesAtCommit(t, repo, second, "second tracked")
	_ = first
	_ = third

	// File History walks HEAD for the file.
	if err := h.ui.RightClick(fileRowLabel("tracked.txt")); err != nil {
		t.Fatalf("right-click file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("File History…"); err != nil {
		t.Fatalf("choose File History…: %v", err)
	}
	h.drain()
	st := h.app.fileInspectorUI()
	if !st.open || st.originPage != pageHistory || st.path != "tracked.txt" {
		t.Fatalf("inspector open=%v origin=%v path=%q, want history file history of tracked.txt", st.open, st.originPage, st.path)
	}
	if st.mode != inspectorModeHistory {
		t.Fatalf("inspector mode = %d, want file history", st.mode)
	}

	// Blame pins the second commit, not HEAD: the blame revision is the
	// commit the tree belongs to.
	h.app.closeFileInspector()
	h.ui.Frame()
	if err := h.ui.RightClick(fileRowLabel("tracked.txt")); err != nil {
		t.Fatalf("right-click file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Blame…"); err != nil {
		t.Fatalf("choose Blame…: %v", err)
	}
	h.drain()
	st = h.app.fileInspectorUI()
	if st.mode != inspectorModeBlame {
		t.Fatalf("inspector mode = %d, want blame", st.mode)
	}
	if st.blameRev != second {
		t.Fatalf("blame rev = %q, want the tree's commit %q, not HEAD %q", st.blameRev, second, third)
	}
}

// Copy Path of a file row puts the repository-relative path on the
// clipboard.
func TestHistoryAllFilesFileRowCopyPath(t *testing.T) {
	repo, head, _ := historyFilesMenuFixture(t, "hfiles-menu-copy")
	h := openAllFilesAtCommit(t, repo, head, "menu fixture")

	h.ui.SetClipboard("")
	if err := h.ui.RightClick(fileRowLabel("plain.txt")); err != nil {
		t.Fatalf("right-click file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path: %v", err)
	}
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "plain.txt" {
		t.Fatalf("clipboard = %q, want plain.txt", got)
	}

	// A nested file copies its full repository-relative path.
	mustClick(t, h, "Folder docs")
	h.ui.Frame()
	h.ui.SetClipboard("")
	if err := h.ui.RightClick(fileRowLabel("docs/guide.txt")); err != nil {
		t.Fatalf("right-click nested file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path of nested file: %v", err)
	}
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "docs/guide.txt" {
		t.Fatalf("clipboard = %q, want docs/guide.txt", got)
	}
}

// The submodule row's menu keeps the same shape but disables every item
// but Copy Path, which still copies.
// This repeats the All Files file row shape that
// TestHistoryAllFilesFileRowMenuOrder pins: adding an item to that menu
// updates both.
func TestHistoryAllFilesSubmoduleRowMenuDisabledItems(t *testing.T) {
	repo, head, _ := historyFilesMenuFixture(t, "hfiles-menu-sub")
	h := openAllFilesAtCommit(t, repo, head, "menu fixture")
	capture, _ := installOpenFileSeams(t, h)

	mustClick(t, h, "Folder libs")
	h.ui.Frame()
	menu := rightClickAllFilesRow(t, h, fileRowLabel("libs/libsub"))
	want := []string{"Open", "Open With…", "Quick Look", "-", "File History…", "Blame…", "-", "Copy Path"}
	if !slices.Equal(menu, want) {
		t.Fatalf("submodule row menu = %q, want %q", menu, want)
	}
	for _, item := range []string{"Open", "Open With…", "Quick Look", "File History…", "Blame…"} {
		if err := h.ui.ChooseMenuItem(item); err == nil {
			t.Fatalf("%q of the submodule row is not disabled", item)
		}
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Copy Path still copies the submodule's path.
	h.ui.SetClipboard("")
	if err := h.ui.RightClick(fileRowLabel("libs/libsub")); err != nil {
		t.Fatalf("right-click submodule row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("Copy Path of the submodule row is disabled: %v", err)
	}
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "libs/libsub" {
		t.Fatalf("clipboard = %q, want libs/libsub", got)
	}
	assertNoOpens(t, capture)
	if st := h.app.fileInspectorUI(); st.open {
		t.Fatal("the inspector opened although the submodule's entries are disabled")
	}
}

// The folder row's menu is Copy Path alone, copying the folder's
// repository-relative path.
func TestHistoryAllFilesFolderRowMenuOnlyCopyPath(t *testing.T) {
	repo, head, _ := historyFilesMenuFixture(t, "hfiles-menu-folder")
	h := openAllFilesAtCommit(t, repo, head, "menu fixture")

	menu := rightClickAllFilesRow(t, h, "Folder docs")
	want := []string{"Copy Path"}
	if !slices.Equal(menu, want) {
		t.Fatalf("folder row menu = %q, want %q", menu, want)
	}
	h.ui.SetClipboard("")
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path of the folder row: %v", err)
	}
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "docs" {
		t.Fatalf("clipboard = %q, want docs", got)
	}
}

// Choosing Copy Path on a file or folder row flushes onto the fake clipboard
// inside the menu-choice frame itself, so immediately leaving History for
// another page never drops the path and returning never overwrites a newer
// clipboard value.
func TestHistoryAllFilesCopyPathImmediatePageSwitch(t *testing.T) {
	repo, head, _ := historyFilesMenuFixture(t, "hfiles-menu-leave")
	h := openAllFilesAtCommit(t, repo, head, "menu fixture")

	mustClick(t, h, "Folder docs")
	h.ui.Frame()

	// File row: Copy Path followed immediately by leaving History (no extra
	// Frame call between ChooseMenuItem and clicking Local Changes).
	h.ui.SetClipboard("")
	if err := h.ui.RightClick(fileRowLabel("docs/guide.txt")); err != nil {
		t.Fatalf("right-click nested file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path of nested file: %v", err)
	}
	mustClick(t, h, "Changes")
	h.ui.Frame()
	if h.app.route.page != pageChanges {
		t.Fatalf("page = %v after clicking sidebar Changes, want pageChanges", h.app.route.page)
	}
	if got := h.ui.Clipboard(); got != "docs/guide.txt" {
		t.Fatalf("clipboard after immediate page switch = %q, want docs/guide.txt", got)
	}

	// Returning to History must not replay an old buffered clipboard write.
	h.ui.SetClipboard("newer-clipboard")
	mustClick(t, h, "History")
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "newer-clipboard" {
		t.Fatalf("clipboard overwritten on return to History: got %q, want newer-clipboard", got)
	}

	// Folder row: same immediate leave after Copy Path.
	h.ui.SetClipboard("")
	if err := h.ui.RightClick("Folder docs"); err != nil {
		t.Fatalf("right-click folder row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path of folder row: %v", err)
	}
	mustClick(t, h, "Changes")
	h.ui.Frame()
	if h.app.route.page != pageChanges {
		t.Fatalf("page = %v after clicking sidebar Changes, want pageChanges", h.app.route.page)
	}
	if got := h.ui.Clipboard(); got != "docs" {
		t.Fatalf("folder clipboard after immediate page switch = %q, want docs", got)
	}
}
