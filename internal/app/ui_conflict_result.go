package app

import (
	"bytes"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The merge result is a code editor over the draft. The draft string stays
// the bytes a save writes; the editor is its view, synchronized in both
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
// composed — the load, a recompute or a reset. Reset keeps the line endings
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

// conflictResultEditor renders the editable merge result: a code editor over
// the draft, byte for byte what a save writes. The draft synchronizes back
// right after the editor builds so the edits of this very frame — typing or
// undo — are in it before the frame ends.
func (a *app) conflictResultEditor(c *ui.Context, st *conflictEditorState, p palette) {
	ui.Column(c.Key("conflict-result-pane")).Grow(1).Basis(0).MinWidth(0).MinHeight(0).FillHeight().Padding(8, 10, 10, 10).Gap(6).Children(func() {
		ui.Text(c, "Result").FontSize(11).FontWeight(600).TextColor(p.muted).SingleLine().Shrink(0)
		ed := st.resultEditorState()
		// Input reaches the editor outside the frame build, so the buffer can
		// already be ahead of the draft here: sync before the frame reads it.
		st.syncResultDraft()
		ed.Font = ui.Font{Family: "monospace", Size: 12}
		ed.LineNumbers = editor.LineNumbersOff
		ed.NoFolding = true
		ed.NoAutoClose = true
		ed.NoIndentGuides = true
		ed.SoftWrap = true
		ed.Label = "Conflict result"
		editor.View(c, ed).Grow(1).Basis(0).FillWidth().MinHeight(80)
		st.syncResultDraft()
	})
}
