package app

// End-to-end tests of the File menu's Open Recent submenu: it lists exactly
// the repositories the Dock menu lists — same order, same cap, same
// disambiguation, same skipping of never-opened entries — choosing an item
// switches to the repository through the same path a Dock choice takes, and
// the items follow the menu bar's dialog gate. The submenu is dynamic, so
// the menu bar rebuilds when the repository list's revision moves, exactly
// as it does for the settings.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// openRecentSubmenuItems returns the items of the File menu's Open Recent
// submenu as the given menu bar holds them.
func openRecentSubmenuItems(t *testing.T, bar *mygo.Menu) []*mygo.MenuItem {
	t.Helper()
	parent := bar.ItemByID(menuIDOpenRecent)
	if parent == nil {
		t.Fatal("no Open Recent item in the menu bar")
	}
	if len(parent.Submenu) == 0 {
		t.Fatal("the Open Recent item has no submenu")
	}
	return parent.Submenu
}

// openRecentLabels is the labels of the Open Recent submenu's items.
func openRecentLabels(t *testing.T, bar *mygo.Menu) []string {
	t.Helper()
	var out []string
	for _, it := range openRecentSubmenuItems(t, bar) {
		out = append(out, it.Label)
	}
	return out
}

// The Open Recent submenu lists exactly the repositories the Dock menu
// lists, in the same order and with the same labels: the cap of ten leaves
// the oldest of eleven out in both, two repositories sharing one name carry
// their location in both, the SSH repository lists in both, and the
// scanned-in repository that was never opened is skipped in both.
func TestOpenRecentMatchesDockMenu(t *testing.T) {
	h := newTestApp(t)
	pathA := filepath.Join(t.TempDir(), "proj")
	pathB := filepath.Join(t.TempDir(), "proj")
	// Seeding order is oldest first: the scanned entry never opens, so it
	// lands nowhere, and the oldest opened repository drops out of the cap.
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "n00"), Name: "n00"})
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: pathA, Name: "proj"})
	for _, name := range []string{"n02", "n03", "n04", "n05", "n06", "n07", "n08"} {
		seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), name), Name: name})
	}
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: pathB, Name: "proj"})
	remote, err := store.ParseAddress("ssh://tester@example.com:2222/srv/remote-proj")
	if err != nil {
		t.Fatalf("parse SSH address: %v", err)
	}
	remote.Name = "remote-proj"
	seedDockRepo(t, h, remote)
	if _, err := h.store.AddRepos([]store.Repo{{Kind: store.Local, Path: filepath.Join(t.TempDir(), "scan-never"), Name: "scan-never"}}); err != nil {
		t.Fatalf("seed scanned repository: %v", err)
	}

	rec := installDockMenuSink(t, h)
	dockLabels := rec.labels()
	if len(dockLabels) != 10 {
		t.Fatalf("the fixture's dock menu holds %d items, want exactly the cap of 10 — the comparison would not exercise the cap: %v", len(dockLabels), dockLabels)
	}
	suffixed := 0
	for _, l := range dockLabels {
		if strings.Contains(l, " — ") {
			suffixed++
		}
	}
	if suffixed != 2 {
		t.Fatalf("the fixture's dock menu holds %d location-suffixed labels, want the two same-name entries — the comparison would not exercise the disambiguation: %v", suffixed, dockLabels)
	}
	// The pinned content, beyond the menu-to-menu comparison: the scanned-in
	// repository that was never opened lists in neither menu — a comparison
	// of two lists built by one shared function cannot see its inclusion.
	for _, l := range dockLabels {
		if l == "scan-never" {
			t.Fatalf("the never-opened scanned repository is in the dock menu: %v", dockLabels)
		}
	}

	bar := appMenuBar(func() *app { return h.app })
	submenuLabels := openRecentLabels(t, bar)
	if !equalStrings(submenuLabels, dockLabels) {
		t.Fatalf("Open Recent labels = %v, want exactly the dock menu's %v", submenuLabels, dockLabels)
	}
	for _, l := range submenuLabels {
		if l == "scan-never" {
			t.Fatalf("the never-opened scanned repository is in the Open Recent submenu: %v", submenuLabels)
		}
	}
}

