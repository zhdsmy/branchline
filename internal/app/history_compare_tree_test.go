package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
)

// compareTreeFixture is a three-commit chain made for the comparison tree
// tests: c1 seeds two folder chains and a root file, c2 grows one chain file
// and adds a file to a folder of its own, c3 revises the chain file again
// and adds another file beside it. Comparing c1 with c2 covers the chain
// folder, the added file's folder and the root file; comparing c2 with c3
// never lists the folder only c2 introduced, so a stale read of the first
// pair cannot hide behind rows of the second.
type compareTreeFixture struct {
	c1, c2, c3 string
}

// newCompareTreeRepo builds the three-commit comparison tree fixture.
func newCompareTreeRepo(t *testing.T, name string) (*gitRepoFixture, compareTreeFixture) {
	t.Helper()
	repo := newGitRepo(t, name)
	var f compareTreeFixture
	f.c1 = historyTreeCommit(repo, "tree base", map[string]string{
		"chain/deep/down/alpha.txt": "alpha one\n",
		"chain/deep/down/beta.txt":  "beta one\n",
		"pack/one.txt":              "pack one\n",
		"root.txt":                  "root one\n",
	})
	f.c2 = historyTreeCommit(repo, "tree middle", map[string]string{
		"chain/deep/down/alpha.txt": "alpha two\n",
		"seedonly/seed.txt":         "seed\n",
	})
	f.c3 = historyTreeCommit(repo, "tree tip", map[string]string{
		"chain/deep/down/alpha.txt": "alpha three\n",
		"chain/deep/down/gamma.txt": "gamma\n",
	})
	return repo, f
}

func TestHistoryCompareTreeToggleAppliesEverywhereAndPersists(t *testing.T) {
	// Show as Tree in the comparison's header switches the comparison itself
	// to folder rows, the single commit's list follows when the comparison
	// is left behind, and a fresh app over the same store opens both as a
	// tree again: the three lists share the one repository setting.
	repo, f := newCompareTreeRepo(t, "cmptree-toggle")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	saved := h.app.session.Meta()
	selectComparePair(t, h, f.c3, "tree tip", f.c1, "tree base")

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if !h.app.historyView.treeMode {
		t.Fatal("clicking Show as Tree in the comparison did not switch the view state")
	}
	for _, label := range []string{"Folder chain/deep/down, 2 files", "Folder seedonly, 1 file"} {
		if _, ok := historyFolderShown(h, label); !ok {
			t.Fatalf("compare folder row %q missing in tree mode; texts=%q", label, h.ui.Texts())
		}
	}
	for _, path := range []string{"chain/deep/down/alpha.txt", "seedonly/seed.txt"} {
		if !historyFileRowShown(h, path) {
			t.Fatalf("compare file row %q missing in tree mode; texts=%q", path, h.ui.Texts())
		}
	}
	if _, ok := historyFolderShown(h, "Folder chain, 2 files"); ok {
		t.Fatal("the single-child folder chain did not merge into chain/deep/down")
	}
	var order []string
	for _, r := range h.app.historyView.compare.tree.treeRows.Rows {
		if r.Folder {
			order = append(order, "folder:"+r.FullPath)
		} else {
			order = append(order, "file:"+r.File.Path)
		}
	}
	wantOrder := []string{
		"folder:chain/deep/down",
		"file:chain/deep/down/alpha.txt",
		"file:chain/deep/down/gamma.txt",
		"folder:seedonly",
		"file:seedonly/seed.txt",
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("compare tree row order = %q, want %q", order, wantOrder)
	}

	// Leaving the comparison for the single commit keeps the tree choice.
	clickCommitRow(t, h, f.c3, "tree tip")
	h.ui.Frame()
	h.drain()
	if h.app.historyView.mode != historySingleCommit {
		t.Fatalf("mode = %d after the plain click, want single commit", h.app.historyView.mode)
	}
	if _, ok := historyFolderShown(h, "Folder chain/deep/down, 2 files"); !ok {
		t.Fatalf("single-commit folder rows missing after the compare toggle; texts=%q", h.ui.Texts())
	}

	// The choice reached the repository settings, and a fresh app over the
	// same store opens the comparison as a tree too.
	got, ok := h.store.Get(saved.ID)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if !got.Local.Diff.HistoryFileListTree {
		t.Fatal("the compare toggle did not reach the repository settings")
	}

	h2 := openTestAppOnStore(t, h.store.Path())
	h2.openRepo(got)
	h2.drain()
	mustClick(t, h2, "History")
	h2.ui.Frame()
	selectComparePair(t, h2, f.c3, "tree tip", f.c1, "tree base")
	if !h2.app.historyView.treeMode {
		t.Fatal("the fresh app did not open the comparison's files as a tree")
	}
	if _, ok := historyFolderShown(h2, "Folder chain/deep/down, 2 files"); !ok {
		t.Fatalf("compare folder rows missing in the reopened app; texts=%q", h2.ui.Texts())
	}
	if _, ok := h2.ui.AccessByRole(ui.RoleButton, "Show as List"); !ok {
		t.Fatalf("the reopened compare toggle does not read Show as List; texts=%q", h2.ui.Texts())
	}
}

