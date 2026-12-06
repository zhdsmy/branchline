package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/zhdsmy/branchline/internal/git"
)

// TestConflictMergeDraftCardButtonKeepsManualEdit types a line of text
// outside every conflict block, then resolves the second block with the
// Use Theirs button of its card: the edit is a pure deletion of the
// block's own lines through the same path the action bar takes, so the
// typed text survives and the resolved draft is byte for byte the hand
// edited draft with the second block resolved — carriage returns of a
// CRLF file included.
func TestConflictMergeDraftCardButtonKeepsManualEdit(t *testing.T) {
	for _, eol := range []struct {
		name string
		eol  string
	}{
		{"lf", "\n"},
		{"crlf", "\r\n"},
	} {
		t.Run(eol.name, func(t *testing.T) {
			repo := newGitRepo(t, "cmerge-card-manual-"+eol.name)
			twoHunkEOLMergeFixture(t, repo, eol.eol, false)

			h := openConflictedMerge(t, repo)
			selectConflictRow(t, h, "f.txt")
			openMergeHunks(t, h)

			mustClick(t, h, "Conflict result")
			st := editorState(t, h)
			st.resultEditor.GoTo(editor.Pos{Line: 0, Col: 0})
			h.ui.Type("user note\n")
			h.ui.Frame()
			// The typed draft as the buffer wrote it is the resolution's base:
			// its own newline takes the ending of the line it splits, which a
			// precomputed oracle cannot predict.
			st = editorState(t, h)
			edited := st.draft
			if !strings.HasPrefix(edited, "user note") {
				t.Fatalf("fixture: typed draft does not start with the note: %q", edited)
			}
			want, ok := git.ApplyConflictHunk(edited, 1, "theirs")
			if !ok {
				t.Fatal("fixture: apply theirs on block 2 of the edited draft refused")
			}

			mustClick(t, h, "Conflict 2: Use Theirs")
			h.ui.Frame()
			st = editorState(t, h)
			if st.draft != want {
				t.Fatalf("draft after Conflict 2: Use Theirs:\ngot  %q\nwant %q", st.draft, want)
			}
			if !strings.Contains(st.draft, "user note") {
				t.Fatalf("the typed text did not survive the card resolution: %q", st.draft)
			}
		})
	}
}

// TestConflictMergeDraftCardButtonUndo resolves a block with its card
// button and takes it back with the result editor's undo: the block
// returns to the draft, and the card and the count return with it,
// because both read the draft alone.
func TestConflictMergeDraftCardButtonUndo(t *testing.T) {
	repo := newGitRepo(t, "cmerge-card-undo")
	twoHunkMergeFixture(t, repo)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Conflict result")
	h.ui.Frame()
	mustClick(t, h, "Conflict 1: Use Ours")
	h.ui.Frame()
	if got := countExactText(h.ui, "Conflict 1"); got != 1 {
		t.Fatalf("Conflict 1 cards after the card resolution = %d, want 1", got)
	}
	if got := mergeViewCount(t, h); got != "1/1" {
		t.Fatalf("count after the card resolution = %q, want 1/1", got)
	}

	h.ui.Command("undo")
	h.ui.Frame()
	st := editorState(t, h)
	if st.draft != string(raw) {
		t.Fatalf("undo after the card resolution did not restore the raw conflict:\ngot  %q\nwant %q", st.draft, raw)
	}
	if got := countExactText(h.ui, "Conflict 1"); got != 1 || countExactText(h.ui, "Conflict 2") != 1 {
		t.Fatalf("cards after undo = %d/%d, want both blocks back; texts=%q", got, countExactText(h.ui, "Conflict 2"), h.ui.Texts())
	}
	if got := mergeViewCount(t, h); got != "1/2" {
		t.Fatalf("count after undo = %q, want 1/2", got)
	}
}

// TestConflictMergeDraftCardButtonSave resolves every block with the card
// buttons and saves: the bytes in the working tree are the draft the
// buttons composed, byte for byte what git.ApplyConflictHunk composes of
// the raw conflict — carriage returns of a CRLF file included.
func TestConflictMergeDraftCardButtonSave(t *testing.T) {
	for _, eol := range []struct {
		name string
		eol  string
	}{
		{"lf", "\n"},
		{"crlf", "\r\n"},
	} {
		t.Run(eol.name, func(t *testing.T) {
			repo := newGitRepo(t, "cmerge-card-save-"+eol.name)
			twoHunkEOLMergeFixture(t, repo, eol.eol, false)

			raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
			if err != nil {
				t.Fatalf("fixture: read conflicted f.txt: %v", err)
			}
			first, ok := git.ApplyConflictHunk(string(raw), 1, "theirs")
			if !ok {
				t.Fatal("fixture: apply theirs on block 2 refused")
			}
			want, ok := git.ApplyConflictHunk(first, 0, "both")
			if !ok {
				t.Fatal("fixture: apply both on block 1 refused")
			}

			h := openConflictedMerge(t, repo)
			selectConflictRow(t, h, "f.txt")
			openMergeHunks(t, h)

			mustClick(t, h, "Conflict 2: Use Theirs")
			h.ui.Frame()
			mustClick(t, h, "Conflict 1: Use Both")
			h.ui.Frame()
			if btn := saveButton(t, h); btn.Disabled {
				t.Fatal("save disabled with every block resolved through the cards")
			}
			saveAndAssertBytes(t, h, repo, want)
		})
	}
}