// openRecentItem returns the submenu item of the ID, failing the test when
// the submenu does not carry it.
func openRecentItem(t *testing.T, bar *mygo.Menu, id string) *mygo.MenuItem {
	t.Helper()
	for _, it := range openRecentSubmenuItems(t, bar) {
		if it.ID == id {
			return it
		}
	}
	ids := []string{}
	for _, it := range openRecentSubmenuItems(t, bar) {
		ids = append(ids, it.ID)
	}
	t.Fatalf("no Open Recent item %q; ids=%q", id, ids)
	return nil
}

// clickOpenRecentItem chooses the item exactly as the native menu would:
// through its own Click handler.
func clickOpenRecentItem(t *testing.T, bar *mygo.Menu, id string) {
	t.Helper()
	it := openRecentItem(t, bar, id)
	if it.Click == nil {
		t.Fatalf("Open Recent item %q has no Click handler", id)
	}
	it.Click(it, nil)
}

// The Open Recent item sits in the File menu after Add SSH Repository… and
// before Scan for Repositories…, carries no accelerator and no Click of its
// own, and with no repository ever opened its submenu holds exactly one
// disabled placeholder without an ID or a Click handler.
func TestOpenRecentMenuShapeAndEmptyState(t *testing.T) {
	h := newTestApp(t)
	bar := appMenuBar(func() *app { return h.app })

	var fileMenu *mygo.MenuItem
	for _, it := range bar.Items() {
		if it.Label == "File" {
			fileMenu = it
		}
	}
	if fileMenu == nil {
		t.Fatal("no File menu in the menu bar")
	}
	sshIdx, recentIdx, scanIdx := -1, -1, -1
	for i, it := range fileMenu.Submenu {
		switch it.ID {
		case menuIDAddSSHRepository:
			sshIdx = i
		case menuIDOpenRecent:
			recentIdx = i
		case menuIDScanRepositories:
			scanIdx = i
		}
	}
	if sshIdx < 0 || scanIdx < 0 {
		t.Fatalf("File menu indexes ssh=%d scan=%d; the fixture is broken", sshIdx, scanIdx)
	}
	if recentIdx < 0 {
		t.Fatal("the File menu has no Open Recent item")
	}
	if recentIdx != sshIdx+1 || recentIdx != scanIdx-1 {
		t.Errorf("Open Recent at %d is not between Add SSH Repository… (%d) and Scan for Repositories… (%d)", recentIdx, sshIdx, scanIdx)
	}
	parent := fileMenu.Submenu[recentIdx]
	if parent.Label != "Open Recent" {
		t.Errorf("item label = %q, want Open Recent", parent.Label)
	}
	if parent.Accelerator != "" {
		t.Errorf("item accelerator = %q, want none", parent.Accelerator)
	}
	if parent.Click != nil {
		t.Error("the Open Recent item has a Click handler; submenus open, they never act")
	}
	if len(parent.Submenu) == 0 {
		t.Fatal("the Open Recent item has no submenu")
	}

	// Nothing was ever opened: exactly one disabled placeholder, no ID, no
	// Click — the menu's shape never depends on the list.
	items := openRecentSubmenuItems(t, bar)
	if len(items) != 1 {
		t.Fatalf("submenu without any opened repository holds %d items, want exactly the placeholder", len(items))
	}
	if items[0].Label != "No Recent Repositories" {
		t.Errorf("placeholder label = %q, want No Recent Repositories", items[0].Label)
	}
	if !items[0].Disabled {
		t.Error("the No Recent Repositories placeholder is enabled")
	}
	if items[0].ID != "" {
		t.Errorf("the placeholder carries ID %q, want none", items[0].ID)
	}
	if items[0].Click != nil {
		t.Error("the No Recent Repositories placeholder has a Click handler")
	}
}

// Every repository item of the submenu carries its open-recent ID — the
// shared prefix with the store ID after it — and a Click handler, and no two
// items share an ID.
func TestOpenRecentItemIDsAndClicks(t *testing.T) {
	h := newTestApp(t)
	alpha := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "id-alpha"), Name: "id-alpha"})
	beta := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "id-beta"), Name: "id-beta"})

	bar := appMenuBar(func() *app { return h.app })
	seen := map[string]bool{}
	for _, it := range openRecentSubmenuItems(t, bar) {
		if !strings.HasPrefix(it.ID, menuIDOpenRecentPrefix) {
			t.Errorf("item %q ID = %q, want the open-recent prefix", it.Label, it.ID)
		}
		if seen[it.ID] {
			t.Errorf("duplicate item ID %q", it.ID)
		}
		seen[it.ID] = true
		if it.Click == nil {
			t.Errorf("item %q has no Click handler", it.Label)
		}
	}
	openRecentItem(t, bar, menuIDOpenRecentPrefix+alpha.ID)
	openRecentItem(t, bar, menuIDOpenRecentPrefix+beta.ID)
}

