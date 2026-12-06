package git

// Field-by-field coverage of the batch submodule state read: every answer
// of SubmoduleStates must be exactly what the single-path read reports for
// the same submodule — the in-step one, the ahead and behind ones, the
// empty directory never cloned, the unborn HEAD, the detached HEAD, paths
// with spaces and non-ASCII bytes, a path starting with a dash, a gitlink
// conflict in the index, and a path the index does not record. Each
// expectation names its wanted fields, and both the batch and the wrapper
// answer them, on this machine and over SSH alike.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// batchFixture is a superproject holding one submodule per reading
// scenario, all cloned from sources with enough commits to move around.
type batchFixture struct {
	super string
	src   string
	paths []string
}

// newBatchFixture builds the superproject: the source gets four commits, and
// the submodules at the plain paths clone it. Scenario-specific setups are
// the tests' own.
func newBatchFixture(t *testing.T, name string) *batchFixture {
	t.Helper()
	isolateGitFileProtocol(t)
	base := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(base, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, src, "init", "-q", "-b", "main")
	gitRun(t, src, "config", "user.name", "Ada")
	gitRun(t, src, "config", "user.email", "ada@example.com")
	for i := 1; i <= 4; i++ {
		writeFile(t, src, "s.txt", strings.Repeat("line\n", i))
		gitRun(t, src, "add", "s.txt")
		gitRun(t, src, "commit", "-q", "-m", fmt.Sprintf("sub %d", i))
	}
	super := filepath.Join(base, "super")
	if err := os.MkdirAll(super, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, super, "init", "-q", "-b", "main")
	gitRun(t, super, "config", "user.name", "Ada")
	gitRun(t, super, "config", "user.email", "ada@example.com")
	writeFile(t, super, "main.txt", "main\n")
	gitRun(t, super, "add", "main.txt")
	gitRun(t, super, "commit", "-q", "-m", "base")
	return &batchFixture{super: super, src: src}
}

// addSubmodule clones the fixture's source into the superproject at path
// without committing: the tests decide what the index records.
func (f *batchFixture) addSubmodule(t *testing.T, path string) {
	t.Helper()
	gitRun(t, f.super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", f.src, path)
	f.paths = append(f.paths, path)
}

func (f *batchFixture) commit(t *testing.T, message string) {
	t.Helper()
	gitRun(t, f.super, "add", ".gitmodules")
	gitRun(t, f.super, "commit", "-q", "-m", message)
}

// inSub runs git inside the superproject's submodule checkout.
func (f *batchFixture) inSub(t *testing.T, path string, args ...string) {
	t.Helper()
	gitRun(t, filepath.Join(f.super, filepath.FromSlash(path)), args...)
}

// revParse answers one revision of the superproject or of a submodule.
func revParseIn(t *testing.T, dir, rev string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "rev-parse", rev)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("rev-parse %s in %s: %v", rev, dir, err)
	}
	return strings.TrimSpace(string(out))
}

// stateExpectation is what one path's state must read, field by field.
// recordedIsHead asks for Head == Recorded with both non-empty; an empty
// head wants a submodule without a working tree of its own.
type stateExpectation struct {
	recordedEmpty bool
	head          string
	behind        int
	ahead         int
	uncommitted   int
}

const headIsRecorded = "@recorded"

