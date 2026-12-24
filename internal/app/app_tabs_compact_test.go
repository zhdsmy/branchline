package app

import (
	"fmt"
	"testing"
)

func TestRepoTabCompactStrip(t *testing.T) {
	h := newTestApp(t)
	for i := range maxTabs {
		if i > 0 {
			h.app.newTab()
		}
		h.openRepo(newGitRepo(t, fmt.Sprintf("repository-%d", i)).StoreRepo())
		h.drain()
	}
	for _, width := range []int{1180, 1024, 880} {
		h.ui.SetSize(width, 580)
		h.ui.Frame()
		tabs := tabStripNodes(t, h)
		if len(tabs) != maxTabs || !tabs[maxTabs-1].Selected {
			t.Fatal("expected the last of ten tabs selected")
		}
		for _, n := range tabs {
			b := n.Bounds
			if b.W <= 0 || b.X < sidebarWidth || b.X+b.W > float32(width) || n.Selected && b.W < tabWidthMin {
				t.Fatalf("%d: clipped %q: %+v", width, n.Name, b)
			}
		}
		if b, ok := h.ui.Find("Close Tab 'repository-9'"); !ok || b.W < 19 || b.X+b.W > float32(width) {
			t.Fatalf("%d: close button clipped", width)
		}
	}
	if err := h.ui.Click("All Tabs"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("repository-1"); err != nil {
		t.Fatal(err)
	}
	h.drain()
	if h.app.activeTab != 1 {
		t.Fatalf("menu selected tab %d", h.app.activeTab)
	}
}

func TestRepoTabDuplicateTitles(t *testing.T) {
	h := newTestApp(t)
	for i, dir := range []string{"one", "two"} {
		r := newGitRepo(t, dir)
		r.CommitFile("a", "a", "first")
		meta := r.StoreRepo()
		meta.Name = "project"
		if i > 0 {
			h.app.newTab()
		}
		h.openRepo(meta)
		h.drain()
	}
	first, second := h.app.tabTitle(h.app.tabs[0]), h.app.tabTitle(h.app.tabs[1])
	if first == second {
		t.Fatal("identical titles")
	}
	typeCommitMessage(t, h, "draft")
	h.app.switchTab(0)
	h.drain()
	h.app.requestCloseTab(1)
	h.ui.Frame()
	if !h.ui.HasText("The commit message you typed in '" + second + "' will be lost.") {
		t.Fatal("close dialog does not identify the background tab")
	}
}
