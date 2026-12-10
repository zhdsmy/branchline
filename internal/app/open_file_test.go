package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// openFileCapture is the test seam of opening files outside the app: every
// default open, Quick Look preview, open -a launch and application pick is
// recorded, never executed, so no test can ever launch a real application or
// show a real dialog. The error the open seam answers is configurable.
type openFileCapture struct {
	mu         sync.Mutex
	opened     []string
	previewed  []string
	appCalls   [][2]string
	picks      int
	pickResult string
	openErr    error
}

func (c *openFileCapture) open(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.opened = append(c.opened, path)
	return c.openErr
}

func (c *openFileCapture) preview(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.previewed = append(c.previewed, path)
	return nil
}

func (c *openFileCapture) openWithApp(appPath, file string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.appCalls = append(c.appCalls, [2]string{appPath, file})
	return nil
}

func (c *openFileCapture) pickApp(_ *mygo.Window) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.picks++
	return c.pickResult, nil
}

func (c *openFileCapture) openedPaths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.opened...)
}

func (c *openFileCapture) previewedPaths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.previewed...)
}

func (c *openFileCapture) openWithCalls() [][2]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][2]string(nil), c.appCalls...)
}

func (c *openFileCapture) pickCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.picks
}

func (c *openFileCapture) setPickResult(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pickResult = path
}

func (c *openFileCapture) setOpenErr(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.openErr = err
}

// installOpenFileSeams replaces every opening seam of the app with captures
// and points the snapshot parent at a fresh temporary folder, so no test can
// launch a real application, show a real dialog, or write a snapshot into
// the system temporary folder. It must run before any of the menu entries is
// chosen, because the seams are read when the pipeline starts.
func installOpenFileSeams(t *testing.T, h *testHarness) (*openFileCapture, string) {
	t.Helper()
	capture := &openFileCapture{}
	snapParent := t.TempDir()
	st := openFileUI(h.app)
	st.open = capture.open
	st.preview = capture.preview
	st.openWith = capture.openWithApp
	st.pickApp = capture.pickApp
	externalDiffUI(h.app).snapshotParent = snapParent
	return capture, snapParent
}

// assertSnapshotFile verifies that exactly one path was captured, that it is
// a read-only (0400) snapshot file inside snapParent named wantName whose
// bytes equal want.
func assertSnapshotFile(t *testing.T, captured []string, snapParent, wantName, want, what string) string {
	t.Helper()
	if len(captured) != 1 {
		t.Fatalf("%s captured paths = %q, want exactly one", what, captured)
	}
	file := captured[0]
	if !strings.HasPrefix(file, snapParent+string(os.PathSeparator)) {
		t.Fatalf("%s file %q is not inside the snapshot parent %q", what, file, snapParent)
	}
	if filepath.Base(file) != wantName {
		t.Fatalf("%s snapshot name = %q, want %q", what, filepath.Base(file), wantName)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s snapshot %q: %v", what, file, err)
	}
	if string(data) != want {
		t.Fatalf("%s snapshot content = %q, want %q", what, string(data), want)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("stat %s snapshot %q: %v", what, file, err)
	}
	if info.Mode().Perm() != 0o400 {
		t.Fatalf("%s snapshot permissions = %o, want 0400", what, info.Mode().Perm())
	}
	return file
}

// assertSnapshotCopy verifies that exactly one path was captured, that it is
// a snapshot file of snapParent named after the repository file, that its
// content is what git stores at rev for path, and that it is read-only.
func assertSnapshotCopy(t *testing.T, captured []string, snapParent string, repo *gitRepoFixture, rev, path, what string) string {
	t.Helper()
	want := repo.Git("show", rev+":"+path)
	return assertSnapshotFile(t, captured, snapParent, filepath.Base(filepath.FromSlash(path)), want, what)
}

// assertNoOpens verifies that no opening of any kind was captured: the
// pipeline must have stopped before reaching the application.
func assertNoOpens(t *testing.T, capture *openFileCapture) {
	t.Helper()
	if got := capture.openedPaths(); len(got) != 0 {
		t.Fatalf("opens = %q, want none", got)
	}
	if got := capture.previewedPaths(); len(got) != 0 {
		t.Fatalf("previews = %q, want none", got)
	}
	if got := capture.openWithCalls(); len(got) != 0 {
		t.Fatalf("open -a calls = %q, want none", got)
	}
}

