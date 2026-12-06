package app

import (
	"bytes"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/zhdsmy/branchline/internal/git"
)

// The merge result is a code editor over the draft: the conflict blocks of
// the draft carry their line washes, and each block has an action bar above
// its opening marker that resolves it in place. The draft string stays the
// bytes a save writes; the editor is its view, synchronized in both
// directions through the buffer's version.

// resultEditorState returns the editor of the merge result, creating its
// buffer from the draft on first use. The initial version 0 matches the zero
// resultEditorVer, so the first frame does not read the buffer back into the
// draft it already holds.
func (st *conflictEditorState) resultEditorState() *editor.State {
	if st.resultEditor.Buffer == nil {
		st.resultEditor.Buffer = editor.NewBuffer(st.draft)
	}
	return &st.resultEditor
}

// writeResultDraft replaces the editor's content with a draft the app itself
// composed — the load or a reset. Reset keeps the line endings
// of the text byte for byte and forgets the undo history: the replacement is
// not the user's edit, and undoing it would resurrect a draft the app
// dropped.
func (st *conflictEditorState) writeResultDraft(text string) {
	if st.resultEditor.Buffer == nil {
		return
	}
	st.resultEditor.Buffer.Reset(text)
	st.resultEditorVer = st.resultEditor.Buffer.Version()
}

// syncResultDraft folds edits of the result editor into the draft: when the
// buffer's version moved since the last sync — typing, undo, an action bar
// edit — the draft becomes exactly the bytes the buffer holds, endings
// restored per line, so a save writes what the editor shows. A frame whose
// version is unchanged compares two numbers and allocates nothing.
func (st *conflictEditorState) syncResultDraft() {
	buf := st.resultEditor.Buffer
	if buf == nil {
		return
	}
	version := buf.Version()
	if version == st.resultEditorVer {
		return
	}
	var b bytes.Buffer
	if _, err := buf.WriteTo(&b); err != nil {
		// A bytes.Buffer write cannot fail.
		return
	}
	st.resultEditorVer = version
	st.draft = b.String()
}

// conflictResultHunkEdits returns the buffer edits resolving hunk hk to side
// — "ours", "theirs" or "both" — as pure deletions of whole lines: the lines
// the resolution keeps are the ones the conflict already carries, endings
// untouched byte for byte, exactly as git.ApplyConflictHunk composes them.
// startOf maps a line to its byte offset in the text the lines were counted
// on, the end of the text past the last line. Applying the edits at once is
// one step of the buffer's undo.
func conflictResultHunkEdits(hk git.ConflictHunk, side string, startOf func(line int) int) []editor.Edit {
	cut := func(first, last int) editor.Edit {
		return editor.Edit{Start: startOf(first), End: startOf(last + 1)}
	}
	oursEnd := hk.Mid
	if hk.BaseStart >= 0 {
		oursEnd = hk.BaseStart
	}
	var cuts []editor.Edit
	switch side {
	case "ours":
		// Delete the opening marker and everything from the base or
		// separator marker through the closing one.
		cuts = append(cuts, cut(hk.Start, hk.Start), cut(oursEnd, hk.End-1))
	case "theirs":
		// Delete the opening marker through the separator — the base section
		// with it — and the closing marker.
		cuts = append(cuts, cut(hk.Start, hk.Mid), cut(hk.End-1, hk.End-1))
	case "both":
		// Delete the marker lines only, keeping both sides' lines.
		cuts = append(cuts, cut(hk.Start, hk.Start))
		if hk.BaseStart >= 0 {
			cuts = append(cuts, cut(hk.BaseStart, hk.Mid))
		} else {
			cuts = append(cuts, cut(hk.Mid, hk.Mid))
		}
		cuts = append(cuts, cut(hk.End-1, hk.End-1))
	default:
		return nil
	}
	out := cuts[:0]
	for _, e := range cuts {
		if e.End > e.Start {
			out = append(out, e)
		}
	}
	return out
}

