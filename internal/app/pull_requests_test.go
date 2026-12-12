package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/github"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/store"
)

// prFetches is a test pull request fetch: answer says what each read of an
// owner/repo returns, calls records every read with its token, and a
// non-nil gate holds each read until the test sends on it.
type prFetches struct {
	mu     sync.Mutex
	calls  []prFetchCall
	answer func(ownerRepo string) ([]github.PullRequest, error)
	gate   chan struct{}
}

type prFetchCall struct{ ownerRepo, token string }

// installPullRequestsFetch makes the window read pull requests through f.
func installPullRequestsFetch(h *testHarness, f *prFetches) *prFetches {
	pullRequestsServiceOf(h.app).fetch = func(ctx context.Context, ownerRepo, token string) ([]github.PullRequest, error) {
		f.mu.Lock()
		f.calls = append(f.calls, prFetchCall{ownerRepo, token})
		gate, answer := f.gate, f.answer
		f.mu.Unlock()
		if gate != nil {
			<-gate
		}
		return answer(ownerRepo)
	}
	return f
}

func (f *prFetches) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *prFetches) last() prFetchCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

// fixedPulls answers every read with pulls.
func fixedPulls(pulls ...github.PullRequest) *prFetches {
	return &prFetches{answer: func(string) ([]github.PullRequest, error) { return pulls, nil }}
}

// The two pull requests of prFixture: #5 from the repository's own branch
// feature, #7 from a fork, its head at refs/pull/7/head.
var (
	prSame = github.PullRequest{Number: 5, Title: "Add the feature", Author: "carol", Head: "feature", HeadRepo: "octo/demo", Base: "main"}
	prFork = github.PullRequest{Number: 7, Title: "Fix from a fork", Author: "alice", Draft: true, Head: "main", HeadRepo: "alice/demo", Base: "main"}
)

// prFixture is a repository whose origin says git@github.com:octo/demo.git
// while its fetches reach a local bare repository through a fake ssh. The
// bare repository holds branch feature — moved on after the repository's
// own fetch, so only a new fetch brings its head — and the fork's pull
// request at refs/pull/7/head, both taken by fetching from a
// contributor's repository, the way GitHub keeps them.
type prFixture struct {
	repo        *gitRepoFixture
	bare        string
	featureHead string
	forkHead    string
}

func newPRFixture(t *testing.T, name string) *prFixture {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bare := newBareRemote(t, repo, name+"-bare")
	contrib := newGitRepo(t, name+"-contrib")
	contrib.Git("fetch", "-q", bare, "main")
	contrib.Git("reset", "-q", "--hard", "FETCH_HEAD")
	contrib.Git("checkout", "-q", "-b", "feature")
	contrib.CommitFile("feature.txt", "feature\n", "Add the feature")
	contrib.Git("checkout", "-q", "-b", "forkwork", "main")
	forkHead := contrib.CommitFile("fork.txt", "fork\n", "Fix from a fork")
	runGitCommand(t, bare, "fetch", "-q", contrib.Path(), "feature:refs/heads/feature", "forkwork:refs/pull/7/head")

	script := filepath.Join(t.TempDir(), "fake-ssh")
	body := "#!/bin/sh\nexec " + git.ShellQuote(gitPath) + " upload-pack " + git.ShellQuote(bare) + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	repo.Git("remote", "add", "origin", "git@github.com:octo/demo.git")
	repo.Git("config", "core.sshCommand", git.ShellQuote(script))
	repo.Git("config", "ssh.variant", "simple")
	repo.Git("fetch", "-q", "origin")

	contrib.Git("checkout", "-q", "feature")
	featureHead := contrib.CommitFile("feature.txt", "feature two\n", "Finish the feature")
	runGitCommand(t, bare, "fetch", "-q", contrib.Path(), "feature:refs/heads/feature")
	return &prFixture{repo: repo, bare: bare, featureHead: featureHead, forkHead: forkHead}
}

// openPRFixture opens the fixture with the pull request fetch f installed
// and drains the load and the first read.
func openPRFixture(t *testing.T, fx *prFixture, f *prFetches) *testHarness {
	t.Helper()
	h := newTestApp(t)
	installPullRequestsFetch(h, f)
	h.openRepo(fx.repo.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("load: %v", err)
	}
	h.drain()
	return h
}