func TestHistoryCompareTreeFollowsSingleCommitChoice(t *testing.T) {
	// Toggling the view on the single commit's list decides the comparison's
	// too: entering the comparison with the tree on shows folder rows, and
	// toggling back to the list in the comparison restores the flat rows.
	repo, f := newCompareTreeRepo(t, "cmptree-follow")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, f.c3, "tree tip")
	h.drain()

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if !h.app.historyView.treeMode {
		t.Fatal("setup: the single-commit toggle did not switch the view")
	}

	cmdClickCommitRow(t, h, f.c1, "tree base")
	h.ui.Frame()
	h.drain()
	if h.app.historyView.mode != historyCompare {
		t.Fatalf("mode = %d, want compare", h.app.historyView.mode)
	}
	if _, ok := historyFolderShown(h, "Folder chain/deep/down, 2 files"); !ok {
		t.Fatalf("the comparison did not follow the tree choice; texts=%q", h.ui.Texts())
	}
	if !historyFileRowShown(h, "chain/deep/down/alpha.txt") || !h.ui.HasText("alpha.txt") {
		t.Fatalf("the comparison tree shows no rows; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Show as List")
	h.ui.Frame()
	if h.app.historyView.treeMode {
		t.Fatal("clicking Show as List in the comparison did not switch back")
	}
	for _, path := range []string{"chain/deep/down/alpha.txt", "seedonly/seed.txt"} {
		if !historyFileRowShown(h, path) {
			t.Fatalf("flat compare row %q missing after switching back; texts=%q", path, h.ui.Texts())
		}
	}
	if _, ok := historyFolderShown(h, "Folder chain/deep/down, 2 files"); ok {
		t.Fatal("a folder row survived switching the comparison back to the list")
	}
}

func TestHistoryCompareTreeSaveFailureStillToggles(t *testing.T) {
	// When the repository settings cannot be written the comparison's view
	// still switches for this opening, and the failure surfaces as the
	// settings save toast.
	repo, f := newCompareTreeRepo(t, "cmptree-fail")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c3, "tree tip", f.c1, "tree base")
	if err := os.Remove(h.store.Path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.store.Path()+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(h.store.Path() + ".tmp") })

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if !h.app.historyView.treeMode {
		t.Fatal("the comparison's view did not switch although saving failed")
	}
	if !h.ui.HasText("Cannot save settings") {
		t.Fatalf("the save failure did not surface as the settings toast; texts=%q", h.ui.Texts())
	}
	got, ok := h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if got.Local.Diff.HistoryFileListTree {
		t.Fatal("the failed save reached the repository settings")
	}
}

