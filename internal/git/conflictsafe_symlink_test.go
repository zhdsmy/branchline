package git_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// symlinkConflictOursLink builds the conflict where a regular file of the
// base becomes a symbolic link on our side while their side edits its text:
// git records the distinct types as an added-by-us stage-2 symlink on path,
// renaming their version aside, and the working tree file is our symlink.
func symlinkConflictOursLink(t *testing.T, path string) string {
	t.Helper()
	dir := conflictInitRepo(t)
	conflictWriteFile(t, dir, path, "base\n")
	conflictCommitAll(t, dir, "base")
	conflictGitRun(t, dir, "checkout", "-q", "-b", "side")
	conflictWriteFile(t, dir, path, "side content\n")
	conflictCommitAll(t, dir, "side")
	conflictGitRun(t, dir, "checkout", "-q", "main")
	if err := os.Remove(filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target-ours.txt", filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	conflictCommitAll(t, dir, "main")
	conflictMerge(t, dir, "side")
	return dir
}

// symlinkConflictBothLinks builds the conflict where both sides replace the
// same file with symbolic links to different targets: a both-modified
// conflict whose stages are both mode 120000, the working tree file our link.
func symlinkConflictBothLinks(t *testing.T, path string) string {
	t.Helper()
	dir := conflictInitRepo(t)
	conflictWriteFile(t, dir, path, "base\n")
	conflictCommitAll(t, dir, "base")
	conflictGitRun(t, dir, "checkout", "-q", "-b", "side")
	if err := os.Remove(filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target-side.txt", filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	conflictCommitAll(t, dir, "side")
	conflictGitRun(t, dir, "checkout", "-q", "main")
	if err := os.Remove(filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target-main.txt", filepath.Join(dir, path)); err != nil {
		t.Fatal(err)
	}
	conflictCommitAll(t, dir, "main")
	conflictMerge(t, dir, "side")
	return dir
}

// symlinkIndexSnapshot captures the exact unmerged stage lines of path,
// which a resolved write collapses into a single stage-0 entry.
func symlinkIndexSnapshot(t *testing.T, dir, path string) string {
	t.Helper()
	return conflictGitOut(t, dir, "ls-files", "--stage", "--", path)
}

// symlinkReadlink returns the target of the symlink at path, failing the
// test when it is not a symbolic link.
func symlinkReadlink(t *testing.T, dir, path string) string {
	t.Helper()
	target, err := os.Readlink(filepath.Join(dir, path))
	if err != nil {
		t.Fatalf("readlink %s: %v", path, err)
	}
	return target
}

// symlinkAssertUnchanged verifies the write that must have been refused left
// everything alone: the working tree file is still the same symbolic link
// and the unmerged stage entries are byte-identical.
func symlinkAssertUnchanged(t *testing.T, dir, path, wantTarget, wantIndex string) {
	t.Helper()
	if got := symlinkReadlink(t, dir, path); got != wantTarget {
		t.Errorf("%s target = %q, want %q — the symlink was overwritten", path, got, wantTarget)
	}
	if info, err := os.Lstat(filepath.Join(dir, path)); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink: %v mode %v", path, err, info.Mode())
	}
	if got := symlinkIndexSnapshot(t, dir, path); got != wantIndex {
		t.Errorf("%s index changed:\n got %q\nwant %q", path, got, wantIndex)
	}
}

// TestConflictSafeSymlink checks that writing a resolution over a conflict
// involving a symbolic link is always refused: when our side is the link and
// theirs a regular file, when both sides are links, and when only the
// working tree file is a link. A symlink cannot carry merged text, so the
// write would silently replace it with a regular file — the refusal must
// leave the link and every unmerged stage exactly as they were.
func TestConflictSafeSymlink(t *testing.T) {
	t.Run("OursLinkTheirsFile", func(t *testing.T) {
		dir := symlinkConflictOursLink(t, "f.txt")
		r := conflictRepo(dir)

		// The fixture must really be the distinct-types shape: ours the only
		// stage of the path, mode 120000, and the working tree file its link.
		insp, err := r.InspectConflict("f.txt", 0)
		if err != nil {
			t.Fatalf("inspect: %v", err)
		}
		if insp.OursMode != "120000" {
			t.Fatalf("fixture: ours mode = %q, want 120000", insp.OursMode)
		}
		if got := symlinkReadlink(t, dir, "f.txt"); got != "target-ours.txt" {
			t.Fatalf("fixture: working tree target = %q, want target-ours.txt", got)
		}

		id := conflictMustIdentity(t, r, "f.txt")
		indexBefore := symlinkIndexSnapshot(t, dir, "f.txt")
		err = r.SafeWriteResolvedConflict("f.txt", "resolved\n", id)
		if err == nil {
			t.Fatal("wrote a resolution over a symbolic link conflict")
		}
		if !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("error %q does not name the symbolic link", err)
		}
		if errors.Is(err, git.ErrConflictStateChanged) {
			t.Errorf("error %v must not blame a state change — the conflict is untouched", err)
		}
		symlinkAssertUnchanged(t, dir, "f.txt", "target-ours.txt", indexBefore)
	})

	t.Run("BothSidesLinks", func(t *testing.T) {
		dir := symlinkConflictBothLinks(t, "f.txt")
		r := conflictRepo(dir)

		insp, err := r.InspectConflict("f.txt", 0)
		if err != nil {
			t.Fatalf("inspect: %v", err)
		}
		if insp.OursMode != "120000" || insp.TheirsMode != "120000" {
			t.Fatalf("fixture: modes ours=%q theirs=%q, want both 120000", insp.OursMode, insp.TheirsMode)
		}

		id := conflictMustIdentity(t, r, "f.txt")
		indexBefore := symlinkIndexSnapshot(t, dir, "f.txt")
		err = r.SafeWriteResolvedConflict("f.txt", "resolved\n", id)
		if err == nil {
			t.Fatal("wrote a resolution over a both-links conflict")
		}
		if !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("error %q does not name the symbolic link", err)
		}
		symlinkAssertUnchanged(t, dir, "f.txt", "target-main.txt", indexBefore)

		// The unmerged stages still read as links with their own targets, so
		// nothing of either side was rewritten as plain text.
		ours := strings.TrimSpace(conflictGitOut(t, dir, "show", ":2:f.txt"))
		theirs := strings.TrimSpace(conflictGitOut(t, dir, "show", ":3:f.txt"))
		if ours != "target-main.txt" || theirs != "target-side.txt" {
			t.Errorf("stage targets ours=%q theirs=%q, want target-main.txt and target-side.txt", ours, theirs)
		}
	})

	t.Run("WorktreeLinkRegularStages", func(t *testing.T) {
		dir := setupUUConflict(t, "f.txt")
		r := conflictRepo(dir)
		id := conflictMustIdentity(t, r, "f.txt")

		// A user resolving by hand replaces the conflicted file with a
		// symbolic link: the stages stay regular files, the working tree
		// file becomes the link git status reports as mode 120000.
		if err := os.Remove(filepath.Join(dir, "f.txt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("target-manual.txt", filepath.Join(dir, "f.txt")); err != nil {
			t.Fatal(err)
		}
		insp, err := r.InspectConflict("f.txt", 0)
		if err != nil {
			t.Fatalf("inspect: %v", err)
		}
		if insp.WorktreeMode != "120000" {
			t.Fatalf("fixture: worktree mode = %q, want 120000", insp.WorktreeMode)
		}
		if insp.OursMode != "100644" || insp.TheirsMode != "100644" {
			t.Fatalf("fixture: stage modes ours=%q theirs=%q, want regular files", insp.OursMode, insp.TheirsMode)
		}

		indexBefore := symlinkIndexSnapshot(t, dir, "f.txt")
		err = r.SafeWriteResolvedConflict("f.txt", "resolved\n", id)
		if err == nil {
			t.Fatal("wrote a resolution over a working tree symlink")
		}
		if !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("error %q does not name the symbolic link", err)
		}
		symlinkAssertUnchanged(t, dir, "f.txt", "target-manual.txt", indexBefore)
	})
}
