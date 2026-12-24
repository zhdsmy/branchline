package git

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A status read switches off the filters the repository defines, so git
// compares a filtered file as it stands with what the filter stored, and
// the two never agree. Git does that comparison for every file written in
// the same second as the index: a switch of branches would list each
// filtered file it wrote as modified.
//
// filteredRepo has two branches whose files a filter of the repository's
// own configuration stores in capitals and checks out in small letters.
// The names hold what a path can hold. The branch checked out is other.
func filteredRepo(t *testing.T) (dir string, names []string) {
	t.Helper()
	dir = t.TempDir()
	names = []string{"a.txt", "dir/with space.txt", "-dash.txt", "it's \"quoted\" !.txt", "两行\n名.txt", "star*.txt", "back\\slash.txt"}
	if err := os.Mkdir(filepath.Join(dir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.name", "Ada")
	gitRun(t, dir, "config", "user.email", "ada@example.com")
	gitRun(t, dir, "config", "filter.x.clean", "tr a-z A-Z")
	gitRun(t, dir, "config", "filter.x.smudge", "tr A-Z a-z")
	writeFile(t, dir, ".gitattributes", "*.txt filter=x\n")
	for _, branch := range []string{"main", "other"} {
		if branch != "main" {
			gitRun(t, dir, "checkout", "-q", "-b", branch)
		}
		for _, name := range names {
			writeFile(t, dir, name, "text of "+branch+"\n")
		}
		gitRun(t, dir, "add", ".")
		gitRun(t, dir, "commit", "-q", "-m", branch)
	}
	switchTo(t, dir, "main", names)
	switchTo(t, dir, "other", names)
	return dir, names
}

// switchTo checks out branch and gives the index the time of the file
// written last, as if the switch took less than a second.
func switchTo(t *testing.T, dir, branch string, names []string) {
	t.Helper()
	gitRun(t, dir, "checkout", "-q", branch)
	makeRacy(t, dir, names)
}

func makeRacy(t *testing.T, dir string, names []string) {
	t.Helper()
	makeRacyIndex(t, dir, filepath.Join(dir, ".git", "index"), names)
}

func makeRacyIndex(t *testing.T, dir, index string, names []string) {
	t.Helper()
	first := time.Now()
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.ModTime().Before(first) {
			first = info.ModTime()
		}
	}
	first = first.Truncate(time.Second)
	if err := os.Chtimes(index, first, first); err != nil {
		t.Fatal(err)
	}
}

func unstagedRows(t *testing.T, r *Repo) []string {
	t.Helper()
	st, err := r.Status()
	if err != nil {
		t.Fatal(err)
	}
	rows := []string{}
	for _, f := range st.Unstaged {
		rows = append(rows, string(f.Status)+" "+f.Path)
	}
	slices.Sort(rows)
	return rows
}

func modified(names ...string) []string {
	rows := []string{}
	for _, name := range names {
		rows = append(rows, "M "+name)
	}
	slices.Sort(rows)
	return rows
}

func TestStatusAfterSwitchListsNoUntouchedFilteredFile(t *testing.T) {
	dir, names := filteredRepo(t)

	// Without the filter git itself lists every file: the fixture works.
	// Like the app, the command leaves the index alone.
	raw := gitOutput(t, dir, "--no-optional-locks", "-c", "filter.x.clean=", "-c", "filter.x.required=false", "status", "--porcelain", "-z")
	if got := strings.Count(raw, " M "); got != len(names) {
		t.Fatalf("git without the filter lists %d files, want %d: the fixture is broken\n%q", got, len(names), raw)
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		if rows := unstagedRows(t, r); len(rows) != 0 {
			t.Errorf("unstaged = %q, want none right after a switch of branches", rows)
		}
	})
	// A renamed file has a record of another shape, with two paths. The
	// checkout writes the file under its new name, and the reset makes the
	// rename a staged change.
	const moved = "1 .M moved.txt"
	gitRun(t, dir, "checkout", "-q", "-b", "moved")
	gitRun(t, dir, "mv", "a.txt", moved)
	gitRun(t, dir, "commit", "-q", "-m", "moved")
	switchTo(t, dir, "main", names)
	switchTo(t, dir, "moved", append([]string{moved}, names[1:]...))
	gitRun(t, dir, "reset", "-q", "--soft", "other")
	if got := gitOutput(t, dir, "--no-optional-locks", "status", "--porcelain=v2", "-z"); !strings.HasPrefix(got, "2 R") {
		t.Fatalf("status = %q, want a staged rename: the fixture is broken", got)
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		if rows := unstagedRows(t, r); len(rows) != 0 {
			t.Errorf("unstaged = %q after a rename, want none", rows)
		}
	})
	// A list of paths too long for one command is read in several.
	smallBatchLimit(t, 30)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		if rows := unstagedRows(t, r); len(rows) != 0 {
			t.Errorf("unstaged = %q in several batches, want none", rows)
		}
	})
}

