package git_test

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxSearchFold checks that a case-insensitive search folds
// non-ASCII letters over SSH on the configured Linux targets (including
// older Git 2.25 and BusyBox Alpine) exactly as on this machine: message,
// author and content (-G and -S --pickaxe-regex) searches match across case
// without false-matching byte-sharing distractors, whatever locales the
// server has.
func TestConfiguredLinuxSearchFold(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	workDir := srv.InitRepo(t, "search-fold")
	repo := srv.Repo(t, workDir)

	if version, err := repo.Version(); err != nil {
		t.Fatalf("Version: %v", err)
	} else {
		t.Logf("remote git: %s", version)
	}

	srv.WriteFile(t, workDir, "note.txt", []byte("ÜBER alles\nGRÜNE wiese\n"))
	srv.RunGit(t, workDir, "add", "note.txt")
	srv.RunGit(t, workDir,
		"-c", "user.name=Renée", "-c", "user.email=renee@example.invalid",
		"commit", "-q", "-m", "CAFÉ fix")

	srv.WriteFile(t, workDir, "distractor.txt", []byte("ĜBER alles\n"))
	srv.RunGit(t, workDir, "add", "distractor.txt")
	srv.RunGit(t, workDir,
		"-c", "user.name=Renèe", "-c", "user.email=renee-grave@example.invalid",
		"commit", "-q", "-m", "CAFÈ fix")

	subjects := func(cs []git.Commit) string {
		var s []string
		for _, c := range cs {
			s = append(s, c.Subject)
		}
		return strings.Join(s, ",")
	}

	for _, tc := range []struct {
		name string
		opts git.SearchOptions
		want string
	}{
		{"message", git.SearchOptions{Field: git.SearchMessage, Query: "café"}, "CAFÉ fix"},
		{"author", git.SearchOptions{Field: git.SearchAuthor, Query: "RENÉE"}, "CAFÉ fix"},
		{"content -G start", git.SearchOptions{Field: git.SearchContent, Query: "über"}, "CAFÉ fix"},
		{"content -G middle", git.SearchOptions{Field: git.SearchContent, Query: "grüne"}, "CAFÉ fix"},
		{"content -S start", git.SearchOptions{Field: git.SearchContent, Query: "über", Occurrences: true}, "CAFÉ fix"},
		{"content -S middle", git.SearchOptions{Field: git.SearchContent, Query: "grüne", Occurrences: true}, "CAFÉ fix"},
		{"match-case message", git.SearchOptions{Field: git.SearchMessage, Query: "café", MatchCase: true}, ""},
		{"match-case content", git.SearchOptions{Field: git.SearchContent, Query: "grüne", MatchCase: true}, ""},
	} {
		got, err := repo.Search(tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if gotStr := subjects(got); gotStr != tc.want {
			t.Fatalf("%s = %q, want %q", tc.name, gotStr, tc.want)
		}
	}
}