// openFileHistoryFixture builds a small linear history of file.txt:
// first seeds it, second grows it. It returns the two commit hashes.
func openFileHistoryFixture(t *testing.T, name string) (*gitRepoFixture, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	first := repo.CommitFile("file.txt", "v1 line\n", "first seed")
	second := repo.CommitFile("file.txt", "v1 line\nv2 line\n", "second grow")
	return repo, first, second
}

// The context menus of the three file-row kinds head with Open, Open With…
// and Quick Look followed by a separator, exactly in this order, before the
// entries each menu already had.
// This is the only shape pin of the History, comparison and Local Changes file row menus: adding an item there updates it here.
func TestOpenFileMenuOrder(t *testing.T) {
	repo, first, second := openFileHistoryFixture(t, "of-menu-order")

	// The History detail's file row: the open entries, then the external
	// diff, File History and Blame, then the two reset entries.
	h := newTestApp(t)
	installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()
	if err := h.ui.RightClick(fileRowLabel("file.txt")); err != nil {
		t.Fatalf("right-click history file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	wantHistory := []string{
		"Open", "Open With…", "Quick Look", "-",
		"Open in External Diff Tool", "File History…", "Blame…", "Copy as Patch", "-",
		"Reset File to State at Commit…", "Reset File to State Before Commit…",
	}
	if menu := h.ui.Menu(); !slices.Equal(menu, wantHistory) {
		t.Fatalf("history file row menu = %q, want %q", menu, wantHistory)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// The comparison's file row: the open entries and the external diff,
	// nothing else.
	selectComparePair(t, h, second, "second grow", first, "first seed")
	if err := h.ui.RightClick(fileRowLabel("file.txt")); err != nil {
		t.Fatalf("right-click compare file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	wantCompare := []string{"Open", "Open With…", "Quick Look", "-", "Open in External Diff Tool"}
	if menu := h.ui.Menu(); !slices.Equal(menu, wantCompare) {
		t.Fatalf("compare file row menu = %q, want %q", menu, wantCompare)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// The Local Changes file row: the open entries, then what the menu
	// always had, starting with the external diff.
	repo.WriteFile("file.txt", "v1 line\nv2 line\ndirty\n")
	h2 := openChangesHarness(t, repo)
	installOpenFileSeams(t, h2)
	if err := h2.ui.RightClick("Unstaged file.txt"); err != nil {
		t.Fatalf("right-click changes file row: %v\ntexts=%q", err, h2.ui.Texts())
	}
	wantChanges := []string{
		"Open", "Open With…", "Quick Look", "-",
		"Open in External Diff Tool", "-", "Stash Changes…", "File History…", "Blame…",
	}
	if menu := h2.ui.Menu(); !slices.Equal(menu, wantChanges) {
		t.Fatalf("changes file row menu = %q, want %q", menu, wantChanges)
	}
	h2.ui.CloseMenu()
	h2.ui.Frame()
}

// A file row of a deleted local change — staged or not — has its working
// tree file gone, so all three open entries stay in the menu but disabled.
func TestOpenFileChangesDeletedRowDisabled(t *testing.T) {
	repo := newGitRepo(t, "of-deleted-disabled")
	repo.CommitFile("gone-staged.txt", "staged\n", "seed both")
	repo.CommitFile("gone-unstaged.txt", "unstaged\n", "seed the other")
	repo.Git("rm", "-q", "gone-staged.txt")
	if err := os.Remove(filepath.Join(repo.Path(), "gone-unstaged.txt")); err != nil {
		t.Fatalf("delete gone-unstaged.txt: %v", err)
	}

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)
	snap := h.app.session.Snapshot().Status
	if len(snap.Staged) == 0 || snap.Staged[0].Status != 'D' {
		t.Fatalf("fixture: staged = %+v, want a deletion", snap.Staged)
	}
	var unstagedDeleted bool
	for _, f := range snap.Unstaged {
		if f.Status == 'D' {
			unstagedDeleted = true
		}
	}
	if !unstagedDeleted {
		t.Fatalf("fixture: unstaged = %+v, want a deletion", snap.Unstaged)
	}

	for _, row := range []string{"Staged gone-staged.txt", "Unstaged gone-unstaged.txt"} {
		if err := h.ui.RightClick(row); err != nil {
			t.Fatalf("right-click %q: %v\ntexts=%q", row, err, h.ui.Texts())
		}
		menu := h.ui.Menu()
		for _, item := range []string{"Open", "Open With…", "Quick Look"} {
			if !slices.Contains(menu, item) {
				t.Fatalf("menu of %q = %q, want %q present though disabled", row, menu, item)
			}
			if err := h.ui.ChooseMenuItem(item); err == nil {
				t.Fatalf("%q of deleted row %q is not disabled", item, row)
			}
		}
		h.ui.CloseMenu()
		h.ui.Frame()
	}
	assertNoOpens(t, capture)
}

// Open of a History file row reads the file's version of the commit into a
// read-only snapshot named after the file and opens it with the default
// application — in the flat list view.
func TestOpenFileHistoryRowListView(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "of-history-list")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Open")
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, second, "file.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// assertNoOpenExtras verifies the one captured path of kind is the only
// capture: neither of the other two openings ran.
func assertNoOpenExtras(t *testing.T, capture *openFileCapture, kind string) {
	t.Helper()
	switch kind {
	case "open":
		if got := capture.previewedPaths(); len(got) != 0 {
			t.Fatalf("previews = %q, want none beside the open", got)
		}
		if got := capture.openWithCalls(); len(got) != 0 {
			t.Fatalf("open -a calls = %q, want none beside the open", got)
		}
	case "preview":
		if got := capture.openedPaths(); len(got) != 0 {
			t.Fatalf("opens = %q, want none beside the preview", got)
		}
		if got := capture.openWithCalls(); len(got) != 0 {
			t.Fatalf("open -a calls = %q, want none beside the preview", got)
		}
	case "openwith":
		if got := capture.openedPaths(); len(got) != 0 {
			t.Fatalf("opens = %q, want none beside open -a", got)
		}
		if got := capture.previewedPaths(); len(got) != 0 {
			t.Fatalf("previews = %q, want none beside open -a", got)
		}
	}
}

// The tree view of the History detail's file list carries the same entries:
// Open of a nested file's row reads the same committed version.
func TestOpenFileHistoryRowTreeView(t *testing.T) {
	repo := newGitRepo(t, "of-history-tree")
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

	chooseFileMenuItem(t, h, fileRowLabel("dir/sub.txt"), "Open")
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, second, "dir/sub.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// Quick Look of a History file row reads the same committed version into a
// snapshot and previews it instead of opening it.
func TestOpenFileHistoryRowQuickLook(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "of-history-ql")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Quick Look")
	h.drain()

	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, second, "file.txt", "preview")
	assertNoOpenExtras(t, capture, "preview")
}

// Open With… first asks for the application, then reads the version into a
// snapshot and opens it with open -a of the picked application.
func TestOpenFileHistoryRowOpenWithPicked(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "of-history-openwith")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	capture.setPickResult("/Applications/Fake Editor.app")
	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Open With…")
	h.drain()

	if capture.pickCount() != 1 {
		t.Fatalf("application picks = %d, want exactly one", capture.pickCount())
	}
	calls := capture.openWithCalls()
	if len(calls) != 1 {
		t.Fatalf("open -a calls = %q, want exactly one", calls)
	}
	if calls[0][0] != "/Applications/Fake Editor.app" {
		t.Fatalf("open -a application = %q, want the picked /Applications/Fake Editor.app", calls[0][0])
	}
	assertSnapshotCopy(t, []string{calls[0][1]}, snapParent, repo, second, "file.txt", "open -a")
	assertNoOpenExtras(t, capture, "openwith")
}

// Canceling the application picker ends the flow at once: nothing is read,
// no snapshot folder appears, and nothing opens.
func TestOpenFileHistoryRowOpenWithCancelled(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "of-history-cancel")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	capture.setPickResult("")
	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Open With…")
	h.drain()

	if capture.pickCount() != 1 {
		t.Fatalf("application picks = %d, want exactly one", capture.pickCount())
	}
	assertNoOpens(t, capture)
	if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
		t.Fatalf("snapshot folders after a canceled pick = %v, want none", got)
	}
	if openFileUI(h.app).picking {
		t.Fatal("the picker flag is still set after the canceled pick")
	}
}

