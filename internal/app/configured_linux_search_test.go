package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clseServerLogHashes runs git log on the server with exactly the arguments
// the product's search composes for the invocation under test, reduced to
// commit hashes, and returns them in order.
func clseServerLogHashes(t *testing.T, srv *sshtest.Target, dir string, args ...string) []string {
	t.Helper()
	full := append([]string{"log", "--format=%H"}, args...)
	out := srv.RunGit(t, dir, full...)
	var hashes []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			hashes = append(hashes, line)
		}
	}
	return hashes
}

// clseResultHashes are the hashes of the search results in order.
func clseResultHashes(t *testing.T, h *testHarness) []string {
	t.Helper()
	st := searchState(h)
	var hashes []string
	for _, cm := range st.results {
		hashes = append(hashes, cm.Hash)
	}
	return hashes
}

// Commit search on a configured Linux SSH container (sshlab): searching from
// the real ⌘F entry by message, author and content returns exactly the
// commits the server's own git log with the same arguments walks, hash by
// hash in order; the In path filter intersects with the file query; checked
// on a detached HEAD, Current branch scopes the search to what HEAD reaches;
// and an unborn HEAD answers without an error — branches for the unscoped
// walk, nothing for the HEAD-scoped one. Every fixture commit's subject
// reaches the oracle through the same arguments git itself composes.
func TestConfiguredLinuxCommitSearch(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// c1 seeds the alpha text in src/deep; c2 (by Grace) rewrites the second
	// line keeping the alpha count; c3 adds alpha lines elsewhere; c4 writes
	// src/other.txt; c5 and c6 add needle-named files with "needle" subjects
	// — c5 outside src, c6 inside — and one commit's message holds the
	// literal "a.c" beside one holding "abc", so a fixed-string search for
	// a.c finds exactly it.
	remoteCommitFile(t, srv, repo.Path, "src/deep/keep.txt", "keep\nalpha beta\n", "introduce alpha")
	srv.WriteFile(t, repo.Path, "src/deep/keep.txt", []byte("keep\nalpha gamma\n"))
	srv.RunGit(t, repo.Path, "add", "--", "src/deep/keep.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "--author", "Grace Hopper <grace@example.com>", "-m", "alpha count unchanged")
	remoteCommitFile(t, srv, repo.Path, "other/unrelated.txt", "alpha beta\nalpha gamma\n", "alpha elsewhere")
	remoteCommitFile(t, srv, repo.Path, "src/other.txt", "plain\n", "touch src other")
	remoteCommitFile(t, srv, repo.Path, "rootneedle.txt", "x\n", "touch root needle")
	remoteCommitFile(t, srv, repo.Path, "src/myneedle.txt", "y\n", "touch src needle")
	remoteCommitFile(t, srv, repo.Path, "dotlit.txt", "d\n", "fix a.c edge")
	remoteCommitFile(t, srv, repo.Path, "dotregex.txt", "e\n", "fix abc edge")

	// A needle commit reachable only through the side branch, so the
	// current-branch scope has something to drop.
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "side")
	remoteCommitFile(t, srv, repo.Path, "side.txt", "s\n", "needle on side")
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")

	// The oracle argument sets of the default revision walk. The product
	// composes log --topo-order --decorate=short with -n 500 before them;
	// the fixture is shorter than the page, and the oracle repeats the
	// matching arguments exactly.
	allRevs := []string{"--branches", "--remotes", "--tags", "HEAD"}
	tail := append(append([]string{}, allRevs...), "--")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	openSearchView(t, h)
	st := searchState(h)

	assertSearch := func(what string, oracleArgs ...string) {
		t.Helper()
		if st.err != nil {
			t.Fatalf("%s search error: %v", what, st.err)
		}
		got := clseResultHashes(t, h)
		want := clseServerLogHashes(t, srv, repo.Path, oracleArgs...)
		if !slices.Equal(got, want) {
			t.Fatalf("%s results = %q, want exactly the server's walk %q", what, got, want)
		}
	}

	// Message: the needle subjects over every ref, exactly as the server's
	// grep walk with the same fixed-string, case-folding arguments.
	submitSearchQuery(t, h, "needle")
	assertSearch("SSH message", append([]string{
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)

	// A literal message search treats the dot as a character, never a regex
	// wildcard: exactly the a.c commit, in the server's identical walk.
	submitSearchQuery(t, h, "a.c")
	assertSearch("SSH literal message", append([]string{
		"--topo-order", "--grep=a.c", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)
	if len(clseResultHashes(t, h)) != 1 {
		t.Fatalf("SSH literal message results = %q, want exactly one commit — regex semantics would match abc too", searchResultSubjects(st))
	}

	// Author: Grace's email addresses exactly her commit.
	typeSearchQuery(t, h, "grace@example.com")
	if err := h.ui.Click("Author"); err != nil {
		t.Fatalf("click Author segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH author", append([]string{
		"--topo-order", "--author=grace@example.com", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)

	// Content: -G finds every commit touching alpha lines; the pickaxe -S
	// finds only the ones changing how many times alpha occurs, so the
	// count-preserving rewrite drops out.
	typeSearchQuery(t, h, "alpha")
	if err := h.ui.Click("Content"); err != nil {
		t.Fatalf("click Content segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH content -G", append([]string{
		"--topo-order", "-Galpha", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)
	if err := h.ui.Click("Added or removed"); err != nil {
		t.Fatalf("click Added or removed: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH content -S", append([]string{
		"--topo-order", "-Salpha", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)
	if err := h.ui.Click("Added or removed"); err != nil {
		t.Fatalf("uncheck Added or removed: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	// File dimension: the needle-named files wherever they live.
	typeSearchQuery(t, h, "needle")
	if err := h.ui.Click("File"); err != nil {
		t.Fatalf("click File segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH file", append(append([]string{
		"--topo-order", "-n", "500",
	}, allRevs...), "--", ":(glob,icase)**/*needle*")...)
	// The filtered walk intersects: a commit matches only when it changed a
	// file both inside src and named for the query.
	if err := h.ui.Click("Filter path"); err != nil {
		t.Fatalf("click Filter path: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Type("src")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	assertSearch("SSH file intersected", append(append([]string{
		"--topo-order", "-n", "500",
	}, allRevs...), "--", ":(glob,icase)src/**/*needle*")...)
	if got := searchResultSubjects(st); !slices.Equal(got, []string{"touch src needle"}) {
		t.Fatalf("SSH intersected file subjects = %q, want exactly [touch src needle]", got)
	}
	// The unfiltered file search finds both needle-named files; the filter
	// intersection dropped exactly the one outside src.
	if err := h.ui.Click("Filter path"); err != nil {
		t.Fatalf("click Filter path again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Command("selectAll")
	h.ui.Key(0, ui.KeyBackspace)
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if got := searchResultSubjects(st); !slices.Equal(got, []string{"touch src needle", "touch root needle"}) {
		t.Fatalf("SSH unfiltered file subjects = %q, want [touch src needle touch root needle]", got)
	}

	// Detached HEAD: Current branch scopes the search to what HEAD reaches —
	// exactly the server's walk of HEAD — and the side branch's needle drops
	// out, while the unscoped walk still spans every branch.
	mainTip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "--detach", mainTip)
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.Branch; got != "" {
		t.Fatalf("fixture not detached: branch = %q", got)
	}
	if cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Current branch"); !ok || cb.Disabled {
		t.Fatalf("Current branch checkbox on detached HEAD = %+v (found=%v), want present and enabled", cb, ok)
	}
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("click Current branch on detached HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if err := h.ui.Click("Message"); err != nil {
		t.Fatalf("click Message segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	typeSearchQuery(t, h, "needle")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	assertSearch("SSH detached current-branch",
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500", "HEAD", "--")
	if got := searchResultSubjects(st); slices.Contains(got, "needle on side") {
		t.Fatalf("detached current-branch search lists the unreachable side commit: %q", got)
	}
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("uncheck Current branch: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if got := searchResultSubjects(st); !slices.Contains(got, "needle on side") {
		t.Fatalf("unscoped detached results = %q, want needle on side back", got)
	}

	// Unborn HEAD: the scoped walk answers no commits without failing, and
	// the unscoped walk still lists the branches' matches — the oracle for
	// it drops the HEAD revision exactly as the product's retry does.
	srv.RunGit(t, repo.Path, "checkout", "-q", "--orphan", "fresh-start")
	srv.RunGit(t, repo.Path, "rm", "-q", "-rf", "--ignore-unmatch", ".")
	h.app.session.Reload()
	h.drain()
	typeSearchQuery(t, h, "needle")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	assertSearch("SSH unborn unscoped",
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
		"--branches", "--remotes", "--tags", "--")

	// Checking Current branch — it was unchecked at the end of the detached
	// phase — re-runs the search scoped to HEAD alone: an unborn HEAD
	// reaches no commits, and the empty answer is no failure.
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("click Current branch on unborn HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if st.err != nil {
		t.Fatalf("SSH unborn HEAD-scoped search error: %v", st.err)
	}
	if len(st.results) != 0 {
		t.Fatalf("SSH unborn HEAD-scoped results = %q, want none — an unborn HEAD reaches no commits", searchResultSubjects(st))
	}
	if !h.ui.HasText("No commits match") {
		t.Fatalf("missing the no-match state on an unborn HEAD; texts=%q", h.ui.Texts())
	}
}
