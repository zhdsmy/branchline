package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// mergeCollapseUIRepo builds a real repository with one no-ff merge: a base
// chain on main, a feature branch of two commits forked from it, main
// advancing once more, and the merge of feature at the tip. It returns the
// fixture, the merge commit hash, and the two side commits' hashes.
func mergeCollapseUIRepo(t *testing.T, name string) (*gitRepoFixture, string, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "base work")
	repo.Git("checkout", "-q", "-b", "feature")
	side1 := repo.CommitFile("side1.txt", "one\n", "side one")
	side2 := repo.CommitFile("side2.txt", "two\n", "side two")
	repo.Git("checkout", "-q", "main")
	repo.CommitFile("main1.txt", "main\n", "main one")
	repo.Git("merge", "--no-edit", "feature")
	merge := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return repo, merge, side1, side2
}

// mergeCollapseSubjects are the row subjects of the fixture.
const (
	mergeCollapseMergeSubject = "Merge branch 'feature'"
)

// collapseMergeButtonLabel is the accessibility label of the merge row's
// collapse button in its expanded state.
func collapseMergeButtonLabel(merge string) string {
	return "Collapse Merge " + short7(merge)
}

// expandMergeButtonLabel is the label of the same button once collapsed.
func expandMergeButtonLabel(merge string) string {
	return "Expand Merge " + short7(merge)
}

// openMergeCollapseHistory opens the fixture's History page and verifies
// both side commits show before any collapsing.
func openMergeCollapseHistory(t *testing.T, h *testHarness, repo *gitRepoFixture) {
	t.Helper()
	openHistoryPage(t, h, repo.StoreRepo())
	if !h.ui.HasText("side one") || !h.ui.HasText("side two") {
		t.Fatalf("setup: side rows missing before collapse; texts=%q", h.ui.Texts())
	}
}

// assertSideRowsGone verifies neither side commit shows in the History
// list: their exact subjects are gone from every text.
func assertSideRowsGone(t *testing.T, h *testHarness) {
	t.Helper()
	if hasExactText(h.ui, "side one") || hasExactText(h.ui, "side two") {
		t.Fatalf("side rows still visible; texts=%q", h.ui.Texts())
	}
}

// assertSideRowsShown verifies both side commits show again.
func assertSideRowsShown(t *testing.T, h *testHarness) {
	t.Helper()
	if !hasExactText(h.ui, "side one") || !hasExactText(h.ui, "side two") {
		t.Fatalf("side rows missing; texts=%q", h.ui.Texts())
	}
}