// Choosing a repository from Open Recent switches the session to it,
// exactly as the Dock menu's choice does.
func TestOpenRecentClickSwitchesRepository(t *testing.T) {
	alpha := newGitRepo(t, "or-sw-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	beta := newGitRepo(t, "or-sw-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t)
	seedDockRepo(t, h, alpha.StoreRepo())
	betaSaved := seedDockRepo(t, h, beta.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()

	bar := appMenuBar(func() *app { return h.app })
	clickOpenRecentItem(t, bar, menuIDOpenRecentPrefix+betaSaved.ID)
	h.drain()

	if !h.app.session.HasRepo() {
		t.Fatal("no repository open after the Open Recent click")
	}
	if got := h.app.session.Meta().ID; got != betaSaved.ID {
		t.Fatalf("active after the click = %q, want or-sw-beta %q", got, betaSaved.ID)
	}
	if got := h.app.session.Snapshot().Status.Head; got != strings.TrimSpace(beta.Git("rev-parse", "HEAD")) {
		t.Fatalf("HEAD after the click = %q, want the beta tip", got)
	}
}

// Choosing the repository already open changes nothing: the session keeps
// the same repository and the same generation — no reload starts.
func TestOpenRecentClickCurrentIsNoOp(t *testing.T) {
	alpha := newGitRepo(t, "or-cur")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()
	gen := h.app.session.Generation()

	bar := appMenuBar(func() *app { return h.app })
	clickOpenRecentItem(t, bar, menuIDOpenRecentPrefix+alphaSaved.ID)
	h.drain()

	if got := h.app.session.Meta().ID; got != alphaSaved.ID {
		t.Fatalf("active after clicking the current repository = %q, want unchanged %q", got, alphaSaved.ID)
	}
	if got := h.app.session.Generation(); got != gen {
		t.Fatalf("the session generation moved to %d on a click of the current repository, want unchanged %d — a reload started", got, gen)
	}
}

// With a dialog open choosing a repository does not switch: the session
// stays where it is.
func TestOpenRecentClickWithDialogDoesNotSwitch(t *testing.T) {
	alpha := newGitRepo(t, "or-dlg-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	beta := newGitRepo(t, "or-dlg-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t)
	seedDockRepo(t, h, alpha.StoreRepo())
	betaSaved := seedDockRepo(t, h, beta.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()

	// Open a real dialog: the not-a-git notice of a dropped folder.
	if !h.ui.DropFiles(dropCenterX, dropCenterY, t.TempDir()) {
		t.Fatal("setup: the window did not take the non-git folder")
	}
	h.drain()
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("setup: the not-a-git notice did not open; texts=%q", h.ui.Texts())
	}
	h.ui.Frame()

	bar := appMenuBar(func() *app { return h.app })
	clickOpenRecentItem(t, bar, menuIDOpenRecentPrefix+betaSaved.ID)
	h.drain()

	if got := h.app.session.Meta().Name; got != "or-dlg-alpha" {
		t.Fatalf("the session switched to %q despite the open dialog, want or-dlg-alpha", got)
	}
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("the dialog closed during the click; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Close")
	h.ui.Frame()
}

// Choosing the item of a repository that left the list after the menu was
// built answers with the no-longer-listed toast and changes nothing.
func TestOpenRecentClickMissingRepoToasts(t *testing.T) {
	alpha := newGitRepo(t, "or-miss")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())

	bar := appMenuBar(func() *app { return h.app })
	it := openRecentItem(t, bar, menuIDOpenRecentPrefix+alphaSaved.ID)
	if err := h.store.Remove(alphaSaved.ID); err != nil {
		t.Fatalf("remove or-miss: %v", err)
	}

	// The stale item is the one the user can still choose while the menu
	// is open; its click must not open anything.
	it.Click(it, nil)
	h.ui.Frame()

	if !h.ui.HasText("This repository is no longer in the list.") {
		t.Fatalf("no-longer-listed toast missing; texts=%q", h.ui.Texts())
	}
	if h.app.session.HasRepo() {
		t.Fatal("a repository opened from the stale Open Recent item")
	}
}

