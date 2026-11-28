package git

import (
	"slices"
	"testing"
)

// renameFixtureRepo builds the history the rename tests share: old.txt is
// created and extended, renamed to new.txt, and extended once more under
// its new name.
func renameFixtureRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "old.txt", "l1\nl2\n")
	gitRun(t, dir, "add", "old.txt")
	gitRun(t, dir, "commit", "-q", "-m", "create old")
	writeFile(t, dir, "old.txt", "l1\nl2\nl3\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend old")
	gitRun(t, dir, "mv", "old.txt", "new.txt")
	gitRun(t, dir, "commit", "-q", "-m", "rename to new")
	writeFile(t, dir, "new.txt", "l1\nl2\nl3\nl4\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend new")
	return dir
}

func fileHistorySubjects(entries []FileHistoryCommit) []string {
	var subjects []string
	for _, e := range entries {
		subjects = append(subjects, e.Subject)
	}
	return subjects
}

// FileHistoryLog follows the file through its rename: the commits that
// changed old.txt before the rename are listed behind the commits of
// new.txt, newest first, and each commit carries the path the file had in
// it — old.txt behind the rename, new.txt ahead of it — while the rename
// commit itself reports both names.
func TestFileHistoryRenameFixFollowsRename(t *testing.T) {
	dir := renameFixtureRepo(t)
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	entries, err := r.FileHistoryLog("new.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	wantSubjects := []string{"extend new", "rename to new", "extend old", "create old"}
	if got := fileHistorySubjects(entries); !slices.Equal(got, wantSubjects) {
		t.Fatalf("subjects = %q, want %q following the rename", got, wantSubjects)
	}
	wantPaths := []string{"new.txt", "new.txt", "old.txt", "old.txt"}
	var gotPaths []string
	for _, e := range entries {
		gotPaths = append(gotPaths, e.Path)
	}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Fatalf("paths = %q, want %q", gotPaths, wantPaths)
	}
	for i, e := range entries {
		wantOrig := ""
		if e.Subject == "rename to new" {
			wantOrig = "old.txt"
		}
		if e.OrigPath != wantOrig {
			t.Errorf("entry %d (%s) OrigPath = %q, want %q", i, e.Subject, e.OrigPath, wantOrig)
		}
	}
}

// A file renamed twice keeps every leg of its history: the commits of
// a.txt, b.txt and c.txt all list, each carrying the name the file had when
// the commit wrote it, and each rename commit names the path it moved away
// from.
func TestFileHistoryRenameFixDoubleRename(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "create a")
	writeFile(t, dir, "a.txt", "one\ntwo\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend a")
	gitRun(t, dir, "mv", "a.txt", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "rename to b")
	writeFile(t, dir, "b.txt", "one\ntwo\nthree\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend b")
	gitRun(t, dir, "mv", "b.txt", "c.txt")
	gitRun(t, dir, "commit", "-q", "-m", "rename to c")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	entries, err := r.FileHistoryLog("c.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	wantSubjects := []string{"rename to c", "extend b", "rename to b", "extend a", "create a"}
	if got := fileHistorySubjects(entries); !slices.Equal(got, wantSubjects) {
		t.Fatalf("subjects = %q, want %q following both renames", got, wantSubjects)
	}
	type leg struct{ path, orig string }
	want := map[string]leg{
		"rename to c": {"c.txt", "b.txt"},
		"extend b":    {"b.txt", ""},
		"rename to b": {"b.txt", "a.txt"},
		"extend a":    {"a.txt", ""},
		"create a":    {"a.txt", ""},
	}
	for _, e := range entries {
		w := want[e.Subject]
		if e.Path != w.path || e.OrigPath != w.orig {
			t.Errorf("%s: path = %q orig = %q, want %q orig %q", e.Subject, e.Path, e.OrigPath, w.path, w.orig)
		}
	}
}