func checkState(t *testing.T, path string, s SubmoduleState, err error, want stateExpectation) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: unexpected error %v with state %+v", path, err, s)
	}
	if s.Path != path {
		t.Fatalf("%s: state path = %q", path, s.Path)
	}
	if want.recordedEmpty {
		if s.Recorded != "" {
			t.Fatalf("%s: Recorded = %q, want empty", path, s.Recorded)
		}
	} else if s.Recorded == "" {
		t.Fatalf("%s: Recorded empty, want the recorded commit", path)
	}
	switch want.head {
	case "":
		if s.Head != "" {
			t.Fatalf("%s: Head = %q, want empty (not checked out)", path, s.Head)
		}
	case headIsRecorded:
		if s.Head == "" || s.Head != s.Recorded {
			t.Fatalf("%s: Head = %q Recorded = %q, want equal and non-empty", path, s.Head, s.Recorded)
		}
	default:
		if s.Head != want.head {
			t.Fatalf("%s: Head = %q, want %q", path, s.Head, want.head)
		}
	}
	if s.Behind != want.behind || s.Ahead != want.ahead || s.Uncommitted != want.uncommitted {
		t.Fatalf("%s: state = %+v, want behind=%d ahead=%d uncommitted=%d", path, s, want.behind, want.ahead, want.uncommitted)
	}
}

// The batch answers every reading scenario field by field, and the
// single-path wrapper agrees with it on every one.
func TestSubmoduleStatesFields(t *testing.T) {
	f := newBatchFixture(t, "fields")

	// sync: in step with the recorded commit, nothing changed.
	f.addSubmodule(t, "sync")
	// ahead: two commits on top of the recorded one, one untracked file.
	f.addSubmodule(t, "ahead")
	// behind: checked out one commit before the recorded one.
	f.addSubmodule(t, "behind")
	// empty: registered but never cloned — the directory stays empty.
	// detached: HEAD detached at the recorded commit.
	f.addSubmodule(t, "detached")
	// spaced and non-ASCII path.
	f.addSubmodule(t, "vendor/my lib café")
	// A dash-led path, which git submodule add cannot spell — its shell
	// implementation parses the path as a switch whatever the quoting — so
	// the clone, the gitlink and the .gitmodules entry are written by hand.
	gitRun(t, f.super, "clone", "-q", "--", f.src, "./-dash")
	dashHead := revParseIn(t, filepath.Join(f.super, "-dash"), "HEAD")
	gitRun(t, f.super, "update-index", "--add", "--cacheinfo", "160000,"+dashHead+",-dash")
	gitRun(t, f.super, "config", "--file", ".gitmodules", "submodule.-dash.path", "-dash")
	gitRun(t, f.super, "config", "--file", ".gitmodules", "submodule.-dash.url", f.src)
	f.commit(t, "add submodules")

	recorded := map[string]string{}
	for _, p := range f.paths {
		recorded[p] = revParseIn(t, filepath.Join(f.super, filepath.FromSlash(p)), "HEAD")
	}

	// ahead: two empty commits on top of the recorded one, plus an
	// untracked file.
	f.inSub(t, "ahead", "commit", "-q", "--allow-empty", "-m", "ahead one")
	f.inSub(t, "ahead", "commit", "-q", "--allow-empty", "-m", "ahead two")
	writeFile(t, filepath.Join(f.super, "ahead"), "new.txt", "x\n")
	aheadHead := revParseIn(t, filepath.Join(f.super, "ahead"), "HEAD")
	// behind: one commit before the recorded one.
	f.inSub(t, "behind", "checkout", "-q", "HEAD~1")
	behindHead := revParseIn(t, filepath.Join(f.super, "behind"), "HEAD")
	// detached: same commit, detached — indistinguishable in the state, but
	// the read must answer it without error.
	f.inSub(t, "detached", "checkout", "-q", "--detach", "HEAD")

	paths := []string{"sync", "ahead", "behind", "detached", "vendor/my lib café", "-dash"}
	want := map[string]stateExpectation{
		"sync":               {head: headIsRecorded},
		"ahead":              {head: aheadHead, ahead: 2, uncommitted: 1},
		"behind":             {head: behindHead, behind: 1},
		"detached":           {head: headIsRecorded},
		"vendor/my lib café": {head: headIsRecorded},
		"-dash":              {head: headIsRecorded},
	}

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates(paths)
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		if len(results) != len(paths) {
			t.Fatalf("batch read answered %d results for %d paths", len(results), len(paths))
		}
		for i, p := range paths {
			checkState(t, p, results[i].State, results[i].Err, want[p])
		}
		for _, p := range paths {
			s, err := r.SubmoduleStateOf(p)
			checkState(t, p, s, err, want[p])
		}
	})
}

