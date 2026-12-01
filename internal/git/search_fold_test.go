package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// searchFoldCommitAuthor writes relPath with content in dir and commits it
// with subject as the given author, returning the commit hash. The author's
// name may hold non-ASCII letters, which the message and author searches of
// this file then look for case-insensitively.
func searchFoldCommitAuthor(t *testing.T, dir, relPath, content, subject, authorName, authorEmail string) string {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(),
		"GIT_AUTHOR_NAME="+authorName, "GIT_AUTHOR_EMAIL="+authorEmail,
		"GIT_COMMITTER_NAME="+authorName, "GIT_COMMITTER_EMAIL="+authorEmail,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("add", "--", relPath)
	run("commit", "-q", "-m", subject)
	return run("rev-parse", "HEAD")
}

// foldedPattern spells out the case forms of every cased letter: all-ASCII
// forms as a bracket expression, forms reaching outside ASCII as an
// alternation, and everything else quoted as a literal.
func TestSearchFoldPattern(t *testing.T) {
	for query, want := range map[string]string{
		"":          "",
		"café":      "[Cc][Aa][Ff](É|é)",
		"é.*(x)":    `(É|é)\.\*\([Xx]\)`,
		"k":         "(K|k|\u212a)",
		"K":         "(K|k|\u212a)",
		"日本":        "日本",
		"é 42":      "(É|é) 42",
		"ß":         "(ß|ẞ)",
		"ÜBER":      "(Ü|ü)[Bb][Ee][Rr]",
		"fix":       "[Ff][Ii][Xx]",
		"a+b":       `[Aa]\+[Bb]`,
		"日本 café 9": "日本 [Cc][Aa][Ff](É|é) 9",
	} {
		if got := foldedPattern(query); got != want {
			t.Errorf("foldedPattern(%q) = %q, want %q", query, got, want)
		}
	}
}

// A case-insensitive message or author search folds non-ASCII letters:
// "café" finds the commit "CAFÉ fix" and "RENÉE" its author "Renée", while
// the same search with MatchCase on finds nothing.
func TestSearchFoldMessageAndAuthor(t *testing.T) {
	dir := searchFixRepo(t)
	searchFoldCommitAuthor(t, dir, "note.txt", "x\n", "CAFÉ fix", "Renée", "renee@example.com")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.Search(SearchOptions{Field: SearchMessage, Query: "café"})
		if err != nil {
			t.Fatalf("message search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
			t.Fatalf("case-insensitive search for café = %q, want exactly [CAFÉ fix]", subjectList(got))
		}

		got, err = r.Search(SearchOptions{Field: SearchAuthor, Query: "RENÉE"})
		if err != nil {
			t.Fatalf("author search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
			t.Fatalf("case-insensitive author search for RENÉE = %q, want exactly [CAFÉ fix]", subjectList(got))
		}

		got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "café", MatchCase: true})
		if err != nil {
			t.Fatalf("case-sensitive message search: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("case-sensitive search for café = %q, want none", subjectList(got))
		}
	})
}

// A case-insensitive content search folds non-ASCII letters too, both as a
// line match and as a count of occurrences: "über" finds the commit that
// added the line "ÜBER alles", and neither finds it with MatchCase on.
func TestSearchFoldContent(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "song.txt", "ÜBER alles\n", "add the anthem line")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.Search(SearchOptions{Field: SearchContent, Query: "über"})
		if err != nil {
			t.Fatalf("content search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "add the anthem line" {
			t.Fatalf("content search for über = %q, want exactly [add the anthem line]", subjectList(got))
		}

		got, err = r.Search(SearchOptions{Field: SearchContent, Query: "über", Occurrences: true})
		if err != nil {
			t.Fatalf("occurrences search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "add the anthem line" {
			t.Fatalf("occurrences search for über = %q, want exactly [add the anthem line]", subjectList(got))
		}

		got, err = r.Search(SearchOptions{Field: SearchContent, Query: "über", MatchCase: true})
		if err != nil {
			t.Fatalf("case-sensitive content search: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("case-sensitive content search for über = %q, want none", subjectList(got))
		}

		got, err = r.Search(SearchOptions{Field: SearchContent, Query: "über", Occurrences: true, MatchCase: true})
		if err != nil {
			t.Fatalf("case-sensitive occurrences search: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("case-sensitive occurrences search for über = %q, want none", subjectList(got))
		}
	})
}

// The folding quotes regular expression metacharacters of the query, so
// "café (v2)" is literal text: it finds "CAFÉ (V2)" and not "CAFÉ V2",
// while "café" alone still finds both.
func TestSearchFoldMetacharLiteral(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "v2note.txt", "x\n", "CAFÉ (V2)")
	searchFixCommitFile(t, dir, "v2plain.txt", "y\n", "CAFÉ V2")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.Search(SearchOptions{Field: SearchMessage, Query: "café (v2)"})
		if err != nil {
			t.Fatalf("message search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "CAFÉ (V2)" {
			t.Fatalf("search for café (v2) = %q, want exactly [CAFÉ (V2)]", subjectList(got))
		}

		got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "café"})
		if err != nil {
			t.Fatalf("message search: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("search for café = %q, want both CAFÉ commits", subjectList(got))
		}
	})
}

// A query whose non-ASCII characters have no case forms keeps its literal
// fixed-string meaning and still matches: "日本" finds the commit whose
// subject starts with it.
func TestSearchFoldCJKUnchanged(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "readme.txt", "x\n", "日本語の修正")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.Search(SearchOptions{Field: SearchMessage, Query: "日本"})
		if err != nil {
			t.Fatalf("message search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "日本語の修正" {
			t.Fatalf("search for 日本 = %q, want exactly [日本語の修正]", subjectList(got))
		}
	})
}
