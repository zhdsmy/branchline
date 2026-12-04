package app

import (
	"fmt"
	"testing"
	"time"
)

// buildBisectSnapshotRepo builds a deterministic eight-commit chain on main
// for the bisect banner scene: fixed committer dates so the hashes, and with
// them the revision the search checks out and the counts the banner shows,
// are identical on every run.
func buildBisectSnapshotRepo(t *testing.T, name string) (*gitRepoFixture, []string) {
	t.Helper()
	r := newDetGitRepo(t, name)
	base := screenshotFixtureTime
	hashes := make([]string, 0, 8)
	for i := 1; i <= 8; i++ {
		body := ""
		for line := 1; line <= i; line++ {
			body += fmt.Sprintf("alpha line %d\n", line)
		}
		hashes = append(hashes, detCommitFile(t, r, base.Add(time.Duration(i-1)*time.Hour), "alpha.txt", body, fmt.Sprintf("alpha revision %d", i)))
	}
	return r, hashes
}

// setupScreenshotBisectSearching drives a bisect to its searching phase
// through the real entries — the commit rows' Bisect submenu starting it at
// the newest revision as bad and marking the oldest good — and captures the
// History page with the banner counting the commits left to test.
func setupScreenshotBisectSearching(t *testing.T) *testHarness {
	t.Helper()
	r, hashes := buildBisectSnapshotRepo(t, "branchline")
	h := newSnapshotApp(t)
	openHistoryPage(t, h, r.StoreRepo())
	h.drain()
	chooseBisectMenu(t, h, hashes[7], "alpha revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, hashes[0], "alpha revision 1", "Mark as Good")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("bisect-searching setup: marking failed: %v", err)
	}
	if !h.ui.HasText("Testing ") || !h.ui.HasText("commits left") {
		t.Fatalf("bisect-searching state missing the searching banner; texts=%q", h.ui.Texts())
	}
	return h
}
