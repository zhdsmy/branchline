package git

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// csmGitInput runs git in dir with stdin, using the same isolated
// configuration as gitRun.
func csmGitInput(t *testing.T, dir, input string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	cmd.Stdin = strings.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// csmGitRaw returns the untrimmed output of a git command in dir.
func csmGitRaw(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// csmLogMessage returns the exact bytes of git log -1 --format=%B, without
// trimming, so whitespace at the message's edges stays visible.
func csmLogMessage(t *testing.T, dir string) string {
	t.Helper()
	return csmGitRaw(t, dir, "log", "-1", "--format=%B")
}

// csmUUConflict builds a both-modified conflict on uu.txt: the merge of
// branch side into main stops unresolved.
func csmUUConflict(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "uu.txt", "base\n")
	gitRun(t, dir, "add", "uu.txt")
	gitRun(t, dir, "commit", "-qm", "base")
	gitRun(t, dir, "checkout", "-qb", "side")
	writeFile(t, dir, "uu.txt", "side\n")
	gitRun(t, dir, "commit", "-qam", "side")
	gitRun(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "uu.txt", "main\n")
	gitRun(t, dir, "commit", "-qam", "main")
	cmd := exec.Command("git", "-C", dir, "merge", "--no-edit", "side")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("fixture merge unexpectedly clean: %s", out)
	}
	return dir
}

// csmIdentity reads the conflict identity of path or fails.
func csmIdentity(t *testing.T, r *Repo, path string) ConflictIdentity {
	t.Helper()
	st, err := r.Status()
	must(t, err)
	id, ok := st.ConflictIdentity(path)
	if !ok {
		t.Fatalf("%s is not unmerged: %+v", path, st.Conflicts)
	}
	return id
}

// csmStashShowNames returns the paths of the newest stash entry, split on
// the NUL separator so file names with spaces survive intact.
func csmStashShowNames(t *testing.T, dir string) []string {
	t.Helper()
	out := csmGitRaw(t, dir, "stash", "show", "--name-only", "-z", "stash@{0}")
	var names []string
	for _, name := range strings.Split(out, "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// Commit messages keep their '#' lines: references like "#123 fixed the
// crash" and markdown headings are ordinary content, because git only
// treats '#' lines as comments when it seeds an editor, and CommitWith
// feeds the finished message through -F. Commits, amends and signed-off
// commits all keep the lines.
func TestCommitStashMarkerFixCommitKeepsHashLines(t *testing.T) {
	t.Run("commit", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "a.txt", "one\n")
		gitRun(t, dir, "add", "a.txt")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		message := "Fix the parser\n\n#123 tracks the remaining work\n## Notes\nbody text\n"
		must(t, r.CommitWith(message, false, CommitOptions{}))
		got := csmLogMessage(t, dir)
		for _, line := range []string{"#123 tracks the remaining work", "## Notes", "body text"} {
			if !strings.Contains(got, line) {
				t.Fatalf("committed message lost the line %q: got %q", line, got)
			}
		}
	})
	t.Run("amend", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "a.txt", "one\n")
		gitRun(t, dir, "add", "a.txt")
		gitRun(t, dir, "commit", "-qm", "original")
		writeFile(t, dir, "a.txt", "two\n")
		gitRun(t, dir, "add", "a.txt")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		must(t, r.CommitWith("Amended subject\n\n#456 still open\n", true, CommitOptions{}))
		got := csmLogMessage(t, dir)
		if !strings.Contains(got, "#456 still open") {
			t.Fatalf("amended message lost the hash line: got %q", got)
		}
	})
	t.Run("signoff explicit author", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "a.txt", "one\n")
		gitRun(t, dir, "add", "a.txt")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		message := "Signed work\n\n#789 tracked there\n"
		must(t, r.CommitWith(message, false, CommitOptions{SignedOff: true, Name: "Ada", Email: "ada@example.com"}))
		got := csmLogMessage(t, dir)
		if !strings.Contains(got, "#789 tracked there") {
			t.Fatalf("signed-off message lost the hash line: got %q", got)
		}
		if !strings.Contains(got, "Signed-off-by: Ada <ada@example.com>") {
			t.Fatalf("signed-off message lost the trailer: got %q", got)
		}
	})
	t.Run("signoff native", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "a.txt", "one\n")
		gitRun(t, dir, "add", "a.txt")
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		message := "Signed work\n\n#790 tracked there\n"
		must(t, r.CommitWith(message, false, CommitOptions{SignedOff: true}))
		got := csmLogMessage(t, dir)
		if !strings.Contains(got, "#790 tracked there") {
			t.Fatalf("signed-off message lost the hash line: got %q", got)
		}
		if !strings.Contains(got, "Signed-off-by: Ada <ada@example.com>") {
			t.Fatalf("signed-off message lost the trailer: got %q", got)
		}
	})
}

