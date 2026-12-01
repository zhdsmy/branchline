package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
// "café" finds the commit "CAFÉ fix" and "RENÉE" its author "Renée", without
// false matches against letters sharing a leading UTF-8 byte ("CAFÈ",
// "Renèe"), while MatchCase on finds nothing.
func TestSearchFoldMessageAndAuthor(t *testing.T) {
	dir := searchFixRepo(t)
	searchFoldCommitAuthor(t, dir, "note.txt", "x\n", "CAFÉ fix", "Renée", "renee@example.com")
	searchFoldCommitAuthor(t, dir, "other.txt", "y\n", "CAFÈ fix", "Renèe", "renee-grave@example.com")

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

		got, err = r.Search(SearchOptions{Field: SearchAuthor, Query: "RENÉE", MatchCase: true})
		if err != nil {
			t.Fatalf("case-sensitive author search: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("case-sensitive author search for RENÉE = %q, want none", subjectList(got))
		}
	})
}

// A case-insensitive content search folds non-ASCII letters too, both as a
// line match (-G) and as a count of occurrences (-S --pickaxe-regex): "über"
// finds "ÜBER alles" without falsely matching "ĜBER alles" (whose leading
// rune shares the 0x9c trailing byte with Ü), "grüne" finds "GRÜNE wiese"
// with the multi-byte letter in the middle of the word, and neither matches
// with MatchCase on.
func TestSearchFoldContent(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "song.txt", "ÜBER alles\n", "add the anthem line")
	searchFixCommitFile(t, dir, "meadow.txt", "GRÜNE wiese\n", "add the meadow line")
	searchFixCommitFile(t, dir, "distractor.txt", "ĜBER alles\n", "add the distractor line")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		for _, tc := range []struct {
			query string
			want  string
		}{
			{"über", "add the anthem line"},
			{"grüne", "add the meadow line"},
		} {
			got, err := r.Search(SearchOptions{Field: SearchContent, Query: tc.query})
			if err != nil {
				t.Fatalf("content search for %q: %v", tc.query, err)
			}
			if len(got) != 1 || got[0].Subject != tc.want {
				t.Fatalf("content search for %q = %q, want exactly [%s]", tc.query, subjectList(got), tc.want)
			}

			got, err = r.Search(SearchOptions{Field: SearchContent, Query: tc.query, Occurrences: true})
			if err != nil {
				t.Fatalf("occurrences search for %q: %v", tc.query, err)
			}
			if len(got) != 1 || got[0].Subject != tc.want {
				t.Fatalf("occurrences search for %q = %q, want exactly [%s]", tc.query, subjectList(got), tc.want)
			}

			got, err = r.Search(SearchOptions{Field: SearchContent, Query: tc.query, MatchCase: true})
			if err != nil {
				t.Fatalf("case-sensitive content search for %q: %v", tc.query, err)
			}
			if len(got) != 0 {
				t.Fatalf("case-sensitive content search for %q = %q, want none", tc.query, subjectList(got))
			}

			got, err = r.Search(SearchOptions{Field: SearchContent, Query: tc.query, Occurrences: true, MatchCase: true})
			if err != nil {
				t.Fatalf("case-sensitive occurrences search for %q: %v", tc.query, err)
			}
			if len(got) != 0 {
				t.Fatalf("case-sensitive occurrences search for %q = %q, want none", tc.query, subjectList(got))
			}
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

// Pure-ASCII queries, match-case searches, regex searches, path searches and
// queries holding only uncased characters pass the exact original git log
// arguments without folding or adding --extended-regexp / --pickaxe-regex.
func TestSearchFoldUnchangedArgs(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "readme.txt", "needle\n", "needle commit")

	baseHead := []string{"log", "--topo-order", "--decorate=short", "--format=" + logFormat}
	baseTail := []string{"-n", "500", "--branches", "--remotes", "--tags", "HEAD", "--"}
	join := func(mid ...string) []string {
		out := make([]string, 0, len(baseHead)+len(mid)+len(baseTail))
		out = append(out, baseHead...)
		out = append(out, mid...)
		return append(out, baseTail...)
	}

	r := New(&LocalExecutor{Dir: dir})
	cases := []struct {
		name string
		opts SearchOptions
		want []string
	}{
		{
			name: "ascii message",
			opts: SearchOptions{Field: SearchMessage, Query: "needle"},
			want: join("--grep=needle", "--fixed-strings", "--regexp-ignore-case"),
		},
		{
			name: "ascii author",
			opts: SearchOptions{Field: SearchAuthor, Query: "Ada"},
			want: join("--author=Ada", "--fixed-strings", "--regexp-ignore-case"),
		},
		{
			name: "ascii content -G",
			opts: SearchOptions{Field: SearchContent, Query: "a.b"},
			want: join(`-Ga\.b`, "--regexp-ignore-case"),
		},
		{
			name: "ascii content -S",
			opts: SearchOptions{Field: SearchContent, Query: "needle", Occurrences: true},
			want: join("-Sneedle", "--regexp-ignore-case"),
		},
		{
			name: "match-case non-ASCII message",
			opts: SearchOptions{Field: SearchMessage, Query: "café", MatchCase: true},
			want: join("--grep=café", "--fixed-strings"),
		},
		{
			name: "match-case non-ASCII occurrences",
			opts: SearchOptions{Field: SearchContent, Query: "über", Occurrences: true, MatchCase: true},
			want: join("-Süber"),
		},
		{
			name: "regex non-ASCII message",
			opts: SearchOptions{Field: SearchMessage, Query: "café.*", Regex: true},
			want: join("--grep=café.*", "--extended-regexp", "--regexp-ignore-case"),
		},
		{
			name: "uncased CJK message",
			opts: SearchOptions{Field: SearchMessage, Query: "日本"},
			want: join("--grep=日本", "--fixed-strings", "--regexp-ignore-case"),
		},
		{
			name: "path search with non-ASCII",
			opts: SearchOptions{Field: SearchPath, Query: "café"},
			want: append(join(), ":(glob,icase)**/*café*"),
		},
	}
	for _, tc := range cases {
		log := NewCommandLog()
		logged := r.WithCommandLog(log)
		if _, err := logged.Search(tc.opts); err != nil {
			t.Fatalf("%s: Search: %v", tc.name, err)
		}
		records, _ := log.Snapshot()
		if len(records) != 1 {
			t.Fatalf("%s: ran %d commands, want 1", tc.name, len(records))
		}
		if !slices.Equal(records[0].Args, tc.want) {
			t.Errorf("%s:\n got  %q\n want %q", tc.name, records[0].Args, tc.want)
		}
	}
}

