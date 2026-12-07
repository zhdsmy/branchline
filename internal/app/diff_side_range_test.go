package app

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// sideRangePatch parses text into one file patch, failing the test when it
// is not exactly one file.
func sideRangePatch(t *testing.T, text string) editor.FilePatch {
	t.Helper()
	files, err := editor.ParsePatch(text)
	if err != nil {
		t.Fatalf("parse patch: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("patch files = %d, want 1", len(files))
	}
	return files[0]
}

// assertSideRange checks the mapping of one range on one side against the
// file line numbers and the contiguity expected.
func assertSideRange(t *testing.T, f editor.FilePatch, side editor.DiffSide, start, end, wantStart, wantEnd int, wantContig bool) {
	t.Helper()
	gotStart, gotEnd, contiguous, ok := diffSideFileRange(f, side, start, end)
	if !ok {
		t.Fatalf("side %d lines %d..%d did not map: ok false", side, start, end)
	}
	if gotStart != wantStart || gotEnd != wantEnd {
		t.Fatalf("side %d lines %d..%d = file %d..%d, want %d..%d", side, start, end, gotStart, gotEnd, wantStart, wantEnd)
	}
	if contiguous != wantContig {
		t.Fatalf("side %d lines %d..%d contiguous = %v, want %v", side, start, end, contiguous, wantContig)
	}
}

// The patch the fixture commits produce: a replacement of one line by two
// near the file's top, a pure deletion of three lines in the middle, and a
// one-line replacement near the end, the three far enough apart to stay
// separate hunks at three lines of context.
//
// The side texts number the hunks' lines end to end from 0. The new side:
// hunk 1 holds lines 0..7 (line 02 at 0, the additions at 3 and 4), hunk 2
// lines 8..13 (line 17 at 8, line 23 at 11), hunk 3 lines 14..20 (line 37
// at 14, the addition at 17). The old side: hunk 1 lines 0..6 (the deletion
// at 3), hunk 2 lines 7..15 (the deletions at 10..12), hunk 3 lines 16..22
// (the deletion at 19).
const sideRangeFixturePatch = `diff --git a/demo.txt b/demo.txt
--- a/demo.txt
+++ b/demo.txt
@@ -2,7 +2,8 @@
 line 02
 line 03
 line 04
-line 05
+line 05 v2a
+line 05 v2b
 line 06
 line 07
 line 08
@@ -17,9 +18,6 @@
 line 17
 line 18
 line 19
-line 20
-line 21
-line 22
 line 23
 line 24
 line 25
@@ -37,7 +35,7 @@
 line 37
 line 38
 line 39
-line 40
+line 40 v2
 line 41
 line 42
 line 43
`

// New-side mapping: the file line of a line of the side text comes from the
// hunk's start in the file plus the line's place within the hunk, never
// from the line's number in the side text alone.
func TestDiffSideRangeNewSide(t *testing.T) {
	f := sideRangePatch(t, sideRangeFixturePatch)

	// Context at the top of the first hunk: side line 0 is file line 2.
	assertSideRange(t, f, editor.DiffNew, 0, 0, 2, 2, true)
	// The two added lines of the replacement: side lines 3..4 are file
	// lines 5..6, the second of them a line the old file never had.
	assertSideRange(t, f, editor.DiffNew, 3, 4, 5, 6, true)
	// The last context line of the first hunk: side line 7 is file line 9,
	// the replacement having grown the file by one line above it.
	assertSideRange(t, f, editor.DiffNew, 7, 7, 9, 9, true)
	// The last context line before the deletion in the second hunk: side
	// line 10 is file line 20 as the new file numbers it — the file the
	// first hunk grew by a line.
	assertSideRange(t, f, editor.DiffNew, 10, 10, 20, 20, true)
	// The context line at the deletion's place: side line 11 is file 21.
	assertSideRange(t, f, editor.DiffNew, 11, 11, 21, 21, true)
	// The replacement of the third hunk: side line 17 is file line 38.
	assertSideRange(t, f, editor.DiffNew, 17, 17, 38, 38, true)
	// A range within one hunk across context and addition is contiguous.
	assertSideRange(t, f, editor.DiffNew, 2, 4, 4, 6, true)
}

// Old-side mapping answers in the old file's numbering: the deletions map
// to the lines they were, and the file lines the hunks shifted in the new
// file keep their old numbers here.
func TestDiffSideRangeOldSide(t *testing.T) {
	f := sideRangePatch(t, sideRangeFixturePatch)

	// The deletion of the first hunk: old side line 3 is file line 5.
	assertSideRange(t, f, editor.DiffOld, 3, 3, 5, 5, true)
	// The three deletions of the second hunk: side lines 10..12 are file
	// lines 20..22 of the old file.
	assertSideRange(t, f, editor.DiffOld, 10, 12, 20, 22, true)
	// Context around them: side line 7 is file 17, side line 13 is 23.
	assertSideRange(t, f, editor.DiffOld, 7, 7, 17, 17, true)
	assertSideRange(t, f, editor.DiffOld, 13, 13, 23, 23, true)
	// The deletion of the third hunk: side line 19 is file line 40.
	assertSideRange(t, f, editor.DiffOld, 19, 19, 40, 40, true)
}

// A range whose ends land in different hunks is not contiguous: the file
// lines between the hunks are not in the diff, so the range the file numbers
// span holds lines the range never covered. The outer file lines still
// answer, for the label of the disabled entry.
func TestDiffSideRangeAcrossHunksNotContiguous(t *testing.T) {
	f := sideRangePatch(t, sideRangeFixturePatch)

	// New side 3..17: from the addition of the first hunk to the addition
	// of the third. File 5..38, and not contiguous.
	assertSideRange(t, f, editor.DiffNew, 3, 17, 5, 38, false)
	// Old side 3..10: the first hunk's deletion through the second's first
	// deletion. File 5..20, not contiguous.
	assertSideRange(t, f, editor.DiffOld, 3, 10, 5, 20, false)
	// Adjacent ends at a hunk boundary are already apart.
	assertSideRange(t, f, editor.DiffNew, 7, 8, 9, 18, false)
}

// Ranges of lines the diff has no lines for — past either end of the side
// text, or of negative numbers — do not map at all.
func TestDiffSideRangeUnmapped(t *testing.T) {
	f := sideRangePatch(t, sideRangeFixturePatch)

	for _, r := range [][2]int{{-1, 0}, {0, 21}, {21, 21}, {100, 200}} {
		if _, _, _, ok := diffSideFileRange(f, editor.DiffNew, r[0], r[1]); ok {
			t.Fatalf("new side lines %d..%d mapped, want unmappable", r[0], r[1])
		}
	}
	// The old side is one line shorter on either end: it holds 23 lines.
	if _, _, _, ok := diffSideFileRange(f, editor.DiffOld, 22, 22); !ok {
		t.Fatal("old side line 22 — the last line of the last hunk — did not map")
	}
	if _, _, _, ok := diffSideFileRange(f, editor.DiffOld, 23, 23); ok {
		t.Fatal("old side line 23 mapped, one past the last")
	}
}

// A hunk of nothing but additions has no old lines: its place in the old
// side text is where the next hunk's lines start. Skipping it keeps every
// later line mapping where it belongs.
func TestDiffSideRangePureAdditionHunk(t *testing.T) {
	f := sideRangePatch(t, `diff --git a/f.txt b/f.txt
--- a/f.txt
+++ b/f.txt
@@ -1,3 +1,3 @@
 a
-b
+B
 c
@@ -3,0 +4,2 @@
+X
+Y
@@ -4,3 +6,3 @@
 d
-e
+E
 f
`)
	// Hunk 1 new side: a B c at 0..2; hunk 2 adds X Y at 3..4 with no old
	// lines at all; hunk 3 new side starts at 5 with file line 4.
	assertSideRange(t, f, editor.DiffNew, 3, 4, 4, 5, true)
	assertSideRange(t, f, editor.DiffNew, 5, 5, 6, 6, true)
	// Old side: hunk 1 holds 0..2, the addition hunk nothing, hunk 3's
	// lines start at 3 — file line 4.
	assertSideRange(t, f, editor.DiffOld, 3, 3, 4, 4, true)
	assertSideRange(t, f, editor.DiffOld, 2, 2, 3, 3, true)
}

// A hunk of nothing but deletions has no new lines, symmetrical with the
// pure addition, and a deletion of the file's first lines numbers its
// empty new side from line 0, as git writes @@ -1,N +0,0 @@.
func TestDiffSideRangePureDeletionHunk(t *testing.T) {
	f := sideRangePatch(t, `diff --git a/f.txt b/f.txt
--- a/f.txt
+++ b/f.txt
@@ -1,2 +0,0 @@
-p
-q
@@ -3,3 +1,3 @@
 a
-b
+B
 c
`)
	// The deletion's old lines are the side text's first: file lines 1..2.
	assertSideRange(t, f, editor.DiffOld, 0, 1, 1, 2, true)
	// The second hunk follows with no gap in the text: old side line 2 is
	// file line 3, and the deletion of b side line 3 file 4.
	assertSideRange(t, f, editor.DiffOld, 2, 2, 3, 3, true)
	assertSideRange(t, f, editor.DiffOld, 3, 3, 4, 4, true)
	// New side: the deletion hunk holds nothing, so the second hunk's new
	// lines are the side text's first, file lines 1..3 as the new file
	// numbers them.
	assertSideRange(t, f, editor.DiffNew, 0, 0, 1, 1, true)
	assertSideRange(t, f, editor.DiffNew, 1, 1, 2, 2, true)
	assertSideRange(t, f, editor.DiffNew, 2, 2, 3, 3, true)
}

// A "\ No newline at end of file" line belongs to the line before it and
// takes no place in the side texts, so the line it qualifies still maps
// exactly where it would without it.
func TestDiffSideRangeNoNewlineMarker(t *testing.T) {
	f := sideRangePatch(t, "diff --git a/f.txt b/f.txt\n"+
		"--- a/f.txt\n"+
		"+++ b/f.txt\n"+
		"@@ -1,3 +1,3 @@\n"+
		" a\n"+
		"-b\n"+
		"\\ No newline at end of file\n"+
		"+B\n"+
		"\\ No newline at end of file\n"+
		" c\n")

	// The deletion is old side line 1 = file 2; the addition new side line
	// 1 = file 2. The marker lines never shifted the numbering.
	assertSideRange(t, f, editor.DiffOld, 1, 1, 2, 2, true)
	assertSideRange(t, f, editor.DiffNew, 1, 1, 2, 2, true)
	// The context line after the change: side line 2 on both, file 3.
	assertSideRange(t, f, editor.DiffOld, 2, 2, 3, 3, true)
	assertSideRange(t, f, editor.DiffNew, 2, 2, 3, 3, true)
}

// A hunk of context alone still maps its lines; a file added whole numbers
// its lines from 1 on the new side, with nothing on the old.
func TestDiffSideRangeContextAndWholeAddition(t *testing.T) {
	ctx := sideRangePatch(t, `diff --git a/f.txt b/f.txt
--- a/f.txt
+++ b/f.txt
@@ -10,4 +10,4 @@
 w
 x
 y
 z
`)
	assertSideRange(t, ctx, editor.DiffNew, 0, 3, 10, 13, true)
	assertSideRange(t, ctx, editor.DiffOld, 1, 2, 11, 12, true)

	added := sideRangePatch(t, `diff --git a/new.txt b/new.txt
--- /dev/null
+++ b/new.txt
@@ -0,0 +1,3 @@
+one
+two
+three
`)
	assertSideRange(t, added, editor.DiffNew, 0, 2, 1, 3, true)
	if _, _, _, ok := diffSideFileRange(added, editor.DiffOld, 0, 0); ok {
		t.Fatal("the old side of a whole addition mapped a line it has none of")
	}

	deleted := sideRangePatch(t, `diff --git a/gone.txt b/gone.txt
--- a/gone.txt
+++ /dev/null
@@ -1,2 +0,0 @@
-one
-two
`)
	assertSideRange(t, deleted, editor.DiffOld, 0, 1, 1, 2, true)
	if _, _, _, ok := diffSideFileRange(deleted, editor.DiffNew, 0, 0); ok {
		t.Fatal("the new side of a whole deletion mapped a line it has none of")
	}
}

// A selection dragged upward numbers its ends reversed, as the viewer
// reports it before normalizing; the mapping answers the same range either
// way.
func TestDiffSideRangeReversedEnds(t *testing.T) {
	f := sideRangePatch(t, sideRangeFixturePatch)
	loS, loE, loC, loOK := diffSideFileRange(f, editor.DiffNew, 3, 4)
	hiS, hiE, hiC, hiOK := diffSideFileRange(f, editor.DiffNew, 4, 3)
	if !loOK || !hiOK {
		t.Fatal("one direction of the same range did not map")
	}
	if loS != hiS || loE != hiE || loC != hiC {
		t.Fatalf("reversed ends mapped differently: %d..%d %v vs %d..%d %v", loS, loE, loC, hiS, hiE, hiC)
	}
}

// The mapping is arithmetic and a scan: it builds nothing, so the render of
// the action bar can run it on every frame.
func TestDiffSideRangeAllocatesNothing(t *testing.T) {
	f := sideRangePatch(t, sideRangeFixturePatch)
	allocs := testing.AllocsPerRun(100, func() {
		for _, side := range []editor.DiffSide{editor.DiffOld, editor.DiffNew} {
			if _, _, _, ok := diffSideFileRange(f, side, 3, 17); !ok {
				t.Fatal("range did not map")
			}
		}
	})
	if allocs != 0 {
		t.Fatalf("diffSideFileRange allocates %.1f per run, want 0", allocs)
	}
}