func TestHistoryCompareTreeCollapseClickAndDiff(t *testing.T) {
	// The tree of the comparison behaves as the single commit's does: the
	// first file is selected with its range diff, a folder row toggles its
	// collapse by click and by the arrow keys, clicking a file row loads its
	// range diff, and the row's context menu carries only the comparison's
	// external diff entry.
	repo, f := newCompareTreeRepo(t, "cmptree-rows")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c3, "tree tip", f.c1, "tree base")
	hv := &h.app.historyView
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	// The first file of the comparison is selected, its range diff loaded.
	if hv.compare.fileSel != 0 {
		t.Fatalf("compare fileSel = %d, want 0 (first file auto-selected)", hv.compare.fileSel)
	}
	first := hv.compare.files[0]
	if first.Path != "chain/deep/down/alpha.txt" {
		t.Fatalf("first compare file = %q, want chain/deep/down/alpha.txt", first.Path)
	}
	if hv.diff.req.Kind != diffview.KindRangeFile {
		t.Fatalf("diff kind = %v, want diffview.KindRangeFile", hv.diff.req.Kind)
	}
	if hv.diff.req.Base != f.c1 || hv.diff.req.Commit.Hash != f.c3 {
		t.Fatalf("diff sides = %s…%s, want base c1 target c3", short7(hv.diff.req.Base), short7(hv.diff.req.Commit.Hash))
	}
	assertDiffMatchesRange(t, h, repo, f.c1, f.c3, first.Path)
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel(first.Path)); !ok || !row.Selected {
		t.Fatalf("first compare tree row access = %+v (found=%v), want Selected=true", row, ok)
	}

	chain := "Folder chain/deep/down, 2 files"
	expanded := func(label string, want bool) {
		t.Helper()
		info, ok := historyFolderShown(h, label)
		if !ok {
			t.Fatalf("folder row %q missing; texts=%q", label, h.ui.Texts())
		}
		if info.Expanded != want {
			t.Fatalf("folder row %q Expanded = %v, want %v", label, info.Expanded, want)
		}
	}

	// Clicking the chain folder collapses it, hiding the selected file; the
	// selection rests on the folder row and the diff keeps showing.
	expanded(chain, true)
	mustClick(t, h, chain)
	h.ui.Frame()
	h.ui.Frame()
	expanded(chain, false)
	if historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatal("the chain file survived collapsing its folder by click")
	}
	if got := hv.diff.req.File.Path; got != "chain/deep/down/alpha.txt" {
		t.Fatalf("the collapse cleared the diff: path = %q", got)
	}
	if hv.compare.tree.treeFocus != "chain/deep/down" {
		t.Fatalf("compare treeFocus = %q, want chain/deep/down", hv.compare.tree.treeFocus)
	}
	row, ok := h.ui.AccessByRole(ui.RoleListItem, "chain/deep/down, 2 files")
	if !ok || !row.Selected {
		t.Fatalf("folder row access = %+v (found=%v), want the folder selected", row, ok)
	}

	// Right expands the collapsed folder row again, Left collapses it once
	// more; both are no-ops repeated.
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	expanded(chain, true)
	if !historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatal("Right did not expand the collapsed folder row")
	}
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	expanded(chain, true)
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	expanded(chain, false)
	if historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatal("Left did not collapse the open folder row")
	}
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	expanded(chain, false)

	// Expanding again and clicking the other chain file loads its range diff.
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	mustClick(t, h, fileRowLabel("chain/deep/down/gamma.txt"))
	h.drain()
	if got := hv.diff.req.File.Path; got != "chain/deep/down/gamma.txt" {
		t.Fatalf("diff path = %q after clicking gamma, want chain/deep/down/gamma.txt", got)
	}
	if hv.diff.req.Kind != diffview.KindRangeFile || hv.diff.req.Base != f.c1 || hv.diff.req.Commit.Hash != f.c3 {
		t.Fatalf("gamma diff request = %+v, want the range diff of c1…c3", hv.diff.req)
	}
	assertDiffMatchesRange(t, h, repo, f.c1, f.c3, "chain/deep/down/gamma.txt")

	// The file row's context menu carries only the external diff entry: the
	// File History and Blame entries belong to one commit, not to a range.
	if err := h.ui.RightClick(fileRowLabel("chain/deep/down/gamma.txt")); err != nil {
		t.Fatalf("right-click compare tree file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	if !slices.Contains(menu, "Open in External Diff Tool") {
		t.Fatalf("compare tree row menu %q missing the external diff entry", menu)
	}
	for _, item := range []string{"File History…", "Blame…"} {
		if slices.Contains(menu, item) {
			t.Fatalf("compare tree row menu %q wrongly carries %q", menu, item)
		}
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// A folder row carries no menu: right-clicking it opens nothing.
	if err := h.ui.RightClick(chain); err != nil {
		t.Fatalf("right-click compare folder row: %v", err)
	}
	h.ui.Frame()
	if menu := h.ui.Menu(); len(menu) != 0 {
		t.Fatalf("compare folder row opened a menu %q, want none", menu)
	}
}

func TestHistoryCompareTreeToggleKeepsSelectionAndKeys(t *testing.T) {
	// Switching the view keeps the chosen file chosen with its diff loaded,
	// and in the tree Up and Down move across folder and file rows: landing
	// on a file row loads its range diff, landing on a folder row moves only
	// the focus.
	repo, f := newCompareTreeRepo(t, "cmptree-keys")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c3, "tree tip", f.c1, "tree base")
	hv := &h.app.historyView

	mustClick(t, h, fileRowLabel("seedonly/seed.txt"))
	h.drain()
	if got := hv.diff.req.File.Path; got != "seedonly/seed.txt" {
		t.Fatalf("setup: diff path = %q, want seedonly/seed.txt", got)
	}
	flatSel := hv.compare.fileSel
	prevDiffState := hv.diff.state

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	h.ui.Frame()
	if hv.compare.fileSel != flatSel {
		t.Fatalf("fileSel = %d after switching to the tree, want %d", hv.compare.fileSel, flatSel)
	}
	if hv.diff.loading || hv.diff.state != prevDiffState {
		t.Fatalf("switching to the tree reloaded the diff: loading=%v sameState=%v", hv.diff.loading, hv.diff.state == prevDiffState)
	}
	if got := hv.diff.req.File.Path; got != "seedonly/seed.txt" {
		t.Fatalf("diff path = %q after switching to the tree, want seedonly/seed.txt", got)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) == 0 {
		t.Fatal("the diff panel lost its content switching to the tree")
	}
	row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("seedonly/seed.txt"))
	if !ok || !row.Selected {
		t.Fatalf("tree row access = %+v (found=%v), want the same file selected", row, ok)
	}

	// Up from the alpha file row lands on the chain folder above it: only
	// the focus moves, the diff of alpha keeps showing. Down returns to
	// alpha, and Down again lands on gamma, the next file row, loading its
	// range diff.
	mustClick(t, h, fileRowLabel("chain/deep/down/alpha.txt"))
	h.drain()
	h.ui.Key(0, ui.KeyUp)
	h.ui.Frame()
	if hv.compare.tree.treeFocus != "chain/deep/down" {
		t.Fatalf("treeFocus = %q after Up, want chain/deep/down", hv.compare.tree.treeFocus)
	}
	if got := hv.diff.req.File.Path; got != "chain/deep/down/alpha.txt" {
		t.Fatalf("landing on the folder row reloaded the diff: path = %q", got)
	}
	h.ui.Key(0, ui.KeyDown)
	h.drain()
	if hv.compare.tree.treeFocus != "" {
		t.Fatalf("treeFocus = %q after Down back to the file, want empty", hv.compare.tree.treeFocus)
	}
	h.ui.Key(0, ui.KeyDown)
	h.drain()
	if got := hv.diff.req.File.Path; got != "chain/deep/down/gamma.txt" {
		t.Fatalf("diff path = %q after the second Down, want chain/deep/down/gamma.txt", got)
	}
	if hv.diff.req.Kind != diffview.KindRangeFile || hv.diff.req.Base != f.c1 || hv.diff.req.Commit.Hash != f.c3 {
		t.Fatalf("gamma diff request = %+v, want the range diff of c1…c3", hv.diff.req)
	}
	assertDiffMatchesRange(t, h, repo, f.c1, f.c3, "chain/deep/down/gamma.txt")

	// Switching back to the list selects the same file there without reloading.
	gammaDiffState := hv.diff.state
	mustClick(t, h, "Show as List")
	h.ui.Frame()
	h.ui.Frame()
	if hv.diff.loading || hv.diff.state != gammaDiffState {
		t.Fatalf("switching back to the list reloaded the diff: loading=%v sameState=%v", hv.diff.loading, hv.diff.state == gammaDiffState)
	}
	row, ok = h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("chain/deep/down/gamma.txt"))
	if !ok || !row.Selected {
		t.Fatalf("flat row access = %+v (found=%v), want the same file selected", row, ok)
	}
	if got := hv.diff.req.File.Path; got != "chain/deep/down/gamma.txt" {
		t.Fatalf("diff path = %q after switching back, want chain/deep/down/gamma.txt", got)
	}
}