// prSectionRows lists the Pull Requests section's rows of the row table
// after its header — a pull request row as its accessible name, any other
// row as its text — nil when the section does not show.
func prSectionRows(h *testHarness) []string {
	var out []string
	in := false
	for _, entry := range h.app.refsView.sidebarRows.rows {
		switch {
		case entry.kind == sidebarRowSection:
			in = entry.title == "Pull Requests"
			if in {
				out = []string{}
			}
		case !in:
		case entry.kind == sidebarRowPullRequest:
			out = append(out, entry.label)
		default:
			out = append(out, entry.text)
		}
	}
	return out
}

// prRowDescribed reports whether an element named name carries desc as its
// accessibility description, the text its tooltip shows.
func prRowDescribed(h *testHarness, name, desc string) bool {
	for _, n := range h.ui.AccessAll() {
		if n.Name == name && n.Description == desc {
			return true
		}
	}
	return false
}

// TestPullRequestsSectionLists lists the open pull requests of a
// repository on github.com last in the sidebar — number, title, a Draft
// mark, the branches in the tooltip — after one read of its owner/repo
// without a token. Repositories elsewhere show no section and read nothing.
func TestPullRequestsSectionLists(t *testing.T) {
	fx := newPRFixture(t, "pr-list")
	f := fixedPulls(prSame, prFork)
	h := openPRFixture(t, fx, f)

	if got, want := prSectionRows(h), []string{"#5 Add the feature", "#7 Fix from a fork"}; !slices.Equal(got, want) {
		t.Fatalf("section rows = %q, want %q", got, want)
	}
	rows := h.app.refsView.sidebarRows.rows
	if rows[len(rows)-3].title != "Pull Requests" || rows[len(rows)-3].count != 2 {
		t.Fatalf("the section is not last with count 2: %+v", rows[len(rows)-3])
	}
	if f.count() != 1 || f.last() != (prFetchCall{"octo/demo", ""}) {
		t.Fatalf("reads = %+v, want one of octo/demo without a token", f.calls)
	}
	// The list wraps each row in an item of its own named after it; the
	// row inside carries the tooltip as its description.
	if !prRowDescribed(h, "#7 Fix from a fork", "Fix from a fork\nalice wants to merge main into main") {
		t.Fatalf("no #7 row described by its title and branches; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Draft") || !h.ui.HasText("#5") {
		t.Fatalf("rows lack the number or the Draft mark; texts=%q", h.ui.Texts())
	}

	// Redrawing the unchanged sidebar reads nothing again.
	for range 3 {
		h.ui.Frame()
	}
	h.drain()
	if f.count() != 1 {
		t.Fatalf("redrawing read %d times", f.count())
	}

	for _, rawurl := range []string{"https://gitlab.com/octo/demo.git", "https://github.corp.example/octo/demo.git", ""} {
		repo := newGitRepo(t, "pr-none")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		if rawurl != "" {
			repo.Git("remote", "add", "origin", rawurl)
		}
		h.openRepo(repo.StoreRepo())
		h.drain()
		if got := prSectionRows(h); got != nil {
			t.Fatalf("remote %q shows the section: %q", rawurl, got)
		}
	}
	if f.count() != 1 {
		t.Fatalf("repositories off github.com read pull requests: %+v", f.calls)
	}
}

// TestPullRequestsSectionStates shows Loading… until the first answer, a
// failure as a red row with the whole error in its tooltip, No open pull
// requests for an empty list, and the page limit under a full page.
func TestPullRequestsSectionStates(t *testing.T) {
	fx := newPRFixture(t, "pr-states")
	f := &prFetches{gate: make(chan struct{})}
	var answer []github.PullRequest
	var answerErr error
	f.answer = func(string) ([]github.PullRequest, error) { return answer, answerErr }
	h := newTestApp(t)
	installPullRequestsFetch(h, f)
	h.openRepo(fx.repo.StoreRepo())
	h.queue.Drain(t)
	h.ui.Frame()
	if got := prSectionRows(h); !slices.Equal(got, []string{"Loading…"}) {
		t.Fatalf("rows while the read runs = %q", got)
	}

	answerErr = errors.New("GitHub cannot find octo/demo. A private repository needs a token in Git settings.")
	f.gate <- struct{}{}
	h.drain()
	if got := prSectionRows(h); !slices.Equal(got, []string{answerErr.Error()}) {
		t.Fatalf("rows after a failed read = %q", got)
	}
	if !prRowDescribed(h, answerErr.Error(), answerErr.Error()) {
		t.Fatalf("the error row has no tooltip of the whole error")
	}

	answerErr = nil
	f.gate = nil
	h.app.markPullRequestsStale()
	h.ui.Frame()
	h.drain()
	if got := prSectionRows(h); !slices.Equal(got, []string{"No open pull requests"}) {
		t.Fatalf("rows for an empty list = %q", got)
	}

	answer = nil
	for n := range github.PageSize {
		answer = append(answer, github.PullRequest{Number: 1000 - n, Title: "PR " + strconv.Itoa(n), Author: "bot", Head: "b" + strconv.Itoa(n)})
	}
	h.app.markPullRequestsStale()
	h.ui.Frame()
	h.drain()
	rows := prSectionRows(h)
	if len(rows) != github.PageSize+1 || rows[0] != "#1000 PR 0" || rows[len(rows)-1] != "Showing the 100 most recently updated" {
		t.Fatalf("rows of a full page: %d, first %q, last %q", len(rows), rows[0], rows[len(rows)-1])
	}
}

// TestPullRequestsRereads reads again after Refresh and after a fetch, sends
// the GitHub token bound in Git settings, and reads nothing while the
// section is collapsed, whose state the repository's settings keep.
func TestPullRequestsRereads(t *testing.T) {
	fx := newPRFixture(t, "pr-reread")
	f := fixedPulls(prSame)
	h := newTestApp(t)
	installToken(t, h, newFakeSecretStore(), "https://github.com", "ghp_pulls_token")
	installPullRequestsFetch(h, f)
	h.openRepo(fx.repo.StoreRepo())
	h.drain()
	h.drain()
	if f.count() != 1 || f.last().token != "ghp_pulls_token" {
		t.Fatalf("first read = %+v, want one with the token", f.calls)
	}

	if err := h.ui.RightClick("Pull Requests"); err != nil {
		t.Fatalf("right-click the section header: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Refresh"); err != nil {
		t.Fatalf("choose Refresh: %v", err)
	}
	h.drain()
	if f.count() != 2 {
		t.Fatalf("reads after Refresh = %d, want 2", f.count())
	}

	h.app.syncFetch()
	h.drain()
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if f.count() != 3 {
		t.Fatalf("reads after a fetch = %d, want 3", f.count())
	}

	mustClick(t, h, "Pull Requests")
	h.drain()
	if got := prSectionRows(h); len(got) != 0 {
		t.Fatalf("collapsed section rows = %q", got)
	}
	reopened, err := store.Open(h.store.Path())
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := reopened.Get(h.app.session.Meta().ID)
	if saved := meta.Local.SidebarSections.PullRequests; saved == nil || *saved {
		t.Fatalf("saved section state = %v, want collapsed", saved)
	}
	h.app.markPullRequestsStale()
	h.ui.Frame()
	h.drain()
	if f.count() != 3 {
		t.Fatalf("a collapsed section read: %d", f.count())
	}
	mustClick(t, h, "Pull Requests")
	h.ui.Frame()
	h.drain()
	if f.count() != 4 {
		t.Fatalf("expanding the stale section read %d times in all, want 4", f.count())
	}
}

// TestPullRequestsTabs reads only in the tab on screen: a tab in the
// background whose list went stale reads when it shows, and each tab keeps
// its own list.
func TestPullRequestsTabs(t *testing.T) {
	a := newPRFixture(t, "pr-tab-a")
	b := newGitRepo(t, "pr-tab-b")
	b.CommitFile("a.txt", "one\n", "initial commit")
	b.Git("remote", "add", "origin", "https://github.com/octo/other.git")
	f := &prFetches{answer: func(ownerRepo string) ([]github.PullRequest, error) {
		if ownerRepo == "octo/other" {
			return []github.PullRequest{{Number: 1, Title: "Other", Author: "dan", Head: "x"}}, nil
		}
		return []github.PullRequest{prSame}, nil
	}}
	h := openPRFixture(t, a, f)
	h.app.newTab()
	h.openRepo(b.StoreRepo())
	h.drain()
	h.drain()
	if got := prSectionRows(h); !slices.Equal(got, []string{"#1 Other"}) {
		t.Fatalf("tab B rows = %q", got)
	}
	if f.count() != 2 {
		t.Fatalf("reads after opening two tabs = %+v", f.calls)
	}

	// A fetch ending in tab A while B is on screen marks A's list stale.
	h.app.runInTab(h.app.tabs[0], h.app.markPullRequestsStale)
	for range 3 {
		h.ui.Frame()
	}
	h.drain()
	if f.count() != 2 {
		t.Fatalf("a tab in the background read: %+v", f.calls)
	}
	h.app.switchTab(0)
	h.drain()
	if f.count() != 3 || f.last().ownerRepo != "octo/demo" {
		t.Fatalf("showing the stale tab: reads %+v", f.calls)
	}
	if got := prSectionRows(h); !slices.Equal(got, []string{"#5 Add the feature"}) {
		t.Fatalf("tab A rows = %q", got)
	}
}

// TestPullRequestsRepositorySwitch never shows one repository's list for
// another: switching repositories in the tab shows Loading… while the new
// read runs, and the answer of a read started for the old repository that
// lands meanwhile is dropped.
func TestPullRequestsRepositorySwitch(t *testing.T) {
	a := newPRFixture(t, "pr-switch-a")
	b := newGitRepo(t, "pr-switch-b")
	b.CommitFile("a.txt", "one\n", "initial commit")
	b.Git("remote", "add", "origin", "https://github.com/octo/other.git")
	holdB := make(chan struct{})
	f := &prFetches{answer: func(ownerRepo string) ([]github.PullRequest, error) {
		if ownerRepo == "octo/other" {
			<-holdB
			return []github.PullRequest{{Number: 1, Title: "Other", Author: "dan", Head: "x"}}, nil
		}
		return []github.PullRequest{prSame}, nil
	}}
	h := openPRFixture(t, a, f)
	// Registered after the harness, so it runs first and no failure leaves
	// the read of B blocking the harness's wait for its workers.
	releaseB := sync.OnceFunc(func() { close(holdB) })
	t.Cleanup(releaseB)

	h.app.markPullRequestsStale()
	h.queue.PauseWorkers()
	h.ui.Frame()
	oldRead := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	saved := h.openRepo(b.StoreRepo())
	for !h.app.session.Loaded() || h.app.session.Meta().ID != saved.ID {
		h.queue.RunNext(t)
	}
	h.ui.Frame()
	h.ui.Frame()
	if f.count() != 2 || f.last().ownerRepo != "octo/other" {
		t.Fatalf("reads = %+v, want the new repository's read running and the gated one not yet", f.calls)
	}
	if got := prSectionRows(h); !slices.Equal(got, []string{"Loading…"}) {
		t.Fatalf("rows while the new repository's read runs = %q", got)
	}
	h.queue.ReleaseWorker(oldRead)
	h.queue.RunNext(t)
	h.ui.Frame()
	if f.count() != 3 {
		t.Fatalf("the released read did not run: %+v", f.calls)
	}
	if got := prSectionRows(h); !slices.Equal(got, []string{"Loading…"}) {
		t.Fatalf("rows after the old repository's answer = %q, want it dropped", got)
	}
	releaseB()
	h.drain()
	if got := prSectionRows(h); !slices.Equal(got, []string{"#1 Other"}) {
		t.Fatalf("rows after the new read = %q", got)
	}
}

// TestPullRequestsRemoteChange drops the list the moment origin points at
// another repository on github.com, and reads that one: the old list never
// shows under the new repository, not even while its read runs.
func TestPullRequestsRemoteChange(t *testing.T) {
	fx := newPRFixture(t, "pr-remote-change")
	other := []github.PullRequest{{Number: 1, Title: "Other", Author: "dan", Head: "x", HeadRepo: "octo/other", Base: "main"}}
	f := &prFetches{answer: func(ownerRepo string) ([]github.PullRequest, error) {
		if ownerRepo == "octo/other" {
			return other, nil
		}
		return []github.PullRequest{prSame}, nil
	}}
	h := openPRFixture(t, fx, f)
	if got := prSectionRows(h); !slices.Equal(got, []string{"#5 Add the feature"}) {
		t.Fatalf("rows before the change = %q", got)
	}

	gate := make(chan struct{})
	f.mu.Lock()
	f.gate = gate
	f.mu.Unlock()
	fx.repo.Git("remote", "set-url", "origin", "git@github.com:octo/other.git")
	h.app.session.Reload()
	h.queue.Drain(t)
	h.ui.Frame()
	// The frame schedules the fetch. Sample the loading row while gated,
	// then drain before reading the worker's call record.
	loading := prSectionRows(h)
	close(gate)
	h.drain()
	if f.count() != 2 || f.last().ownerRepo != "octo/other" {
		t.Fatalf("reads = %+v, want octo/other read second", f.calls)
	}
	if !slices.Equal(loading, []string{"Loading…"}) {
		t.Fatalf("rows while the new repository's read runs = %q, want the old list gone", loading)
	}
	if got := prSectionRows(h); !slices.Equal(got, []string{"#1 Other"}) {
		t.Fatalf("rows after the new read = %q", got)
	}
}

// TestPullRequestsFilter narrows the rows by number, title, author and head
// branch with the sidebar filter.
func TestPullRequestsFilter(t *testing.T) {
	fx := newPRFixture(t, "pr-filter")
	h := openPRFixture(t, fx, fixedPulls(prSame, prFork))
	for filter, want := range map[string][]string{
		"alice":   {"#7 Fix from a fork"},
		"#5":      {"#5 Add the feature"},
		"FEATURE": {"#5 Add the feature"},
		"nothing": {"No matches"},
	} {
		typeSidebarFilter(t, h, filter)
		if got := prSectionRows(h); !slices.Equal(got, want) {
			t.Errorf("filter %q rows = %q, want %q", filter, got, want)
		}
	}
}

// choosePRItem right-clicks the pull request row named label and chooses
// item.
func choosePRItem(t *testing.T, h *testHarness, label, item string) {
	t.Helper()
	if err := h.ui.RightClick(label); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", label, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q: %v", item, err)
	}
	h.ui.Frame()
}

