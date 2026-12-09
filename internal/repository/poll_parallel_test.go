package repository

// Poll reads status first, alone, and then references, stashes and remote
// URLs side by side. These tests pin that shape: the result equals the
// serial reading field for field, the status reads end before any later
// read starts, the later reads overlap, a failure keeps a fixed order, and
// a cold SSH connection asks for its credential once.

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// pollSerialReference is Poll as it read before its later reads ran in
// parallel: every read in turn, stopping at the first required failure.
// It is the oracle the parallel Poll must match exactly.
func pollSerialReference(r Reader, showIgnored bool) (State, error) {
	var s State
	var err error
	if s.Status, err = r.StatusOpts(showIgnored); err != nil {
		return State{}, err
	}
	if s.Refs, err = r.Refs(); err != nil {
		return State{}, err
	}
	if s.Stashes, err = r.Stashes(); err != nil {
		return State{}, err
	}
	s.RemoteURLs, s.Warnings = readURLs(r)
	return s, nil
}

// pollFixtureRepo builds a local repository with every shape Poll reports:
// two branches, remote branches of origin and of a remote whose name holds
// a slash, origin/HEAD, a lightweight and an annotated tag, a stash and an
// untracked file. The remotes fetch from the repository itself, so no push
// is needed.
func pollFixtureRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "poll")
	loadTestGit(t, filepath.Dir(dir), "init", "-q", "-b", "main", dir)
	loadTestGit(t, dir, "config", "commit.gpgsign", "false")
	loadTestGit(t, dir, "config", "tag.gpgsign", "false")
	writeLoadTestFile(t, dir, "a.txt", "one\n")
	loadTestGit(t, dir, "add", "a.txt")
	loadTestGit(t, dir, "commit", "-q", "-m", "base")
	loadTestGit(t, dir, "branch", "topic/one")
	loadTestGit(t, dir, "tag", "light")
	loadTestGit(t, dir, "tag", "-a", "ann", "-m", "annotated")
	loadTestGit(t, dir, "remote", "add", "origin", dir)
	loadTestGit(t, dir, "remote", "add", "team/x", dir)
	loadTestGit(t, dir, "fetch", "-q", "--no-tags", "origin")
	loadTestGit(t, dir, "fetch", "-q", "--no-tags", "team/x")
	loadTestGit(t, dir, "remote", "set-head", "origin", "main")
	writeLoadTestFile(t, dir, "a.txt", "one\nstashed\n")
	loadTestGit(t, dir, "stash", "push", "-q", "-m", "kept")
	writeLoadTestFile(t, dir, "untracked.txt", "new\n")
	return dir
}

