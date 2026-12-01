package app

import (
	"errors"
	"strings"
	"testing"
)

// isRevParseCommand matches any rev-parse invocation: the re-read of a
// remote-tracking reference the deletion guards run before touching the
// server.
func isRevParseCommand(args []string) bool {
	return len(args) > 0 && args[0] == "rev-parse"
}

// isBareRemoteCommand matches the bare `git remote` listing — never the
// subcommands — which is how the write guards of the remote management read
// the configured remotes.
func isBareRemoteCommand(args []string) bool {
	return len(args) == 1 && args[0] == "remote"
}

// When the write worker of the Delete Remote Branches batch dialog cannot
// re-read a tracking reference, the whole batch is refused with an error
// before anything is pushed: every branch survives on the remote, locally
// and in the tracking references. This holds on a local repository and on a
// loopback SSH repository alike.
func TestRemoteDeleteReadFailureProtectsBatch(t *testing.T) {
	// On the local fixture the failing rev-parse keeps the server's branches
	// and the local tracking references exactly as they were.
	t.Run("local batch rev-parse read fails", func(t *testing.T) {
		repo, origin, upstream := refBatchFixture(t, "rbdelrf-batch")
		bareBefore := runGitCommand(t, origin, "for-each-ref")

		h := newTestApp(t)
		h.openRepo(repo.StoreRepo())
		h.drain()

		selectRemoteBranchesForBatch(t, h, "origin/alpha", "origin/beta")
		chooseBatchItem(t, h, "origin/alpha", "Delete 2 Remote Branches…")
		if !hasExactText(h.ui, "Delete Remote Branches") {
			t.Fatalf("Delete Remote Branches dialog did not open; texts=%q", h.ui.Texts())
		}
		refsBefore := repo.Git("for-each-ref")
		installFailFirstExecutor(t, h, isRevParseCommand, errors.New("injected rev-parse failure"))
		if err := h.ui.Click("Confirm Delete Remote Branches"); err != nil {
			t.Fatalf("click Confirm Delete Remote Branches: %v", err)
		}
		h.drain()

		assertRepoErrorShown(t, h, "cannot delete remote branches")
		if got := runGitCommand(t, origin, "for-each-ref"); got != bareBefore {
			t.Fatalf("the bare remote lost branches even though the batch was refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
		for _, br := range []string{"alpha", "beta", "main"} {
			if !bareHasBranch(t, origin, br) {
				t.Fatalf("origin/%s was deleted even though the tracking reference read failed", br)
			}
		}
		if got := repo.Git("for-each-ref"); got != refsBefore {
			t.Fatalf("local refs changed despite the refused batch:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
		if !bareHasBranch(t, upstream, "gamma") {
			t.Fatal("upstream/gamma is gone even though it was never selected")
		}
	})

	// The same refusal holds on a loopback SSH repository: the failing
	// rev-parse on the server keeps the server's bare remote and its
	// tracking references untouched.
	t.Run("loopback ssh batch rev-parse read fails", func(t *testing.T) {
		repo, srv := loopbackSSHRepo(t)
		bare := srv.InitBareRepo(t, "origin")
		srv.RunGit(t, repo.Path, "remote", "add", "origin", bare)
		for _, br := range []string{"alpha", "beta", "keepme"} {
			srv.RunGit(t, repo.Path, "branch", br)
		}
		srv.RunGit(t, repo.Path, "push", "-q", "origin", "alpha:refs/heads/alpha", "beta:refs/heads/beta", "keepme:refs/heads/keepme")
		srv.RunGit(t, repo.Path, "fetch", "-q", "origin")

		h := newTestApp(t)
		h.openRepo(repo)
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("SSH snapshot load failed: %v", err)
		}

		selectRemoteBranchesForBatch(t, h, "origin/alpha", "origin/beta")
		chooseBatchItem(t, h, "origin/alpha", "Delete 2 Remote Branches…")
		if !hasExactText(h.ui, "Delete Remote Branches") {
			t.Fatalf("Delete Remote Branches dialog did not open on SSH; texts=%q", h.ui.Texts())
		}
		refsBefore := srv.RunGit(t, repo.Path, "for-each-ref")
		bareBefore := srv.RunGit(t, bare, "for-each-ref")
		installFailFirstExecutor(t, h, isRevParseCommand, errors.New("injected rev-parse failure"))
		if err := h.ui.Click("Confirm Delete Remote Branches"); err != nil {
			t.Fatalf("click Confirm Delete Remote Branches: %v", err)
		}
		h.drain()

		assertRepoErrorShown(t, h, "cannot delete remote branches")
		if got := srv.RunGit(t, bare, "for-each-ref"); got != bareBefore {
			t.Fatalf("the server's bare remote lost branches even though the batch was refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
		if got := srv.RunGit(t, repo.Path, "for-each-ref"); got != refsBefore {
			t.Fatalf("server repository refs changed despite the refused batch:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
	})
}

// When the write worker of a single remote branch's Delete confirmation
// cannot re-read the tracking reference, the delete is refused with an error
// before anything is pushed and the server keeps the branch. This holds on a
// local repository and on a loopback SSH repository alike.
func TestRemoteDeleteReadFailureProtectsSingleBranch(t *testing.T) {
	// On the local fixture the failing rev-parse keeps the server's feature
	// and every other branch exactly as they were.
	t.Run("local single delete rev-parse read fails", func(t *testing.T) {
		repo := remoteMenuFixture(t, "rbdelrf-single")
		bare := strings.TrimSpace(repo.Git("remote", "get-url", "origin"))
		bareBefore := runGitCommand(t, bare, "for-each-ref")

		h := newTestApp(t)
		h.openRepo(repo.StoreRepo())
		h.drain()

		if err := h.ui.RightClick("origin/feature"); err != nil {
			t.Fatalf("right-click origin/feature: %v", err)
		}
		if err := h.ui.ChooseMenuItem("Delete 'origin/feature'…"); err != nil {
			t.Fatalf("choose Delete item: %v", err)
		}
		h.ui.Frame()
		if !hasExactText(h.ui, "Delete Remote Branch") {
			t.Fatalf("delete dialog title missing; texts=%q", h.ui.Texts())
		}
		refsBefore := repo.Git("for-each-ref")
		installFailFirstExecutor(t, h, isRevParseCommand, errors.New("injected rev-parse failure"))
		if err := h.ui.Click("Confirm Delete Remote Branch"); err != nil {
			t.Fatalf("click Confirm Delete Remote Branch: %v", err)
		}
		h.drain()

		assertRepoErrorShown(t, h, "cannot delete the remote branch")
		if got := runGitCommand(t, bare, "for-each-ref"); got != bareBefore {
			t.Fatalf("the bare remote lost branches even though the delete was refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
		if branchListMissing(t, bare, "feature") {
			t.Fatal("feature was deleted even though the tracking reference read failed")
		}
		if got := repo.Git("for-each-ref"); got != refsBefore {
			t.Fatalf("local refs changed despite the refused delete:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
	})

	// The same refusal holds on a loopback SSH repository: the failing
	// rev-parse on the server keeps the server's bare remote untouched.
	t.Run("loopback ssh single delete rev-parse read fails", func(t *testing.T) {
		repo, srv := loopbackSSHRepo(t)
		srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "feature")
		srv.WriteFile(t, repo.Path, "feature.txt", []byte("feature\n"))
		srv.RunGit(t, repo.Path, "add", "feature.txt")
		srv.RunGit(t, repo.Path, "commit", "-q", "-m", "feature work")
		srv.RunGit(t, repo.Path, "checkout", "-q", "main")
		bare := srv.InitBareRepo(t, "origin")
		srv.RunGit(t, repo.Path, "remote", "add", "origin", bare)
		srv.RunGit(t, repo.Path, "push", "-q", "-u", "origin", "main")
		srv.RunGit(t, repo.Path, "push", "-q", "origin", "feature")
		srv.RunGit(t, repo.Path, "branch", "-D", "feature")

		h := newTestApp(t)
		h.openRepo(repo)
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("SSH snapshot load failed: %v", err)
		}
		if _, ok := h.ui.Find("origin/feature"); !ok {
			t.Fatalf("origin/feature missing from the SSH sidebar; texts=%q", h.ui.Texts())
		}

		if err := h.ui.RightClick("origin/feature"); err != nil {
			t.Fatalf("right-click origin/feature over SSH: %v", err)
		}
		if err := h.ui.ChooseMenuItem("Delete 'origin/feature'…"); err != nil {
			t.Fatalf("choose Delete item over SSH: %v", err)
		}
		h.ui.Frame()
		refsBefore := srv.RunGit(t, repo.Path, "for-each-ref")
		bareBefore := srv.RunGit(t, bare, "for-each-ref")
		installFailFirstExecutor(t, h, isRevParseCommand, errors.New("injected rev-parse failure"))
		if err := h.ui.Click("Confirm Delete Remote Branch"); err != nil {
			t.Fatalf("click Confirm Delete Remote Branch over SSH: %v", err)
		}
		h.drain()

		assertRepoErrorShown(t, h, "cannot delete the remote branch")
		if got := srv.RunGit(t, bare, "for-each-ref"); got != bareBefore {
			t.Fatalf("the server's bare remote lost branches even though the delete was refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
		if got := srv.RunGit(t, repo.Path, "for-each-ref"); got != refsBefore {
			t.Fatalf("server repository refs changed despite the refused delete:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
	})
}

// When the write worker of the Delete Remote confirmation cannot read the
// configured remotes, the delete is refused with an error: the remote stays
// wired with its exact URL and its remote-tracking branches never move.
func TestRemoteDeleteReadFailureProtectsRemoteRemoval(t *testing.T) {
	repo := setupSidebarRepo(t, "rbdelrf-remote")
	wantURL := remoteURLOf(t, repo, "origin")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("origin"); err != nil {
		t.Fatalf("right-click origin: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete 'origin'…"); err != nil {
		t.Fatalf("choose Delete 'origin'…: %v", err)
	}
	h.ui.Frame()
	if !h.ui.HasText("remote-tracking branches") {
		t.Fatalf("Delete Remote dialog did not open; texts=%q", h.ui.Texts())
	}
	refsBefore := repo.Git("for-each-ref")
	installFailFirstExecutor(t, h, isBareRemoteCommand, errors.New("injected remote listing failure"))
	clickDialogButton(t, h, "Confirm Delete Remote")
	h.drain()

	assertRepoErrorShown(t, h, "reading its remotes failed")
	if got := remoteURLOf(t, repo, "origin"); got != wantURL {
		t.Fatalf("origin URL after the refused delete = %q, want %q: the remote was deleted anyway", got, wantURL)
	}
	if got := remoteList(t, repo); !strings.Contains(got, "origin") {
		t.Fatalf("remotes after the refused delete = %q, want origin still wired", got)
	}
	if got := repo.Git("for-each-ref"); got != refsBefore {
		t.Fatalf("local refs changed despite the refused remote delete:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
	}
	if got := upstreamOf(t, repo, "main"); got != "origin/main" {
		t.Fatalf("main upstream after the refused delete = %q, want origin/main", got)
	}
}
