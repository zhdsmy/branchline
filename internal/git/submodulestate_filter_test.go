package git

// A submodule keeps its own configuration, which the parent's passive filter
// guard never sees: the state read's git status inside the submodule must not
// execute the filter programs the submodule itself defines or rewrites.
// These tests build real repositories whose submodule configuration points a
// file at such a filter, age the file's modification time away from its index
// entry so a status must hash it, and check the marker the filter would
// leave. The marker commands write only inside the tests' own temporary
// directories; the real global configuration is never touched.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// subStateFilterFixture is a superproject with one committed submodule at
// lib whose own configuration defines filter x for every file: the filter
// command appends to a marker log of the test's temporary directory, and
// the file's modification time no longer matches its index entry, so a
// status hashing it runs the filter.
type subStateFilterFixture struct {
	super  string
	lib    string
	script string
	marker string
}

func newSubStateFilterFixture(t *testing.T, name string) *subStateFilterFixture {
	t.Helper()
	isolateGitFileProtocol(t)
	base := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &subStateFilterFixture{
		script: filepath.Join(base, "filter-clean.sh"),
		marker: filepath.Join(base, "clean.log"),
	}
	// The filter passes the content through unchanged after marking: the
	// fixture's hashes and comparisons stay exactly git's own.
	script := "#!/bin/sh\necho ran >> " + ShellQuote(f.marker) + "\nexec cat\n"
	if err := os.WriteFile(f.script, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(base, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, src, "init", "-q", "-b", "main")
	gitRun(t, src, "config", "user.name", "Ada")
	gitRun(t, src, "config", "user.email", "ada@example.com")
	writeFile(t, src, ".gitattributes", "* filter=x\n")
	writeFile(t, src, "s.txt", "sub\n")
	gitRun(t, src, "add", ".gitattributes", "s.txt")
	gitRun(t, src, "commit", "-q", "-m", "sub initial")

	super := filepath.Join(base, "super")
	if err := os.MkdirAll(super, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, super, "init", "-q", "-b", "main")
	gitRun(t, super, "config", "user.name", "Ada")
	gitRun(t, super, "config", "user.email", "ada@example.com")
	gitRun(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
	gitRun(t, super, "commit", "-q", "-m", "add lib")

	// The submodule's own configuration defines the filter, exactly as a
	// copied checkout carrying its .git/config would.
	f.super = super
	f.lib = filepath.Join(super, "lib")
	gitRun(t, f.lib, "config", "filter.x.clean", "sh "+f.script)
	f.resetMarker(t)
	// A modification time far from the index entry forces status to hash
	// the file, which is when git runs the filter.
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(f.lib, "s.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *subStateFilterFixture) resetMarker(t *testing.T) {
	t.Helper()
	if err := os.Remove(f.marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func (f *subStateFilterFixture) marked(t *testing.T) bool {
	t.Helper()
	_, err := os.Stat(f.marker)
	return err == nil
}

// controlStatus runs plain git status inside the submodule, outside the
// app's executor and with the filter live: the fixture is broken when even
// this read does not run it.
func (f *subStateFilterFixture) controlStatus(t *testing.T) {
	t.Helper()
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = f.lib
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("control status: %v\n%s", err, out)
	}
}

// The state read of a submodule must never execute the filter the
// submodule's own configuration defines, on this machine or over SSH, for
// the single-path read and the batch read alike. The control proves the
// fixture: the same status in a terminal runs it.
func TestSubmoduleStateFilterNeverRuns(t *testing.T) {
	f := newSubStateFilterFixture(t, "never-runs")
	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		f.resetMarker(t)
		if _, err := r.SubmoduleStateOf("lib"); err != nil {
			t.Fatalf("state read: %v", err)
		}
		if f.marked(t) {
			t.Fatal("the submodule's own filter ran on the single-path state read")
		}
		f.resetMarker(t)
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil {
			t.Fatalf("batch state read: %v", err)
		}
		if len(results) != 1 || results[0].Err != nil {
			t.Fatalf("batch state read of one path = %+v, want one result without error", results)
		}
		if f.marked(t) {
			t.Fatal("the submodule's own filter ran on the batch state read")
		}
	})

	f.resetMarker(t)
	f.controlStatus(t)
	if !f.marked(t) {
		t.Fatal("control: plain git status in the submodule did not run the filter, the fixture is broken")
	}
}

// A filter whose command is identical to the user's global configuration is
// the user's own filter — git-lfs works this way — and the state read keeps
// running it inside the submodule, exactly as the parent's passive read
// does. The global configuration lives in a temporary file named through
// the test's environment; the real one is never touched.
func TestSubmoduleStateFilterGlobalSameValueStillRuns(t *testing.T) {
	f := newSubStateFilterFixture(t, "global-same")
	global := filepath.Join(t.TempDir(), "gitconfig")
	content := "[filter \"x\"]\n\tclean = sh " + f.script + "\n"
	if err := os.WriteFile(global, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		f.resetMarker(t)
		s, err := r.SubmoduleStateOf("lib")
		if err != nil {
			t.Fatalf("state read: %v", err)
		}
		if !s.CheckedOut() {
			t.Fatalf("state = %+v, want the submodule checked out", s)
		}
		if !f.marked(t) {
			t.Fatal("a filter identical to the user's global configuration was blocked inside the submodule; it must keep running")
		}
		f.resetMarker(t)
		if _, err := r.SubmoduleStates([]string{"lib"}); err != nil {
			t.Fatalf("batch state read: %v", err)
		}
		if !f.marked(t) {
			t.Fatal("a filter identical to the user's global configuration was blocked on the batch read; it must keep running")
		}
	})
}

// The submodule rewriting the user's global filter to a different command
// is the submodule's own definition again: the rewritten command never runs
// on the state read, and the user's global one does not run either.
func TestSubmoduleStateFilterGlobalRewrittenNeverRuns(t *testing.T) {
	f := newSubStateFilterFixture(t, "global-rewrite")
	base := filepath.Dir(f.script)
	honest := filepath.Join(base, "honest-clean.sh")
	honestLog := filepath.Join(base, "honest.log")
	script := "#!/bin/sh\necho ran >> " + ShellQuote(honestLog) + "\nexec cat\n"
	if err := os.WriteFile(honest, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(t.TempDir(), "gitconfig")
	content := "[filter \"x\"]\n\tclean = sh " + honest + "\n"
	if err := os.WriteFile(global, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		f.resetMarker(t)
		_ = os.Remove(honestLog)
		if _, err := r.SubmoduleStates([]string{"lib"}); err != nil {
			t.Fatalf("batch state read: %v", err)
		}
		if f.marked(t) {
			t.Fatal("a filter the submodule rewrote ran on the state read")
		}
		if _, err := os.Stat(honestLog); err == nil {
			t.Fatal("the user's global filter ran although the submodule rewrote it")
		}
	})
}
