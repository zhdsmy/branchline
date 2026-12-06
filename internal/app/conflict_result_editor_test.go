package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/zhdsmy/branchline/internal/git"
)

// The merge result editor is a code editor over a byte-faithful buffer: the
// bytes it loads, resolves through the per-block action bars and saves must
// be exactly the bytes the conflict carried, endings included. These tests
// drive the real Merge Hunks view of real conflicted merges.

// twoHunkEOLMergeFixture builds the two-block merge conflict of
// twoHunkMergeFixture with the file's line endings shaped per line. eol is
// the ending the mid lines and the tail share: "\n" the plain LF file,
// "\r\n" a CRLF file, "" a file whose last line has no ending at all. With
// mixed true the mid lines end in LF while the fillers, the tail and git's
// own markers end in CRLF — git writes its markers in the file's dominant
// ending — the shape an insertion-based resolution corrupts either way.
func twoHunkEOLMergeFixture(t *testing.T, repo *gitRepoFixture, eol string, mixed bool) {
	t.Helper()
	fill, mid := "\n", "\n"
	if eol != "" {
		fill, mid = eol, eol
	}
	if mixed {
		fill, mid = "\r\n", "\n"
	}
	tail := fill
	if eol == "" {
		tail = ""
	}
	lines := func(mid1, mid2 string) string {
		var b strings.Builder
		b.WriteString("top" + fill)
		b.WriteString(mid1 + mid)
		for _, filler := range []string{"g1", "g2", "g3", "g4", "g5", "g6", "g7", "g8"} {
			b.WriteString(filler + fill)
		}
		b.WriteString(mid2 + mid)
		b.WriteString("tail" + tail)
		return b.String()
	}
	repo.CommitFile("f.txt", lines("base-mid1", "base-mid2"), "base commit")
	repo.Git("checkout", "-q", "-b", "side")
	repo.CommitFile("f.txt", lines("side-mid1", "side-mid2"), "side edits")
	repo.Git("checkout", "-q", "main")
	repo.CommitFile("f.txt", lines("main-mid1", "main-mid2"), "main edits")
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side"); err == nil {
		t.Fatalf("fixture: merge unexpectedly succeeded: %s", out)
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out == "" {
		t.Fatal("fixture: merge produced no unmerged entries")
	}
}

// resolveExpected computes the bytes resolving every conflict block of raw
// with side produces, resolving the last block first so the indices of the
// earlier ones stand, the same bytes git.ApplyConflictHunk composes.
func resolveExpected(t *testing.T, raw string, side string) string {
	t.Helper()
	text := raw
	for n := git.CountConflictHunks(text); n > 0; n-- {
		applied, ok := git.ApplyConflictHunk(text, n-1, side)
		if !ok {
			t.Fatalf("ApplyConflictHunk(%d, %q) refused", n-1, side)
		}
		text = applied
	}
	return text
}

// saveAndAssertBytes clicks through Save & Mark Resolved and compares the
// working-tree file byte for byte with want, checking the unmerged entries
// are gone.
func saveAndAssertBytes(t *testing.T, h *testHarness, repo *gitRepoFixture, want string) {
	t.Helper()
	mustClick(t, h, "Save and Mark Resolved")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("save and mark resolved failed: %v", err)
	}
	assertFileBytes(t, repo, "f.txt", want)
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out != "" {
		t.Fatalf("unmerged entries survived the save: %q", out)
	}
}

// conflictResultBytes reads the result editor's buffer back with the line
// endings it keeps: the exact bytes a save of the untouched draft writes.
func conflictResultBytes(t *testing.T, h *testHarness) string {
	t.Helper()
	st := editorState(t, h)
	if st.resultEditor.Buffer == nil {
		t.Fatal("result editor has no buffer yet")
	}
	var buf bytes.Buffer
	if _, err := st.resultEditor.Buffer.WriteTo(&buf); err != nil {
		t.Fatalf("read result buffer: %v", err)
	}
	return buf.String()
}

// resolveBothBlocks clicks the action bar button of both blocks, the second
// block first so the first block's number stands: after the resolution the
// remaining block is renumbered to 1.
func resolveBothBlocks(t *testing.T, h *testHarness, side string) {
	t.Helper()
	revealConflictHunk(t, h, 2)
	mustClick(t, h, side+" 2")
	h.ui.Frame()
	revealConflictHunk(t, h, 1)
	mustClick(t, h, side+" 1")
	h.ui.Frame()
}

// revealConflictHunk scrolls the result editor so the action bar of the
// draft's n-th conflict block — 1-based — is on screen for the click. The
// bar sits above the block's opening marker, so the caret line centers it.
func revealConflictHunk(t *testing.T, h *testHarness, n int) {
	t.Helper()
	st := editorState(t, h)
	hunks := git.ParseConflictHunks(st.draft)
	if n < 1 || n > len(hunks) {
		t.Fatalf("reveal: draft carries %d blocks, want block %d", len(hunks), n)
	}
	st.resultEditor.GoTo(editor.Pos{Line: hunks[n-1].Start, Col: 0})
	h.ui.Frame()
}

