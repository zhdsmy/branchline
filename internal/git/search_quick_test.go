package git

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// pathspecsOf returns the arguments after the last "--" of a git command.
func pathspecsOf(args []string) []string {
	i := slices.Index(args, "--")
	for j := i + 1; i >= 0 && j < len(args); j++ {
		if args[j] == "--" {
			i = j
		}
	}
	if i < 0 {
		return nil
	}
	return args[i+1:]
}

// subcommandOf returns the first argument of a git command that is not a
// global option: the -c pairs and the like go before it.
func subcommandOf(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "-c" || args[i] == "-C":
			i++
		case strings.HasPrefix(args[i], "-"):
		default:
			return args[i]
		}
	}
	return ""
}

// quickSearchLogged runs QuickPathSearch with a command log and returns the
// commits with the commands it ran.
func quickSearchLogged(t *testing.T, r *Repo, o SearchOptions) ([]Commit, []CommandRecord) {
	t.Helper()
	log := NewCommandLog()
	got, err := r.WithCommandLog(log).QuickPathSearch(o)
	if err != nil {
		t.Fatalf("QuickPathSearch(%+v): %v", o, err)
	}
	records, dropped := log.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records", dropped)
	}
	return got, records
}

// searchPathspecs runs Search with a command log and returns the pathspecs
// of its one git log.
func searchPathspecs(t *testing.T, r *Repo, o SearchOptions) ([]Commit, []string) {
	t.Helper()
	log := NewCommandLog()
	got, err := r.WithCommandLog(log).Search(o)
	if err != nil {
		t.Fatalf("Search(%+v): %v", o, err)
	}
	records, _ := log.Snapshot()
	if len(records) != 1 {
		t.Fatalf("Search ran %d git commands, want 1", len(records))
	}
	return got, pathspecsOf(records[0].Args)
}

// The quick file search lists the index files the search's own pathspecs
// match and walks the history of exactly those paths: it finds the commits
// that touched a matching file under its current name, in the order the
// full search lists them, and leaves the rest — a deleted file, a file's
// name before a rename — to the full search.
func TestQuickPathSearchCurrentFiles(t *testing.T) {
	dir := searchFixRepo(t)
	addA := searchFixCommitFile(t, dir, "src/needle_a.txt", "a\n", "add needle a")
	searchFixCommitFile(t, dir, "old_needle.txt", "old\n", "add old needle")
	searchFixGit(t, dir, "rm", "-q", "old_needle.txt")
	searchFixGit(t, dir, "commit", "-q", "-m", "delete old needle")
	addB := searchFixCommitFile(t, dir, "lib/Needle_b.go", "package b\n", "add needle b")
	searchFixCommitFile(t, dir, "pre_needle.md", "pre\n", "add pre needle")
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "mv", "pre_needle.md", "docs/renamed_needle.md")
	searchFixGit(t, dir, "commit", "-q", "-m", "rename pre needle")
	rename := searchFixGit(t, dir, "rev-parse", "HEAD")
	searchFixCommitFile(t, dir, "other.txt", "x\n", "unrelated")

	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		o := SearchOptions{Field: SearchPath, Query: "needle"}
		got, records := quickSearchLogged(t, r, o)
		if subjectList(got) != "rename pre needle,add needle b,add needle a" {
			t.Fatalf("quick results = %q, want the three commits of current files", subjectList(got))
		}
		if got[0].Hash != rename || got[1].Hash != addB || got[2].Hash != addA {
			t.Fatalf("quick result hashes = %s %s %s", got[0].Hash, got[1].Hash, got[2].Hash)
		}

		full, specs := searchPathspecs(t, r, o)
		if subjectList(full) != "rename pre needle,add pre needle,add needle b,delete old needle,add old needle,add needle a" {
			t.Fatalf("full results = %q", subjectList(full))
		}
		if len(records) != 2 {
			t.Fatalf("quick search ran %d git commands, want ls-files and log", len(records))
		}
		if sub := subcommandOf(records[0].Args); sub != "ls-files" {
			t.Fatalf("first command = %q (%q), want ls-files", sub, records[0].Args)
		}
		if got := pathspecsOf(records[0].Args); !slices.Equal(got, specs) {
			t.Fatalf("ls-files pathspecs = %q, want Search's own %q", got, specs)
		}
		if sub := subcommandOf(records[1].Args); sub != "log" {
			t.Fatalf("second command = %q (%q), want log", sub, records[1].Args)
		}
		want := []string{"docs/renamed_needle.md", "lib/Needle_b.go", "src/needle_a.txt"}
		if got := pathspecsOf(records[1].Args); !slices.Equal(got, want) {
			t.Fatalf("log pathspecs = %q, want %q", got, want)
		}
		if !slices.Contains(records[1].Args, "-n") || !slices.Contains(records[1].Args, "500") {
			t.Fatalf("log args %q lack the default limit", records[1].Args)
		}
	})
}