// TestPullRequestsCheckOutSameRepository checks #5 out through Check Out…:
// the dialog proposes the branch's own name, and the checkout fetches the
// branch's latest commit and tracks it.
func TestPullRequestsCheckOutSameRepository(t *testing.T) {
	fx := newPRFixture(t, "pr-co-same")
	h := openPRFixture(t, fx, fixedPulls(prSame, prFork))
	choosePRItem(t, h, "#5 Add the feature", "Check Out…")
	if !h.ui.HasText("Check Out Pull Request") || !h.ui.HasText("The branch tracks origin/feature.") {
		t.Fatalf("dialog missing; texts=%q", h.ui.Texts())
	}
	if name := pullRequestsUI(h.app).coName; name != "feature" {
		t.Fatalf("proposed name = %q, want feature", name)
	}
	mustClick(t, h, "Confirm Check Out Pull Request")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "--abbrev-ref", "HEAD")); got != "feature" {
		t.Fatalf("HEAD = %q", got)
	}
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "HEAD")); got != fx.featureHead {
		t.Fatalf("checked out %s, want the branch's latest %s", got, fx.featureHead)
	}
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "--abbrev-ref", "feature@{upstream}")); got != "origin/feature" {
		t.Fatalf("upstream = %q", got)
	}

	// Again, with the branch already there: the dialog says the checkout
	// switches to it, and it does.
	fx.repo.Git("checkout", "-q", "main")
	h.app.session.Reload()
	h.drain()
	choosePRItem(t, h, "#5 Add the feature", "Check Out…")
	if !h.ui.HasText("A local branch named feature already tracks origin/feature; checkout switches to it.") {
		t.Fatalf("no switch note; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Confirm Check Out Pull Request")
	h.drain()
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "--abbrev-ref", "HEAD")); got != "feature" || h.app.session.ActionErr() != nil {
		t.Fatalf("HEAD = %q, err %v", got, h.app.session.ActionErr())
	}
}

