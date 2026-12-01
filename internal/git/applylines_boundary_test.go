package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// captureDiff runs git diff in dir and returns the patch text byte-exact as
// git wrote it: feeding it back to git apply exercises the quoting of the
// paths it names exactly as the app's own patches carry them.
func captureDiff(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git diff %v: %v", args, err)
	}
	return string(out)
}

// readIndexFile returns the exact content of path as the index holds it.
func readIndexFile(t *testing.T, dir, path string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "show", ":"+path)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git show :%s: %v", path, err)
	}
	return string(out)
}

// indexListing is the exact text of git ls-files --stage: the whole index,
// unmerged stages included, in one comparable string.
func indexListing(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "ls-files", "--stage")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	return string(out)
}

// readWorktreeBytes returns the exact bytes of one working-tree file.
func readWorktreeBytes(t *testing.T, dir, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// applyLinesRepo builds a repository whose a.txt reads "one\ntwo\n" both in
// the index and in the working tree.
func applyLinesRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\ntwo\n")
	gitRun(t, dir, "add", "--", "a.txt")
	gitRun(t, dir, "commit", "-qm", "base")
	return dir
}

// mismatchPatch expects content neither side of which the fixture's a.txt
// ever holds, so applying it fails in either direction.
const mismatchPatch = "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,1 +1,1 @@\n-alpha\n+beta\n"

// TestApplyLinesBoundaryPatchMismatch checks the failure contract of
// ApplyLines: a patch that does not match the file it names returns an
// error and changes nothing, in every combination of the cached and reverse
// flags — staging, unstaging and discarding all fail safe.
func TestApplyLinesBoundaryPatchMismatch(t *testing.T) {
	dir := applyLinesRepo(t)
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	combos := []struct {
		name    string
		cached  bool
		reverse bool
	}{
		{"stage forward to index", true, false},
		{"unstage reverse against index", true, true},
		{"discard reverse against worktree", false, true},
		{"forward plain against worktree", false, false},
	}
	for _, tc := range combos {
		t.Run(tc.name, func(t *testing.T) {
			beforeIndex := indexListing(t, dir)
			beforeFile := readWorktreeBytes(t, dir, "a.txt")
			err := r.ApplyLines(mismatchPatch, tc.cached, tc.reverse)
			if err == nil {
				t.Fatalf("ApplyLines(cached=%v, reverse=%v) of a mismatched patch reported success", tc.cached, tc.reverse)
			}
			if got := readWorktreeBytes(t, dir, "a.txt"); got != beforeFile {
				t.Fatalf("working tree changed despite the failed apply: before %q after %q", beforeFile, got)
			}
			if got := indexListing(t, dir); got != beforeIndex {
				t.Fatalf("index changed despite the failed apply:\nbefore\n%s\nafter\n%s", beforeIndex, got)
			}
		})
	}
}

