package git_test

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxSearchFold checks that a case-insensitive search folds
// non-ASCII letters over SSH on the configured Linux targets (including
// older Git 2.25 and BusyBox Alpine) exactly as on this machine: "café"
// finds the commit "CAFÉ fix" and "RENÉE" its author "Renée", whatever
// locales the server has.
func TestConfiguredLinuxSearchFold(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	workDir := srv.InitRepo(t, "search-fold")
	repo := srv.Repo(t, workDir)

	srv.WriteFile(t, workDir, "note.txt", []byte("x\n"))
	srv.RunGit(t, workDir, "add", "note.txt")
	srv.RunGit(t, workDir,
		"-c", "user.name=Renée", "-c", "user.email=renee@example.invalid",
		"commit", "-q", "-m", "CAFÉ fix")

	subjects := func(cs []git.Commit) string {
		var s []string
		for _, c := range cs {
			s = append(s, c.Subject)
		}
		return strings.Join(s, ",")
	}

	got, err := repo.Search(git.SearchOptions{Field: git.SearchMessage, Query: "café"})
	if err != nil {
		t.Fatalf("message search: %v", err)
	}
	if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
		t.Fatalf("case-insensitive search for café = %q, want exactly [CAFÉ fix]", subjects(got))
	}

	got, err = repo.Search(git.SearchOptions{Field: git.SearchAuthor, Query: "RENÉE"})
	if err != nil {
		t.Fatalf("author search: %v", err)
	}
	if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
		t.Fatalf("case-insensitive author search for RENÉE = %q, want exactly [CAFÉ fix]", subjects(got))
	}
}
