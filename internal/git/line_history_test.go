package git

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// lineHistoryCountingExecutor counts invocations and records their argument
// lists while delegating everything to the real executor, so validation
// tests can prove no git command ran and argument-shape tests can read the
// exact command line.
type lineHistoryCountingExecutor struct {
	delegate Executor

	mu    sync.Mutex
	runs  int
	argsl [][]string
}

func (e *lineHistoryCountingExecutor) Describe() string { return e.delegate.Describe() }

func (e *lineHistoryCountingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	e.mu.Lock()
	e.runs++
	e.argsl = append(e.argsl, append([]string(nil), args...))
	e.mu.Unlock()
	return e.delegate.Run(ctx, stdin, args...)
}

func (e *lineHistoryCountingExecutor) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runs
}

func (e *lineHistoryCountingExecutor) args() [][]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([][]string, len(e.argsl))
	for i, a := range e.argsl {
		out[i] = append([]string(nil), a...)
	}
	return out
}

// lineHistoryOracle runs git log -L<start>,<end>:<path> --format=%H in the
// fixture repository and returns the commit hashes in order: the reference
// the parsed result must match commit for commit.
func lineHistoryOracle(t *testing.T, dir, path string, start, end int, rev string) []string {
	t.Helper()
	rangeSpec := "-L" + strconv.Itoa(start) + "," + strconv.Itoa(end) + ":" + path
	out := searchFixGit(t, dir, "log", rangeSpec, "--format=%H", rev)
	// git log -L prints the diff of every commit under its hash line, so the
	// oracle reads only the lines that are exactly a full object id; fixture
	// content never shapes one.
	var hashes []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if isHex(line) && (len(line) == 40 || len(line) == 64) {
			hashes = append(hashes, line)
		}
	}
	return hashes
}

// buildLineHistoryFixture builds the repository the main LineHistory tests
// share. The fixture, newest commit last:
//
//	l1..l10        create code            — the lines the range tracks
//	l1..l10 + out  append outside         — outside the range, never matches
//	line4 changed  edit inside, out+tail  — inside and outside in one commit
//	l4,l5 deleted  delete half the range  — the range shrinks
//	rename to moved.txt                     — pure rename, never matches
//	line3 edited in moved                 — inside, after the rename
//
// The range is 3,6 of moved.txt at HEAD.
func buildLineHistoryFixture(t *testing.T) (dir string, hashes map[string]string) {
	t.Helper()
	dir = searchFixRepo(t)
	hashes = map[string]string{}
	mark := func(name string) {
		t.Helper()
		hashes[name] = searchFixGit(t, dir, "rev-parse", "HEAD")
	}
	write := func(path, content string) {
		t.Helper()
		if err := writeFileAt(dir, path, content); err != nil {
			t.Fatal(err)
		}
		searchFixGit(t, dir, "add", "--", path)
	}
	commit := func(subject string) {
		t.Helper()
		searchFixGit(t, dir, "commit", "-q", "-m", subject)
	}

	write("code.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\n")
	commit("create code")
	mark("create")

	write("code.txt", "l1\nl2\nl3\nl4\nl5\nl6\nl7\nl8\nl9\nl10\nout\n")
	commit("append outside")
	mark("append")

	write("code.txt", "l1\nl2\nl3\nline4 changed\nl5\nl6\nl7\nl8\nl9\nl10\nout\ntail\n")
	commit("edit inside, out and tail")
	mark("mixed")

	write("code.txt", "l1\nl2\nl3\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\n")
	commit("delete half the range")
	mark("delete")

	searchFixGit(t, dir, "mv", "code.txt", "moved.txt")
	commit("rename to moved")
	mark("rename")

	write("moved.txt", "l1\nl2\nl3 edited\nline4 changed\nl7\nl8\nl9\nl10\nout\ntail\n")
	commit("edit inside after rename")
	mark("after")
	return dir, hashes
}