// Every repository item of the submenu joins the enabled-state table the
// dialog gate reads, with the enabled state true before the gate: a test
// building the bar against a seeded store finds each item's ID in
// menuBarEnabledStates, so a frame drawing a dialog can grey it.
func TestOpenRecentItemsJoinManagedSet(t *testing.T) {
	h := newTestApp(t)
	alpha := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "mg-alpha"), Name: "mg-alpha"})
	beta := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "mg-beta"), Name: "mg-beta"})
	installMenuBar(h)

	states := h.app.menuBarEnabledStates()
	for _, r := range []store.Repo{alpha, beta} {
		id := menuIDOpenRecentPrefix + r.ID
		if state, ok := states[id]; !ok {
			t.Errorf("item %q is no entry of menuBarEnabledStates; a dialog cannot gate it", id)
		} else if !state {
			t.Errorf("item %q state = false in menuBarEnabledStates, want true before the dialog gate", id)
		}
	}
	// The placeholder item carries no ID and no Click, so nothing about it
	// enters the table; with items present the table covers them alone.
	for id := range states {
		if strings.HasPrefix(id, menuIDOpenRecentPrefix) && id != menuIDOpenRecentPrefix+alpha.ID && id != menuIDOpenRecentPrefix+beta.ID {
			t.Errorf("menuBarEnabledStates holds the unknown open-recent item %q", id)
		}
	}
}

// A dialog of the main window disables every repository item of the
// submenu, closing the dialog enables them again, and each transition
// applies exactly one SetEnabled per item — quiet frames apply nothing.
func TestOpenRecentEnabledFollowsDialogGate(t *testing.T) {
	alpha := newGitRepo(t, "or-gate-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())
	beta := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "or-gate-beta"), Name: "or-gate-beta"})
	rig := installMenuBar(h)
	h.openRepo(alpha.StoreRepo())
	h.drain()

	ids := []string{menuIDOpenRecentPrefix + beta.ID, menuIDOpenRecentPrefix + alphaSaved.ID}
	for _, id := range ids {
		if state, applied := rig.states[id]; !applied {
			t.Fatalf("item %q was never synced to the menu; the test proves nothing", id)
		} else if !state {
			t.Fatalf("item %q not enabled without a dialog; the cycle counts would not flip it", id)
		}
	}

	// Open the not-a-git notice of a dropped folder: a dialog the window
	// itself opens.
	rig.resetCounters()
	if !h.ui.DropFiles(dropCenterX, dropCenterY, t.TempDir()) {
		t.Fatal("setup: the window did not take the non-git folder")
	}
	h.drain()
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("setup: the not-a-git notice did not open; texts=%q", h.ui.Texts())
	}
	for _, id := range ids {
		if rig.states[id] {
			t.Errorf("item %q enabled with a dialog open", id)
		}
		if rig.applied[id] != 1 {
			t.Errorf("opening the dialog applied item %q %d time(s), want exactly 1", id, rig.applied[id])
		}
	}

	rig.resetCounters()
	h.ui.Frame()
	if n := rig.totalApplications(); n != 0 {
		t.Fatalf("a quiet frame with the dialog open applied the enabled state %d time(s), want 0", n)
	}

	rig.resetCounters()
	mustClick(t, h, "Close")
	h.ui.Frame()
	for _, id := range ids {
		if !rig.states[id] {
			t.Errorf("item %q not enabled again after the dialog closed", id)
		}
		if rig.applied[id] != 1 {
			t.Errorf("closing the dialog applied item %q %d time(s), want exactly 1", id, rig.applied[id])
		}
	}

	rig.resetCounters()
	h.ui.Frame()
	if n := rig.totalApplications(); n != 0 {
		t.Fatalf("a quiet frame after the dialog closed applied the enabled state %d time(s), want 0", n)
	}

	// Turning the session busy leaves Open Recent enabled and applies nothing
	// to its items: only the dialog gate greys them.
	rig.resetCounters()
	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	h.ui.Frame()
	for _, id := range ids {
		if !rig.states[id] {
			t.Errorf("item %q disabled while the session is busy", id)
		}
		if rig.applied[id] != 0 {
			t.Errorf("busy transition applied item %q %d time(s), want 0", id, rig.applied[id])
		}
	}
	h.app.session.busy = false
	h.app.session.busyLabel = ""
}