// A path written with a trailing slash matches the index's gitlink and the
// submodule's top level identically to the plain path, including its
// recorded commit and behind/ahead counts.
func TestSubmoduleStatesTrailingSlash(t *testing.T) {
	f := newBatchFixture(t, "trailing-slash")
	f.addSubmodule(t, "lib")
	f.commit(t, "add lib")

	// Move lib one commit behind and one commit ahead (diverged).
	f.inSub(t, "lib", "checkout", "-q", "-b", "div", "HEAD~1")
	f.inSub(t, "lib", "commit", "-q", "--allow-empty", "-m", "div one")
	f.inSub(t, "lib", "commit", "-q", "--allow-empty", "-m", "div two")
	writeFile(t, filepath.Join(f.super, "lib"), "dirty.txt", "d\n")
	head := revParseIn(t, filepath.Join(f.super, "lib"), "HEAD")

	want := stateExpectation{head: head, behind: 1, ahead: 2, uncommitted: 1}
	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates([]string{"lib/"})
		if err != nil {
			t.Fatalf("batch read with trailing slash: %v", err)
		}
		checkState(t, "lib/", results[0].State, results[0].Err, want)
		s, err := r.SubmoduleStateOf("lib/")
		checkState(t, "lib/", s, err, want)
	})
}

// A submodule whose directory was never cloned is an empty directory of the
// superproject: no error, no Head, and the recorded commit still answers.
func TestSubmoduleStatesEmptyDirectory(t *testing.T) {
	f := newBatchFixture(t, "empty-dir")
	f.addSubmodule(t, "lib")
	f.commit(t, "add lib")

	// Deinitialize the clone: the working tree empties without an error.
	f.inSub(t, "lib", "rev-parse", "HEAD")
	gitRun(t, f.super, "submodule", "deinit", "-q", "-f", "--", "lib")

	want := stateExpectation{head: ""}
	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		checkState(t, "lib", results[0].State, results[0].Err, want)
		s, err := r.SubmoduleStateOf("lib")
		checkState(t, "lib", s, err, want)
	})
}

// An unborn HEAD inside the submodule — its branch never committed — reads
// as a submodule without a working tree, exactly as the single-path read
// decides: no Head, no error.
func TestSubmoduleStatesUnbornHead(t *testing.T) {
	f := newBatchFixture(t, "unborn")
	f.addSubmodule(t, "lib")
	f.commit(t, "add lib")

	// Point HEAD at a branch that does not exist: rev-parse --verify HEAD
	// fails, which is the unborn answer.
	f.inSub(t, "lib", "symbolic-ref", "HEAD", "refs/heads/never-born")
	f.inSub(t, "lib", "update-ref", "-d", "refs/heads/main")

	want := stateExpectation{head: ""}
	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		checkState(t, "lib", results[0].State, results[0].Err, want)
		s, err := r.SubmoduleStateOf("lib")
		checkState(t, "lib", s, err, want)
	})
}

