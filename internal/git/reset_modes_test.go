package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// resetModesFixture builds a repository with two commits on main: the first
// writes f.txt as v1, the second as v2. f.txt is then edited to v3 and
// staged, and edited once more to v3dirty left unstaged, so the repository
// carries both a staged and an unstaged change. It returns the directory,
// the first commit and the tip.
func resetModesFixture(t *testing.T) (dir, c1, c2 string) {
	t.Helper()
	dir = initRepo(t)
	writeFile(t, dir, "f.txt", "v1\n")
	gitRun(t, dir, "add", "f.txt")
	gitRun(t, dir, "commit", "-q", "-m", "c1")
	c1 = gitOut(t, dir, "rev-parse", "HEAD")
	writeFile(t, dir, "f.txt", "v2\n")
	gitRun(t, dir, "add", "f.txt")
	gitRun(t, dir, "commit", "-q", "-m", "c2")
	c2 = gitOut(t, dir, "rev-parse", "HEAD")
	writeFile(t, dir, "f.txt", "v3\n")
	gitRun(t, dir, "add", "f.txt")
	writeFile(t, dir, "f.txt", "v3dirty\n")
	return dir, c1, c2
}

// resetWorktreeBytes reads the bytes of one file of the fixture, failing the
// test when it is missing.
func resetWorktreeBytes(t *testing.T, dir, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(body)
}

