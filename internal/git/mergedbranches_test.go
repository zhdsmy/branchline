package git

import (
	"strings"
	"testing"
)

// mergedBranchesFixture builds a repository whose main holds two commits:
// the base and a fast-forwarded topic commit. merged-plain sits at the base,
// ff-topic at the tip it fast-forwarded into main, unmerged carries a commit
// main does not contain, and feature/x plus the non-ASCII branch cover the
// name shapes the scan must read back exactly.
func mergedBranchesFixture(t *testing.T) (dir string, hashes map[string]string) {
	t.Helper()
	dir = initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")

	gitRun(t, dir, "branch", "merged-plain")
	gitRun(t, dir, "branch", "feature/x")
	gitRun(t, dir, "branch", "功能/hidden")

	// ff-topic gains a commit and main fast-forwards onto it: the branch
	// is merged because its tip is exactly what main now is.
	gitRun(t, dir, "checkout", "-q", "-b", "ff-topic")
	writeFile(t, dir, "b.txt", "two\n")
	gitRun(t, dir, "add", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "topic work")
	gitRun(t, dir, "checkout", "-q", "main")
	gitRun(t, dir, "merge", "-q", "--ff-only", "ff-topic")

	// unmerged gains a commit main does not have.
	gitRun(t, dir, "checkout", "-q", "-b", "unmerged", "HEAD~1")
	writeFile(t, dir, "c.txt", "three\n")
	gitRun(t, dir, "add", "c.txt")
	gitRun(t, dir, "commit", "-q", "-m", "unmerged work")
	gitRun(t, dir, "checkout", "-q", "main")

	hashes = map[string]string{}
	for _, name := range []string{"main", "merged-plain", "ff-topic", "unmerged", "feature/x", "功能/hidden"} {
		hashes[name] = strings.TrimSpace(gitOut(t, dir, "rev-parse", "refs/heads/"+name))
	}
	return dir, hashes
}

// MergedBranches lists every local branch merged into the target with the
// commit it points at: the fast-forwarded topic, the branches pinned at
// ancestors, the slashed and non-ASCII names, and the target itself — while
// a branch with commits the target does not contain is not in the list.
func TestMergedBranchesListsMergedBranches(t *testing.T) {
	dir, hashes := mergedBranchesFixture(t)
	r := New(&LocalExecutor{Dir: dir})

	list, err := r.MergedBranches("main")
	if err != nil {
		t.Fatalf("MergedBranches(main) error: %v", err)
	}
	byName := map[string]string{}
	for _, mb := range list {
		byName[mb.Name] = mb.Hash
	}
	for _, name := range []string{"main", "merged-plain", "ff-topic", "feature/x", "功能/hidden"} {
		got, ok := byName[name]
		if !ok {
			t.Fatalf("MergedBranches(main) missing %s: %+v", name, list)
		}
		if got != hashes[name] {
			t.Fatalf("MergedBranches(main) %s hash = %q, want %q", name, got, hashes[name])
		}
	}
	if _, ok := byName["unmerged"]; ok {
		t.Fatalf("MergedBranches(main) lists unmerged at %q: %+v", byName["unmerged"], list)
	}
}

// MergedBranches is a read: no branch of the repository changes for it.
func TestMergedBranchesLeavesRepositoryUntouched(t *testing.T) {
	dir, hashes := mergedBranchesFixture(t)
	r := New(&LocalExecutor{Dir: dir})
	if _, err := r.MergedBranches("main"); err != nil {
		t.Fatalf("MergedBranches(main) error: %v", err)
	}
	for name, want := range hashes {
		got := strings.TrimSpace(gitOut(t, dir, "rev-parse", "refs/heads/"+name))
		if got != want {
			t.Fatalf("branch %s moved for a read: %q, want %q", name, got, want)
		}
	}
}

// A target another branch was merged into answers through the merge commit:
// the merged branch is an ancestor of the target without ever having been
// fast-forwarded.
func TestMergedBranchesThroughMergeCommit(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	gitRun(t, dir, "checkout", "-q", "-b", "feature")
	writeFile(t, dir, "b.txt", "two\n")
	gitRun(t, dir, "add", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "feature work")
	gitRun(t, dir, "checkout", "-q", "main")
	gitRun(t, dir, "merge", "-q", "--no-ff", "feature", "-m", "merge feature")

	r := New(&LocalExecutor{Dir: dir})
	list, err := r.MergedBranches("main")
	if err != nil {
		t.Fatalf("MergedBranches(main) error: %v", err)
	}
	found := false
	for _, mb := range list {
		if mb.Name == "feature" {
			found = true
			if want := strings.TrimSpace(gitOut(t, dir, "rev-parse", "refs/heads/feature")); mb.Hash != want {
				t.Fatalf("feature hash = %q, want %q", mb.Hash, want)
			}
		}
	}
	if !found {
		t.Fatalf("MergedBranches after a merge commit = %+v, want feature in it", list)
	}
}

// MergedBranches returns an error for a target that does not exist rather
// than an empty list: nothing merged into a missing branch is not the same
// answer as no branches being merged.
func TestMergedBranchesMissingTarget(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "b.txt", "two\n")
	gitRun(t, dir, "add", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "second")

	r := New(&LocalExecutor{Dir: dir})
	if _, err := r.MergedBranches("no-such-branch"); err == nil {
		t.Fatal("MergedBranches(no-such-branch) = nil error, want error")
	}
	if _, err := r.MergedBranches("  "); err == nil {
		t.Fatal("MergedBranches(blank) = nil error, want error")
	}
	// A name that is no branch but resolves as a revision — the parent of
	// main — is not a target either: without the exact-ref verification
	// the scan would answer for it, listing branches merged into a branch
	// that does not exist.
	if _, err := r.MergedBranches("main~1"); err == nil {
		t.Fatal("MergedBranches(main~1) = nil error, want error: main~1 is a revision, not a branch")
	}
}

// A repository without commits answers an error as well: the target does
// not exist there either, and an empty list would read as nothing to
// delete where the truth is that the question cannot be answered.
func TestMergedBranchesUnbornRepository(t *testing.T) {
	dir := initRepo(t)
	r := New(&LocalExecutor{Dir: dir})
	if _, err := r.MergedBranches("main"); err == nil {
		t.Fatal("MergedBranches on an unborn repository = nil error, want error")
	}
}

// MergedBranches reads relative to the named target branch regardless of
// HEAD: on a detached HEAD it still returns the exact same merged set.
func TestMergedBranchesDetachedHEAD(t *testing.T) {
	dir, hashes := mergedBranchesFixture(t)
	gitRun(t, dir, "checkout", "-q", "--detach", "unmerged")

	r := New(&LocalExecutor{Dir: dir})
	list, err := r.MergedBranches("main")
	if err != nil {
		t.Fatalf("MergedBranches(main) on detached HEAD error: %v", err)
	}
	byName := map[string]string{}
	for _, mb := range list {
		byName[mb.Name] = mb.Hash
	}
	for _, name := range []string{"main", "merged-plain", "ff-topic", "feature/x", "功能/hidden"} {
		if got := byName[name]; got != hashes[name] {
			t.Fatalf("detached HEAD MergedBranches(main) %s = %q, want %q", name, got, hashes[name])
		}
	}
	if _, ok := byName["unmerged"]; ok {
		t.Fatalf("detached HEAD MergedBranches(main) unexpectedly included unmerged: %+v", list)
	}
}