// TestPullRequestsCheckOutFork checks #7 out by double-click: the dialog
// proposes pr/7, the branch starts at refs/pull/7/head without upstream,
// and a taken name blocks the dialog.
func TestPullRequestsCheckOutFork(t *testing.T) {
	fx := newPRFixture(t, "pr-co-fork")
	h := openPRFixture(t, fx, fixedPulls(prSame, prFork))
	doubleClick(t, h.ui, "#7 Fix from a fork")
	if name := pullRequestsUI(h.app).coName; name != "pr/7" {
		t.Fatalf("proposed name = %q, want pr/7", name)
	}
	if !h.ui.HasText("The pull request comes from a fork: the branch starts at its latest commit, without an upstream.") {
		t.Fatalf("no fork note; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Confirm Check Out Pull Request")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("checkout: %v", err)
	}
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "--abbrev-ref", "HEAD")); got != "pr/7" {
		t.Fatalf("HEAD = %q", got)
	}
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "HEAD")); got != fx.forkHead {
		t.Fatalf("checked out %s, want %s", got, fx.forkHead)
	}
	if out, err := tryGitCommand(fx.repo.Path(), "rev-parse", "--abbrev-ref", "pr/7@{upstream}"); err == nil {
		t.Fatalf("pr/7 has an upstream: %s", out)
	}

	fx.repo.Git("checkout", "-q", "main")
	h.app.session.Reload()
	h.drain()
	choosePRItem(t, h, "#7 Fix from a fork", "Check Out…")
	if !h.ui.HasText("A branch named pr/7 already exists") {
		t.Fatalf("no collision; texts=%q", h.ui.Texts())
	}
	if node, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Check Out Pull Request"); !ok || !node.Disabled {
		t.Fatalf("confirm = %+v (found %v), want disabled", node, ok)
	}
}