// A gitlink conflict in the index — several stages under the one path —
// still reads the submodule's state: the first stage answers the recorded
// commit, exactly as the single-path read picks the first 160000 line.
func TestSubmoduleStatesGitlinkConflict(t *testing.T) {
	f := newBatchFixture(t, "conflict")
	f.addSubmodule(t, "lib")
	f.commit(t, "add lib")

	// Write the three conflict stages into the index directly: stage 1 the
	// base, 2 ours, 3 theirs — the source's commits stand in for all three.
	base := revParseIn(t, f.src, "HEAD~3")
	ours := revParseIn(t, f.src, "HEAD~1")
	theirs := revParseIn(t, f.src, "HEAD")
	info := fmt.Sprintf("0 0000000000000000000000000000000000000000\tlib\n160000 %s 1\tlib\n160000 %s 2\tlib\n160000 %s 3\tlib\n", base, ours, theirs)
	cmd := exec.Command("git", "-C", f.super, "update-index", "--index-info")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	cmd.Stdin = strings.NewReader(info)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("update-index --index-info: %v\n%s", err, out)
	}

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates([]string{"lib"})
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		res := results[0]
		if res.Err != nil {
			t.Fatalf("conflicted gitlink read: %v", res.Err)
		}
		if res.State.Recorded != base {
			t.Fatalf("Recorded = %q, want the first stage %q", res.State.Recorded, base)
		}
		if !res.State.CheckedOut() {
			t.Fatalf("state = %+v, want the submodule checked out", res.State)
		}
		s, err := r.SubmoduleStateOf("lib")
		if err != nil || s.Recorded != base {
			t.Fatalf("wrapper read of the conflicted gitlink = %+v %v, want Recorded %q", s, err, base)
		}
	})
}

// A path of .gitmodules the index does not record answers without an error:
// no Recorded, no Head — the reading of a submodule that was never staged.
func TestSubmoduleStatesPathNotInIndex(t *testing.T) {
	f := newBatchFixture(t, "not-in-index")
	f.addSubmodule(t, "lib")
	f.commit(t, "add lib")
	gitRun(t, f.super, "config", "--file", ".gitmodules", "submodule.ghost.path", "ghost")
	gitRun(t, f.super, "config", "--file", ".gitmodules", "submodule.ghost.url", f.src)

	want := stateExpectation{recordedEmpty: true, head: ""}
	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates([]string{"ghost", "lib"})
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		checkState(t, "ghost", results[0].State, results[0].Err, want)
		checkState(t, "lib", results[1].State, results[1].Err, stateExpectation{head: headIsRecorded})
		s, err := r.SubmoduleStateOf("ghost")
		checkState(t, "ghost", s, err, want)
	})
}

// A submodule whose .git file points at a git directory that does not exist
// fails its own result or reads as not checked out — the two answers the
// single-path read can give, depending on how far the probes get — while
// every other submodule of the batch reads correctly.
func TestSubmoduleStatesBrokenGitDir(t *testing.T) {
	f := newBatchFixture(t, "broken-gitdir")
	f.addSubmodule(t, "lib")
	f.addSubmodule(t, "fine")
	f.commit(t, "add submodules")

	// Point lib's gitfile at a directory that is not there.
	gitfile := filepath.Join(f.super, "lib", ".git")
	if err := os.WriteFile(gitfile, []byte("gitdir: /nonexistent-branchline-gitdir\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates([]string{"lib", "fine"})
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		if len(results) != 2 {
			t.Fatalf("batch read answered %d results, want 2", len(results))
		}
		// lib errors or reads as not checked out; never a checked-out state.
		if results[0].Err == nil && results[0].State.CheckedOut() {
			t.Fatalf("broken gitdir read as checked out: %+v", results[0].State)
		}
		checkState(t, "fine", results[1].State, results[1].Err, stateExpectation{head: headIsRecorded})

		// The wrapper agrees with the batch on both answers.
		s, sErr := r.SubmoduleStateOf("lib")
		if (sErr == nil) != (results[0].Err == nil) {
			t.Fatalf("wrapper error %v disagrees with batch error %v", sErr, results[0].Err)
		}
		if s != results[0].State {
			t.Fatalf("wrapper state %+v disagrees with batch state %+v", s, results[0].State)
		}
	})
}