// TestConflictResultEditorByteFidelityLF resolves both blocks of an LF
// conflict through the action bars and saves: the bytes on disk are byte for
// byte what git.ApplyConflictHunk composes of the raw conflict, and the
// untouched load already carried the raw bytes exactly.
func TestConflictResultEditorByteFidelityLF(t *testing.T) {
	repo := newGitRepo(t, "ceditor-bytes-lf")
	twoHunkEOLMergeFixture(t, repo, "\n", false)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	want := resolveExpected(t, string(raw), "ours")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	st := editorState(t, h)
	if st.draft != string(raw) {
		t.Fatalf("draft does not carry the raw conflict bytes:\ngot  %q\nwant %q", st.draft, raw)
	}
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the raw bytes:\ngot  %q\nwant %q", got, raw)
	}

	resolveBothBlocks(t, h, "Use Ours")
	saveAndAssertBytes(t, h, repo, want)
}

// TestConflictResultEditorByteFidelityCRLF is the CRLF run: a replacement of
// the whole text would lose the carriage returns, so only deletion edits of
// the blocks' own lines can reproduce them.
func TestConflictResultEditorByteFidelityCRLF(t *testing.T) {
	repo := newGitRepo(t, "ceditor-bytes-crlf")
	twoHunkEOLMergeFixture(t, repo, "\r\n", false)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	if !bytes.Contains(raw, []byte("\r\n")) {
		t.Fatalf("fixture: conflict file carries no CRLF: %q", raw)
	}
	want := resolveExpected(t, string(raw), "theirs")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the CRLF bytes:\ngot  %q\nwant %q", got, raw)
	}

	resolveBothBlocks(t, h, "Use Theirs")
	saveAndAssertBytes(t, h, repo, want)
}

// TestConflictResultEditorByteFidelityMixed is the mixed-endings run: git
// writes the markers in LF while the side content keeps its CRLF, so an edit
// inferring endings from either side of the file corrupts the other.
func TestConflictResultEditorByteFidelityMixed(t *testing.T) {
	repo := newGitRepo(t, "ceditor-bytes-mixed")
	twoHunkEOLMergeFixture(t, repo, "\n", true)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	// The file is genuinely mixed: at least one CRLF and at least one lone LF.
	loneLF, crlf := false, false
	for i, b := range raw {
		if b == '\n' {
			if i > 0 && raw[i-1] == '\r' {
				crlf = true
			} else {
				loneLF = true
			}
		}
	}
	if !loneLF || !crlf {
		t.Fatalf("fixture: conflict file is not mixed-endings: %q", raw)
	}
	want := resolveExpected(t, string(raw), "both")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the mixed bytes:\ngot  %q\nwant %q", got, raw)
	}

	resolveBothBlocks(t, h, "Use Both")
	saveAndAssertBytes(t, h, repo, want)
}

// TestConflictResultEditorByteFidelityNoEOL is the no-trailing-newline run:
// the last line of the file is the closing marker's content, ending without
// a line break.
func TestConflictResultEditorByteFidelityNoEOL(t *testing.T) {
	repo := newGitRepo(t, "ceditor-bytes-noeol")
	twoHunkEOLMergeFixture(t, repo, "", false)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	if len(raw) == 0 || raw[len(raw)-1] == '\n' {
		t.Fatalf("fixture: conflict file ends in a newline: %q", raw)
	}
	want := resolveExpected(t, string(raw), "ours")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the no-EOL bytes:\ngot  %q\nwant %q", got, raw)
	}

	resolveBothBlocks(t, h, "Use Ours")
	saveAndAssertBytes(t, h, repo, want)
}

// TestConflictResultEditorToolbarBytesUnaffected composes the resolution with
// the toolbar's whole-file choice, which rewrites the draft the editor holds:
// the composed bytes round-trip through it unchanged.
func TestConflictResultEditorToolbarBytesUnaffected(t *testing.T) {
	repo := newGitRepo(t, "ceditor-bytes-toolbar")
	twoHunkEOLMergeFixture(t, repo, "\n", true)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	hunks := git.ParseConflictHunks(string(raw))
	choices := make([]git.ConflictChoice, len(hunks))
	for i := range choices {
		choices[i].Ours = true
	}
	want := git.ComposeConflictHunks(string(raw), choices)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Use Ours for All Conflicts")
	h.ui.Frame()
	st := editorState(t, h)
	if st.draft != want {
		t.Fatalf("composed draft:\ngot  %q\nwant %q", st.draft, want)
	}
	if got := conflictResultBytes(t, h); got != want {
		t.Fatalf("editor buffer lost bytes of the composed draft:\ngot  %q\nwant %q", got, want)
	}
	saveAndAssertBytes(t, h, repo, want)
}

