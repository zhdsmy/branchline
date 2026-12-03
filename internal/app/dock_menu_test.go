package app

// End-to-end tests of the Dock menu of recent repositories: the menu
// lists the most recently opened repositories in the store's own order,
// skipping entries that were never opened, caps at ten, disambiguates
// same-name repositories with their location, and rebuilds only when the
// store's revision moves. Choosing an item raises the window and switches
// to the repository — unless a dialog is open or the entry is gone.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// dockMenuRecorder is the test's Dock menu sink: it counts the rebuilds
// and keeps the last menu installed.
type dockMenuRecorder struct {
	calls int
	menu  *mygo.Menu
}

// installDockMenuSink points the app's Dock menu sink at a recorder and
// renders the frame that builds the first menu.
func installDockMenuSink(t *testing.T, h *testHarness) *dockMenuRecorder {
	t.Helper()
	rec := &dockMenuRecorder{}
	h.app.dockMenuSink = func(m *mygo.Menu) {
		rec.calls++
		rec.menu = m
	}
	h.ui.Frame()
	return rec
}

func (rec *dockMenuRecorder) labels() []string {
	if rec.menu == nil {
		return nil
	}
	var out []string
	for _, it := range rec.menu.Items() {
		out = append(out, it.Label)
	}
	return out
}

func (rec *dockMenuRecorder) ids() []string {
	if rec.menu == nil {
		return nil
	}
	var out []string
	for _, it := range rec.menu.Items() {
		out = append(out, it.ID)
	}
	return out
}

// seedDockRepo adds r to the harness store — which marks it opened now —
// and returns the saved entry with its ID.
func seedDockRepo(t *testing.T, h *testHarness, r store.Repo) store.Repo {
	t.Helper()
	saved, err := h.store.Add(r)
	if err != nil {
		t.Fatalf("seed store with %q: %v", r.Name, err)
	}
	return saved
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The Dock menu lists the repositories last opened first, in the store's
// own order, local and SSH alike, with one item per repository carrying
// its dock.repo ID, and skips entries that were scanned in but never
// opened.
func TestDockMenuListsRecentRepositories(t *testing.T) {
	h := newTestApp(t)
	// Seeding order is oldest first: each Add marks the entry opened at
	// that moment, so the SSH repository added last is the most recent.
	alpha := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "alpha"), Name: "alpha"})
	beta := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "beta"), Name: "beta"})
	remote, err := store.ParseAddress("ssh://tester@example.com:2222/srv/remote-proj")
	if err != nil {
		t.Fatalf("parse SSH address: %v", err)
	}
	remote.Name = "remote-proj"
	remote = seedDockRepo(t, h, remote)
	// A repository added by Scan for Repositories carries no opened time:
	// it was never opened, so the Dock menu must not list it.
	if _, err := h.store.AddRepos([]store.Repo{{Kind: store.Local, Path: filepath.Join(t.TempDir(), "scan-never"), Name: "scan-never"}}); err != nil {
		t.Fatalf("seed scanned repository: %v", err)
	}

	rec := installDockMenuSink(t, h)
	wantLabels := []string{"remote-proj", "beta", "alpha"}
	if got := rec.labels(); !equalStrings(got, wantLabels) {
		t.Fatalf("dock menu labels = %v, want %v", got, wantLabels)
	}
	wantIDs := []string{"dock.repo." + remote.ID, "dock.repo." + beta.ID, "dock.repo." + alpha.ID}
	if got := rec.ids(); !equalStrings(got, wantIDs) {
		t.Fatalf("dock menu ids = %v, want %v", got, wantIDs)
	}
	for _, it := range rec.menu.Items() {
		if it.Click == nil {
			t.Errorf("dock item %q has no Click handler", it.ID)
		}
	}
}

// Two repositories sharing one name both carry their location after the
// name; a uniquely named repository shows no suffix.
func TestDockMenuSameNameShowsLocation(t *testing.T) {
	h := newTestApp(t)
	pathA := filepath.Join(t.TempDir(), "proj")
	pathB := filepath.Join(t.TempDir(), "proj")
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: pathA, Name: "proj"})
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: pathB, Name: "proj"})
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "solo"), Name: "solo"})

	rec := installDockMenuSink(t, h)
	want := []string{"solo", "proj — " + pathB, "proj — " + pathA}
	if got := rec.labels(); !equalStrings(got, want) {
		t.Fatalf("dock menu labels = %v, want %v", got, want)
	}
}

