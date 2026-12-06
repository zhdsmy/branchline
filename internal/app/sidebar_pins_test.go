package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// countAccessName counts the accessibility nodes of exactly this name:
// negative assertions on a marker icon are vacuous when a second row
// carries the same one, so every pin test counts rather than finds.
func countAccessName(tt *ui.Tester, name string) int {
	n := 0
	for _, a := range tt.AccessAll() {
		if a.Name == name {
			n++
		}
	}
	return n
}

// chooseRefMenuItem right-clicks the sidebar row of label and chooses the
// menu item, failing the test when either step does not reach it.
func chooseRefMenuItem(t *testing.T, h *testHarness, row, item string) {
	t.Helper()
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q on %q: %v", item, row, err)
	}
	h.ui.Frame()
}

// chooseSectionMenuItem right-clicks a sidebar section header and chooses
// the menu item, failing the test when either step does not reach it.
func chooseSectionMenuItem(t *testing.T, h *testHarness, section, item string) {
	t.Helper()
	if err := h.ui.RightClick(section); err != nil {
		t.Fatalf("right-click %q header: %v\ntexts=%q", section, err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q on the %q header: %v", item, section, err)
	}
	h.ui.Frame()
}

// wantPinnedHiddenSettings fails the test unless the repository's settings
// hold exactly the wanted pinned and hidden reference lists.
func wantPinnedHiddenSettings(t *testing.T, h *testHarness, pinned, hidden []string) {
	t.Helper()
	meta, ok := h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if len(pinned) != len(meta.Local.PinnedRefs) {
		t.Fatalf("PinnedRefs = %q, want %q", meta.Local.PinnedRefs, pinned)
	}
	for i, want := range pinned {
		if meta.Local.PinnedRefs[i] != want {
			t.Fatalf("PinnedRefs = %q, want %q", meta.Local.PinnedRefs, pinned)
		}
	}
	if len(hidden) != len(meta.Local.HiddenRefs) {
		t.Fatalf("HiddenRefs = %q, want %q", meta.Local.HiddenRefs, hidden)
	}
	for i, want := range hidden {
		if meta.Local.HiddenRefs[i] != want {
			t.Fatalf("HiddenRefs = %q, want %q", meta.Local.HiddenRefs, hidden)
		}
	}
}

// Pinning a branch through its row menu moves it ahead of every other
// branch of the section, draws the pin marker on its row, and records the
// full reference name in the repository's settings.
func TestSidebarPinBranchMovesToSectionFront(t *testing.T) {
	repo := pickFixture(t, "pin-front")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Alphabetical before the pin: alpha, beta, master, zeta.
	assertSidebarOrder(t, h, "alpha", "beta", "master", "zeta")
	if got := countAccessName(h.ui, "Pinned"); got != 0 {
		t.Fatalf("Pinned markers before pinning = %d, want 0", got)
	}

	chooseRefMenuItem(t, h, "zeta", "Pin")

	assertSidebarOrder(t, h, "zeta", "alpha", "beta", "master")
	if got := countAccessName(h.ui, "Pinned"); got != 1 {
		t.Fatalf("Pinned markers after pinning zeta = %d, want exactly 1", got)
	}
	// The row's own accessible label is unchanged: the marker is its own node.
	row, ok := accessByName(h.ui, "zeta")
	if !ok || row.Role != ui.RoleListItem {
		t.Fatalf("zeta row after pinning = %+v found=%v, want the list item itself", row, ok)
	}
	wantPinnedHiddenSettings(t, h, []string{"refs/heads/zeta"}, nil)
}

// A pinned branch leaves its folder: it shows once, at the head of the
// section by its full name, and the folder no longer holds a copy.
func TestSidebarPinFolderBranchShowsFullNameAtFront(t *testing.T) {
	repo := sidebarFolderFixture(t, "pin-folder")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "feature/ui/menu", "Pin")

	rows := sidebarRefRows(t, h)
	if len(rows) == 0 || rows[0].kind != "branch" || rows[0].name != "feature/ui/menu" {
		t.Fatalf("first sidebar row = %+v, want the pinned feature/ui/menu", rows)
	}
	if rows[0].depth != 0 {
		t.Fatalf("pinned feature/ui/menu depth = %d, want 0 (outside the folders)", rows[0].depth)
	}
	count := 0
	for _, r := range rows {
		if r.kind == "branch" && r.name == "feature/ui/menu" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("feature/ui/menu rows = %d, want exactly 1: %+v", count, rows)
	}
	// The full name shows as the visible text of the pinned row, not only
	// its last segment: the folders it left no longer shorten it.
	if !sidebarShowsText(h, "feature/ui/menu") {
		t.Fatalf("pinned row does not show the full name; texts=%q", h.ui.Texts())
	}
	// The folder feature/ui is empty now, so it and its rows are gone from
	// the tree entirely.
	for _, r := range rows {
		if r.kind == "folder" && r.name == "feature/ui" {
			t.Fatalf("empty folder feature/ui survived the pin: %+v", rows)
		}
	}
}