func TestHistoryCompareTreeSwapRebuildsAndDropsFocus(t *testing.T) {
	// Swapping the comparison direction is a new file list for the tree: the
	// rows rebuild from the inverted comparison, the folder focus of the
	// direction before the swap is gone, and the first file of the inverted
	// list is selected with its inverted range diff.
	repo, f := newCompareTreeRepo(t, "cmptree-swap")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c3, "tree tip", f.c1, "tree base")
	hv := &h.app.historyView
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	mustClick(t, h, "Folder chain/deep/down, 2 files")
	h.ui.Frame()
	if hv.compare.tree.treeFocus != "chain/deep/down" {
		t.Fatalf("setup: treeFocus = %q, want chain/deep/down", hv.compare.tree.treeFocus)
	}

	if err := h.ui.Click("Swap Comparison Direction"); err != nil {
		t.Fatalf("click Swap Comparison Direction: %v", err)
	}
	h.ui.Frame()
	h.drain()

	if hv.compare.base.Hash != f.c3 || hv.compare.target.Hash != f.c1 {
		t.Fatalf("after swap direction = %s…%s, want base c3 target c1",
			short7(hv.compare.base.Hash), short7(hv.compare.target.Hash))
	}
	if hv.compare.tree.treeFocus != "" {
		t.Fatalf("treeFocus = %q after the swap, want empty: the focus of the direction before must not carry over", hv.compare.tree.treeFocus)
	}
	if hv.compare.fileSel != 0 {
		t.Fatalf("fileSel = %d after the swap, want 0 (first file of the inverted list)", hv.compare.fileSel)
	}

	// The tree rows are the inverted comparison's: seedonly/seed.txt is
	// deleted now, and the folder rows read as before because the paths are
	// unchanged.
	statusOf := func(path string) byte {
		for _, fl := range hv.compare.files {
			if fl.Path == path {
				return fl.Status
			}
		}
		return 0
	}
	if got := statusOf("seedonly/seed.txt"); got != 'D' {
		t.Fatalf("seedonly/seed.txt status after swap = %q, want 'D'", got)
	}
	if _, ok := historyFolderShown(h, "Folder chain/deep/down, 2 files"); !ok {
		t.Fatalf("folder rows missing after the swap; texts=%q", h.ui.Texts())
	}
	if hv.diff.req.Kind != diffview.KindRangeFile || hv.diff.req.Base != f.c3 || hv.diff.req.Commit.Hash != f.c1 {
		t.Fatalf("diff request after swap = %+v, want the inverted range diff of c3…c1", hv.diff.req)
	}
	assertDiffMatchesRange(t, h, repo, f.c3, f.c1, hv.compare.files[0].Path)
}