// TestPullRequestsCheckOutBlockedOffersStash offers the stash dialog when
// local changes are in the way of the pull request's branch.
func TestPullRequestsCheckOutBlockedOffersStash(t *testing.T) {
	fx := newPRFixture(t, "pr-co-blocked")
	fx.repo.WriteFile("fork.txt", "mine\n")
	h := openPRFixture(t, fx, fixedPulls(prFork))
	choosePRItem(t, h, "#7 Fix from a fork", "Check Out…")
	mustClick(t, h, "Confirm Check Out Pull Request")
	h.drain()
	if !h.ui.HasText("Local Changes Would Be Overwritten") {
		t.Fatalf("no stash offer; texts=%q err=%v", h.ui.Texts(), h.app.session.ActionErr())
	}
	mustClick(t, h, "Stash and Checkout")
	h.drain()
	if got := strings.TrimSpace(fx.repo.Git("rev-parse", "--abbrev-ref", "HEAD")); got != "pr/7" {
		t.Fatalf("HEAD after stashing = %q, err %v", got, h.app.session.ActionErr())
	}
}

// TestPullRequestsCheckOutGuards refuses a checkout whose captured world
// moved: the remote's URL, HEAD, an operation in progress, a taken name —
// and fetches nothing then.
func TestPullRequestsCheckOutGuards(t *testing.T) {
	fx := newPRFixture(t, "pr-guards")
	repo := git.New(fx.repo.StoreRepo().ExecutorFor(store.Settings{}))
	head := strings.TrimSpace(fx.repo.Git("rev-parse", "HEAD"))
	base := ops.PullRequestCheckout{Remote: "origin", RemoteURL: "git@github.com:octo/demo.git", Number: 7, Local: "pr/7", ExpectHead: head, ExpectBranch: "main"}
	check := func(name string, co ops.PullRequestCheckout, want string) {
		t.Helper()
		err := ops.CheckoutPullRequestWithGuard(repo, co, false)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: error = %v, want %q", name, err, want)
		}
		if out, _ := tryGitCommand(fx.repo.Path(), "rev-parse", "-q", "--verify", "FETCH_HEAD"); strings.TrimSpace(out) == fx.forkHead {
			t.Fatalf("%s: fetched the pull request", name)
		}
	}
	moved := base
	moved.RemoteURL = "git@github.com:octo/other.git"
	check("url", moved, "the URL of remote origin changed")
	moved = base
	moved.ExpectHead = strings.Repeat("0", 40)
	check("head", moved, "HEAD or the current branch changed")
	fx.repo.Git("branch", "pr/7")
	check("taken", base, "a branch named pr/7 already exists")
	fx.repo.Git("branch", "-m", "pr/7", "taken")
	bad := base
	bad.Local = "-x"
	check("name", bad, "invalid local branch name")
	bad = base
	bad.SameRepo, bad.Head = true, "-upload-pack=x"
	check("head name", bad, "its branch name cannot be fetched")

	fx.repo.Git("checkout", "-q", "-b", "side")
	fx.repo.CommitFile("a.txt", "side\n", "side")
	fx.repo.Git("checkout", "-q", "main")
	fx.repo.CommitFile("a.txt", "main\n", "main")
	if _, err := tryGitCommand(fx.repo.Path(), "merge", "side"); err == nil {
		t.Fatal("fixture: the merge did not conflict")
	}
	merging := base
	merging.ExpectHead = strings.TrimSpace(fx.repo.Git("rev-parse", "HEAD"))
	check("merge", merging, "is in progress")
}