// Unpinning returns the branch to its sorted place and drops the reference
// from the settings.
func TestSidebarUnpinRestoresOrder(t *testing.T) {
	repo := pickFixture(t, "unpin")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "zeta", "Pin")
	assertSidebarOrder(t, h, "zeta", "alpha", "beta", "master")

	// The menu of a pinned row offers Unpin.
	chooseRefMenuItem(t, h, "zeta", "Unpin")

	assertSidebarOrder(t, h, "alpha", "beta", "master", "zeta")
	if got := countAccessName(h.ui, "Pinned"); got != 0 {
		t.Fatalf("Pinned markers after unpinning = %d, want 0", got)
	}
	wantPinnedHiddenSettings(t, h, nil, nil)
}

// The pin survives closing the repository and opening it again from the
// same store, and the settings file records the full reference name.
func TestSidebarPinPersistsAcrossRestart(t *testing.T) {
	repo := pickFixture(t, "pin-persist")
	storePath := filepath.Join(t.TempDir(), "repositories.json")

	h := folderTestHarnessAt(t, storePath)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "zeta", "Pin")

	b, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatalf("read store file: %v", err)
	}
	if !strings.Contains(string(b), `"pinnedRefs"`) || !strings.Contains(string(b), "refs/heads/zeta") {
		t.Fatalf("store file misses the pinned reference:\n%s", b)
	}

	h2 := folderTestHarnessAt(t, storePath)
	pinAlphabeticalSortOrders(t, h2)
	h2.openRepo(repo.StoreRepo())
	h2.drain()
	assertSidebarOrder(t, h2, "zeta", "alpha", "beta", "master")
	if got := countAccessName(h2.ui, "Pinned"); got != 1 {
		t.Fatalf("Pinned markers after reopening = %d, want exactly 1", got)
	}
}

// Tags pin exactly as branches do: ahead of the section, full reference
// name in the settings, pin marker on the row.
func TestSidebarPinTag(t *testing.T) {
	repo := newGitRepo(t, "pin-tag")
	repo.CommitFile("f.txt", "content\n", "initial commit")
	for _, tag := range []string{"v1/rc1", "v1/rc2", "v2"} {
		repo.CreateTag(tag)
	}

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "v2", "Pin")

	rows := sidebarRefRows(t, h)
	first := -1
	for i, r := range rows {
		if r.kind == "tag" {
			first = i
			break
		}
	}
	if first < 0 || rows[first].name != "v2" {
		t.Fatalf("first tag row = %+v, want the pinned v2", rows)
	}
	if rows[first].depth != 0 {
		t.Fatalf("pinned v2 depth = %d, want 0", rows[first].depth)
	}
	if got := countAccessName(h.ui, "Pinned"); got != 1 {
		t.Fatalf("Pinned markers after pinning v2 = %d, want exactly 1", got)
	}
	wantPinnedHiddenSettings(t, h, []string{"refs/tags/v2"}, nil)
}

