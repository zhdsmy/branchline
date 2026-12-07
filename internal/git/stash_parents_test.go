package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// stashParentsRepo builds a repository with one commit and returns its
// directory and a helper running git inside it, for the Stash parents tests.
func stashParentsRepo(t *testing.T) (string, func(args ...string) string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_TERMINAL_PROMPT=0",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Ada")
	git("config", "user.email", "ada@example.com")
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one\n")
	git("add", "a.txt")
	git("commit", "-q", "-m", "initial")
	return dir, func(args ...string) string { return git(args...) }
}

func stashWriteFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A plain stash carries two parents: the commit it was made on and the index
// commit; a stash including untracked files carries a third, the untracked
// commit. Messages holding colons, quotes and non-ASCII text parse whole.
func TestStashListParents(t *testing.T) {
	t.Run("tracked-only stash has two parents", func(t *testing.T) {
		dir, git := stashParentsRepo(t)
		head := strings.TrimSpace(git("rev-parse", "HEAD"))
		stashWriteFile(t, dir, "a.txt", "one\ntwo\n")
		git("stash", "push", "-q", "-m", "plain work")

		stashes, err := New(&LocalExecutor{Dir: dir}).Stashes()
		if err != nil {
			t.Fatalf("Stashes: %v", err)
		}
		if len(stashes) != 1 {
			t.Fatalf("stash count = %d, want 1", len(stashes))
		}
		s := stashes[0]
		if len(s.Parents) != 2 {
			t.Fatalf("parents = %v, want exactly two (base, index)", s.Parents)
		}
		if s.Parents[0] != head {
			t.Fatalf("first parent = %q, want the base commit %q", s.Parents[0], head)
		}
		if s.Parents[1] == "" || s.Parents[1] == s.Parents[0] {
			t.Fatalf("index parent = %q, want a distinct hash", s.Parents[1])
		}
	})

	t.Run("untracked stash has three parents", func(t *testing.T) {
		dir, git := stashParentsRepo(t)
		head := strings.TrimSpace(git("rev-parse", "HEAD"))
		stashWriteFile(t, dir, "a.txt", "one\ntwo\n")
		stashWriteFile(t, dir, "new.txt", "brand new\n")
		git("stash", "push", "-q", "-u", "-m", "work with untracked")

		stashes, err := New(&LocalExecutor{Dir: dir}).Stashes()
		if err != nil {
			t.Fatalf("Stashes: %v", err)
		}
		if len(stashes) != 1 {
			t.Fatalf("stash count = %d, want 1", len(stashes))
		}
		s := stashes[0]
		if len(s.Parents) != 3 {
			t.Fatalf("parents = %v, want exactly three (base, index, untracked)", s.Parents)
		}
		if s.Parents[0] != head {
			t.Fatalf("first parent = %q, want the base commit %q", s.Parents[0], head)
		}
		// The untracked commit is a root of its own: rev-parse resolves it,
		// and it carries the untracked file.
		if out := strings.TrimSpace(git("rev-parse", "--verify", s.Parents[2])); out != s.Parents[2] {
			t.Fatalf("untracked parent %q does not resolve: %q", s.Parents[2], out)
		}
		if out := git("ls-tree", "--name-only", s.Parents[2]); !strings.Contains(out, "new.txt") {
			t.Fatalf("untracked commit tree = %q, want new.txt in it", out)
		}
	})

	t.Run("message punctuation and unicode survive", func(t *testing.T) {
		dir, git := stashParentsRepo(t)
		stashWriteFile(t, dir, "a.txt", "one\ntwo\n")
		message := `fix: the "quoted" part — 中文说明`
		git("stash", "push", "-q", "-m", message)

		stashes, err := New(&LocalExecutor{Dir: dir}).Stashes()
		if err != nil {
			t.Fatalf("Stashes: %v", err)
		}
		if len(stashes) != 1 {
			t.Fatalf("stash count = %d, want 1", len(stashes))
		}
		s := stashes[0]
		if !strings.Contains(s.Message, message) {
			t.Fatalf("message = %q, want it to contain %q", s.Message, message)
		}
		if len(s.Parents) != 2 {
			t.Fatalf("parents = %v, want exactly two", s.Parents)
		}
	})

	t.Run("parents match what rev-parse reports", func(t *testing.T) {
		dir, git := stashParentsRepo(t)
		stashWriteFile(t, dir, "a.txt", "one\ntwo\n")
		git("stash", "push", "-q", "-u", "-m", "check")
		stashWriteFile(t, dir, "a.txt", "one\ntwo\nthree\n")
		git("stash", "push", "-q", "-m", "check two")

		stashes, err := New(&LocalExecutor{Dir: dir}).Stashes()
		if err != nil {
			t.Fatalf("Stashes: %v", err)
		}
		if len(stashes) != 2 {
			t.Fatalf("stash count = %d, want 2", len(stashes))
		}
		for _, s := range stashes {
			want := strings.Fields(strings.TrimSpace(git("rev-list", "--no-commit-header", "--format=%P", "-n", "1", s.Hash)))
			if len(want) != len(s.Parents) {
				t.Fatalf("%s parents = %v, rev-list says %v", s.Name, s.Parents, want)
			}
			for i := range want {
				if s.Parents[i] != want[i] {
					t.Fatalf("%s parent %d = %q, rev-list says %q", s.Name, i, s.Parents[i], want[i])
				}
			}
		}
	})
}
