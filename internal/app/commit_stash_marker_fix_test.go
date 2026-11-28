package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Selected files scope of the Save Stash dialog stashes exactly the
// checked file even when its name starts with a space: checking only
// " x.txt" leaves the changes of the unspaced x.txt in the working tree
// and restores the spaced file to its committed content.
func TestCommitStashMarkerFixStashSelectedKeepsSpacedFile(t *testing.T) {
	repo := newGitRepo(t, "csm-stashsel-space")
	repo.CommitFile("x.txt", "base\n", "commit x")
	repo.CommitFile(" x.txt", "base\n", "commit spaced x")
	repo.WriteFile("x.txt", "base\nchanged x\n")
	repo.WriteFile(" x.txt", "base\nchanged spaced x\n")

	h := openStashApp(t, repo)
	openSaveStashDialog(t, h)
	switchSaveStashToSelected(t, h)

	// Both files are listed checked; uncheck the unspaced one so only the
	// spaced file goes into the stash.
	for _, f := range []string{"x.txt", " x.txt"} {
		if box := mustSaveStashCheck(t, h, f); !box.Checked {
			t.Fatalf("checkbox of %q starts unchecked", f)
		}
	}
	if err := h.ui.Click("Stash x.txt"); err != nil {
		t.Fatalf("uncheck x.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if box := mustSaveStashCheck(t, h, "x.txt"); box.Checked {
		t.Fatal("checkbox of x.txt stayed checked after the click")
	}
	writeSaveStashMessage(t, h, "spaced work")
	confirmSaveStash(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected save error: %v", err)
	}
	if n := stashCount(t, repo.Path()); n != 1 {
		t.Fatalf("stash count = %d, want 1", n)
	}
	// The unchecked file keeps its changes in the working tree.
	if data, err := os.ReadFile(filepath.Join(repo.Path(), "x.txt")); err != nil || string(data) != "base\nchanged x\n" {
		t.Fatalf("x.txt after the stash = %q, %v; want the unchecked change kept", string(data), err)
	}
	// The checked spaced file is stashed: its working tree content is the
	// committed one again.
	if data, err := os.ReadFile(filepath.Join(repo.Path(), " x.txt")); err != nil || string(data) != "base\n" {
		t.Fatalf("' x.txt' after the stash = %q, %v; want the committed content restored", string(data), err)
	}
	// The stash entry holds exactly the spaced file.
	shown := strings.TrimSuffix(runGitCommand(t, repo.Path(), "stash", "show", "--name-only", "-z", "stash@{0}"), "\x00")
	if shown != " x.txt" {
		t.Fatalf("stash entry = %q, want exactly ' x.txt'", shown)
	}
}

// The merge editor trusts a resolution whose only marker-shaped line is a
// bare setext underline: with the draft typed by hand to such content the
// save is enabled and marks the file resolved, while a draft that still
// opens a conflict block keeps the save disabled.
func TestCommitStashMarkerFixEditorAcceptsSetextUnderline(t *testing.T) {
	repo := newGitRepo(t, "csm-ceditor-setext")
	uuMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")
	openMergeHunks(t, h)

	// The untouched raw conflict keeps the save disabled.
	if btn := saveButton(t, h); !btn.Disabled {
		t.Fatal("save enabled for the untouched raw conflict")
	}

	// A manually typed resolution with a bare setext underline enables the
	// save: the seven equals signs are content, not a leftover marker.
	mustClick(t, h, "Conflict result")
	h.ui.Command("selectAll")
	h.ui.Type("Merged title\n=======\n\nmerged body\n")
	h.ui.Frame()
	st := editorState(t, h)
	if st.draft != "Merged title\n=======\n\nmerged body\n" {
		t.Fatalf("manual edit draft = %q", st.draft)
	}
	if btn := saveButton(t, h); btn.Disabled {
		t.Fatalf("save disabled for a resolution whose only marker-shaped line is a setext underline; texts=%q", h.ui.Texts())
	}

	// Typing an opening marker back in disables the save again.
	h.ui.Command("selectAll")
	h.ui.Type("Merged title\n<<<<<<< HEAD\nmerged body\n")
	h.ui.Frame()
	if btn := saveButton(t, h); !btn.Disabled {
		t.Fatal("save enabled with a manually typed opening marker")
	}

	// Back to the clean resolution: the save writes it to the working tree
	// and clears the unmerged entries.
	h.ui.Command("selectAll")
	h.ui.Type("Merged title\n=======\n\nmerged body\n")
	h.ui.Frame()
	mustClick(t, h, "Save and Mark Resolved")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("save and mark resolved failed: %v", err)
	}
	assertFileBytes(t, repo, "f.txt", "Merged title\n=======\n\nmerged body\n")
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out != "" {
		t.Fatalf("unmerged entries survived the save: %q", out)
	}
	if h.ui.HasText("Conflicted (") {
		t.Fatalf("Conflicted section still rendered after the save; texts=%q", h.ui.Texts())
	}
}
