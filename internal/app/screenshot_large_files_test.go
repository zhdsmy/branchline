package app

import (
	"os"
	"path/filepath"
	"testing"
)

// setupScreenshotLargeFilesWarning captures the large-file commit warning:
// two payloads over the real threshold staged for the commit, the scan
// refusing it and the dialog listing both files with their sizes, Git LFS
// standing ready so the Track button shows. Everything moving is frozen:
// the fixture's byte counts are exact MiB multiples, and the stand-in
// git-lfs of the controlled PATH answers the version probe deterministically.
// The dialog opens for real, so the scan hashes the two staged blobs once —
// a second of work for pixels that never move.
func setupScreenshotLargeFilesWarning(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	r.WriteFile("a.txt", "one\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "-m", "Initial commit")
	r.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")

	// Exact MiB multiples make the sizes the dialog shows fixed text:
	// 53.0 MB and 52.0 MB, over the real fifty-megabyte threshold.
	writeScreenshotSparseFile(t, r, "video/launch-clip.mov", 53<<20)
	writeScreenshotSparseFile(t, r, "art/render-archive.psd", 52<<20)
	r.Git("add", "--", "video/launch-clip.mov", "art/render-archive.psd")

	h := newSnapshotApp(t)
	installLargeFilesWarnEnv(t, h, true)
	h.openRepo(r.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("large-files scene: snapshot load failed: %v", err)
	}

	typeCommitMessage(t, h, "Add the launch video")
	mustClick(t, h, "Commit")
	h.drain()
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
	if !warnAccessHas(h, "Track with Git LFS") {
		t.Fatalf("large-files scene missing the Track button; texts=%q", h.ui.Texts())
	}
	return h
}

// writeScreenshotSparseFile writes size zero bytes to relPath in the
// fixture: repeated zeros compress to nothing in the object database, so
// the repository stays small however large the staged payload claims.
func writeScreenshotSparseFile(t *testing.T, r *gitRepoFixture, relPath string, size int64) {
	t.Helper()
	full := filepath.Join(r.Path(), relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	fh, err := os.Create(full)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(size); err != nil {
		_ = fh.Close()
		t.Fatal(err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
}