// TestConflictResultEditorBlockColors checks the line washes the draft's
// conflict blocks carry: ours, the diff3 base, theirs and the marker lines,
// recomputed against the draft's own parse — typing one block away drops its
// colors and renumbers nothing.
func TestConflictResultEditorBlockColors(t *testing.T) {
	repo := newGitRepo(t, "ceditor-colors")
	twoHunkDiff3MergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	st := editorState(t, h)
	p := paletteForTheme(nil)
	hunks := git.ParseConflictHunks(st.draft)
	if len(hunks) != 2 {
		t.Fatalf("draft parse = %d hunks, want 2", len(hunks))
	}
	var want []editor.LineBackground
	for _, hk := range hunks {
		want = append(want, expectedWashLines(hk, p)...)
	}
	if got := st.resultEditor.LineBackgrounds; !slices.Equal(got, want) {
		t.Fatalf("line backgrounds:\ngot  %+v\nwant %+v", got, want)
	}

	// Typing the first block's markers away drops exactly its colors.
	mustClick(t, h, "Conflict result")
	h.ui.Command("selectAll")
	h.ui.Type("resolved one\n" + gitHunkText(st.draft, 1))
	h.ui.Frame()
	st = editorState(t, h)
	remaining := git.ParseConflictHunks(st.draft)
	if len(remaining) != 1 {
		t.Fatalf("draft after manual edit = %d hunks, want 1", len(remaining))
	}
	wantAfter := expectedWashLines(remaining[0], p)
	if got := st.resultEditor.LineBackgrounds; !slices.Equal(got, wantAfter) {
		t.Fatalf("line backgrounds after manual edit:\ngot  %+v\nwant %+v", got, wantAfter)
	}
}

// expectedWashLines is the line washes a conflict block must carry in the
// light palette: the marker lines, ours, the diff3 base and theirs, in the
// order the editor paints them.
func expectedWashLines(hk git.ConflictHunk, p palette) []editor.LineBackground {
	line := func(first, last int, color ui.Color) editor.LineBackground {
		return editor.LineBackground{First: first, Last: last, Color: color}
	}
	var out []editor.LineBackground
	out = append(out, line(hk.Start, hk.Start, p.conflictMarker))
	oursEnd := hk.Mid
	if hk.BaseStart >= 0 {
		oursEnd = hk.BaseStart
	}
	if hk.Start+1 <= oursEnd-1 {
		out = append(out, line(hk.Start+1, oursEnd-1, p.conflictOurs))
	}
	if hk.BaseStart >= 0 {
		out = append(out, line(hk.BaseStart, hk.BaseStart, p.conflictMarker))
		if hk.BaseStart+1 <= hk.Mid-1 {
			out = append(out, line(hk.BaseStart+1, hk.Mid-1, p.conflictBase))
		}
	}
	out = append(out, line(hk.Mid, hk.Mid, p.conflictMarker))
	if hk.Mid+1 <= hk.End-2 {
		out = append(out, line(hk.Mid+1, hk.End-2, p.conflictTheirs))
	}
	out = append(out, line(hk.End-1, hk.End-1, p.conflictMarker))
	return out
}

// gitHunkText rewrites text to the conflict hunk index alone: every line but
// the block's dropped, so a draft typed from it carries exactly that block.
func gitHunkText(text string, index int) string {
	hunks := git.ParseConflictHunks(text)
	if index < 0 || index >= len(hunks) {
		return ""
	}
	lines := strings.SplitAfter(text, "\n")
	var b strings.Builder
	for i := hunks[index].Start; i < hunks[index].End && i < len(lines); i++ {
		b.WriteString(lines[i])
	}
	return b.String()
}

// TestConflictResultEditorActionButtons exercises each action bar button on
// the second block only: the first block keeps its markers and lines byte for
// byte, and the draft outside it matches git.ApplyConflictHunk of index 1.
func TestConflictResultEditorActionButtons(t *testing.T) {
	for _, side := range []struct {
		name   string
		button string
	}{
		{"ours", "Use Ours 2"},
		{"theirs", "Use Theirs 2"},
		{"both", "Use Both 2"},
	} {
		t.Run(side.name, func(t *testing.T) {
			repo := newGitRepo(t, "ceditor-actions-"+side.name)
			twoHunkMergeFixture(t, repo)

			raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
			if err != nil {
				t.Fatalf("fixture: read conflicted f.txt: %v", err)
			}
			want, ok := git.ApplyConflictHunk(string(raw), 1, side.name)
			if !ok {
				t.Fatalf("fixture: ApplyConflictHunk(1, %q) refused", side.name)
			}

			h := openConflictedMerge(t, repo)
			selectConflictRow(t, h, "f.txt")
			openMergeHunks(t, h)

			revealConflictHunk(t, h, 2)
			mustClick(t, h, side.button)
			h.ui.Frame()
			st := editorState(t, h)
			if st.draft != want {
				t.Fatalf("draft after %s:\ngot  %q\nwant %q", side.button, st.draft, want)
			}
			if !st.draftDirty {
				t.Fatalf("%s did not count as a manual edit", side.button)
			}
			// The first block is untouched: one conflict remains, and the
			// action bar it carried is renumbered — no block 2 exists anymore.
			if git.CountConflictHunks(st.draft) != 1 {
				t.Fatalf("draft carries %d blocks after %s, want 1", git.CountConflictHunks(st.draft), side.button)
			}
			revealConflictHunk(t, h, 1)
			if _, ok := h.ui.AccessByRole(ui.RoleButton, "Use Ours 2"); ok {
				t.Fatalf("stale block-2 button survived %s", side.button)
			}
			if _, ok := h.ui.AccessByRole(ui.RoleButton, "Use Ours 1"); !ok {
				t.Fatal("remaining block not renumbered to 1")
			}
			if btn := saveButton(t, h); !btn.Disabled {
				t.Fatalf("save enabled with the first block unresolved after %s", side.button)
			}
		})
	}
}

