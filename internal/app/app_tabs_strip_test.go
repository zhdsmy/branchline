package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// tabStripNodes returns the accessibility nodes of the tab strip's tabs,
// each named Tab '<name>'.
func tabStripNodes(t *testing.T, h *testHarness) []ui.AccessInfo {
	t.Helper()
	var out []ui.AccessInfo
	for _, n := range h.ui.AccessAll() {
		if n.Role == ui.RoleTab {
			out = append(out, n)
		}
	}
	return out
}

// findTabNode returns the strip tab named exactly "Tab '<name>'".
func findTabNode(t *testing.T, h *testHarness, name string) (ui.AccessInfo, bool) {
	t.Helper()
	for _, n := range tabStripNodes(t, h) {
		if n.Name == "Tab '"+name+"'" {
			return n, true
		}
	}
	return ui.AccessInfo{}, false
}

// TestRepoTabStripHiddenWithOneTab pins the single-tab invariant: no tab
// nodes exist at all and the page content sits exactly where it always
// has — the strip must not cost the one-tab window a pixel.
func TestRepoTabStripHiddenWithOneTab(t *testing.T) {
	repo := newGitRepo(t, "strip-one")
	repo.CommitFile("a.txt", "one\n", "commit a1")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if nodes := tabStripNodes(t, h); len(nodes) != 0 {
		t.Fatalf("tab nodes with one tab = %d, want none: the strip exists only from the second tab on", len(nodes))
	}
	row, ok := h.ui.Find("Unstaged (0)")
	if !ok {
		t.Fatal("fixture: no Unstaged section header on the Changes page")
	}
	oneTabY := row.Y

	h.app.addTab()
	h.app.switchTab(1)
	h.drain()
	twoRepo := newGitRepo(t, "strip-one-b")
	twoRepo.CommitFile("b.txt", "one\n", "commit b1")
	h.openRepo(twoRepo.StoreRepo())
	h.drain()

	row2, ok := h.ui.Find("Unstaged (0)")
	if !ok {
		t.Fatal("fixture: no Unstaged section header on the second tab's Changes page")
	}
	if row2.Y-row.Y != tabStripHeight {
		t.Fatalf("page content moved down %.1f with the strip visible, want exactly the strip height %d; one-tab top was %.1f", row2.Y-row.Y, tabStripHeight, oneTabY)
	}
	if got := len(tabStripNodes(t, h)); got != 2 {
		t.Fatalf("tab nodes with two tabs = %d, want 2", got)
	}
}

// TestRepoTabNewTabCommand drives New Tab through the real File menu item:
// a second, empty tab opens and becomes active — showing the empty page —
// and opening a repository through the Repository Switcher fills exactly
// that tab, its name becoming the tab's.
func TestRepoTabNewTabCommand(t *testing.T) {
	repoA := newGitRepo(t, "newtab-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "newtab-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	savedA := h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	rig := installMenuBar(h)
	h.ui.Frame()

	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()

	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after New Tab = %d, want 2", len(h.app.tabs))
	}
	if h.app.activeTab != 1 {
		t.Fatalf("activeTab after New Tab = %d, want 1: the new tab takes over", h.app.activeTab)
	}
	if h.app.session == sessA {
		t.Fatal("the new tab shares the first tab's session")
	}
	if h.app.session.HasRepo() {
		t.Fatal("the new tab opened with a repository instead of empty")
	}
	if !h.ui.HasText("No Repository Open") {
		t.Fatalf("the empty tab does not show the empty page; texts=%q", h.ui.Texts())
	}
	if _, ok := findTabNode(t, h, "New Tab"); !ok {
		names := []string{}
		for _, n := range tabStripNodes(t, h) {
			names = append(names, n.Name)
		}
		t.Fatalf("no Tab 'New Tab' in the strip; tabs = %q", names)
	}
	if _, ok := findTabNode(t, h, savedA.Name); !ok {
		t.Fatalf("no Tab '%s' for the first tab's repository", savedA.Name)
	}

	// Opening a repository inside the empty tab fills it: the switcher row
	// click is the real path, and the tab's name becomes the repository's.
	savedB, err := h.store.Add(repoB.StoreRepo())
	if err != nil {
		t.Fatalf("add second repository to the store: %v", err)
	}
	h.ui.Frame()
	openSwitcherPopup(t, h)
	if err := h.ui.Click(savedB.Name); err != nil {
		t.Fatalf("click repository row %q: %v\ntexts=%q", savedB.Name, err, h.ui.Texts())
	}
	h.drain()
	if h.app.session.Meta().ID != savedB.ID {
		t.Fatalf("the empty tab opened %q, want %q", h.app.session.Meta().ID, savedB.ID)
	}
	h.ui.Frame()
	if _, ok := findTabNode(t, h, savedB.Name); !ok {
		names := []string{}
		for _, n := range tabStripNodes(t, h) {
			names = append(names, n.Name)
		}
		t.Fatalf("no Tab '%s' after opening the repository in the empty tab; tabs = %q", savedB.Name, names)
	}
	if _, ok := findTabNode(t, h, "New Tab"); ok {
		t.Fatal("the empty Tab 'New Tab' survives opening a repository in it")
	}
}

