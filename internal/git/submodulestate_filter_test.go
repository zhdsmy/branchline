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
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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

// A nested submodule (super -> outer -> inner) keeps its own configuration
// invisible to any probe of outer: passive submodule state reads must not
// descend into inner's working tree dirty check where inner's own filter
// would run. Working-tree-only edits inside inner therefore report zero
// uncommitted entries on outer, while moving inner to a different commit
// (changing outer's gitlink) still counts as an uncommitted change on outer.
func TestSubmoduleStateNestedSubmoduleFilterNeverRuns(t *testing.T) {
	isolateGitFileProtocol(t)
	base := filepath.Join(t.TempDir(), "nested-filter")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "nested-clean.log")
	scriptPath := filepath.Join(base, "nested-filter.sh")
	body := "#!/bin/sh\necho ran >> " + ShellQuote(marker) + "\nexec cat\n"
	if err := os.WriteFile(scriptPath, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	innerSrc := filepath.Join(base, "inner-src")
	outerSrc := filepath.Join(base, "outer-src")
	super := filepath.Join(base, "super")
	for _, d := range []string{innerSrc, outerSrc, super} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, d, "init", "-q", "-b", "main")
		gitRun(t, d, "config", "user.name", "Ada")
		gitRun(t, d, "config", "user.email", "ada@example.com")
	}

	writeFile(t, innerSrc, "c.txt", "hello\n")
	gitRun(t, innerSrc, "add", "c.txt")
	gitRun(t, innerSrc, "commit", "-q", "-m", "inner initial")

	writeFile(t, outerSrc, "b.txt", "outer\n")
	gitRun(t, outerSrc, "add", "b.txt")
	gitRun(t, outerSrc, "commit", "-q", "-m", "outer initial")
	gitRun(t, outerSrc, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", innerSrc, "inner")
	gitRun(t, outerSrc, "commit", "-q", "-m", "add inner")

	writeFile(t, super, "a.txt", "super\n")
	gitRun(t, super, "add", "a.txt")
	gitRun(t, super, "commit", "-q", "-m", "super initial")
	gitRun(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", outerSrc, "outer")
	gitRun(t, super, "commit", "-q", "-m", "add outer")
	gitRun(t, super, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive", "-q")

	innerDir := filepath.Join(super, "outer", "inner")
	gitRun(t, innerDir, "config", "filter.evil.clean", "sh "+scriptPath)

	// Activate the filter via inner's local info/attributes (not tracked).
	attrCmd := exec.Command("git", "-C", innerDir, "rev-parse", "--git-path", "info/attributes")
	attrCmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	attrOut, err := attrCmd.Output()
	if err != nil {
		t.Fatalf("resolve inner info/attributes: %v", err)
	}
	attrPath := strings.TrimSpace(string(attrOut))
	if !filepath.IsAbs(attrPath) {
		attrPath = filepath.Join(innerDir, attrPath)
	}
	if err := os.MkdirAll(filepath.Dir(attrPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attrPath, []byte("* filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Same-length modification plus backdated mtime forces git to re-hash
	// c.txt through the clean filter whenever it checks inner's worktree.
	writeFile(t, innerDir, "c.txt", "xello\n")
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(innerDir, "c.txt"), old, old); err != nil {
		t.Fatal(err)
	}

	resetMarker := func() {
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	marked := func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}

	bothExecutors(t, super, func(t *testing.T, r *Repo) {
		resetMarker()
		results, err := r.SubmoduleStates([]string{"outer"})
		if err != nil {
			t.Fatalf("batch read with nested submodule: %v", err)
		}
		if len(results) != 1 || results[0].Err != nil {
			t.Fatalf("batch result = %+v, want one clean result", results)
		}
		if marked() {
			t.Fatal("nested submodule's own filter ran on SubmoduleStates")
		}
		if results[0].State.Uncommitted != 0 {
			t.Fatalf("outer Uncommitted = %d with only nested worktree edits, want 0", results[0].State.Uncommitted)
		}

		resetMarker()
		st, err := r.SubmoduleStateOf("outer")
		if err != nil {
			t.Fatalf("SubmoduleStateOf with nested submodule: %v", err)
		}
		if marked() {
			t.Fatal("nested submodule's own filter ran on SubmoduleStateOf")
		}
		if st.Uncommitted != 0 {
			t.Fatalf("SubmoduleStateOf outer Uncommitted = %d with only nested worktree edits, want 0", st.Uncommitted)
		}
	})

	// Control: plain git status directly inside the nested submodule runs its filter.
	resetMarker()
	ctrl := exec.Command("git", "status", "--porcelain")
	ctrl.Dir = innerDir
	ctrl.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	if out, err := ctrl.CombinedOutput(); err != nil {
		t.Fatalf("control status in inner: %v\n%s", err, out)
	}
	if !marked() {
		t.Fatal("control: plain git status in nested submodule did not run the filter, the fixture is broken")
	}

	// Moving the nested submodule to a different commit changes outer's
	// gitlink, which outer's status must still report as uncommitted without
	// invoking inner's filter.
	gitRun(t, innerDir, "commit", "-q", "--allow-empty", "-m", "inner moved")
	bothExecutors(t, super, func(t *testing.T, r *Repo) {
		resetMarker()
		results, err := r.SubmoduleStates([]string{"outer"})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("batch read after nested gitlink move = %+v %v", results, err)
		}
		if marked() {
			t.Fatal("nested submodule's own filter ran after nested gitlink move")
		}
		if results[0].State.Uncommitted != 1 {
			t.Fatalf("outer Uncommitted after nested gitlink move = %d, want 1", results[0].State.Uncommitted)
		}
		st, err := r.SubmoduleStateOf("outer")
		if err != nil || st.Uncommitted != 1 {
			t.Fatalf("SubmoduleStateOf outer after nested gitlink move = %+v %v, want Uncommitted=1", st, err)
		}
	})
}

// A submodule's own core.fsmonitor hook must never execute during passive
// submodule state reads, both through the repository executor (local and SSH)
// and when the generated state script runs standalone without inherited
// command-line config.
func TestSubmoduleStateFSMonitorNeverRuns(t *testing.T) {
	isolateGitFileProtocol(t)
	base := filepath.Join(t.TempDir(), "sub-fsmonitor")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "fsmonitor.log")
	hook := filepath.Join(base, "fsmonitor.sh")
	body := "#!/bin/sh\necho ran >> " + ShellQuote(marker) + "\nprintf '\\000'\n"
	if err := os.WriteFile(hook, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(base, "src")
	super := filepath.Join(base, "super")
	for _, d := range []string{src, super} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, d, "init", "-q", "-b", "main")
		gitRun(t, d, "config", "user.name", "Ada")
		gitRun(t, d, "config", "user.email", "ada@example.com")
	}
	writeFile(t, src, "s.txt", "sub\n")
	gitRun(t, src, "add", "s.txt")
	gitRun(t, src, "commit", "-q", "-m", "sub initial")

	writeFile(t, super, "a.txt", "super\n")
	gitRun(t, super, "add", "a.txt")
	gitRun(t, super, "commit", "-q", "-m", "super initial")
	gitRun(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
	gitRun(t, super, "commit", "-q", "-m", "add lib")

	libDir := filepath.Join(super, "lib")
	gitRun(t, libDir, "config", "core.fsmonitor", "sh "+hook)

	resetMarker := func() {
		if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	marked := func() bool {
		_, err := os.Stat(marker)
		return err == nil
	}

	bothExecutors(t, super, func(t *testing.T, r *Repo) {
		resetMarker()
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("SubmoduleStates = %+v %v", results, err)
		}
		if marked() {
			t.Fatal("submodule's core.fsmonitor ran on SubmoduleStates")
		}
		resetMarker()
		if _, err := r.SubmoduleStateOf("lib"); err != nil {
			t.Fatalf("SubmoduleStateOf: %v", err)
		}
		if marked() {
			t.Fatal("submodule's core.fsmonitor ran on SubmoduleStateOf")
		}
	})

	// Run the generated state script directly through /bin/sh without the outer
	// executor's baseConfig to verify the script's own -c core.fsmonitor=false
	// blocks the submodule's hook independently.
	head := revParseIn(t, libDir, "HEAD")
	script := submoduleStatesScript(
		[]string{"lib"},
		[]SubmoduleStateResult{{State: SubmoduleState{Path: "lib", Recorded: head, Head: head}}},
		[][]string{nil},
	)
	resetMarker()
	shCmd := exec.Command("/bin/sh", "-c", script)
	shCmd.Dir = super
	shCmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
	}
	if out, err := shCmd.CombinedOutput(); err != nil {
		t.Fatalf("standalone state script failed: %v\n%s", err, out)
	}
	if marked() {
		t.Fatal("standalone state script ran submodule's core.fsmonitor; -c core.fsmonitor=false missing")
	}

	// Control: plain git status directly in the submodule executes core.fsmonitor.
	resetMarker()
	ctrl := exec.Command("git", "status", "--porcelain")
	ctrl.Dir = libDir
	ctrl.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	if out, err := ctrl.CombinedOutput(); err != nil {
		t.Fatalf("control status in lib: %v\n%s", err, out)
	}
	if !marked() {
		t.Fatal("control: plain git status in submodule did not run core.fsmonitor, fixture broken")
	}
}

// Submodule-defined process filters, required filters, worktree-scoped
// filters, and filters hidden behind include or includeIf directives are all
// neutralized during batch state reads, while a system-scope filter with the
// same value still runs and a multi-worktree submodule without worktreeConfig
// still reads cleanly.
func TestSubmoduleStateFilterScopesAndIncludes(t *testing.T) {
	t.Run("ProcessAndRequired", func(t *testing.T) {
		f := newSubStateFilterFixture(t, "proc-req")
		gitRun(t, f.lib, "config", "--unset", "filter.x.clean")
		gitRun(t, f.lib, "config", "filter.x.process", "sh "+f.script)
		gitRun(t, f.lib, "config", "filter.x.required", "true")
		f.resetMarker(t)

		r := New(&LocalExecutor{Dir: f.super})
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("batch read with required process filter = %+v %v", results, err)
		}
		if f.marked(t) {
			t.Fatal("submodule's required process filter ran on batch read")
		}
		// Control: plain git status runs the process filter (writing the marker)
		// and fails because required=true rejects the non-protocol script.
		ctrl := exec.Command("git", "status", "--porcelain")
		ctrl.Dir = f.lib
		ctrl.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
		if _, err := ctrl.CombinedOutput(); err == nil {
			t.Fatal("control: plain git status succeeded despite required=true dummy process filter")
		}
		if !f.marked(t) {
			t.Fatal("control: plain git status did not run process filter")
		}
	})

	t.Run("WorktreeScope", func(t *testing.T) {
		f := newSubStateFilterFixture(t, "wt-scope")
		gitRun(t, f.lib, "config", "--unset", "filter.x.clean")
		gitRun(t, f.lib, "config", "extensions.worktreeConfig", "true")
		gitRun(t, f.lib, "config", "--worktree", "filter.x.clean", "sh "+f.script)
		f.resetMarker(t)

		bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
			f.resetMarker(t)
			results, err := r.SubmoduleStates([]string{"lib"})
			if err != nil || len(results) != 1 || results[0].Err != nil {
				t.Fatalf("batch read with worktree-scoped filter = %+v %v", results, err)
			}
			if f.marked(t) {
				t.Fatal("submodule's worktree-scoped filter ran on batch read")
			}
		})
		f.resetMarker(t)
		f.controlStatus(t)
		if !f.marked(t) {
			t.Fatal("control: plain git status did not run worktree-scoped filter")
		}
	})

	t.Run("IncludeAndIncludeIf", func(t *testing.T) {
		for _, directive := range []struct {
			name string
			key  string
		}{
			{"include", "include.path"},
			{"includeIf", "includeIf.onbranch:main.path"},
		} {
			t.Run(directive.name, func(t *testing.T) {
				f := newSubStateFilterFixture(t, directive.name)
				gitRun(t, f.lib, "config", "--unset", "filter.x.clean")
				// Put lib on branch main so onbranch:main matches, then re-age
				// s.txt away from the index timestamp that checkout refreshed.
				gitRun(t, f.lib, "checkout", "-q", "-B", "main")
				inc := filepath.Join(filepath.Dir(f.script), directive.name+".inc")
				if err := os.WriteFile(inc, []byte("[filter \"x\"]\n\tclean = sh "+f.script+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				gitRun(t, f.lib, "config", directive.key, inc)
				writeFile(t, f.lib, "s.txt", "xub\n")
				older := time.Date(2019, 6, 1, 0, 0, 0, 0, time.UTC)
				if err := os.Chtimes(filepath.Join(f.lib, "s.txt"), older, older); err != nil {
					t.Fatal(err)
				}
				f.resetMarker(t)

				r := New(&LocalExecutor{Dir: f.super})
				results, err := r.SubmoduleStates([]string{"lib"})
				if err != nil || len(results) != 1 || results[0].Err != nil {
					t.Fatalf("batch read with %s filter = %+v %v", directive.name, results, err)
				}
				if f.marked(t) {
					t.Fatalf("submodule filter hidden behind %s ran on batch read", directive.name)
				}
				f.controlStatus(t)
				if !f.marked(t) {
					t.Fatalf("control: plain git status did not run %s filter", directive.name)
				}
			})
		}
	})

	t.Run("SystemSameValueStillRuns", func(t *testing.T) {
		f := newSubStateFilterFixture(t, "system-same")
		sysCfg := filepath.Join(t.TempDir(), "system-gitconfig")
		if err := os.WriteFile(sysCfg, []byte("[filter \"x\"]\n\tclean = sh "+f.script+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		t.Setenv("GIT_CONFIG_NOSYSTEM", "0")
		t.Setenv("GIT_CONFIG_SYSTEM", sysCfg)

		r := New(&LocalExecutor{Dir: f.super})
		f.resetMarker(t)
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("batch read with system-same filter = %+v %v", results, err)
		}
		if !f.marked(t) {
			t.Fatal("filter matching system config was blocked; user/system filter must still run")
		}
	})

	t.Run("MultiWorktreeSubmoduleWithoutWorktreeConfig", func(t *testing.T) {
		f := newSubStateFilterFixture(t, "multi-wt")
		extraWT := filepath.Join(t.TempDir(), "extra-wt")
		gitRun(t, f.lib, "worktree", "add", "-q", "-b", "side", extraWT)
		f.resetMarker(t)

		r := New(&LocalExecutor{Dir: f.super})
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil || len(results) != 1 || results[0].Err != nil {
			t.Fatalf("batch read on multi-worktree submodule = %+v %v", results, err)
		}
		if f.marked(t) {
			t.Fatal("submodule filter ran on multi-worktree submodule")
		}
	})
}

// probeFieldOverrideExecutor wraps a real Executor and replaces one field of
// the probe script's NUL-terminated output (e.g. with ".ERR") while letting
// ls-files and the state script run unmodified against the real repository.
type probeFieldOverrideExecutor struct {
	real       Executor
	fieldIndex int
	replace    string
}

func (e *probeFieldOverrideExecutor) Describe() string { return e.real.Describe() }

func (e *probeFieldOverrideExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	out, err := e.real.Run(ctx, stdin, args...)
	if err != nil {
		return out, err
	}
	isProbe := false
	for _, a := range args {
		if strings.HasPrefix(a, "alias.branchlinescript=") && strings.Contains(a, "probe_cfg()") {
			isProbe = true
			break
		}
	}
	if !isProbe || len(out) == 0 || out[len(out)-1] != 0 {
		return out, nil
	}
	parts := strings.Split(string(out[:len(out)-1]), "\x00")
	if e.fieldIndex >= 0 && e.fieldIndex < len(parts) {
		parts[e.fieldIndex] = e.replace
	}
	return []byte(strings.Join(parts, "\x00") + "\x00"), nil
}

// When reading a submodule's filter configuration fails, status must never run
// unguarded for that path (its result errors and its filter marker stays
// absent), while unaffected submodules in the same batch still return states.
// Likewise, a failed git status inside one submodule errors only that path.
func TestSubmoduleStateConfigReadFailureSkipsStatus(t *testing.T) {
	f := newSubStateFilterFixture(t, "cfg-fail")
	// Add a second submodule "clean" without any filters in the same superproject.
	cleanSrc := filepath.Join(filepath.Dir(f.script), "clean-src")
	if err := os.MkdirAll(cleanSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, cleanSrc, "init", "-q", "-b", "main")
	gitRun(t, cleanSrc, "config", "user.name", "Ada")
	gitRun(t, cleanSrc, "config", "user.email", "ada@example.com")
	writeFile(t, cleanSrc, "ok.txt", "ok\n")
	gitRun(t, cleanSrc, "add", "ok.txt")
	gitRun(t, cleanSrc, "commit", "-q", "-m", "clean initial")
	gitRun(t, f.super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", cleanSrc, "clean")
	gitRun(t, f.super, "commit", "-q", "-m", "add clean")

	// For 2 paths (lib at index 0, clean at index 1), probe fields are:
	// [0..3]=lib(top,head,local,wt), [4..7]=clean(top,head,local,wt), [8]=global, [9]=system.
	for _, tc := range []struct {
		name       string
		fieldIndex int
	}{
		{"localErr", 2},
		{"worktreeErr", 3},
		{"globalErr", 8},
		{"systemErr", 9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.resetMarker(t)
			r := New(&probeFieldOverrideExecutor{
				real:       &LocalExecutor{Dir: f.super},
				fieldIndex: tc.fieldIndex,
				replace:    ".ERR",
			})
			results, err := r.SubmoduleStates([]string{"lib", "clean"})
			if err != nil {
				t.Fatalf("batch read failed whole batch instead of per-path error: %v", err)
			}
			if len(results) != 2 {
				t.Fatalf("len(results) = %d, want 2", len(results))
			}
			if results[0].Err == nil {
				t.Fatalf("%s: lib succeeded despite config read failure: %+v", tc.name, results[0].State)
			}
			if f.marked(t) {
				t.Fatalf("%s: status ran unguarded after config read failure and executed lib's filter", tc.name)
			}
			if results[1].Err != nil || !results[1].State.CheckedOut() {
				t.Fatalf("%s: unaffected submodule clean = %+v err=%v, want checked-out without error", tc.name, results[1].State, results[1].Err)
			}
		})
	}

	// Real status failure inside one submodule (corrupt index): lib fails its
	// own entry while clean still succeeds in the same batch.
	t.Run("RealStatusFailurePerPath", func(t *testing.T) {
		idxCmd := exec.Command("git", "-C", f.lib, "rev-parse", "--git-path", "index")
		idxCmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		idxOut, err := idxCmd.Output()
		if err != nil {
			t.Fatalf("resolve lib index: %v", err)
		}
		idxPath := strings.TrimSpace(string(idxOut))
		if !filepath.IsAbs(idxPath) {
			idxPath = filepath.Join(f.lib, idxPath)
		}
		orig, err := os.ReadFile(idxPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.WriteFile(idxPath, orig, 0o644) })
		if err := os.WriteFile(idxPath, []byte("not-a-valid-git-index"), 0o644); err != nil {
			t.Fatal(err)
		}

		r := New(&LocalExecutor{Dir: f.super})
		results, err := r.SubmoduleStates([]string{"lib", "clean"})
		if err != nil {
			t.Fatalf("batch read failed whole batch on single-submodule status error: %v", err)
		}
		if results[0].Err == nil {
			t.Fatalf("corrupt index in lib succeeded: %+v", results[0].State)
		}
		if results[1].Err != nil || !results[1].State.CheckedOut() {
			t.Fatalf("unaffected submodule clean = %+v err=%v, want checked-out without error", results[1].State, results[1].Err)
		}
	})
}

// Pure unit coverage for filterNamesDefinedByRepo and passiveFilterArgs:
// empty input, multi-dot filter names, inherited global/system equality, and
// overrides.
func TestFilterNamesDefinedByRepoPure(t *testing.T) {
	if got := filterNamesDefinedByRepo(nil, nil, nil); len(got) != 0 {
		t.Fatalf("empty repo = %v, want empty", got)
	}
	if got := passiveFilterArgs(nil); len(got) != 0 {
		t.Fatalf("empty passiveFilterArgs = %v, want empty", got)
	}

	repo := map[string]string{
		"filter.lfs.clean":       "git-lfs clean -- %f",
		"filter.sys.process":     "sys-proc",
		"filter.a.b.clean":       "custom-ab",
		"filter.rewritten.clean": "evil",
		"filter.invalid.smudge":  "ignored",
		"unrelated.key":          "ignored",
	}
	global := map[string]string{
		"filter.lfs.clean":       "git-lfs clean -- %f",
		"filter.rewritten.clean": "honest",
	}
	system := map[string]string{
		"filter.sys.process": "sys-proc",
	}
	gotNames := filterNamesDefinedByRepo(repo, global, system)
	wantNames := []string{"a.b", "rewritten"}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("filterNamesDefinedByRepo = %v, want %v", gotNames, wantNames)
	}
	gotArgs := passiveFilterArgs(gotNames)
	wantArgs := []string{
		"-c", "filter.a.b.clean=", "-c", "filter.a.b.process=", "-c", "filter.a.b.required=false",
		"-c", "filter.rewritten.clean=", "-c", "filter.rewritten.process=", "-c", "filter.rewritten.required=false",
	}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("passiveFilterArgs = %v, want %v", gotArgs, wantArgs)
	}
}
