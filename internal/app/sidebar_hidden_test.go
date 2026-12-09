package app

import (
	"path/filepath"
	"strings"
	"testing"
)

// sidebarBranchRowVisible reports whether a row of the local branch is in
// the sidebar's row table at all — the visibility the hidden state decides.
func sidebarBranchRowVisible(h *testHarness, name string) bool {
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowBranch && entry.branch.Name == name {
			return true
		}
	}
	return false
}

// sidebarTagRowVisible reports whether a row of the tag is in the sidebar's
// row table at all.
func sidebarTagRowVisible(h *testHarness, name string) bool {
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowTag && entry.tag.Name == name {
			return true
		}
	}
	return false
}

// Hiding a branch through its row menu removes the row from the sidebar and
// records the full reference name in the repository's settings; revealing
// the hidden rows through the section header's checked item brings the row
// back at its sorted place with the hidden marker, and Unhide restores it.
func TestSidebarHideBranchRemovesRow(t *testing.T) {
	repo := pickFixture(t, "hide-branch")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("fixture: beta not visible before hiding")
	}
	chooseRefMenuItem(t, h, "beta", "Hide")

	if sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta row still in the sidebar after Hide")
	}
	if _, ok := accessByName(h.ui, "beta"); ok {
		t.Fatal("beta still in the accessibility tree after Hide")
	}
	wantPinnedHiddenSettings(t, h, nil, []string{"refs/heads/beta"})

	// The section header's item names the count; choosing it reveals the row.
	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")

	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta row missing after Show Hidden Branches")
	}
	assertSidebarOrder(t, h, "alpha", "beta", "master", "zeta")
	if got := countAccessNamed(h.ui, "Hidden"); got != 1 {
		t.Fatalf("Hidden markers with beta revealed = %d, want exactly 1", got)
	}

	// The hidden row's menu offers Unhide instead of Hide.
	if err := h.ui.RightClick("beta"); err != nil {
		t.Fatalf("right-click revealed beta: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	for _, item := range menu {
		if item == "Hide" {
			t.Fatalf("hidden row menu %q still offers Hide, want Unhide", menu)
		}
	}
	found := false
	for _, item := range menu {
		if item == "Unhide" {
			found = true
		}
	}
	if !found {
		t.Fatalf("hidden row menu %q missing Unhide", menu)
	}
	if err := h.ui.ChooseMenuItem("Unhide"); err != nil {
		t.Fatalf("choose Unhide: %v", err)
	}
	h.ui.Frame()

	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta row missing after Unhide")
	}
	if got := countAccessNamed(h.ui, "Hidden"); got != 0 {
		t.Fatalf("Hidden markers after Unhide = %d, want 0", got)
	}
	wantPinnedHiddenSettings(t, h, nil, nil)
}

// Hide never applies to the checked-out branch: the item is disabled on its
// row and choosing it changes nothing.
func TestSidebarHideCurrentBranchDisabled(t *testing.T) {
	repo := pickFixture(t, "hide-current")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("main"); err != nil {
		t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	err := h.ui.ChooseMenuItem("Hide")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Hide on the current branch: err=%v, want a disabled refusal", err)
	}
	dismissMenu(t, h)
	if !sidebarBranchRowVisible(h, "main") {
		t.Fatal("main disappeared even though Hide was refused")
	}
	wantPinnedHiddenSettings(t, h, nil, nil)
}

