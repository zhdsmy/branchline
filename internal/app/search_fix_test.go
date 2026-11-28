package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// More Results pages the search the results belong to: retyping the query
// box without submitting it must not leak the half-typed query into the next
// page, and neither must a retyped In path filter.
func TestSearchFixMoreResultsKeepsSearchedOptions(t *testing.T) {
	repo := newGitRepo(t, "searchfix-more")
	makeCommits(t, repo, "f.txt", "alpha", 5)
	makeCommits(t, repo, "g.txt", "beta", 5)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)

	st := searchState(h)
	st.pageSize = 2
	submitSearchQuery(t, h, "alpha")
	if len(st.results) != 2 || !st.more {
		t.Fatalf("first page = %q (more %v), want 2 alpha matches with more", searchResultSubjects(st), st.more)
	}

	// Retype the query without submitting: nothing re-searches, so the
	// results shown are still the alpha search's, and More Results pages it.
	typeSearchQuery(t, h, "beta")
	h.drain()
	if len(st.results) != 2 {
		t.Fatalf("typing without submit re-searched: results = %q", searchResultSubjects(st))
	}

	if err := h.ui.Click("More Results"); err != nil {
		t.Fatalf("click More Results: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	for _, cm := range st.results {
		if !strings.HasPrefix(cm.Subject, "alpha") {
			t.Fatalf("results hold %q, which is not a match of the alpha search they belong to: %q",
				cm.Subject, searchResultSubjects(st))
		}
	}
	if len(st.results) != 4 {
		t.Fatalf("results after More Results = %q, want the first 4 alpha matches", searchResultSubjects(st))
	}

	// A retyped but unsubmitted In path filter must not leak into the next
	// page either.
	if err := h.ui.Click("Filter path"); err != nil {
		t.Fatalf("click Filter path: %v", err)
	}
	h.ui.Type("g.txt")
	h.ui.Frame()
	h.drain()
	if len(st.results) != 4 {
		t.Fatalf("typing the path filter re-searched: results = %q", searchResultSubjects(st))
	}

	if err := h.ui.Click("More Results"); err != nil {
		t.Fatalf("click More Results again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if len(st.results) != 5 {
		t.Fatalf("results after the final page = %q, want all 5 alpha matches", searchResultSubjects(st))
	}
	for _, cm := range st.results {
		if !strings.HasPrefix(cm.Subject, "alpha") {
			t.Fatalf("final results hold %q, not an alpha match: %q", cm.Subject, searchResultSubjects(st))
		}
	}
	if st.more {
		t.Fatal("more still true after the alpha search was exhausted")
	}
}

// With HEAD detached, the Current branch checkbox stays usable: checked, the
// search walks only what HEAD reaches, as the History filter of the same
// name does; unchecked, it spans every branch again.
func TestSearchFixDetachedCurrentBranchScope(t *testing.T) {
	repo := newGitRepo(t, "searchfix-detached")
	base := repo.CommitFile("f.txt", "base\n", "shared base")
	repo.CreateBranch("side")
	repo.Checkout("side")
	side := repo.CommitFile("side.txt", "side\n", "side one")
	repo.Checkout("main")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Detach HEAD at the base commit behind the app's back, then reload so
	// the snapshot knows.
	repo.Git("checkout", "-q", "--detach", base)
	h.app.session.Reload()
	h.drain()
	if h.app.session.Snapshot().Status.Branch != "" {
		t.Fatalf("fixture not detached: branch = %q", h.app.session.Snapshot().Status.Branch)
	}

	openSearchView(t, h)

	// The checkbox is enabled on a detached HEAD and can be checked.
	cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Current branch")
	if !ok {
		t.Fatalf("Current branch checkbox missing on a detached HEAD; texts=%q", h.ui.Texts())
	}
	if cb.Disabled {
		t.Fatal("Current branch checkbox is disabled on a detached HEAD")
	}
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("click Current branch on a detached HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	typeSearchQuery(t, h, "one")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	// HEAD detached at the base reaches no commit matching "one": a current
	// branch search must find nothing, whatever the other branches hold.
	st := searchState(h)
	for _, cm := range st.results {
		if cm.Hash == side {
			t.Fatalf("detached current-branch search lists %q, a commit HEAD does not reach: %q",
				cm.Subject, searchResultSubjects(st))
		}
	}
	if len(st.results) != 0 {
		t.Fatalf("detached current-branch results = %q, want none — HEAD at the base reaches no match", searchResultSubjects(st))
	}

	// Unchecking the box re-widens the search to every branch: the side
	// commit is back.
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("uncheck Current branch: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if len(st.results) != 1 || st.results[0].Hash != side {
		t.Fatalf("unchecked results = %q, want exactly [side one]", searchResultSubjects(st))
	}
}

// Searching while HEAD is an unborn orphan branch shows the matches of the
// repository's other branches instead of an error.
func TestSearchFixUnbornHeadShowsBranchMatches(t *testing.T) {
	repo := newGitRepo(t, "searchfix-unborn")
	repo.CommitFile("a.txt", "one\n", "needle on main")
	repo.Git("checkout", "-q", "--orphan", "fresh-start")
	repo.Git("rm", "-q", "-rf", "--ignore-unmatch", ".")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)
	submitSearchQuery(t, h, "needle")

	st := searchState(h)
	if st.err != nil {
		t.Fatalf("search on an unborn HEAD failed: %v", st.err)
	}
	if len(st.results) != 1 || st.results[0].Subject != "needle on main" {
		t.Fatalf("unborn-HEAD results = %q, want exactly [needle on main]", searchResultSubjects(st))
	}
	if h.ui.HasText("Failed to search commits") {
		t.Fatalf("error state shown for an unborn HEAD; texts=%q", h.ui.Texts())
	}
}
