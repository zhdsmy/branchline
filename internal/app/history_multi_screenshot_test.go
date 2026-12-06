package app

import (
	"strings"
	"testing"
	"time"
)

// setupScreenshotSquashCommitsDialog selects three adjacent commits in the
// middle of a deterministic chain and opens the squash dialog through the
// real menu path, captured once the pre-filled messages have landed in the
// editor.
func setupScreenshotSquashCommitsDialog(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	base := screenshotFixtureTime
	detCommitFile(t, r, base, "alpha.txt", "alpha v1\n", "seed alpha")
	detCommitFile(t, r, base.Add(time.Hour), "alpha.txt", "alpha v1\nalpha v2\n", "grow alpha")
	c2 := detCommitFile(t, r, base.Add(2*time.Hour), "beta.txt", "beta v1\n", "beta")
	c3 := detCommitFile(t, r, base.Add(3*time.Hour), "gamma.txt", "gamma v1\n", "gamma")
	c4 := detCommitFile(t, r, base.Add(4*time.Hour), "main.go", "package main\n\nfunc main() {}\n", "main program")

	h := newSnapshotApp(t)
	openHistoryPage(t, h, r.StoreRepo())
	h.drain()
	openMultiSquash(t, h, []string{c2, c3, c4}, []string{"beta", "gamma", "main program"})
	drainMultiRead(t, h)
	if !hasExactText(h.ui, "Squash 3 Commits") {
		t.Fatalf("squash dialog title missing; texts=%q", h.ui.Texts())
	}
	st := multiRebaseUI(h.app)
	if st.loading || st.readErr != nil || strings.TrimSpace(st.message) == "" {
		t.Fatalf("squash dialog messages not loaded: loading=%v err=%v", st.loading, st.readErr)
	}
	return h
}
