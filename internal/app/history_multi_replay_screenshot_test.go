package app

import (
	"testing"
	"time"
)

// setupScreenshotCherryPickCommitsDialog selects three commits of a
// deterministic chain and opens the multi-commit cherry-pick dialog through
// the real menu path, captured once the rows render in their execution
// order.
func setupScreenshotCherryPickCommitsDialog(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	base := screenshotFixtureTime
	detCommitFile(t, r, base, "alpha.txt", "alpha v1\n", "seed alpha")
	c1 := detCommitFile(t, r, base.Add(time.Hour), "beta.txt", "beta v1\n", "beta")
	c2 := detCommitFile(t, r, base.Add(2*time.Hour), "gamma.txt", "gamma v1\n", "gamma")
	c3 := detCommitFile(t, r, base.Add(3*time.Hour), "main.go", "package main\n\nfunc main() {}\n", "main program")
	detCommitFile(t, r, base.Add(4*time.Hour), "delta.txt", "delta v1\n", "delta")

	h := newSnapshotApp(t)
	openHistoryPage(t, h, r.StoreRepo())
	h.drain()
	openMultiReplay(t, h, []string{c1, c2, c3}, []string{"beta", "gamma", "main program"}, "cherry-pick")
	if !hasExactText(h.ui, "Cherry-pick 3 Commits") {
		t.Fatalf("cherry-pick-commits dialog title missing; texts=%q", h.ui.Texts())
	}
	return h
}