// Paths with spaces and non-ASCII characters come back exactly as written:
// the -z output carries them raw, with none of the quoting core.quotePath
// applies to the human-readable format.
func TestFileHistoryRenameFixUnicodeAndSpacePaths(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "旧 文件.txt", "l1\n")
	gitRun(t, dir, "add", "旧 文件.txt")
	gitRun(t, dir, "commit", "-q", "-m", "create old unicode")
	gitRun(t, dir, "mv", "旧 文件.txt", "新 文件.txt")
	gitRun(t, dir, "commit", "-q", "-m", "rename unicode")
	writeFile(t, dir, "新 文件.txt", "l1\nl2\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend new unicode")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	entries, err := r.FileHistoryLog("新 文件.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	wantSubjects := []string{"extend new unicode", "rename unicode", "create old unicode"}
	if got := fileHistorySubjects(entries); !slices.Equal(got, wantSubjects) {
		t.Fatalf("subjects = %q, want %q", got, wantSubjects)
	}
	wantPaths := []string{"新 文件.txt", "新 文件.txt", "旧 文件.txt"}
	for i, e := range entries {
		if e.Path != wantPaths[i] {
			t.Errorf("entry %d (%s) path = %q, want %q exactly, unquoted", i, e.Subject, e.Path, wantPaths[i])
		}
	}
	if entries[1].OrigPath != "旧 文件.txt" {
		t.Errorf("rename commit OrigPath = %q, want %q exactly, unquoted", entries[1].OrigPath, "旧 文件.txt")
	}
}

// FileLog is FileHistoryLog without the paths: it returns the same commits
// in the same order.
func TestFileHistoryRenameFixFileLogMatches(t *testing.T) {
	dir := renameFixtureRepo(t)
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

	entries, err := r.FileHistoryLog("new.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	commits, err := r.FileLog("new.txt", 100)
	if err != nil {
		t.Fatalf("FileLog: %v", err)
	}
	if len(commits) != len(entries) {
		t.Fatalf("FileLog returned %d commits, FileHistoryLog %d", len(commits), len(entries))
	}
	for i := range entries {
		if commits[i].Hash != entries[i].Hash {
			t.Fatalf("commit %d: FileLog %s, FileHistoryLog %s", i, commits[i].Hash, entries[i].Hash)
		}
	}
}

// commandKinds summarizes the recorded commands as their first argument, for
// shape assertions.
func commandKinds(recs []CommandRecord) []string {
	var kinds []string
	for _, rec := range recs {
		if len(rec.Args) > 0 {
			kinds = append(kinds, rec.Args[0])
		}
	}
	return kinds
}

func assertNoFollow(t *testing.T, recs []CommandRecord) {
	t.Helper()
	for _, rec := range recs {
		for _, arg := range rec.Args {
			if arg == "--follow" {
				t.Fatalf("command carries --follow: %q", rec.Command)
			}
		}
	}
}

// A page of the walk never runs git log --follow: a file never renamed
// costs one git log for the page plus one git diff-tree per addition the
// page holds (the rename probe), and a page crossing one rename is exactly
// a log, the diff-tree of the rename commit, and the log of the next leg.
func TestFileHistoryRenameFixCommandShape(t *testing.T) {
	// Never renamed: one git log serves the page. The file is created in a
	// non-root commit, so its addition costs one diff-tree probe.
	t.Run("never renamed", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, "other.txt", "o\n")
		gitRun(t, dir, "add", "other.txt")
		gitRun(t, dir, "commit", "-q", "-m", "create other")
		writeFile(t, dir, "f.txt", "f1\n")
		gitRun(t, dir, "add", "f.txt")
		gitRun(t, dir, "commit", "-q", "-m", "create f")
		writeFile(t, dir, "f.txt", "f1\nf2\n")
		gitRun(t, dir, "commit", "-q", "-am", "extend f")

		log := NewCommandLog()
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true}).WithCommandLog(log)
		entries, err := r.FileHistoryLog("f.txt", 100)
		if err != nil {
			t.Fatalf("FileHistoryLog: %v", err)
		}
		if len(entries) != 2 {
			t.Fatalf("entries = %d, want 2", len(entries))
		}
		recs, _ := log.Snapshot()
		assertNoFollow(t, recs)
		if got, want := commandKinds(recs), []string{"log", "diff-tree"}; !slices.Equal(got, want) {
			t.Fatalf("command kinds = %q, want %q: %+v", got, want, recs)
		}
		if recs[0].Args[len(recs[0].Args)-1] != "f.txt" {
			t.Fatalf("log pathspec = %q, want f.txt: %q", recs[0].Args[len(recs[0].Args)-1], recs[0].Command)
		}
	})

	// Crossing one rename: the log of the new name, the diff-tree of the
	// addition that turns out to be the rename, and the log of the old name
	// from the rename's first parent. The creation of old.txt is the root
	// commit, which has no parent to rename from and needs no probe.
	t.Run("crossing one rename", func(t *testing.T) {
		dir := renameFixtureRepo(t)
		log := NewCommandLog()
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true}).WithCommandLog(log)
		entries, err := r.FileHistoryLog("new.txt", 100)
		if err != nil {
			t.Fatalf("FileHistoryLog: %v", err)
		}
		if len(entries) != 4 {
			t.Fatalf("entries = %d, want 4", len(entries))
		}
		recs, _ := log.Snapshot()
		assertNoFollow(t, recs)
		if got, want := commandKinds(recs), []string{"log", "diff-tree", "log"}; !slices.Equal(got, want) {
			t.Fatalf("command kinds = %q, want %q: %+v", got, want, recs)
		}
		renameHash := entries[1].Hash
		if !slices.Contains(recs[1].Args, renameHash) {
			t.Fatalf("diff-tree args = %q, want the rename commit %s", recs[1].Args, renameHash)
		}
		if !slices.Contains(recs[1].Args, "-M") || !slices.Contains(recs[1].Args, "--no-commit-id") {
			t.Fatalf("diff-tree args = %q, want rename detection of the one commit", recs[1].Args)
		}
		third := recs[2].Args
		if third[len(third)-1] != "old.txt" {
			t.Fatalf("second log pathspec = %q, want old.txt: %q", third[len(third)-1], recs[2].Command)
		}
		parent := entries[1].Parents[0]
		if !slices.Contains(third, parent) {
			t.Fatalf("second log starts at %q, want the rename's first parent %s", third, parent)
		}
		if slices.Contains(third, "HEAD") {
			t.Fatalf("second log starts at HEAD instead of the rename's parent: %q", third)
		}
	})
}

