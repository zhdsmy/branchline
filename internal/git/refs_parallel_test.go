package git

// Refs runs its branch scan alone and then the tag scan, git remote and the
// origin/HEAD read side by side. These tests pin that shape: the result
// equals the serial reading field for field, the first scan ends before any
// other read starts, the others overlap, and a cold SSH connection asks for
// its credential once.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// refsSerialReference is Refs as it read before its later reads ran in
// parallel: the branch scan, the tag scan, git remote and the origin/HEAD
// read one after another. It is the oracle the parallel Refs must match.
func refsSerialReference(r *Repo) (Refs, error) {
	out, err := r.run(quick, "for-each-ref", "--format="+refFormatBranches, "refs/heads", "refs/remotes")
	if err != nil {
		return Refs{}, err
	}
	tags, err := r.run(quick, "for-each-ref", "--format="+refFormatTags, "refs/tags")
	if err != nil {
		return Refs{}, err
	}
	if len(out) > 0 && len(tags) > 0 && out[len(out)-1] != '\n' {
		out = append(out, '\n')
	}
	refs := ParseRefs(append(out, tags...))
	var configured []string
	if out, err := r.run(quick, "remote"); err == nil {
		configured = strings.Fields(string(out))
	}
	for i := range refs.Remote {
		if remote, _, ok := SplitRemoteName(refs.Remote[i].Name, configured); ok {
			refs.Remote[i].Remote = remote
		}
	}
	var remotes []string
	have := map[string]bool{}
	for _, b := range refs.Remote {
		if !have[b.Remote] {
			have[b.Remote] = true
			remotes = append(remotes, b.Remote)
		}
	}
	for _, n := range configured {
		if !have[n] {
			have[n] = true
			remotes = append(remotes, n)
		}
	}
	refs.Remotes = remotes
	if name := r.originDefault(); name != "" {
		refs.Default = name
	}
	return refs, nil
}

// refsParallelRepo extends testRepo with every reference shape Refs reads:
// remote branches of origin and of a remote whose name holds a slash (both
// fetched from the repository itself), origin/HEAD, a lightweight tag, an
// annotated tag, a tag of a tag, and a remote nothing was fetched from.
func refsParallelRepo(t *testing.T) string {
	t.Helper()
	dir := testRepo(t)
	gitRun(t, dir, "config", "tag.gpgsign", "false")
	gitRun(t, dir, "config", "advice.nestedTag", "false")
	gitRun(t, dir, "tag", "light")
	gitRun(t, dir, "tag", "-a", "ann", "-m", "annotated", "feature/x")
	gitRun(t, dir, "tag", "-a", "annmeta", "-m", "tag of a tag", "ann")
	gitRun(t, dir, "remote", "add", "origin", dir)
	gitRun(t, dir, "remote", "add", "team/x", dir)
	gitRun(t, dir, "fetch", "-q", "--no-tags", "origin")
	gitRun(t, dir, "fetch", "-q", "--no-tags", "team/x")
	gitRun(t, dir, "remote", "set-head", "origin", "main")
	gitRun(t, dir, "remote", "add", "spare", filepath.Join(t.TempDir(), "none.git"))
	return dir
}

