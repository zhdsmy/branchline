package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// slashRemoteFixture builds a repository whose only remote is the
// slash-named team/x — git accepts team/x as a remote name — carrying the
// branches alpha and beta on its bare server, the tracking references
// fetched in.
func slashRemoteFixture(t *testing.T, name string) (repo *gitRepoFixture, bareDir string) {
	t.Helper()
	repo = newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	for _, br := range []string{"alpha", "beta"} {
		repo.CreateBranch(br)
	}
	bareDir = filepath.Join(t.TempDir(), "teamx.git")
	runGitCommand(t, "", "init", "-q", "--bare", bareDir)
	repo.Git("remote", "add", "team/x", bareDir)
	repo.Git("push", "-q", "team/x", "alpha:refs/heads/alpha", "beta:refs/heads/beta")
	repo.Git("fetch", "-q", "team/x")
	return repo, bareDir
}

// bareRefExists reports whether the bare repository at dir has the full
// reference, resolving it by name so a dash-leading branch never reads as
// an option the way git branch --list -dash would.
func bareRefExists(t *testing.T, dir, ref string) bool {
	t.Helper()
	_, err := tryGitCommand(dir, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

// A remote branch literally named HEAD shows in the sidebar: fetching it
// stores refs/remotes/origin/HEAD as a plain reference, and only the
// symbolic default-branch pointer may be dropped from the list.
func TestRefParseFixSidebarListsHeadNamedRemoteBranch(t *testing.T) {
	repo := newGitRepo(t, "rpf-head-sidebar")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")
	repo.Git("push", "-q", "origin", "main:refs/heads/HEAD", "main:refs/heads/ordinary")
	repo.Git("fetch", "-q", "origin")
	if strings.TrimSpace(repo.Git("branch", "-r", "--list", "origin/HEAD")) != "origin/HEAD" {
		t.Fatal("fixture broken: git branch -r does not list origin/HEAD")
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if _, ok := h.ui.Find("origin/HEAD"); !ok {
		t.Fatalf("origin/HEAD missing from the sidebar; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("origin/ordinary"); !ok {
		t.Fatalf("origin/ordinary missing from the sidebar; texts=%q", h.ui.Texts())
	}
}

// Branches of a slash-named remote group under team/x in the sidebar, and
// deleting two of them through the batch dialog removes them on the server
// and drops their local tracking references.
func TestRefParseFixSlashRemoteSidebarGroupingAndBatchDelete(t *testing.T) {
	repo, bareDir := slashRemoteFixture(t, "rpf-slash-batch")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if _, ok := h.ui.Find("team/x"); !ok {
		t.Fatalf("the remote team/x is missing from the sidebar; texts=%q", h.ui.Texts())
	}
	for _, rb := range []string{"team/x/alpha", "team/x/beta"} {
		if _, ok := h.ui.Find(rb); !ok {
			t.Fatalf("%s missing from the sidebar; texts=%q", rb, h.ui.Texts())
		}
	}

	selectRemoteBranchesForBatch(t, h, "team/x/alpha", "team/x/beta")
	chooseBatchItem(t, h, "team/x/alpha", "Delete 2 Remote Branches…")
	if !hasExactText(h.ui, "Delete Remote Branches") {
		t.Fatalf("Delete Remote Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Delete Remote Branches"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branches: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("batch delete of slash-remote branches failed: %v", err)
	}
	for _, br := range []string{"alpha", "beta"} {
		if bareHasBranch(t, bareDir, br) {
			t.Fatalf("team/x %s survived the confirmed batch delete on the server", br)
		}
		if trackingRefExists(t, repo, "team/x/"+br) {
			t.Fatalf("the tracking reference team/x/%s survived the delete", br)
		}
	}
}

// Deleting a batch of tags with the remote box ticked in a repository whose
// only remote is named with a slash deletes them on the team/x server
// instead of targeting a truncated team that does not exist.
func TestRefParseFixSlashOnlyRemoteBatchDeleteTags(t *testing.T) {
	repo := newGitRepo(t, "rpf-slash-tagdel")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.CreateTag("rel-1")
	repo.CreateTag("rel-2")
	bareDir := filepath.Join(t.TempDir(), "teamx.git")
	runGitCommand(t, "", "init", "-q", "--bare", bareDir)
	repo.Git("remote", "add", "team/x", bareDir)
	repo.Git("push", "-q", "team/x", "main:refs/heads/main",
		"refs/tags/rel-1:refs/tags/rel-1", "refs/tags/rel-2:refs/tags/rel-2")
	repo.Git("fetch", "-q", "team/x")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	selectTagsForBatch(t, h, "rel-1", "rel-2")
	chooseBatchItem(t, h, "rel-1", "Delete 2 Tags…")
	if !hasExactText(h.ui, "Delete Tags") {
		t.Fatalf("Delete Tags dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Also delete from remotes"); err != nil {
		t.Fatalf("tick remote deletion: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Delete Tags"); err != nil {
		t.Fatalf("click Confirm Delete Tags: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("batch tag delete with the remote box ticked failed: %v", err)
	}
	for _, tag := range []string{"rel-1", "rel-2"} {
		if tagRefExists(t, repo, tag) {
			t.Fatalf("%s survived the confirmed batch delete locally", tag)
		}
		if bareHasTag(t, bareDir, tag) {
			t.Fatalf("%s survived on the team/x server even though the remote box was ticked", tag)
		}
	}
}

// Batch-deleting remote branches whose names start with a dash removes them
// from the server and drops their tracking references, while the unchecked
// branch survives; the single-row Delete of a dash-leading branch removes
// it the same way.
func TestRefParseFixDashLeadingRemoteBranchDeletes(t *testing.T) {
	repo := newGitRepo(t, "rpf-dashbranch")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.Git("push", "-q", "origin",
		"main:refs/heads/-dash1", "main:refs/heads/-dash2", "main:refs/heads/keepme")
	repo.Git("fetch", "-q", "origin")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	selectRemoteBranchesForBatch(t, h, "origin/-dash1", "origin/-dash2")
	chooseBatchItem(t, h, "origin/-dash1", "Delete 2 Remote Branches…")
	if !hasExactText(h.ui, "Delete Remote Branches") {
		t.Fatalf("Delete Remote Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	// Uncheck origin/-dash2: it survives the batch for the single delete.
	if err := h.ui.Click("origin/-dash2"); err != nil {
		t.Fatalf("uncheck origin/-dash2 row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Delete Remote Branches"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branches: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("batch delete of dash-leading remote branches failed: %v", err)
	}
	if bareRefExists(t, bareDir, "refs/heads/-dash1") {
		t.Fatal("origin/-dash1 survived the confirmed batch delete on the server")
	}
	if trackingRefExists(t, repo, "origin/-dash1") {
		t.Fatal("the tracking reference origin/-dash1 survived the delete")
	}
	if !bareRefExists(t, bareDir, "refs/heads/-dash2") {
		t.Fatal("origin/-dash2 is gone even though it was unchecked")
	}
	if !bareHasBranch(t, bareDir, "keepme") {
		t.Fatal("keepme is gone even though it was never selected")
	}

	// The single delete of the surviving dash branch goes through the row's
	// own menu.
	if err := h.ui.RightClick("origin/-dash2"); err != nil {
		t.Fatalf("right-click origin/-dash2: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Delete 'origin/-dash2'…"); err != nil {
		t.Fatalf("choose Delete 'origin/-dash2'…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Delete Remote Branch") {
		t.Fatalf("Delete Remote Branch dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Delete Remote Branch"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branch: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("single delete of a dash-leading remote branch failed: %v", err)
	}
	if bareRefExists(t, bareDir, "refs/heads/-dash2") {
		t.Fatal("origin/-dash2 survived the confirmed single delete on the server")
	}
	if trackingRefExists(t, repo, "origin/-dash2") {
		t.Fatal("the tracking reference origin/-dash2 survived the single delete")
	}
}

// Deleting one remote branch of the slash-named remote team/x through the
// row's own menu deletes alpha on the server — not x/alpha of a truncated
// team — and drops the local tracking reference.
func TestRefParseFixSlashRemoteSingleDelete(t *testing.T) {
	repo, bareDir := slashRemoteFixture(t, "rpf-slash-single")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("team/x/alpha"); err != nil {
		t.Fatalf("right-click team/x/alpha: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Delete 'team/x/alpha'…"); err != nil {
		t.Fatalf("choose Delete 'team/x/alpha'…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Delete Remote Branch") {
		t.Fatalf("Delete Remote Branch dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Delete Remote Branch"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branch: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("single delete of a slash-remote branch failed: %v", err)
	}
	if bareHasBranch(t, bareDir, "alpha") {
		t.Fatal("alpha survived the confirmed single delete on the server")
	}
	if trackingRefExists(t, repo, "team/x/alpha") {
		t.Fatal("the tracking reference team/x/alpha survived the delete")
	}
	if !bareHasBranch(t, bareDir, "beta") {
		t.Fatal("beta is gone even though only alpha was deleted")
	}
	if !trackingRefExists(t, repo, "team/x/beta") {
		t.Fatal("the tracking reference team/x/beta is gone even though only alpha was deleted")
	}
}

// Checking out team/x/alpha through the row's Checkout menu opens the dialog
// with the local branch name alpha — the branch part after the whole remote
// name — not x/alpha cut at the first slash.
func TestRefParseFixSlashRemoteCheckoutDefaultName(t *testing.T) {
	repo, _ := slashRemoteFixture(t, "rpf-slash-checkout")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("team/x/alpha"); err != nil {
		t.Fatalf("right-click team/x/alpha: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Checkout…"); err != nil {
		t.Fatalf("choose Checkout…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Checkout Remote Branch") {
		t.Fatalf("Checkout Remote Branch dialog did not open; texts=%q", h.ui.Texts())
	}
	field, ok := h.ui.AccessByRole(ui.RoleTextField, "Local Branch Name")
	if !ok {
		t.Fatalf("Local Branch Name field missing; texts=%q", h.ui.Texts())
	}
	if field.Value != "alpha" {
		t.Fatalf("the default local branch name is %q, want alpha", field.Value)
	}
}

// A slash-named remote on a loopback SSH server groups its branches under
// team/x in the sidebar, a batch delete removes them on the server, and a
// server branch literally named HEAD lists as team/x/HEAD.
func TestRefParseFixSlashRemoteOverSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	bare := srv.InitBareRepo(t, "teamx")
	srv.RunGit(t, repo.Path, "remote", "add", "team/x", bare)
	for _, br := range []string{"alpha", "beta"} {
		srv.RunGit(t, repo.Path, "branch", br)
	}
	srv.RunGit(t, repo.Path, "push", "-q", "team/x",
		"alpha:refs/heads/alpha", "beta:refs/heads/beta", "main:refs/heads/HEAD")
	srv.RunGit(t, repo.Path, "fetch", "-q", "team/x")
	if strings.TrimSpace(srv.RunGit(t, repo.Path, "branch", "-r", "--list", "team/x/HEAD")) != "team/x/HEAD" {
		t.Fatal("fixture broken: git branch -r does not list team/x/HEAD")
	}

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()

	if _, ok := h.ui.Find("team/x"); !ok {
		t.Fatalf("the remote team/x is missing from the SSH sidebar; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("team/x/HEAD"); !ok {
		t.Fatalf("team/x/HEAD missing from the SSH sidebar; texts=%q", h.ui.Texts())
	}
	for _, rb := range []string{"team/x/alpha", "team/x/beta"} {
		if _, ok := h.ui.Find(rb); !ok {
			t.Fatalf("%s missing from the SSH sidebar; texts=%q", rb, h.ui.Texts())
		}
	}

	selectRemoteBranchesForBatch(t, h, "team/x/alpha", "team/x/beta")
	chooseBatchItem(t, h, "team/x/alpha", "Delete 2 Remote Branches…")
	if !hasExactText(h.ui, "Delete Remote Branches") {
		t.Fatalf("Delete Remote Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Delete Remote Branches"); err != nil {
		t.Fatalf("click Confirm Delete Remote Branches: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH batch delete of slash-remote branches failed: %v", err)
	}
	sshBranchExists := func(br string) bool {
		return strings.TrimSpace(srv.RunGit(t, bare, "branch", "--list", br)) != ""
	}
	for _, br := range []string{"alpha", "beta"} {
		if sshBranchExists(br) {
			t.Fatalf("team/x %s survived the confirmed batch delete on the SSH server", br)
		}
		// rev-parse exits non-zero when the reference is gone, so the check
		// runs through the shell to keep its answer.
		script := "git -C " + repo.Path + " rev-parse --verify --quiet refs/remotes/team/x/" + br + " >/dev/null 2>&1 && echo present || echo absent"
		if got := strings.TrimSpace(srv.RunShell(t, script)); got != "absent" {
			t.Fatalf("the tracking reference team/x/%s survived the delete: %s", br, got)
		}
	}
	if !sshBranchExists("HEAD") {
		t.Fatal("the server's HEAD branch is gone even though it was never selected")
	}
}