// The output parsers never guess at a shifted record: a stream short of a
// field, a stream short of a whole record, a stream without its terminator,
// and a stream with bytes beyond the last record are all errors.
func TestSubmoduleStatesParseTruncated(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		out   string
	}{
		{"empty", 1, ""},
		{"unterminated", 1, "top\x00head\x00\x00\x00\x00\x00extra"},
		{"short of a field", 1, "top\x00head\x00\x00\x00"},
		{"short of a record", 2, "top\x00head\x00\x00\x00\x00\x00"},
		{"extra field after valid fields", 1, "top\x00head\x00\x00\x00\x00\x00extra\x00"},
		{"extra record after valid fields", 1, "top\x00head\x00\x00\x00\x00\x00\x00\x00\x00\x00"},
		{"corrupt local base64", 1, "top\x00head\x00%%%bad%%%\x00\x00\x00\x00"},
		{"corrupt worktree base64", 1, "top\x00head\x00\x00%%%bad%%%\x00\x00\x00"},
		{"corrupt global base64", 1, "top\x00head\x00\x00\x00%%%bad%%%\x00\x00"},
		{"corrupt system base64", 1, "top\x00head\x00\x00\x00\x00%%%bad%%%\x00"},
	} {
		// Each path of probe output is 4 fields plus the two inherited scope fields.
		if _, _, err := parseSubmoduleProbeOutput([]byte(tc.out), tc.count); err == nil {
			t.Errorf("probe parse accepted %q (%s)", tc.out, tc.name)
		}
	}
	// The well-formed probe answer of one path parses, including .ERR sentinels.
	good := "top\x00head\x00.ERR\x00\x00\x00.ERR\x00"
	probes, scopes, err := parseSubmoduleProbeOutput([]byte(good), 1)
	if err != nil {
		t.Fatalf("probe parse refused a well-formed answer: %v", err)
	}
	if !probes[0].localErr || probes[0].wtErr || scopes.globalErr || !scopes.systemErr {
		t.Fatalf("probe .ERR flags = %+v %+v, want localErr=true systemErr=true", probes[0], scopes)
	}

	for _, tc := range []struct {
		name  string
		count int
		out   string
	}{
		{"empty", 1, ""},
		{"unterminated", 1, "\x00\x00"},
		{"short of a field", 1, "\x00\x00"},
		{"short of a record", 2, "\x00\x00\x00"},
		{"extra field after valid fields", 1, "\x00\x00\x00extra\x00"},
		{"extra record after valid fields", 1, "\x00\x00\x00\x00\x00\x00"},
	} {
		if _, err := parseSubmoduleStateOutput([]byte(tc.out), tc.count); err == nil {
			t.Errorf("state parse accepted %q (%s)", tc.out, tc.name)
		}
	}
	if _, err := parseSubmoduleStateOutput([]byte("\x00\x00\x00"), 1); err != nil {
		t.Fatalf("state parse refused a well-formed answer: %v", err)
	}
	// Corrupt base64 in the status field is an error, not a wrong count.
	if _, err := parseSubmoduleStateOutput([]byte("\x00%%%invalid%%%\x00\x00"), 1); err == nil {
		t.Fatal("state parse accepted corrupt base64")
	}
}