// A file deleted and later created again under the same name reads through
// the re-creation: the addition is a genuine creation, not a rename, so the
// walk continues into the file's earlier life.
func TestFileHistoryRenameFixDeleteAndRecreate(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "x.txt", "one\n")
	gitRun(t, dir, "add", "x.txt")
	gitRun(t, dir, "commit", "-q", "-m", "create x")
	gitRun(t, dir, "rm", "-q", "x.txt")
	gitRun(t, dir, "commit", "-q", "-m", "delete x")
	writeFile(t, dir, "x.txt", "fresh\n")
	gitRun(t, dir, "add", "x.txt")
	gitRun(t, dir, "commit", "-q", "-m", "recreate x")
	writeFile(t, dir, "x.txt", "fresh\nmore\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend x")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	entries, err := r.FileHistoryLog("x.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	wantSubjects := []string{"extend x", "recreate x", "delete x", "create x"}
	if got := fileHistorySubjects(entries); !slices.Equal(got, wantSubjects) {
		t.Fatalf("subjects = %q, want %q reading through the re-creation", got, wantSubjects)
	}
	for _, e := range entries {
		if e.OrigPath != "" {
			t.Errorf("%s: OrigPath = %q, want none — a re-creation is not a rename", e.Subject, e.OrigPath)
		}
		if e.Path != "x.txt" {
			t.Errorf("%s: path = %q, want x.txt", e.Subject, e.Path)
		}
	}
}