// The menu caps at ten entries: with eleven opened repositories the one
// opened longest ago is left out.
func TestDockMenuCapsAtTen(t *testing.T) {
	h := newTestApp(t)
	repos := make([]store.Repo, 0, 11)
	for _, name := range []string{"r00", "r01", "r02", "r03", "r04", "r05", "r06", "r07", "r08", "r09", "r10"} {
		repos = append(repos, seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), name), Name: name}))
	}

	rec := installDockMenuSink(t, h)
	labels := rec.labels()
	if len(labels) != 10 {
		t.Fatalf("dock menu holds %d items, want the cap of 10: %v", len(labels), labels)
	}
	if labels[0] != "r10" {
		t.Fatalf("the newest repository r10 is not first: %v", labels)
	}
	for _, l := range labels {
		if l == "r00" {
			t.Fatalf("the oldest repository r00 is in the capped menu: %v", labels)
		}
	}
	if !strings.HasSuffix(rec.ids()[0], repos[10].ID) {
		t.Fatalf("first item id = %q, want dock.repo.%s", rec.ids()[0], repos[10].ID)
	}
}

// With no repository ever opened the menu is empty — present but without
// items — and scanned-in entries that were never opened keep it empty.
func TestDockMenuEmptyWithoutOpenedRepos(t *testing.T) {
	h := newTestApp(t)
	rec := installDockMenuSink(t, h)
	if rec.menu == nil {
		t.Fatal("no dock menu was installed at all")
	}
	if got := len(rec.menu.Items()); got != 0 {
		t.Fatalf("dock menu holds %d items without any repository, want an empty menu", got)
	}

	if _, err := h.store.AddRepos([]store.Repo{{Kind: store.Local, Path: filepath.Join(t.TempDir(), "scan-only"), Name: "scan-only"}}); err != nil {
		t.Fatalf("seed scanned repository: %v", err)
	}
	h.ui.Frame()
	if got := len(rec.menu.Items()); got != 0 {
		t.Fatalf("dock menu holds %d items with only a never-opened repository, want an empty menu", got)
	}
}

// Opening another repository rebuilds the menu with it first.
func TestDockMenuOpeningRepoMovesItFirst(t *testing.T) {
	alpha := newGitRepo(t, "dock-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: alpha.Path(), Name: "dock-alpha"})
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "dock-beta"), Name: "dock-beta"})

	rec := installDockMenuSink(t, h)
	if got := rec.labels(); !equalStrings(got, []string{"dock-beta", "dock-alpha"}) {
		t.Fatalf("initial labels = %v, want [dock-beta dock-alpha]", got)
	}

	h.openRepo(store.Repo{Kind: store.Local, Path: alpha.Path(), Name: "dock-alpha"})
	h.drain()
	if got := rec.labels(); !equalStrings(got, []string{"dock-alpha", "dock-beta"}) {
		t.Fatalf("after opening dock-alpha the labels = %v, want it first", got)
	}
	if rec.ids()[0] != "dock.repo."+alphaSaved.ID {
		t.Fatalf("first item id = %q, want dock.repo.%s", rec.ids()[0], alphaSaved.ID)
	}
}

// Removing a repository rebuilds the menu without it.
func TestDockMenuRemovalDropsEntry(t *testing.T) {
	h := newTestApp(t)
	seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "dock-stay"), Name: "dock-stay"})
	gone := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "dock-gone"), Name: "dock-gone"})

	rec := installDockMenuSink(t, h)
	if got := rec.labels(); !equalStrings(got, []string{"dock-gone", "dock-stay"}) {
		t.Fatalf("initial labels = %v, want [dock-gone dock-stay]", got)
	}

	if err := h.store.Remove(gone.ID); err != nil {
		t.Fatalf("remove dock-gone: %v", err)
	}
	h.ui.Frame()
	if got := rec.labels(); !equalStrings(got, []string{"dock-stay"}) {
		t.Fatalf("after removal the labels = %v, want only dock-stay", got)
	}
}

// clickDockItem chooses the item exactly as the Dock menu would: through
// its own Click handler.
func clickDockItem(t *testing.T, rec *dockMenuRecorder, id string) {
	t.Helper()
	it := rec.menu.ItemByID(id)
	if it == nil {
		t.Fatalf("no dock menu item %q; ids=%v", id, rec.ids())
	}
	if it.Click == nil {
		t.Fatalf("dock menu item %q has no Click handler", id)
	}
	it.Click(it, nil)
}

