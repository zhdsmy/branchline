package app

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// emphasisColorTolerance is the per-channel tolerance of the color
// comparisons below. Flat fills are painted from the same 8-bit color values
// the assertions compare against, so an exact match would almost always do;
// the tolerance of 4 absorbs the rounding of the wide-gamut conversion the
// selection blue takes (it is authored in Oklch) and of scaled rasterization,
// while staying far below the difference between the accent blue and the
// unfocused gray the tests tell apart (over 60 per channel).
const emphasisColorTolerance = 4

// colorNear reports whether two colors agree within emphasisColorTolerance
// per channel.
func colorNear(a, b color.RGBA) bool {
	return maxChannelDiff(a, b) <= emphasisColorTolerance
}

// countPixelsNear counts the pixels inside the DIP rectangle r — scaled to
// the image by scale — whose color is within emphasisColorTolerance of
// target per channel.
func countPixelsNear(img *image.RGBA, r ui.Rect, scale float32, target color.RGBA) int {
	px := dipRectToPixels(img, r, scale)
	n := 0
	for y := px.Min.Y; y < px.Max.Y; y++ {
		for x := px.Min.X; x < px.Max.X; x++ {
			if colorNear(img.RGBAAt(x, y), target) {
				n++
			}
		}
	}
	return n
}

// emphasisProbe is the geometry and fill color of one list row captured from
// the current frame rendered in the light theme.
type emphasisProbe struct {
	img   *image.RGBA
	scale float32
	row   ui.Rect
	fill  color.RGBA
}

// captureEmphasisProbe renders the settled light frame and reads rowLabel's
// bounds and dominant fill color from it. The pointer is first parked in the
// window's top-left corner so no row paints its hover state into the capture.
func captureEmphasisProbe(t *testing.T, h *testHarness, rowLabel string) emphasisProbe {
	t.Helper()
	h.ui.SetDark(false)
	h.ui.Move(2, 2)
	settleFrame(h.ui)
	img := copyImage(h.ui.Image())
	row, ok := h.ui.Find(rowLabel)
	if !ok {
		t.Fatalf("row %q not found; texts=%q", rowLabel, h.ui.Texts())
	}
	return emphasisProbe{
		img:   img,
		scale: 2,
		row:   row,
		fill:  dominantColor(img, dipRectToPixels(img, row, 2)),
	}
}

// subjectRectInRow finds the bounds of the text subject inside the row,
// failing the test when it is not there.
func subjectRectInRow(t *testing.T, h *testHarness, row ui.Rect, subject string) ui.Rect {
	t.Helper()
	r, ok := accessRectInRow(h.ui.AccessAll(), row, subject)
	if !ok {
		t.Fatalf("subject %q not found inside row %+v; texts=%q", subject, row, h.ui.Texts())
	}
	return r
}

// lightPalette returns the light palette the rendered frame uses, for the
// expected fill colors.
func lightPalette() palette {
	p := paletteForTheme(&ui.Theme{})
	if p.dark {
		panic("paletteForTheme of a zero theme is the dark palette")
	}
	return p
}

