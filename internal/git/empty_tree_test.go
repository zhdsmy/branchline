package git

import (
	"context"
	"strings"
	"testing"
)

// initRepoFormat initializes a repository in the object format named, as
// initRepo does for sha1.
func initRepoFormat(t *testing.T, objectFormat string) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main", "--object-format="+objectFormat)
	gitRun(t, dir, "config", "user.name", "Ada")
	gitRun(t, dir, "config", "user.email", "ada@example.com")
	return dir
}

// hashObjectRuns counts the git hash-object invocations in a command log:
// the command resolving the empty tree runs, which must not join the diff
// reads of a sha1 repository and must run at most once per repository.
func hashObjectRuns(t *testing.T, log *CommandLog) int {
	t.Helper()
	n := 0
	records, _ := log.Snapshot()
	for _, rec := range records {
		if len(rec.Args) > 0 && rec.Args[0] == "hash-object" {
			n++
		}
	}
	return n
}

// In a sha256 repository the root commit reads against the empty tree of
// the repository's own hash algorithm: the file list, the range patch and
// the binary change all resolve, where the sha1 empty-tree object id is an
// unknown revision. Binary content in the root commit reads as a binary
// patch, exactly as in a sha1 repository.
func TestCompareDiffFixSHA256RootCommit(t *testing.T) {
	dir := initRepoFormat(t, "sha256")
	writeFile(t, dir, "f.txt", "content\n")
	writeFile(t, dir, "bin.dat", "binary\x00\x01\x02payload\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "root")
	root := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	if len(root) != 64 {
		t.Fatalf("fixture root hash %q is not sha256", root)
	}

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	files, err := r.RangeFiles("", root)
	if err != nil {
		t.Fatalf("RangeFiles of a sha256 root commit: %v", err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if len(files) != 2 || !containsString(paths, "f.txt") || !containsString(paths, "bin.dat") {
		t.Fatalf("RangeFiles = %+v, want f.txt and bin.dat added", files)
	}

	raw, err := r.RangeDiff("", root)
	if err != nil {
		t.Fatalf("RangeDiff of a sha256 root commit: %v", err)
	}
	if !strings.Contains(raw, "+content") {
		t.Fatalf("RangeDiff = %q, want the added content line", raw)
	}
	if !strings.Contains(raw, "Binary files") {
		t.Fatalf("RangeDiff = %q, want the binary change of bin.dat marked binary", raw)
	}

	patch, err := r.RangeFileDiff("", root, FileChange{Path: "f.txt", Status: 'A'})
	if err != nil {
		t.Fatalf("RangeFileDiff of a sha256 root commit file: %v", err)
	}
	if !strings.Contains(patch, "+content") {
		t.Fatalf("RangeFileDiff = %q, want the added content line", patch)
	}
	binPatch, err := r.RangeFileDiff("", root, FileChange{Path: "bin.dat", Status: 'A'})
	if err != nil {
		t.Fatalf("RangeFileDiff of the binary file: %v", err)
	}
	if !strings.Contains(binPatch, "Binary files") {
		t.Fatalf("RangeFileDiff of bin.dat = %q, want a binary patch", binPatch)
	}

	// CompareSides reads the empty side of the root comparison as empty and
	// the file's content at the root commit.
	local, remote, _, _, err := r.CompareSides("", root, "f.txt")
	if err != nil {
		t.Fatalf("CompareSides of a sha256 root commit: %v", err)
	}
	if len(local) != 0 {
		t.Fatalf("CompareSides empty-tree side = %q, want empty", local)
	}
	if string(remote) != "content\n" {
		t.Fatalf("CompareSides commit side = %q, want the file's content", remote)
	}

	tree, err := r.EmptyTree()
	if err != nil {
		t.Fatalf("EmptyTree of a sha256 repository: %v", err)
	}
	if len(tree) != 64 || !isHex(tree) {
		t.Fatalf("EmptyTree = %q, want the 64-digit sha256 empty tree", tree)
	}
	if tree == "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("EmptyTree = %q, the sha1 empty tree, which a sha256 repository does not have", tree)
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// A sha1 repository's diff reads send exactly the git commands they sent
// before the empty tree resolved per repository: the root commit's file
// list, patch and single-file patch are three plain diff invocations, and
// no git hash-object runs at all — the sha1 empty tree comes from the
// object ids the read already carries.
func TestCompareDiffFixSHA1CommandsUnchanged(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "f.txt", "content\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "root")
	root := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))

	log := NewCommandLog()
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true}).WithCommandLog(log)

	if _, err := r.RangeFiles("", root); err != nil {
		t.Fatalf("RangeFiles: %v", err)
	}
	if _, err := r.RangeDiff("", root); err != nil {
		t.Fatalf("RangeDiff: %v", err)
	}
	if _, err := r.RangeFileDiff("", root, FileChange{Path: "f.txt", Status: 'A'}); err != nil {
		t.Fatalf("RangeFileDiff: %v", err)
	}

	records, _ := log.Snapshot()
	if len(records) != 3 {
		var cmds []string
		for _, rec := range records {
			cmds = append(cmds, strings.Join(rec.Args, " "))
		}
		t.Fatalf("sha1 root reads ran %d commands %q, want exactly the 3 diff invocations of before", len(records), cmds)
	}
	if n := hashObjectRuns(t, log); n != 0 {
		t.Fatalf("sha1 root reads ran git hash-object %d times, want 0: the sha1 empty tree is constant", n)
	}
	for _, rec := range records {
		args := rec.Args
		if len(args) > 0 && args[0] == "--literal-pathspecs" {
			args = args[1:]
		}
		if len(args) == 0 || args[0] != "diff" {
			t.Fatalf("sha1 root read ran %q, want only git diff invocations", strings.Join(rec.Args, " "))
		}
	}
}