// A file the shown commit deleted opens the version of the commit's first
// parent — the last version that exists.
func TestOpenFileHistoryDeletedCommitReadsParent(t *testing.T) {
	repo := newGitRepo(t, "of-history-deleted")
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
	if len(h.app.historyView.files) != 1 || h.app.historyView.files[0].Status != 'D' {
		t.Fatalf("fixture: files = %+v, want exactly one deletion", h.app.historyView.files)
	}

	chooseFileMenuItem(t, h, fileRowLabel("doomed.txt"), "Open")
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, parent, "doomed.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// A renamed file opens at its new path: the snapshot carries the new name
// and the content the commit stores there.
func TestOpenFileHistoryRenamedFileUsesNewPath(t *testing.T) {
	repo := newGitRepo(t, "of-history-renamed")
	repo.CommitFile("before.txt", "rename me\n", "add before")
	repo.Git("mv", "before.txt", "after.txt")
	repo.Git("commit", "-m", "rename file")
	head := headOf(t, repo)

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "rename file")
	h.drain()
	if len(h.app.historyView.files) != 1 || h.app.historyView.files[0].Status != 'R' ||
		h.app.historyView.files[0].Path != "after.txt" || h.app.historyView.files[0].OrigPath != "before.txt" {
		t.Fatalf("fixture: files = %+v, want exactly one rename before.txt -> after.txt", h.app.historyView.files)
	}

	chooseFileMenuItem(t, h, fileRowLabel("after.txt"), "Open")
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, head, "after.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// Open of a comparison file row reads the version of the comparison's
// target — the newer commit.
func TestOpenFileCompareRowReadsTarget(t *testing.T) {
	repo, fx := newCompareRepo(t, "of-compare-target")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, fx.c2, "second grow", fx.c1, "first seed")
	cmp := &h.app.historyView.compare
	if cmp.base.Hash != fx.c1 || cmp.target.Hash != fx.c2 {
		t.Fatalf("fixture: base = %q target = %q, want c1 then c2", cmp.base.Hash, cmp.target.Hash)
	}

	chooseFileMenuItem(t, h, fileRowLabel("alpha.txt"), "Open")
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, fx.c2, "alpha.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// A file the comparison's target deleted opens the version of the base —
// the last version that exists.
func TestOpenFileCompareRowDeletedInTargetReadsBase(t *testing.T) {
	repo, fx := newCompareRepo(t, "of-compare-deleted")
	// Comparing c2 with c3 changes alpha.txt — a modification. For a
	// deletion the fixture extends the chain by one commit removing beta.txt.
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
	var deleted bool
	for _, f := range cmp.files {
		if f.Path == "beta.txt" && f.Status == 'D' {
			deleted = true
		}
	}
	if !deleted {
		t.Fatalf("fixture: compare files = %+v, want beta.txt deleted", cmp.files)
	}

	chooseFileMenuItem(t, h, fileRowLabel("beta.txt"), "Open")
	h.drain()

	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, fx.c3, "beta.txt", "open")
	assertNoOpenExtras(t, capture, "open")
}