// TestRefsParallelMatchesSerialReference checks Refs returns exactly what
// the serial reading returns, attached and detached, and on an empty
// repository.
func TestRefsParallelMatchesSerialReference(t *testing.T) {
	dir := refsParallelRepo(t)
	empty := t.TempDir()
	gitRun(t, empty, "init", "-q", "-b", "main")
	check := func(dir, what string) Refs {
		t.Helper()
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		got, err := r.Refs()
		if err != nil {
			t.Fatalf("Refs %s: %v", what, err)
		}
		want, err := refsSerialReference(r)
		if err != nil {
			t.Fatalf("serial reference %s: %v", what, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Refs %s differs from the serial reading:\n got %+v\nwant %+v", what, got, want)
		}
		return got
	}
	got := check(dir, "attached")
	if len(got.Remote) < 4 || len(got.Tags) != 4 || got.Default != "main" || !slices.Contains(got.Remotes, "team/x") || !slices.Contains(got.Remotes, "spare") {
		t.Fatalf("fixture lost a shape: %+v", got)
	}
	gitRun(t, dir, "checkout", "-q", "--detach")
	check(dir, "detached")
	check(empty, "empty")
}

// refsSpan is one git invocation seen by refsDelayExecutor.
type refsSpan struct {
	args       []string
	start, end time.Time
}

// refsDelayExecutor delays every invocation before running it, so the order
// and overlap of the reads show on the clock, and records each invocation's
// span. It wraps a local executor only: a wrapper would lose the askpass
// binding a credential flow needs.
type refsDelayExecutor struct {
	inner Executor
	delay time.Duration
	mu    sync.Mutex
	spans []refsSpan
}

func (e *refsDelayExecutor) Describe() string { return e.inner.Describe() }

func (e *refsDelayExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	start := time.Now()
	time.Sleep(e.delay)
	out, err := e.inner.Run(ctx, stdin, args...)
	e.mu.Lock()
	e.spans = append(e.spans, refsSpan{args: slices.Clone(args), start: start, end: time.Now()})
	e.mu.Unlock()
	return out, err
}

// TestRefsFirstScanAloneThenParallel delays every git invocation and checks
// Refs runs its four reads, the branch scan to the end before any other
// starts, then the other three at once, finishing in about two delays where
// the serial reading needs four.
func TestRefsFirstScanAloneThenParallel(t *testing.T) {
	dir := refsParallelRepo(t)
	const delay = 300 * time.Millisecond
	ex := &refsDelayExecutor{inner: &LocalExecutor{Dir: dir, NoGlobalConfig: true}, delay: delay}
	begin := time.Now()
	refs, err := New(ex).Refs()
	wall := time.Since(begin)
	if err != nil {
		t.Fatalf("Refs: %v", err)
	}
	if len(refs.Tags) != 4 || refs.Default != "main" {
		t.Fatalf("Refs read an incomplete result: %+v", refs)
	}
	ex.mu.Lock()
	spans := slices.Clone(ex.spans)
	ex.mu.Unlock()
	if len(spans) != 4 {
		t.Fatalf("Refs ran %d commands, want 4: %v", len(spans), spans)
	}
	first := slices.IndexFunc(spans, func(s refsSpan) bool {
		return s.args[0] == "for-each-ref" && slices.Contains(s.args, "refs/heads")
	})
	if first < 0 {
		t.Fatalf("no branch scan among %v", spans)
	}
	var rest []refsSpan
	for i, s := range spans {
		if i == first {
			continue
		}
		if s.start.Before(spans[first].end) {
			t.Fatalf("git %v started before the branch scan ended", s.args)
		}
		rest = append(rest, s)
	}
	latestStart, earliestEnd := rest[0].start, rest[0].end
	for _, s := range rest[1:] {
		if s.start.After(latestStart) {
			latestStart = s.start
		}
		if s.end.Before(earliestEnd) {
			earliestEnd = s.end
		}
	}
	if !latestStart.Before(earliestEnd) {
		t.Fatalf("the three reads after the branch scan did not all run at once: %v", rest)
	}
	if limit := 3*delay + delay/2; wall >= limit {
		t.Fatalf("Refs took %v, want under %v (a serial Refs needs at least %v)", wall, limit, 4*delay)
	}
}

// TestRefsColdSSHAsksPassphraseOnce reads the references over a cold SSH
// connection with an encrypted key: the branch scan runs alone and opens the
// shared connection, so the three reads after it reuse it and the
// passphrase is asked for once.
func TestRefsColdSSHAsksPassphraseOnce(t *testing.T) {
	isolateCredentials(t)
	srv := startSSHD(t)
	key := filepath.Join(srv.dir, "locked")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-C", "branchline-test", "-N", "s3cret pass", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v %s", err, out)
	}
	srvAuthorize(t, srv, key+".pub")
	dir := refsParallelRepo(t)
	ex := srv.executor(t, dir)
	ex.Identity = key
	r := &recorder{}
	ex.AskPass = NewAskPass(r.prompt)
	defer ex.AskPass.Close()
	repo := New(ex)

	got, err := repo.Refs()
	if err != nil {
		t.Fatalf("Refs over a cold connection: %v", err)
	}
	r.mu.Lock()
	asked := slices.Clone(r.asked)
	r.mu.Unlock()
	if len(asked) != 1 || !strings.Contains(asked[0], "passphrase") {
		t.Fatalf("a cold Refs asked %d times, want once for the passphrase: %q", len(asked), asked)
	}
	want, err := refsSerialReference(repo)
	if err != nil {
		t.Fatalf("serial reference over SSH: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Refs over SSH differs from the serial reading:\n got %+v\nwant %+v", got, want)
	}
}

// srvAuthorize lets the public key at pubPath log in to srv.
func srvAuthorize(t *testing.T, srv *sshServer, pubPath string) {
	t.Helper()
	pub, err := os.ReadFile(pubPath)
	must(t, err)
	f, err := os.OpenFile(filepath.Join(srv.dir, "authorized_keys"), os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = f.Write(pub)
	must(t, err)
	must(t, f.Close())
}
