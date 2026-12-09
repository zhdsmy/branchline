package app

import (
	"testing"
)

// setupScreenshotSidebarPinHide captures the sidebar's Branches section of
// a fixture whose rows cover both marks: release/one pinned — ahead of the
// section by its full name, the pin marker after it — and beta hidden with
// the section's Show Hidden choice on, drawn faint with the hidden marker.
// The region crop keeps only the sidebar, where the markers draw.
func setupScreenshotSidebarPinHide(t *testing.T) *testHarness {
	t.Helper()
	repo := newGitRepo(t, "branchline")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	for _, br := range []string{"alpha", "beta", "release/one"} {
		repo.CreateBranch(br)
	}

	h := newSnapshotApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseRefMenuItem(t, h, "release/one", "Pin")
	chooseRefMenuItem(t, h, "beta", "Hide")
	chooseSectionMenuItem(t, h, "Branches", "Show Hidden Branches (1)")

	for _, want := range []string{"Pinned", "Hidden"} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Fatalf("sidebar-pin-hide state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if !sidebarShowsText(h, "release/one") {
		t.Fatalf("sidebar-pin-hide state does not show the pinned branch by its full name; texts=%q", h.ui.Texts())
	}
	return h
}