// Open of a Local Changes row of a repository on this machine opens the
// working-tree file itself — unstaged, staged-only, untracked and conflicted
// files alike — never a snapshot copy.
func TestOpenFileChangesLocalRowsOpenWorktreeFile(t *testing.T) {
	repo := newGitRepo(t, "of-changes-local")
	repo.CommitFile("mod.txt", "base mod\n", "initial mod")
	repo.CommitFile("staged.txt", "base staged\n", "initial staged")
	repo.CommitFile("conflict.txt", "base conflict\n", "initial conflict")
	repo.Git("checkout", "-q", "-b", "side")
	repo.CommitFile("conflict.txt", "side\n", "side change")
	repo.Git("checkout", "-q", "main")
	repo.CommitFile("conflict.txt", "main\n", "main change")
	if _, err := tryGitCommand(repo.Path(), "merge", "side"); err == nil {
		t.Fatal("fixture broken: the merge of side did not conflict")
	}
	repo.WriteFile("mod.txt", "base mod\nunstaged\n")
	repo.WriteFile("staged.txt", "base staged\nstaged\n")
	repo.Git("add", "staged.txt")
	repo.WriteFile("untracked.txt", "brand new\n")

	h := openChangesHarness(t, repo)
	capture, snapParent := installOpenFileSeams(t, h)
	if len(h.app.session.Snapshot().Status.Conflicts) == 0 {
		t.Fatal("fixture broken: no conflicted files in the snapshot")
	}

	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	wantPaths := map[string]string{
		"Unstaged mod.txt":        filepath.Join(root, "mod.txt"),
		"Staged staged.txt":       filepath.Join(root, "staged.txt"),
		"Unstaged untracked.txt":  filepath.Join(root, "untracked.txt"),
		"Conflicted conflict.txt": filepath.Join(root, "conflict.txt"),
	}
	var order []string
	for row := range wantPaths {
		order = append(order, row)
	}
	slices.Sort(order)
	for _, row := range order {
		chooseFileMenuItem(t, h, row, "Open")
		h.drain()
	}

	opened := capture.openedPaths()
	if len(opened) != len(order) {
		t.Fatalf("opens = %q, want one per row %q", opened, order)
	}
	for i, row := range order {
		if opened[i] != wantPaths[row] {
			t.Fatalf("open of %q = %q, want the working-tree file %q itself, not a copy", row, opened[i], wantPaths[row])
		}
		if strings.HasPrefix(opened[i], snapParent) {
			t.Fatalf("open of %q is inside the snapshot parent: a copy was made for a local repository", row)
		}
	}
	if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
		t.Fatalf("snapshot folders after opening local working-tree files = %v, want none", got)
	}
	assertNoOpenExtras(t, capture, "open")
}