// TestRepoTabStripClickSwitches clicks the other tab in the strip: the
// session pointer and the active tab follow, the clicked tab reports
// Selected, and its repository's content is on screen.
func TestRepoTabStripClickSwitches(t *testing.T) {
	repoA := newGitRepo(t, "click-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "click-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	savedA := h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("open tab A's History page: %v", err)
	}
	h.drain()
	if !h.ui.HasText("commit a1") {
		t.Fatal("fixture: tab A's History page does not list its commit")
	}
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatal("fixture: the second tab is not active")
	}

	// Tab A shows its History page: switching back must show its commit.
	if err := h.ui.Click("Tab '" + savedA.Name + "'"); err != nil {
		names := []string{}
		for _, n := range tabStripNodes(t, h) {
			names = append(names, n.Name)
		}
		t.Fatalf("click Tab '%s': %v; tabs = %q", savedA.Name, err, names)
	}
	h.drain()
	if h.app.activeTab != 0 {
		t.Fatalf("activeTab after clicking the first tab = %d, want 0", h.app.activeTab)
	}
	if h.app.session != sessA {
		t.Fatalf("session after clicking the first tab = %p, want tab A's %p", h.app.session, sessA)
	}
	node, ok := findTabNode(t, h, savedA.Name)
	if !ok {
		t.Fatalf("no Tab '%s' after the switch", savedA.Name)
	}
	if !node.Selected {
		t.Errorf("the active tab does not report Selected")
	}
	nodeB, ok := findTabNode(t, h, h.app.tabs[1].session.Meta().Name)
	if !ok {
		t.Fatal("the second tab's node is gone")
	}
	if nodeB.Selected {
		t.Errorf("the inactive tab reports Selected")
	}
	if !h.ui.HasText("commit a1") {
		t.Fatalf("tab A's content is not on screen after clicking its tab; texts=%q", h.ui.Texts())
	}
	if sessB == sessA {
		t.Fatal("fixture: the two tabs share one session")
	}
}

// TestRepoTabCloseButtonClosesNonActiveTab closes the non-active tab through
// its own close button: the tab and its session are gone, the active one
// stays exactly where it was, and with one tab left the strip disappears.
func TestRepoTabCloseButtonClosesNonActiveTab(t *testing.T) {
	repoA := newGitRepo(t, "closebtn-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "closebtn-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	savedA := h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatal("fixture: tab B is not active")
	}

	// The close button of the inactive first tab shows only hovered: move
	// the pointer over the tab first, then the button exists to click.
	closeLabel := "Close Tab '" + savedA.Name + "'"
	nodeA, ok := findTabNode(t, h, savedA.Name)
	if !ok {
		t.Fatalf("no Tab '%s' in the strip", savedA.Name)
	}
	h.ui.Move(nodeA.Bounds.X+nodeA.Bounds.W/2, nodeA.Bounds.Y+nodeA.Bounds.H/2)
	h.ui.Frame()
	if err := h.ui.Click(closeLabel); err != nil {
		names := []string{}
		for _, n := range h.ui.AccessAll() {
			if n.Role == ui.RoleButton {
				names = append(names, n.Name)
			}
		}
		t.Fatalf("click %q: %v; buttons = %q", closeLabel, err, names)
	}
	h.drain()

	if len(h.app.tabs) != 1 {
		t.Fatalf("tabs after closing the inactive one = %d, want 1", len(h.app.tabs))
	}
	if h.app.session != sessB {
		t.Fatal("closing the inactive tab disturbed the active session")
	}
	if h.app.activeTab != 0 {
		t.Fatalf("activeTab = %d, want 0 — the single remaining tab", h.app.activeTab)
	}
	if sessB.Meta().Name == "" || !sessB.HasRepo() {
		t.Fatal("the surviving tab's session lost its repository")
	}
	if sessA.HasRepo() || sessA.Meta().Name != "" {
		t.Fatal("the closed tab's session still has its repository: Close never ran on it")
	}
	if nodes := tabStripNodes(t, h); len(nodes) != 0 {
		t.Fatalf("tab nodes back at one tab = %d, want none", len(nodes))
	}
}

// TestRepoTabStripWidthsAndTooltips pins the strip's geometry: tabs share
// the strip's width equally, capped at 220 and floored at 80, and every
// repository tab's tooltip is its location.
func TestRepoTabStripWidthsAndTooltips(t *testing.T) {
	repoA := newGitRepo(t, "width-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "width-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(repoB.StoreRepo())
	h.drain()

	nodes := tabStripNodes(t, h)
	if len(nodes) != 2 {
		t.Fatalf("tab nodes = %d, want 2", len(nodes))
	}
	for _, n := range nodes {
		if n.Bounds.W > 220.5 {
			t.Errorf("tab %q width %.1f exceeds the 220 cap", n.Name, n.Bounds.W)
		}
		if n.Bounds.W < 79.5 {
			t.Errorf("tab %q width %.1f below the 80 floor", n.Name, n.Bounds.W)
		}
		if n.Bounds.H > tabStripHeight {
			t.Errorf("tab %q height %.1f exceeds the strip height %d", n.Name, n.Bounds.H, tabStripHeight)
		}
	}
	if diff := nodes[0].Bounds.W - nodes[1].Bounds.W; diff > 1 || diff < -1 {
		t.Errorf("tab widths differ by %.1f, want equal shares", diff)
	}
	// Two tabs at 1200px wide share (1200-232)/2 = 484 each, well past the
	// 220 cap: they must hold the cap rather than stretch.
	if nodes[0].Bounds.W != 220 {
		t.Errorf("two-tab width %.1f, want the 220 cap", nodes[0].Bounds.W)
	}
	for i, n := range nodes {
		meta := h.app.tabs[i].session.Meta()
		want := ""
		if meta.Location() != "" {
			want = meta.Location()
		}
		if n.Description != want {
			t.Errorf("tab %q tooltip = %q, want %q (the repository's location, empty for an empty tab)", n.Name, n.Description, want)
		}
	}
}