func writeFileAt(dir, rel, content string) error {
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, []byte(content), 0o644)
}

// LineHistory returns exactly the commits of git log -L in order, newest
// first: commits editing only outside the range and pure renames never
// appear, a commit editing both inside and outside does with only the
// inside hunk, and the walk follows the file across its rename, each
// commit's Path the name the file carried in it. Every patch parses as a
// one-file unified diff. Both executors answer alike.
func TestLineHistoryCommitsPatches(t *testing.T) {
	dir, hashes := buildLineHistoryFixture(t)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got, err := r.LineHistory("moved.txt", 3, 6, "HEAD", 0)
		if err != nil {
			t.Fatalf("LineHistory: %v", err)
		}

		oracle := lineHistoryOracle(t, dir, "moved.txt", 3, 6, "HEAD")
		if len(oracle) == 0 {
			t.Fatal("fixture: the oracle lists no commits")
		}
		if len(got) != len(oracle) {
			t.Fatalf("LineHistory commits = %d, git log -L = %d", len(got), len(oracle))
		}
		var gotHashes []string
		for _, cm := range got {
			gotHashes = append(gotHashes, cm.Hash)
		}
		if strings.Join(gotHashes, ",") != strings.Join(oracle, ",") {
			t.Fatalf("LineHistory hashes = %v, oracle = %v", gotHashes, oracle)
		}

		// The fixture names: outside-only and pure-rename commits absent,
		// everything editing the range present, merge absent by construction.
		for _, key := range []string{"append", "rename"} {
			for _, cm := range got {
				if cm.Hash == hashes[key] {
					t.Fatalf("commit %q (%s) must not appear in the line history", key, cm.Subject)
				}
			}
		}
		for _, key := range []string{"create", "mixed", "delete", "after"} {
			found := false
			for _, cm := range got {
				if cm.Hash == hashes[key] {
					found = true
				}
			}
			if !found {
				t.Fatalf("commit %q missing from the line history", key)
			}
		}

		// Paths follow the rename: commits after it name moved.txt, those
		// before it code.txt.
		for _, cm := range got {
			wantPath := "moved.txt"
			if cm.Hash == hashes["create"] || cm.Hash == hashes["mixed"] || cm.Hash == hashes["delete"] {
				wantPath = "code.txt"
			}
			if cm.Path != wantPath {
				t.Errorf("commit %q path = %q, want %q", cm.Subject, cm.Path, wantPath)
			}
		}

		// Every patch parses as a one-file unified diff and holds only the
		// range's change: the mixed commit's outside append never shows.
		for _, cm := range got {
			if cm.Patch == "" {
				t.Errorf("commit %q carries no patch", cm.Subject)
				continue
			}
			files, err := editor.ParsePatch(cm.Patch)
			if err != nil {
				t.Errorf("commit %q patch does not parse: %v\n%s", cm.Subject, err, cm.Patch)
				continue
			}
			if len(files) != 1 {
				t.Errorf("commit %q patch parses to %d files, want exactly the one", cm.Subject, len(files))
			}
			if strings.Contains(cm.Patch, "+tail") || strings.Contains(cm.Patch, "+out") {
				t.Errorf("commit %q patch leaks a change outside the range:\n%s", cm.Subject, cm.Patch)
			}
		}
	})
}

// Invalid input — a start before line 1, an end before the start, an empty
// path — is refused before git runs: the counting executor records not a
// single invocation.
func TestLineHistoryValidationRunsNoGit(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "code.txt", "l1\nl2\n", "create code")
	ex := &lineHistoryCountingExecutor{delegate: &LocalExecutor{Dir: dir}}
	r := New(ex)

	cases := []struct {
		name       string
		path       string
		start, end int
	}{
		{"start zero", "code.txt", 0, 2},
		{"start negative", "code.txt", -3, 2},
		{"end before start", "code.txt", 3, 2},
		{"empty path", "", 1, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := ex.count()
			got, err := r.LineHistory(tc.path, tc.start, tc.end, "HEAD", 0)
			if err == nil {
				t.Fatalf("LineHistory(%q, %d, %d) succeeded with %d commits, want an error", tc.path, tc.start, tc.end, len(got))
			}
			if got != nil {
				t.Fatalf("LineHistory(%q, %d, %d) returned commits beside the error", tc.path, tc.start, tc.end)
			}
			if n := ex.count() - before; n != 0 {
				t.Fatalf("LineHistory(%q, %d, %d) ran %d git commands, want 0", tc.path, tc.start, tc.end, n)
			}
		})
	}
}

