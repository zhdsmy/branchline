package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// fullFileSearchGate holds the full file search — the git log of a glob
// pathspec — until the test releases it, so the test can look at the
// window between the quick answer and the full one. Only the first such
// log waits; it returns fail instead of running when fail is set, and
// records whether its search was canceled while it waited.
type fullFileSearchGate struct {
	real    git.Executor
	release chan struct{}
	fail    error

	mu       sync.Mutex
	held     bool
	canceled bool
}

func (g *fullFileSearchGate) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "log" && slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, ":(glob") }) {
		g.mu.Lock()
		first := !g.held
		g.held = true
		g.mu.Unlock()
		if first {
			select {
			case <-g.release:
			case <-ctx.Done():
				g.mu.Lock()
				g.canceled = true
				g.mu.Unlock()
				return nil, ctx.Err()
			}
			if g.fail != nil {
				return nil, g.fail
			}
		}
	}
	return g.real.Run(ctx, stdin, args...)
}

func (g *fullFileSearchGate) Describe() string { return g.real.Describe() }

func (g *fullFileSearchGate) wasCanceled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.canceled
}

// quickSearchRepo is a history where the newest commit touching a file
// named for "needle" changed a file deleted since: the quick answer, from
// the current files, starts one commit later than the full one.
func quickSearchRepo(t *testing.T) (repo *gitRepoFixture, addA, editA, delOld string) {
	t.Helper()
	repo = newGitRepo(t, "search-quick")
	addA = repo.CommitFile("src/needle_a.txt", "a\n", "add needle a")
	repo.CommitFile("old_needle.txt", "old\n", "add old needle")
	editA = repo.CommitFile("src/needle_a.txt", "a2\n", "edit needle a")
	repo.Git("rm", "-q", "old_needle.txt")
	repo.Git("commit", "-q", "-m", "delete old needle")
	delOld = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return repo, addA, editA, delOld
}

// openGatedFileSearch opens the History search of repo with the full file
// search held by gate, chooses the File field and submits query, then runs
// the first answer posted — the quick one — and renders it.
func openGatedFileSearch(t *testing.T, repo *gitRepoFixture, gate *fullFileSearchGate, query string, pageSize int) (*testHarness, *searchUIState) {
	t.Helper()
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		base := git.New(meta.Executor())
		gate.real = base.Exec
		return base.WithExecutor(gate)
	}
	t.Cleanup(func() {
		select {
		case <-gate.release:
		default:
			close(gate.release)
		}
	})
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)
	st := searchState(h)
	st.pageSize = pageSize
	if err := h.ui.Click("File"); err != nil {
		t.Fatalf("click File segment: %v", err)
	}
	h.ui.Frame()
	typeSearchQuery(t, h, query)
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.queue.RunNext(t)
	h.ui.Frame()
	return h, st
}

