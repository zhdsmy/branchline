package app

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// autoFetchMenuState reads the automatic-fetch inclusion of one remote of
// the open repository from the store, as the menu's check mark computes it.
func autoFetchMenuState(t *testing.T, h *testHarness, remote string) bool {
	t.Helper()
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatalf("repository %q missing from the store", id)
	}
	return meta.Local.AutoFetches(remote)
}

// openRemoteRowMenu right-clicks the remote row of the sidebar and fails the
// test when no menu opens.
func openRemoteRowMenu(t *testing.T, h *testHarness, remote string) {
	t.Helper()
	if err := h.ui.RightClick(remote); err != nil {
		t.Fatalf("right-click remote row %q: %v\ntexts=%q", remote, err, h.ui.Texts())
	}
	h.ui.Frame()
	if len(h.ui.Menu()) == 0 {
		t.Fatalf("no context menu on remote row %q; texts=%q", remote, h.ui.Texts())
	}
}

// automaticItem is the menu label of the remote's automatic fetch toggle.
func automaticItem(remote string) string {
	return "Fetch '" + remote + "' Automatically"
}

// assertAutomaticMenuItem fails unless the open menu holds the remote's
// automatic fetch toggle with exactly the wanted check mark.
func assertAutomaticMenuItem(t *testing.T, h *testHarness, remote string, checked bool) {
	t.Helper()
	item, ok := accessNamed(h.ui, automaticItem(remote), menuItemRoles...)
	if !ok {
		t.Fatalf("%q missing from the menu; texts=%q", automaticItem(remote), h.ui.Texts())
	}
	if item.Checked != checked {
		t.Fatalf("%q Checked = %v, want %v", automaticItem(remote), item.Checked, checked)
	}
}

// The remote row's context menu carries the automatic fetch toggle beneath
// the fetch entry: checked while the remote is included, and choosing it
// writes the exclusion into the repository's settings — and choosing it
// again takes the exclusion back. The toggle answers to the store, so the
// check mark and the saved preference never disagree, and it toggles with
// the global master switch off exactly as it does with it on: the exclusion
// is a preference, not a fetch.
func TestAutoFetchRemoteMenuToggle(t *testing.T) {
	repo := newGitRepo(t, "af-menu-toggle")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newRefSortTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Included by default: the item carries its check mark.
	openRemoteRowMenu(t, h, "origin")
	assertAutomaticMenuItem(t, h, "origin", true)

	// Choosing it writes the exclusion into the repository's settings.
	if err := h.ui.ChooseMenuItem(automaticItem("origin")); err != nil {
		t.Fatalf("choose the automatic fetch toggle: %v", err)
	}
	h.ui.Frame()
	if autoFetchMenuState(t, h, "origin") {
		t.Fatal("choosing the checked toggle did not exclude origin in the store")
	}

	// The menu reopened reads the exclusion back: the check mark is gone.
	openRemoteRowMenu(t, h, "origin")
	assertAutomaticMenuItem(t, h, "origin", false)

	// Choosing it again re-includes the remote.
	if err := h.ui.ChooseMenuItem(automaticItem("origin")); err != nil {
		t.Fatalf("choose the automatic fetch toggle again: %v", err)
	}
	h.ui.Frame()
	if !autoFetchMenuState(t, h, "origin") {
		t.Fatal("choosing the unchecked toggle did not re-include origin in the store")
	}
	openRemoteRowMenu(t, h, "origin")
	assertAutomaticMenuItem(t, h, "origin", true)
	h.ui.CloseMenu()
	h.ui.Frame()

	// The global master switch off changes nothing about the toggle: the
	// exclusion still writes and reads back.
	prefs := h.store.Settings()
	prefs.AutoFetch = false
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("disable automatic fetching: %v", err)
	}
	openRemoteRowMenu(t, h, "origin")
	assertAutomaticMenuItem(t, h, "origin", true)
	if err := h.ui.ChooseMenuItem(automaticItem("origin")); err != nil {
		t.Fatalf("choose the toggle with the master switch off: %v", err)
	}
	h.ui.Frame()
	if autoFetchMenuState(t, h, "origin") {
		t.Fatal("choosing the toggle with the master switch off did not write the exclusion")
	}
	openRemoteRowMenu(t, h, "origin")
	assertAutomaticMenuItem(t, h, "origin", false)
	h.ui.CloseMenu()
}

// The exclusion the menu writes survives in the store file itself: a store
// reopened from disk reads the same NoAutoFetch list back.
func TestAutoFetchRemoteMenuTogglePersists(t *testing.T) {
	repo := newGitRepo(t, "af-menu-persist")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newRefSortTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openRemoteRowMenu(t, h, "origin")
	if err := h.ui.ChooseMenuItem(automaticItem("origin")); err != nil {
		t.Fatalf("choose the automatic fetch toggle: %v", err)
	}
	h.ui.Frame()

	reopened, err := store.Open(h.store.Path())
	if err != nil {
		t.Fatalf("reopen the store: %v", err)
	}
	meta, ok := reopened.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("the repository is missing from the reopened store")
	}
	if meta.Local.AutoFetches("origin") {
		t.Fatal("the reopened store does not carry the exclusion of origin")
	}
}