// A revision starting with a dash must never become an option of git log:
// the argument list carries --end-of-options ahead of it, and the command
// fails as an unknown revision rather than misreading the flag. A revision
// without a dash keeps the plain argument list. The limit caps the walk.
func TestLineHistoryArgsAndLimit(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "code.txt", "l1\nl2\n", "create code")
	searchFixCommitFile(t, dir, "code.txt", "l1x\nl2\n", "edit one")
	searchFixCommitFile(t, dir, "code.txt", "l1x\nl2x\n", "edit two")
	searchFixCommitFile(t, dir, "code.txt", "l1y\nl2x\n", "edit three")

	t.Run("dash revision guarded", func(t *testing.T) {
		ex := &lineHistoryCountingExecutor{delegate: &LocalExecutor{Dir: dir}}
		r := New(ex)
		_, err := r.LineHistory("code.txt", 1, 2, "--format=%H", 0)
		if err == nil {
			t.Fatal("a dash revision resolved as a revision, want an error")
		}
		var found bool
		for _, args := range ex.args() {
			// The defensive -c pairs lead the invocation, so the subcommand
			// is not necessarily the first argument.
			cmd := 0
			for cmd < len(args) && (args[cmd] == "-c" || args[cmd] == "-C") {
				cmd += 2
			}
			if cmd >= len(args) || args[cmd] != "log" {
				continue
			}
			for i, a := range args {
				if a == "--end-of-options" {
					found = true
					if i+1 >= len(args) || args[i+1] != "--format=%H" {
						t.Fatalf("--end-of-options is not ahead of the revision: %q", args)
					}
				}
			}
			if !found {
				t.Fatalf("log args carry no --end-of-options for a dash revision: %q", args)
			}
		}
		if !found {
			t.Fatalf("no log invocation recorded: %q", ex.args())
		}
	})

	t.Run("plain revision unguarded", func(t *testing.T) {
		ex := &lineHistoryCountingExecutor{delegate: &LocalExecutor{Dir: dir}}
		r := New(ex)
		if _, err := r.LineHistory("code.txt", 1, 2, "HEAD", 0); err != nil {
			t.Fatalf("LineHistory: %v", err)
		}
		for _, args := range ex.args() {
			for _, a := range args {
				if a == "--end-of-options" {
					t.Fatalf("--end-of-options inserted for a plain revision: %q", args)
				}
			}
		}
	})

	t.Run("limit caps the walk", func(t *testing.T) {
		r := New(&LocalExecutor{Dir: dir})
		got, err := r.LineHistory("code.txt", 1, 2, "HEAD", 2)
		if err != nil {
			t.Fatalf("LineHistory: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("LineHistory with limit 2 = %d commits, want 2", len(got))
		}
		oracle := lineHistoryOracle(t, dir, "code.txt", 1, 2, "HEAD")
		if len(oracle) != 4 {
			t.Fatalf("fixture: the unlimited walk has %d commits, want 4", len(oracle))
		}
		if got[0].Hash != oracle[0] || got[1].Hash != oracle[1] {
			t.Fatalf("limited walk = %q,%q, want the oracle's newest two", got[0].Hash, got[1].Hash)
		}
	})

	t.Run("rev scopes the walk", func(t *testing.T) {
		r := New(&LocalExecutor{Dir: dir})
		got, err := r.LineHistory("code.txt", 1, 2, "HEAD~2", 0)
		if err != nil {
			t.Fatalf("LineHistory at HEAD~2: %v", err)
		}
		oracle := lineHistoryOracle(t, dir, "code.txt", 1, 2, "HEAD~2")
		if len(got) != len(oracle) {
			t.Fatalf("LineHistory at HEAD~2 = %d commits, oracle = %d", len(got), len(oracle))
		}
		for i := range oracle {
			if got[i].Hash != oracle[i] {
				t.Fatalf("commit %d at HEAD~2 = %q, oracle = %q", i, got[i].Hash, oracle[i])
			}
		}
	})
}