// A chosen commit row of the History list paints in the accent blue with
// white text while the list has the keyboard focus, exactly as before; when
// the focus moves to another list the row grays like an AppKit table's, its
// text falls back to the ordinary dark colors, and the hollow HEAD dot of
// the graph column fills with the same gray the list paints.
func TestListEmphasisHistoryRowFollowsFocus(t *testing.T) {
	repo := newGitRepo(t, "emphasis-history")
	repo.CommitFile("base.txt", "base\n", "base commit")
	tip := repo.CommitFile("emphasis.txt", "emphasis\n", "emphasis tip")

	h := newTestApp(t)
	h.ui.SetScale(2)
	h.ui.SetWindowActive(true)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, tip, "emphasis tip")
	h.drain()

	p := lightPalette()
	accent := rgba8(p.listSelected)
	onAccent := rgba8(p.onAccent)
	// The gray an unfocused list paints its chosen rows with is the theme's
	// SurfacePressed, which applyPalette derives as press over surface.
	grayFill := rgba8(p.press.Over(p.surface))

	rowLabel := commitRowLabel(tip, "emphasis tip")

	// The click on the row focuses the list itself: the precondition of the
	// focused measurement below.
	if !h.ui.Focused(rowLabel) {
		t.Fatalf("commit list not focused after clicking a row")
	}

	focused := captureEmphasisProbe(t, h, rowLabel)
	subjectRect := subjectRectInRow(t, h, focused.row, "emphasis tip")
	if !colorNear(focused.fill, accent) {
		t.Fatalf("focused selected row fill %+v, want near the selection blue %+v", focused.fill, accent)
	}
	if n := countPixelsNear(focused.img, subjectRect, focused.scale, onAccent); n < 4 {
		t.Fatalf("focused subject area holds %d near-white pixels, want at least 4 of white-on-accent text", n)
	}

	// Moving the focus to the detail pane's file list grays the commit row.
	if err := h.ui.Click(fileRowLabel("emphasis.txt")); err != nil {
		t.Fatalf("click file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if h.ui.Focused(rowLabel) {
		t.Fatalf("commit list still focused after clicking the file list")
	}
	if !h.ui.Focused(fileRowLabel("emphasis.txt")) {
		t.Fatalf("file list did not take the focus from the commit list")
	}

	unfocused := captureEmphasisProbe(t, h, rowLabel)
	unfocusedSubjectRect := subjectRectInRow(t, h, unfocused.row, "emphasis tip")
	if colorNear(unfocused.fill, accent) {
		t.Fatalf("unfocused selected row fill %+v is still the accent blue %+v, want the unfocused gray %+v", unfocused.fill, accent, grayFill)
	}
	if !colorNear(unfocused.fill, grayFill) {
		t.Fatalf("unfocused selected row fill %+v, want near the SurfacePressed gray %+v", unfocused.fill, grayFill)
	}
	if n := countPixelsNear(unfocused.img, unfocusedSubjectRect, unfocused.scale, onAccent); n != 0 {
		t.Fatalf("unfocused subject area holds %d near-white pixels, want none: white text does not read on the gray fill", n)
	}

	// The hollow HEAD dot of the graph column fills with the gray the row is
	// painted with, not with the accent blue. The dot's center is derived
	// from the drawing constants of drawHistoryGraph: the row's horizontal
	// padding, the lane width and lane 0's center, vertically centered in
	// the row.
	row := unfocused.row
	dotX := row.X + 6 + 5 + historyLaneWidth/2
	dotY := row.Y + historyRowHeight/2
	px := int(math.Round(float64(dotX * unfocused.scale)))
	py := int(math.Round(float64(dotY * unfocused.scale)))
	for dy := -1; dy <= 0; dy++ {
		for dx := -1; dx <= 0; dx++ {
			got := unfocused.img.RGBAAt(px+dx, py+dy)
			if !colorNear(got, grayFill) {
				t.Fatalf("hollow HEAD dot center pixel at (%d,%d) is %+v, want near the unfocused gray %+v — the dot must fill with what the row is painted with", px+dx, py+dy, got, grayFill)
			}
		}
	}
}

