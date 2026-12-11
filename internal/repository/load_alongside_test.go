package repository

// Load with StatusAlongside runs the status read in the fan-out instead of
// before it. These tests pin that the snapshot is the same either way, that
// the option really overlaps status with the other reads while its absence
// keeps status alone, that a failed status read stays the only error, and
// that the default order still asks a cold SSH connection's credential once.

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// bisectLoadRepo builds a local repository in the middle of a bisect, so the
// status state a load reports comes from the bisect read, not from status.
func bisectLoadRepo(t *testing.T) string {
	t.Helper()
	dir := initEmptyLoadRepo(t, "bisect")
	for _, msg := range []string{"one", "two", "three"} {
		writeLoadTestFile(t, dir, "a.txt", msg+"\n")
		loadTestGit(t, dir, "add", "a.txt")
		loadTestGit(t, dir, "commit", "-q", "-m", msg)
	}
	loadTestGit(t, dir, "bisect", "start", "HEAD", "HEAD~2")
	return dir
}

// TestLoadStatusAlongsideMatchesStatusFirst loads repositories of every shape
// both ways and checks the snapshots are equal field for field, including the
// bisect state the bisect read writes over the status state.
func TestLoadStatusAlongsideMatchesStatusFirst(t *testing.T) {
	for _, dir := range []string{pollFixtureRepo(t), initEmptyLoadRepo(t, "empty"), bisectLoadRepo(t)} {
		repo := localLoadRepo(dir)
		want, err := Load(repo, Options{})
		if err != nil {
			t.Fatalf("Load %s: %v", dir, err)
		}
		got, err := Load(repo, Options{StatusAlongside: true})
		if err != nil {
			t.Fatalf("Load alongside %s: %v", dir, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Load alongside differs in %s:\n got %+v\nwant %+v", dir, got, want)
		}
	}
	s, err := Load(localLoadRepo(bisectLoadRepo(t)), Options{StatusAlongside: true})
	if err != nil || !s.Bisecting || s.Status.State != "bisect" {
		t.Fatalf("bisecting repository: state %q, bisecting %v, err %v; want bisect", s.Status.State, s.Bisecting, err)
	}
}

// bisectingFixture reports a bisect in progress that its status read does
// not show, the way a status from before git reported bisects would.
type bisectingFixture struct{ readerFixture }

func (f *bisectingFixture) BisectProgress() (git.BisectProgress, bool, error) {
	return git.BisectProgress{Good: 1}, true, f.read("bisect")
}

// TestLoadBisectStateEitherWay checks the bisect read sets the status state
// whether status ran first or alongside it.
func TestLoadBisectStateEitherWay(t *testing.T) {
	for _, alongside := range []bool{false, true} {
		s, err := Load(&bisectingFixture{}, Options{StatusAlongside: alongside})
		if err != nil || s.Status.State != "bisect" || !s.Bisecting {
			t.Fatalf("alongside=%v: state %q, bisecting %v, err %v; want bisect", alongside, s.Status.State, s.Bisecting, err)
		}
	}
}

// statusSpan returns the span of the git status invocation itself.
func statusSpan(t *testing.T, spans []pollSpan) pollSpan {
	t.Helper()
	for _, sp := range spans {
		args := sp.args
		for len(args) >= 2 && (args[0] == "-c" || args[0] == "-C") {
			args = args[2:]
		}
		if len(args) > 0 && args[0] == "status" {
			return sp
		}
	}
	t.Fatalf("no git status among %v", spans)
	return pollSpan{}
}

// overlapping lists the invocations other than status that ran while status
// ran.
func overlapping(status pollSpan, spans []pollSpan) [][]string {
	var out [][]string
	for _, sp := range spans {
		if sp.start.Equal(status.start) && slices.Equal(sp.args, status.args) {
			continue
		}
		if sp.start.Before(status.end) && sp.end.After(status.start) {
			out = append(out, sp.args)
		}
	}
	return out
}

// TestLoadStatusAlongsideOverlaps delays every git invocation and checks the
// status read overlaps other reads only when the option is set.
func TestLoadStatusAlongsideOverlaps(t *testing.T) {
	dir := pollFixtureRepo(t)
	const delay = 200 * time.Millisecond
	for _, alongside := range []bool{false, true} {
		ex := &pollDelayExecutor{inner: &git.LocalExecutor{Dir: dir, NoGlobalConfig: true}, delay: delay}
		if _, err := Load(git.New(ex), Options{StatusAlongside: alongside}); err != nil {
			t.Fatalf("Load alongside=%v: %v", alongside, err)
		}
		ex.mu.Lock()
		spans := slices.Clone(ex.spans)
		ex.mu.Unlock()
		during := overlapping(statusSpan(t, spans), spans)
		switch {
		case alongside && len(during) < 3:
			t.Fatalf("with StatusAlongside only %d reads ran during status, want the fan-out: %v", len(during), during)
		case !alongside && len(during) > 0:
			t.Fatalf("without StatusAlongside these reads ran during status: %v", during)
		}
	}
}

// TestLoadStatusAlongsideStatusErrorWins fails the status read together with
// other reads and checks the load reports the status error alone, the same
// message the status-first load reports, with no partial snapshot.
func TestLoadStatusAlongsideStatusErrorWins(t *testing.T) {
	statusErr, refsErr := errors.New("not a repository"), errors.New("refs failed")
	for range 20 {
		f := &readerFixture{errors: map[string]error{"status": statusErr, "refs": refsErr, "history": refsErr}}
		s, err := Load(f, Options{StatusAlongside: true})
		if err == nil || err.Error() != "read status: not a repository" || errors.Is(err, refsErr) {
			t.Fatalf("Load = %v, want only the status error", err)
		}
		if !reflect.DeepEqual(s, Snapshot{}) {
			t.Fatalf("Load returned a partial snapshot: %+v", s)
		}
	}
}

// TestLoadColdSSHAsksPassphraseOnce loads over a cold loopback SSH connection
// with an encrypted key and the default options: status runs alone and opens
// the shared connection, so the fan-out reuses it and the passphrase is
// asked for once.
func TestLoadColdSSHAsksPassphraseOnce(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "load-cold")
	srv.RunGit(t, dir, "branch", "topic/one")
	key := srv.GenerateKey(t, "load-cold", "s3cret pass")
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

	s, err := Load(git.New(ex), Options{})
	if err != nil {
		t.Fatalf("Load over a cold connection: %v", err)
	}
	mu.Lock()
	prompts := slices.Clone(asked)
	mu.Unlock()
	if len(prompts) != 1 {
		t.Fatalf("a cold Load asked %d times, want once: %q", len(prompts), prompts)
	}
	if len(s.Refs.Branches) != 2 || len(s.Commits) == 0 {
		t.Fatalf("Load over SSH read an incomplete snapshot: %+v", s)
	}
}