// Paths with spaces, colons, commas and non-ASCII characters are literal in
// the -L range spec: the walk finds them exactly as git log -L does, and the
// parsed paths survive quoting in both directions.
func TestLineHistorySpecialPaths(t *testing.T) {
	dir := searchFixRepo(t)
	for _, path := range []string{"with space.txt", "with:colon.txt", "with,comma.txt", "ümläut ñ.txt"} {
		searchFixCommitFile(t, dir, path, "a\nb\nc\n", "create "+path)
		// Editing line 2 gives every file a second, in-range commit.
		full := filepath.Join(dir, path)
		data, err := os.ReadFile(full)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(strings.Replace(string(data), "b\n", "bb\n", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		searchFixGit(t, dir, "add", "--", path)
		searchFixGit(t, dir, "commit", "-q", "-m", "edit "+path)
	}
	for _, path := range []string{"with space.txt", "with:colon.txt", "with,comma.txt", "ümläut ñ.txt"} {
		t.Run(path, func(t *testing.T) {
			r := New(&LocalExecutor{Dir: dir})
			got, err := r.LineHistory(path, 2, 2, "HEAD", 0)
			if err != nil {
				t.Fatalf("LineHistory(%q): %v", path, err)
			}
			oracle := lineHistoryOracle(t, dir, path, 2, 2, "HEAD")
			if len(oracle) != 2 {
				t.Fatalf("oracle of %q = %d commits, want 2", path, len(oracle))
			}
			if len(got) != len(oracle) {
				t.Fatalf("LineHistory(%q) = %d commits, oracle = %d", path, len(got), len(oracle))
			}
			for i := range oracle {
				if got[i].Hash != oracle[i] {
					t.Errorf("commit %d of %q = %q, oracle = %q", i, path, got[i].Hash, oracle[i])
				}
				if got[i].Path != path {
					t.Errorf("commit %d path = %q, want %q", i, got[i].Path, path)
				}
			}
		})
	}
}

// A path containing a newline either errors — older gits cannot express it
// in -L at all — or parses into coherent commits on the gits that can, and
// either way the call returns promptly instead of hanging. On this machine's
// git the walk succeeds and must match the oracle exactly.
func TestLineHistoryNewlinePath(t *testing.T) {
	dir := searchFixRepo(t)
	nl := "bad\nname.txt"
	searchFixCommitFile(t, dir, nl, "x\ny\n", "create newline file")
	full := filepath.Join(dir, nl)
	if err := os.WriteFile(full, []byte("X\ny\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "add", "--", nl)
	searchFixGit(t, dir, "commit", "-q", "-m", "edit line one")

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.LineHistory(nl, 1, 1, "HEAD", 0)
	if err != nil {
		// A git that cannot express the path errors out: the requirement is
		// only that the error arrives promptly instead of the call hanging.
		t.Logf("git refuses the newline path, which is an accepted outcome: %v", err)
		return
	}
	oracle := lineHistoryOracle(t, dir, nl, 1, 1, "HEAD")
	if len(got) != len(oracle) {
		t.Fatalf("newline path commits = %d, oracle = %d", len(got), len(oracle))
	}
	for i := range oracle {
		if got[i].Hash != oracle[i] {
			t.Fatalf("commit %d of the newline path = %q, oracle = %q", i, got[i].Hash, oracle[i])
		}
	}
}

// A repository's own diff and log configuration — signatures shown in the
// log, prefixes dropped or replaced in the diff, forced color — must not
// change a byte of the parse: the result matches the same history read
// without them, on both executors. The configuration is the test
// repository's own, never the user's.
func TestLineHistoryUserConfig(t *testing.T) {
	dir, hashes := buildLineHistoryFixture(t)

	baseline, err := New(&LocalExecutor{Dir: dir}).LineHistory("moved.txt", 3, 6, "HEAD", 0)
	if err != nil {
		t.Fatalf("baseline LineHistory: %v", err)
	}
	if len(baseline) == 0 {
		t.Fatal("baseline empty")
	}

	// Configure after measuring the clean baseline: every config variant
	// must produce byte-identical patches, paths, and parsed refs.
	configs := []struct {
		name string
		key  string
		val  string
	}{
		{"log.showSignature", "log.showSignature", "true"},
		{"diff.noprefix", "diff.noprefix", "true"},
		{"diff.mnemonicPrefix", "diff.mnemonicPrefix", "true"},
		{"color.ui", "color.ui", "always"},
		{"diff.srcPrefix", "diff.srcPrefix", "SRC/"},
		{"diff.dstPrefix", "diff.dstPrefix", "DST/"},
		{"log.decorate", "log.decorate", "full"},
	}
	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			searchFixGit(t, dir, "config", cfg.key, cfg.val)
			t.Cleanup(func() {
				searchFixGit(t, dir, "config", "--unset", cfg.key)
			})
			bothExecutors(t, dir, func(t *testing.T, r *Repo) {
				got, err := r.LineHistory("moved.txt", 3, 6, "HEAD", 0)
				if err != nil {
					t.Fatalf("LineHistory under %s=%s: %v", cfg.key, cfg.val, err)
				}
				oracle := lineHistoryOracle(t, dir, "moved.txt", 3, 6, "HEAD")
				if len(got) != len(oracle) || len(got) != len(baseline) {
					t.Fatalf("commits under %s=%s = %d, oracle = %d, baseline = %d", cfg.key, cfg.val, len(got), len(oracle), len(baseline))
				}
				for i := range oracle {
					if got[i].Hash != oracle[i] {
						t.Fatalf("commit %d under %s=%s = %q, oracle = %q", i, cfg.key, cfg.val, got[i].Hash, oracle[i])
					}
					if got[i].Patch != baseline[i].Patch {
						t.Fatalf("patch of commit %d under %s=%s differs from baseline:\ngot:\n%s\nwant:\n%s", i, cfg.key, cfg.val, got[i].Patch, baseline[i].Patch)
					}
					if !reflect.DeepEqual(got[i].Refs, baseline[i].Refs) {
						t.Fatalf("refs of commit %d under %s=%s = %+v, baseline = %+v", i, cfg.key, cfg.val, got[i].Refs, baseline[i].Refs)
					}
					if _, err := editor.ParsePatch(got[i].Patch); err != nil {
						t.Fatalf("patch of commit %d does not parse under %s=%s: %v\n%s", i, cfg.key, cfg.val, err, got[i].Patch)
					}
					wantPath := "moved.txt"
					if got[i].Hash == hashes["create"] || got[i].Hash == hashes["mixed"] || got[i].Hash == hashes["delete"] {
						wantPath = "code.txt"
					}
					if got[i].Path != wantPath {
						t.Errorf("commit %q path under %s=%s = %q, want %q", got[i].Subject, cfg.key, cfg.val, got[i].Path, wantPath)
					}
				}
			})
		})
	}
}

// Canceling the context of the copy the read runs on stops the command in
// flight: LineHistory returns with an error instead of hanging on the
// blocked invocation.
func TestLineHistoryCancel(t *testing.T) {
	ex := newBlockingExecutor()
	t.Cleanup(ex.close)
	parent, cancel := context.WithCancel(context.Background())
	r := New(ex).WithContext(parent)

	done := make(chan error, 1)
	go func() {
		_, err := r.LineHistory("code.txt", 1, 2, "HEAD", 0)
		done <- err
	}()
	ctx := ex.ctxOf(t, 0)
	cancel()
	waitCtxDone(t, ctx, "line history command", time.Second)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the canceled LineHistory returned without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the canceled LineHistory did not return within five seconds")
	}
}