// The section header item carries the count of the hidden branches that
// exist and disables at zero; the check mark follows the transient choice.
func TestSidebarShowHiddenMenuCountCheckedAndDisabled(t *testing.T) {
	repo := pickFixture(t, "hide-count")

	h := newRefSortTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openSectionMenu(t, h, "Branches")
	zero, ok := accessNamed(h.ui, "Show Hidden Branches (0)", menuItemRoles...)
	if !ok {
		t.Fatalf("Show Hidden Branches (0) missing from the menu %q", h.ui.Menu())
	}
	if !zero.Disabled {
		t.Fatal("Show Hidden Branches (0) enabled without hidden branches")
	}
	if zero.Checked {
		t.Fatal("Show Hidden Branches checked before any choice")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	chooseRefMenuItem(t, h, "beta", "Hide")

	openSectionMenu(t, h, "Branches")
	one, ok := accessNamed(h.ui, "Show Hidden Branches (1)", menuItemRoles...)
	if !ok {
		t.Fatalf("Show Hidden Branches (1) missing from the menu %q", h.ui.Menu())
	}
	if one.Disabled {
		t.Fatal("Show Hidden Branches (1) disabled with one hidden branch")
	}
	if one.Checked {
		t.Fatal("Show Hidden Branches checked before it was chosen")
	}
	if err := h.ui.ChooseMenuItem("Show Hidden Branches (1)"); err != nil {
		t.Fatalf("choose Show Hidden Branches (1): %v", err)
	}
	h.ui.Frame()

	openSectionMenu(t, h, "Branches")
	one, ok = accessNamed(h.ui, "Show Hidden Branches (1)", menuItemRoles...)
	if !ok {
		t.Fatalf("Show Hidden Branches (1) missing after choosing it %q", h.ui.Menu())
	}
	if !one.Checked {
		t.Fatal("Show Hidden Branches unchecked after choosing it")
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// The count does not follow hidden references whose branch no longer
// exists: a hidden name without a row would reveal nothing.
func TestSidebarShowHiddenCountSkipsGoneReferences(t *testing.T) {
	repo := pickFixture(t, "hide-gone")
	storePath := filepath.Join(t.TempDir(), "repositories.json")

	h := folderTestHarnessAt(t, storePath)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "beta", "Hide")

	// The branch disappears without the app deleting it: hide only ever
	// affects the sidebar, so the repository still has beta, and the count
	// counts it. Manually drop the settings' row proof instead: renaming
	// the branch leaves the hidden name behind, exactly the staleness the
	// count must not read as a row.
	repo.Git("branch", "-m", "beta", "beta-renamed")
	h.app.session.Reload()
	h.drain()

	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Hidden Branches (0)"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Show Hidden Branches (0) after the rename: err=%v, want a disabled refusal", err)
	}
	dismissMenu(t, h)
}

// Tags hide exactly as branches: the row leaves the sidebar, the Tags
// header's item reveals it with the marker, and Unhide restores it.
func TestSidebarHideTag(t *testing.T) {
	repo := newGitRepo(t, "hide-tag")
	repo.CommitFile("f.txt", "content\n", "initial commit")
	for _, tag := range []string{"v1/rc1", "v1/rc2", "v2"} {
		repo.CreateTag(tag)
	}

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "v1/rc2", "Hide")

	if sidebarTagRowVisible(h, "v1/rc2") {
		t.Fatal("v1/rc2 row still in the sidebar after Hide")
	}
	wantPinnedHiddenSettings(t, h, nil, []string{"refs/tags/v1/rc2"})

	chooseSectionMenuItem(t, h, "Tags", "Show Hidden Tags (1)")

	if !sidebarTagRowVisible(h, "v1/rc2") {
		t.Fatal("v1/rc2 row missing after Show Hidden Tags")
	}
	if got := countAccessNamed(h.ui, "Hidden"); got != 1 {
		t.Fatalf("Hidden markers with v1/rc2 revealed = %d, want exactly 1", got)
	}

	chooseRefMenuItem(t, h, "v1/rc2", "Unhide")
	if got := countAccessNamed(h.ui, "Hidden"); got != 0 {
		t.Fatalf("Hidden markers after Unhide = %d, want 0", got)
	}
	wantPinnedHiddenSettings(t, h, nil, nil)
}

// A hidden row never matches the filter: the filtered results skip it
// exactly as the unfiltered sidebar does, until the section reveals its
// hidden rows.
func TestSidebarHiddenExcludedFromFilter(t *testing.T) {
	repo := pickFixture(t, "hide-filter")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "beta", "Hide")
	typeSidebarFilter(t, h, "beta")

	if sidebarBranchRowVisible(h, "beta") {
		t.Fatal("hidden beta matched the filter")
	}
	if _, ok := accessByName(h.ui, "beta"); ok {
		t.Fatal("hidden beta in the accessibility tree under the filter")
	}

	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")
	typeSidebarFilter(t, h, "beta")

	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("revealed beta missing from the filtered results")
	}
}

// The hide survives a restart of the app on the same store while the Show
// Hidden choice does not: the reopened sidebar hides the row again until
// the item is chosen anew.
func TestSidebarHidePersistsShowHiddenDoesNot(t *testing.T) {
	repo := pickFixture(t, "hide-persist")
	storePath := filepath.Join(t.TempDir(), "repositories.json")

	h := folderTestHarnessAt(t, storePath)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "beta", "Hide")
	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")
	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta not revealed before the restart")
	}

	h2 := folderTestHarnessAt(t, storePath)
	pinAlphabeticalSortOrders(t, h2)
	h2.openRepo(repo.StoreRepo())
	h2.drain()

	if sidebarBranchRowVisible(h2, "beta") {
		t.Fatal("beta visible after the restart even though Show Hidden is transient")
	}
	wantPinnedHiddenSettings(t, h2, nil, []string{"refs/heads/beta"})

	// The choice is not stored: revealing again takes another choice.
	chooseSectionMenuItem(t, h2, "Branches", "Show Hidden Branches (1)")
	if !sidebarBranchRowVisible(h2, "beta") {
		t.Fatal("beta missing after revealing it on the reopened repository")
	}
}