// Non-ASCII case-folding search handles repository boundaries cleanly: an
// empty repository, an unborn HEAD, a detached HEAD, a filter path holding
// spaces and non-ASCII characters, an active merge conflict, and regex mode
// (which leaves the user's pattern unrewritten and surfaces invalid regexes).
func TestSearchFoldBoundaries(t *testing.T) {
	t.Run("empty repo", func(t *testing.T) {
		dir := searchFixRepo(t)
		r := New(&LocalExecutor{Dir: dir})
		got, err := r.Search(SearchOptions{Field: SearchMessage, Query: "café"})
		if err != nil || len(got) != 0 {
			t.Fatalf("empty repo search = (%q, %v), want ([], nil)", subjectList(got), err)
		}
	})

	t.Run("unborn detached path filter conflict and regex", func(t *testing.T) {
		dir := searchFixRepo(t)
		baseHash := searchFoldCommitAuthor(t, dir, "café dir/über note.txt", "ÜBER base\n", "CAFÉ fix", "Renée", "renee@example.com")
		searchFixCommitFile(t, dir, "other.txt", "plain\n", "CAFÉ other")

		r := New(&LocalExecutor{Dir: dir})

		// Filter path containing both spaces and non-ASCII characters.
		got, err := r.Search(SearchOptions{
			Field: SearchMessage,
			Query: "café",
			Paths: []string{"café dir/über note.txt"},
		})
		if err != nil {
			t.Fatalf("path-filtered search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
			t.Fatalf("path-filtered search = %q, want exactly [CAFÉ fix]", subjectList(got))
		}

		// Regex mode leaves non-ASCII pattern untouched and errors on invalid regex.
		got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "^café", Regex: true})
		if err != nil {
			t.Fatalf("regex non-ASCII search: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("regex search for lowercase ^café = %q, want none (regex mode folds ASCII only)", subjectList(got))
		}
		if _, err := r.Search(SearchOptions{Field: SearchMessage, Query: "café([", Regex: true}); err == nil {
			t.Fatal("invalid regex search succeeded, want error")
		}

		// Detached HEAD scoped to HEAD reaches baseHash only.
		searchFixGit(t, dir, "checkout", "-q", "--detach", baseHash)
		got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "café", Revs: []string{"HEAD"}})
		if err != nil {
			t.Fatalf("detached HEAD search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
			t.Fatalf("detached HEAD search = %q, want exactly [CAFÉ fix]", subjectList(got))
		}

		// Unborn HEAD: unscoped walks branches, HEAD-scoped returns empty without error.
		searchFixOrphan(t, dir)
		got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "café"})
		if err != nil {
			t.Fatalf("unborn HEAD unscoped search: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("unborn HEAD unscoped search = %q, want 2 commits", subjectList(got))
		}
		got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "café", Revs: []string{"HEAD"}})
		if err != nil || len(got) != 0 {
			t.Fatalf("unborn HEAD HEAD-scoped search = (%q, %v), want ([], nil)", subjectList(got), err)
		}

		// Merge conflict in progress: read-only folded search still succeeds.
		searchFixGit(t, dir, "checkout", "-q", "main")
		searchFixCommitFile(t, dir, "conflict.txt", "base\n", "conflict base")
		conflictBase := searchFixGit(t, dir, "rev-parse", "HEAD")
		searchFixGit(t, dir, "checkout", "-q", "-b", "side", conflictBase)
		searchFixCommitFile(t, dir, "conflict.txt", "side line\n", "side edit")
		searchFixGit(t, dir, "checkout", "-q", "main")
		searchFixCommitFile(t, dir, "conflict.txt", "main line\n", "main edit")
		cmd := exec.Command("git", "-C", dir, "merge", "side")
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
			"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, mergeErr := cmd.CombinedOutput(); mergeErr == nil {
			t.Fatalf("expected merge conflict, but merge succeeded:\n%s", out)
		}
		got, err = r.Search(SearchOptions{Field: SearchContent, Query: "über"})
		if err != nil {
			t.Fatalf("search during merge conflict: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "CAFÉ fix" {
			t.Fatalf("search during merge conflict = %q, want exactly [CAFÉ fix]", subjectList(got))
		}
	})
}