// File history, blame and now line history share the slow timeout of the
// network commands: a repository or server where the walk takes minutes
// must not see its read die at the quick timeout.
func TestLineHistorySlowTimeout(t *testing.T) {
	ex := newCaptureExecutor()
	// An empty output parses to no commits without error; either outcome is
	// fine here — the timeout is what is measured.
	_, _ = New(ex).LineHistory("code.txt", 1, 2, "HEAD", 0)
	const slowFloor = 9 * time.Minute
	if got := timeoutOfFirst(t, ex); got <= slowFloor || got > slow {
		t.Errorf("LineHistory timeout = %s, want over %s and at most %s", got.Round(time.Second), slowFloor, slow)
	}
}

// Over a real loopback SSH connection the line history of the same
// repository parses to exactly what the local executor reads: every commit
// hash in order, every path and every patch byte for byte.
func TestLineHistoryLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	dir, _ := buildLineHistoryFixture(t)

	local := New(&LocalExecutor{Dir: dir})
	want, err := local.LineHistory("moved.txt", 3, 6, "HEAD", 0)
	if err != nil {
		t.Fatalf("local LineHistory: %v", err)
	}
	if len(want) == 0 {
		t.Fatal("fixture: local line history empty")
	}

	r := New(srv.executor(t, dir))
	got, err := r.LineHistory("moved.txt", 3, 6, "HEAD", 0)
	if err != nil {
		t.Fatalf("SSH LineHistory: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("SSH commits = %d, local = %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Hash != want[i].Hash {
			t.Fatalf("commit %d hash over SSH = %q, local = %q", i, got[i].Hash, want[i].Hash)
		}
		if got[i].Path != want[i].Path {
			t.Errorf("commit %d path over SSH = %q, local = %q", i, got[i].Path, want[i].Path)
		}
		if got[i].Patch != want[i].Patch {
			t.Errorf("commit %d patch over SSH differs from local:\nSSH:\n%s\nlocal:\n%s", i, got[i].Patch, want[i].Patch)
		}
	}
}

