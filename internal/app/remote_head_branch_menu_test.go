package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// remoteHeadBranchFixture builds a repository whose origin carries a branch
// literally named HEAD next to the ordinary feature and a nested x/HEAD
// branch, fetched in as plain tracking references. The fetch URL is a hosted
// one while pushes land in a real local bare repository, so the menus see a
// hosted remote and the whole fixture works offline.
func remoteHeadBranchFixture(t *testing.T, name, hostedURL string) (*gitRepoFixture, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	runGitCommand(t, bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
	repo.Git("push", "-q", "origin", "main:refs/heads/HEAD", "main:refs/heads/feature", "main:refs/heads/x/HEAD")
	repo.Git("fetch", "-q", "origin")
	repo.Git("remote", "set-url", "origin", hostedURL)
	repo.Git("remote", "set-url", "--push", "origin", bareDir)
	return repo, bareDir
}

// assertRemoteHeadBranchMenu checks the one branch's context menu against
// the rules for a remote branch literally named HEAD: checking it out,
// pulling it by its short name, and opening its hosted page are all ambiguous
// with the remote's default branch, so only Delete stays — its refspec names
// the exact refs/heads/HEAD reference.
func assertRemoteHeadBranchMenu(t *testing.T, h *testHarness, row, deleteItem string) {
	t.Helper()
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click %s: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	h.ui.Frame()
	menu := h.ui.Menu()
	for _, hidden := range []string{"Checkout…", "Pull into 'main'…", "View on 'GitHub'"} {
		if slices.Contains(menu, hidden) {
			t.Fatalf("%s menu shows %q even though the short name cannot mean this branch; menu=%q", row, hidden, menu)
		}
	}
	if !slices.Contains(menu, deleteItem) {
		t.Fatalf("%s menu is missing %q, the one unambiguous action on it; menu=%q", row, deleteItem, menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// assertOrdinaryRemoteBranchMenu checks that an ordinary remote branch keeps
// Checkout, Pull into, View on, and Delete in its context menu.
func assertOrdinaryRemoteBranchMenu(t *testing.T, h *testHarness, row, deleteItem string) {
	t.Helper()
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click %s: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	h.ui.Frame()
	menu := h.ui.Menu()
	for _, want := range []string{"Checkout…", "Pull into 'main'…", "View on 'GitHub'", deleteItem} {
		if !slices.Contains(menu, want) {
			t.Fatalf("%s menu is missing %q; menu=%q", row, want, menu)
		}
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// chooseRemoteBranchDelete opens the remote branch row's Delete confirmation
// and confirms it, draining the worker.
func chooseRemoteBranchDelete(t *testing.T, h *testHarness, row, deleteItem string) {
	t.Helper()
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click %s: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem(deleteItem); err != nil {
		t.Fatalf("choose %s: %v; menu=%q", deleteItem, err, h.ui.Menu())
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
		t.Fatalf("delete of %s failed: %v", row, err)
	}
}

// A remote branch literally named HEAD offers only Delete in its context
// menu — checkout, pull, and the hosted page of the short name HEAD all
// resolve to the remote's default branch instead — and confirming the delete
// removes exactly refs/heads/HEAD on the server while the other branches and
// the server's own HEAD symbolic reference stay untouched.
func TestRemoteHeadBranchMenuLocal(t *testing.T) {
	repo, bareDir := remoteHeadBranchFixture(t, "rhmenu-local", "https://github.com/owner/repo.git")

	h := newTestApp(t)
	closeSync(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("snapshot load failed: %v", err)
	}

	assertRemoteHeadBranchMenu(t, h, "origin/HEAD", "Delete 'origin/HEAD'…")
	assertOrdinaryRemoteBranchMenu(t, h, "origin/feature", "Delete 'origin/feature'…")
	assertOrdinaryRemoteBranchMenu(t, h, "origin/x/HEAD", "Delete 'origin/x/HEAD'…")

	chooseRemoteBranchDelete(t, h, "origin/HEAD", "Delete 'origin/HEAD'…")

	if bareRefExists(t, bareDir, "refs/heads/HEAD") {
		t.Fatal("refs/heads/HEAD survived the confirmed delete on the server")
	}
	for _, ref := range []string{"refs/heads/feature", "refs/heads/main", "refs/heads/x/HEAD"} {
		if !bareRefExists(t, bareDir, ref) {
			t.Fatalf("%s is gone even though only HEAD was deleted", ref)
		}
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "symbolic-ref", "HEAD")); got != "refs/heads/main" {
		t.Fatalf("the server's own HEAD symbolic reference = %q, want refs/heads/main unchanged", got)
	}
}

// The same rules hold over loopback SSH for a slash-named remote: team/x/HEAD
// is a remote branch named HEAD of the remote team/x, so its menu drops every
// action but Delete, while team/x/feature keeps all four.
func TestRemoteHeadBranchMenuSlashRemoteOverSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	bare := srv.InitBareRepo(t, "teamx")
	srv.RunGit(t, repo.Path, "remote", "add", "team/x", bare)
	srv.RunGit(t, repo.Path, "push", "-q", "team/x",
		"main:refs/heads/main", "main:refs/heads/HEAD", "main:refs/heads/feature")
	srv.RunGit(t, repo.Path, "fetch", "-q", "team/x")
	if strings.TrimSpace(srv.RunGit(t, repo.Path, "branch", "-r", "--list", "team/x/HEAD")) != "team/x/HEAD" {
		t.Fatal("fixture broken: git branch -r does not list team/x/HEAD")
	}
	// The menus only offer View on for a hosted remote: the fetch URL reads
	// as one while pushes keep landing in the SSH bare repository.
	srv.RunGit(t, repo.Path, "remote", "set-url", "team/x", "https://github.com/owner/repo.git")
	srv.RunGit(t, repo.Path, "remote", "set-url", "--push", "team/x", bare)

	serverRef := func(ref string) string {
		script := "git -C " + git.ShellQuote(bare) + " rev-parse --verify --quiet " + git.ShellQuote(ref) + " >/dev/null 2>&1 && echo present || echo absent"
		return strings.TrimSpace(srv.RunShell(t, script))
	}
	if got := serverRef("refs/heads/HEAD"); got != "present" {
		t.Fatalf("fixture broken: the server's refs/heads/HEAD is %s", got)
	}
	symrefBefore := strings.TrimSpace(srv.RunGit(t, bare, "symbolic-ref", "HEAD"))
	if symrefBefore != "refs/heads/main" {
		t.Fatalf("fixture broken: the server's HEAD symbolic reference = %q, want refs/heads/main", symrefBefore)
	}

	h := newTestApp(t)
	closeSync(t, h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("snapshot load failed: %v", err)
	}

	assertRemoteHeadBranchMenu(t, h, "team/x/HEAD", "Delete 'team/x/HEAD'…")
	assertOrdinaryRemoteBranchMenu(t, h, "team/x/feature", "Delete 'team/x/feature'…")

	chooseRemoteBranchDelete(t, h, "team/x/HEAD", "Delete 'team/x/HEAD'…")

	if got := serverRef("refs/heads/HEAD"); got != "absent" {
		t.Fatalf("refs/heads/HEAD survived the confirmed delete on the SSH server: %s", got)
	}
	for _, ref := range []string{"refs/heads/feature", "refs/heads/main"} {
		if got := serverRef(ref); got != "present" {
			t.Fatalf("%s is %s even though only HEAD was deleted", ref, got)
		}
	}
	if got := strings.TrimSpace(srv.RunGit(t, bare, "symbolic-ref", "HEAD")); got != symrefBefore {
		t.Fatalf("the server's own HEAD symbolic reference = %q, want %q unchanged", got, symrefBefore)
	}
}