// TestConflictResultEditorActionAfterManualEdit numbers the action bars by
// the draft's own blocks, not by the inspection's: typing the first block
// away renumbers the second one to 1, and its bar resolves exactly it.
func TestConflictResultEditorActionAfterManualEdit(t *testing.T) {
	repo := newGitRepo(t, "ceditor-action-manual")
	twoHunkMergeFixture(t, repo)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	// The hand edit drops the first block entirely: what the draft keeps is
	// the second block alone, now its first. Resolving it to ours is
	// ApplyConflictHunk of the hand-edited draft at index 0.
	edited := "resolved one\nresolved two\nresolved three\n" + gitHunkText(string(raw), 1)
	want, ok := git.ApplyConflictHunk(edited, 0, "ours")
	if !ok {
		t.Fatal("fixture: apply ours on the hand-edited draft refused")
	}

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Conflict result")
	h.ui.Command("selectAll")
	h.ui.Type(edited)
	h.ui.Frame()
	st := editorState(t, h)
	if git.CountConflictHunks(st.draft) != 1 {
		t.Fatalf("hand-edited draft carries %d blocks, want 1", git.CountConflictHunks(st.draft))
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Use Ours 2"); ok {
		t.Fatal("stale block-2 button survived the renumbering hand edit")
	}

	revealConflictHunk(t, h, 1)
	mustClick(t, h, "Use Ours 1")
	h.ui.Frame()
	st = editorState(t, h)
	if st.draft != want {
		t.Fatalf("draft after Use Ours 1 of the renumbered block:\ngot  %q\nwant %q", st.draft, want)
	}
	if git.HasConflictMarkers(st.draft) {
		t.Fatalf("markers survived the resolution of the only block: %q", st.draft)
	}
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatal("save disabled after resolving the renumbered block")
	}
}

// TestConflictResultEditorActionUndo resolves a block through its action bar
// and takes it back with the editor's undo: the raw conflict returns byte for
// byte in one step.
func TestConflictResultEditorActionUndo(t *testing.T) {
	repo := newGitRepo(t, "ceditor-action-undo")
	twoHunkMergeFixture(t, repo)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	// Focus the editor, then resolve block 1: undo is the editor's own.
	mustClick(t, h, "Conflict result")
	h.ui.Frame()
	revealConflictHunk(t, h, 1)
	mustClick(t, h, "Use Both 1")
	h.ui.Frame()
	st := editorState(t, h)
	if git.CountConflictHunks(st.draft) != 1 {
		t.Fatalf("Use Both 1 left %d blocks, want 1", git.CountConflictHunks(st.draft))
	}

	h.ui.Command("undo")
	h.ui.Frame()
	st = editorState(t, h)
	if st.draft != string(raw) {
		t.Fatalf("undo did not restore the raw conflict:\ngot  %q\nwant %q", st.draft, raw)
	}
	if git.CountConflictHunks(st.draft) != 2 {
		t.Fatalf("undo left %d blocks, want 2", git.CountConflictHunks(st.draft))
	}
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("undo bytes do not round-trip:\ngot  %q\nwant %q", got, raw)
	}
}

// TestConflictResultEditorActionDisabledBusy disables the action bar buttons
// while a write runs, exactly as the save of the same toolbar is.
func TestConflictResultEditorActionDisabledBusy(t *testing.T) {
	repo := newGitRepo(t, "ceditor-action-busy")
	twoHunkMergeFixture(t, repo)
	repo.WriteFile("other.txt", "other\n")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	revealConflictHunk(t, h, 1)
	h.queue.PauseWorkers()
	mustClick(t, h, "Stage other.txt")
	worker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		h.queue.ReleaseWorker(worker)
		h.drain()
		t.Fatal("session not busy while the stage worker is held")
	}
	for _, label := range []string{"Use Ours 1", "Use Theirs 1", "Use Both 1"} {
		if btn, ok := h.ui.AccessByRole(ui.RoleButton, label); !ok || !btn.Disabled {
			t.Fatalf("busy action button %q = %+v found=%v, want present and disabled", label, btn, ok)
		}
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(worker)
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Use Ours 1"); !ok || btn.Disabled {
		t.Fatalf("action button after busy = %+v found=%v, want enabled", btn, ok)
	}
}