// TestApplyLinesBoundarySpaceAndNonASCIIPaths checks that patches of files
// whose names carry spaces and non-ASCII bytes apply in each of the three
// uses — staging forward to the index, unstaging the same patch backwards
// against the index, and discarding it backwards against the working tree —
// and that a patch mismatched on such a path errors and changes nothing.
func TestApplyLinesBoundarySpaceAndNonASCIIPaths(t *testing.T) {
	dir := initRepo(t)
	spaced := "my dir/spaced file.txt"
	zh := "héllo 中文.txt"
	writeFileDeep(t, dir, filepath.Join("my dir", "spaced file.txt"), "one\ntwo\nthree\n")
	writeFile(t, dir, zh, "alpha\nbeta\ngamma\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "base")
	writeFileDeep(t, dir, filepath.Join("my dir", "spaced file.txt"), "one\nTWO\nthree\n")
	writeFile(t, dir, zh, "alpha\nBETA\ngamma\n")

	patchSp := captureDiff(t, dir, "diff", "--no-ext-diff", "--", spaced)
	patchZh := captureDiff(t, dir, "diff", "--no-ext-diff", "--", zh)
	if !strings.Contains(patchSp, "+TWO") || !strings.Contains(patchZh, "+BETA") {
		t.Fatalf("fixture patches do not hold the edits:\n%s\n%s", patchSp, patchZh)
	}
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	// A patch that cannot match the non-ASCII file errors and changes nothing.
	mismatch := strings.Replace(patchZh, "+BETA\n", "+NORSE\n", 1)
	mismatch = strings.Replace(mismatch, "-beta\n", "-zeta\n", 1)
	beforeIndex := indexListing(t, dir)
	if err := r.ApplyLines(mismatch, false, true); err == nil {
		t.Fatal("mismatched non-ASCII patch applied")
	}
	if got := readWorktreeBytes(t, dir, zh); got != "alpha\nBETA\ngamma\n" {
		t.Fatalf("non-ASCII file changed by the refused apply: %q", got)
	}
	if got := indexListing(t, dir); got != beforeIndex {
		t.Fatalf("index changed by the refused apply:\nbefore\n%s\nafter\n%s", beforeIndex, got)
	}

	// Stage, unstage, discard round trips on both paths.
	for _, round := range []struct {
		path      string
		patch     string
		edited    string
		committed string
	}{
		{spaced, patchSp, "one\nTWO\nthree\n", "one\ntwo\nthree\n"},
		{zh, patchZh, "alpha\nBETA\ngamma\n", "alpha\nbeta\ngamma\n"},
	} {
		if err := r.ApplyLines(round.patch, true, false); err != nil {
			t.Fatalf("stage forward of %s: %v", round.path, err)
		}
		if got := readIndexFile(t, dir, round.path); got != round.edited {
			t.Fatalf("index after staging %s = %q, want %q", round.path, got, round.edited)
		}
		if err := r.ApplyLines(round.patch, true, true); err != nil {
			t.Fatalf("unstage reverse of %s: %v", round.path, err)
		}
		if got := readIndexFile(t, dir, round.path); got != round.committed {
			t.Fatalf("index after unstaging %s = %q, want %q", round.path, got, round.committed)
		}
		// Unstaging must never touch the working tree.
		if got := readWorktreeBytes(t, dir, round.path); got != round.edited {
			t.Fatalf("working tree of %s touched by unstaging: %q, want %q", round.path, got, round.edited)
		}
		if err := r.ApplyLines(round.patch, false, true); err != nil {
			t.Fatalf("discard reverse of %s: %v", round.path, err)
		}
		if got := readWorktreeBytes(t, dir, round.path); got != round.committed {
			t.Fatalf("working tree of %s after discard = %q, want %q", round.path, got, round.committed)
		}
		if got := readIndexFile(t, dir, round.path); got != round.committed {
			t.Fatalf("discard moved the index of %s: %q, want %q", round.path, got, round.committed)
		}
	}
}

// TestApplyLinesBoundaryUnbornHead checks the line patch operations before
// the first commit: a new-file patch stages into the index and unstages out
// of it while HEAD is still unborn, and a patch that cannot apply reports an
// error instead of changing anything.
func TestApplyLinesBoundaryUnbornHead(t *testing.T) {
	dir := initRepo(t)
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "HEAD").CombinedOutput(); err == nil {
		t.Fatalf("fixture: HEAD exists in an unborn repository: %s", out)
	}

	patch := "diff --git a/new file.txt b/new file.txt\nnew file mode 100644\n--- /dev/null\n+++ b/new file.txt\n@@ -0,0 +1,2 @@\n+alpha\n+beta\n"
	if err := r.ApplyLines(patch, true, false); err != nil {
		t.Fatalf("staging a new file on an unborn HEAD: %v", err)
	}
	if got := readIndexFile(t, dir, "new file.txt"); got != "alpha\nbeta\n" {
		t.Fatalf("index after staging the new file = %q, want alpha\\nbeta\\n", got)
	}
	// The file is index-only: nothing was written to the working tree.
	if _, err := os.Stat(filepath.Join(dir, "new file.txt")); !os.IsNotExist(err) {
		t.Fatalf("staging created a working-tree file: %v", err)
	}
	if err := r.ApplyLines(patch, true, true); err != nil {
		t.Fatalf("unstaging the new file on an unborn HEAD: %v", err)
	}
	if got := strings.TrimSpace(indexListing(t, dir)); got != "" {
		t.Fatalf("index after unstaging = %q, want empty", got)
	}

	// A patch whose content cannot apply errors and leaves the empty index alone.
	if err := r.ApplyLines(mismatchPatch, true, false); err == nil {
		t.Fatal("mismatched patch applied on an unborn HEAD")
	}
	if got := strings.TrimSpace(indexListing(t, dir)); got != "" {
		t.Fatalf("index changed by the refused apply: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("the refused apply wrote a working-tree file: %v", err)
	}
}

// mergeConflictApplyRepo builds a repository stopped inside a conflicting
// merge: c.txt is unmerged in all three stages, d.txt is tracked and clean.
func mergeConflictApplyRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "c.txt", "base\n")
	writeFile(t, dir, "d.txt", "x\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "base")
	gitRun(t, dir, "checkout", "-qb", "side")
	writeFile(t, dir, "c.txt", "side\n")
	gitRun(t, dir, "commit", "-qam", "side")
	gitRun(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "c.txt", "main\n")
	gitRun(t, dir, "commit", "-qam", "main")
	mergeMustConflict(t, dir)
	return dir
}