// TestConflictMergeDraftBulkOneUndoStep types a line of text outside every
// conflict block and resolves every remaining block at once with the
// toolbar's All Ours button: the typed text survives, every block is
// resolved, and the count reads "All conflicts resolved". One undo of the
// result editor — the bulk resolution is a single edit, not one per block —
// brings every block back with its card and the 1/2 count. All Theirs then
// resolves the same blocks to their side.
func TestConflictMergeDraftBulkOneUndoStep(t *testing.T) {
	repo := newGitRepo(t, "cmerge-bulk-undo")
	twoHunkMergeFixture(t, repo)

	raw, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("fixture: read conflicted f.txt: %v", err)
	}
	edited := "user note\n" + string(raw)
	wantOurs := resolveExpected(t, edited, "ours")
	wantTheirs := resolveExpected(t, edited, "theirs")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	mustClick(t, h, "Conflict result")
	st := editorState(t, h)
	st.resultEditor.GoTo(editor.Pos{Line: 0, Col: 0})
	h.ui.Type("user note\n")
	h.ui.Frame()

	mustClick(t, h, "Use Ours for All Conflicts")
	h.ui.Frame()
	st = editorState(t, h)
	if st.draft != wantOurs {
		t.Fatalf("draft after All Ours:\ngot  %q\nwant %q", st.draft, wantOurs)
	}
	if !strings.Contains(st.draft, "user note\n") {
		t.Fatalf("the typed text did not survive the bulk resolution: %q", st.draft)
	}
	if !h.ui.HasText("All conflicts resolved") {
		t.Fatalf("count after All Ours not all-resolved; texts=%q", h.ui.Texts())
	}

	// One undo step restores every block: the bulk resolution edited the
	// draft once, not once per block.
	h.ui.Command("undo")
	h.ui.Frame()
	st = editorState(t, h)
	if st.draft != edited {
		t.Fatalf("one undo after All Ours:\ngot  %q\nwant the hand edited draft %q", st.draft, edited)
	}
	if got := countExactText(h.ui, "Conflict 1"); got != 1 || countExactText(h.ui, "Conflict 2") != 1 {
		t.Fatalf("cards after the single undo missing; texts=%q", h.ui.Texts())
	}
	if got := mergeViewCount(t, h); got != "1/2" {
		t.Fatalf("count after the single undo = %q, want 1/2", got)
	}

	mustClick(t, h, "Use Theirs for All Conflicts")
	h.ui.Frame()
	st = editorState(t, h)
	if st.draft != wantTheirs {
		t.Fatalf("draft after All Theirs:\ngot  %q\nwant %q", st.draft, wantTheirs)
	}
}

// TestConflictMergeDraftBusyDisablesButtons disables the card buttons and
// the bulk buttons while a write runs, exactly as the action bar and the
// save of the same view are.
func TestConflictMergeDraftBusyDisablesButtons(t *testing.T) {
	repo := newGitRepo(t, "cmerge-busy-buttons")
	twoHunkMergeFixture(t, repo)
	repo.WriteFile("other.txt", "other\n")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	h.queue.PauseWorkers()
	mustClick(t, h, "Stage other.txt")
	worker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		h.queue.ReleaseWorker(worker)
		h.drain()
		t.Fatal("session not busy while the stage worker is held")
	}
	for _, label := range []string{
		"Conflict 1: Use Ours", "Conflict 1: Use Theirs", "Conflict 1: Use Both",
		"Use Ours for All Conflicts", "Use Theirs for All Conflicts",
	} {
		if btn, ok := h.ui.AccessByRole(ui.RoleButton, label); !ok || !btn.Disabled {
			t.Fatalf("busy button %q = %+v found=%v, want present and disabled", label, btn, ok)
		}
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(worker)
	h.drain()
	for _, label := range []string{"Conflict 1: Use Ours", "Use Ours for All Conflicts"} {
		if btn, ok := h.ui.AccessByRole(ui.RoleButton, label); !ok || btn.Disabled {
			t.Fatalf("button %q after busy = %+v found=%v, want enabled", label, btn, ok)
		}
	}
}