// Several checked-out submodules read in exactly three git invocations: the
// one ls-files of the batch and the two scripts — independent of how many
// paths the batch holds. Six paths prove the invariance the same as fifty
// did, at a fraction of the fixture's cost.
func TestSubmoduleStatesCommandCount(t *testing.T) {
	f := newBatchFixture(t, "cmdcount")
	const count = 6
	var paths []string
	for i := 0; i < count; i++ {
		path := fmt.Sprintf("m%02d", i)
		f.addSubmodule(t, path)
		paths = append(paths, path)
	}
	f.commit(t, "add submodules")
	// Half of them one commit ahead, so rev-list runs for half the batch.
	for i := 0; i < count; i += 2 {
		f.inSub(t, fmt.Sprintf("m%02d", i), "commit", "-q", "--allow-empty", "-m", "ahead one")
	}

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		log := NewCommandLog()
		logged := r.WithCommandLog(log)
		results, err := logged.SubmoduleStates(paths)
		if err != nil {
			t.Fatalf("batch read: %v", err)
		}
		if len(results) != count {
			t.Fatalf("batch read answered %d results, want %d", len(results), count)
		}
		for i, res := range results {
			if res.Err != nil {
				t.Fatalf("%s: %v", paths[i], res.Err)
			}
			if i%2 == 0 && res.State.Ahead != 1 {
				t.Fatalf("%s: ahead = %d, want 1", paths[i], res.State.Ahead)
			}
			if i%2 == 1 && res.State.Ahead != 0 {
				t.Fatalf("%s: ahead = %d, want 0", paths[i], res.State.Ahead)
			}
		}
		// The script invocations are found by their alias argument: the log
		// truncates the giant script text, so the branchlinescript word after
		// it never survives into the record.
		records, dropped := log.Snapshot()
		if dropped != 0 {
			t.Fatalf("the command log dropped %d records", dropped)
		}
		var lsFiles, scripts int
		for _, rec := range records {
			if len(rec.Args) > 0 && rec.Args[0] == "ls-files" {
				lsFiles++
			}
			for _, arg := range rec.Args {
				if strings.HasPrefix(arg, "alias.branchlinescript=") {
					scripts++
					break
				}
			}
		}
		if lsFiles != 1 || scripts != 2 {
			commands := []string{}
			for _, rec := range records {
				joined := strings.Join(rec.Args, " ")
				if len(joined) > 80 {
					joined = joined[:80]
				}
				commands = append(commands, joined)
			}
			t.Fatalf("the batch ran %d ls-files and %d scripts, want 1 and 2 (3 total); commands: %q", lsFiles, scripts, commands)
		}
		if len(records) != 3 {
			t.Fatalf("the batch ran %d git invocations, want exactly 3", len(records))
		}
	})
}

// Submodule paths carrying shell metacharacters ($, single and double quotes,
// embedded newlines) stay strictly quoted in both batch scripts, and neither
// generated script ever contains '!' so csh/tcsh history expansion cannot
// corrupt it.
func TestSubmoduleStatesSpecialPathsAndNoHistoryExpansion(t *testing.T) {
	f := newBatchFixture(t, "special-paths")
	dollarMarker := filepath.Join(t.TempDir(), "should-not-exist")
	specialPaths := []string{
		"sub$HOME",
		"sub$(touch " + dollarMarker + ")",
		`sub'single"double`,
		"sub\nnewline",
	}
	for _, p := range specialPaths {
		dest := filepath.Join(f.super, p)
		gitRun(t, f.super, "clone", "-q", "--", f.src, dest)
		head := revParseIn(t, dest, "HEAD")
		gitRun(t, f.super, "update-index", "--add", "--cacheinfo", "160000,"+head+","+p)
	}
	gitRun(t, f.super, "commit", "-q", "-m", "add special-path submodules")
	// Add an ahead commit and an untracked file in each special path so both
	// rev-list and status exercise the shell quoting.
	heads := make(map[string]string, len(specialPaths))
	for _, p := range specialPaths {
		dir := filepath.Join(f.super, p)
		gitRun(t, dir, "commit", "-q", "--allow-empty", "-m", "ahead one")
		writeFile(t, dir, "u.txt", "untracked\n")
		heads[p] = revParseIn(t, dir, "HEAD")
	}

	probeScript := probeSubmoduleStatesScript(specialPaths)
	if strings.Contains(probeScript, "!") {
		t.Fatalf("probeSubmoduleStatesScript contains '!': %s", probeScript)
	}
	dummyResults := make([]SubmoduleStateResult, len(specialPaths))
	for i, p := range specialPaths {
		dummyResults[i] = SubmoduleStateResult{State: SubmoduleState{Path: p, Recorded: "0123456789012345678901234567890123456789", Head: heads[p]}}
	}
	stateScript := submoduleStatesScript(specialPaths, dummyResults, make([][]string, len(specialPaths)))
	if strings.Contains(stateScript, "!") {
		t.Fatalf("submoduleStatesScript contains '!': %s", stateScript)
	}

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		results, err := r.SubmoduleStates(specialPaths)
		if err != nil {
			t.Fatalf("batch read on special paths: %v", err)
		}
		if len(results) != len(specialPaths) {
			t.Fatalf("len(results) = %d, want %d", len(results), len(specialPaths))
		}
		for i, p := range specialPaths {
			checkState(t, p, results[i].State, results[i].Err, stateExpectation{
				head:        heads[p],
				ahead:       1,
				uncommitted: 1,
			})
		}
		if _, err := os.Stat(dollarMarker); err == nil {
			t.Fatal("command substitution in submodule path executed during batch read")
		}
	})
}