// TestApplyLinesBoundaryMergeConflictInProgress checks the line patch
// operations inside a conflicting merge against git apply's contract: the
// combined diff git emits for an unmerged file fails in every combination of
// cached and reverse; any index patch (cached=true) on the conflicted file
// fails even when its lines match the working tree because no stage-0 index
// entry exists; plain working-tree apply (cached=false) refuses mismatched
// patches while applying and reversing a patch matching the working tree
// without disturbing the three unmerged index stages; and patches of an
// unrelated unconflicted file still apply in every use.
func TestApplyLinesBoundaryMergeConflictInProgress(t *testing.T) {
	dir := mergeConflictApplyRepo(t)
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	combinedDiff := captureDiff(t, dir, "diff", "--no-ext-diff", "--", "c.txt")
	if !strings.Contains(combinedDiff, "diff --cc c.txt") {
		t.Fatalf("fixture: git diff of conflicted c.txt is not a combined diff:\n%s", combinedDiff)
	}
	matchingWorktree := "diff --git a/c.txt b/c.txt\n--- a/c.txt\n+++ b/c.txt\n@@ -2,1 +2,1 @@\n-main\n+MAIN\n"
	mismatched := "diff --git a/c.txt b/c.txt\n--- a/c.txt\n+++ b/c.txt\n@@ -1,1 +1,1 @@\n-base\n+changed\n"
	unconflicted := "diff --git a/d.txt b/d.txt\n--- a/d.txt\n+++ b/d.txt\n@@ -1,1 +1,1 @@\n-x\n+X\n"

	beforeIndex := indexListing(t, dir)
	beforeFile := readWorktreeBytes(t, dir, "c.txt")
	if !strings.Contains(beforeFile, "<<<<<<< HEAD") {
		t.Fatalf("fixture: c.txt carries no conflict markers: %q", beforeFile)
	}
	if strings.Count(beforeIndex, "c.txt") != 3 {
		t.Fatalf("fixture: c.txt is not unmerged in three stages:\n%s", beforeIndex)
	}

	combos := []struct {
		name    string
		cached  bool
		reverse bool
	}{
		{"stage forward to index", true, false},
		{"unstage reverse against index", true, true},
		{"discard reverse against worktree", false, true},
		{"forward plain against worktree", false, false},
	}
	for _, tc := range combos {
		t.Run("combined diff "+tc.name, func(t *testing.T) {
			if err := r.ApplyLines(combinedDiff, tc.cached, tc.reverse); err == nil {
				t.Fatalf("ApplyLines(cached=%v, reverse=%v) accepted a combined diff on a conflicted file", tc.cached, tc.reverse)
			}
			if got := readWorktreeBytes(t, dir, "c.txt"); got != beforeFile {
				t.Fatalf("conflicted file overwritten despite the failed combined apply: before %q after %q", beforeFile, got)
			}
			if got := indexListing(t, dir); got != beforeIndex {
				t.Fatalf("unmerged index entries disturbed despite the failed combined apply:\nbefore\n%s\nafter\n%s", beforeIndex, got)
			}
		})
	}

	// Index patches (--cached) must always fail on an unmerged path, even when
	// the patch matches lines present in the conflicted working tree.
	for _, tc := range []struct {
		name    string
		reverse bool
	}{
		{"stage forward to index", false},
		{"unstage reverse against index", true},
	} {
		t.Run("matching worktree patch "+tc.name, func(t *testing.T) {
			if err := r.ApplyLines(matchingWorktree, true, tc.reverse); err == nil {
				t.Fatalf("ApplyLines(cached=true, reverse=%v) onto an unmerged path reported success", tc.reverse)
			}
			if got := readWorktreeBytes(t, dir, "c.txt"); got != beforeFile {
				t.Fatalf("conflicted file overwritten despite the failed cached apply: before %q after %q", beforeFile, got)
			}
			if got := indexListing(t, dir); got != beforeIndex {
				t.Fatalf("unmerged index entries disturbed despite the failed cached apply:\nbefore\n%s\nafter\n%s", beforeIndex, got)
			}
		})
	}

	// Plain working-tree apply (cached=false) does not consult the index: a
	// mismatched patch fails safely, while a patch matching the working-tree
	// bytes applies forward and reverses back without disturbing unmerged
	// index entries.
	for _, tc := range []struct {
		name    string
		reverse bool
	}{
		{"mismatched discard reverse against worktree", true},
		{"mismatched forward plain against worktree", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := r.ApplyLines(mismatched, false, tc.reverse); err == nil {
				t.Fatalf("ApplyLines(cached=false, reverse=%v) accepted a mismatched patch on a conflicted file", tc.reverse)
			}
			if got := readWorktreeBytes(t, dir, "c.txt"); got != beforeFile {
				t.Fatalf("conflicted file overwritten despite the failed apply: before %q after %q", beforeFile, got)
			}
			if got := indexListing(t, dir); got != beforeIndex {
				t.Fatalf("unmerged index entries disturbed despite the failed apply:\nbefore\n%s\nafter\n%s", beforeIndex, got)
			}
		})
	}

	if err := r.ApplyLines(matchingWorktree, false, false); err != nil {
		t.Fatalf("applying a worktree-matching patch to conflicted c.txt: %v", err)
	}
	wantPatched := strings.Replace(beforeFile, "\nmain\n", "\nMAIN\n", 1)
	if got := readWorktreeBytes(t, dir, "c.txt"); got != wantPatched {
		t.Fatalf("working tree of c.txt after matching apply = %q, want %q", got, wantPatched)
	}
	if got := indexListing(t, dir); got != beforeIndex {
		t.Fatalf("unmerged index entries disturbed by worktree-only apply:\nbefore\n%s\nafter\n%s", beforeIndex, got)
	}
	if err := r.ApplyLines(matchingWorktree, false, true); err != nil {
		t.Fatalf("reversing the worktree-matching patch on conflicted c.txt: %v", err)
	}
	if got := readWorktreeBytes(t, dir, "c.txt"); got != beforeFile {
		t.Fatalf("working tree of c.txt after reversing = %q, want %q", got, beforeFile)
	}
	if got := indexListing(t, dir); got != beforeIndex {
		t.Fatalf("unmerged index entries disturbed by worktree-only reverse:\nbefore\n%s\nafter\n%s", beforeIndex, got)
	}

	// The merge in progress does not stop patches of other files.
	if err := r.ApplyLines(unconflicted, true, false); err != nil {
		t.Fatalf("staging the unconflicted file during a merge conflict: %v", err)
	}
	if got := readIndexFile(t, dir, "d.txt"); got != "X\n" {
		t.Fatalf("index of d.txt after staging = %q, want X\\n", got)
	}
	if err := r.ApplyLines(unconflicted, true, true); err != nil {
		t.Fatalf("unstaging the unconflicted file during a merge conflict: %v", err)
	}
	if got := readIndexFile(t, dir, "d.txt"); got != "x\n" {
		t.Fatalf("index of d.txt after unstaging = %q, want x\\n", got)
	}
	if err := r.ApplyLines(unconflicted, false, false); err != nil {
		t.Fatalf("applying forward to the unconflicted file during a merge conflict: %v", err)
	}
	if got := readWorktreeBytes(t, dir, "d.txt"); got != "X\n" {
		t.Fatalf("working tree of d.txt after applying = %q, want X\\n", got)
	}
	if err := r.ApplyLines(unconflicted, false, true); err != nil {
		t.Fatalf("reversing the unconflicted file during a merge conflict: %v", err)
	}
	if got := readWorktreeBytes(t, dir, "d.txt"); got != "x\n" {
		t.Fatalf("working tree of d.txt after reversing = %q, want x\\n", got)
	}
	// None of it touched the conflict.
	if got := readWorktreeBytes(t, dir, "c.txt"); got != beforeFile {
		t.Fatalf("conflicted file disturbed by the other file's patches: before %q after %q", beforeFile, got)
	}
	if got := indexListing(t, dir); strings.Count(got, "c.txt") != 3 {
		t.Fatalf("unmerged index entries disturbed by the other file's patches:\n%s", got)
	}
}
