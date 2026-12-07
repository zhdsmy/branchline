package app

import (
	"github.com/egoist/mygo/ui/editor"
)

// diffSideFileRange maps a range of the diff viewer's side-text lines back
// to the file's line numbers. The texts the viewer shows are the lines of
// every hunk joined end to end, numbered from 0 per side — the old side the
// - and context lines, the new side the + and context lines, "\ No newline"
// lines in neither — so a line's number in the text is not its number in
// the file. The hunk headers carry the file line each hunk's side starts
// at, and within one hunk the side's lines are contiguous in the file, so
// the mapping is arithmetic once the hunk is found: a walk of the hunks
// counting the lines of the side. start and end are inclusive, as the
// viewer's selection numbers them, and fileStart and fileEnd come back in
// the file's numbering from 1. contiguous reports that both ends landed in
// the same hunk, the only shape whose file lines hold no lines the range
// does not cover; ok reports that both ends landed in hunks at all.
func diffSideFileRange(f editor.FilePatch, side editor.DiffSide, start, end int) (fileStart, fileEnd int, contiguous, ok bool) {
	if end < start {
		start, end = end, start
	}
	pos := 0
	hStart, hEnd := -1, -1
	for i, h := range f.Hunks {
		// fileBase is the file line the hunk's side starts at, from 1 as
		// the header numbers it. A side of no lines — the old side of a
		// pure addition, the new side of a pure deletion — holds nothing
		// of the text, and neither does its place in the walk.
		lines, fileBase := h.OldLines, h.OldStart
		if side == editor.DiffNew {
			lines, fileBase = h.NewLines, h.NewStart
		}
		if lines == 0 {
			continue
		}
		if hStart < 0 && start >= pos && start < pos+lines {
			hStart = i
			fileStart = fileBase + start - pos
		}
		if end >= pos && end < pos+lines {
			hEnd = i
			fileEnd = fileBase + end - pos
		}
		pos += lines
	}
	if hStart < 0 || hEnd < 0 {
		return 0, 0, false, false
	}
	return fileStart, fileEnd, hStart == hEnd, true
}
