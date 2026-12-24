package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// A fetch runs the programs the repository's own configuration names, such
// as core.sshCommand. The automatic fetch is on by default and comes without
// the user asking, so in a repository that may come from anyone it waits for
// the user's own first fetch.

// countRuns is a program for a repository's configuration to name, and the
// number of times it ran. The program fails, so a fetch ends at once.
func countRuns(t *testing.T) (program string, runs func() int) {
	t.Helper()
	dir := t.TempDir()
	mark := filepath.Join(dir, "ran")
	program = filepath.Join(dir, "program.sh")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho ran >> "+git.ShellQuote(mark)+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, func() int {
		data, err := os.ReadFile(mark)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Count(string(data), "\n")
	}
}

// passIntervals lets three fetch intervals go by, with a tick after each.
func passIntervals(t *testing.T, h *testHarness, rig *autoRefreshRig) {
	t.Helper()
	for range 3 {
		rig.clock.advance(11 * time.Minute)
		tickAutoRefresh(t, h)
	}
}

func TestAutoFetchWaitsForTheUsersFetch(t *testing.T) {
	// check opens the repository, whose remote needs SSH and whose
	// core.sshCommand is the counted program.
	check := func(t *testing.T, repo store.Repo, runs func() int) {
		h := newTestApp(t, repo)
		rig := installAutoRefresh(t, h)
		closeSync(t, h)
		primeSSHAutoFetch(t, h, rig, repo)

		passIntervals(t, h, rig)
		if n, entries := runs(), len(autoFetchEntries(h)); n != 0 || entries != 0 {
			t.Fatalf("with nothing done but opening it, the repository's program ran %d times in %d automatic fetches", n, entries)
		}

		// The user's own fetch runs it, as git fetch in a terminal does.
		clickFetch(t, h)
		h.drain()
		own := runs()
		if own == 0 {
			t.Fatal("fixture: a fetch does not run the program")
		}
		h.app.session.ClearActionErr()

		passIntervals(t, h, rig)
		if runs() == own || len(autoFetchEntries(h)) == 0 {
			t.Fatal("the automatic fetch does not follow the user's own")
		}
	}

	t.Run("local", func(t *testing.T) {
		program, runs := countRuns(t)
		repo := newGitRepo(t, "af-untrusted")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.Git("remote", "add", "origin", "ssh://127.0.0.1:1/none.git")
		repo.Git("config", "core.sshCommand", program)
		check(t, repo.StoreRepo(), runs)
	})
	t.Run("loopback-ssh", func(t *testing.T) {
		program, runs := countRuns(t)
		repo, srv := loopbackSSHRepo(t)
		srv.RunGit(t, repo.Path, "remote", "add", "origin", "ssh://127.0.0.1:1/none.git")
		srv.RunGit(t, repo.Path, "config", "core.sshCommand", program)
		check(t, repo, runs)
	})
}

// The automatic fetch needs an entry that says the user has fetched. A
// repository that is open without one gets none.
func TestAutoFetchNeedsAnEntry(t *testing.T) {
	program, runs := countRuns(t)
	repo := newGitRepo(t, "af-no-entry")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("remote", "add", "origin", "ssh://127.0.0.1:1/none.git")
	repo.Git("config", "core.sshCommand", program)

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoFetchRepo(t, h, rig, repo.StoreRepo())
	userFetchedBefore(t, h)
	if err := h.store.Remove(h.app.session.Meta().ID); err != nil {
		t.Fatal(err)
	}
	passIntervals(t, h, rig)
	if n := runs(); n != 0 {
		t.Fatalf("the program of a repository without an entry ran %d times", n)
	}
}

// A worktree opened from its repository has the same configuration, so what
// the user did in the repository counts for the worktree as well.
func TestAutoFetchWorktreeFollowsItsRepository(t *testing.T) {
	for _, fetched := range []bool{false, true} {
		repo := newGitRepo(t, "af-worktree")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		dir := filepath.Join(t.TempDir(), "side")
		repo.Git("worktree", "add", "-q", "-b", "side", dir)

		h := newTestApp(t)
		rig := installAutoRefresh(t, h)
		openAutoFetchRepo(t, h, rig, repo.StoreRepo())
		if fetched {
			userFetchedBefore(t, h)
		}
		h.app.openWorktree(git.Worktree{Path: dir})
		h.drain()

		opened := h.app.session.Meta()
		if filepath.Base(opened.Path) != "side" {
			t.Fatalf("open repository = %q, want the worktree", opened.Path)
		}
		if got := h.app.userFetched(opened.ID); got != fetched {
			t.Errorf("repository fetched: %v, its worktree counts as fetched: %v", fetched, got)
		}
	}
}