// A file deleted outside the app after its menu opened never reaches the
// application: the stat fails, the toast names the file, and nothing opens.
func TestOpenFileChangesFileMissingToasts(t *testing.T) {
	repo := newGitRepo(t, "of-changes-missing")
	repo.CommitFile("going.txt", "here\n", "seed going")
	repo.WriteFile("going.txt", "here\ndirty\n")

	h := openChangesHarness(t, repo)
	capture, _ := installOpenFileSeams(t, h)

	if err := h.ui.RightClick("Unstaged going.txt"); err != nil {
		t.Fatalf("right-click unstaged row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := os.Remove(filepath.Join(repo.Path(), "going.txt")); err != nil {
		t.Fatalf("delete the file behind the menu's back: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v", err)
	}
	h.drain()

	assertNoOpens(t, capture)
	joined := strings.Join(h.ui.Texts(), "\n")
	if !strings.Contains(joined, "Cannot open going.txt:") {
		t.Fatalf("the failure toast is missing; texts=%q", joined)
	}
}

// An opening the application refuses surfaces as the toast naming the file,
// with the snapshot left behind for the sweep.
func TestOpenFileHistoryOpenErrorToasts(t *testing.T) {
	repo, _, second := openFileHistoryFixture(t, "of-open-error")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	capture.setOpenErr(errors.New("application launch failed"))
	chooseFileMenuItem(t, h, fileRowLabel("file.txt"), "Open")
	h.drain()

	if got := capture.openedPaths(); len(got) != 1 {
		t.Fatalf("opens = %q, want exactly one attempt", got)
	}
	joined := strings.Join(h.ui.Texts(), "\n")
	if !strings.Contains(joined, "Cannot open file.txt: application launch failed") {
		t.Fatalf("the failure toast is missing; texts=%q", joined)
	}
	if got := extSnapshotDirs(t, snapParent); len(got) != 1 {
		t.Fatalf("snapshot folders after a failed open = %v, want exactly one left for the sweep", got)
	}
}

// A row whose version cannot be read — a submodule entry of the commit,
// which is a commit object, not a blob — toasts the failure and opens
// nothing.
func TestOpenFileHistoryReadFailureToasts(t *testing.T) {
	src := newGitRepo(t, "of-submodule-src")
	src.CommitFile("inner.txt", "inner\n", "inner commit")
	repo := newGitRepo(t, "of-submodule")
	repo.Git("-c", "protocol.file.allow=always", "submodule", "add", "--", src.Path(), "sub")
	repo.Git("commit", "-m", "add submodule")
	head := headOf(t, repo)

	h := newTestApp(t)
	capture, _ := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "add submodule")
	h.drain()
	var hasSub bool
	for _, f := range h.app.historyView.files {
		if f.Path == "sub" {
			hasSub = true
		}
	}
	if !hasSub {
		t.Fatalf("fixture: files = %+v, want the submodule entry sub", h.app.historyView.files)
	}

	chooseFileMenuItem(t, h, fileRowLabel("sub"), "Open")
	h.drain()

	assertNoOpens(t, capture)
	joined := strings.Join(h.ui.Texts(), "\n")
	if !strings.Contains(joined, "Cannot open sub:") {
		t.Fatalf("the failure toast is missing; texts=%q", joined)
	}
}