func TestHistoryCompareTreeStaleReadDiscarded(t *testing.T) {
	// Changing the compared commits while the comparison's file list is
	// still being read discards the read: the stale result never enters the
	// tree of the comparison that replaced it.
	repo, f := newCompareTreeRepo(t, "cmptree-race")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, f.c3, "tree tip")
	h.drain()
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	h.queue.PauseWorkers()
	cmdClickCommitRow(t, h, f.c1, "tree base")
	h.ui.Frame()
	staleCompare := h.queue.WaitWorker(t) // the file list of c1…c3
	h.queue.ResumeWorkers()

	// Move the pair to c2…c3 before the first comparison read finishes, then
	// release the stale read so it finishes among the live ones.
	clickCommitRow(t, h, f.c2, "tree middle")
	h.ui.Frame()
	cmdClickCommitRow(t, h, f.c3, "tree tip")
	h.ui.Frame()
	h.queue.ReleaseWorker(staleCompare)
	h.drain()
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historyCompare {
		t.Fatalf("mode = %d, want compare", hv.mode)
	}
	if hv.compare.base.Hash != f.c2 || hv.compare.target.Hash != f.c3 {
		t.Fatalf("direction = %s…%s, want base c2 target c3",
			short7(hv.compare.base.Hash), short7(hv.compare.target.Hash))
	}
	for _, fl := range hv.compare.files {
		if fl.Path == "seedonly/seed.txt" {
			t.Fatalf("stale compare file seedonly/seed.txt surfaced in the c2…c3 comparison: %+v", hv.compare.files)
		}
	}
	if _, ok := historyFolderShown(h, "Folder seedonly, 1 file"); ok {
		t.Fatal("the stale comparison's folder row shows in the tree")
	}
	if historyFileRowShown(h, "seedonly/seed.txt") {
		t.Fatal("the stale comparison's file row shows in the tree")
	}
	// The live comparison's rows are all there.
	if _, ok := historyFolderShown(h, "Folder chain/deep/down, 2 files"); !ok {
		t.Fatalf("the live comparison's folder rows are missing; texts=%q", h.ui.Texts())
	}
	if !historyFileRowShown(h, "chain/deep/down/gamma.txt") {
		t.Fatalf("the live comparison's file rows are missing; texts=%q", h.ui.Texts())
	}
}