// A file search shows the commits of the files as they are named now while
// the walk of the whole history still runs: the count line says so and
// More Results waits for the full answer. The full answer then replaces the
// list and keeps the result the user chose, with its detail.
func TestCommitSearchFileQuickAnswerFirst(t *testing.T) {
	repo, addA, editA, delOld := quickSearchRepo(t)
	gate := &fullFileSearchGate{release: make(chan struct{})}
	h, st := openGatedFileSearch(t, repo, gate, "needle", 0)

	if !st.searching {
		t.Fatal("search finished while the full walk is held")
	}
	if got := searchResultSubjects(st); !slices.Equal(got, []string{"edit needle a", "add needle a"}) {
		t.Fatalf("quick results = %q, want the commits of src/needle_a.txt", got)
	}
	if st.selHash != editA || st.listSel != 0 {
		t.Fatalf("quick selection = %s at %d, want the first quick result", st.selHash, st.listSel)
	}
	if !h.ui.HasText("2 results from current files · Searching all history…") {
		t.Fatalf("missing partial count line; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Searching…") {
		t.Fatalf("the Searching placeholder still covers the quick results; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "More Results"); ok {
		t.Fatal("More Results offered before the full search finished")
	}

	if err := h.ui.Click(searchRowLabel(addA, "add needle a")); err != nil {
		t.Fatalf("click quick result: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if st.selHash != addA {
		t.Fatalf("selection after click = %s, want %s", st.selHash, addA)
	}

	close(gate.release)
	h.drain()
	if st.searching || st.err != nil {
		t.Fatalf("after the full search: searching=%v err=%v", st.searching, st.err)
	}
	want := []string{"delete old needle", "edit needle a", "add old needle", "add needle a"}
	if got := searchResultSubjects(st); !slices.Equal(got, want) {
		t.Fatalf("full results = %q, want %q", got, want)
	}
	if st.results[0].Hash != delOld {
		t.Fatalf("first full result = %s, want the deletion %s", st.results[0].Hash, delOld)
	}
	if st.selHash != addA || st.listSel != 3 || st.commit.Hash != addA {
		t.Fatalf("selection after the full answer = %s at %d (commit %s), want %s at 3", st.selHash, st.listSel, st.commit.Hash, addA)
	}
	if st.detailLoading || st.detailErr != nil || st.detail.Hash != addA {
		t.Fatalf("detail after the full answer: loading=%v err=%v hash=%s", st.detailLoading, st.detailErr, st.detail.Hash)
	}
	if !h.ui.HasText("4 results") || h.ui.HasText("Searching all history…") {
		t.Fatalf("count line after the full answer; texts=%q", h.ui.Texts())
	}
}

// A chosen quick result the full answer does not hold — here it falls past
// the first page — gives way to the first full result, and More Results
// appears once the full answer says more pages exist.
func TestCommitSearchFileQuickSelectionGone(t *testing.T) {
	repo, addA, _, delOld := quickSearchRepo(t)
	gate := &fullFileSearchGate{release: make(chan struct{})}
	h, st := openGatedFileSearch(t, repo, gate, "needle", 2)

	if got := searchResultSubjects(st); !slices.Equal(got, []string{"edit needle a", "add needle a"}) {
		t.Fatalf("quick results = %q", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "More Results"); ok {
		t.Fatal("More Results offered for a full quick page before the full search finished")
	}
	if err := h.ui.Click(searchRowLabel(addA, "add needle a")); err != nil {
		t.Fatalf("click quick result: %v", err)
	}
	h.ui.Frame()

	close(gate.release)
	h.drain()
	if got := searchResultSubjects(st); !slices.Equal(got, []string{"delete old needle", "edit needle a"}) {
		t.Fatalf("full first page = %q", got)
	}
	if st.selHash != delOld || st.listSel != 0 || st.detail.Hash != delOld {
		t.Fatalf("selection = %s at %d (detail %s), want the first full result %s", st.selHash, st.listSel, st.detail.Hash, delOld)
	}
	if !st.more || !h.ui.HasText("First 2 results") {
		t.Fatalf("more=%v after a full first page; texts=%q", st.more, h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "More Results"); !ok {
		t.Fatal("More Results missing after the full answer")
	}
}

// When the full search fails, the failure replaces the quick answer: no
// stale result stays chosen behind the error.
func TestCommitSearchFileQuickThenFailure(t *testing.T) {
	repo, _, _, _ := quickSearchRepo(t)
	gate := &fullFileSearchGate{release: make(chan struct{}), fail: errors.New("walk broke")}
	h, st := openGatedFileSearch(t, repo, gate, "needle", 0)
	if len(st.results) != 2 {
		t.Fatalf("quick results = %q", searchResultSubjects(st))
	}

	close(gate.release)
	h.drain()
	if st.err == nil || st.searching {
		t.Fatalf("err=%v searching=%v, want the failure", st.err, st.searching)
	}
	if len(st.results) != 0 || st.selHash != "" || st.listSel != -1 {
		t.Fatalf("after the failure: %d results, selection %q at %d", len(st.results), st.selHash, st.listSel)
	}
	if !h.ui.HasText("Failed to search commits") {
		t.Fatalf("failure view missing; texts=%q", h.ui.Texts())
	}
}

// A new search while the full walk of a file search runs cancels that walk:
// its answer never lands over the new one.
func TestCommitSearchFileQuickNewSearchCancels(t *testing.T) {
	repo, _, _, _ := quickSearchRepo(t)
	gate := &fullFileSearchGate{release: make(chan struct{})}
	h, st := openGatedFileSearch(t, repo, gate, "needle", 0)

	submitSearchQuery(t, h, "old_needle")
	if !gate.wasCanceled() {
		t.Fatal("the held full walk of the first search was not canceled")
	}
	if got := searchResultSubjects(st); !slices.Equal(got, []string{"delete old needle", "add old needle"}) {
		t.Fatalf("results = %q, want the second search's", got)
	}
	if st.searching {
		t.Fatal("still searching after the second search finished")
	}
}