// Paths with spaces and non-ASCII characters open exactly as plain ones:
// the committed version reads by its exact name and the snapshot carries it,
// and the working-tree open lands on the file itself.
func TestOpenFilePathsWithSpacesAndNonASCII(t *testing.T) {
	repo := newGitRepo(t, "of-paths-unicode")
	const filePath = "docs/说明 one.txt"
	first := repo.CommitFile(filePath, "说明 v1\n", "create 说明 one")
	second := repo.CommitFile(filePath, "说明 v1\n说明 v2\n", "extend 说明 one")

	h := newTestApp(t)
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "extend 说明 one")
	h.drain()
	if len(h.app.historyView.files) != 1 || h.app.historyView.files[0].Path != filePath {
		t.Fatalf("fixture: files = %+v, want exactly %q", h.app.historyView.files, filePath)
	}

	// The History row's snapshot copy carries the file's name and content.
	chooseFileMenuItem(t, h, fileRowLabel(filePath), "Open")
	h.drain()
	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, second, filePath, "history open")

	// The comparison's row reads the target version of the same file.
	selectComparePair(t, h, second, "extend 说明 one", first, "create 说明 one")
	chooseFileMenuItem(t, h, fileRowLabel(filePath), "Open")
	h.drain()
	opened := capture.openedPaths()
	if len(opened) != 2 {
		t.Fatalf("compare opens = %q, want a second one", opened)
	}
	assertSnapshotCopy(t, opened[1:], snapParent, repo, second, filePath, "compare open")

	// The working-tree file itself opens from Local Changes, dirty with a
	// trailing space in the name's folder it never leaves.
	repo.WriteFile(filePath, "说明 v1\n说明 v2\n说明 dirty\n")
	h2 := openChangesHarness(t, repo)
	capture2, snapParent2 := installOpenFileSeams(t, h2)
	chooseFileMenuItem(t, h2, "Unstaged "+filePath, "Open")
	h2.drain()
	opened2 := capture2.openedPaths()
	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	want2 := filepath.Join(root, "docs", "说明 one.txt")
	if len(opened2) != 1 || opened2[0] != want2 {
		t.Fatalf("changes opens = %q, want exactly the working-tree file %q", opened2, want2)
	}
	if got := extSnapshotDirs(t, snapParent2); len(got) != 0 {
		t.Fatalf("snapshot folders after the local open = %v, want none", got)
	}
}