func TestHistoryCompareTreeLocalClickDiffAndRefresh(t *testing.T) {
	// The working-tree comparison in tree mode loads the worktree diff of
	// the file clicked, and a working-tree change after a snapshot reload
	// rebuilds the tree: the new untracked folder appears, the selection
	// stays on its file and the refreshed diff shows the new content.
	repo, f := newCompareTreeRepo(t, "cmptree-local")
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha worktree\n")
	repo.WriteFile("pack/new.txt", "new pack\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	enterCompareLocal(t, h, f.c3, "tree tip")
	h.drain()
	hv := &h.app.historyView
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	if _, ok := historyFolderShown(h, "Folder chain/deep/down, 1 file"); !ok {
		t.Fatalf("compare-local folder row missing; texts=%q", h.ui.Texts())
	}
	if _, ok := historyFolderShown(h, "Folder pack, 1 file"); !ok {
		t.Fatalf("compare-local pack folder row missing; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, fileRowLabel("chain/deep/down/alpha.txt"))
	h.drain()
	if hv.diff.req.Kind != diffview.KindWorktreeFile || hv.diff.req.File.Path != "chain/deep/down/alpha.txt" {
		t.Fatalf("diff request = %+v, want the worktree diff of chain/deep/down/alpha.txt", hv.diff.req)
	}
	assertDiffMatchesWorktree(t, h, repo, f.c3, "chain/deep/down/alpha.txt")

	// The rows carry no context menu: the entries of the other file lists
	// have no meaning for a comparison against uncommitted content.
	if err := h.ui.RightClick(fileRowLabel("chain/deep/down/alpha.txt")); err != nil {
		t.Fatalf("right-click compare-local tree row: %v", err)
	}
	h.ui.Frame()
	if menu := h.ui.Menu(); len(menu) != 0 {
		t.Fatalf("compare-local tree row opened a menu %q, want none", menu)
	}

	// A worktree edit plus a new untracked folder, then the reload the
	// automatic refresh would run: the tree rebuilds with the new folder
	// while the selection and the refreshed diff stay on alpha.
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha worktree\nalpha again\n")
	repo.WriteFile("freshdir/fresh.txt", "fresh\n")
	h.app.session.Reload()
	h.drain()
	h.drain()

	if hv.mode != historyCompareLocal {
		t.Fatalf("mode = %d after reload, want compare-local", hv.mode)
	}
	if _, ok := historyFolderShown(h, "Folder freshdir, 1 file"); !ok {
		t.Fatalf("the new untracked folder is missing after the refresh; texts=%q", h.ui.Texts())
	}
	if !historyFileRowShown(h, "freshdir/fresh.txt") {
		t.Fatalf("the new untracked file row is missing after the refresh; texts=%q", h.ui.Texts())
	}
	if kept := hv.compareLocal.files[hv.compareLocal.fileSel].Path; kept != "chain/deep/down/alpha.txt" {
		t.Fatalf("selection after reload = %q, want chain/deep/down/alpha.txt still selected", kept)
	}
	if got := hv.diff.req.File.Path; got != "chain/deep/down/alpha.txt" {
		t.Fatalf("diff file after reload = %q, want chain/deep/down/alpha.txt", got)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "alpha again") {
		t.Fatalf("diff after reload insertions = %q, want the freshly written line", ins)
	}
}

func TestHistoryCompareTreeRenameShowsNewPath(t *testing.T) {
	// A file renamed between the compared commits is filed under the path it
	// has in the target, displaying its bare new name with the original path
	// after the arrow; nothing files it under the folder it left.
	repo := newGitRepo(t, "cmptree-rename")
	c1 := repo.CommitFile("olddir/oldname.txt", "renamed\n", "file to rename")
	if err := os.MkdirAll(filepath.Join(repo.Path(), "newdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo.Git("mv", "olddir/oldname.txt", "newdir/newname.txt")
	repo.Git("commit", "-m", "rename into folder")
	c2 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, c2, "rename into folder", c1, "file to rename")
	hv := &h.app.historyView
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	if len(hv.compare.files) != 1 || hv.compare.files[0].Path != "newdir/newname.txt" {
		t.Fatalf("compare files = %+v, want exactly the rename", hv.compare.files)
	}
	if _, ok := historyFolderShown(h, "Folder newdir, 1 file"); !ok {
		t.Fatalf("newdir folder row missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("newname.txt ← olddir/oldname.txt") {
		t.Fatalf("rename row missing the original path; texts=%q", h.ui.Texts())
	}
	if _, ok := historyFolderShown(h, "Folder olddir, 1 file"); ok {
		t.Fatal("the rename left a row in the folder it came from")
	}
	if !historyFileRowShown(h, "newdir/newname.txt") {
		t.Fatalf("the rename file row is missing under its new path; texts=%q", h.ui.Texts())
	}
}

func TestHistoryCompareTreeLoopbackSSH(t *testing.T) {
	// Loopback SSH: comparing two commits of a repository reached through
	// sshd groups the changed files in folders in tree mode, and clicking a
	// file row loads its range diff over the same connection.
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "tree/inner/alpha.txt", []byte("ssh alpha\n"))
	srv.RunGit(t, repo.Path, "add", "--", "tree/inner/alpha.txt")
	srv.RunGit(t, repo.Path, "-c", "user.name=Branchline Test", "-c", "user.email=test@branchline.local", "commit", "-m", "ssh alpha")
	srv.WriteFile(t, repo.Path, "tree/inner/alpha.txt", []byte("ssh alpha\nssh alpha two\n"))
	srv.WriteFile(t, repo.Path, "tree/inner/beta.txt", []byte("ssh beta\n"))
	srv.RunGit(t, repo.Path, "add", "--", "tree/inner/alpha.txt", "tree/inner/beta.txt")
	srv.RunGit(t, repo.Path, "-c", "user.name=Branchline Test", "-c", "user.email=test@branchline.local", "commit", "-m", "ssh tree files")
	tip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	mid := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD~1"))

	h := newTestApp(t, repo)
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click(repo.Name); err != nil {
		t.Fatalf("select SSH repo: %v", err)
	}
	h.ui.Frame()
	h.drain()

	mustClick(t, h, "History")
	h.ui.Frame()
	selectComparePair(t, h, tip, "ssh tree files", mid, "ssh alpha")

	hv := &h.app.historyView
	if hv.mode != historyCompare {
		t.Fatalf("SSH mode = %d, want compare", hv.mode)
	}
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	if _, ok := historyFolderShown(h, "Folder tree/inner, 2 files"); !ok {
		t.Fatalf("SSH compare folder row missing; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, fileRowLabel("tree/inner/alpha.txt"))
	h.drain()
	if hv.diff.req.Kind != diffview.KindRangeFile || hv.diff.req.File.Path != "tree/inner/alpha.txt" {
		t.Fatalf("SSH diff request = %+v, want the range diff of tree/inner/alpha.txt", hv.diff.req)
	}
	if hv.diff.err != nil {
		t.Fatalf("SSH diff error: %v", hv.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !containsString(ins, "ssh alpha two") {
		t.Fatalf("SSH tree diff insertions = %q, want ssh alpha two", ins)
	}
}

func TestHistoryCompareTreeLocalRefreshFocus(t *testing.T) {
	// A working-tree refresh keeps folder focus while both the focused folder
	// and the selected file survive, drops it without ghost focus when the
	// focused folder disappears, and drops it when the selected file disappears
	// or the list empties.
	repo, f := newCompareTreeRepo(t, "cmptree-local-focus")
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha worktree\n")
	repo.WriteFile("pack/new.txt", "new pack\n")
	repo.WriteFile("root.txt", "root worktree\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	enterCompareLocal(t, h, f.c3, "tree tip")
	h.drain()
	hv := &h.app.historyView
	mustClick(t, h, "Show as Tree")
	h.ui.Frame()

	// Folders sort before the root file in the compare-local tree.
	var order []string
	for _, r := range hv.compareLocal.tree.treeRows.Rows {
		if r.Folder {
			order = append(order, "folder:"+r.FullPath)
		} else {
			order = append(order, "file:"+r.File.Path)
		}
	}
	wantOrder := []string{
		"folder:chain/deep/down",
		"file:chain/deep/down/alpha.txt",
		"folder:pack",
		"file:pack/new.txt",
		"file:root.txt",
	}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("compare-local tree row order = %q, want %q", order, wantOrder)
	}

	// Focus the pack folder while alpha.txt stays the selected file.
	mustClick(t, h, fileRowLabel("chain/deep/down/alpha.txt"))
	h.drain()
	mustClick(t, h, "Folder pack, 1 file")
	h.ui.Frame()
	h.ui.Frame()
	if hv.compareLocal.tree.treeFocus != "pack" {
		t.Fatalf("setup: compareLocal treeFocus = %q, want pack", hv.compareLocal.tree.treeFocus)
	}

	// Refreshing after unrelated edits keeps the focus on pack while alpha's
	// diff updates in place.
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha worktree\nalpha refreshed\n")
	repo.WriteFile("freshdir/fresh.txt", "fresh\n")
	h.app.session.Reload()
	h.drain()
	h.drain()
	if hv.compareLocal.tree.treeFocus != "pack" {
		t.Fatalf("treeFocus = %q after surviving refresh, want pack", hv.compareLocal.tree.treeFocus)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, "pack, 1 file"); !ok || !row.Selected {
		t.Fatalf("pack row access after surviving refresh = %+v (found=%v), want Selected=true", row, ok)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "alpha refreshed") {
		t.Fatalf("diff insertions after refresh = %q, want alpha refreshed", ins)
	}

	// Removing pack/new.txt drops the vanished folder focus immediately so
	// recreating a file under pack later does not resurrect stale focus.
	if err := os.Remove(filepath.Join(repo.Path(), "pack/new.txt")); err != nil {
		t.Fatal(err)
	}
	h.app.session.Reload()
	h.drain()
	h.drain()
	if hv.compareLocal.tree.treeFocus != "" {
		t.Fatalf("treeFocus = %q after focused folder vanished, want empty", hv.compareLocal.tree.treeFocus)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("chain/deep/down/alpha.txt")); !ok || !row.Selected {
		t.Fatalf("alpha row access after focused folder vanished = %+v (found=%v), want Selected=true", row, ok)
	}

	repo.WriteFile("pack/again.txt", "pack again\n")
	h.app.session.Reload()
	h.drain()
	h.drain()
	if _, ok := historyFolderShown(h, "Folder pack, 1 file"); !ok {
		t.Fatalf("pack folder did not reappear after creating pack/again.txt; texts=%q", h.ui.Texts())
	}
	if hv.compareLocal.tree.treeFocus != "" {
		t.Fatalf("stale treeFocus = %q resurrected when pack reappeared, want empty", hv.compareLocal.tree.treeFocus)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("chain/deep/down/alpha.txt")); !ok || !row.Selected {
		t.Fatalf("alpha row lost selection when pack reappeared = %+v (found=%v), want Selected=true", row, ok)
	}

	// When the selected file disappears across a refresh, folder focus drops
	// alongside the list reset and selection follows the new first file.
	mustClick(t, h, "Folder pack, 1 file")
	h.ui.Frame()
	if hv.compareLocal.tree.treeFocus != "pack" {
		t.Fatalf("setup: treeFocus = %q, want pack", hv.compareLocal.tree.treeFocus)
	}
	repo.Git("checkout", "--", "chain/deep/down/alpha.txt")
	h.app.session.Reload()
	h.drain()
	h.drain()
	if hv.compareLocal.tree.treeFocus != "" {
		t.Fatalf("treeFocus = %q after selected file vanished, want empty", hv.compareLocal.tree.treeFocus)
	}
	if got := hv.compareLocal.files[hv.compareLocal.fileSel].Path; got != "root.txt" {
		t.Fatalf("selected file after alpha reverted = %q, want root.txt", got)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("root.txt")); !ok || !row.Selected {
		t.Fatalf("root.txt row access after alpha reverted = %+v (found=%v), want Selected=true", row, ok)
	}

	// Emptying the working-tree comparison clears folder focus before changes
	// return later.
	mustClick(t, h, "Folder freshdir, 1 file")
	h.ui.Frame()
	if hv.compareLocal.tree.treeFocus != "freshdir" {
		t.Fatalf("setup: treeFocus = %q, want freshdir", hv.compareLocal.tree.treeFocus)
	}
	repo.Git("checkout", "--", "root.txt")
	for _, p := range []string{"pack/again.txt", "freshdir/fresh.txt"} {
		if err := os.Remove(filepath.Join(repo.Path(), p)); err != nil {
			t.Fatal(err)
		}
	}
	h.app.session.Reload()
	h.drain()
	h.drain()
	if len(hv.compareLocal.files) != 0 {
		t.Fatalf("expected clean working tree, got files=%+v", hv.compareLocal.files)
	}
	if hv.compareLocal.tree.treeFocus != "" {
		t.Fatalf("treeFocus = %q after list emptied, want empty", hv.compareLocal.tree.treeFocus)
	}
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha back\n")
	repo.WriteFile("freshdir/back.txt", "fresh back\n")
	h.app.session.Reload()
	h.drain()
	h.drain()
	if hv.compareLocal.tree.treeFocus != "" {
		t.Fatalf("treeFocus = %q after changes returned, want empty", hv.compareLocal.tree.treeFocus)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("chain/deep/down/alpha.txt")); !ok || !row.Selected {
		t.Fatalf("alpha row access after changes returned = %+v (found=%v), want Selected=true", row, ok)
	}
}

func TestHistoryCompareTreeExitAndDoubleSwapDropFocus(t *testing.T) {
	// Returning from either comparison mode to the same single commit drops
	// any earlier single-commit folder focus, and swapping twice before the
	// first swap finishes still drops the comparison's folder focus.
	repo, f := newCompareTreeRepo(t, "cmptree-exit-focus")
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha dirty\n")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, f.c3, "tree tip")
	h.drain()
	hv := &h.app.historyView

	mustClick(t, h, "Show as Tree")
	h.ui.Frame()
	// Focus the expanded chain folder on c3 via Up from the first file.
	mustClick(t, h, fileRowLabel("chain/deep/down/alpha.txt"))
	h.drain()
	h.ui.Key(0, ui.KeyUp)
	h.ui.Frame()
	if hv.treeFocus != "chain/deep/down" {
		t.Fatalf("setup: single-commit treeFocus = %q, want chain/deep/down", hv.treeFocus)
	}

	// Entering two-commit comparison and returning to c3 drops the old focus.
	cmdClickCommitRow(t, h, f.c1, "tree base")
	h.ui.Frame()
	h.drain()
	clickCommitRow(t, h, f.c3, "tree tip")
	h.ui.Frame()
	h.drain()
	if hv.mode != historySingleCommit {
		t.Fatalf("mode = %d after returning to c3, want single commit", hv.mode)
	}
	if hv.treeFocus != "" {
		t.Fatalf("single-commit treeFocus = %q after returning from compare, want empty", hv.treeFocus)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("chain/deep/down/alpha.txt")); !ok || !row.Selected {
		t.Fatalf("single-commit first file after returning from compare = %+v (found=%v), want Selected=true", row, ok)
	}

	// Entering Compare to Local Changes and clicking Show Commit drops focus too.
	mustClick(t, h, fileRowLabel("chain/deep/down/alpha.txt"))
	h.drain()
	h.ui.Key(0, ui.KeyUp)
	h.ui.Frame()
	if hv.treeFocus != "chain/deep/down" {
		t.Fatalf("setup: single-commit treeFocus = %q before compare-local, want chain/deep/down", hv.treeFocus)
	}
	enterCompareLocal(t, h, f.c3, "tree tip")
	h.drain()
	mustClick(t, h, "Show Commit")
	h.ui.Frame()
	h.drain()
	if hv.mode != historySingleCommit {
		t.Fatalf("mode = %d after Show Commit, want single commit", hv.mode)
	}
	if hv.treeFocus != "" {
		t.Fatalf("single-commit treeFocus = %q after Show Commit, want empty", hv.treeFocus)
	}

	// Double-swapping while the first swap's read is still in flight drops the
	// comparison's folder focus even though the direction returns to c1…c3.
	cmdClickCommitRow(t, h, f.c1, "tree base")
	h.ui.Frame()
	h.drain()
	mustClick(t, h, fileRowLabel("chain/deep/down/alpha.txt"))
	h.drain()
	h.ui.Key(0, ui.KeyUp)
	h.ui.Frame()
	if hv.compare.tree.treeFocus != "chain/deep/down" {
		t.Fatalf("setup: compare treeFocus = %q before double swap, want chain/deep/down", hv.compare.tree.treeFocus)
	}
	h.queue.PauseWorkers()
	mustClick(t, h, "Swap Comparison Direction")
	h.ui.Frame()
	firstSwap := h.queue.WaitWorker(t)
	mustClick(t, h, "Swap Comparison Direction")
	h.ui.Frame()
	secondSwap := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(firstSwap)
	h.queue.ReleaseWorker(secondSwap)
	h.drain()
	h.drain()
	if hv.compare.base.Hash != f.c1 || hv.compare.target.Hash != f.c3 {
		t.Fatalf("after double swap direction = %s…%s, want c1…c3", short7(hv.compare.base.Hash), short7(hv.compare.target.Hash))
	}
	if hv.compare.tree.treeFocus != "" {
		t.Fatalf("compare treeFocus = %q after double swap, want empty", hv.compare.tree.treeFocus)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("chain/deep/down/alpha.txt")); !ok || !row.Selected {
		t.Fatalf("first file row after double swap = %+v (found=%v), want Selected=true", row, ok)
	}
}
