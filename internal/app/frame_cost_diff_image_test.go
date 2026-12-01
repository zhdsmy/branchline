package app

import (
	"image/color"
	"slices"
	"testing"
)

// The image pair of a loaded diff costs nothing per frame: drawing sixty
// frames over it runs no Git command and decodes no bitmap again. The
// measurement counts through the executor and the decode seam rather than
// allocations, so it runs under the race detector like every image test.
func TestFrameCostDiffImage(t *testing.T) {
	counts := countDiffImageReads(t)
	repo := newGitRepo(t, "img-frame-cost")
	v1 := pngImageBytes(t, 48, 32, color.RGBA{R: 200, G: 40, B: 40, A: 255})
	v2 := pngImageBytes(t, 64, 40, color.RGBA{R: 40, G: 80, B: 200, A: 255})
	commitImageFile(t, repo, "pic.png", v1, "add pic")
	head := commitImageFile(t, repo, "pic.png", v2, "recolor pic")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "recolor pic")
	h.drain()
	mustClick(t, h, fileRowLabel("pic.png"))
	h.drain()
	if len(diffImageNames(h.ui)) != 2 {
		t.Fatalf("fixture: image pair missing; names=%q", diffImageNames(h.ui))
	}
	settleFrame(h.ui)
	h.drain()

	counting := &countingExecutor{real: h.app.session.Repo().Exec}
	h.app.session.Repo().Exec = counting
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		h.app.session.Repo().Exec = counting.real
	})
	settleFrame(h.ui)
	gitBefore := counting.reads
	decodesBefore := counts.decodes.Load()
	sizesBefore := counts.sizes.Load()
	contentsBefore := counts.contents.Load()

	for i := 0; i < 60; i++ {
		h.ui.Frame()
	}
	// A read the frames somehow started still counts: drain whatever it
	// posted before comparing.
	h.queue.Drain(t)

	if got := counting.reads - gitBefore; got != 0 {
		t.Fatalf("60 frames over the image diff ran %d git commands, want 0", got)
	}
	if got := counts.decodes.Load() - decodesBefore; got != 0 {
		t.Fatalf("60 frames over the image diff decoded %d bitmaps, want 0", got)
	}
	if got := counts.sizes.Load() - sizesBefore; got != 0 {
		t.Fatalf("60 frames over the image diff sized %d blobs, want 0", got)
	}
	if got := counts.contents.Load() - contentsBefore; got != 0 {
		t.Fatalf("60 frames over the image diff read %d blob contents, want 0", got)
	}
	// The pair stays on screen for the whole measurement.
	if names := diffImageNames(h.ui); !slices.Contains(names, imageAccessName("New", 64, 40, len(v2))) {
		t.Fatalf("image pair lost during the measurement; names=%q", names)
	}
	t.Logf("DiffImage: 60 frames, git %d, decodes %d, blob reads %d/%d",
		counting.reads-gitBefore, counts.decodes.Load()-decodesBefore,
		counts.sizes.Load()-sizesBefore, counts.contents.Load()-contentsBefore)
}