// Choosing Open With… again while an application picker is still open is
// ignored: no second picker starts, no blob is read, and no snapshot folder
// is created. Once the picker closes, a later Open With… works again.
func TestOpenFileOpenWithReentryIgnoredWhilePickerOpen(t *testing.T) {
	repo := newGitRepo(t, "of-openwith-reentry")
	repo.WriteFile("first.txt", "first v1\n")
	repo.WriteFile("second.txt", "second v1\n")
	repo.Git("add", "first.txt", "second.txt")
	repo.Git("commit", "-m", "seed two files")
	head := headOf(t, repo)

	cmdLog := git.NewCommandLog()
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return session.DefaultOpenGitRepo(meta).WithCommandLog(cmdLog)
	}
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "seed two files")
	h.drain()

	beforeRecs, _ := cmdLog.Snapshot()
	cmdStart := len(beforeRecs)

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unlock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unlock)

	var pickMu sync.Mutex
	var picks int
	openFileUI(h.app).pickApp = func(_ *mygo.Window) (string, error) {
		pickMu.Lock()
		picks++
		n := picks
		pickMu.Unlock()
		entered <- struct{}{}
		<-release
		if n == 1 {
			return "", nil
		}
		return "/Applications/Fake Editor.app", nil
	}

	chooseFileMenuItem(t, h, fileRowLabel("first.txt"), "Open With…")
	<-entered

	// A second Open With… while the first picker is open must be dropped.
	chooseFileMenuItem(t, h, fileRowLabel("second.txt"), "Open With…")
	if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
		t.Fatalf("snapshot folders while picker is open = %v, want none", got)
	}

	unlock()
	h.drain()

	pickMu.Lock()
	gotPicks := picks
	pickMu.Unlock()
	if gotPicks != 1 {
		t.Fatalf("application picks during re-entry = %d, want 1", gotPicks)
	}
	assertNoOpens(t, capture)
	if got := extSnapshotDirs(t, snapParent); len(got) != 0 {
		t.Fatalf("snapshot folders after canceled re-entry = %v, want none", got)
	}
	afterRecs, dropped := cmdLog.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records, want 0", dropped)
	}
	if len(afterRecs) != cmdStart {
		t.Fatalf("git commands during canceled/ignored Open With… = %+v, want none", afterRecs[cmdStart:])
	}
	if openFileUI(h.app).picking {
		t.Fatal("picking flag remained set after picker closed")
	}

	// After the first picker closes, a fresh Open With… proceeds normally.
	openFileUI(h.app).pickApp = capture.pickApp
	capture.setPickResult("/Applications/Fake Editor.app")
	chooseFileMenuItem(t, h, fileRowLabel("second.txt"), "Open With…")
	h.drain()

	if capture.pickCount() != 1 {
		t.Fatalf("follow-up picks = %d, want 1", capture.pickCount())
	}
	calls := capture.openWithCalls()
	if len(calls) != 1 || calls[0][0] != "/Applications/Fake Editor.app" {
		t.Fatalf("follow-up open -a calls = %q, want one call for Fake Editor.app", calls)
	}
	assertSnapshotCopy(t, []string{calls[0][1]}, snapParent, repo, head, "second.txt", "follow-up open -a")
}

