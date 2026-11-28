package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// searchFixGit runs one git command in dir with the user's configuration
// files out of the way, failing the test on error.
func searchFixGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// searchFixRepo makes an empty repository on branch main.
func searchFixRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	searchFixGit(t, dir, "init", "-q", "-b", "main")
	return dir
}

// searchFixCommitFile writes relPath with content in dir and commits it with
// subject, returning the commit hash.
func searchFixCommitFile(t *testing.T, dir, relPath, content, subject string) string {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "add", "--", relPath)
	searchFixGit(t, dir, "commit", "-q", "-m", subject)
	return searchFixGit(t, dir, "rev-parse", "HEAD")
}

// searchFixOrphan moves HEAD onto an unborn orphan branch with nothing
// committed yet.
func searchFixOrphan(t *testing.T, dir string) {
	t.Helper()
	searchFixGit(t, dir, "checkout", "-q", "--orphan", "fresh-start")
	searchFixGit(t, dir, "rm", "-q", "-rf", "--ignore-unmatch", ".")
}

// An unborn HEAD — right after checkout --orphan, before the first commit of
// the new branch — must not fail the search: the unscoped walk still lists
// the matches of the repository's branches, and a walk scoped to HEAD alone
// answers no matches instead of failing. Message, file and hash searches
// behave alike.
func TestSearchFixUnbornHead(t *testing.T) {
	dir := searchFixRepo(t)
	needle := searchFixCommitFile(t, dir, "src/myneedle.txt", "one\n", "needle on main")
	searchFixOrphan(t, dir)

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		checks := []struct {
			what string
			opts SearchOptions
		}{
			{"message", SearchOptions{Field: SearchMessage, Query: "needle"}},
			{"file", SearchOptions{Field: SearchPath, Query: "needle"}},
			{"hash", SearchOptions{Field: SearchHash, Query: needle[:12]}},
		}
		for _, tc := range checks {
			got, err := r.Search(tc.opts)
			if err != nil {
				t.Fatalf("unscoped %s search on an unborn HEAD: %v", tc.what, err)
			}
			if len(got) != 1 || got[0].Subject != "needle on main" {
				t.Fatalf("unscoped %s matches = %q, want exactly [needle on main]", tc.what, subjectList(got))
			}

			scoped := tc.opts
			scoped.Revs = []string{"HEAD"}
			got, err = r.Search(scoped)
			if err != nil {
				t.Fatalf("HEAD-scoped %s search on an unborn HEAD: %v", tc.what, err)
			}
			if len(got) != 0 {
				t.Fatalf("HEAD-scoped %s matches = %q, want none — an unborn HEAD reaches no commits", tc.what, subjectList(got))
			}
		}
	})
}

// A repository without a single commit answers every search with no matches
// and no failure.
func TestSearchFixEmptyRepo(t *testing.T) {
	dir := searchFixRepo(t)

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		for _, tc := range []struct {
			what string
			opts SearchOptions
		}{
			{"message", SearchOptions{Field: SearchMessage, Query: "needle"}},
			{"file", SearchOptions{Field: SearchPath, Query: "needle"}},
			{"hash", SearchOptions{Field: SearchHash, Query: "0123abcd"}},
			{"message HEAD-scoped", SearchOptions{Field: SearchMessage, Query: "needle", Revs: []string{"HEAD"}}},
		} {
			got, err := r.Search(tc.opts)
			if err != nil {
				t.Fatalf("%s search on an empty repository: %v", tc.what, err)
			}
			if len(got) != 0 {
				t.Fatalf("%s matches on an empty repository = %q, want none", tc.what, subjectList(got))
			}
		}
	})
}

// A file search filtered with In path keeps only the commits that changed a
// file both under the filter path and named for the query: the filter
// narrows the search instead of widening it. The unfiltered file search is
// unchanged.
func TestSearchFixInPathIntersection(t *testing.T) {
	dir := searchFixRepo(t)
	// Under src but not named for the query: must never match.
	searchFixCommitFile(t, dir, "src/other.txt", "plain\n", "touch src other")
	// Named for the query but outside src: the filter keeps it out.
	searchFixCommitFile(t, dir, "rootneedle.txt", "x\n", "touch root needle")
	// The one genuine match: under src and named for the query, at depth 1
	// and deeper.
	searchFixCommitFile(t, dir, "src/myneedle.txt", "y\n", "touch src needle")
	searchFixCommitFile(t, dir, "src/deep/deepneedle.txt", "z\n", "touch deep needle")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.Search(SearchOptions{
			Field: SearchPath,
			Query: "needle",
			Paths: []string{"src"},
		})
		if err != nil {
			t.Fatalf("filtered file search: %v", err)
		}
		if len(got) != 2 || subjectList(got) != "touch deep needle,touch src needle" {
			t.Fatalf("file search filtered to src = %q, want exactly [touch deep needle,touch src needle]", subjectList(got))
		}

		// Without the filter the search is what it was: both files named for
		// the query, wherever they live.
		got, err = r.Search(SearchOptions{Field: SearchPath, Query: "needle"})
		if err != nil {
			t.Fatalf("unfiltered file search: %v", err)
		}
		if len(got) != 3 || subjectList(got) != "touch deep needle,touch src needle,touch root needle" {
			t.Fatalf("unfiltered file search = %q, want the three needle-named commits", subjectList(got))
		}
	})
}

