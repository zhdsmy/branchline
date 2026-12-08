package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// historyUntrackedStashFixture builds a repository whose one stash holds a
// tracked modification and an untracked file, with two commits after it so
// the stash row sits in the middle of the History list. It returns the base
// commit's hash.
func historyUntrackedStashFixture(t *testing.T, name string) (*gitRepoFixture, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	base := repo.CommitFile("a.txt", "one\n", "base work")
	repo.WriteFile("a.txt", "one\nstashed change\n")
	repo.WriteFile("new.txt", "brand new file\nsecond untracked line\n")
	pushStashCLI(t, repo, "saved work")
	repo.CommitFile("b.txt", "two\n", "later one")
	repo.CommitFile("c.txt", "three\n", "later two")
	return repo, base
}

// right-clicking the stash row of the History list opens exactly the menu
// the sidebar's stash rows open, item for item, and choosing Pop applies
// the entry and removes it for real.
func TestHistoryStashRowContextMenu(t *testing.T) {
	repo, _ := historyUntrackedStashFixture(t, "hst-menu")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// The sidebar menu is the reference the History row must match exactly.
	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click sidebar stash row: %v", err)
	}
	sidebarMenu := h.ui.Menu()
	h.ui.CloseMenu()
	h.ui.Frame()

	rowLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	if err := h.ui.RightClick(rowLabel); err != nil {
		t.Fatalf("right-click history stash row: %v", err)
	}
	historyMenu := h.ui.Menu()
	if strings.Join(historyMenu, "|") != strings.Join(sidebarMenu, "|") {
		t.Fatalf("history row menu = %v, want exactly the sidebar's %v", historyMenu, sidebarMenu)
	}
	for _, commitOnly := range []string{"Checkout", "Reset", "Cherry-pick", "Copy as Patch", "Compare to Local Changes"} {
		for _, item := range historyMenu {
			if strings.HasPrefix(item, commitOnly) {
				t.Fatalf("history stash row menu carries the commit-only item %q: %v", item, historyMenu)
			}
		}
	}

	if err := h.ui.ChooseMenuItem("Pop"); err != nil {
		t.Fatalf("choose Pop: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected pop error: %v", err)
	}
	if n := stashCount(t, repo.Path()); n != 0 {
		t.Fatalf("stash count after pop = %d, want 0: the entry must be gone", n)
	}
	if data, err := readRepoFile(t, repo, "a.txt"); err != nil || !strings.Contains(data, "stashed change") {
		t.Fatalf("a.txt after pop = %q, %v; want the stashed change applied", data, err)
	}
	if data, err := readRepoFile(t, repo, "new.txt"); err != nil || !strings.Contains(data, "brand new file") {
		t.Fatalf("new.txt after pop = %q, %v; want the untracked file restored", data, err)
	}
	if h.ui.HasText(rowLabel) {
		t.Fatalf("stash row still visible after its entry was popped; texts=%q", h.ui.Texts())
	}
}

// readRepoFile reads a file of the fixture's working tree.
func readRepoFile(t *testing.T, repo *gitRepoFixture, relPath string) (string, error) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo.Path(), relPath))
	return string(data), err
}

