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

// conflictSymlinkRetarget replaces path in the repository with a symlink to
// target.
func conflictSymlinkRetarget(t *testing.T, repo *gitRepoFixture, path, target string) {
	t.Helper()
	full := filepath.Join(repo.Path(), path)
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

// conflictSymlinkMergeFixture builds a merge where f.txt is a regular file
// at the base and a symbolic link to a different target on each side, then
// points the working tree link at a file whose content is nothing but
// conflict markers: the user's resolution, which only the link text — never
// the target file — must answer for.
func conflictSymlinkMergeFixture(t *testing.T, repo *gitRepoFixture) {
	t.Helper()
	repo.WriteFile("f.txt", "base\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "base commit")
	repo.Git("checkout", "-q", "-b", "side")
	conflictSymlinkRetarget(t, repo, "f.txt", "target-side.txt")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "side link")
	repo.Git("checkout", "-q", "main")
	conflictSymlinkRetarget(t, repo, "f.txt", "target-main.txt")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "main link")
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side"); err == nil {
		t.Fatalf("fixture: merge unexpectedly succeeded: %s", out)
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); !strings.Contains(out, "f.txt") {
		t.Fatalf("fixture: merge produced no unmerged entries for f.txt: %q", out)
	}
	repo.WriteFile("marked.txt", "<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n")
	conflictSymlinkRetarget(t, repo, "f.txt", "marked.txt")
}

// The Mark Resolved button of a conflicted symlink row stages the link
// itself: retargeting the link at a file full of conflict markers is a valid
// resolution because git add records the link's own bytes. The conflict
// leaves the list without an error, and the index holds mode 120000 with the
// link text as its blob.
func TestConflictSymlinkMarkResolvedFromChangesRow(t *testing.T) {
	repo := newGitRepo(t, "csymlink-mark")
	conflictSymlinkMergeFixture(t, repo)

	h := openConflictedMerge(t, repo)
	if _, ok := h.ui.AccessByRole(ui.RoleListItem, "Conflicted f.txt"); !ok {
		t.Fatalf("conflict row missing; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Mark Resolved f.txt")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("mark resolved of the retargeted link failed: %v", err)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); ok {
		t.Fatalf("an error shows in the page; texts=%q", h.ui.Texts())
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out != "" {
		t.Fatalf("unmerged entries survived mark resolved: %q", out)
	}
	staged := strings.TrimSpace(repo.Git("ls-files", "-s", "--", "f.txt"))
	fields := strings.Fields(staged)
	if len(fields) != 4 || fields[0] != "120000" || fields[2] != "0" {
		t.Fatalf("index entry %q, want exactly one entry with mode 120000 stage 0", staged)
	}
	if blob := repo.Git("cat-file", "-p", fields[1]); blob != "marked.txt" {
		t.Fatalf("staged blob %q, want the link text marked.txt", blob)
	}
	target, err := os.Readlink(filepath.Join(repo.Path(), "f.txt"))
	if err != nil || target != "marked.txt" {
		t.Fatalf("worktree link target %q err %v, want marked.txt", target, err)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleListItem, "Conflicted f.txt"); ok {
		t.Fatalf("conflict row still rendered after resolution; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Conflicted (") {
		t.Fatalf("Conflicted section still rendered after resolution; texts=%q", h.ui.Texts())
	}
}

// Selecting a conflicted dangling symlink in Local Changes inspects the link
// text without error, keeps Merge Hunks disabled, and clicking Mark Resolved in
// the conflict editor header stages the dangling link as mode 120000.
func TestConflictSymlinkInspectAndMarkResolvedFromEditor(t *testing.T) {
	repo := newGitRepo(t, "csymlink-editor")
	conflictSymlinkMergeFixture(t, repo)
	conflictSymlinkRetarget(t, repo, "f.txt", "missing-target.txt")

	h := openConflictedMerge(t, repo)
	selectConflictRow(t, h, "f.txt")

	st := editorState(t, h)
	if !st.loaded || st.loadErr != nil {
		t.Fatalf("conflict editor failed to load symlink: loaded=%v err=%v", st.loaded, st.loadErr)
	}
	if st.inspection.WorktreeText != "missing-target.txt" || st.inspection.HasMarkers {
		t.Fatalf("inspection = {WorktreeText:%q HasMarkers:%v}, want missing-target.txt false",
			st.inspection.WorktreeText, st.inspection.HasMarkers)
	}
	mergeBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Merge Hunks")
	if !ok {
		t.Fatalf("Merge Hunks button missing; texts=%q", h.ui.Texts())
	}
	if !mergeBtn.Disabled {
		t.Fatal("Merge Hunks enabled for a symbolic link conflict")
	}

	mustClick(t, h, "Mark Resolved")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("mark resolved of dangling link from editor failed: %v", err)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); ok {
		t.Fatalf("an error shows in the page; texts=%q", h.ui.Texts())
	}
	if out := gitOutTrim(t, repo.Path(), "ls-files", "-u"); out != "" {
		t.Fatalf("unmerged entries survived mark resolved: %q", out)
	}
	staged := strings.TrimSpace(repo.Git("ls-files", "-s", "--", "f.txt"))
	fields := strings.Fields(staged)
	if len(fields) != 4 || fields[0] != "120000" || fields[2] != "0" {
		t.Fatalf("index entry %q, want exactly one entry with mode 120000 stage 0", staged)
	}
	if blob := repo.Git("cat-file", "-p", fields[1]); blob != "missing-target.txt" {
		t.Fatalf("staged blob %q, want missing-target.txt", blob)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleListItem, "Conflicted f.txt"); ok {
		t.Fatalf("conflict row still rendered after resolution; texts=%q", h.ui.Texts())
	}
}
