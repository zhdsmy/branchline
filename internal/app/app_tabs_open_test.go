package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// clickSwitcherRepoRow clicks the repository row named name of the open
// switcher popup. The strip's tabs carry the same names as text, so a
// plain text click could hit a tab instead: the row is the button whose
// accessible name is exactly the repository's.
func clickSwitcherRepoRow(t *testing.T, h *testHarness, name string) {
	t.Helper()
	for _, n := range h.ui.AccessAll() {
		if n.Role == ui.RoleButton && n.Name == name {
			h.ui.ClickAt(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
			h.ui.Frame()
			return
		}
	}
	t.Fatalf("no repository row button named %q in the open popup; texts=%q", name, h.ui.Texts())
}

// TestRepoTabOpenAlreadyOpenSwitchesTab drives the Repository Switcher of
// tab B onto the repository tab A already holds: instead of reopening it in
// place — two tabs on one repository — the window switches to the tab that
// has it, runs not a single git command for it, and the tab count stays.
func TestRepoTabOpenAlreadyOpenSwitchesTab(t *testing.T) {
	repoA := newGitRepo(t, "open-again-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "open-again-b")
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
	if len(h.app.tabs) != 2 || h.app.activeTab != 1 {
		t.Fatalf("fixture: tabs = %d active %d, want 2 tabs with the second active", len(h.app.tabs), h.app.activeTab)
	}

	countingA := &countingExecutor{real: sessA.Repo().Exec}
	sessA.Repo().Exec = countingA
	countingB := &countingExecutor{real: sessB.Repo().Exec}
	sessB.Repo().Exec = countingB
	t.Cleanup(func() {
		sessA.Repo().Exec = countingA.real
		sessB.Repo().Exec = countingB.real
	})

	// The real switcher path: open the popup of tab B and click the row of
	// the repository tab A already holds.
	openSwitcherPopup(t, h)
	clickSwitcherRepoRow(t, h, savedA.Name)
	h.drain()

	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after opening an already-open repository = %d, want 2: the repository must never occupy two tabs", len(h.app.tabs))
	}
	if h.app.activeTab != 0 {
		t.Fatalf("activeTab after opening the already-open repository = %d, want 0 — the tab that holds it", h.app.activeTab)
	}
	if h.app.session != sessA {
		t.Fatalf("session after the switch = %p, want tab A's own %p: nothing reopened", h.app.session, sessA)
	}
	if countingA.reads != 0 || countingB.reads != 0 {
		t.Fatalf("switching to the already-open repository ran git commands: tab A %d, tab B %d, want 0 — the tab already holds the loaded repository", countingA.reads, countingB.reads)
	}
	if h.app.session.Meta().ID != savedA.ID {
		t.Fatalf("active repository = %q, want %q", h.app.session.Meta().ID, savedA.ID)
	}
}

// TestRepoTabOpenOtherRepoInPlace keeps the in-place behavior for a
// repository no tab holds: opening it inside the current tab replaces that
// tab's repository exactly as before, without touching the other tab.
func TestRepoTabOpenOtherRepoInPlace(t *testing.T) {
	repoA := newGitRepo(t, "open-place-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "open-place-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	repoC := newGitRepo(t, "open-place-c")
	repoC.CommitFile("c.txt", "one\n", "commit c1")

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

	savedC, err := h.store.Add(repoC.StoreRepo())
	if err != nil {
		t.Fatalf("add third repository: %v", err)
	}
	h.ui.Frame()
	openSwitcherPopup(t, h)
	clickSwitcherRepoRow(t, h, savedC.Name)
	h.drain()

	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after opening a fresh repository = %d, want 2", len(h.app.tabs))
	}
	if h.app.activeTab != 1 {
		t.Fatalf("activeTab = %d, want 1: opening a fresh repository stays in place", h.app.activeTab)
	}
	if h.app.session != sessB {
		t.Fatal("the second tab's session changed for an in-place open")
	}
	if h.app.session.Meta().ID != savedC.ID {
		t.Fatalf("the second tab holds %q, want %q opened in place", h.app.session.Meta().ID, savedC.ID)
	}
	if h.app.tabs[0].session != sessA || h.app.tabs[0].session.Meta().ID != savedA.ID {
		t.Fatal("tab A changed for tab B's in-place open")
	}
}