// A click resolving to no app — the getter answers nil before startup
// assigns it — does nothing.
func TestOpenRecentClickNilAppIsNoOp(t *testing.T) {
	h := newTestApp(t)
	alpha := newGitRepo(t, "or-nil")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()
	gen := h.app.session.Generation()

	// The menu builds while the app resolves, then the getter turns nil —
	// the startup ordering the nil case stands for.
	useApp := true
	bar := appMenuBar(func() *app {
		if useApp {
			return h.app
		}
		return nil
	})
	useApp = false
	clickOpenRecentItem(t, bar, menuIDOpenRecentPrefix+alphaSaved.ID)
	h.ui.Frame()

	if !h.app.session.HasRepo() {
		t.Fatal("the nil-app click closed the repository")
	}
	if got := h.app.session.Generation(); got != gen {
		t.Fatalf("the session generation moved to %d on the nil-app click, want unchanged %d", got, gen)
	}
}

// The menu bar rebuilds when the repository list's revision moves: opening
// another repository rebuilds it exactly once with the newly opened
// repository first in Open Recent, quiet frames rebuild nothing, and a
// settings write rebuilds it exactly as before.
func TestOpenRecentMenuRebuildsOnRepoRev(t *testing.T) {
	alpha := newGitRepo(t, "or-rebuild-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	beta := newGitRepo(t, "or-rebuild-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())
	betaSaved := seedDockRepo(t, h, beta.StoreRepo())
	installMenuBar(h)
	rec := installMenuBarRecorder(h)
	if rec.calls != 1 {
		t.Fatalf("the first frame installed the menu bar %d time(s), want exactly 1", rec.calls)
	}
	if got := openRecentLabels(t, h.app.menubar); len(got) == 0 || got[0] != "or-rebuild-beta" {
		t.Fatalf("initial Open Recent labels = %v, want or-rebuild-beta first", got)
	}
	openRecentItem(t, h.app.menubar, menuIDOpenRecentPrefix+betaSaved.ID)

	// Quiet frames rebuild nothing.
	for i := 0; i < 5; i++ {
		h.ui.Frame()
	}
	if rec.calls != 1 {
		t.Fatalf("five quiet frames rebuilt the menu bar: sink calls = %d, want unchanged 1", rec.calls)
	}

	// Opening the older repository moves it first in the store and rebuilds
	// the menu bar exactly once: the rebuilt submenu shows it first.
	h.openRepo(alpha.StoreRepo())
	h.drain()
	if rec.calls != 2 {
		t.Fatalf("opening another repository rebuilt the menu bar %d time(s), want exactly 2 in total", rec.calls)
	}
	if got := openRecentLabels(t, h.app.menubar); len(got) == 0 || got[0] != "or-rebuild-alpha" {
		t.Fatalf("after opening or-rebuild-alpha the Open Recent labels = %v, want or-rebuild-alpha first", got)
	}
	if it := openRecentItem(t, h.app.menubar, menuIDOpenRecentPrefix+alphaSaved.ID); it.Click == nil {
		t.Fatal("the rebuilt item of the newly opened repository has no Click handler")
	}

	// More quiet frames rebuild nothing.
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	if rec.calls != 2 {
		t.Fatalf("quiet frames after the switch rebuilt the menu bar: sink calls = %d, want unchanged 2", rec.calls)
	}

	// A settings write rebuilds exactly as before the Open Recent submenu
	// existed, once per frame the revision moved in.
	prefs := h.store.Settings()
	prefs.CompactLabels = false
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	h.ui.Frame()
	if rec.calls != 3 {
		t.Fatalf("a settings write rebuilt the menu bar %d time(s), want exactly 3 in total", rec.calls)
	}

	// Quiet frames again rebuild nothing.
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	if rec.calls != 3 {
		t.Fatalf("quiet frames after the settings write rebuilt the menu bar: sink calls = %d, want unchanged 3", rec.calls)
	}
}

// A repository scanned in but never opened lists in neither menu: the skip
// is part of the shared list, not a side effect of the cap. The fixture is
// small enough that the entry would show inside the cap if the skip were
// missing.
func TestOpenRecentSkipsNeverOpened(t *testing.T) {
	h := newTestApp(t)
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "skip-opened"), Name: "skip-opened"})
	if _, err := h.store.AddRepos([]store.Repo{{Kind: store.Local, Path: filepath.Join(t.TempDir(), "skip-scan"), Name: "skip-scan"}}); err != nil {
		t.Fatalf("seed scanned repository: %v", err)
	}

	bar := appMenuBar(func() *app { return h.app })
	labels := openRecentLabels(t, bar)
	if !equalStrings(labels, []string{"skip-opened"}) {
		t.Fatalf("Open Recent labels = %v, want exactly [skip-opened] — the scanned-in repository must not list", labels)
	}
	for _, l := range labels {
		if l == "skip-scan" {
			t.Fatalf("the never-opened scanned repository is in the Open Recent submenu: %v", labels)
		}
	}
}