// resetNames lists paths as one unquoted line per name, safe for non-ASCII
// and space-carrying names alike.
func resetNames(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "core.quotepath=false"}, args...)
	cmd := exec.Command("git", append([]string{"-C", dir}, full...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// resetStateOf captures what a reset may move: HEAD, the staged and unstaged
// name lists, and the bytes of f.txt.
func resetStateOf(t *testing.T, dir string) string {
	t.Helper()
	return strings.Join([]string{
		"head=" + gitOut(t, dir, "rev-parse", "HEAD"),
		"staged=" + resetNames(t, dir, "diff", "--cached", "--name-only"),
		"unstaged=" + resetNames(t, dir, "diff", "--name-only"),
		"worktree=" + resetWorktreeBytes(t, dir, "f.txt"),
	}, "\n")
}

func TestHardResetProtectsDirectoryAtTrackedPath(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "file", "original")
	gitRun(t, dir, "add", "file")
	gitRun(t, dir, "commit", "-qm", "base")
	if err := os.Remove(filepath.Join(dir, "file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "file"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "file/note", "keep me")
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	if err := r.Reset("HEAD", "hard"); err == nil || !strings.Contains(err.Error(), "untracked or ignored") {
		t.Errorf("hard reset should refuse an obstructing directory, got %v", err)
	}
	if got := resetWorktreeBytes(t, dir, "file/note"); got != "keep me" {
		t.Fatalf("lost untracked contents: %q", got)
	}
}

// TestResetModes checks the effect each reset mode has on HEAD, the index and
// the working tree against a real repository: soft moves only HEAD and keeps
// the staged difference staged, mixed also resets the index so the difference
// becomes unstaged, and hard additionally discards the working tree bytes
// while untracked files survive.
func TestResetModes(t *testing.T) {
	t.Run("SoftMovesHeadKeepsIndexAndWorktree", func(t *testing.T) {
		dir, c1, _ := resetModesFixture(t)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		if err := r.Reset(c1, "soft"); err != nil {
			t.Fatalf("soft reset: %v", err)
		}
		if got := gitOut(t, dir, "rev-parse", "HEAD"); got != c1 {
			t.Errorf("HEAD after soft = %q, want %q", got, c1)
		}
		if got := resetNames(t, dir, "diff", "--cached", "--name-only"); got != "f.txt" {
			t.Errorf("staged after soft = %q, want f.txt — the index must not move", got)
		}
		if got := resetNames(t, dir, "diff", "--name-only"); got != "f.txt" {
			t.Errorf("unstaged after soft = %q, want f.txt", got)
		}
		if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v3dirty\n" {
			t.Errorf("worktree after soft = %q, want the dirty bytes untouched", got)
		}
	})

	t.Run("MixedMovesHeadResetsIndexKeepsWorktree", func(t *testing.T) {
		dir, c1, _ := resetModesFixture(t)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		if err := r.Reset(c1, "mixed"); err != nil {
			t.Fatalf("mixed reset: %v", err)
		}
		if got := gitOut(t, dir, "rev-parse", "HEAD"); got != c1 {
			t.Errorf("HEAD after mixed = %q, want %q", got, c1)
		}
		if got := resetNames(t, dir, "diff", "--cached", "--name-only"); got != "" {
			t.Errorf("staged after mixed = %q, want empty — the index resets to the target", got)
		}
		if got := resetNames(t, dir, "diff", "--name-only"); got != "f.txt" {
			t.Errorf("unstaged after mixed = %q, want f.txt — the difference becomes unstaged", got)
		}
		if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v3dirty\n" {
			t.Errorf("worktree after mixed = %q, want the dirty bytes untouched", got)
		}
	})

	t.Run("HardDiscardsTrackedChangesKeepsUntracked", func(t *testing.T) {
		dir, c1, _ := resetModesFixture(t)
		writeFile(t, dir, "untracked.txt", "keep me\n")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		if err := r.Reset(c1, "hard"); err != nil {
			t.Fatalf("hard reset: %v", err)
		}
		if got := gitOut(t, dir, "rev-parse", "HEAD"); got != c1 {
			t.Errorf("HEAD after hard = %q, want %q", got, c1)
		}
		if got := resetNames(t, dir, "diff", "--cached", "--name-only"); got != "" {
			t.Errorf("staged after hard = %q, want empty", got)
		}
		if got := resetNames(t, dir, "diff", "--name-only"); got != "" {
			t.Errorf("unstaged after hard = %q, want empty — the tracked edit must be gone", got)
		}
		if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v1\n" {
			t.Errorf("worktree after hard = %q, want v1 restored", got)
		}
		if got := resetWorktreeBytes(t, dir, "untracked.txt"); got != "keep me\n" {
			t.Errorf("untracked file after hard = %q, want it kept", got)
		}
	})

	t.Run("SpaceAndNonASCIIPaths", func(t *testing.T) {
		dir := initRepo(t)
		space := "space name.txt"
		unicode := "ümlaut αβγ.txt"
		writeFile(t, dir, space, "space v1\n")
		writeFile(t, dir, unicode, "unicode v1\n")
		gitRun(t, dir, "add", "--", space, unicode)
		gitRun(t, dir, "commit", "-q", "-m", "c1")
		c1 := gitOut(t, dir, "rev-parse", "HEAD")
		writeFile(t, dir, space, "space v2\n")
		writeFile(t, dir, unicode, "unicode v2\n")
		gitRun(t, dir, "add", "--", space, unicode)
		gitRun(t, dir, "commit", "-q", "-m", "c2")
		writeFile(t, dir, space, "space dirty\n")
		writeFile(t, dir, unicode, "unicode dirty\n")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		// Mixed keeps the dirty bytes of both names, with the differences
		// unstaged; the literal pathspec of the revision must not eat them.
		if err := r.Reset(c1, "mixed"); err != nil {
			t.Fatalf("mixed reset with special paths: %v", err)
		}
		if got := gitOut(t, dir, "rev-parse", "HEAD"); got != c1 {
			t.Errorf("HEAD after mixed = %q, want %q", got, c1)
		}
		unstaged := resetNames(t, dir, "diff", "--name-only")
		for _, name := range []string{space, unicode} {
			if !strings.Contains(unstaged, name) {
				t.Errorf("unstaged %q missing %q", unstaged, name)
			}
			if got := resetWorktreeBytes(t, dir, name); !strings.HasSuffix(got, "dirty\n") {
				t.Errorf("%s after mixed = %q, want the dirty bytes", name, got)
			}
		}

		// Hard restores both files exactly.
		if err := r.Reset(c1, "hard"); err != nil {
			t.Fatalf("hard reset with special paths: %v", err)
		}
		if got := resetWorktreeBytes(t, dir, space); got != "space v1\n" {
			t.Errorf("%s after hard = %q, want v1 restored", space, got)
		}
		if got := resetWorktreeBytes(t, dir, unicode); got != "unicode v1\n" {
			t.Errorf("%s after hard = %q, want v1 restored", unicode, got)
		}
	})

	t.Run("DetachedHeadMovesHeadWithoutMovingBranches", func(t *testing.T) {
		for _, mode := range []string{"soft", "mixed", "hard", "keep"} {
			t.Run(mode, func(t *testing.T) {
				dir, c1, c2 := resetModesFixture(t)
				if mode == "keep" {
					// keep refuses when a file that differs between HEAD and
					// the target has uncommitted edits, so clear f.txt and put
					// an edit on an unrelated file that keep must preserve.
					gitRun(t, dir, "reset", "-q", "--hard", c2)
					writeFile(t, dir, "untracked.txt", "keep me\n")
				}
				gitRun(t, dir, "checkout", "-q", "--detach", c2)
				r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

				if err := r.Reset(c1, mode); err != nil {
					t.Fatalf("%s reset on detached HEAD: %v", mode, err)
				}
				if got := gitOut(t, dir, "rev-parse", "HEAD"); got != c1 {
					t.Errorf("detached HEAD after %s = %q, want %q", mode, got, c1)
				}
				if got := gitOut(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); got != "HEAD" {
					t.Errorf("HEAD after %s = %q, want detached HEAD", mode, got)
				}
				if got := gitOut(t, dir, "rev-parse", "refs/heads/main"); got != c2 {
					t.Errorf("refs/heads/main after %s = %q, want %q untouched", mode, got, c2)
				}
				switch mode {
				case "soft":
					if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v3dirty\n" {
						t.Errorf("worktree after detached soft = %q, want dirty bytes", got)
					}
				case "mixed":
					if got := resetNames(t, dir, "diff", "--cached", "--name-only"); got != "" {
						t.Errorf("staged after detached mixed = %q, want empty", got)
					}
					if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v3dirty\n" {
						t.Errorf("worktree after detached mixed = %q, want dirty bytes", got)
					}
				case "hard":
					if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v1\n" {
						t.Errorf("worktree after detached hard = %q, want v1 restored", got)
					}
				case "keep":
					if got := resetWorktreeBytes(t, dir, "f.txt"); got != "v1\n" {
						t.Errorf("worktree after detached keep = %q, want v1 restored", got)
					}
					if got := resetWorktreeBytes(t, dir, "untracked.txt"); got != "keep me\n" {
						t.Errorf("untracked file after detached keep = %q, want kept", got)
					}
				}
			})
		}
	})

	t.Run("MergeConflictInProgress", func(t *testing.T) {
		makeConflict := func(t *testing.T) (dir, head string) {
			t.Helper()
			dir = initRepo(t)
			writeFile(t, dir, "c.txt", "base\n")
			gitRun(t, dir, "add", "c.txt")
			gitRun(t, dir, "commit", "-q", "-m", "base")
			gitRun(t, dir, "checkout", "-q", "-b", "side")
			writeFile(t, dir, "c.txt", "side\n")
			gitRun(t, dir, "commit", "-q", "-am", "side")
			gitRun(t, dir, "checkout", "-q", "main")
			writeFile(t, dir, "c.txt", "main\n")
			gitRun(t, dir, "commit", "-q", "-am", "main")
			head = gitOut(t, dir, "rev-parse", "HEAD")
			cmd := exec.Command("git", "-C", dir, "merge", "side")
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("expected merge conflict, succeeded:\n%s", out)
			}
			return dir, head
		}

		// soft and keep refuse during an unmerged conflict and leave
		// MERGE_HEAD, unmerged stages and the conflicted bytes intact.
		for _, mode := range []string{"soft", "keep"} {
			dir, head := makeConflict(t)
			conflictBytes := resetWorktreeBytes(t, dir, "c.txt")
			unmergedBefore := gitOut(t, dir, "ls-files", "-u")
			r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

			if err := r.Reset(head, mode); err == nil {
				t.Errorf("%s reset succeeded during a merge conflict", mode)
			}
			if !hasRef(dir, "MERGE_HEAD") {
				t.Errorf("MERGE_HEAD disappeared after refused %s reset", mode)
			}
			if got := gitOut(t, dir, "ls-files", "-u"); got != unmergedBefore {
				t.Errorf("unmerged stages changed after refused %s reset", mode)
			}
			if got := resetWorktreeBytes(t, dir, "c.txt"); got != conflictBytes {
				t.Errorf("conflicted file changed after refused %s reset", mode)
			}
		}

		// mixed clears MERGE_HEAD and unmerged entries while keeping the
		// working tree bytes.
		dir, head := makeConflict(t)
		conflictBytes := resetWorktreeBytes(t, dir, "c.txt")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		if err := r.Reset(head, "mixed"); err != nil {
			t.Fatalf("mixed reset during a merge conflict: %v", err)
		}
		if hasRef(dir, "MERGE_HEAD") {
			t.Error("MERGE_HEAD remained after mixed reset")
		}
		if got := gitOut(t, dir, "ls-files", "-u"); got != "" {
			t.Errorf("unmerged entries remained after mixed reset: %q", got)
		}
		if got := resetWorktreeBytes(t, dir, "c.txt"); got != conflictBytes {
			t.Errorf("c.txt after mixed reset = %q, want worktree bytes kept", got)
		}

		// hard clears MERGE_HEAD and unmerged entries and restores the
		// target commit's bytes.
		dir, head = makeConflict(t)
		r = New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		if err := r.Reset(head, "hard"); err != nil {
			t.Fatalf("hard reset during a merge conflict: %v", err)
		}
		if hasRef(dir, "MERGE_HEAD") {
			t.Error("MERGE_HEAD remained after hard reset")
		}
		if got := gitOut(t, dir, "ls-files", "-u"); got != "" {
			t.Errorf("unmerged entries remained after hard reset: %q", got)
		}
		if got := resetWorktreeBytes(t, dir, "c.txt"); got != "main\n" {
			t.Errorf("c.txt after hard reset = %q, want target commit bytes", got)
		}
	})
}

