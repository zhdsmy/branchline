package app

import (
	"image/color"
	"strings"
	"testing"
	"time"
)

// setupScreenshotDiffImage captures the History detail of a commit whose PNG
// changes both size and color: the diff pane previews the parent's small red
// image against the commit's larger blue one, both columns titled with their
// dimensions. The images are solid color fields generated in the test, so
// every pixel of the capture is deterministic.
func setupScreenshotDiffImage(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	base := screenshotFixtureTime
	detCommitFile(t, r, base, "README.md", "# Branchline fixture\n\nA deterministic repository for UI screenshots.\n", "Initial project skeleton")

	v1 := pngImageBytes(t, 96, 64, color.RGBA{R: 200, G: 56, B: 56, A: 255})
	writeImageFile(t, r, "assets/banner.png", v1)
	r.Git("add", "--", "assets/banner.png")
	r.gitAt(base.Add(time.Hour), "commit", "-q", "-m", "Add the banner image")

	v2 := pngImageBytes(t, 160, 100, color.RGBA{R: 48, G: 96, B: 200, A: 255})
	writeImageFile(t, r, "assets/banner.png", v2)
	r.Git("add", "--", "assets/banner.png")
	r.gitAt(base.Add(2*time.Hour), "commit", "-q", "-m", "Resize and recolor the banner")
	head := strings.TrimSpace(r.Git("rev-parse", "HEAD"))

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "History")
	h.drain()
	mustSnapshotClick(t, h, commitRowLabel(head, "Resize and recolor the banner"))
	h.drain()
	mustSnapshotClick(t, h, fileRowLabel("assets/banner.png"))
	h.drain()
	if names := diffImageNames(h.ui); len(names) != 2 {
		t.Fatalf("diff-image state missing the image pair; names=%q texts=%q", names, h.ui.Texts())
	}
	if got := h.app.historyView.diff.req.File.Path; got != "assets/banner.png" {
		t.Fatalf("diff-image state diff path = %q, want assets/banner.png", got)
	}
	return h
}
