package app

import (
	"errors"
	"testing"
)

// batchUpstreamFixture builds a repository with the branches rb1 and rb2
// pushed to a bare origin and tracking their upstreams, and the never pushed
// keepme as a control that must survive every scenario untouched.
func batchUpstreamFixture(t *testing.T, name string) (repo *gitRepoFixture, bareDir string) {
	t.Helper()
	repo = newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	for _, br := range []string{"rb1", "rb2", "keepme"} {
		repo.CreateBranch(br)
	}
	bareDir = repo.AddBareRemote("origin")
	repo.Git("push", "-q", "origin", "rb1:refs/heads/rb1", "rb2:refs/heads/rb2")
	for _, br := range []string{"rb1", "rb2"} {
		repo.Git("branch", "--set-upstream-to", "origin/"+br, br)
	}
	return repo, bareDir
}

// openBatchDeleteDialogFor selects rb1 and rb2 in the sidebar and opens their
// Delete Branches dialog through the batch context menu.
func openBatchDeleteDialogFor(t *testing.T, h *testHarness) {
	t.Helper()
	selectBranchesForBatch(t, h, "rb1", "rb2")
	chooseBatchItem(t, h, "rb1", "Delete 2 Branches…")
	if !hasExactText(h.ui, "Delete Branches") {
		t.Fatalf("Delete Branches dialog did not open; texts=%q", h.ui.Texts())
	}
}

// confirmBatchDelete clicks the dialog's confirm button and drains the write.
func confirmBatchDelete(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("Confirm Delete Branches"); err != nil {
		t.Fatalf("click Confirm Delete Branches: %v", err)
	}
	h.drain()
}

// When the write worker of the Delete Branches dialog cannot read the
// repository — the status read or the references read failing — the whole
// batch is refused with an error before a single reference moves: every
// selected local branch survives, and so does every branch of the remote the
// ticked box would have deleted. This holds whether or not the remote box is
// ticked and on a loopback SSH repository alike.
func TestBranchBatchReadFailureProtectsRefs(t *testing.T) {
	// A failing status read refuses the unticked batch: nothing local moves
	// and the server is never even consulted.
	t.Run("local unticked batch status read fails", func(t *testing.T) {
		repo, bareDir := batchUpstreamFixture(t, "batchrf-status")
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")

		h := newTestApp(t)
		h.openRepo(repo.StoreRepo())
		h.drain()

		openBatchDeleteDialogFor(t, h)
		refsBefore := repo.Git("for-each-ref")
		installFailFirstExecutor(t, h, isStatusCommand, errors.New("injected status failure"))
		confirmBatchDelete(t, h)

		assertRepoErrorShown(t, h, "cannot delete branches: reading the repository state failed")
		if got := repo.Git("for-each-ref"); got != refsBefore {
			t.Fatalf("local refs changed despite the refused batch:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
		for _, br := range []string{"rb1", "rb2", "keepme", "main"} {
			if !branchExists(t, repo, br) {
				t.Fatalf("%s was deleted even though the status read failed", br)
			}
		}
		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("the bare remote changed even though the box was unticked and the batch refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
	})

	// A failing references read refuses the ticked batch: neither the local
	// branches nor their upstreams on the server move.
	t.Run("local ticked batch refs read fails", func(t *testing.T) {
		repo, bareDir := batchUpstreamFixture(t, "batchrf-refs")
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")

		h := newTestApp(t)
		h.openRepo(repo.StoreRepo())
		h.drain()

		openBatchDeleteDialogFor(t, h)
		if err := h.ui.Click("Also delete corresponding remote branches"); err != nil {
			t.Fatalf("tick remote deletion: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		refsBefore := repo.Git("for-each-ref")
		installFailFirstExecutor(t, h, isRefsCommand, errors.New("injected refs failure"))
		confirmBatchDelete(t, h)

		assertRepoErrorShown(t, h, "cannot delete branches: reading repository references failed")
		if got := repo.Git("for-each-ref"); got != refsBefore {
			t.Fatalf("local refs changed despite the refused batch:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
		for _, br := range []string{"rb1", "rb2", "keepme", "main"} {
			if !branchExists(t, repo, br) {
				t.Fatalf("%s was deleted even though the references read failed", br)
			}
		}
		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("the bare remote lost branches even though the batch was refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
	})

	// The same refusal holds on a loopback SSH repository: the ticked batch
	// dies at the references read on the server, so neither the server's
	// repository nor its bare remote loses a single reference.
	t.Run("loopback ssh ticked batch refs read fails", func(t *testing.T) {
		repo, srv := loopbackSSHRepo(t)
		bare := srv.InitBareRepo(t, "origin")
		srv.RunGit(t, repo.Path, "remote", "add", "origin", bare)
		for _, br := range []string{"rb1", "rb2", "keepme"} {
			srv.RunGit(t, repo.Path, "branch", br)
		}
		srv.RunGit(t, repo.Path, "push", "-q", "origin", "rb1:refs/heads/rb1", "rb2:refs/heads/rb2")
		for _, br := range []string{"rb1", "rb2"} {
			srv.RunGit(t, repo.Path, "branch", "--set-upstream-to", "origin/"+br, br)
		}
		srv.RunGit(t, repo.Path, "fetch", "-q", "origin")

		h := newTestApp(t)
		h.openRepo(repo)
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("SSH snapshot load failed: %v", err)
		}

		openBatchDeleteDialogFor(t, h)
		if err := h.ui.Click("Also delete corresponding remote branches"); err != nil {
			t.Fatalf("tick remote deletion: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		refsBefore := srv.RunGit(t, repo.Path, "for-each-ref")
		bareBefore := srv.RunGit(t, bare, "for-each-ref")
		installFailFirstExecutor(t, h, isRefsCommand, errors.New("injected refs failure"))
		confirmBatchDelete(t, h)

		assertRepoErrorShown(t, h, "cannot delete branches: reading repository references failed")
		if got := srv.RunGit(t, repo.Path, "for-each-ref"); got != refsBefore {
			t.Fatalf("server repository refs changed despite the refused batch:\nbefore:\n%s\nafter:\n%s", refsBefore, got)
		}
		if got := srv.RunGit(t, bare, "for-each-ref"); got != bareBefore {
			t.Fatalf("the server's bare remote lost branches even though the batch was refused:\nbefore:\n%s\nafter:\n%s", bareBefore, got)
		}
		if got := srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
			t.Fatalf("server HEAD = %q, want main still checked out", got)
		}
	})
}