// TestConflictResultEditorDraftSync checks the two directions of the draft
// synchronization: a card button's resolved draft shows in the editor, and
// typing into the editor lands in the draft and marks it dirty.
func TestConflictResultEditorDraftSync(t *testing.T) {
	repo := newGitRepo(t, "ceditor-sync")
	twoHunkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Conflict 1: Use Ours")
	h.ui.Frame()
	st := editorState(t, h)
	if got := conflictResultBytes(t, h); got != st.draft {
		t.Fatalf("editor content diverged from the resolved draft:\neditor %q\ndraft  %q", got, st.draft)
	}

	mustClick(t, h, "Conflict result")
	h.ui.Command("selectAll")
	h.ui.Type("hand written\n")
	h.ui.Frame()
	st = editorState(t, h)
	if st.draft != "hand written\n" {
		t.Fatalf("typed draft = %q, want hand written", st.draft)
	}
	if !st.draftDirty {
		t.Fatal("typing did not mark the draft dirty")
	}
	if got := conflictResultBytes(t, h); got != st.draft {
		t.Fatalf("editor content diverged after typing:\neditor %q\ndraft  %q", got, st.draft)
	}
}

// TestConflictResultEditorActionSaveEndToEnd resolves every block through
// the action bars and saves: the conflict leaves the index and the committed
// resolution is exactly what the editor held.
func TestConflictResultEditorActionSaveEndToEnd(t *testing.T) {
	repo := newGitRepo(t, "ceditor-action-save")
	twoHunkMergeFixture(t, repo)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	first, ok := git.ApplyConflictHunk(string(raw), 1, "both")
	if !ok {
		t.Fatal("fixture: apply both on block 2 refused")
	}
	want, ok := git.ApplyConflictHunk(first, 0, "ours")
	if !ok {
		t.Fatal("fixture: apply ours on block 1 refused")
	}

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if !h.ui.HasText("The result still contains conflict markers.") {
		t.Fatalf("marker hint missing before resolution; texts=%q", h.ui.Texts())
	}

	revealConflictHunk(t, h, 2)
	mustClick(t, h, "Use Both 2")
	h.ui.Frame()
	revealConflictHunk(t, h, 1)
	mustClick(t, h, "Use Ours 1")
	h.ui.Frame()
	if h.ui.HasText("The result still contains conflict markers.") {
		t.Fatalf("marker hint survived the last resolution; texts=%q", h.ui.Texts())
	}
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatal("save disabled with every block resolved")
	}
	saveAndAssertBytes(t, h, repo, want)
	if status := repo.Git("status", "--porcelain"); !strings.HasPrefix(strings.TrimSpace(status), "M  f.txt") &&
		!strings.Contains(status, "M  f.txt") {
		t.Fatalf("f.txt not staged modified after the save: %q", status)
	}
}

// --- SSH loopback ---

// TestConflictResultEditorActionBarMergeLoopbackSSH runs the action bar and
// the save over the wire: the remote working tree carries exactly the bytes
// the resolution composed.
func TestConflictResultEditorActionBarMergeLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	remoteTwoHunkConflictFixture(t, srv, repo.Path)

	raw := srv.ReadFile(t, repo.Path, "m.txt")
	first, ok := git.ApplyConflictHunk(string(raw), 1, "theirs")
	if !ok {
		t.Fatal("fixture: apply theirs on block 2 refused")
	}
	want, ok := git.ApplyConflictHunk(first, 0, "ours")
	if !ok {
		t.Fatal("fixture: apply ours on block 1 refused")
	}

	h := openSSHConflict(t, repo)
	selectConflictRow(t, h, "m.txt")
	openMergeHunks(t, h)

	revealConflictHunk(t, h, 2)
	mustClick(t, h, "Use Theirs 2")
	h.ui.Frame()
	revealConflictHunk(t, h, 1)
	mustClick(t, h, "Use Ours 1")
	h.ui.Frame()
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatal("SSH save disabled with every block resolved")
	}
	mustClick(t, h, "Save and Mark Resolved")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH save and mark resolved failed: %v", err)
	}
	if got := srv.ReadFile(t, repo.Path, "m.txt"); string(got) != want {
		t.Fatalf("SSH m.txt after save:\ngot  %q\nwant %q", string(got), want)
	}
	if out := srv.RunGit(t, repo.Path, "ls-files", "-u"); strings.TrimSpace(out) != "" {
		t.Fatalf("SSH unmerged entries survived the save: %q", out)
	}
}

// TestConflictResultEditorActionBarPickLoopbackSSH runs the same flow over
// the cherry-pick conflict, where the operation banner is in progress.
func TestConflictResultEditorActionBarPickLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	remoteTwoHunkPickConflictFixture(t, srv, repo.Path)

	raw := srv.ReadFile(t, repo.Path, "m.txt")
	first, ok := git.ApplyConflictHunk(string(raw), 1, "ours")
	if !ok {
		t.Fatal("fixture: apply ours on block 2 refused")
	}
	want, ok := git.ApplyConflictHunk(first, 0, "both")
	if !ok {
		t.Fatal("fixture: apply both on block 1 refused")
	}

	h := openSSHConflict(t, repo)
	selectConflictRow(t, h, "m.txt")
	openMergeHunks(t, h)

	revealConflictHunk(t, h, 2)
	mustClick(t, h, "Use Ours 2")
	h.ui.Frame()
	revealConflictHunk(t, h, 1)
	mustClick(t, h, "Use Both 1")
	h.ui.Frame()
	mustClick(t, h, "Save and Mark Resolved")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH save and mark resolved failed: %v", err)
	}
	if got := srv.ReadFile(t, repo.Path, "m.txt"); string(got) != want {
		t.Fatalf("SSH m.txt after save:\ngot  %q\nwant %q", string(got), want)
	}
	if out := srv.RunGit(t, repo.Path, "ls-files", "-u"); strings.TrimSpace(out) != "" {
		t.Fatalf("SSH unmerged entries survived the save: %q", out)
	}
}