// LineHistory handles merge commits matching git log -L: a clean auto-merge
// that did not rewrite the tracked lines is skipped, while a merge whose
// conflict resolution edited the tracked lines matches the oracle (tolerating
// an empty patch when git emits none) and preserves patches on non-merge
// commits in the same walk.
func TestLineHistoryMergeCommits(t *testing.T) {
	dir := searchFixRepo(t)
	searchFixCommitFile(t, dir, "f.txt", "a\nb\nc\n", "create f")

	// Clean auto-merge: side edits an unrelated file, main edits f.txt line 2.
	searchFixGit(t, dir, "checkout", "-q", "-b", "clean-side")
	searchFixCommitFile(t, dir, "other.txt", "other\n", "side unrelated")
	searchFixGit(t, dir, "checkout", "-q", "main")
	if err := writeFileAt(dir, "f.txt", "a\nb1\nc\n"); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "add", "--", "f.txt")
	searchFixGit(t, dir, "commit", "-q", "-m", "main edits line 2")
	searchFixGit(t, dir, "merge", "--no-ff", "-q", "-m", "clean merge", "clean-side")
	cleanMergeHash := searchFixGit(t, dir, "rev-parse", "HEAD")

	// Resolution merge: side edits line 2, main appends outside, merge edits line 2.
	searchFixGit(t, dir, "checkout", "-q", "-b", "res-side")
	if err := writeFileAt(dir, "f.txt", "a\nb-side\nc\n"); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "add", "--", "f.txt")
	searchFixGit(t, dir, "commit", "-q", "-m", "side edits line 2")
	searchFixGit(t, dir, "checkout", "-q", "main")
	if err := writeFileAt(dir, "f.txt", "a\nb1\nc\nd\n"); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "add", "--", "f.txt")
	searchFixGit(t, dir, "commit", "-q", "-m", "main appends line 4")
	searchFixGit(t, dir, "merge", "--no-ff", "--no-commit", "res-side")
	if err := writeFileAt(dir, "f.txt", "a\nb-merged\nc\nd\n"); err != nil {
		t.Fatal(err)
	}
	searchFixGit(t, dir, "add", "--", "f.txt")
	searchFixGit(t, dir, "commit", "-q", "-m", "merge resolves line 2")

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.LineHistory("f.txt", 2, 2, "HEAD", 0)
	if err != nil {
		t.Fatalf("LineHistory across merges: %v", err)
	}
	oracle := lineHistoryOracle(t, dir, "f.txt", 2, 2, "HEAD")
	if len(got) != len(oracle) {
		t.Fatalf("commits = %d, oracle = %d", len(got), len(oracle))
	}
	for i, hash := range oracle {
		if got[i].Hash != hash {
			t.Fatalf("commit %d = %q, oracle = %q", i, got[i].Hash, hash)
		}
		if got[i].Hash == cleanMergeHash {
			t.Fatalf("clean auto-merge %s must not appear in line history", cleanMergeHash)
		}
		if len(got[i].Parents) < 2 {
			if got[i].Patch == "" {
				t.Errorf("non-merge commit %q missing patch", got[i].Subject)
			} else if _, err := editor.ParsePatch(got[i].Patch); err != nil {
				t.Errorf("non-merge commit %q patch failed to parse: %v", got[i].Subject, err)
			}
		}
	}
}

