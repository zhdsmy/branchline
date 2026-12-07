package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNewGitRepoConfigBytesMatchGitConfig builds one repository through
// newGitRepo and a control repository whose identity two plain git config
// invocations write, and requires the .git/config bytes to be identical:
// the fixture's own way of recording the identity must stay byte-for-byte
// interchangeable with the git commands it replaces. The identity must
// also read back through git itself.
func TestNewGitRepoConfigBytesMatchGitConfig(t *testing.T) {
	controlDir := filepath.Join(t.TempDir(), "control")
	if err := os.MkdirAll(controlDir, 0o755); err != nil {
		t.Fatalf("mkdir control repo: %v", err)
	}
	runGitCommand(t, controlDir, "init", "-b", "main")
	runGitCommand(t, controlDir, "config", "user.name", "Branchline Test")
	runGitCommand(t, controlDir, "config", "user.email", "test@branchline.local")

	subject := newGitRepo(t, "subject")

	controlBytes, err := os.ReadFile(filepath.Join(controlDir, ".git", "config"))
	if err != nil {
		t.Fatalf("read control .git/config: %v", err)
	}
	subjectBytes, err := os.ReadFile(filepath.Join(subject.Path(), ".git", "config"))
	if err != nil {
		t.Fatalf("read subject .git/config: %v", err)
	}
	if !bytes.Equal(controlBytes, subjectBytes) {
		t.Fatalf(".git/config bytes differ:\ncontrol (%d bytes):\n%q\nsubject (%d bytes):\n%q",
			len(controlBytes), controlBytes, len(subjectBytes), subjectBytes)
	}

	if got := runGitCommand(t, subject.Path(), "config", "--get", "user.name"); got != "Branchline Test\n" {
		t.Fatalf("git config --get user.name = %q, want %q", got, "Branchline Test\n")
	}
	if got := runGitCommand(t, subject.Path(), "config", "--get", "user.email"); got != "test@branchline.local\n" {
		t.Fatalf("git config --get user.email = %q, want %q", got, "test@branchline.local\n")
	}
}

// TestLinearBisectFixtureShape pins the repository shape bisectLinearFixture
// builds independently of how it builds it: n commits oldest first, each
// revising f.txt to "revision i\n" under the subject "revision i", the whole
// chain linear on main, the worktree and index clean afterwards, and the
// first commit chaining onto whatever HEAD the fixture was called with.
func TestLinearBisectFixtureShape(t *testing.T) {
	t.Run("fresh repository", func(t *testing.T) {
		repo := newGitRepo(t, "bisect-shape-fresh")
		const n = 8
		hashes := bisectLinearFixture(t, repo, n)
		assertBisectFixtureChain(t, repo, hashes, n, "")
	})

	t.Run("chains onto existing head", func(t *testing.T) {
		repo := newGitRepo(t, "bisect-shape-chained")
		seed := repo.CommitFile("seed.txt", "seed\n", "seed")
		const n = 3
		hashes := bisectLinearFixture(t, repo, n)
		assertBisectFixtureChain(t, repo, hashes, n, seed)
		if got := strings.TrimSpace(repo.Git("rev-list", "--count", "main")); got != "4" {
			t.Fatalf("rev-list --count main = %q, want 4 (seed plus %d revisions)", got, n)
		}
		if got := repo.Git("show", "main:seed.txt"); got != "seed\n" {
			t.Fatalf("main:seed.txt = %q, want the pre-existing file preserved", got)
		}
	})
}

// assertBisectFixtureChain verifies the shared shape of one bisect fixture:
// the returned hashes are exactly main's commits oldest first (over the n
// revisions), revision i carries subject and content "revision i", the
// oldest revision's parent is wantRootParent (empty for a root commit), and
// the worktree plus index are clean.
func assertBisectFixtureChain(t *testing.T, repo *gitRepoFixture, hashes []string, n int, wantRootParent string) {
	t.Helper()
	if len(hashes) != n {
		t.Fatalf("bisectLinearFixture returned %d hashes, want %d", len(hashes), n)
	}
	listed := strings.Fields(repo.Git("log", "--reverse", "--format=%H", "-n", fmt.Sprintf("%d", n), "main"))
	if len(listed) != n {
		t.Fatalf("git log -n %d main listed %d commits: %v", n, len(listed), listed)
	}
	for i, hash := range hashes {
		if listed[i] != hash {
			t.Fatalf("hashes[%d] = %s but main's commit %d oldest-first is %s", i, hash, i, listed[i])
		}
		wantRevision := fmt.Sprintf("revision %d", i+1)
		if got := strings.TrimSpace(repo.Git("log", "-1", "--format=%s", hash)); got != wantRevision {
			t.Fatalf("hashes[%d] subject = %q, want %q", i, got, wantRevision)
		}
		if got := repo.Git("show", hash+":f.txt"); got != wantRevision+"\n" {
			t.Fatalf("hashes[%d] f.txt = %q, want %q", i, got, wantRevision+"\n")
		}
		wantParent := wantRootParent
		if i > 0 {
			wantParent = hashes[i-1]
		}
		if got := strings.TrimSpace(repo.Git("log", "-1", "--format=%P", hash)); got != wantParent {
			t.Fatalf("hashes[%d] parent = %q, want %q", i, got, wantParent)
		}
	}
	if got := strings.TrimSpace(repo.Git("status", "--porcelain")); got != "" {
		t.Fatalf("git status --porcelain = %q, want a clean worktree and index", got)
	}
	if got := repo.Git("show", "main:f.txt"); got != fmt.Sprintf("revision %d\n", n) {
		t.Fatalf("main:f.txt = %q, want the newest revision checked out", got)
	}
	worktree, err := os.ReadFile(filepath.Join(repo.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("read worktree f.txt: %v", err)
	}
	if string(worktree) != fmt.Sprintf("revision %d\n", n) {
		t.Fatalf("worktree f.txt = %q, want %q", worktree, fmt.Sprintf("revision %d\n", n))
	}
}