// The quick search narrows by the In path filter and keeps the case rule of
// the full search: its ls-files takes the very pathspecs Search gives git
// log in both cases.
func TestQuickPathSearchFilterAndCase(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "src/needle.txt", "a\n", "src needle")
	searchFixCommitFile(t, dir, "src/NEEDLE_up.txt", "a\n", "src upper needle")
	searchFixCommitFile(t, dir, "lib/needle.txt", "a\n", "lib needle")
	r := New(&LocalExecutor{Dir: dir})

	for _, tc := range []struct {
		name string
		o    SearchOptions
		want string
	}{
		{"filter", SearchOptions{Field: SearchPath, Query: "needle", Paths: []string{"src"}}, "src upper needle,src needle"},
		{"match case", SearchOptions{Field: SearchPath, Query: "needle", MatchCase: true}, "lib needle,src needle"},
		{"filter and case", SearchOptions{Field: SearchPath, Query: "NEEDLE", MatchCase: true, Paths: []string{"src/"}}, "src upper needle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, records := quickSearchLogged(t, r, tc.o)
			if subjectList(got) != tc.want {
				t.Fatalf("quick results = %q, want %q", subjectList(got), tc.want)
			}
			full, specs := searchPathspecs(t, r, tc.o)
			if subjectList(full) != tc.want {
				t.Fatalf("full results = %q, want %q", subjectList(full), tc.want)
			}
			if got := pathspecsOf(records[0].Args); !slices.Equal(got, specs) {
				t.Fatalf("ls-files pathspecs = %q, want Search's own %q", got, specs)
			}
		})
	}
}

// The quick search gives no answer when it cannot be quick or exact: no
// current file matches, more files match than one walk should name, the
// search is no file search or asks for a later page. Only the full search
// answers those, so the quick one stops after ls-files or runs nothing.
func TestQuickPathSearchNoAnswer(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "gone_needle.txt", "a\n", "add gone needle")
	searchFixGit(t, dir, "rm", "-q", "gone_needle.txt")
	searchFixGit(t, dir, "commit", "-q", "-m", "delete gone needle")
	// pin000–pin063 are exactly the cap of files for "pin0"; pinextra
	// makes "pin" one file too many.
	for i := range quickPathSearchMax {
		searchFixCommitFile(t, dir, fmt.Sprintf("many/pin%03d.txt", i), "p\n", fmt.Sprintf("pin %d", i))
	}
	searchFixCommitFile(t, dir, "many/pinextra.txt", "p\n", "pin extra")
	r := New(&LocalExecutor{Dir: dir})

	got, records := quickSearchLogged(t, r, SearchOptions{Field: SearchPath, Query: "gone_needle"})
	if got != nil || len(records) != 1 || subcommandOf(records[0].Args) != "ls-files" {
		t.Fatalf("deleted-only query: %q after %d commands, want nil after ls-files alone", subjectList(got), len(records))
	}

	got, records = quickSearchLogged(t, r, SearchOptions{Field: SearchPath, Query: "pin"})
	if got != nil || len(records) != 1 {
		t.Fatalf("%d matching files: %q after %d commands, want nil after ls-files alone", quickPathSearchMax+1, subjectList(got), len(records))
	}

	got, records = quickSearchLogged(t, r, SearchOptions{Field: SearchPath, Query: "pin0"})
	if len(got) != quickPathSearchMax || len(records) != 2 {
		t.Fatalf("%d matching files: %d results after %d commands, want %d after ls-files and log", quickPathSearchMax, len(got), len(records), quickPathSearchMax)
	}

	for _, o := range []SearchOptions{
		{Field: SearchMessage, Query: "pin"},
		{Field: SearchPath, Query: "pin0", Skip: 500},
		{Field: SearchPath, Query: "  "},
	} {
		got, records = quickSearchLogged(t, r, o)
		if got != nil || len(records) != 0 {
			t.Fatalf("%+v: %q after %d commands, want nil without running git", o, subjectList(got), len(records))
		}
	}
}

