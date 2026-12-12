package app

import "testing"

func TestRepoTabDraftSurvivesReplacement(t *testing.T) {
	h := newTestApp(t)
	first := newGitRepo(t, "first")
	first.CommitFile("a", "a", "initial")
	second := newGitRepo(t, "second")
	second.CommitFile("b", "b", "other")
	saved := h.openRepo(first.StoreRepo())
	h.drain()
	next, err := h.store.Add(second.StoreRepo())
	if err != nil {
		t.Fatal(err)
	}
	typeCommitMessage(t, h, "keep this")
	openSwitcherPopup(t, h)
	clickSwitcherRepoRow(t, h, next.Name)
	h.drain()
	if len(h.app.tabs) != 2 || h.app.activeRepoID() != next.ID || h.app.changesView.message != "" {
		t.Fatal("expected a separate repository tab with a clean editor")
	}
	h.app.switchRepoByID(saved.ID)
	h.drain()
	if h.app.changesView.message != "keep this" {
		t.Fatal("lost original draft")
	}
	for len(h.app.tabs) < maxTabs {
		h.app.addTab()
	}
	third, err := h.store.Add(newGitRepo(t, "third").StoreRepo())
	if err != nil {
		t.Fatal(err)
	}
	h.app.switchRepoByID(third.ID)
	if h.app.activeRepoID() != saved.ID || h.app.changesView.message != "keep this" || h.app.toast != tabLimitToast {
		t.Fatal("full strip did not protect the draft")
	}
}

func TestRepoTabRemoveBackgroundDraft(t *testing.T) {
	h, _ := threeTabHarness(t)
	id := h.app.activeRepoID()
	typeCommitMessage(t, h, "keep this")
	h.app.switchTab(0)
	h.drain()
	for _, action := range []string{"Cancel", "Remove from List"} {
		openSwitcherPopup(t, h)
		if err := h.ui.Click("Remove close-beta"); err != nil {
			t.Fatal(err)
		}
		h.drain()
		if _, ok := h.store.Get(id); !ok || len(h.app.tabs) != 3 || !h.ui.HasText("Remove Repository from List?") {
			t.Fatal("removed the repository before confirmation")
		}
		if err := h.ui.Click(action); err != nil {
			t.Fatal(err)
		}
		h.drain()
		_, present := h.store.Get(id)
		if action == "Cancel" {
			if !present || len(h.app.tabs) != 3 || h.app.tabs[1].ui.changesView.message != "keep this" {
				t.Fatal("cancel lost repository or draft")
			}
		} else if present || len(h.app.tabs) != 2 || h.app.activeTab != 0 {
			t.Fatal("confirm should remove only the background repository")
		}
	}
}