// Reading several diffs of one repository asks git for the empty tree at
// most once, however the revisions are named: the resolution is cached for
// the repository, copies of it included. Reads whose revision already is a
// full object id never ask at all.
func TestCompareDiffFixEmptyTreeCachedOnce(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "f.txt", "content\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "root")

	log := NewCommandLog()
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true}).WithCommandLog(log)

	// "HEAD" names no object id, so each read must resolve the empty tree
	// itself; only the first may ask git for it.
	for i := 0; i < 3; i++ {
		if _, err := r.RangeDiff("", "HEAD"); err != nil {
			t.Fatalf("RangeDiff %d: %v", i, err)
		}
	}
	if n := hashObjectRuns(t, log); n > 1 {
		t.Fatalf("three root diffs by name ran git hash-object %d times, want at most 1: the empty tree is cached per repository", n)
	}

	// Copies of the Repo share the cache: a context copy asks nothing more.
	if _, err := r.WithContext(context.TODO()).RangeFiles("", "HEAD"); err != nil {
		t.Fatalf("RangeFiles of the copy: %v", err)
	}
	if n := hashObjectRuns(t, log); n > 1 {
		t.Fatalf("a Repo copy ran git hash-object again (%d total), want the cache shared across copies", n)
	}

	// A root diff of a full object id infers the format from the id and
	// never asks.
	before, _ := log.Snapshot()
	beforeCount := len(before)
	root := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	if _, err := r.RangeDiff("", root); err != nil {
		t.Fatalf("RangeDiff by hash: %v", err)
	}
	after, _ := log.Snapshot()
	if got := len(after); got != beforeCount+1 {
		t.Fatalf("root diff by full hash ran %d commands, want exactly the 1 diff invocation", got-beforeCount)
	}
}

// The parent of a sha256 repository's root commit is its empty tree even
// when the commit is named by an abbreviation of exactly 40 hexadecimal
// digits — a prefix whose length alone would read as sha1. rev-list
// resolves the id before the tree's format is decided, so the answer is
// the sha256 empty tree the merge prediction can use, not the sha1 one
// the repository does not have.
func TestCompareDiffFixSHA256RootParentByShortID(t *testing.T) {
	dir := initRepoFormat(t, "sha256")
	writeFile(t, dir, "f.txt", "content\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "root")
	root := strings.TrimSpace(gitOut(t, dir, "rev-parse", "HEAD"))
	if len(root) != 64 {
		t.Fatalf("fixture root hash %q is not sha256", root)
	}
	short40 := root[:40]

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	tree, err := r.parentOf(short40, 1)
	if err != nil {
		t.Fatalf("parentOf of the sha256 root by its 40-digit abbreviation: %v", err)
	}
	if tree != emptyTreeSHA256 {
		t.Fatalf("parentOf(%q) = %q, want the sha256 empty tree %q: a 40-digit sha256 abbreviation must not read as sha1", short40, tree, emptyTreeSHA256)
	}

	// The full id answers the same.
	full, err := r.parentOf(root, 1)
	if err != nil {
		t.Fatalf("parentOf of the sha256 root by its full id: %v", err)
	}
	if full != emptyTreeSHA256 {
		t.Fatalf("parentOf of the full id = %q, want %q", full, emptyTreeSHA256)
	}

	// A sha1 repository's root by an abbreviation is the sha1 empty
	// tree, as before.
	sha1dir := initRepo(t)
	writeFile(t, sha1dir, "f.txt", "content\n")
	gitRun(t, sha1dir, "add", "-A")
	gitRun(t, sha1dir, "commit", "-q", "-m", "root")
	sha1root := strings.TrimSpace(gitOut(t, sha1dir, "rev-parse", "HEAD"))
	r1 := New(&LocalExecutor{Dir: sha1dir, NoGlobalConfig: true})
	sha1tree, err := r1.parentOf(sha1root[:12], 1)
	if err != nil {
		t.Fatalf("parentOf of the sha1 root by abbreviation: %v", err)
	}
	if sha1tree != emptyTreeSHA1 {
		t.Fatalf("sha1 root parent = %q, want the sha1 empty tree %q", sha1tree, emptyTreeSHA1)
	}
}
