package app

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// setupScreenshotLargeFilesWarning captures the large-file commit warning:
// the Changes page with the two staged binary paths and draft message behind
// the modal, and the dialog opened directly with fixed StagedFileSize values
// over the real fifty-megabyte threshold and Git LFS trackable so all three
// buttons show. Using tiny binary stubs and fixed sizes avoids writing
// tens-of-megabytes fixtures or running a scan while matching the real
// refusal dialog's state pixel for pixel.
func setupScreenshotLargeFilesWarning(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	r.WriteFile("a.txt", "one\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "Initial commit")

	// Tiny binary stubs keep the dimmed Changes view behind the dialog
	// identical to a real staged pair without writing megabytes.
	r.WriteFile("video/launch-clip.mov", "\x00")
	r.WriteFile("art/render-archive.psd", "\x00")
	r.Git("add", "--", "video/launch-clip.mov", "art/render-archive.psd")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("large-files scene: snapshot load failed: %v", err)
	}

	typeCommitMessage(t, h, "Add the launch video")
	h.app.openLargeFilesDialog(h.app.captureCommitPlan(), []git.StagedFileSize{
		{Path: "art/render-archive.psd", Size: 52 << 20},
		{Path: "video/launch-clip.mov", Size: 53 << 20},
	}, true)
	h.ui.Frame()
	if !largeFilesUI(h.app).open {
		t.Fatalf("large-files scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	for _, want := range []string{
		"These staged files are larger than 50 MB and are not tracked by Git LFS. Hosting services may reject them when you push.",
		"art/render-archive.psd", "52.0 MB",
		"video/launch-clip.mov", "53.0 MB",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("large-files scene missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if countAccessNamed(h.ui, "Track with Git LFS") == 0 {
		t.Fatalf("large-files scene missing the Track button; texts=%q", h.ui.Texts())
	}
	return h
}
