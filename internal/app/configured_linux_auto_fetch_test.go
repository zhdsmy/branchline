package app

import (
	"testing"
	"time"
)

// Automatic fetching on a configured Linux SSH container: a commit a peer
// pushes to the server's bare origin moves the server repository's tracking
// reference once the fake clock passes the fetch interval, verified on the
// Linux server itself — and with origin excluded the automatic fetch touches
// only upstream.
func TestConfiguredLinuxAutoFetch(t *testing.T) {

	// The interval rules exactly as it does locally: inside the first
	// interval nothing fetches, past it the automatic fetch picks the peer
	// commit up without moving the server's HEAD.
	t.Run("interval", func(t *testing.T) {
		repo, srv := configuredLinuxRepo(t)
		repoDir := repo.Path
		bareDir := srv.InitBareRepo(t, "origin")
		srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
		srv.RunGit(t, repoDir, "push", "-u", "origin", "main")

		h := newTestApp(t, repo)
		rig := installAutoRefresh(t, h)
		closeSync(t, h)
		primeSSHAutoFetch(t, h, rig, repo)
		userFetchedBefore(t, h)

		peerHead := remoteBranchLinuxPushPeer(t, srv, bareDir, "main", "peer.txt", "linux peer commit")
		headBefore := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

		rig.clock.advance(10*time.Minute - time.Second)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 0 {
			t.Fatalf("tick inside the interval ran %d automatic fetch command(s), want 0", got)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got == peerHead {
			t.Fatal("the server tracking ref moved inside the interval")
		}

		rig.clock.advance(2 * time.Second)
		tickAutoRefresh(t, h)
		if got := autoFetchCount(h); got != 1 {
			t.Fatalf("tick past the interval ran %d automatic fetch command(s), want exactly 1", got)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != peerHead {
			t.Fatalf("server tracking ref after the automatic fetch = %q, want %q", got, peerHead)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != headBefore {
			t.Fatalf("the automatic fetch moved the server HEAD: got %q, want unchanged %q", got, headBefore)
		}
	})

	// With origin excluded the automatic fetch fetches only upstream: its
	// tracking ref moves, origin's never does, and the command log names
	// exactly the included remote.
	t.Run("excluded-remote", func(t *testing.T) {
		repo, srv := configuredLinuxRepo(t)
		repoDir := repo.Path
		originBare := srv.InitBareRepo(t, "origin")
		upstreamBare := srv.InitBareRepo(t, "upstream")
		srv.RunGit(t, repoDir, "remote", "add", "origin", originBare)
		srv.RunGit(t, repoDir, "push", "-u", "origin", "main")
		srv.RunGit(t, repoDir, "remote", "add", "upstream", upstreamBare)
		srv.RunGit(t, repoDir, "push", "-q", "upstream", "main")

		h := newTestApp(t, repo)
		rig := installAutoRefresh(t, h)
		closeSync(t, h)
		primeSSHAutoFetch(t, h, rig, repo)
		userFetchedBefore(t, h)

		originPeer := remoteBranchLinuxPushPeer(t, srv, originBare, "main", "origin-peer.txt", "origin peer commit")
		upstreamPeer := remoteBranchLinuxPushPeer(t, srv, upstreamBare, "main", "upstream-peer.txt", "upstream peer commit")
		originBefore := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main")

		excludeRemote(t, h, "origin")

		rig.clock.advance(11 * time.Minute)
		tickAutoRefresh(t, h)

		entries := autoFetchEntries(h)
		if len(entries) != 1 {
			t.Fatalf("automatic Activity entries = %d, want exactly 1", len(entries))
		}
		fetches := fetchRecords(t, entries[0])
		if len(fetches) != 1 {
			t.Fatalf("automatic fetch commands = %d, want exactly the one remote's", len(fetches))
		}
		if args := fetches[0].Args; !containsString(args, "upstream") || containsString(args, "--all") {
			t.Fatalf("automatic fetch args = %q, want exactly upstream, never --all", args)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/upstream/main"); got != upstreamPeer {
			t.Fatalf("upstream tracking ref = %q, want the peer's %q", got, upstreamPeer)
		}
		if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != originBefore {
			t.Fatalf("excluded origin tracking ref moved from %q to %q", originBefore, got)
		}
		if originBefore == originPeer {
			t.Fatal("fixture: origin's tracking ref already carried the peer commit")
		}
	})
}