// When the In path filter names a file, only commits that changed that file
// match, and only when the file's own name holds the query.
func TestSearchFixInPathFileFilter(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "src/myneedle.txt", "y\n", "touch target file")
	searchFixCommitFile(t, dir, "src/other.txt", "x\n", "touch other file")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		// The filter file's name holds the query: the commit changing it is
		// the one match.
		got, err := r.Search(SearchOptions{
			Field: SearchPath,
			Query: "needle",
			Paths: []string{"src/myneedle.txt"},
		})
		if err != nil {
			t.Fatalf("file-filtered search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "touch target file" {
			t.Fatalf("search filtered to src/myneedle.txt = %q, want exactly [touch target file]", subjectList(got))
		}

		// The filter file's name lacks the query: nothing matches.
		got, err = r.Search(SearchOptions{
			Field: SearchPath,
			Query: "needle",
			Paths: []string{"src/other.txt"},
		})
		if err != nil {
			t.Fatalf("non-matching file-filtered search: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("search filtered to src/other.txt = %q, want none", subjectList(got))
		}
	})
}

// Spaces, asterisks and brackets in the In path filter are literal
// characters of the path, not glob syntax.
func TestSearchFixInPathSpecialChars(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "star*dir/starneedle.txt", "y\n", "star needle")
	searchFixCommitFile(t, dir, "star*dir/plain.txt", "x\n", "star plain")
	searchFixCommitFile(t, dir, "we ir[d] dir/wneedle.txt", "z\n", "weird needle")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.Search(SearchOptions{
			Field: SearchPath,
			Query: "needle",
			Paths: []string{"star*dir"},
		})
		if err != nil {
			t.Fatalf("star filter search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "star needle" {
			t.Fatalf("search filtered to star*dir = %q, want exactly [star needle]", subjectList(got))
		}

		got, err = r.Search(SearchOptions{
			Field: SearchPath,
			Query: "needle",
			Paths: []string{"we ir[d] dir"},
		})
		if err != nil {
			t.Fatalf("space-and-bracket filter search: %v", err)
		}
		if len(got) != 1 || got[0].Subject != "weird needle" {
			t.Fatalf("search filtered to 'we ir[d] dir' = %q, want exactly [weird needle]", subjectList(got))
		}
	})
}

// A successful search reads the history with a single git invocation: the
// query and the In path filter reach git in one command, on this machine and
// through SSH alike.
func TestSearchFixSingleGitCommand(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "src/myneedle.txt", "y\n", "needle in src")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		log := NewCommandLog()
		logged := r.WithCommandLog(log)
		got, err := logged.Search(SearchOptions{Field: SearchMessage, Query: "needle"})
		if err != nil || len(got) != 1 {
			t.Fatalf("message search: %q %v", subjectList(got), err)
		}
		records, dropped := log.Snapshot()
		if len(records) != 1 || dropped != 0 {
			t.Fatalf("message search ran %d git commands (dropped %d), want exactly 1", len(records), dropped)
		}

		log = NewCommandLog()
		logged = r.WithCommandLog(log)
		got, err = logged.Search(SearchOptions{Field: SearchPath, Query: "needle", Paths: []string{"src"}})
		if err != nil || len(got) != 1 {
			t.Fatalf("filtered file search: %q %v", subjectList(got), err)
		}
		records, dropped = log.Snapshot()
		if len(records) != 1 || dropped != 0 {
			t.Fatalf("filtered file search ran %d git commands (dropped %d), want exactly 1", len(records), dropped)
		}
	})
}

// Over a real loopback SSH connection the unborn-HEAD retry walks the other
// branches exactly as on this machine.
func TestSearchFixSSHUnbornHead(t *testing.T) {
	srv := startSSHD(t)
	dir := searchFixRepo(t)
	needle := searchFixCommitFile(t, dir, "src/myneedle.txt", "one\n", "needle on main")
	searchFixOrphan(t, dir)

	r := New(srv.executor(t, dir))
	got, err := r.Search(SearchOptions{Field: SearchMessage, Query: "needle"})
	if err != nil {
		t.Fatalf("SSH search on an unborn HEAD: %v", err)
	}
	if len(got) != 1 || got[0].Subject != "needle on main" {
		t.Fatalf("SSH unscoped matches = %q, want exactly [needle on main]", subjectList(got))
	}
	got, err = r.Search(SearchOptions{Field: SearchMessage, Query: "needle", Revs: []string{"HEAD"}})
	if err != nil {
		t.Fatalf("SSH HEAD-scoped search on an unborn HEAD: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("SSH HEAD-scoped matches = %q, want none", subjectList(got))
	}
	got, err = r.Search(SearchOptions{Field: SearchHash, Query: needle[:12]})
	if err != nil {
		t.Fatalf("SSH hash search on an unborn HEAD: %v", err)
	}
	if len(got) != 1 || got[0].Hash != needle {
		t.Fatalf("SSH hash matches = %q, want exactly [needle on main]", subjectList(got))
	}
}

// Over a real loopback SSH connection the In path filter narrows the file
// search to the intersection, the quoting of the server shell included.
func TestSearchFixSSHInPathIntersection(t *testing.T) {
	srv := startSSHD(t)
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "src/other.txt", "plain\n", "touch src other")
	searchFixCommitFile(t, dir, "rootneedle.txt", "x\n", "touch root needle")
	searchFixCommitFile(t, dir, "src/myneedle.txt", "y\n", "touch src needle")

	r := New(srv.executor(t, dir))
	got, err := r.Search(SearchOptions{
		Field: SearchPath,
		Query: "needle",
		Paths: []string{"src"},
	})
	if err != nil {
		t.Fatalf("SSH filtered file search: %v", err)
	}
	if len(got) != 1 || got[0].Subject != "touch src needle" {
		t.Fatalf("SSH file search filtered to src = %q, want exactly [touch src needle]", subjectList(got))
	}
}