// Store saves that advance ReposRev without changing the Open Recent list —
// appearance writes and scanning in never-opened repositories — do not
// rebuild the menu bar and still advance the recorded revision so the next
// frame stays allocation-free. Renaming a listed repository changes its label
// and rebuilds the menu bar exactly once with the updated text (including
// location disambiguation when two names collide).
func TestOpenRecentMenuRebuildsOnRenameAndSkipsUnchangedWrites(t *testing.T) {
	h := newTestApp(t)
	pathAlpha := filepath.Join(t.TempDir(), "or-ren-alpha")
	pathBeta := filepath.Join(t.TempDir(), "or-ren-beta")
	alpha := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: pathAlpha, Name: "or-ren-alpha"})
	beta := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: pathBeta, Name: "or-ren-beta"})
	installMenuBar(h)
	rec := installMenuBarRecorder(h)
	if rec.calls != 1 {
		t.Fatalf("the first frame installed the menu bar %d time(s), want exactly 1", rec.calls)
	}

	// An appearance write advances ReposRev without changing Open Recent:
	// no rebuild happens, and subsequent frames allocate nothing.
	revBefore := h.store.ReposRev()
	if err := h.store.SetAppearance("dark"); err != nil {
		t.Fatalf("set appearance: %v", err)
	}
	if h.store.ReposRev() == revBefore {
		t.Fatal("SetAppearance did not advance ReposRev; the negative control proves nothing")
	}
	h.ui.Frame()
	if rec.calls != 1 {
		t.Fatalf("appearance write rebuilt the menu bar: sink calls = %d, want unchanged 1", rec.calls)
	}
	if allocs := testing.AllocsPerRun(50, h.app.syncMenuBarRebuild); allocs != 0 {
		t.Fatalf("syncMenuBarRebuild after an unchanged ReposRev write allocates %.2f, want 0", allocs)
	}

	// Scanning in a never-opened repository also leaves Open Recent
	// unchanged, so the menu bar does not rebuild.
	if _, err := h.store.AddRepos([]store.Repo{{Kind: store.Local, Path: filepath.Join(t.TempDir(), "or-ren-scan"), Name: "or-ren-scan"}}); err != nil {
		t.Fatalf("seed scanned repository: %v", err)
	}
	h.ui.Frame()
	if rec.calls != 1 {
		t.Fatalf("adding a never-opened repository rebuilt the menu bar: sink calls = %d, want unchanged 1", rec.calls)
	}

	// Renaming a listed repository changes its label and rebuilds once.
	if err := h.store.Rename(beta.ID, "or-ren-renamed"); err != nil {
		t.Fatalf("rename beta: %v", err)
	}
	h.ui.Frame()
	if rec.calls != 2 {
		t.Fatalf("renaming a listed repository rebuilt the menu bar %d time(s), want exactly 2 in total", rec.calls)
	}
	wantLabels := []string{"or-ren-renamed", "or-ren-alpha"}
	if got := openRecentLabels(t, h.app.menubar); !equalStrings(got, wantLabels) {
		t.Fatalf("Open Recent labels after rename = %v, want %v", got, wantLabels)
	}

	// Quiet frames after the rename rebuild nothing.
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	if rec.calls != 2 {
		t.Fatalf("quiet frames after rename rebuilt the menu bar: sink calls = %d, want unchanged 2", rec.calls)
	}

	// Renaming alpha to match beta triggers disambiguation on both entries
	// and rebuilds once with both locations shown.
	if err := h.store.Rename(alpha.ID, "or-ren-renamed"); err != nil {
		t.Fatalf("rename alpha to collide: %v", err)
	}
	h.ui.Frame()
	if rec.calls != 3 {
		t.Fatalf("colliding rename rebuilt the menu bar %d time(s), want exactly 3 in total", rec.calls)
	}
	wantCollided := []string{"or-ren-renamed — " + pathBeta, "or-ren-renamed — " + pathAlpha}
	if got := openRecentLabels(t, h.app.menubar); !equalStrings(got, wantCollided) {
		t.Fatalf("Open Recent labels after colliding rename = %v, want %v", got, wantCollided)
	}
}