// resultHunkStartOf snapshots the result buffer and returns the byte offset
// mapping of its lines: the position of each line's first byte, the end of
// the text past the last line.
func resultHunkStartOf(buf *editor.Buffer) (func(line int) int, editor.Snapshot) {
	snap := buf.Snapshot()
	count := snap.LineCount()
	startOf := func(line int) int {
		if line >= count {
			return snap.Len()
		}
		return snap.LineStart(line)
	}
	return startOf, snap
}

// applyConflictResolution replaces the index-th conflict block of the
// current draft with side through the buffer, one undoable step. The block
// is parsed out of the draft as it is now — manual edits renumber the blocks
// the same way — so the click resolves exactly the block the bar named when
// it rendered. Nothing is written to the file: the edit is a manual edit of
// the draft, dirtying it for Save & Mark Resolved.
func (a *app) applyConflictResolution(st *conflictEditorState, index int, side string) {
	st.syncResultDraft()
	buf := st.resultEditor.Buffer
	if buf == nil {
		return
	}
	hunks := git.ParseConflictHunks(st.draft)
	if index < 0 || index >= len(hunks) {
		return
	}
	startOf, _ := resultHunkStartOf(buf)
	edits := conflictResultHunkEdits(hunks[index], side, startOf)
	if len(edits) == 0 {
		return
	}
	buf.Edit(edits...)
	st.syncResultDraft()
	st.userEditSynced()
}

// applyAllConflictResolutions resolves every complete conflict block of the
// current draft to side as a single undoable step. The per-block deletions
// are computed one block at a time — the same edits a click of that block's
// own resolution applies — and applied together, in the offsets of the text
// as it is now: the resolution of the whole strip undoes at once, not block
// by block.
func (a *app) applyAllConflictResolutions(st *conflictEditorState, side string) {
	st.syncResultDraft()
	buf := st.resultEditor.Buffer
	if buf == nil {
		return
	}
	hunks := git.ParseConflictHunks(st.draft)
	if len(hunks) == 0 {
		return
	}
	startOf, _ := resultHunkStartOf(buf)
	var edits []editor.Edit
	for _, hk := range hunks {
		edits = append(edits, conflictResultHunkEdits(hk, side, startOf)...)
	}
	if len(edits) == 0 {
		return
	}
	buf.Edit(edits...)
	st.syncResultDraft()
	st.userEditSynced()
}

// resultDecorations rebuilds the line washes and the action bars of the
// draft's conflict blocks when the buffer's version — or the theme's
// polarity, which picks their colors — changed since they were computed.
// The parse is the draft scan's own, shared with the cards and the count:
// manual edits move, split and drop the blocks exactly as it reads, and a
// recomputation parses nothing the frame already parsed.
func (a *app) resultDecorations(st *conflictEditorState, p palette) {
	buf := st.resultEditor.Buffer
	if buf == nil {
		return
	}
	version := buf.Version()
	if st.resultDecorValid && version == st.resultDecorVer && p.dark == st.resultDecorDark {
		return
	}
	st.resultDecorValid = true
	st.resultDecorVer = version
	st.resultDecorDark = p.dark

	hunks := st.draftScan().blocks
	backgrounds := st.resultBackgrounds[:0]
	for _, hk := range hunks {
		oursEnd := hk.Mid
		if hk.BaseStart >= 0 {
			oursEnd = hk.BaseStart
		}
		fill := func(first, last int, color ui.Color) {
			if first > last || color.A == 0 {
				return
			}
			backgrounds = append(backgrounds, editor.LineBackground{First: first, Last: last, Color: color})
		}
		fill(hk.Start, hk.Start, p.conflictMarker)
		fill(hk.Start+1, oursEnd-1, p.conflictOurs)
		if hk.BaseStart >= 0 {
			fill(hk.BaseStart, hk.BaseStart, p.conflictMarker)
			fill(hk.BaseStart+1, hk.Mid-1, p.conflictBase)
		}
		fill(hk.Mid, hk.Mid, p.conflictMarker)
		fill(hk.Mid+1, hk.End-2, p.conflictTheirs)
		fill(hk.End-1, hk.End-1, p.conflictMarker)
	}
	st.resultBackgrounds = backgrounds
	st.resultEditor.LineBackgrounds = backgrounds

	blocks := st.resultBlocks[:0]
	for i, hk := range hunks {
		n := i + 1
		blocks = append(blocks, editor.Block{
			Line:        hk.Start,
			Above:       true,
			Interactive: true,
			Label:       fmt.Sprintf("Conflict %d actions", n),
			Height:      30,
			Content:     a.conflictActionBarContent(st, n),
		})
	}
	st.resultBlocks = blocks
	st.resultEditor.SetBlocks(blocks)
}