// TestResetModesErrors checks the failing calls leave the repository exactly
// as it was: an unknown mode is refused before git even runs, a revision
// that does not resolve fails with nothing moved, and an unborn HEAD —
// whose own name resolves to nothing — fails the same way.
func TestResetModesErrors(t *testing.T) {
	t.Run("UnknownModeRunsNoGitCommand", func(t *testing.T) {
		dir, c1, _ := resetModesFixture(t)
		before := resetStateOf(t, dir)
		log := NewCommandLog()
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true}).WithCommandLog(log)

		err := r.Reset(c1, "bogus")
		if err == nil {
			t.Fatal("an unknown reset mode succeeded")
		}
		if !strings.Contains(err.Error(), "unknown reset mode") {
			t.Errorf("error %q missing the unknown mode reason", err)
		}
		recs, dropped := log.Snapshot()
		if len(recs) != 0 || dropped != 0 {
			t.Errorf("an invalid mode ran %d git command(s): %+v", len(recs)+dropped, recs)
		}
		if got := resetStateOf(t, dir); got != before {
			t.Errorf("repository changed by the refused mode:\n got %q\nwant %q", got, before)
		}
	})

	t.Run("MergeAndKeepSpellingMergeIsUnknown", func(t *testing.T) {
		// "merge" is a real git reset mode the API does not offer: it must be
		// refused by the same validation, not silently passed through.
		dir, c1, _ := resetModesFixture(t)
		before := resetStateOf(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		if err := r.Reset(c1, "merge"); err == nil {
			t.Error("the unsupported merge mode ran")
		}
		if got := resetStateOf(t, dir); got != before {
			t.Errorf("repository changed by the refused mode:\n got %q\nwant %q", got, before)
		}
	})

	t.Run("NonexistentRevisionFailsUnchanged", func(t *testing.T) {
		dir, _, _ := resetModesFixture(t)
		before := resetStateOf(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		if err := r.Reset("no-such-revision", "hard"); err == nil {
			t.Fatal("resetting to a nonexistent revision succeeded")
		}
		if got := resetStateOf(t, dir); got != before {
			t.Errorf("repository changed by the failed reset:\n got %q\nwant %q", got, before)
		}
	})

	t.Run("EmptyRepoFailsUnchanged", func(t *testing.T) {
		dir := initRepo(t)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		for _, mode := range []string{"soft", "mixed", "hard", "keep"} {
			if err := r.Reset("HEAD", mode); err == nil {
				t.Errorf("%s reset on an empty repository succeeded", mode)
			}
		}
		if hasRef(dir, "HEAD") {
			t.Error("HEAD was born by a reset on an empty repository")
		}
		if got := gitOut(t, dir, "status", "--porcelain"); got != "" {
			t.Errorf("empty repository status after failed resets = %q, want empty", got)
		}
	})

	t.Run("UnbornHeadFailsUnchanged", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "seed.txt", "seed\n")
		gitRun(t, dir, "add", "seed.txt")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		for _, mode := range []string{"soft", "mixed", "hard", "keep"} {
			if err := r.Reset("HEAD", mode); err == nil {
				t.Errorf("%s reset on an unborn HEAD succeeded", mode)
			}
		}
		if hasRef(dir, "HEAD") {
			t.Error("HEAD was born by a reset that should have failed")
		}
		if got := resetNames(t, dir, "diff", "--cached", "--name-only"); got != "seed.txt" {
			t.Errorf("staged after the failed resets = %q, want seed.txt still staged", got)
		}
		if got := resetWorktreeBytes(t, dir, "seed.txt"); got != "seed\n" {
			t.Errorf("worktree after the failed resets = %q, want seed bytes", got)
		}
	})
}
