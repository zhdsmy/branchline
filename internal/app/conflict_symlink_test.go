package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The merge editor never offers a save for a conflict that is a symbolic
// link from the start — such a conflict has no text blocks, so the hunk
// resolver cannot open for it — but the file can become a symlink behind an
// editor that already loaded it as text. Saving then must be refused by the
// write guard: the error shows next to the button, the working tree keeps
// its symbolic link, and the unmerged stages are byte-identical, instead of
// the resolution silently replacing the link with a regular file.
func TestConflictSymlinkSaveRefusedAfterWorktreeBecomesLink(t *testing.T) {
	repo := newGitRepo(t, "csymlink-save")
	twoHunkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	// Resolve both blocks so the draft is clean and the save is enabled.
	mustClick(t, h, "All Ours")
	h.ui.Frame()
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatal("save disabled although the draft is fully resolved")
	}

	// Outside the editor the conflicted file is replaced with a symlink: the
	// conflict identity is unchanged by it — the stages and the operation are
	// the same — so the save runs and only the write guard can stop it.
	full := filepath.Join(repo.Path(), "f.txt")
	if err := os.Remove(full); err != nil {
		t.Fatalf("remove conflicted file: %v", err)
	}
	if err := os.Symlink("target-manual.txt", full); err != nil {
		t.Fatalf("replace conflicted file with a symlink: %v", err)
	}
	indexBefore := repo.Git("ls-files", "--stage", "--", "f.txt")

	mustClick(t, h, "Save and Mark Resolved")
	h.drain()
	h.ui.Frame()

	// The refusal surfaces both as the operation error of the session and as
	// the save error beside the button, and it names the symbolic link.
	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("saving over a working tree symlink produced no error")
	}
	if !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("operation error %q does not name the symbolic link", err)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("Repository Error status missing; texts=%q", h.ui.Texts())
	}
	saveErr := editorState(t, h).saveErr
	if saveErr == nil {
		t.Fatal("no save error beside the button")
	}
	if !strings.Contains(saveErr.Error(), "symbolic link") {
		t.Fatalf("save error %q does not name the symbolic link", saveErr)
	}
	if !h.ui.HasText("symbolic link") {
		t.Fatalf("save error missing beside the button; texts=%q", h.ui.Texts())
	}

	// The symlink and every unmerged stage are exactly as before the save.
	target, err := os.Readlink(full)
	if err != nil {
		t.Fatalf("f.txt is no longer a symlink after the refused save: %v", err)
	}
	if target != "target-manual.txt" {
		t.Fatalf("symlink target = %q, want target-manual.txt — the link was overwritten", target)
	}
	if got := repo.Git("ls-files", "--stage", "--", "f.txt"); got != indexBefore {
		t.Fatalf("unmerged entries changed by the refused save:\n got %q\nwant %q", got, indexBefore)
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); !strings.Contains(out, "f.txt") {
		t.Fatalf("f.txt lost its conflict stages: %q", out)
	}

	// The draft survives the refusal for another attempt.
	st := editorState(t, h)
	if !strings.Contains(st.draft, "main-mid1") {
		t.Fatalf("the user's resolution draft was dropped after the refusal: %q", st.draft)
	}
}