// A name carried by an earlier, deleted file does not pull that file's
// commits into the history: the walk of b.txt stops at the rename of a.txt
// onto it, because every addition is probed — not only the segment's oldest
// one, which is the creation of the unrelated earlier b.txt.
func TestFileHistoryRenameFixRenameTargetReused(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "b.txt", "original b\n")
	gitRun(t, dir, "add", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "create original b")
	writeFile(t, dir, "b.txt", "original b\nmore\n")
	gitRun(t, dir, "commit", "-q", "-am", "edit original b")
	gitRun(t, dir, "rm", "-q", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "delete original b")
	writeFile(t, dir, "a.txt", "alpha\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "create a")
	writeFile(t, dir, "a.txt", "alpha\nbeta\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend a")
	gitRun(t, dir, "mv", "a.txt", "b.txt")
	gitRun(t, dir, "commit", "-q", "-m", "rename a to b")
	writeFile(t, dir, "b.txt", "alpha\nbeta\ngamma\n")
	gitRun(t, dir, "commit", "-q", "-am", "extend b")

	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
	entries, err := r.FileHistoryLog("b.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	wantSubjects := []string{"extend b", "rename a to b", "extend a", "create a"}
	if got := fileHistorySubjects(entries); !slices.Equal(got, wantSubjects) {
		t.Fatalf("subjects = %q, want %q without the original b.txt's life", got, wantSubjects)
	}
	if entries[1].OrigPath != "a.txt" || entries[1].Path != "b.txt" {
		t.Errorf("rename entry path = %q orig = %q, want b.txt from a.txt", entries[1].Path, entries[1].OrigPath)
	}
	for _, e := range entries[2:] {
		if e.Path != "a.txt" {
			t.Errorf("%s: path = %q, want a.txt", e.Subject, e.Path)
		}
	}
}

// A page ending exactly on the rename commit still shows it as a rename —
// the addition is probed even when no further leg fits the page — and the
// grown page continues into the old name's commits.
func TestFileHistoryRenameFixPageBoundaryOnRename(t *testing.T) {
	dir := renameFixtureRepo(t)
	log := NewCommandLog()
	r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true}).WithCommandLog(log)

	entries, err := r.FileHistoryLog("new.txt", 2)
	if err != nil {
		t.Fatalf("FileHistoryLog: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("page = %d entries, want 2", len(entries))
	}
	if entries[1].Subject != "rename to new" || entries[1].OrigPath != "old.txt" || entries[1].Path != "new.txt" {
		t.Fatalf("last entry of the page = %s path %q orig %q, want the rename shown as a rename",
			entries[1].Subject, entries[1].Path, entries[1].OrigPath)
	}
	// The probe runs, but the page being full ends the walk: no log of the
	// old name is read.
	recs, _ := log.Snapshot()
	if got, want := commandKinds(recs), []string{"log", "diff-tree"}; !slices.Equal(got, want) {
		t.Fatalf("command kinds of the full page = %q, want %q: %+v", got, want, recs)
	}

	grown, err := r.FileHistoryLog("new.txt", 4)
	if err != nil {
		t.Fatalf("FileHistoryLog grown page: %v", err)
	}
	wantSubjects := []string{"extend new", "rename to new", "extend old", "create old"}
	if got := fileHistorySubjects(grown); !slices.Equal(got, wantSubjects) {
		t.Fatalf("grown page subjects = %q, want %q", got, wantSubjects)
	}
	wantPaths := []string{"new.txt", "new.txt", "old.txt", "old.txt"}
	for i, e := range grown {
		if e.Path != wantPaths[i] {
			t.Errorf("grown entry %d (%s) path = %q, want %q", i, e.Subject, e.Path, wantPaths[i])
		}
	}
}

// Over a real loopback SSH connection the same walk follows the rename and
// reports the per-commit paths: the commands run on the server, but the
// parse is identical.
func TestFileHistoryRenameFixLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	dir := renameFixtureRepo(t)
	r := New(srv.executor(t, dir))

	entries, err := r.FileHistoryLog("new.txt", 100)
	if err != nil {
		t.Fatalf("FileHistoryLog over SSH: %v", err)
	}
	wantSubjects := []string{"extend new", "rename to new", "extend old", "create old"}
	if got := fileHistorySubjects(entries); !slices.Equal(got, wantSubjects) {
		t.Fatalf("SSH subjects = %q, want %q following the rename", got, wantSubjects)
	}
	wantPaths := []string{"new.txt", "new.txt", "old.txt", "old.txt"}
	for i, e := range entries {
		if e.Path != wantPaths[i] {
			t.Errorf("SSH entry %d (%s) path = %q, want %q", i, e.Subject, e.Path, wantPaths[i])
		}
	}
	if entries[1].OrigPath != "old.txt" {
		t.Errorf("SSH rename commit OrigPath = %q, want old.txt", entries[1].OrigPath)
	}
}