// conflictActionSides lists the three resolution actions shown above every
// conflict block, in display order.
var conflictActionSides = [...]struct {
	name   string
	prefix string
}{
	{"ours", "Use Ours"},
	{"theirs", "Use Theirs"},
	{"both", "Use Both"},
}

type conflictActionButton struct {
	side  string
	label string
	key   string
}

// conflictActionBarContent builds the action bar of conflict block n —
// 1-based, in the order the draft carries the blocks — with its three
// resolution buttons. The row key and per-button labels and keys are computed
// once when the decorations rebuild, so rendering a visible bar allocates no
// strings or slices per frame. KeepFocus keeps the typing in the editor: the
// undo of the resolution is the editor's own.
func (a *app) conflictActionBarContent(st *conflictEditorState, n int) func(c *ui.Context, e ui.Element, b editor.Block) {
	rowKey := fmt.Sprintf("conflict-block-actions-%d", n)
	var buttons [len(conflictActionSides)]conflictActionButton
	for i, s := range conflictActionSides {
		buttons[i] = conflictActionButton{
			side:  s.name,
			label: fmt.Sprintf("%s %d", s.prefix, n),
			key:   fmt.Sprintf("conflict-block-action-%s-%d", s.name, n),
		}
	}
	return func(c *ui.Context, e ui.Element, b editor.Block) {
		busy := a.session.Busy()
		e.FillWidth().Background(a.pal.bg).Children(func() {
			ui.Row(c.Key(rowKey)).
				Height(26).
				FillWidth().
				PaddingX(6).
				Gap(6).
				AlignItems(ui.Center).
				Children(func() {
					for i := range buttons {
						btnInfo := buttons[i]
						btn := ui.Button(c.Key(btnInfo.key), btnInfo.label).
							Label(btnInfo.label).
							FontSize(11).
							Padding(2, 7).
							Disabled(busy).
							KeepFocus()
						if btn.Clicked() && !busy {
							a.applyConflictResolution(st, n-1, btnInfo.side)
						}
					}
				})
		})
	}
}

// conflictResultEditor renders the editable merge result: a code editor over
// the draft, byte for byte what a save writes. The draft synchronizes back
// right after the editor builds so the edits of this very frame — typing,
// undo, an action bar click — are in it before the frame ends.
func (a *app) conflictResultEditor(c *ui.Context, st *conflictEditorState, p palette) {
	ui.Column(c.Key("conflict-result-pane")).Grow(1).Basis(0).MinWidth(0).MinHeight(0).FillHeight().Padding(8, 10, 10, 10).Gap(6).Children(func() {
		ui.Text(c, "Result").FontSize(11).FontWeight(600).TextColor(p.muted).SingleLine().Shrink(0)
		ed := st.resultEditorState()
		// Input reaches the editor outside the frame build, so the buffer can
		// already be ahead of the draft here: sync before the decorations
		// parse, or they would cache the stale text at the new version.
		st.syncResultDraft()
		a.resultDecorations(st, p)
		ed.Font = ui.Font{Family: "monospace", Size: 12}
		ed.LineNumbers = editor.LineNumbersOff
		ed.NoFolding = true
		ed.NoAutoClose = true
		ed.NoIndentGuides = true
		ed.SoftWrap = true
		ed.Label = "Conflict result"
		editor.View(c, ed).Grow(1).Basis(0).FillWidth().MinHeight(80)
		st.syncResultDraft()
		st.userEditSynced()
	})
}