// The merge row's collapse button hides the commits the merge brought in:
// clicking Collapse drops the two side rows, turns the button into Expand
// with the hidden count next to it, and clicking again brings everything
// back. Neither click moves the list's selection or cursor.
func TestHistoryMergeCollapseButtonToggle(t *testing.T) {
	repo, merge, side1, _ := mergeCollapseUIRepo(t, "mgc-button")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	// Choose the merge row so its click leaves a visible selection behind.
	clickCommitRow(t, h, merge, mergeCollapseMergeSubject)
	h.drain()
	hv := &h.app.historyView
	if !hv.selection.Has(merge) || hv.sel != merge {
		t.Fatalf("setup: merge not selected: sel=%q len=%d", hv.sel, hv.selection.Len())
	}
	cursorBefore := hv.listSel
	if hv.selection.Has(side1) {
		t.Fatal("setup: side one unexpectedly selected")
	}

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("click %q: %v\ntexts=%q", collapseMergeButtonLabel(merge), err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	assertSideRowsGone(t, h)
	if !h.ui.HasText("main one") || !h.ui.HasText(mergeCollapseMergeSubject) {
		t.Fatalf("mainline rows missing after collapse; texts=%q", h.ui.Texts())
	}
	if !hasExactText(h.ui, "+2") {
		t.Fatalf("hidden count +2 missing; texts=%q", h.ui.Texts())
	}
	if n := countExactText(h.ui, "+2"); n != 1 {
		t.Fatalf("exact +2 texts = %d, want the one on the merge row", n)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, expandMergeButtonLabel(merge)); !ok {
		t.Fatalf("expand button missing after collapse; texts=%q", h.ui.Texts())
	}
	if hv.listSel != cursorBefore {
		t.Fatalf("cursor moved by the button click: %d -> %d, want %d", cursorBefore, hv.listSel, cursorBefore)
	}
	if hv.selection.Len() != 1 || !hv.selection.Has(merge) || hv.sel != merge {
		t.Fatalf("selection changed by the button click: sel=%q keys=%v", hv.sel, selectionKeys(&hv.selection))
	}

	if err := h.ui.Click(expandMergeButtonLabel(merge)); err != nil {
		t.Fatalf("click %q: %v\ntexts=%q", expandMergeButtonLabel(merge), err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	assertSideRowsShown(t, h)
	if hasExactText(h.ui, "+2") {
		t.Fatalf("hidden count still shown after expand; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, collapseMergeButtonLabel(merge)); !ok {
		t.Fatalf("collapse button missing after expand; texts=%q", h.ui.Texts())
	}
	if hv.listSel != cursorBefore {
		t.Fatalf("cursor moved by the expand click: %d -> %d", cursorBefore, hv.listSel)
	}
	if hv.selection.Len() != 1 || !hv.selection.Has(merge) || hv.sel != merge {
		t.Fatalf("selection changed by the expand click: sel=%q keys=%v", hv.sel, selectionKeys(&hv.selection))
	}
}

// selectionKeys lists the keys of the selection for failure messages.
func selectionKeys(sel *ui.Selection[string]) []string {
	var out []string
	for k := range sel.All() {
		out = append(out, k)
	}
	return out
}

// With the cursor on a merge row and the list focused, Left collapses the
// merge and Right expands it again; on any other row neither key does
// anything.
func TestHistoryMergeCollapseKeyboard(t *testing.T) {
	repo, merge, _, _ := mergeCollapseUIRepo(t, "mgc-keys")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)
	clickCommitRow(t, h, merge, mergeCollapseMergeSubject)
	h.drain()

	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	h.drain()
	assertSideRowsGone(t, h)

	// A second Left on the already collapsed merge is not claimed: nothing
	// changes again, and the merge stays collapsed.
	keysBefore := selectionKeys(&h.app.historyView.selection)
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	assertSideRowsGone(t, h)
	if got := selectionKeys(&h.app.historyView.selection); len(got) != len(keysBefore) {
		t.Fatalf("second Left changed the selection: %v -> %v", keysBefore, got)
	}

	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	h.drain()
	assertSideRowsShown(t, h)

	// A second Right on the expanded merge is not claimed either.
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	assertSideRowsShown(t, h)

	// Collapse once more, then move the cursor onto a mainline row: Left
	// and Right there are not claimed, so the collapsed merge neither
	// expands nor loses its rows.
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	assertSideRowsGone(t, h)
	main1 := strings.TrimSpace(repo.Git("rev-parse", "HEAD^1"))
	clickCommitRow(t, h, main1, "main one")
	h.drain()
	hv := &h.app.historyView
	if !hv.selection.Has(main1) {
		t.Fatalf("setup: main one not selected: keys=%v", selectionKeys(&hv.selection))
	}
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	assertSideRowsGone(t, h)
	if !hv.collapsedMerges[merge] {
		t.Fatal("Left on a non-merge row expanded the collapsed merge")
	}
	if len(hv.collapsedMerges) != 1 {
		t.Fatalf("Left on a non-merge row changed the collapse set: %v", hv.collapsedMerges)
	}
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	assertSideRowsGone(t, h)
	if !hv.collapsedMerges[merge] {
		t.Fatal("Right on a non-merge row expanded the collapsed merge")
	}
	if len(hv.collapsedMerges) != 1 {
		t.Fatalf("Right on a non-merge row changed the collapse set: %v", hv.collapsedMerges)
	}
}

// With First Parent on the history is already the truncated walk, so the
// merge row carries no collapse button at all.
func TestHistoryMergeCollapseNoButtonUnderFirstParent(t *testing.T) {
	repo, merge, _, _ := mergeCollapseUIRepo(t, "mgc-firstparent")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	if err := h.ui.Click("First Parent"); err != nil {
		t.Fatalf("click First Parent: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.app.session.HistoryFirstParent() {
		t.Fatal("setup: first-parent filter did not turn on")
	}
	// The feature branch still exists, so the first-parent walk keeps the
	// side commits through its own tip: what must be gone is the button.
	if _, ok := h.ui.AccessByRole(ui.RoleButton, collapseMergeButtonLabel(merge)); ok {
		t.Fatal("collapse button present under first parent")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, expandMergeButtonLabel(merge)); ok {
		t.Fatal("expand button present under first parent")
	}

	// Turning the filter off restores the full walk and the button.
	if err := h.ui.Click("First Parent"); err != nil {
		t.Fatalf("click First Parent off: %v", err)
	}
	h.drain()
	assertSideRowsShown(t, h)
	if _, ok := h.ui.AccessByRole(ui.RoleButton, collapseMergeButtonLabel(merge)); !ok {
		t.Fatalf("collapse button missing after first parent turned off; texts=%q", h.ui.Texts())
	}
}

// The collapse set survives a snapshot reload and deeper paging — only the
// rows it hides are recomputed — while switching away to another repository
// and back clears it with the rest of the page state.
func TestHistoryMergeCollapseSurvivesReloadAndPaging(t *testing.T) {
	repo, merge, _, _ := mergeCollapseUIRepo(t, "mgc-survive")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("collapse click: %v", err)
	}
	h.ui.Frame()
	h.drain()
	assertSideRowsGone(t, h)

	// A reload, as an outside commit followed by the refresh, keeps the
	// collapse: the set is the page's, not the snapshot's.
	repo.CommitFile("later.txt", "later\n", "later work")
	h.app.session.Reload()
	h.drain()
	assertSideRowsGone(t, h)
	if !h.app.historyView.collapsedMerges[merge] {
		t.Fatal("reload dropped the collapsed merge")
	}
	if !h.ui.HasText("later work") {
		t.Fatalf("reloaded tip missing; texts=%q", h.ui.Texts())
	}

	// Paging deeper into the walk keeps it too: narrow the page so Load
	// More actually appends rows.
	h.app.session.LogLimit = 2
	h.app.session.Reload()
	h.drain()
	if got := len(h.app.session.Snapshot().Commits); got != 2 {
		t.Fatalf("narrowed first page = %d commits, want 2", got)
	}
	assertSideRowsGone(t, h)
	before := len(h.app.session.Snapshot().Commits)
	h.app.session.LoadMore(0)
	h.drain()
	if got := len(h.app.session.Snapshot().Commits); got <= before {
		t.Fatalf("Load More did not append: %d -> %d", before, got)
	}
	assertSideRowsGone(t, h)
	if !h.app.historyView.collapsedMerges[merge] {
		t.Fatal("paging dropped the collapsed merge")
	}

	// Switching to another repository and back resets the whole page state,
	// the collapse set with it.
	other := newGitRepo(t, "mgc-survive-other")
	other.CommitFile("other.txt", "other\n", "other work")
	savedOther := h.openRepo(other.StoreRepo())
	_ = savedOther
	h.drain()
	h.app.openRepo(mustStoreRepo(t, h, repo.StoreRepo()))
	h.drain()
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History after switching back: %v", err)
	}
	h.ui.Frame()
	if len(h.app.historyView.collapsedMerges) != 0 {
		t.Fatalf("collapse set survived the repository switch: %v", h.app.historyView.collapsedMerges)
	}
	if h.app.historyView.mergeCollapseRev != 0 {
		t.Fatalf("collapse revision survived the repository switch: %d", h.app.historyView.mergeCollapseRev)
	}
	assertSideRowsShown(t, h)
}

// mustStoreRepo resolves a repository fixture against the harness store by
// path, returning the stored copy with its ID.
func mustStoreRepo(t *testing.T, h *testHarness, r store.Repo) store.Repo {
	t.Helper()
	for _, meta := range h.store.Repos() {
		if meta.Path == r.Path {
			return meta
		}
	}
	t.Fatalf("repository %q missing from the store", r.Path)
	return store.Repo{}
}

// Collapsing a merge prunes the hidden commits out of a multi-selection
// and keeps every visible one: Cmd-clicking one commit of the side chain
// and one of the mainline, then collapsing, leaves only the mainline
// commit chosen.
func TestHistoryMergeCollapsePrunesHiddenSelection(t *testing.T) {
	repo, merge, side1, _ := mergeCollapseUIRepo(t, "mgc-prune")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	clickCommitRow(t, h, side1, "side one")
	h.drain()
	main1 := strings.TrimSpace(repo.Git("rev-parse", "HEAD^1"))
	if err := h.ui.ClickWith(ui.Cmd, commitRowLabel(main1, "main one")); err != nil {
		t.Fatalf("cmd-click main one: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	hv := &h.app.historyView
	if hv.selection.Len() != 2 || !hv.selection.Has(side1) || !hv.selection.Has(main1) {
		t.Fatalf("setup: selection keys = %v, want side one and main one", selectionKeys(&hv.selection))
	}
	if hv.mode != historyCompare {
		t.Fatalf("setup: mode = %d, want the two-commit comparison", hv.mode)
	}

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("collapse click: %v", err)
	}
	h.ui.Frame()
	h.drain()

	if hv.selection.Has(side1) {
		t.Fatalf("hidden side one survived in the selection: %v", selectionKeys(&hv.selection))
	}
	if hv.selection.Len() != 1 || !hv.selection.Has(main1) {
		t.Fatalf("selection after collapse = %v, want main one alone", selectionKeys(&hv.selection))
	}
	if hv.sel != main1 {
		t.Fatalf("detail selection = %q, want main one %q", hv.sel, main1)
	}
}

// Collapsing while the cursor rests on a row that hides moves the cursor
// onto the merge's own row; when the pruning empties the selection the
// merge becomes the chosen commit, so the detail pane is never blank over
// a hidden row.
func TestHistoryMergeCollapseCursorFallsToMerge(t *testing.T) {
	repo, merge, side1, _ := mergeCollapseUIRepo(t, "mgc-cursor")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	clickCommitRow(t, h, side1, "side one")
	h.drain()
	hv := &h.app.historyView
	if hv.sel != side1 {
		t.Fatalf("setup: sel = %q, want side one", hv.sel)
	}
	cursorBefore := hv.listSel
	if cursorBefore < 1 {
		t.Fatalf("setup: cursor = %d, want the side row below the merge", cursorBefore)
	}

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("collapse click: %v", err)
	}
	h.ui.Frame()
	h.drain()

	if hv.listSel != 0 {
		t.Fatalf("cursor = %d, want the merge row 0 after its own row hid", hv.listSel)
	}
	if hv.selection.Len() != 1 || !hv.selection.Has(merge) {
		t.Fatalf("selection = %v, want the merge chosen once nothing else is", selectionKeys(&hv.selection))
	}
	if hv.sel != merge {
		t.Fatalf("detail selection = %q, want the merge %q", hv.sel, merge)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(merge, mergeCollapseMergeSubject)); !ok || !row.Selected {
		t.Fatalf("merge row access = %+v (found=%v), want Selected=true", row, ok)
	}
}

// Show in History for a commit a collapsed merge hides first expands every
// merge, then selects and details the commit as any reveal does.
func TestHistoryMergeCollapseRevealExpandsAll(t *testing.T) {
	repo, merge, side1, _ := mergeCollapseUIRepo(t, "mgc-reveal")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("collapse click: %v", err)
	}
	h.ui.Frame()
	h.drain()
	assertSideRowsGone(t, h)

	openSearchView(t, h)
	submitSearchQuery(t, h, "side one")
	st := searchState(h)
	if len(st.results) != 1 || st.results[0].Hash != side1 {
		t.Fatalf("search results = %v, want side one alone", searchResultSubjects(st))
	}
	if err := h.ui.Click("Show in History"); err != nil {
		t.Fatalf("click Show in History: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.drain()

	hv := &h.app.historyView
	if len(hv.collapsedMerges) != 0 {
		t.Fatalf("collapse set survived the reveal: %v", hv.collapsedMerges)
	}
	assertSideRowsShown(t, h)
	if hv.sel != side1 {
		t.Fatalf("history selection = %q, want side one %q", hv.sel, side1)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(side1, "side one")); !ok || !row.Selected {
		t.Fatalf("side one row access = %+v (found=%v), want Selected=true", row, ok)
	}
	if !h.ui.HasText("side1.txt") {
		t.Fatalf("side one's files not loaded; texts=%q", h.ui.Texts())
	}
}

// Compare to Local Changes aiming at a hidden commit expands every merge
// first: the comparison opens on the commit while the list shows its row
// again.
func TestHistoryMergeCollapseCompareLocalExpandsAll(t *testing.T) {
	repo, merge, side1, _ := mergeCollapseUIRepo(t, "mgc-comparelocal")

	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("collapse click: %v", err)
	}
	h.ui.Frame()
	h.drain()
	assertSideRowsGone(t, h)

	hv := &h.app.historyView
	var target git.Commit
	for _, cm := range h.app.session.Snapshot().Commits {
		if cm.Hash == side1 {
			target = cm
		}
	}
	if target.Hash == "" {
		t.Fatal("setup: side one missing from the snapshot")
	}
	a := h.app
	a.startHistoryCompareLocal(target)
	h.drain()

	if len(hv.collapsedMerges) != 0 {
		t.Fatalf("collapse set survived Compare to Local: %v", hv.collapsedMerges)
	}
	assertSideRowsShown(t, h)
	if hv.mode != historyCompareLocal {
		t.Fatalf("mode = %d, want historyCompareLocal (%d)", hv.mode, historyCompareLocal)
	}
	if hv.sel != side1 {
		t.Fatalf("selection = %q, want side one %q", hv.sel, side1)
	}
	if hv.listSel < 0 {
		t.Fatalf("cursor = %d, want the revealed row of side one", hv.listSel)
	}
}

// Collapsing a merge while a stash anchored on one of its hidden commits is
// selected prunes the stash key out of the selection, moves the cursor onto
// the merge row and falls back to selecting the merge; a selected stash
// anchored on a visible mainline commit stays selected across the collapse.
func TestHistoryMergeCollapsePrunesHiddenStashSelection(t *testing.T) {
	t.Run("stash on hidden commit falls back to merge", func(t *testing.T) {
		repo := newGitRepo(t, "mgc-stash-hidden")
		repo.CommitFile("base.txt", "base\n", "base work")
		repo.Git("checkout", "-q", "-b", "feature")
		repo.CommitFile("side1.txt", "one\n", "side one")
		repo.WriteFile("side1.txt", "one\nwip on side\n")
		repo.Git("stash", "push", "-m", "side wip")
		repo.CommitFile("side2.txt", "two\n", "side two")
		repo.Git("checkout", "-q", "main")
		repo.CommitFile("main1.txt", "main\n", "main one")
		repo.Git("merge", "--no-edit", "feature")
		merge := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

		h := newTestApp(t)
		openMergeCollapseHistory(t, h, repo)

		snap := h.app.session.Snapshot()
		if len(snap.Stashes) != 1 {
			t.Fatalf("setup: stashes = %d, want 1", len(snap.Stashes))
		}
		stash := snap.Stashes[0]
		stashLabel := historyStashRowLabel(stash)
		if err := h.ui.Click(stashLabel); err != nil {
			t.Fatalf("click stash row %q: %v\ntexts=%q", stashLabel, err, h.ui.Texts())
		}
		h.drain()
		hv := &h.app.historyView
		if hv.selection.Len() != 1 || !hv.selection.Has(stash.Name) || hv.sel != stash.Hash {
			t.Fatalf("setup: selection=%v sel=%q, want %q / %q", selectionKeys(&hv.selection), hv.sel, stash.Name, stash.Hash)
		}

		if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
			t.Fatalf("collapse click: %v", err)
		}
		h.ui.Frame()
		h.drain()

		assertSideRowsGone(t, h)
		if h.ui.HasText(stashLabel) {
			t.Fatalf("hidden stash row %q still visible; texts=%q", stashLabel, h.ui.Texts())
		}
		if hv.selection.Has(stash.Name) {
			t.Fatalf("hidden stash key %q survived in selection: %v", stash.Name, selectionKeys(&hv.selection))
		}
		if hv.listSel != 0 {
			t.Fatalf("cursor = %d, want merge row 0 after its stash row hid", hv.listSel)
		}
		if hv.selection.Len() != 1 || !hv.selection.Has(merge) {
			t.Fatalf("selection = %v, want merge %q chosen once the stash pruned", selectionKeys(&hv.selection), merge)
		}
		if hv.sel != merge || hv.mode != historySingleCommit {
			t.Fatalf("detail sel=%q mode=%d, want merge %q in historySingleCommit", hv.sel, hv.mode, merge)
		}
		if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(merge, mergeCollapseMergeSubject)); !ok || !row.Selected {
			t.Fatalf("merge row access = %+v (found=%v), want Selected=true", row, ok)
		}
	})

	t.Run("stash on visible commit stays selected", func(t *testing.T) {
		repo := newGitRepo(t, "mgc-stash-visible")
		repo.CommitFile("base.txt", "base\n", "base work")
		repo.Git("checkout", "-q", "-b", "feature")
		repo.CommitFile("side1.txt", "one\n", "side one")
		repo.CommitFile("side2.txt", "two\n", "side two")
		repo.Git("checkout", "-q", "main")
		repo.CommitFile("main1.txt", "main\n", "main one")
		repo.WriteFile("main1.txt", "main\nwip on main\n")
		repo.Git("stash", "push", "-m", "main wip")
		repo.Git("merge", "--no-edit", "feature")
		merge := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

		h := newTestApp(t)
		openMergeCollapseHistory(t, h, repo)

		snap := h.app.session.Snapshot()
		if len(snap.Stashes) != 1 {
			t.Fatalf("setup: stashes = %d, want 1", len(snap.Stashes))
		}
		stash := snap.Stashes[0]
		stashLabel := historyStashRowLabel(stash)
		if err := h.ui.Click(stashLabel); err != nil {
			t.Fatalf("click stash row %q: %v\ntexts=%q", stashLabel, err, h.ui.Texts())
		}
		h.drain()
		hv := &h.app.historyView
		if hv.selection.Len() != 1 || !hv.selection.Has(stash.Name) || hv.sel != stash.Hash {
			t.Fatalf("setup: selection=%v sel=%q, want %q / %q", selectionKeys(&hv.selection), hv.sel, stash.Name, stash.Hash)
		}

		if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
			t.Fatalf("collapse click: %v", err)
		}
		h.ui.Frame()
		h.drain()

		assertSideRowsGone(t, h)
		if hv.selection.Len() != 1 || !hv.selection.Has(stash.Name) {
			t.Fatalf("selection = %v, want visible stash %q preserved", selectionKeys(&hv.selection), stash.Name)
		}
		if hv.sel != stash.Hash || hv.mode != historySingleCommit {
			t.Fatalf("detail sel=%q mode=%d, want stash %q in historySingleCommit", hv.sel, hv.mode, stash.Hash)
		}
		if row, ok := h.ui.AccessByRole(ui.RoleListItem, stashLabel); !ok || !row.Selected {
			t.Fatalf("visible stash row access = %+v (found=%v), want Selected=true", row, ok)
		}
	})
}