// LineHistory handles repository boundary states cleanly: an unborn HEAD
// (empty repository) and an out-of-range line spec return errors, while a
// detached HEAD succeeds and matches git log -L.
func TestLineHistoryRepoEdgeCases(t *testing.T) {
	t.Run("unborn HEAD", func(t *testing.T) {
		dir := searchFixRepo(t)
		r := New(&LocalExecutor{Dir: dir})
		if _, err := r.LineHistory("f.txt", 1, 1, "HEAD", 0); err == nil {
			t.Fatal("LineHistory on empty repository succeeded, want error")
		}
	})

	t.Run("detached HEAD and out of range", func(t *testing.T) {
		dir := searchFixRepo(t)
		searchFixCommitFile(t, dir, "f.txt", "l1\nl2\nl3\n", "c1")
		c1 := searchFixGit(t, dir, "rev-parse", "HEAD")
		if err := writeFileAt(dir, "f.txt", "l1\nl2 edited\nl3\n"); err != nil {
			t.Fatal(err)
		}
		searchFixGit(t, dir, "add", "--", "f.txt")
		searchFixGit(t, dir, "commit", "-q", "-m", "c2")
		searchFixGit(t, dir, "checkout", "-q", "--detach", c1)

		r := New(&LocalExecutor{Dir: dir})
		got, err := r.LineHistory("f.txt", 2, 2, "HEAD", 0)
		if err != nil {
			t.Fatalf("LineHistory on detached HEAD: %v", err)
		}
		oracle := lineHistoryOracle(t, dir, "f.txt", 2, 2, "HEAD")
		if len(got) != len(oracle) || len(got) != 1 || got[0].Hash != c1 {
			t.Fatalf("detached HEAD commits = %+v, oracle = %v", got, oracle)
		}
		if _, err := r.LineHistory("f.txt", 50, 60, "HEAD", 0); err == nil {
			t.Fatal("LineHistory past end of file succeeded, want error")
		}
	})
}