// Under the filter the flat results keep their sorted order — pinning does
// not reorder them — while the pin marker still draws on the row.
func TestSidebarPinIconUnderFilterKeepsOrder(t *testing.T) {
	repo := sidebarFolderFixture(t, "pin-filter")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "feature/ui/menu", "Pin")
	typeSidebarFilter(t, h, "feature")

	// Sorted order, not pinned-first: feature/a sorts ahead of
	// feature/ui/menu even though only the latter is pinned.
	assertSidebarOrder(t, h, "feature/a", "feature/b", "feature/ui/menu")
	if got := countAccessName(h.ui, "Pinned"); got != 1 {
		t.Fatalf("Pinned markers under the filter = %d, want exactly 1", got)
	}
}

// A pin change rebuilds the row table exactly once, and unchanged frames
// afterwards reuse it: the pin and hide inputs of the cache change only
// when the user's choice does.
func TestSidebarPinRebuildsRowTableOncePerChange(t *testing.T) {
	repo := pickFixture(t, "pin-rebuild")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	rowsIdentity := func() *sidebarRowEntry {
		rows := h.app.refsView.sidebarRows.rows
		if len(rows) == 0 {
			t.Fatal("row table empty")
		}
		return &rows[0]
	}
	before := rowsIdentity()
	chooseRefMenuItem(t, h, "zeta", "Pin")
	if rowsIdentity() == before {
		t.Fatal("pinning zeta did not rebuild the row table")
	}

	settled := rowsIdentity()
	rebuilds := 0
	for i := 0; i < 5; i++ {
		h.ui.Frame()
		if rowsIdentity() != settled {
			rebuilds++
			settled = rowsIdentity()
		}
	}
	if rebuilds != 0 {
		t.Fatalf("row table rebuilt %d times over 5 unchanged frames after the pin, want 0", rebuilds)
	}
}

