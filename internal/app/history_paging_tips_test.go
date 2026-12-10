package app

// Load More compares the reference tips with the ones the snapshot holds,
// reading them with one for-each-ref instead of the full reference read.
// These tests pin that: the tips read equals the tips of the full read on
// every reference shape, a page runs that one scan and nothing else of the
// reference read, and a tip moved inside the loaded pages still falls back
// to a full reload.

import (
	"maps"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// TestRefTipsMatchesRefTipsOfRefs checks RefTips returns exactly the tips
// of the full reference read: local branches (one with a slash, one a
// symbolic reference), remote branches of origin and of a remote whose
// name holds a slash, origin/HEAD left out, lightweight, annotated and
// nested tags peeled as the full read peels them, attached, detached and
// in an empty repository.
func TestRefTipsMatchesRefTipsOfRefs(t *testing.T) {
	repo := newGitRepo(t, "ref-tips")
	repo.CommitFile("a.txt", "one\n", "base")
	repo.Git("branch", "topic/one")
	repo.CommitFile("a.txt", "one\ntwo\n", "second")
	repo.Git("symbolic-ref", "refs/heads/alias", "refs/heads/main")
	repo.Git("config", "advice.nestedTag", "false")
	repo.Git("tag", "light", "topic/one")
	repo.Git("tag", "-a", "ann", "-m", "annotated")
	repo.Git("tag", "-a", "nested", "-m", "tag of a tag", "ann")
	repo.Git("remote", "add", "origin", repo.Path())
	repo.Git("remote", "add", "team/x", repo.Path())
	repo.Git("fetch", "-q", "--no-tags", "origin")
	repo.Git("fetch", "-q", "--no-tags", "team/x")
	repo.Git("remote", "set-head", "origin", "main")
	empty := newGitRepo(t, "ref-tips-empty")

	check := func(dir, what string) map[string]string {
		t.Helper()
		r := git.New(&git.LocalExecutor{Dir: dir, NoGlobalConfig: true})
		refs, err := r.Refs()
		if err != nil {
			t.Fatalf("Refs %s: %v", what, err)
		}
		tips, err := r.RefTips()
		if err != nil {
			t.Fatalf("RefTips %s: %v", what, err)
		}
		if want := session.RefTips(refs); !maps.Equal(tips, want) {
			t.Fatalf("RefTips %s differs from the tips of Refs:\n got %v\nwant %v", what, tips, want)
		}
		return tips
	}
	tips := check(repo.Path(), "attached")
	main := tips["refs/heads/main"]
	if len(tips) != 12 || tips["refs/heads/alias"] != main || tips["refs/tags/ann"] != main || tips["refs/remotes/team/x/topic/one"] == "" {
		t.Fatalf("fixture lost a shape: %v", tips)
	}
	if _, ok := tips["refs/remotes/origin/HEAD"]; ok {
		t.Fatalf("origin/HEAD listed as a tip: %v", tips)
	}
	repo.Git("checkout", "-q", "--detach")
	check(repo.Path(), "detached")
	check(empty.Path(), "empty")
}

// TestHistoryPagingReadsTipsWithOneCommand checks a Load More page reads
// the reference tips with one for-each-ref and none of the rest of the
// full reference read, and still appends exactly what a full load reads.
func TestHistoryPagingReadsTipsWithOneCommand(t *testing.T) {
	repo := newGitRepo(t, "paging-tips")
	historyPagingImport(t, repo, historyPagingLinearStream(90, ""))
	repo.Git("remote", "add", "origin", repo.Path())
	repo.Git("fetch", "-q", "origin")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	step := 30
	h.app.session.LogLimit = step
	h.app.session.Reload()
	h.drain()

	rec := installGitRecorder(t, h)
	m := rec.mark()
	h.app.session.LoadMore(step)
	h.drain()

	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("load error after paging: %v", err)
	}
	counts := map[string]int{
		"log":          rec.countSince(m, gitCall("log")),
		"for-each-ref": rec.countSince(m, gitCall("for-each-ref")),
		"remote":       rec.countSince(m, gitCall("remote")),
		"symbolic-ref": rec.countSince(m, gitCall("symbolic-ref")),
	}
	want := map[string]int{"log": 1, "for-each-ref": 1, "remote": 0, "symbolic-ref": 0}
	if !maps.Equal(counts, want) {
		t.Fatalf("a page ran %v, want %v", counts, want)
	}
	if got := len(h.app.session.Snapshot().Commits); got != 2*step {
		t.Fatalf("loaded commits = %d, want %d", got, 2*step)
	}
	assertMatchesFullLoad(t, h, 2*step, false)
}

// TestHistoryPagingTipAmendFallsBackToReload amends the branch tip behind
// the app's back after the first page: the walk still reaches the loaded
// tail, so only the tip comparison sees the rewrite. The page is dropped
// and the snapshot reloaded, ending with the amended tip.
func TestHistoryPagingTipAmendFallsBackToReload(t *testing.T) {
	repo := newGitRepo(t, "paging-amend")
	historyPagingImport(t, repo, historyPagingLinearStream(90, ""))
	repo.Git("reset", "-q", "--hard")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	step := 30
	h.app.session.LogLimit = step
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Commits[0].Subject; got != "commit 90" {
		t.Fatalf("newest commit = %q, want commit 90", got)
	}

	repo.Git("commit", "-q", "--amend", "-m", "amended tip")

	h.app.session.LoadMore(step)
	h.drain()
	h.drain()

	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("load error after fallback: %v", err)
	}
	snap := h.app.session.Snapshot()
	if len(snap.Commits) != 2*step || snap.Commits[0].Subject != "amended tip" {
		t.Fatalf("after the fallback: %d commits, newest %q; want %d and the amended tip", len(snap.Commits), snap.Commits[0].Subject, 2*step)
	}
	assertMatchesFullLoad(t, h, 2*step, false)
}