// Hiding a selected row drops it from the selection: an invisible row is
// never selected, exactly as collapsing its folder deselects it.
func TestSidebarHidePrunesSelection(t *testing.T) {
	repo := pickFixture(t, "hide-prune")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	clickRefRow(t, h, "beta")
	wantPickedRefs(t, h, []string{"beta"}, nil, nil)

	chooseRefMenuItem(t, h, "beta", "Hide")
	wantPickedRefs(t, h, nil, nil, nil)
}

// Unchecking Show Hidden hides the rows again, and the ones leaving the
// sidebar drop out of the selection.
func TestSidebarShowHiddenUncheckPrunesSelection(t *testing.T) {
	repo := pickFixture(t, "hide-uncheck-prune")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "beta", "Hide")
	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")
	clickRefRow(t, h, "beta")
	wantPickedRefs(t, h, []string{"beta"}, nil, nil)

	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")
	if sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta still visible after unchecking Show Hidden")
	}
	wantPickedRefs(t, h, nil, nil, nil)
}

// A hidden branch that becomes the checked-out one shows anyway, with the
// hidden marker on it: hiding never makes the current branch disappear.
func TestSidebarHiddenBranchBecomingCurrentStaysVisible(t *testing.T) {
	repo := pickFixture(t, "hide-becomes-current")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "beta", "Hide")
	if sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta visible after Hide without Show Hidden")
	}

	// Check beta out outside the app, as another client of the repository
	// would: the refresh finds the hidden branch checked out.
	repo.Checkout("beta")
	h.app.session.Reload()
	h.drain()

	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("hidden beta checked out and still invisible")
	}
	if got := countAccessNamed(h.ui, "Hidden"); got != 1 {
		t.Fatalf("Hidden markers on the checked-out hidden branch = %d, want exactly 1", got)
	}

	// The hidden row's menu still offers Unhide, which restores it.
	chooseRefMenuItem(t, h, "beta", "Unhide")
	if got := countAccessNamed(h.ui, "Hidden"); got != 0 {
		t.Fatalf("Hidden markers after Unhide = %d, want 0", got)
	}
	wantPinnedHiddenSettings(t, h, nil, nil)
}

// Hiding is a sidebar choice only: the commit the hidden branch names
// keeps its badge on the History page.
func TestSidebarHiddenBranchStaysInHistory(t *testing.T) {
	repo := newGitRepo(t, "hide-history")
	repo.CommitFile("f.txt", "content\n", "initial commit")
	repo.CreateBranch("beta")
	repo.CommitFile("g.txt", "more\n", "second commit")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "beta", "Hide")
	if sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta visible after Hide")
	}

	// The badge of beta decorates the initial commit's row exactly as it
	// did: hiding is a sidebar choice, never a History one.
	hash := strings.TrimSpace(repo.Git("rev-parse", "main~1"))
	rowLabel := commitRowLabel(hash, "initial commit")
	row, nodes := refBadgeRowAt(t, h, rowLabel)
	_ = row
	found := false
	for _, a := range nodes {
		if a.Name == "beta" {
			found = true
		}
	}
	if !found {
		names := []string{}
		for _, a := range nodes {
			names = append(names, a.Name)
		}
		t.Fatalf("badge beta missing from the initial commit's row after hiding the branch; row nodes %q", names)
	}
}

// The hidden count of one section never counts the other section's hidden
// references: a hidden branch is no hidden tag.
func TestSidebarShowHiddenCountsArePerSection(t *testing.T) {
	repo := newGitRepo(t, "hide-counts")
	repo.CommitFile("f.txt", "content\n", "initial commit")
	repo.CreateBranch("shared")
	repo.CreateTag("shared")

	h := newRefSortTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "shared", "Hide")

	openSectionMenu(t, h, "Branches")
	if _, ok := accessNamed(h.ui, "Show Hidden Branches (1)", menuItemRoles...); !ok {
		t.Fatalf("Show Hidden Branches (1) missing after hiding the branch %q", h.ui.Menu())
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	openSectionMenu(t, h, "Tags")
	zero, ok := accessNamed(h.ui, "Show Hidden Tags (0)", menuItemRoles...)
	if !ok {
		t.Fatalf("Show Hidden Tags (0) missing %q", h.ui.Menu())
	}
	if !zero.Disabled {
		t.Fatal("Show Hidden Tags (0) enabled by a hidden branch of another section")
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}