// The search result list follows the same focus rule as the commit list:
// accent and white text while focused, gray and ordinary text once the focus
// moves to the detail pane's file list.
func TestListEmphasisSearchRowFollowsFocus(t *testing.T) {
	repo := newGitRepo(t, "emphasis-search")
	repo.CommitFile("seed.txt", "seed\n", "seed commit")
	hit := repo.CommitFile("emphasis.txt", "emphasis\n", "emphasis search target")

	h := newTestApp(t)
	h.ui.SetScale(2)
	h.ui.SetWindowActive(true)
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)
	submitSearchQuery(t, h, "emphasis search target")

	p := lightPalette()
	accent := rgba8(p.listSelected)
	onAccent := rgba8(p.onAccent)
	grayFill := rgba8(p.press.Over(p.surface))

	rowLabel := searchRowLabel(hit, "emphasis search target")
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click search result row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.ui.Focused(rowLabel) {
		t.Fatalf("search result list not focused after clicking a row")
	}

	focused := captureEmphasisProbe(t, h, rowLabel)
	subjectRect := subjectRectInRow(t, h, focused.row, "emphasis search target")
	if !colorNear(focused.fill, accent) {
		t.Fatalf("focused selected search row fill %+v, want near the selection blue %+v", focused.fill, accent)
	}
	if n := countPixelsNear(focused.img, subjectRect, focused.scale, onAccent); n < 4 {
		t.Fatalf("focused search subject area holds %d near-white pixels, want at least 4", n)
	}

	if err := h.ui.Click(fileRowLabel("emphasis.txt")); err != nil {
		t.Fatalf("click search detail file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if h.ui.Focused(rowLabel) {
		t.Fatalf("search result list still focused after clicking the file list")
	}

	unfocused := captureEmphasisProbe(t, h, rowLabel)
	unfocusedSubjectRect := subjectRectInRow(t, h, unfocused.row, "emphasis search target")
	if !colorNear(unfocused.fill, grayFill) {
		t.Fatalf("unfocused selected search row fill %+v, want near the SurfacePressed gray %+v", unfocused.fill, grayFill)
	}
	if n := countPixelsNear(unfocused.img, unfocusedSubjectRect, unfocused.scale, onAccent); n != 0 {
		t.Fatalf("unfocused search subject area holds %d near-white pixels, want none", n)
	}
}

// The file history commit list follows the same focus rule: accent and white
// text while focused, gray and ordinary text after Tab moves the focus on.
func TestListEmphasisFileHistoryRowFollowsFocus(t *testing.T) {
	repo := newGitRepo(t, "emphasis-filehist")
	repo.CommitFile("code.go", "package main\n\nvar v = 1\n", "create code")
	repo.WriteFile("code.go", "package main\n\nvar v = 2\n")
	repo.Git("add", "code.go")
	repo.Git("commit", "-m", "bump v")
	tip := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("code.go", "package main\n\nvar v = 3\n")

	h := newTestApp(t)
	h.ui.SetScale(2)
	h.ui.SetWindowActive(true)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseFileMenuItem(t, h, "Unstaged code.go", "File History…")
	h.drain()

	p := lightPalette()
	accent := rgba8(p.listSelected)
	onAccent := rgba8(p.onAccent)
	grayFill := rgba8(p.press.Over(p.surface))

	rowLabel := fileCommitRowLabel(tip, "bump v")
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click file history row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.ui.Focused(rowLabel) {
		t.Fatalf("file history list not focused after clicking a row")
	}

	focused := captureEmphasisProbe(t, h, rowLabel)
	subjectRect := subjectRectInRow(t, h, focused.row, "bump v")
	if !colorNear(focused.fill, accent) {
		t.Fatalf("focused selected file history row fill %+v, want near the selection blue %+v", focused.fill, accent)
	}
	if n := countPixelsNear(focused.img, subjectRect, focused.scale, onAccent); n < 4 {
		t.Fatalf("focused file history subject area holds %d near-white pixels, want at least 4", n)
	}

	// The inspector's own file rows are part of the diff panel, not of a
	// focusable list; Tab moves the keyboard focus out of the commit list.
	h.ui.Key(0, ui.KeyTab)
	h.drain()
	if h.ui.Focused(rowLabel) {
		t.Fatalf("file history list still focused after Tab")
	}

	unfocused := captureEmphasisProbe(t, h, rowLabel)
	unfocusedSubjectRect := subjectRectInRow(t, h, unfocused.row, "bump v")
	if !colorNear(unfocused.fill, grayFill) {
		t.Fatalf("unfocused selected file history row fill %+v, want near the SurfacePressed gray %+v", unfocused.fill, grayFill)
	}
	if n := countPixelsNear(unfocused.img, unfocusedSubjectRect, unfocused.scale, onAccent); n != 0 {
		t.Fatalf("unfocused file history subject area holds %d near-white pixels, want none", n)
	}
}