// Selecting one stash row shows the stash in the detail pane: its message,
// the tracked changes against the commit it was made on, and the untracked
// files after them. The untracked file's diff is its addition in full,
// read from the stash's untracked commit — with the stash commit itself as
// the diff's revision the file would diff to nothing at all.
func TestHistoryStashRowSelectionDetail(t *testing.T) {
	repo, _ := historyUntrackedStashFixture(t, "hst-detail")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	rowLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click history stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historySingleCommit {
		t.Fatalf("detail pane mode = %v, want the single-commit view", hv.mode)
	}
	// The detail header shows the stash commit git describes.
	if !h.ui.HasText("On main: saved work") {
		t.Fatalf("detail header missing the stash message; texts=%q", h.ui.Texts())
	}
	// The file list is the tracked modification first, the untracked file
	// after it.
	var paths []string
	for _, f := range hv.files {
		paths = append(paths, string(f.Status)+":"+f.Path)
	}
	want := []string{"M:a.txt", "A:new.txt"}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Fatalf("detail files = %v, want %v (tracked changes, then the untracked files)", paths, want)
	}
	if !h.ui.HasText("File a.txt") || !h.ui.HasText("File new.txt") {
		t.Fatalf("file rows missing; texts=%q", h.ui.Texts())
	}

	// The first file's diff loaded on its own: the modification of a.txt.
	if !slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "stashed change") {
		t.Fatalf("a.txt diff missing its added line; insertions=%q", diffAccessLines(h.ui, ui.RoleInsertion))
	}

	// Choosing the untracked file shows its addition in full — never the
	// empty diff comparing the stash commit against its base would give,
	// because the untracked file is not in the stash commit's tree.
	if err := h.ui.Click("File new.txt"); err != nil {
		t.Fatalf("click untracked file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	del := diffAccessLines(h.ui, ui.RoleDeletion)
	if !slices.Contains(ins, "brand new file") || !slices.Contains(ins, "second untracked line") {
		t.Fatalf("untracked diff insertions = %q, want the file's lines in full", ins)
	}
	if len(del) != 0 {
		t.Fatalf("untracked diff deletions = %q, want none: the file is an addition", del)
	}
	// The stash's untracked commit answers exactly this patch: compare
	// against the oracle of its own tree.
	untrackedHash := strings.TrimSpace(repo.Git("rev-parse", "stash@{0}^3"))
	emptyTree := strings.TrimSpace(repo.Git("hash-object", "-t", "tree", "/dev/null"))
	wantIns := gitDiffContentLines(t, repo, emptyTree, untrackedHash, "new.txt", '+')
	for _, l := range wantIns {
		if !slices.Contains(ins, l) {
			t.Fatalf("untracked diff insertions %q miss oracle line %q of diff empty-tree %s", ins, l, short7(untrackedHash))
		}
	}
	// And the tracked file's diff still answers the comparison against the
	// base commit.
	if err := h.ui.Click("File a.txt"); err != nil {
		t.Fatalf("click tracked file row: %v", err)
	}
	h.drain()
	if !slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "stashed change") {
		t.Fatalf("a.txt diff after switching back misses its added line; insertions=%q", diffAccessLines(h.ui, ui.RoleInsertion))
	}
	if slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "brand new file") {
		t.Fatal("a.txt diff shows the untracked file's lines: the diff still reads the untracked commit")
	}
}

// A stash entry without untracked files lists only its tracked changes.
func TestHistoryStashRowSelectionTrackedOnly(t *testing.T) {
	repo, _ := historyStashFixture(t, "hst-tracked", "saved work")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	rowLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click history stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historySingleCommit {
		t.Fatalf("detail pane mode = %v, want the single-commit view", hv.mode)
	}
	var paths []string
	for _, f := range hv.files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, "|") != "a.txt" {
		t.Fatalf("detail files = %v, want only a.txt", paths)
	}
	if !slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "stashed change") {
		t.Fatalf("a.txt diff missing its added line; insertions=%q", diffAccessLines(h.ui, ui.RoleInsertion))
	}
}

