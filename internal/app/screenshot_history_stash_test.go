package app

import (
	"testing"
	"time"
)

// setupScreenshotHistoryStashRows captures the top of the History list of a
// small deterministic repository: a stash row above the commit it was made
// on, its own lane joining the base while the newer commit's lane passes
// beside it. The rows are few and their subjects short so the crop stays
// small: the point of the scene is the lane structure, not the text.
func setupScreenshotHistoryStashRows(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	base := screenshotFixtureTime
	detCommitFile(t, r, base, "a.txt", "one\n", "seed")
	detCommitFile(t, r, base.Add(time.Hour), "b.txt", "two\n", "base work")
	r.WriteFile("a.txt", "one\nsaved\n")
	r.gitAt(base.Add(2*time.Hour), "stash", "push", "-q", "--include-untracked", "-m", "wip")
	detCommitFile(t, r, base.Add(3*time.Hour), "c.txt", "three\n", "later work")

	h := newSnapshotApp(t)
	openHistoryPage(t, h, r.StoreRepo())
	h.drain()
	if !h.ui.HasText("Stash stash@{0} On main: wip") {
		t.Fatalf("history-stash-rows state missing the stash row; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("base work") || !h.ui.HasText("later work") {
		t.Fatalf("history-stash-rows state missing the commit rows; texts=%q", h.ui.Texts())
	}
	return h
}
