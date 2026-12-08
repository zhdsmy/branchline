package app

import (
	"testing"
)

// Show in History for a commit excluded by the single-branch History filter
// reports the filtered-history toast rather than the generic loaded-history
// copy, and succeeds once the branch filter is cleared.
func TestHistoryBranchFilterRevealNotFoundToast(t *testing.T) {
	repo := newGitRepo(t, "hf-branch-reveal")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CreateBranch("feature")
	repo.Checkout("feature")
	repo.CommitFile("feat.txt", "feat\n", "feature only work")
	repo.Checkout("main")
	mainOnlyHash := repo.CommitFile("main.txt", "main\n", "main only work")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Filter History to the feature branch via the sidebar branch menu so
	// only HistoryBranch() is active (neither Current Branch nor First Parent).
	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("setup: HistoryBranch = %q, want refs/heads/feature", got)
	}
	if h.app.session.HistoryCurrentBranch() || h.app.session.HistoryFirstParent() {
		t.Fatalf("setup: unexpected extra filters: currentBranch=%v firstParent=%v",
			h.app.session.HistoryCurrentBranch(), h.app.session.HistoryFirstParent())
	}

	openSearchView(t, h)
	submitSearchQuery(t, h, "main only")
	st := searchState(h)
	found := false
	for _, cm := range st.results {
		if cm.Hash == mainOnlyHash {
			found = true
		}
	}
	if !found {
		t.Fatalf("search results = %q, want main only work", searchResultSubjects(st))
	}
	if err := h.ui.Click(searchRowLabel(mainOnlyHash, "main only work")); err != nil {
		t.Fatalf("click main only result row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if err := h.ui.Click("Show in History"); err != nil {
		t.Fatalf("click Show in History: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.ui.Frame()
	h.drain()

	if !h.ui.HasText("Could not find the commit in the filtered history.") {
		t.Fatalf("missing the filtered-history toast; toast=%q texts=%q", h.app.toast, h.ui.Texts())
	}
	if h.ui.HasText("Could not find the commit in the loaded history.") {
		t.Fatalf("unfiltered not-found toast shown while single-branch filter is active; toast=%q", h.app.toast)
	}
	if h.app.historyView.sel == mainOnlyHash {
		t.Fatal("filtered-out commit was selected after all")
	}

	// Clearing the branch filter lets the same reveal find and select it.
	driveHistoryBranchSelectTo(t, h, 2, 0)
	openSearchView(t, h)
	submitSearchQuery(t, h, "main only")
	if err := h.ui.Click(searchRowLabel(mainOnlyHash, "main only work")); err != nil {
		t.Fatalf("click main only result row again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.ui.Click("Show in History"); err != nil {
		t.Fatalf("click Show in History again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.drain()
	if h.app.historyView.sel != mainOnlyHash {
		t.Fatalf("history selection = %q, want %q with the branch filter cleared", h.app.historyView.sel, mainOnlyHash)
	}
}