// TestConflictResultHunkEditsByteEquivalence compares the buffer's line-deletion
// edits directly against git.ApplyConflictHunk across every side, diff3 vs
// two-way blocks, empty sides, mixed line endings, and closing markers sitting
// on the last line without a trailing newline, plus single-step undo and
// untouched buffer round-trips including the empty file.
func TestConflictResultHunkEditsByteEquivalence(t *testing.T) {
	bufferBytes := func(t *testing.T, buf *editor.Buffer) string {
		t.Helper()
		var out bytes.Buffer
		if _, err := buf.WriteTo(&out); err != nil {
			t.Fatalf("buffer WriteTo: %v", err)
		}
		return out.String()
	}

	// Untouched round-trips through NewBuffer and Reset preserve bytes exactly.
	for _, sample := range []struct {
		name string
		text string
	}{
		{"empty", ""},
		{"lf", "a\nb\n"},
		{"crlf", "a\r\nb\r\n"},
		{"mixed", "a\r\nb\nc\r\n"},
		{"noeol", "a\r\nb\nc"},
	} {
		t.Run("roundtrip/"+sample.name, func(t *testing.T) {
			buf := editor.NewBuffer(sample.text)
			if got := bufferBytes(t, buf); got != sample.text {
				t.Fatalf("NewBuffer round-trip = %q, want %q", got, sample.text)
			}
			buf.Reset("other\r\n")
			buf.Reset(sample.text)
			if got := bufferBytes(t, buf); got != sample.text {
				t.Fatalf("Reset round-trip = %q, want %q", got, sample.text)
			}
		})
	}

	cases := []struct {
		name string
		text string
	}{
		{
			name: "lf-2way",
			text: "top\n<<<<<<< HEAD\nours1\nours2\n=======\ntheirs1\n>>>>>>> side\ntail\n",
		},
		{
			name: "lf-diff3",
			text: "top\n<<<<<<< HEAD\nours1\n||||||| base\nbase1\nbase2\n=======\ntheirs1\ntheirs2\n>>>>>>> side\ntail\n",
		},
		{
			name: "crlf-2way",
			text: "top\r\n<<<<<<< HEAD\r\nours1\r\n=======\r\ntheirs1\r\n>>>>>>> side\r\ntail\r\n",
		},
		{
			name: "crlf-diff3",
			text: "top\r\n<<<<<<< HEAD\r\nours1\r\n||||||| base\r\nbase1\r\n=======\r\ntheirs1\r\n>>>>>>> side\r\ntail\r\n",
		},
		{
			name: "mixed-markers-lf-body-crlf",
			text: "top\r\n<<<<<<< HEAD\nours1\r\nours2\n=======\ntheirs1\r\n>>>>>>> side\ntail\r\n",
		},
		{
			name: "mixed-markers-crlf-body-lf-diff3",
			text: "top\n<<<<<<< HEAD\r\nours1\n||||||| base\r\nbase1\r\nbase2\n=======\r\ntheirs1\n>>>>>>> side\r\ntail\n",
		},
		{
			name: "noeol-closing-marker-last-lf-2way",
			text: "top\n<<<<<<< HEAD\nours1\n=======\ntheirs1\n>>>>>>> side",
		},
		{
			name: "noeol-closing-marker-last-crlf-2way",
			text: "top\r\n<<<<<<< HEAD\r\nours1\r\n=======\r\ntheirs1\r\n>>>>>>> side",
		},
		{
			name: "noeol-closing-marker-last-mixed-diff3",
			text: "top\r\n<<<<<<< HEAD\nours1\r\n||||||| base\r\nbase1\n=======\r\ntheirs1\n>>>>>>> side",
		},
		{
			name: "noeol-closing-marker-last-empty-ours-zero-bytes",
			text: "<<<<<<< HEAD\r\n=======\r\ntheirs1\n>>>>>>> side",
		},
		{
			name: "noeol-closing-marker-last-empty-theirs-zero-bytes",
			text: "<<<<<<< HEAD\nours1\r\n=======\n>>>>>>> side",
		},
		{
			name: "noeol-closing-marker-last-empty-ours-diff3",
			text: "<<<<<<< HEAD\n||||||| base\nbase1\n=======\ntheirs1\n>>>>>>> side",
		},
		{
			name: "empty-base-diff3",
			text: "top\n<<<<<<< HEAD\nours1\n||||||| base\n=======\ntheirs1\n>>>>>>> side\ntail",
		},
		{
			name: "empty-both-diff3",
			text: "top\r\n<<<<<<< HEAD\r\n||||||| base\r\nbase1\r\n=======\r\n>>>>>>> side\r\ntail",
		},
		{
			name: "multi-hunk-mixed-noeol",
			text: "<<<<<<< HEAD\r\na1\n=======\nb1\r\n>>>>>>> side\nmid\r\n<<<<<<< HEAD\na2\r\n||||||| base\nbase2\n=======\nb2\n>>>>>>> side",
		},
	}

	for _, tc := range cases {
		hunks := git.ParseConflictHunks(tc.text)
		if len(hunks) == 0 {
			t.Fatalf("case %s parsed 0 hunks", tc.name)
		}
		for idx, hk := range hunks {
			for _, side := range []string{"ours", "theirs", "both"} {
				name := tc.name + "/" + side
				if len(hunks) > 1 {
					name += "/" + string(rune('1'+idx))
				}
				t.Run(name, func(t *testing.T) {
					want, ok := git.ApplyConflictHunk(tc.text, idx, side)
					if !ok {
						t.Fatalf("ApplyConflictHunk(%d, %q) returned false", idx, side)
					}
					buf := editor.NewBuffer(tc.text)
					snap := buf.Snapshot()
					count := snap.LineCount()
					startOf := func(line int) int {
						if line >= count {
							return snap.Len()
						}
						return snap.LineStart(line)
					}
					edits := conflictResultHunkEdits(hk, side, startOf)
					if len(edits) == 0 {
						t.Fatal("conflictResultHunkEdits returned no edits")
					}
					buf.Edit(edits...)
					if got := bufferBytes(t, buf); got != want {
						t.Fatalf("resolved bytes:\ngot  %q\nwant %q", got, want)
					}
					if !buf.Undo() {
						t.Fatal("single-step undo refused")
					}
					if restored := bufferBytes(t, buf); restored != tc.text {
						t.Fatalf("undo bytes:\ngot  %q\nwant %q", restored, tc.text)
					}
				})
			}
		}
	}
}