// Only a file that stands exactly as git left it is taken off the list.
func TestStatusListsEveryTouchedFilteredFile(t *testing.T) {
	dir, names := filteredRepo(t)
	path := func(name string) string { return filepath.Join(dir, name) }
	for _, tc := range []struct {
		name  string
		touch func(t *testing.T)
		want  []string
	}{
		{"an edit of the same length", func(t *testing.T) {
			writeFile(t, dir, "a.txt", "TEXT of other\n")
		}, modified("a.txt")},
		{"an edit of the same length and time", func(t *testing.T) {
			info, err := os.Stat(path("a.txt"))
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, dir, "a.txt", "text 0f other\n")
			if err := os.Chtimes(path("a.txt"), info.ModTime(), info.ModTime()); err != nil {
				t.Fatal(err)
			}
		}, modified("a.txt")},
		{"a file replaced by another", func(t *testing.T) {
			writeFile(t, dir, "new", "text 0f other\n")
			if err := os.Rename(path("new"), path("a.txt")); err != nil {
				t.Fatal(err)
			}
		}, modified("a.txt")},
		{"a longer file", func(t *testing.T) {
			writeFile(t, dir, "dir/with space.txt", "text of other and more\n")
		}, modified("dir/with space.txt")},
		{"a permission", func(t *testing.T) {
			if err := os.Chmod(path("a.txt"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, modified("a.txt")},
		{"a permission in the index", func(t *testing.T) {
			gitRun(t, dir, "update-index", "--chmod=+x", "a.txt")
		}, modified("a.txt")},
		{"a deleted file", func(t *testing.T) {
			if err := os.Remove(path("a.txt")); err != nil {
				t.Fatal(err)
			}
		}, []string{"D a.txt"}},
		{"a part staged", func(t *testing.T) {
			writeFile(t, dir, "a.txt", "text of other\nmore\n")
			gitRun(t, dir, "add", "a.txt")
			writeFile(t, dir, "a.txt", "text of other\nm0re\n")
		}, modified("a.txt")},
		{"content staged behind the file", func(t *testing.T) {
			id := strings.TrimSpace(gitOutput(t, dir, "rev-parse", "main:a.txt"))
			gitRun(t, dir, "update-index", "--cacheinfo", "100644,"+id+",a.txt")
		}, modified("a.txt")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitRun(t, dir, "checkout", "-q", "-f", "main")
			switchTo(t, dir, "other", names)
			// The clock of some file systems moves in steps of a few
			// milliseconds.
			time.Sleep(20 * time.Millisecond)
			tc.touch(t)
			rest := slices.DeleteFunc(slices.Clone(names), func(name string) bool {
				_, err := os.Lstat(path(name))
				return err != nil
			})
			makeRacy(t, dir, rest)
			bothExecutors(t, dir, func(t *testing.T, r *Repo) {
				if rows := unstagedRows(t, r); !slices.Equal(rows, tc.want) {
					t.Errorf("unstaged = %q, want %q", rows, tc.want)
				}
			})
		})
	}
}

// The index records the times of a submodule's folder too, and they stay as
// they are while the submodule moves to another commit.
func TestStatusListsAMovedSubmoduleNextToAFilter(t *testing.T) {
	dir, names := filteredRepo(t)
	src := initRepo(t)
	gitRun(t, src, "commit", "-q", "--allow-empty", "-m", "first")
	gitRun(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", src, "lib")
	gitRun(t, dir, "commit", "-q", "-m", "add lib")
	lib := filepath.Join(dir, "lib")
	gitRun(t, lib, "commit", "-q", "--allow-empty", "-m", "moved")
	makeRacy(t, dir, names)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		if rows := unstagedRows(t, r); !slices.Equal(rows, modified("lib")) {
			t.Errorf("unstaged = %q, want the submodule", rows)
		}
	})
}

// The number of changes of a submodule with a filter of its own counts the
// same files its status lists.
func TestSubmoduleStateCountsNoUntouchedFilteredFile(t *testing.T) {
	src, names := filteredRepo(t)
	dir := initRepo(t)
	gitRun(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", src, "a lib")
	gitRun(t, dir, "commit", "-q", "-m", "add lib")
	lib := filepath.Join(dir, "a lib")
	gitRun(t, lib, "config", "filter.x.clean", "tr a-z A-Z")
	gitRun(t, lib, "config", "filter.x.smudge", "tr A-Z a-z")
	gitRun(t, lib, "checkout", "-q", "--detach", "origin/main")
	gitRun(t, lib, "checkout", "-q", "--detach", "origin/other")
	indexFile := strings.TrimSpace(gitOutput(t, lib, "rev-parse", "--path-format=absolute", "--git-path", "index"))
	racy := func() { makeRacyIndex(t, lib, indexFile, names) }
	want := func(n int) {
		t.Helper()
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			s, err := r.SubmoduleStateOf("a lib")
			if err != nil {
				t.Fatal(err)
			}
			if s.Uncommitted != n {
				t.Errorf("uncommitted = %d, want %d", s.Uncommitted, n)
			}
		})
	}
	racy()
	want(0)

	time.Sleep(20 * time.Millisecond)
	writeFile(t, lib, "a.txt", "TEXT of other\n")
	racy()
	want(1)
	// A file with a staged and an unstaged change is one file.
	gitRun(t, lib, "add", "a.txt")
	writeFile(t, lib, "a.txt", "something else\n")
	racy()
	want(1)
	writeFile(t, lib, "new.txt", "new\n")
	want(2)
}