// TestPollMatchesSerialReference checks the parallel Poll returns exactly
// what the serial reading returns, on a repository with every shape and on
// an empty one.
func TestPollMatchesSerialReference(t *testing.T) {
	full := pollFixtureRepo(t)
	empty := initEmptyLoadRepo(t, "poll-empty")
	for _, dir := range []string{full, empty} {
		repo := localLoadRepo(dir)
		got, err := Poll(repo, false)
		if err != nil {
			t.Fatalf("Poll %s: %v", dir, err)
		}
		want, err := pollSerialReference(repo, false)
		if err != nil {
			t.Fatalf("serial reference %s: %v", dir, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Poll differs from the serial reading in %s:\n got %+v\nwant %+v", dir, got, want)
		}
	}
	s, _ := Poll(localLoadRepo(full), false)
	if len(s.Refs.Remote) < 2 || len(s.Refs.Tags) != 2 || len(s.Stashes) != 1 || len(s.RemoteURLs) != 2 || s.Refs.Default != "main" {
		t.Fatalf("fixture lost a shape: %+v", s)
	}
}

// TestPollErrorOrderRefsBeforeStashes checks a Poll whose reference and
// stash reads both fail reports the reference error, and one whose stash
// read alone fails reports that, with no partial state either way.
func TestPollErrorOrderRefsBeforeStashes(t *testing.T) {
	refsErr, stashErr := errors.New("refs failed"), errors.New("stashes failed")
	for _, tc := range []struct {
		fail map[string]error
		want error
	}{
		{map[string]error{"refs": refsErr, "stashes": stashErr}, refsErr},
		{map[string]error{"stashes": stashErr}, stashErr},
		{map[string]error{"stashes": stashErr, "urls": errors.New("optional")}, stashErr},
	} {
		for range 20 {
			f := &readerFixture{errors: tc.fail}
			s, err := Poll(f, false)
			if err != tc.want || !reflect.DeepEqual(s, State{}) {
				t.Fatalf("errors %v: Poll = %+v, %v; want zero state and %v", tc.fail, s, err, tc.want)
			}
		}
	}
}

// pollSpan is one git invocation seen by pollDelayExecutor: its arguments
// and when it started and ended.
type pollSpan struct {
	args       []string
	start, end time.Time
}

// pollDelayExecutor delays every invocation by delay before running it, so
// the order and overlap of the reads show on the clock, and records each
// invocation's span. It wraps a local executor only: a wrapper would lose
// the askpass binding a credential flow needs.
type pollDelayExecutor struct {
	inner git.Executor
	delay time.Duration
	mu    sync.Mutex
	spans []pollSpan
}

func (e *pollDelayExecutor) Describe() string { return e.inner.Describe() }

func (e *pollDelayExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	start := time.Now()
	time.Sleep(e.delay)
	out, err := e.inner.Run(ctx, stdin, args...)
	e.mu.Lock()
	e.spans = append(e.spans, pollSpan{args: slices.Clone(args), start: start, end: time.Now()})
	e.mu.Unlock()
	return out, err
}

// pollLateRead reports whether args is one of the reads Poll makes after
// status: the reference scans, the stash list and the remote reads.
func pollLateRead(args []string) bool {
	for len(args) >= 2 && (args[0] == "-c" || args[0] == "-C") {
		args = args[2:]
	}
	return len(args) > 0 && slices.Contains([]string{"for-each-ref", "symbolic-ref", "stash", "remote"}, args[0])
}

// maxOverlap is the largest number of spans running at one moment.
func maxOverlap(spans []pollSpan) int {
	best := 0
	for _, s := range spans {
		n := 0
		for _, o := range spans {
			if !o.start.After(s.start) && o.end.After(s.start) {
				n++
			}
		}
		best = max(best, n)
	}
	return best
}

// TestPollStatusFirstThenParallel delays every git invocation and checks
// Poll still runs every read, runs the status reads to the end before any
// later read starts, overlaps the later reads, and so finishes within the
// status reads plus the longest later chain instead of the sum of all.
func TestPollStatusFirstThenParallel(t *testing.T) {
	dir := pollFixtureRepo(t)
	const delay = 300 * time.Millisecond
	ex := &pollDelayExecutor{inner: &git.LocalExecutor{Dir: dir, NoGlobalConfig: true}, delay: delay}
	begin := time.Now()
	s, err := Poll(git.New(ex), false)
	wall := time.Since(begin)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if len(s.RemoteURLs) != 2 || len(s.Stashes) != 1 {
		t.Fatalf("Poll read an incomplete state: %+v", s)
	}
	ex.mu.Lock()
	spans := slices.Clone(ex.spans)
	ex.mu.Unlock()
	var early, late []pollSpan
	for _, sp := range spans {
		if pollLateRead(sp.args) {
			late = append(late, sp)
		} else {
			early = append(early, sp)
		}
	}
	// Status reads its filter configuration and itself; the later reads are
	// two scans, remote and symbolic-ref for Refs, the stash list, and
	// remote plus one get-url per remote for the URLs.
	if len(early) < 2 || len(late) != 8 {
		t.Fatalf("Poll ran %d status and %d later commands, want at least 2 and 8: %v", len(early), len(late), spans)
	}
	for _, e := range early {
		for _, l := range late {
			if l.start.Before(e.end) {
				t.Fatalf("git %v started before status read git %v ended", l.args, e.args)
			}
		}
	}
	if n := maxOverlap(late); n < 3 {
		t.Fatalf("at most %d later reads ran at once, want 3 (references, stashes, URLs)", n)
	}
	// The longest later chain is three invocations: remote, then the get-url
	// of each remote, one after the other. Running the later reads one after
	// another needs at least the references chain plus the stash list plus
	// the URL chain: two more delays than the limit allows.
	limit := time.Duration(len(early)+3+2) * delay
	if wall >= limit {
		t.Fatalf("Poll took %v, want under %v (status reads %d, later reads %d)", wall, limit, len(early), len(late))
	}
}

// TestPollColdSSHAsksPassphraseOnce polls over a cold loopback SSH
// connection with an encrypted key: status runs alone and opens the shared
// connection, so the parallel reads after it reuse it and the passphrase is
// asked for once. The result also matches the serial reading over SSH.
func TestPollColdSSHAsksPassphraseOnce(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "poll-cold")
	srv.RunGit(t, dir, "branch", "topic/one")
	srv.RunGit(t, dir, "tag", "light")
	srv.RunGit(t, dir, "remote", "add", "origin", dir)
	srv.RunGit(t, dir, "fetch", "-q", "--no-tags", "origin")
	key := srv.GenerateKey(t, "poll-cold", "s3cret pass")
	ex := srv.Executor(t, dir)
	ex.Identity = key
	var mu sync.Mutex
	var asked []string
	ex.AskPass = git.NewAskPass(func(prompt string) (string, bool) {
		mu.Lock()
		defer mu.Unlock()
		asked = append(asked, prompt)
		return "s3cret pass", true
	})
	defer ex.AskPass.Close()
	repo := git.New(ex)

	got, err := Poll(repo, false)
	if err != nil {
		t.Fatalf("Poll over a cold connection: %v", err)
	}
	mu.Lock()
	prompts := slices.Clone(asked)
	mu.Unlock()
	if len(prompts) != 1 {
		t.Fatalf("a cold Poll asked %d times, want once: %q", len(prompts), prompts)
	}
	want, err := pollSerialReference(repo, false)
	if err != nil {
		t.Fatalf("serial reference over SSH: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Poll over SSH differs from the serial reading:\n got %+v\nwant %+v", got, want)
	}
	if len(got.Refs.Remote) == 0 || len(got.Refs.Tags) != 1 || got.RemoteURLs["origin"] == "" {
		t.Fatalf("fixture lost a shape: %+v", got)
	}
}