// A repository that configures commit.cleanup=strip keeps its choice:
// the same '#' lines git keeps by default are stripped there, exactly as
// git itself would strip them.
func TestCommitStashMarkerFixCommitFollowsCleanupConfig(t *testing.T) {
	dir := initRepo(t)
	gitRun(t, dir, "config", "commit.cleanup", "strip")
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	message := "Fix the parser\n\n#123 tracks the remaining work\n## Notes\nbody text\n"
	must(t, r.CommitWith(message, false, CommitOptions{}))
	got := csmLogMessage(t, dir)
	if strings.Contains(got, "#123 tracks the remaining work") || strings.Contains(got, "## Notes") {
		t.Fatalf("commit.cleanup=strip kept the hash lines: got %q", got)
	}
	if !strings.Contains(got, "body text") {
		t.Fatalf("commit.cleanup=strip lost ordinary content: got %q", got)
	}
}

// The whitespace cleanup of a message fed through -F matches git exactly:
// run through CommitWith and through a bare git commit -F - in the same
// repository, a message with trailing blank lines and trailing spaces
// produces the same committed bytes both ways.
func TestCommitStashMarkerFixCommitWhitespaceMatchesGit(t *testing.T) {
	dir := initRepo(t)
	gitRun(t, dir, "commit", "-q", "--allow-empty", "-m", "initial")
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	message := "Subject line\n\nbody with trailing space   \nsecond line  \n\n\n"
	must(t, r.CommitWith(message, false, CommitOptions{}))
	ours := csmLogMessage(t, dir)

	gitRun(t, dir, "reset", "-q", "--soft", "HEAD~1")
	csmGitInput(t, dir, message, "commit", "-q", "-F", "-")
	theirs := csmLogMessage(t, dir)

	if ours != theirs {
		t.Fatalf("CommitWith committed %q, bare git commit -F - committed %q", ours, theirs)
	}
}

// A partial stash takes exactly the paths it is given: file names with a
// leading or trailing space are legal on every supported platform, so
// stashing only " x.txt" leaves the changes of the unspaced x.txt in the
// working tree, and the stash entry holds the spaced file alone.
func TestCommitStashMarkerFixStashPathsKeepsSpaceInFileNames(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "x.txt", "base\n")
	writeFile(t, dir, " x.txt", "base\n")
	gitRun(t, dir, "add", "x.txt", " x.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "x.txt", "normal-file work\n")
	writeFile(t, dir, " x.txt", "spaced-file work\n")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	must(t, r.StashPaths("partial", []string{" x.txt"}))

	st := gitOut(t, dir, "status", "--porcelain")
	if !strings.Contains(st, "M x.txt") {
		t.Fatalf("the unselected file x.txt lost its changes or was stashed: status %q", st)
	}
	if strings.Contains(st, "M  x.txt") || strings.Contains(st, "M \" x.txt\"") {
		t.Fatalf("the selected file ' x.txt' was not stashed: status %q", st)
	}
	body, err := os.ReadFile(dir + "/ x.txt")
	must(t, err)
	if string(body) != "base\n" {
		t.Fatalf("the selected file ' x.txt' was not restored to base: %q", body)
	}
	body, err = os.ReadFile(dir + "/x.txt")
	must(t, err)
	if string(body) != "normal-file work\n" {
		t.Fatalf("the unselected file x.txt was rewritten: %q", body)
	}
	names := csmStashShowNames(t, dir)
	if len(names) != 1 || names[0] != " x.txt" {
		t.Fatalf("stash holds %q, want exactly [' x.txt']", names)
	}
}

// A file whose name ends in a space stashes by its exact name too: with
// the trailing-space file the only change, the stash succeeds and restores
// the committed content.
func TestCommitStashMarkerFixStashPathsTrailingSpaceFile(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "x.txt ", "base\n")
	gitRun(t, dir, "add", "x.txt ")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "x.txt ", "trailing-space work\n")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	must(t, r.StashPaths("partial", []string{"x.txt "}))

	body, err := os.ReadFile(dir + "/x.txt ")
	must(t, err)
	if string(body) != "base\n" {
		t.Fatalf("the trailing-space file was not restored to base: %q", body)
	}
	names := csmStashShowNames(t, dir)
	if len(names) != 1 || names[0] != "x.txt " {
		t.Fatalf("stash holds %q, want exactly ['x.txt ']", names)
	}
}

