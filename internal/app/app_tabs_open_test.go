package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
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

// TestRepoTabOpenAlreadyOpenInsideRunInTabSwitchesCleanly triggers an
// openWorktree completion from background tab 0 while tab 1 is active and
// tab 2 already holds the target worktree: openRepo runs inside runInTab
// and must defer switching to tab 2 rather than calling switchTab mid-swap
// and corrupting the session invariant.
func TestRepoTabOpenAlreadyOpenInsideRunInTabSwitchesCleanly(t *testing.T) {
	repoMain, linked := worktreeFixture(t, "open-swap-main", "linked", "topic")
	repoOther := newGitRepo(t, "open-swap-other")
	repoOther.CommitFile("o.txt", "one\n", "commit other")

	h := newTestApp(t)
	h.openRepo(repoMain.StoreRepo())
	h.drain()
	sessMain := h.app.session

	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(repoOther.StoreRepo())
	h.drain()
	sessOther := h.app.session

	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(store.Repo{Kind: store.Local, Path: linked, Name: "linked"})
	h.drain()
	sessLinked := h.app.session

	// Return to tab 0 (repoMain), open the linked worktree's context menu,
	// pause workers, and click Open so the session.Read runs in background.
	h.app.switchTab(0)
	h.drain()
	menu := openWorktreeMenu(t, h, linked)
	h.queue.PauseWorkers()
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on worktree: %v; menu=%q", err, menu)
	}
	w := h.queue.WaitWorker(t)

	// Switch to tab 1 before the worktree resolution completes in tab 0.
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if len(h.app.tabs) != 3 {
		t.Fatalf("tabs = %d, want 3", len(h.app.tabs))
	}
	if h.app.activeTab != 2 {
		t.Fatalf("activeTab = %d, want 2 (the tab already holding the worktree)", h.app.activeTab)
	}
	if h.app.session != sessLinked {
		t.Fatalf("active session = %p, want linked tab's %p", h.app.session, sessLinked)
	}
	if h.app.tabs[0].session != sessMain || h.app.tabs[1].session != sessOther || h.app.tabs[2].session != sessLinked {
		t.Fatal("tab sessions no longer match their tabs")
	}
	// Verify the session invariant still holds by invoking runInTab on tab 0.
	ran := false
	h.app.runInTab(h.app.tabs[0], func() {
		ran = h.app.session == sessMain
	})
	if !ran {
		t.Fatal("runInTab on tab 0 did not see tab 0's session after deferred switch")
	}
	if h.app.session != sessLinked || h.app.activeTab != 2 {
		t.Fatal("runInTab did not restore tab 2 afterwards")
	}
}