// TestConflictResultEditorSameFrameSyncAndRefresh checks that typing or undoing
// in the code editor synchronizes the draft, dirty state, progress badge,
// marker warning, and Save button enablement in the very same frame without
// waiting for a follow-up frame, and that a background status refresh landing
// right after typing never overwrites what the user typed.
func TestConflictResultEditorSameFrameSyncAndRefresh(t *testing.T) {
	repo := newGitRepo(t, "ceditor-same-frame")
	twoHunkMergeFixture(t, repo)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	st := editorState(t, h)
	if st.draftDirty {
		t.Fatal("fresh merge view started dirty")
	}
	if btn := saveButton(t, h); !btn.Disabled {
		t.Fatal("save enabled before resolving markers")
	}

	// Typing a clean resolution updates every consumer on the input's own frame
	// (no extra h.ui.Frame call).
	mustClick(t, h, "Conflict result")
	h.ui.Command("selectAll")
	h.ui.Type("clean manual result\n")
	st = editorState(t, h)
	if st.draft != "clean manual result\n" {
		t.Fatalf("same-frame draft after typing = %q", st.draft)
	}
	if !st.draftDirty {
		t.Fatal("same-frame typing did not mark draft dirty")
	}
	if h.ui.HasText("The result still contains conflict markers.") {
		t.Fatalf("same-frame marker warning survived clean typing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("All conflicts resolved") {
		t.Fatalf("same-frame header did not switch to All conflicts resolved; texts=%q", h.ui.Texts())
	}
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatal("same-frame save stayed disabled after clean typing")
	}

	// Undoing restores the markers and disables Save on that very same frame.
	h.ui.Command("undo")
	st = editorState(t, h)
	if st.draft != string(raw) {
		t.Fatalf("same-frame draft after undo:\ngot  %q\nwant %q", st.draft, raw)
	}
	if !h.ui.HasText("The result still contains conflict markers.") {
		t.Fatalf("same-frame marker warning missing after undo; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("2 conflicts") {
		t.Fatalf("same-frame header missing 2 conflicts after undo; texts=%q", h.ui.Texts())
	}
	if btn := saveButton(t, h); !btn.Disabled {
		t.Fatal("same-frame save stayed enabled after undo restored markers")
	}

	// Typing while a background status refresh is in flight must survive the
	// refresh completion without being overwritten.
	repo2 := newGitRepo(t, "ceditor-refresh-race")
	twoHunkMergeFixture(t, repo2)
	h2 := openConflictedMerge(t, repo2)
	selectConflictRow(t, h2, "f.txt")
	openMergeHunks(t, h2)
	beforeRev := editorState(t, h2).loadedRev
	mustClick(t, h2, "Conflict result")

	repo2.WriteFile("unrelated.txt", "bump status rev\n")
	h2.app.session.Reload()
	h2.queue.Drain(t)
	h2.queue.PauseWorkers()
	h2.ui.Frame()
	worker := h2.queue.WaitWorker(t)
	h2.ui.Command("selectAll")
	h2.ui.Type("typed-during-refresh\n")
	h2.queue.ResumeWorkers()
	h2.queue.ReleaseWorker(worker)
	h2.drain()

	st2 := editorState(t, h2)
	if st2.draft != "typed-during-refresh\n" || !st2.draftDirty {
		t.Fatalf("background refresh overwrote typed draft: draft=%q dirty=%v", st2.draft, st2.draftDirty)
	}
	if st2.loadedRev <= beforeRev {
		t.Fatalf("background refresh did not renew inspection: before=%d after=%d", beforeRev, st2.loadedRev)
	}
}

// TestConflictResultEditorResetClearsUndo verifies that reseeding the draft
// when the same file's conflict identity changes (for example aborting a merge
// and merging another branch that conflicts on the same path) resets the same
// editor buffer and clears its undo history, and that undoing a subsequent
// action-bar edit stops at that reseeded state without crossing the Reset.
func TestConflictResultEditorResetClearsUndo(t *testing.T) {
	repo := newGitRepo(t, "ceditor-reset-undo")
	twoHunkMergeFixture(t, repo)

	// Prepare a second conflicting branch off the common base commit (HEAD~1)
	// with different content on f.txt so a later merge produces a distinct
	// ConflictIdentity on the same path.
	baseRev := strings.TrimSpace(repo.Git("rev-parse", "HEAD~1"))
	repo.Git("branch", "side2", baseRev)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Conflict result")
	revealConflictHunk(t, h, 2)
	mustClick(t, h, "Use Both 2")
	h.ui.Frame()
	st := editorState(t, h)
	if !st.resultEditor.Buffer.CanUndo() {
		t.Fatal("action bar edit did not record an undo step")
	}
	bufBefore := st.resultEditor.Buffer

	// Externally abort the first merge, commit a distinct edit on side2, and
	// merge side2 into main: f.txt conflicts again with a new ConflictIdentity.
	repo.Git("merge", "--abort")
	repo.Git("checkout", "-q", "side2")
	repo.WriteFile("f.txt", "top\nside2-mid1\ng1\ng2\ng3\ng4\ng5\ng6\ng7\ng8\nside2-mid2\ntail\n")
	repo.Git("commit", "-q", "-a", "-m", "side2 edits")
	repo.Git("checkout", "-q", "main")
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side2"); err == nil {
		t.Fatalf("fixture: second merge unexpectedly succeeded: %s", out)
	}
	raw2, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read second conflicted f.txt: %v", err)
	}
	updated := string(raw2)

	// Add an untracked file so the status revision advances along with the new
	// conflict identity, triggering a fresh inspection of f.txt.
	repo.WriteFile("bump.txt", "bump\n")
	h.app.session.Reload()
	h.drain()
	h.drain()

	st = editorState(t, h)
	if st.resultEditor.Buffer != bufBefore {
		t.Fatal("same-file reseed replaced the buffer instead of calling Reset")
	}
	if st.draft != updated {
		t.Fatalf("reseed did not load the updated conflict:\ngot  %q\nwant %q", st.draft, updated)
	}
	if st.resultEditor.Buffer.CanUndo() {
		t.Fatal("reseed left undo history across Reset")
	}
	mustClick(t, h, "Conflict result")
	h.ui.Command("undo")
	h.ui.Frame()
	if st = editorState(t, h); st.draft != updated {
		t.Fatalf("undo right after Reset altered draft:\ngot  %q\nwant %q", st.draft, updated)
	}

	// Resolving a block via its action bar can be undone back to the reseeded
	// draft, and a second undo does not cross the Reset.
	revealConflictHunk(t, h, 1)
	mustClick(t, h, "Use Theirs 1")
	h.ui.Frame()
	if st = editorState(t, h); st.draft == updated {
		t.Fatal("Use Theirs 1 did not change the reseeded draft")
	}
	h.ui.Command("undo")
	h.ui.Frame()
	if st = editorState(t, h); st.draft != updated {
		t.Fatalf("first undo after action bar did not return to reseeded draft:\ngot  %q\nwant %q", st.draft, updated)
	}
	h.ui.Command("undo")
	h.ui.Frame()
	if st = editorState(t, h); st.draft != updated {
		t.Fatalf("second undo crossed Reset:\ngot  %q\nwant %q", st.draft, updated)
	}
}

// TestConflictResultEditorSteadyStateNoAlloc verifies that when the buffer
// version and theme polarity are unchanged, syncResultDraft and
// resultDecorations allocate nothing.
func TestConflictResultEditorSteadyStateNoAlloc(t *testing.T) {
	repo := newGitRepo(t, "ceditor-noalloc")
	twoHunkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	st := editorState(t, h)
	p := paletteForTheme(nil)
	st.syncResultDraft()
	h.app.resultDecorations(st, p)
	allocs := testing.AllocsPerRun(20, func() {
		st.syncResultDraft()
		h.app.resultDecorations(st, p)
	})
	if allocs != 0 {
		t.Fatalf("steady-state syncResultDraft+resultDecorations allocated %v times, want 0", allocs)
	}
}