// Pin and Hide are single-row actions: the batch menu of a multi-selection
// carries neither, while the row's own menu does.
func TestSidebarPinHideAbsentFromBatchMenu(t *testing.T) {
	repo := pickFixture(t, "pin-batch")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	clickRefRow(t, h, "alpha")
	cmdClickRefRow(t, h, "beta")
	if err := h.ui.RightClick("beta"); err != nil {
		t.Fatalf("right-click selected beta: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	for _, item := range menu {
		if item == "Pin" || item == "Unpin" || item == "Hide" || item == "Unhide" {
			t.Fatalf("batch menu %q carries the single-row item %q", menu, item)
		}
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// The row's own menu offers Pin.
	if err := h.ui.RightClick("master"); err != nil {
		t.Fatalf("right-click master: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu = h.ui.Menu()
	found := false
	for _, item := range menu {
		if item == "Pin" {
			found = true
		}
	}
	if !found {
		t.Fatalf("single-row menu %q missing Pin", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Switching repositories in the same window replaces the active pin and hide
// state with the newly opened repository's settings, resets the transient
// Show Hidden choice to unchecked, and rebuilds the cached row table.
func TestSidebarPinHideResetsOnRepoSwitch(t *testing.T) {
	repoA := pickFixture(t, "pin-switch-a")
	repoB := pickFixture(t, "pin-switch-b")

	h := newRefSortTestApp(t)
	pinAlphabeticalSortOrders(t, h)

	// Open repository B first to record its own pin and hide settings.
	h.openRepo(repoB.StoreRepo())
	h.drain()
	chooseRefMenuItem(t, h, "master", "Pin")
	chooseRefMenuItem(t, h, "zeta", "Hide")

	// Switch to repository A: B's choices must not leak; A starts clean.
	h.openRepo(repoA.StoreRepo())
	h.drain()
	assertSidebarOrder(t, h, "alpha", "beta", "master", "zeta")
	if got := countAccessName(h.ui, "Pinned"); got != 0 {
		t.Fatalf("Pinned markers in clean repo A = %d, want 0", got)
	}
	if !sidebarBranchRowVisible(h, "zeta") {
		t.Fatal("repo B's hide of zeta leaked into repo A")
	}

	// Pin zeta, hide beta, and transiently enable Show Hidden on repo A.
	chooseRefMenuItem(t, h, "zeta", "Pin")
	chooseRefMenuItem(t, h, "beta", "Hide")
	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")
	if !sidebarBranchRowVisible(h, "beta") {
		t.Fatal("beta not revealed in repo A before switching")
	}
	rowsBeforeSwitch := &h.app.refsView.sidebarRows.rows[0]

	// Switch back to repository B: B's own pin (master) and hide (zeta) load,
	// Show Hidden resets to unchecked, and the row table rebuilds.
	h.openRepo(repoB.StoreRepo())
	h.drain()
	if &h.app.refsView.sidebarRows.rows[0] == rowsBeforeSwitch {
		t.Fatal("row table did not rebuild on repository switch")
	}
	assertSidebarOrder(t, h, "master", "alpha", "beta")
	if sidebarBranchRowVisible(h, "zeta") {
		t.Fatal("repo B's hidden zeta visible after switch even though Show Hidden is transient")
	}
	openSectionMenu(t, h, "Branches")
	itemB, ok := menuItemAccess(h, "Show Hidden Branches (1)")
	if !ok {
		t.Fatalf("Show Hidden Branches (1) missing in repo B %q", h.ui.Menu())
	}
	if itemB.Checked {
		t.Fatal("Show Hidden Branches stayed checked after switching to repo B")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// Switch back to repository A: A's saved pin (zeta) and hide (beta) reload
	// while Show Hidden returns to unchecked.
	h.openRepo(repoA.StoreRepo())
	h.drain()
	assertSidebarOrder(t, h, "zeta", "alpha", "master")
	if sidebarBranchRowVisible(h, "beta") {
		t.Fatal("repo A's hidden beta stayed visible after switching away and back")
	}
	openSectionMenu(t, h, "Branches")
	itemA, ok := menuItemAccess(h, "Show Hidden Branches (1)")
	if !ok {
		t.Fatalf("Show Hidden Branches (1) missing in repo A %q", h.ui.Menu())
	}
	if itemA.Checked {
		t.Fatal("Show Hidden Branches stayed checked after switching away and back to repo A")
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// When writing the repository settings fails, the user's Pin and Hide
// choices still apply for this opening and the failure surfaces as the
// settings toast.
func TestSidebarPinHideWriteFailureKeepsChoice(t *testing.T) {
	setupReadOnly := func(t *testing.T, name string) *testHarness {
		t.Helper()
		repo := pickFixture(t, name)
		storeDir := t.TempDir()
		t.Cleanup(func() {
			if err := os.Chmod(storeDir, 0o755); err != nil {
				t.Errorf("restore store dir permissions: %v", err)
			}
		})
		storePath := filepath.Join(storeDir, "repositories.json")

		h := folderTestHarnessAt(t, storePath)
		pinAlphabeticalSortOrders(t, h)
		h.openRepo(repo.StoreRepo())
		h.drain()

		if err := os.Chmod(storeDir, 0o555); err != nil {
			t.Fatalf("make store dir read-only: %v", err)
		}
		return h
	}

	t.Run("Pin", func(t *testing.T) {
		h := setupReadOnly(t, "pin-writefail")
		chooseRefMenuItem(t, h, "zeta", "Pin")
		assertSidebarOrder(t, h, "zeta", "alpha", "beta", "master")
		if got := countAccessName(h.ui, "Pinned"); got != 1 {
			t.Fatalf("Pinned markers after failed save = %d, want 1", got)
		}
		if !h.ui.HasText("Cannot save settings") {
			t.Fatalf("save failure toast missing after Pin; texts=%q", h.ui.Texts())
		}
	})

	t.Run("Hide", func(t *testing.T) {
		h := setupReadOnly(t, "hide-writefail")
		chooseRefMenuItem(t, h, "beta", "Hide")
		if sidebarBranchRowVisible(h, "beta") {
			t.Fatal("beta row stayed visible after Hide when save failed")
		}
		if !h.ui.HasText("Cannot save settings") {
			t.Fatalf("save failure toast missing after Hide; texts=%q", h.ui.Texts())
		}
	})
}