// Over a real loopback SSH connection, case-insensitive non-ASCII search
// folds message, author and content (-G and -S --pickaxe-regex) queries the
// same way as locally without false-matching byte-sharing distractors.
func TestSearchFoldLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	dir := searchFixRepo(t)
	searchFoldCommitAuthor(t, dir, "song.txt", "ÜBER alles\nGRÜNE wiese\n", "CAFÉ fix", "Renée", "renee@example.com")
	searchFoldCommitAuthor(t, dir, "distractor.txt", "ĜBER alles\n", "CAFÈ fix", "Renèe", "renee-grave@example.com")

	r := New(srv.executor(t, dir))

	for _, tc := range []struct {
		name string
		opts SearchOptions
		want string
	}{
		{"message", SearchOptions{Field: SearchMessage, Query: "café"}, "CAFÉ fix"},
		{"author", SearchOptions{Field: SearchAuthor, Query: "RENÉE"}, "CAFÉ fix"},
		{"content -G start", SearchOptions{Field: SearchContent, Query: "über"}, "CAFÉ fix"},
		{"content -G middle", SearchOptions{Field: SearchContent, Query: "grüne"}, "CAFÉ fix"},
		{"content -S start", SearchOptions{Field: SearchContent, Query: "über", Occurrences: true}, "CAFÉ fix"},
		{"content -S middle", SearchOptions{Field: SearchContent, Query: "grüne", Occurrences: true}, "CAFÉ fix"},
		{"match-case message", SearchOptions{Field: SearchMessage, Query: "café", MatchCase: true}, ""},
		{"match-case content", SearchOptions{Field: SearchContent, Query: "grüne", MatchCase: true}, ""},
	} {
		got, err := r.Search(tc.opts)
		if err != nil {
			t.Fatalf("SSH %s: %v", tc.name, err)
		}
		if gotStr := subjectList(got); gotStr != tc.want {
			t.Fatalf("SSH %s = %q, want %q", tc.name, gotStr, tc.want)
		}
	}
}