// Only a row about the content of a file is worth a look at its times. The
// old path of a rename is a field of its own, which can look like a record.
func TestContentRows(t *testing.T) {
	const id = "1111111111111111111111111111111111111111"
	out := strings.Join([]string{
		"# branch.oid " + id,
		"1 .M N... 100644 100644 100644 " + id + " " + id + " content.txt",
		"1 MM N... 100644 100644 100644 " + id + " " + id + " staged and content.txt",
		"1 M. N... 100644 100644 100644 " + id + " " + id + " staged.txt",
		"1 .M N... 100644 100644 100755 " + id + " " + id + " mode.txt",
		"1 .D N... 100644 100644 000000 " + id + " " + id + " deleted.txt",
		"1 .T N... 100644 100644 120000 " + id + " " + id + " type.txt",
		"1 .M SC.. 160000 160000 160000 " + id + " " + id + " submodule",
		"2 RM N... 100644 100644 100644 " + id + " " + id + " R90 renamed.txt",
		"1 .M N... 100644 100644 100644 " + id + " " + id + " old path of the rename",
		"u UU N... 100644 100644 100644 100644 " + id + " " + id + " " + id + " conflict.txt",
		"? 1 .M N... 100644 100644 100644 " + id + " " + id + " untracked.txt",
		"",
	}, "\x00")
	if got, want := contentRows([]byte(out)), []string{"content.txt", "staged and content.txt", "renamed.txt"}; !slices.Equal(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

// The state of the index says nothing about a file system that keeps no
// fractions of a second, or about an index written without them: the row
// stays.
func TestUntouchedNeedsFractionsOfASecond(t *testing.T) {
	const (
		index = "  ctime: 1766600000:%C\n  mtime: 1766600000:%M\n  dev: 1\tino: 77\n  uid: 501\tgid: 20\n  size: 14\tflags: 0\n"
		gnu   = "14 1766600000 2025-12-24 18:13:20.%M +0000 1766600000 2025-12-24 18:13:20.%C +0000 77\n"
		bsd   = "14 1766600000.%M 1766600000.%C 77\n"
	)
	fill := func(s, m, c string) string {
		return strings.NewReplacer("%M", m, "%C", c).Replace(s)
	}
	for _, tc := range []struct {
		name           string
		indexM, indexC string
		fileM, fileC   string
		want           bool
	}{
		{"equal", "123456789", "223456789", "123456789", "223456789", true},
		{"leading zeros", "3456789", "42", "003456789", "000000042", true},
		{"another modification time", "123456789", "223456789", "123456788", "223456789", false},
		{"another change time", "123456789", "223456789", "123456789", "223456788", false},
		{"no fraction of the modification time", "0", "223456789", "000000000", "223456789", false},
		{"no fraction of the change time", "123456789", "0", "123456789", "000000000", false},
	} {
		for form, stat := range map[string]string{"gnu": gnu, "bsd": bsd} {
			out := "f\x00" + fill(index, tc.indexM, tc.indexC) + "\x00" + fill(stat, tc.fileM, tc.fileC)
			if got := slices.Contains(parseUntouched(out, []string{"f"}), "f"); got != tc.want {
				t.Errorf("%s, %s: untouched = %v, want %v", tc.name, form, got, tc.want)
			}
		}
	}
	// An answer that does not fit the question settles nothing.
	whole := "f\x00" + fill(index, "1", "2") + "\x00" + fill(bsd, "000000001", "000000002")
	other := func(old, new string) string {
		if strings.Count(whole, old) != 1 {
			t.Fatalf("%q is not in the answer once", old)
		}
		return strings.Replace(whole, old, new, 1)
	}
	for name, out := range map[string]string{
		"nothing":           "",
		"no file":           "f\x00" + fill(index, "1", "2") + "\x00",
		"one file too many": whole + fill(bsd, "000000001", "000000002"),
		"an error":          "f\x00" + fill(index, "1", "2") + "\x00stat: f: No such file or directory\n",
		"another path":      other("f\x00", "g\x00"),
		"another size":      other("size: 14", "size: 15"),
		"another inode":     other("ino: 77", "ino: 78"),
		"half an entry":     other("  size: 14\tflags: 0\n", ""),
		"no index entry":    "\x00" + fill(bsd, "000000001", "000000002"),
	} {
		if got := parseUntouched(out, []string{"f"}); len(got) != 0 {
			t.Errorf("%s: untouched = %q, want none", name, got)
		}
	}
	if got := parseUntouched(whole, []string{"f"}); !slices.Equal(got, []string{"f"}) {
		t.Errorf("untouched = %q, want f: the cases above prove nothing", got)
	}
}