// TestPullRequestsWebEntries opens the pull request's page on github.com
// and copies its link.
func TestPullRequestsWebEntries(t *testing.T) {
	fx := newPRFixture(t, "pr-web")
	h := openPRFixture(t, fx, fixedPulls(prSame, prFork))
	var opened []string
	setRemoteWebOpener(h.app, func(u string) error { opened = append(opened, u); return nil })
	choosePRItem(t, h, "#7 Fix from a fork", "Open in Browser")
	if !slices.Equal(opened, []string{"https://github.com/octo/demo/pull/7"}) {
		t.Fatalf("opened %q", opened)
	}
	choosePRItem(t, h, "#5 Add the feature", "Copy Link")
	if got := h.ui.Clipboard(); got != "https://github.com/octo/demo/pull/5" {
		t.Fatalf("clipboard = %q", got)
	}
}

// TestPullRequestsFrameCost keeps steady frames cheap: with thirty pull
// requests below a sidebar full of branches, a frame at the top costs what
// the same sidebar without the section costs, give or take the race
// detector's noise — the row table is cached, and nothing rebuilds or
// reads while the list stands still — and a frame showing a screenful of
// pull request rows costs no more than one showing as many branch rows.
func TestPullRequestsFrameCost(t *testing.T) {
	fx := newPRFixture(t, "pr-framecost")
	for n := range 30 {
		fx.repo.Git("branch", "topic-"+strconv.Itoa(10+n))
	}
	var pulls []github.PullRequest
	for n := range 30 {
		pulls = append(pulls, github.PullRequest{Number: 100 + n, Title: "Change number " + strconv.Itoa(n),
			Author: "bot", Head: "b" + strconv.Itoa(n), Base: "main", HeadRepo: "octo/demo", Draft: n%3 == 0})
	}
	f := fixedPulls(pulls...)
	h := openPRFixture(t, fx, f)
	h.ui.Move(600, 780)
	measure := func(end bool) float64 {
		t.Helper()
		if end {
			h.app.refsView.sidebarList.ScrollToEnd()
		} else {
			h.app.refsView.sidebarList.ScrollTo(0, ui.Start)
		}
		h.ui.Frame()
		h.ui.Frame()
		return testing.AllocsPerRun(20, func() { h.ui.Frame() })
	}
	retarget := func(rawurl string) {
		t.Helper()
		fx.repo.Git("remote", "set-url", "origin", rawurl)
		h.app.session.Reload()
		h.drain()
		h.drain()
	}

	retarget("git@gitlab.com:octo/demo.git")
	if prSectionRows(h) != nil {
		t.Fatal("the section shows for a repository off github.com")
	}
	measure(false) // the first measurement carries one-time costs
	without := measure(false)
	retarget("git@github.com:octo/demo.git")
	if rows := prSectionRows(h); len(rows) != 30 || f.count() != 2 {
		t.Fatalf("section rows %d after %d reads, want 30 after 2", len(rows), f.count())
	}
	top := measure(false)
	end := measure(true)
	if first, _ := h.app.refsView.sidebarList.Visible(); h.app.refsView.sidebarRows.rows[first].kind != sidebarRowPullRequest {
		t.Fatalf("the end of the sidebar shows row kind %v first, want pull requests only", h.app.refsView.sidebarRows.rows[first].kind)
	}
	t.Logf("allocs/frame: top without the section %.0f, with it %.0f; end with pull request rows %.0f", without, top, end)
	// A few allocations of slack: the race detector's runtime moves the
	// count by one or two between two measurements of the same sidebar,
	// while rebuilding the row table every frame costs well over a hundred.
	if limit := without + 8; top > limit {
		t.Fatalf("a steady frame with the section below costs %.0f allocations, without it %.0f (ceiling %.0f)", top, without, limit)
	}
	if end > top {
		t.Fatalf("a screenful of pull request rows costs %.0f allocations a frame, of branch rows %.0f", end, top)
	}
}