// Empty strings in the path list are skipped rather than passed to git:
// a list of empties plus one real path stashes the real path, and a list
// of nothing but empties is the error it always was.
func TestCommitStashMarkerFixStashPathsSkipsEmptyPaths(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "x.txt", "base\n")
	gitRun(t, dir, "add", "x.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "x.txt", "work\n")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	must(t, r.StashPaths("partial", []string{"", "x.txt"}))
	body, err := os.ReadFile(dir + "/x.txt")
	must(t, err)
	if string(body) != "base\n" {
		t.Fatalf("x.txt was not stashed with the empty path skipped: %q", body)
	}

	writeFile(t, dir, "x.txt", "work again\n")
	if err := r.StashPaths("partial", []string{"", ""}); err == nil {
		t.Fatal("a list of empty paths must remain an error")
	}
}

// A bare seven-equals separator line — a markdown setext underline — is
// content, not a conflict marker. Only the lines that open, close or
// rebase a conflict block count by themselves, so a separator only ever
// accompanies a real opening or closing marker.
func TestCommitStashMarkerFixHasConflictMarkers(t *testing.T) {
	for _, clean := range []string{
		"Title\n=======\n",
		"Title\r\n=======\r\n",
	} {
		if HasConflictMarkers(clean) {
			t.Errorf("false positive on the bare separator in %q", clean)
		}
	}
	for _, marked := range []string{
		"a\n=======\n>>>>>>> x\n",
		"<<<<<<< a\nb\n=======\n",
		"a\n||||||| base\n",
	} {
		if !HasConflictMarkers(marked) {
			t.Errorf("markers missed in %q", marked)
		}
	}
}

// Mark Resolved accepts a resolution whose only marker-shaped line is a
// bare setext underline, staging exactly what the user wrote; content that
// still carries a real closing marker is refused as before.
func TestCommitStashMarkerFixMarkResolvedAcceptsEqualsUnderline(t *testing.T) {
	t.Run("clean underline accepted", func(t *testing.T) {
		dir := csmUUConflict(t)
		resolution := "Merged title\n=======\n\nmerged body\n"
		writeFile(t, dir, "uu.txt", resolution)

		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		id := csmIdentity(t, r, "uu.txt")
		must(t, r.SafeMarkConflictResolved("uu.txt", id))
		if out := gitOut(t, dir, "ls-files", "-u"); out != "" {
			t.Fatalf("file still unmerged after a clean resolution: %q", out)
		}
		if staged := csmGitRaw(t, dir, "show", ":uu.txt"); staged != resolution {
			t.Fatalf("staged content = %q, want the resolution %q", staged, resolution)
		}
	})
	t.Run("closing marker refused", func(t *testing.T) {
		dir := csmUUConflict(t)
		writeFile(t, dir, "uu.txt", "Merged title\n=======\n\nmerged body\n>>>>>>> side\n")

		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		id := csmIdentity(t, r, "uu.txt")
		err := r.SafeMarkConflictResolved("uu.txt", id)
		if !errors.Is(err, ErrConflictMarkersRemain) {
			t.Fatalf("err %v, want ErrConflictMarkersRemain", err)
		}
		if out := gitOut(t, dir, "ls-files", "-u"); out == "" {
			t.Fatal("a refused resolution must leave the file unmerged")
		}
	})
}

// Save & Mark Resolved accepts the same setext-underlined resolution:
// the written bytes land in the working tree and the index exactly, while
// content with a real closing marker is still refused before anything is
// written.
func TestCommitStashMarkerFixWriteResolvedAcceptsEqualsUnderline(t *testing.T) {
	t.Run("clean underline accepted", func(t *testing.T) {
		dir := csmUUConflict(t)
		resolution := "Merged title\n=======\n\nmerged body\n"

		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		id := csmIdentity(t, r, "uu.txt")
		must(t, r.SafeWriteResolvedConflict("uu.txt", resolution, id))
		if out := gitOut(t, dir, "ls-files", "-u"); out != "" {
			t.Fatalf("file still unmerged after a clean resolution: %q", out)
		}
		body, err := os.ReadFile(dir + "/uu.txt")
		must(t, err)
		if string(body) != resolution {
			t.Fatalf("worktree content = %q, want the resolution %q", body, resolution)
		}
		if staged := csmGitRaw(t, dir, "show", ":uu.txt"); staged != resolution {
			t.Fatalf("staged content = %q, want the resolution %q", staged, resolution)
		}
	})
	t.Run("closing marker refused", func(t *testing.T) {
		dir := csmUUConflict(t)
		resolution := "Merged title\n=======\n\nmerged body\n>>>>>>> side\n"

		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		id := csmIdentity(t, r, "uu.txt")
		err := r.SafeWriteResolvedConflict("uu.txt", resolution, id)
		if !errors.Is(err, ErrConflictMarkersRemain) {
			t.Fatalf("err %v, want ErrConflictMarkersRemain", err)
		}
		if out := gitOut(t, dir, "ls-files", "-u"); out == "" {
			t.Fatal("a refused resolution must leave the file unmerged")
		}
	})
}
