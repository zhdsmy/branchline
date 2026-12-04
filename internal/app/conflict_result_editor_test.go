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

// TestConflictResultEditorByteFidelityLF loads an LF conflict without
// touching the editor: the draft the save writes is byte for byte the
// conflict the merge left in the worktree.
func TestConflictResultEditorByteFidelityLF(t *testing.T) {
	repo := newGitRepo(t, "ceditor-bytes-lf")
	twoHunkEOLMergeFixture(t, repo, "\n", false)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}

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
}

// TestConflictResultEditorByteFidelityCRLF is the CRLF load: the buffer
// remembers the carriage returns of every line and writes them back exactly.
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

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the CRLF bytes:\ngot  %q\nwant %q", got, raw)
	}
}

// TestConflictResultEditorByteFidelityMixed is the mixed-endings load: git
// writes the markers in one ending while the sides keep the other, and the
// buffer holds each line's own.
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

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the mixed bytes:\ngot  %q\nwant %q", got, raw)
	}
}

// TestConflictResultEditorByteFidelityNoEOL is the no-trailing-newline load:
// the file ends in the closing marker's content without a line break.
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

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)
	if got := conflictResultBytes(t, h); got != string(raw) {
		t.Fatalf("editor buffer does not round-trip the no-EOL bytes:\ngot  %q\nwant %q", got, raw)
	}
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

	mustClick(t, h, "All Ours")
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