// Choosing a repository switches the session to it.
func TestDockMenuClickSwitchesRepository(t *testing.T) {
	alpha := newGitRepo(t, "dock-sw-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	beta := newGitRepo(t, "dock-sw-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())
	betaSaved := seedDockRepo(t, h, beta.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()
	if got := h.app.session.Meta().Name; got != "dock-sw-alpha" {
		t.Fatalf("active before the click = %q, want dock-sw-alpha", got)
	}

	rec := installDockMenuSink(t, h)
	clickDockItem(t, rec, "dock.repo."+betaSaved.ID)
	h.drain()

	if !h.app.session.HasRepo() {
		t.Fatal("no repository open after the dock click")
	}
	if got := h.app.session.Meta().ID; got != betaSaved.ID {
		t.Fatalf("active after the dock click = %q, want dock-sw-beta %q", got, betaSaved.ID)
	}
	if got := h.app.session.Snapshot().Status.Head; got != strings.TrimSpace(beta.Git("rev-parse", "HEAD")) {
		t.Fatalf("HEAD after the dock click = %q, want the beta tip", got)
	}
	// The switch touched the repository, so the menu rebuilds with it first.
	if got := rec.labels(); len(got) == 0 || got[0] != "dock-sw-beta" {
		t.Fatalf("after the switch the labels = %v, want dock-sw-beta first", got)
	}
	_ = alphaSaved
}

// Choosing the repository already open changes nothing: the session
// keeps the same repository and the same generation — no reload starts.
func TestDockMenuClickCurrentIsNoOp(t *testing.T) {
	alpha := newGitRepo(t, "dock-cur")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()
	gen := h.app.session.Generation()

	rec := installDockMenuSink(t, h)
	clickDockItem(t, rec, "dock.repo."+alphaSaved.ID)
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
func TestDockMenuClickWithDialogDoesNotSwitch(t *testing.T) {
	alpha := newGitRepo(t, "dock-dlg-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	beta := newGitRepo(t, "dock-dlg-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t)
	seedDockRepo(t, h, alpha.StoreRepo())
	betaSaved := seedDockRepo(t, h, beta.StoreRepo())
	h.openRepo(alpha.StoreRepo())
	h.drain()

	rec := installDockMenuSink(t, h)

	// Open a real dialog: the not-a-git notice of a dropped folder.
	if !h.ui.DropFiles(dropCenterX, dropCenterY, t.TempDir()) {
		t.Fatal("setup: the window did not take the non-git folder")
	}
	h.drain()
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("setup: the not-a-git notice did not open; texts=%q", h.ui.Texts())
	}
	h.ui.Frame()

	clickDockItem(t, rec, "dock.repo."+betaSaved.ID)
	h.drain()

	if got := h.app.session.Meta().Name; got != "dock-dlg-alpha" {
		t.Fatalf("the session switched to %q despite the open dialog, want dock-dlg-alpha", got)
	}
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("the dialog closed during the dock click; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Close")
	h.ui.Frame()
}

// Choosing the item of a repository that left the list after the menu
// was built answers with the no-longer-listed toast and changes nothing.
func TestDockMenuClickMissingRepoToasts(t *testing.T) {
	alpha := newGitRepo(t, "dock-miss")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	alphaSaved := seedDockRepo(t, h, alpha.StoreRepo())

	rec := installDockMenuSink(t, h)
	it := rec.menu.ItemByID("dock.repo." + alphaSaved.ID)
	if it == nil {
		t.Fatalf("no dock item for dock-miss; ids=%v", rec.ids())
	}
	if err := h.store.Remove(alphaSaved.ID); err != nil {
		t.Fatalf("remove dock-miss: %v", err)
	}
	h.ui.Frame()

	// The stale item is the one the user can still choose while the menu
	// is open; its click must not open anything.
	it.Click(it, nil)
	h.ui.Frame()

	if !h.ui.HasText("This repository is no longer in the list.") {
		t.Fatalf("no-longer-listed toast missing; texts=%q", h.ui.Texts())
	}
	if h.app.session.HasRepo() {
		t.Fatal("a repository opened from the stale dock item")
	}
}

// The menu rebuilds only when the store's revision moves: quiet frames
// leave the sink uncalled, and a touch rebuilding the order is what
// installs the menu again.
func TestDockMenuNoRebuildOnUnchangedRevision(t *testing.T) {
	h := newTestApp(t)
	alpha := seedDockRepo(t, h, store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "dock-rev"), Name: "dock-rev"})

	rec := installDockMenuSink(t, h)
	if rec.calls != 1 {
		t.Fatalf("the sink ran %d times installing the first menu, want exactly 1", rec.calls)
	}
	for i := 0; i < 5; i++ {
		h.ui.Frame()
	}
	if rec.calls != 1 {
		t.Fatalf("five quiet frames rebuilt the dock menu: the sink ran %d times, want unchanged 1", rec.calls)
	}

	if err := h.store.Touch(alpha.ID); err != nil {
		t.Fatalf("touch dock-rev: %v", err)
	}
	h.ui.Frame()
	if rec.calls != 2 {
		t.Fatalf("after the store's revision moved the sink ran %d times, want 2", rec.calls)
	}
}
