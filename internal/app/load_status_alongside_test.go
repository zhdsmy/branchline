package app

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// loadSpan is one git invocation seen by loadSpanExecutor: its subcommand
// and when it started and ended.
type loadSpan struct {
	sub        string
	args       []string
	start, end time.Time
}

// loadSpanExecutor delays every invocation so the order of the reads shows
// on the clock, and records each invocation's span.
type loadSpanExecutor struct {
	inner git.Executor
	delay time.Duration
	mu    sync.Mutex
	spans []loadSpan
}

func (e *loadSpanExecutor) Describe() string { return e.inner.Describe() }

func (e *loadSpanExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	start := time.Now()
	time.Sleep(e.delay)
	out, err := e.inner.Run(ctx, stdin, args...)
	sub := args
	for len(sub) >= 2 && (sub[0] == "-c" || sub[0] == "-C") {
		sub = sub[2:]
	}
	name := ""
	if len(sub) > 0 {
		name = sub[0]
	}
	e.mu.Lock()
	e.spans = append(e.spans, loadSpan{sub: name, args: slices.Clone(args), start: start, end: time.Now()})
	e.mu.Unlock()
	return out, err
}

// TestRepositoryLoadStatusAlongsideLocalOnly opens the same repository as a
// local and as an SSH entry and checks only the local load reads history
// while status still runs: an SSH load keeps status first, because it opens
// the shared connection the other reads reuse.
func TestRepositoryLoadStatusAlongsideLocalOnly(t *testing.T) {
	repo := newGitRepo(t, "alongside")
	repo.CommitFile("a.txt", "one\n", "first")
	for _, kind := range []store.Kind{store.Local, store.SSH} {
		h := newTestApp(t)
		rec := &loadSpanExecutor{inner: &git.LocalExecutor{Dir: repo.dir, NoGlobalConfig: true}, delay: 150 * time.Millisecond}
		h.app.openRepoFn = func(store.Repo) *git.Repo { return git.New(rec) }
		meta := store.Repo{Kind: kind, Name: "alongside", Path: repo.dir}
		if kind == store.SSH {
			meta.Host = "devbox.invalid"
		}
		h.openRepo(meta)
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("%s load: %v", kind, err)
		}
		rec.mu.Lock()
		spans := slices.Clone(rec.spans)
		rec.mu.Unlock()
		status := slices.IndexFunc(spans, func(s loadSpan) bool { return s.sub == "status" })
		history := slices.IndexFunc(spans, func(s loadSpan) bool { return s.sub == "log" })
		if status < 0 || history < 0 {
			t.Fatalf("%s load ran no status or no log: %+v", kind, spans)
		}
		during := spans[history].start.Before(spans[status].end)
		if during != (kind == store.Local) {
			t.Fatalf("%s load: history read started during status = %v, want %v\nspans %+v", kind, during, kind == store.Local, spans)
		}
	}
}
