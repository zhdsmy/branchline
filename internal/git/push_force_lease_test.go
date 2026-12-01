package git

import (
	"path/filepath"
	"strings"
	"testing"
)

// forceLeaseFixture builds a repository with one commit pushed to a bare
// remote it tracks, so the remote-tracking ref exists and a force push has
// a lease to check. It returns the working directory, the bare directory
// and the shared commit.
func forceLeaseFixture(t *testing.T) (dir, bare, base string) {
	t.Helper()
	dir = initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	base = gitOut(t, dir, "rev-parse", "HEAD")
	bare = filepath.Join(t.TempDir(), "srv.git")
	gitRun(t, dir, "init", "-q", "--bare", "-b", "main", bare)
	gitRun(t, dir, "remote", "add", "srv", bare)
	gitRun(t, dir, "push", "-q", "-u", "srv", "main")
	return dir, bare, base
}

// forceLeaseAdvanceRemote moves the remote branch forward through a second
// clone without the first repository fetching, so its remote-tracking ref
// goes stale, and returns the commit the remote branch now points at.
func forceLeaseAdvanceRemote(t *testing.T, bare string) string {
	t.Helper()
	parent := t.TempDir()
	other := filepath.Join(parent, "other")
	gitRun(t, parent, "clone", "-q", bare, other)
	gitRun(t, other, "config", "user.name", "Bob")
	gitRun(t, other, "config", "user.email", "bob@example.com")
	writeFile(t, other, "peer.txt", "peer\n")
	gitRun(t, other, "add", "peer.txt")
	gitRun(t, other, "commit", "-q", "-m", "peer advances main")
	gitRun(t, other, "push", "-q", "origin", "main")
	return gitOut(t, bare, "rev-parse", "refs/heads/main")
}

// forceLeaseAmend rewrites the working repository's branch so pushing it is
// a real overwrite of the remote: without force it is not a fast-forward.
func forceLeaseAmend(t *testing.T, dir string) string {
	t.Helper()
	writeFile(t, dir, "a.txt", "one amended\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "--amend", "-m", "base amended")
	return gitOut(t, dir, "rev-parse", "HEAD")
}

// TestPushForceLease checks that a force push travels with its lease: while
// the remote moved since the last fetch, PushNote and PushBranches with
// force=true are refused and the remote keeps the commit another clone
// published; once the lease is fresh — after a fetch — the same overwrite
// succeeds and the remote takes the rewritten branch.
func TestPushForceLease(t *testing.T) {
	t.Run("PushNoteStaleLeaseRefused", func(t *testing.T) {
		dir, bare, _ := forceLeaseFixture(t)
		peer := forceLeaseAdvanceRemote(t, bare)
		amended := forceLeaseAmend(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		_, err := r.PushNote("srv", "main", "", false, true, false)
		if err == nil {
			t.Fatal("force push over a moved remote succeeded — the lease did not protect it")
		}
		if got := gitOut(t, bare, "rev-parse", "refs/heads/main"); got != peer {
			t.Errorf("remote main = %q, want the peer's %q — the refused push overwrote it", got, peer)
		}
		if got := gitOut(t, bare, "rev-parse", "refs/heads/main"); got == amended {
			t.Errorf("remote main took the rewritten commit %q despite the stale lease", got)
		}
	})

	t.Run("PushNoteFreshLeaseOverwrites", func(t *testing.T) {
		dir, bare, _ := forceLeaseFixture(t)
		peer := forceLeaseAdvanceRemote(t, bare)
		amended := forceLeaseAmend(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		// The fetch shows the remote's move to the lease: the overwrite is
		// now an informed decision and goes through.
		if err := r.Fetch(); err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if got := gitOut(t, dir, "rev-parse", "refs/remotes/srv/main"); got != peer {
			t.Fatalf("fixture: tracking ref = %q, want the peer's %q after the fetch", got, peer)
		}
		if _, err := r.PushNote("srv", "main", "", false, true, false); err != nil {
			t.Fatalf("force push with a fresh lease failed: %v", err)
		}
		if got := gitOut(t, bare, "rev-parse", "refs/heads/main"); got != amended {
			t.Errorf("remote main = %q, want the rewritten %q", got, amended)
		}
	})

	t.Run("PushBranchesStaleLeaseRefused", func(t *testing.T) {
		dir, bare, _ := forceLeaseFixture(t)
		peer := forceLeaseAdvanceRemote(t, bare)
		amended := forceLeaseAmend(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		err := r.PushBranches("srv", []PushSpec{{Local: "main"}}, false, true)
		if err == nil {
			t.Fatal("force push of branches over a moved remote succeeded — the lease did not protect it")
		}
		if got := gitOut(t, bare, "rev-parse", "refs/heads/main"); got != peer {
			t.Errorf("remote main = %q, want the peer's %q — the refused push overwrote it", got, peer)
		}
		if got := gitOut(t, bare, "rev-parse", "refs/heads/main"); got == amended {
			t.Errorf("remote main took the rewritten commit %q despite the stale lease", got)
		}
	})

	t.Run("PushBranchesFreshLeaseOverwrites", func(t *testing.T) {
		dir, bare, _ := forceLeaseFixture(t)
		peer := forceLeaseAdvanceRemote(t, bare)
		amended := forceLeaseAmend(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})

		if err := r.Fetch(); err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if got := gitOut(t, dir, "rev-parse", "refs/remotes/srv/main"); got != peer {
			t.Fatalf("fixture: tracking ref = %q, want the peer's %q after the fetch", got, peer)
		}
		if err := r.PushBranches("srv", []PushSpec{{Local: "main"}}, false, true); err != nil {
			t.Fatalf("force push of branches with a fresh lease failed: %v", err)
		}
		if got := gitOut(t, bare, "rev-parse", "refs/heads/main"); got != amended {
			t.Errorf("remote main = %q, want the rewritten %q", got, amended)
		}
	})

	t.Run("PushBranchesNonFastForwardWithoutForceStillRefused", func(t *testing.T) {
		// Control: the fresh-lease successes are forced overwrites, not fast
		// forwards — the same push without force is refused either way.
		dir, bare, _ := forceLeaseFixture(t)
		forceLeaseAdvanceRemote(t, bare)
		forceLeaseAmend(t, dir)
		r := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		if err := r.Fetch(); err != nil {
			t.Fatalf("fetch: %v", err)
		}

		err := r.PushBranches("srv", []PushSpec{{Local: "main"}}, false, false)
		if err == nil {
			t.Fatal("a non-fast-forward push without force succeeded")
		}
		if !strings.Contains(err.Error(), "non-fast-forward") && !strings.Contains(err.Error(), "fetch first") {
			t.Errorf("non-fast-forward error %q missing its reason", err)
		}
	})
}