// Empty input runs zero git invocations and returns no results; inputs above
// fifty paths split into fixed batches of fifty (six git invocations for
// fifty-one paths) and return accurate states across batch boundaries.
func TestSubmoduleStatesEmptyAndMultiBatch(t *testing.T) {
	f := newBatchFixture(t, "empty-multi")
	subHead := revParseIn(t, f.src, "HEAD")
	var paths []string
	var gitmodules strings.Builder
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("m%02d", i)
		gitmodules.WriteString("[submodule \"" + name + "\"]\n\tpath = " + name + "\n\turl = " + f.src + "\n")
		gitRun(t, f.super, "update-index", "--add", "--cacheinfo", "160000,"+subHead+","+name)
		paths = append(paths, name)
	}
	// Fifty-first submodule is cloned and moved ahead with an untracked file.
	gitmodules.WriteString("[submodule \"m50\"]\n\tpath = m50\n\turl = " + f.src + "\n")
	gitRun(t, f.super, "clone", "-q", "--", f.src, filepath.Join(f.super, "m50"))
	gitRun(t, f.super, "update-index", "--add", "--cacheinfo", "160000,"+subHead+",m50")
	paths = append(paths, "m50")
	writeFile(t, f.super, ".gitmodules", gitmodules.String())
	f.commit(t, "add 51 submodules")
	f.inSub(t, "m50", "commit", "-q", "--allow-empty", "-m", "ahead one")
	writeFile(t, filepath.Join(f.super, "m50"), "u.txt", "dirty\n")
	m50Head := revParseIn(t, filepath.Join(f.super, "m50"), "HEAD")

	bothExecutors(t, f.super, func(t *testing.T, r *Repo) {
		emptyLog := NewCommandLog()
		emptyRes, err := r.WithCommandLog(emptyLog).SubmoduleStates(nil)
		if err != nil || len(emptyRes) != 0 {
			t.Fatalf("SubmoduleStates(nil) = %+v %v, want empty nil", emptyRes, err)
		}
		if recs, _ := emptyLog.Snapshot(); len(recs) != 0 {
			t.Fatalf("SubmoduleStates(nil) ran %d commands, want 0", len(recs))
		}

		multiLog := NewCommandLog()
		results, err := r.WithCommandLog(multiLog).SubmoduleStates(paths)
		if err != nil {
			t.Fatalf("SubmoduleStates(51): %v", err)
		}
		if len(results) != 51 {
			t.Fatalf("len(results) = %d, want 51", len(results))
		}
		for i := 0; i < 50; i++ {
			checkState(t, paths[i], results[i].State, results[i].Err, stateExpectation{head: ""})
		}
		checkState(t, "m50", results[50].State, results[50].Err, stateExpectation{
			head:        m50Head,
			ahead:       1,
			uncommitted: 1,
		})
		recs, dropped := multiLog.Snapshot()
		if dropped != 0 {
			t.Fatalf("command log dropped %d records", dropped)
		}
		if len(recs) != 6 {
			t.Fatalf("51 submodules ran %d git invocations, want exactly 6 (two batches of 3)", len(recs))
		}
	})
}