// Cmd-clicking a commit and a stash row multi-selects two rows, but the
// stash never joins the comparison or the multi-commit actions: the pane
// falls back to the single commit, exactly as if the stash row had never
// been added.
func TestHistoryStashMultiSelectDropsStashRows(t *testing.T) {
	repo, base := historyUntrackedStashFixture(t, "hst-multi")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	rowLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	clickCommitRow(t, h, base, "base work")
	h.drain()
	if err := h.ui.ClickWith(ui.Cmd, rowLabel); err != nil {
		t.Fatalf("cmd-click history stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historySingleCommit {
		t.Fatalf("detail pane mode = %v, want the single-commit view: a stash row never starts a comparison", hv.mode)
	}
	if hv.sel != base {
		t.Fatalf("detail commit = %q, want the base commit %q", hv.sel, base)
	}
	if hv.selection.Len() != 1 {
		t.Fatalf("selection size = %d, want 1: the stash key must leave the selection", hv.selection.Len())
	}
	if hv.selection.Has("stash@{0}") {
		t.Fatal("the stash key stayed in the selection")
	}
	if !h.ui.HasText("base work") {
		t.Fatalf("detail header missing the selected commit subject; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("File new.txt") {
		t.Fatalf("detail file list leaked the stash's untracked file; texts=%q", h.ui.Texts())
	}

	// Selecting two commits and Cmd-clicking a stash row keeps only the two
	// commits: multi-commit actions (Squash, Drop, Cherry-pick, Revert) must
	// act on 2 Commits and never include the stash.
	laterOne := strings.TrimSpace(repo.Git("rev-parse", "HEAD~1"))
	if err := h.ui.ClickWith(ui.Cmd, commitRowLabel(laterOne, "later one")); err != nil {
		t.Fatalf("cmd-click later one: %v", err)
	}
	h.drain()
	if err := h.ui.ClickWith(ui.Cmd, rowLabel); err != nil {
		t.Fatalf("cmd-click stash with two commits selected: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if hv.selection.Len() != 2 || hv.selection.Has("stash@{0}") {
		t.Fatalf("selection after adding stash to two commits = len %d (has stash=%v), want 2 commits only", hv.selection.Len(), hv.selection.Has("stash@{0}"))
	}
	if err := h.ui.RightClick(commitRowLabel(laterOne, "later one")); err != nil {
		t.Fatalf("right-click later one: %v", err)
	}
	menu := h.ui.Menu()
	for _, wantItem := range []string{"Squash 2 Commits…", "Drop 2 Commits…", "Cherry-pick 2 Commits…", "Revert 2 Commits…"} {
		if !slices.Contains(menu, wantItem) {
			t.Fatalf("multi-select commit menu %v missing %q (stash may have entered multi-selection)", menu, wantItem)
		}
	}
	h.ui.CloseMenu()
}

// Selecting only a stash row and Cmd-clicking it away again clears the
// pane; selecting it alone never compares, even with another stash.
func TestHistoryStashOnlyMultiSelection(t *testing.T) {
	repo := newGitRepo(t, "hst-only-multi")
	base := repo.CommitFile("a.txt", "one\n", "base work")
	repo.WriteFile("a.txt", "one\nfirst\n")
	pushStashCLI(t, repo, "first work")
	repo.WriteFile("a.txt", "one\nsecond\n")
	pushStashCLI(t, repo, "second work")
	repo.CommitFile("b.txt", "two\n", "later one")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	first := "Stash stash@{0} " + historyStashMessage("second work")
	second := "Stash stash@{1} " + historyStashMessage("first work")
	if err := h.ui.Click(first); err != nil {
		t.Fatalf("click first stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.ui.ClickWith(ui.Cmd, second); err != nil {
		t.Fatalf("cmd-click second stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	hv := &h.app.historyView
	if hv.selection.Len() != 0 {
		t.Fatalf("selection size = %d, want 0: two stash rows must not stay multi-selected", hv.selection.Len())
	}
	if hv.mode != historyNoSelection {
		t.Fatalf("detail pane mode = %v, want no selection: stash rows never compare", hv.mode)
	}
	_ = base
}

// Untracked file rows in a selected stash's detail — in both the flat list
// and the tree — use the stash's third parent (the untracked root commit)
// for Open, Quick Look, Copy as Patch, External Diff, and Reset, while
// tracked file rows keep using the stash commit itself. Resetting an
// untracked file "at commit" restores the stashed content rather than
// deleting it from the working tree.
func TestHistoryStashUntrackedFileResetAndOpen(t *testing.T) {
	repo := newGitRepo(t, "hst-file-ops")
	base := repo.CommitFile("a.txt", "one\n", "base work")
	repo.WriteFile("a.txt", "one\nstashed change\n")
	repo.WriteFile("sub/new.txt", "brand new file\nsecond untracked line\n")
	stashHash := pushStashCLI(t, repo, "saved work")
	untrackedHash := strings.TrimSpace(repo.Git("rev-parse", "stash@{0}^3"))
	// Commit a later version of both paths so the working tree holds
	// distinct content for sub/new.txt: using the stash commit (whose tree
	// omits untracked files) for "Reset File to State at Commit" would
	// delete sub/new.txt instead of restoring the stashed content.
	repo.WriteFile("a.txt", "one\nlater change\n")
	repo.WriteFile("sub/new.txt", "later committed new\n")
	repo.Git("add", "--", "a.txt", "sub/new.txt")
	repo.Git("commit", "-m", "later work")

	h := newTestApp(t)
	recordDir, _ := setupExternalDiffTool(t, h, "")
	capture, snapParent := installOpenFileSeams(t, h)
	openHistoryPage(t, h, repo.StoreRepo())

	rowLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click history stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	wantUntracked := "brand new file\nsecond untracked line\n"
	wantTracked := "one\nstashed change\n"

	// Flat list — untracked file: Open, Space Quick Look, Copy as Patch,
	// External Diff, Reset at commit, Reset before commit.
	chooseFileMenuItem(t, h, fileRowLabel("sub/new.txt"), "Open")
	h.drain()
	assertSnapshotFile(t, capture.openedPaths(), snapParent, "new.txt", wantUntracked, "flat untracked Open")

	if err := h.ui.Click(fileRowLabel("sub/new.txt")); err != nil {
		t.Fatalf("click untracked file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	h.ui.Key(0, ui.KeySpace)
	h.drain()
	assertSnapshotFile(t, capture.previewedPaths(), snapParent, "new.txt", wantUntracked, "flat untracked Space Quick Look")

	chooseFileMenuItem(t, h, fileRowLabel("sub/new.txt"), "Copy as Patch")
	h.drain()
	if got, want := h.ui.Clipboard(), gitShowEmailPaths(t, repo.Path(), untrackedHash, "sub/new.txt"); got != want {
		t.Fatalf("untracked Copy as Patch mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	chooseToolMenuItem(t, h, fileRowLabel("sub/new.txt"))
	assertToolSides(t, recordDir, "", wantUntracked)

	chooseFileMenuItem(t, h, fileRowLabel("sub/new.txt"), "Reset File to State at Commit…")
	h.ui.Frame()
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("flat untracked Reset at failed: %v", err)
	}
	assertFileMatchesRev(t, repo, "sub/new.txt", untrackedHash)

	chooseFileMenuItem(t, h, fileRowLabel("sub/new.txt"), "Reset File to State Before Commit…")
	h.ui.Frame()
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("flat untracked Reset before failed: %v", err)
	}
	assertFileResetGone(t, repo, "sub/new.txt")

	// Restore sub/new.txt to HEAD so tree-mode Reset at proves the same
	// non-deletion and restoration in the folder tree.
	repo.Git("checkout", "HEAD", "--", "sub/new.txt")
	h.app.session.Reload()
	h.drain()

	if err := h.ui.Click("Show as Tree"); err != nil {
		t.Fatalf("switch to tree view: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	if err := h.ui.Click(fileRowLabel("sub/new.txt")); err != nil {
		t.Fatalf("click untracked file row in tree: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	prevPreviews := len(capture.previewedPaths())
	h.ui.Key(0, ui.KeySpace)
	h.drain()
	previews := capture.previewedPaths()
	if len(previews) != prevPreviews+1 {
		t.Fatalf("tree untracked Space Quick Look captured %d paths, want %d; texts=%q", len(previews), prevPreviews+1, h.ui.Texts())
	}
	assertSnapshotFile(t, previews[prevPreviews:], snapParent, "new.txt", wantUntracked, "tree untracked Space Quick Look")

	chooseFileMenuItem(t, h, fileRowLabel("sub/new.txt"), "Reset File to State at Commit…")
	h.ui.Frame()
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("tree untracked Reset at failed: %v", err)
	}
	assertFileMatchesRev(t, repo, "sub/new.txt", untrackedHash)

	// Tracked file row: Open/Space Quick Look, Copy as Patch, External Diff,
	// Reset at commit (stashed state), Reset before commit (base state).
	if err := h.ui.Click("Show as List"); err != nil {
		t.Fatalf("switch back to flat list: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	if err := h.ui.Click(fileRowLabel("a.txt")); err != nil {
		t.Fatalf("click tracked file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	prevPreviews = len(capture.previewedPaths())
	h.ui.Key(0, ui.KeySpace)
	h.drain()
	previews = capture.previewedPaths()
	if len(previews) != prevPreviews+1 {
		t.Fatalf("tracked Space Quick Look captured %d paths, want %d; texts=%q", len(previews), prevPreviews+1, h.ui.Texts())
	}
	assertSnapshotFile(t, previews[prevPreviews:], snapParent, "a.txt", wantTracked, "tracked Space Quick Look")

	chooseFileMenuItem(t, h, fileRowLabel("a.txt"), "Copy as Patch")
	h.drain()
	if got, want := h.ui.Clipboard(), gitShowEmailPaths(t, repo.Path(), stashHash, "a.txt"); got != want {
		t.Fatalf("tracked Copy as Patch mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Clear read-only 0400 snapshot copies written by the first fake-tool run
	// so the second external diff can write fresh record files.
	for _, name := range []string{"record.local", "record.remote", "record.merged", "record.names"} {
		_ = os.Remove(filepath.Join(recordDir, name))
	}
	chooseToolMenuItem(t, h, fileRowLabel("a.txt"))
	assertToolSides(t, recordDir, "one\n", wantTracked)

	chooseFileMenuItem(t, h, fileRowLabel("a.txt"), "Reset File to State at Commit…")
	h.ui.Frame()
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("tracked Reset at failed: %v", err)
	}
	assertFileMatchesRev(t, repo, "a.txt", stashHash)

	chooseFileMenuItem(t, h, fileRowLabel("a.txt"), "Reset File to State Before Commit…")
	h.ui.Frame()
	confirmFileReset(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("tracked Reset before failed: %v", err)
	}
	assertFileMatchesRev(t, repo, "a.txt", base)
}

// Choosing Compare to Local Changes on a commit sitting beneath a stash row
// places the list cursor on that commit's display row — never the stash row
// above it — so the cursor row's accessibility name is the target commit and
// pressing Down moves to the commit directly below it.
func TestHistoryCompareLocalCursorWithStashAbove(t *testing.T) {
	repo := newGitRepo(t, "hst-compare-local-cursor")
	seed := repo.CommitFile("seed.txt", "seed\n", "seed work")
	base := repo.CommitFile("a.txt", "one\n", "base work")
	repo.WriteFile("a.txt", "one\nstashed\n")
	pushStashCLI(t, repo, "saved work")
	later := repo.CommitFile("b.txt", "two\n", "later one")
	repo.WriteFile("a.txt", "one\nlocal edit\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Focus the History list by selecting the top commit first, then start
	// Compare to Local Changes on base work below the stash row.
	// Display rows: 0=later one, 1=stash@{0}, 2=base work (commit idx 1), 3=seed work.
	clickCommitRow(t, h, later, "later one")
	h.drain()
	enterCompareLocal(t, h, base, "base work")

	hv := &h.app.historyView
	if hv.mode != historyCompareLocal {
		t.Fatalf("mode = %v, want historyCompareLocal", hv.mode)
	}
	wantTarget := commitRowLabel(base, "base work")
	focusedRowName := func() string {
		for _, n := range h.ui.AccessAll() {
			if n.Role == ui.RoleListItem && n.Focused {
				return n.Name
			}
		}
		return ""
	}
	if got := focusedRowName(); got != wantTarget {
		t.Fatalf("focused row AX name = %q (listSel=%d), want target commit %q", got, hv.listSel, wantTarget)
	}
	// Pressing Down from the focused History list must move from base work
	// (display row 2) to seed work (display row 3), not from stash@{0} to
	// base work.
	h.ui.Key(0, ui.KeyDown)
	h.drain()
	wantNext := commitRowLabel(seed, "seed work")
	if got := focusedRowName(); got != wantNext {
		t.Fatalf("after Down: focused row AX name = %q (listSel=%d), want next commit %q", got, hv.listSel, wantNext)
	}
	if hv.sel != seed {
		t.Fatalf("after Down: selected commit = %q, want %q", hv.sel, seed)
	}

	// Show in History from Search for base work must also land the cursor on
	// display row 2 (base work), never commit index 1 (stash@{0}).
	openSearchView(t, h)
	submitSearchQuery(t, h, "base work")
	if err := h.ui.Click("Show in History"); err != nil {
		t.Fatalf("click Show in History: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.drain()
	if got := hv.list.Label(hv.listSel); got != wantTarget {
		t.Fatalf("after Show in History: cursor row %d AX label = %q, want %q", hv.listSel, got, wantTarget)
	}
}