// Opening files via Open, Quick Look and Open With… is strictly read-only:
// HEAD, branches, the index, the working tree and stashes are unchanged,
// only read git commands run, and committed snapshots are mode 0400.
func TestOpenFileReadOnlyLeavesRepoUntouched(t *testing.T) {
	repo, first, second := openFileHistoryFixture(t, "of-readonly")
	repo.Git("branch", "topic", first)
	repo.WriteFile("file.txt", "stashed draft\n")
	repo.Git("stash", "push", "-m", "saved draft")
	repo.WriteFile("staged.txt", "staged body\n")
	repo.Git("add", "staged.txt")
	repo.WriteFile("file.txt", "v1 line\nv2 line\nunstaged edit\n")
	repo.WriteFile("untracked.txt", "untracked body\n")

	type repoState struct {
		head      string
		refs      string
		index     string
		status    string
		stashes   string
		fileBody  string
		stageBody string
		extraBody string
	}
	readState := func() repoState {
		readBytes := func(rel string) string {
			b, err := os.ReadFile(filepath.Join(repo.Path(), rel))
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			return string(b)
		}
		return repoState{
			head:      repo.Git("rev-parse", "HEAD"),
			refs:      repo.Git("for-each-ref", "--format=%(refname) %(objectname)"),
			index:     repo.Git("ls-files", "--stage"),
			status:    repo.Git("status", "--porcelain=v1", "-uall"),
			stashes:   repo.Git("stash", "list"),
			fileBody:  readBytes("file.txt"),
			stageBody: readBytes("staged.txt"),
			extraBody: readBytes("untracked.txt"),
		}
	}
	before := readState()

	cmdLog := git.NewCommandLog()
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return session.DefaultOpenGitRepo(meta).WithCommandLog(cmdLog)
	}
	capture, snapParent := installOpenFileSeams(t, h)
	capture.setPickResult("/Applications/Fake Editor.app")

	// Exercise Open, Quick Look and Open With… on a History file row.
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, second, "second grow")
	h.drain()

	recs, _ := cmdLog.Snapshot()
	histStart := len(recs)
	for _, item := range []string{"Open", "Quick Look", "Open With…"} {
		chooseFileMenuItem(t, h, fileRowLabel("file.txt"), item)
		h.drain()
	}

	recs, dropped := cmdLog.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records during history opens, want 0", dropped)
	}
	histCmds := recs[histStart:]
	catFiles := 0
	for _, r := range histCmds {
		if len(r.Args) == 0 {
			t.Fatalf("empty git command args in %+v", r)
		}
		switch r.Args[0] {
		case "rev-parse":
		case "cat-file":
			catFiles++
		default:
			t.Fatalf("unexpected non-read git command during history open: %q (%v)", r.Command, r.Args)
		}
	}
	if catFiles < 3 {
		t.Fatalf("history open cat-file count = %d, want at least 3; commands=%+v", catFiles, histCmds)
	}
	assertSnapshotCopy(t, capture.openedPaths(), snapParent, repo, second, "file.txt", "history open")
	assertSnapshotCopy(t, capture.previewedPaths(), snapParent, repo, second, "file.txt", "history preview")
	calls := capture.openWithCalls()
	if len(calls) != 1 || calls[0][0] != "/Applications/Fake Editor.app" {
		t.Fatalf("history open -a calls = %q, want one call for Fake Editor.app", calls)
	}
	assertSnapshotCopy(t, []string{calls[0][1]}, snapParent, repo, second, "file.txt", "history open -a")

	// Exercise Open, Quick Look and Open With… on a Local Changes row.
	mustClick(t, h, "Changes")
	h.ui.Frame()
	h.drain()

	recs, _ = cmdLog.Snapshot()
	chgStart := len(recs)
	snapsBefore := len(extSnapshotDirs(t, snapParent))
	for _, item := range []string{"Open", "Quick Look", "Open With…"} {
		chooseFileMenuItem(t, h, "Unstaged file.txt", item)
		h.drain()
	}

	recs, dropped = cmdLog.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records during changes opens, want 0", dropped)
	}
	chgCmds := recs[chgStart:]
	revParses := 0
	for _, r := range chgCmds {
		if len(r.Args) == 0 || r.Args[0] != "rev-parse" {
			t.Fatalf("unexpected git command during local changes open: %q (%v)", r.Command, r.Args)
		}
		revParses++
	}
	if revParses < 3 {
		t.Fatalf("local changes rev-parse count = %d, want at least 3; commands=%+v", revParses, chgCmds)
	}
	root := strings.TrimSpace(repo.Git("rev-parse", "--show-toplevel"))
	wantWorktree := filepath.Join(root, "file.txt")
	if got := capture.openedPaths(); len(got) != 2 || got[1] != wantWorktree {
		t.Fatalf("local changes open = %q, want second entry %q", got, wantWorktree)
	}
	if got := capture.previewedPaths(); len(got) != 2 || got[1] != wantWorktree {
		t.Fatalf("local changes preview = %q, want second entry %q", got, wantWorktree)
	}
	if got := capture.openWithCalls(); len(got) != 2 || got[1] != [2]string{"/Applications/Fake Editor.app", wantWorktree} {
		t.Fatalf("local changes open -a = %q, want second entry for %q", got, wantWorktree)
	}
	if got := len(extSnapshotDirs(t, snapParent)); got != snapsBefore {
		t.Fatalf("snapshot folder count after local changes opens = %d, want unchanged %d", got, snapsBefore)
	}

	after := readState()
	if after != before {
		t.Fatalf("repository state changed after read-only opens:\nbefore = %+v\nafter  = %+v", before, after)
	}
}