// An unmerged file shows in the index once per conflict stage; the quick
// search names it once.
func TestQuickPathSearchUnmergedFileOnce(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "clash_needle.txt", "base\n", "base")
	searchFixGit(t, dir, "checkout", "-q", "-b", "side")
	searchFixCommitFile(t, dir, "clash_needle.txt", "side\n", "side change")
	searchFixGit(t, dir, "checkout", "-q", "main")
	searchFixCommitFile(t, dir, "clash_needle.txt", "main\n", "main change")
	merge := exec.Command("git", "-C", dir, "merge", "-q", "side")
	merge.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := merge.CombinedOutput(); err == nil {
		t.Fatalf("merge of side succeeded, want a conflict: %s", out)
	}
	if n := strings.Count(searchFixGit(t, dir, "ls-files"), "clash_needle.txt"); n < 2 {
		t.Fatalf("ls-files lists the conflicted file %d times, want once per stage", n)
	}
	r := New(&LocalExecutor{Dir: dir})

	got, records := quickSearchLogged(t, r, SearchOptions{Field: SearchPath, Query: "needle"})
	if want := []string{"clash_needle.txt"}; len(records) != 2 || !slices.Equal(pathspecsOf(records[1].Args), want) {
		t.Fatalf("log pathspecs after %d commands = %q, want %q", len(records), pathspecsOf(records[len(records)-1].Args), want)
	}
	if len(got) != 3 {
		t.Fatalf("quick results = %q, want base and both changes", subjectList(got))
	}
}

// The quick search walks from where the full one does — every branch by
// default, HEAD alone for the current-branch scope — and stops at its
// limit.
func TestQuickPathSearchStartPoints(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "src/needle.txt", "a\n", "add needle")
	searchFixGit(t, dir, "checkout", "-q", "-b", "side")
	searchFixCommitFile(t, dir, "src/needle.txt", "side\n", "side edit")
	searchFixGit(t, dir, "checkout", "-q", "main")
	r := New(&LocalExecutor{Dir: dir})

	for _, tc := range []struct {
		name string
		o    SearchOptions
		want string
	}{
		{"every branch", SearchOptions{Field: SearchPath, Query: "needle"}, "side edit,add needle"},
		{"HEAD", SearchOptions{Field: SearchPath, Query: "needle", Revs: []string{"HEAD"}}, "add needle"},
		{"limit", SearchOptions{Field: SearchPath, Query: "needle", Limit: 1}, "side edit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := quickSearchLogged(t, r, tc.o)
			if subjectList(got) != tc.want {
				t.Fatalf("quick results = %q, want %q", subjectList(got), tc.want)
			}
			if full, _ := searchPathspecs(t, r, tc.o); subjectList(full) != tc.want {
				t.Fatalf("full results = %q, want %q", subjectList(full), tc.want)
			}
		})
	}
}