// The blame line list follows the same focus rule: accent and white text
// while focused, gray and ordinary text after Tab moves the focus on.
func TestListEmphasisBlameRowFollowsFocus(t *testing.T) {
	repo := blameStreamFixture(t, "emphasis-blame")

	h := newTestApp(t)
	h.ui.SetScale(2)
	h.ui.SetWindowActive(true)
	h.openRepo(repo.StoreRepo())
	h.drain()
	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()

	p := lightPalette()
	accent := rgba8(p.listSelected)
	onAccent := rgba8(p.onAccent)
	grayFill := rgba8(p.press.Over(p.surface))

	// Line 1 opens the fixture's first blame run, so its row carries the
	// commit's subject in the metadata cells.
	rowLabel := "Blame Line 1"
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click blame row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.ui.Focused(rowLabel) {
		t.Fatalf("blame list not focused after clicking a row")
	}

	// The blame row's own text column reads in the pure on-accent white when
	// emphasized; the commit metadata cells deliberately keep the translucent
	// secondary white, so the line's text is the probe.
	focused := captureEmphasisProbe(t, h, rowLabel)
	textRect := subjectRectInRow(t, h, focused.row, "line 1")
	if !colorNear(focused.fill, accent) {
		t.Fatalf("focused selected blame row fill %+v, want near the selection blue %+v", focused.fill, accent)
	}
	if n := countPixelsNear(focused.img, textRect, focused.scale, onAccent); n < 4 {
		t.Fatalf("focused blame text area holds %d near-white pixels, want at least 4", n)
	}

	h.ui.Key(0, ui.KeyTab)
	h.drain()
	if h.ui.Focused(rowLabel) {
		t.Fatalf("blame list still focused after Tab")
	}

	unfocused := captureEmphasisProbe(t, h, rowLabel)
	unfocusedTextRect := subjectRectInRow(t, h, unfocused.row, "line 1")
	if !colorNear(unfocused.fill, grayFill) {
		t.Fatalf("unfocused selected blame row fill %+v, want near the SurfacePressed gray %+v", unfocused.fill, grayFill)
	}
	if n := countPixelsNear(unfocused.img, unfocusedTextRect, unfocused.scale, onAccent); n != 0 {
		t.Fatalf("unfocused blame text area holds %d near-white pixels, want none", n)
	}
}

// The changed-file rows paint their selection themselves and the list keeps
// its own fills invisible through KeepAccent, so the chosen file row reads
// exactly the same whether the file list has the focus or the focus sits in
// the commit list.
func TestListEmphasisFileRowFillIndependentOfFocus(t *testing.T) {
	repo := newGitRepo(t, "emphasis-filelist")
	repo.CommitFile("base.txt", "base\n", "base commit")
	tip := repo.CommitFile("emphasis.txt", "emphasis\n", "emphasis tip")

	h := newTestApp(t)
	h.ui.SetScale(2)
	h.ui.SetWindowActive(true)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, tip, "emphasis tip")
	h.drain()

	// The commit list holds the focus, so the file list — with the first
	// file auto-selected — shows its chosen row unfocused.
	rowLabel := fileRowLabel("emphasis.txt")
	if h.ui.Focused(rowLabel) {
		t.Fatalf("file list unexpectedly focused before its row was clicked")
	}
	unfocused := captureEmphasisProbe(t, h, rowLabel)

	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click file row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.ui.Focused(rowLabel) {
		t.Fatalf("file list not focused after clicking a row")
	}
	focused := captureEmphasisProbe(t, h, rowLabel)

	if !colorNear(focused.fill, unfocused.fill) {
		t.Fatalf("chosen file row fill changed with the focus: unfocused %+v, focused %+v — the rows paint the selection themselves and the list must not gray it", unfocused.fill, focused.fill)
	}
}
