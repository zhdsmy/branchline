package app

import (
	"testing"
)

// TestRepoTabInTabSkipsClosedTab pins inTab's drop: a live background tab
// runs fn with its own session swapped in and reports true, while a tab the
// user closed runs nothing and reports false.
func TestRepoTabInTabSkipsClosedTab(t *testing.T) {
	h := newTestApp(t)
	tabA := h.app.tabs[0]
	h.app.addTab()
	h.app.addTab()
	tabB, tabC := h.app.tabs[1], h.app.tabs[2]
	h.app.switchTab(1)

	var got *repoSession
	if !h.app.inTab(tabC, func() { got = h.app.session }) {
		t.Fatal("inTab reported false for a live background tab")
	}
	if got != tabC.session {
		t.Fatalf("inTab ran fn with session %p, want tab C's %p", got, tabC.session)
	}
	if h.app.session != tabB.session {
		t.Fatal("inTab lost the active tab's session afterwards")
	}

	h.app.closeTabAt(2)
	ran := false
	if h.app.inTab(tabC, func() { ran = true }) {
		t.Fatal("inTab reported true for a closed tab")
	}
	if ran {
		t.Fatal("inTab ran fn for a closed tab")
	}

	got = nil
	if !h.app.inTab(tabA, func() { got = h.app.session }) || got != tabA.session {
		t.Fatalf("inTab(tab A) ran with %p, want tab A's %p", got, tabA.session)
	}
}

// TestRepoTabCurrentTabInsideRunInTab pins currentTab's binding: outside a
// swap it is the active tab, inside runInTab it is the swapped-in tab even
// though activeTab still names another one.
func TestRepoTabCurrentTabInsideRunInTab(t *testing.T) {
	h := newTestApp(t)
	tabA := h.app.tabs[0]
	h.app.addTab()
	tabB := h.app.tabs[1]
	h.app.switchTab(1)

	if got := h.app.currentTab(); got != tabB {
		t.Fatalf("currentTab() = %p outside a swap, want the active tab B %p", got, tabB)
	}
	var inside *repoTab
	h.app.runInTab(tabA, func() { inside = h.app.currentTab() })
	if inside != tabA {
		t.Fatalf("currentTab() inside runInTab(tab A) = %p, want tab A %p (active tab B is %p)", inside, tabA, tabB)
	}
	if got := h.app.currentTab(); got != tabB {
		t.Fatalf("currentTab() after the swap = %p, want tab B %p", got, tabB)
	}

	var visited []*repoSession
	h.app.forEachSession(func(s *repoSession) { visited = append(visited, s) })
	if len(visited) != 2 || visited[0] != tabA.session || visited[1] != tabB.session {
		t.Fatalf("forEachSession visited %v, want both tabs' sessions [%p %p]", visited, tabA.session, tabB.session)
	}
}
