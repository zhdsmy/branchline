package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// rightClickCommitRow opens the context menu of the commit row as a user
// does: a real secondary click on the row's accessibility label.
func rightClickCommitRow(t *testing.T, h *testHarness, hash, subject string) {
	t.Helper()
	row := commitRowLabel(hash, subject)
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
}

// chooseViewOnService chooses View on '<service>' from the open menu and
// runs the frame that opens the page.
func chooseViewOnService(t *testing.T, h *testHarness, service string) {
	t.Helper()
	if err := h.ui.ChooseMenuItem("View on '" + service + "'"); err != nil {
		t.Fatalf("choose View on '%s': %v\nmenu=%q", service, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// openHostedHistory opens the fixture, drains its load and shows the
// History page, where the commit rows live.
func openHostedHistory(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()
}

// View on '<service>' of a commit row opens the commit page of the row the
// click landed on — never the selected one — and sits after Copy as Patch
// behind its own separator, before the separator of the copy items.
func TestRemoteWebCommitMenuOpensPage(t *testing.T) {
	repo, _ := hostedRepoFixture(t, "web-commit-open", "https://github.com/example/demo.git")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")
	tip := repo.CommitFile("tip.txt", "tip\n", "tip commit")

	h := openHostedRepo(t, repo)
	openHostedHistory(t, h)
	opened := captureRemoteWebOpener(t, h)

	// Select the tip, then right-click the older commit.
	clickCommitRow(t, h, tip, "tip commit")
	h.drain()
	rightClickCommitRow(t, h, c1, "base commit")

	menu := h.ui.Menu()
	viewIdx := slices.Index(menu, "View on 'GitHub'")
	copyIdx := slices.Index(menu, "Copy as Patch")
	if copyIdx < 0 || viewIdx != copyIdx+2 || copyIdx+1 >= len(menu) || menu[copyIdx+1] != "-" {
		t.Fatalf("menu %q: View on 'GitHub' at %d, want one separator after Copy as Patch at %d", menu, viewIdx, copyIdx)
	}
	if viewIdx < 0 || viewIdx+2 >= len(menu) || menu[viewIdx+1] != "-" || menu[viewIdx+2] != "Copy Commit SHA" {
		t.Fatalf("menu %q: View on 'GitHub' not followed by the copy items' separator", menu)
	}

	chooseViewOnService(t, h, "GitHub")
	want := "https://github.com/example/demo/commit/" + c1
	if !slices.Equal(*opened, []string{want}) {
		t.Fatalf("opened = %q, want %q — the right-clicked row's commit page, not the selected %s", *opened, want, tip)
	}
}

// Without the injected opener the same choice travels the production path:
// the frame's ui.Context opens the URL, which the headless tester records
// without any browser.
func TestRemoteWebCommitMenuProductionOpener(t *testing.T) {
	repo, _ := hostedRepoFixture(t, "web-commit-prod", "https://github.com/example/demo.git")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")

	h := openHostedRepo(t, repo)
	openHostedHistory(t, h)

	rightClickCommitRow(t, h, c1, "base commit")
	chooseViewOnService(t, h, "GitHub")
	want := "https://github.com/example/demo/commit/" + c1
	if got := h.ui.OpenedURLs(); !slices.Equal(got, []string{want}) {
		t.Fatalf("OpenedURLs = %q, want %q", got, want)
	}
}

// When origin is a plain local path the page targets the first hosted
// remote of the snapshot — here upstream, hosted on GitLab.
func TestRemoteWebCommitMenuUnhostedOriginFallsBack(t *testing.T) {
	repo, originBare := hostedRepoFixture(t, "web-commit-local-origin", "https://github.com/example/demo.git")
	upstreamBare := newBareRemote(t, repo, "upstream-bare")
	repo.Git("remote", "add", "upstream", upstreamBare)
	repo.Git("fetch", "-q", "upstream")
	repo.Git("remote", "set-url", "upstream", "https://gitlab.com/example/demo.git")
	repo.Git("remote", "set-url", "--push", "upstream", upstreamBare)
	// origin becomes a plain local path — fetchable, but nothing a browser
	// could open.
	repo.Git("remote", "set-url", "origin", originBare)
	c1 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openHostedRepo(t, repo)
	openHostedHistory(t, h)
	opened := captureRemoteWebOpener(t, h)

	rightClickCommitRow(t, h, c1, "initial commit")
	chooseViewOnService(t, h, "GitLab")
	want := "https://gitlab.com/example/demo/-/commit/" + c1
	if !slices.Equal(*opened, []string{want}) {
		t.Fatalf("opened = %q, want %q", *opened, want)
	}
}

// With origin and another hosted remote both present, both View on '<service>'
// and Push and Create Pull Request default to origin, not the first remote of
// the snapshot's order.
func TestRemoteWebCommitMenuOriginPreferred(t *testing.T) {
	repo, _ := hostedRepoFixture(t, "web-commit-origin-pref", "https://github.com/example/demo.git")
	// aaaa sorts before origin in the reference scan, so the snapshot lists
	// it first; picking the first hosted remote would pick it — only the
	// origin preference lands on GitHub.
	aaaaBare := newBareRemote(t, repo, "aaaa-bare")
	repo.Git("remote", "add", "aaaa", aaaaBare)
	repo.Git("fetch", "-q", "aaaa")
	repo.Git("remote", "set-url", "aaaa", "https://gitlab.com/example/demo.git")
	repo.Git("remote", "set-url", "--push", "aaaa", aaaaBare)
	repo.Git("branch", "feature")
	c1 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openHostedRepo(t, repo)
	openHostedHistory(t, h)
	opened := captureRemoteWebOpener(t, h)

	rightClickCommitRow(t, h, c1, "initial commit")
	chooseViewOnService(t, h, "GitHub")
	want := "https://github.com/example/demo/commit/" + c1
	if !slices.Equal(*opened, []string{want}) {
		t.Fatalf("opened = %q, want %q — origin's service, not the first listed remote's", *opened, want)
	}

	// Push and Create Pull Request shares preferredHostedRemote: with aaaa
	// sorted before origin, the dialog must still default to origin (GitHub).
	openPushPRDialog(t, h, "feature")
	sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "Push PR Remote")
	if !ok || sel.Value != "origin (GitHub)" {
		t.Fatalf("Push PR Remote default = (%q, ok=%v), want %q", sel.Value, ok, "origin (GitHub)")
	}
	clickDialogButton(t, h, "Cancel")
}

// A repository without a hosted remote offers no web group at all: no item
// named View on appears, no extra separator joins, and Copy as Patch still
// ends directly in the copy tail, as the menu did before this entry.
func TestRemoteWebCommitMenuHiddenWithoutHostedRemote(t *testing.T) {
	repo := newGitRepo(t, "web-commit-hidden")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	rightClickCommitRow(t, h, c1, "base commit")
	menu := h.ui.Menu()
	for _, item := range menu {
		if strings.HasPrefix(item, "View on ") {
			t.Fatalf("menu %q offers View on without a hosted remote", menu)
		}
	}
	if len(menu) < 5 {
		t.Fatalf("menu %q too short to hold Copy as Patch and the copy tail", menu)
	}
	tail := menu[len(menu)-4:]
	if tail[0] != "-" || tail[1] != "Copy Commit SHA" || tail[2] != "Copy Commit Subject" || tail[3] != "Copy Commit Info" {
		t.Fatalf("menu %q no longer ends with separator + the three copy items", menu)
	}
	if menu[len(menu)-5] != "Copy as Patch" {
		t.Fatalf("menu %q: Copy as Patch no longer directly precedes the copy tail — the hidden group left a separator behind", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Opening a web page touches nothing of the repository, so the entry stays
// enabled while a write is in flight and opens the page all the same.
func TestRemoteWebCommitMenuEnabledWhileBusy(t *testing.T) {
	repo, _ := hostedRepoFixture(t, "web-commit-busy", "https://github.com/example/demo.git")
	c1 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("pending.txt", "pending\n")

	h := openHostedRepo(t, repo)
	opened := captureRemoteWebOpener(t, h)
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()

	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage pending.txt"); err != nil {
		t.Fatalf("click Stage pending.txt: %v", err)
	}
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the stage worker is held")
	}

	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History while busy: %v", err)
	}
	h.ui.Frame()
	rightClickCommitRow(t, h, c1, "initial commit")
	chooseViewOnService(t, h, "GitHub")
	want := "https://github.com/example/demo/commit/" + c1
	if !slices.Equal(*opened, []string{want}) {
		t.Fatalf("opened while busy = %q, want %q", *opened, want)
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
}

// On a loopback SSH repository the entry opens the commit page of the
// insteadOf-expanded remote URL, exactly as the sidebar's View on does.
func TestRemoteWebCommitMenuLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	c1 := remoteCommitFile(t, srv, repo.Path, "f.txt", "v1\n", "add f over ssh")
	srv.RunGit(t, repo.Path, "config", "url.https://github.com/example/.insteadOf", "gh:")
	srv.RunGit(t, repo.Path, "remote", "add", "origin", "gh:demo.git")

	h := newTestApp(t, repo)
	closeSync(t, h)
	opened := captureRemoteWebOpener(t, h)
	openSSHHistoryPage(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if got := h.app.session.Snapshot().RemoteURLs["origin"]; got != "https://github.com/example/demo.git" {
		t.Fatalf("snapshot URL = %q, want the insteadOf expansion", got)
	}

	rightClickCommitRow(t, h, c1, "add f over ssh")
	chooseViewOnService(t, h, "GitHub")
	want := "https://github.com/example/demo/commit/" + c1
	if !slices.Equal(*opened, []string{want}) {
		t.Fatalf("opened = %q, want %q", *opened, want)
	}
}

// The commit page of every hosting service carries the full hash verbatim in
// the service's own URL shape: GitHub and Gitea under /commit/, GitLab under
// /-/commit/ even for repositories several groups deep, Bitbucket under
// /commits/. A 64 character hash stays whole — nothing is shortened.
func TestRemoteWebCommitPages(t *testing.T) {
	const hash40 = "0123456789abcdef0123456789abcdef01234567"
	const hash64 = "0123456789abcdef0123456789abcdef012345670123456789abcdef01234567"
	cases := []struct {
		name, rawurl, hash, want string
	}{
		{"github", "https://github.com/owner/repo.git", hash40,
			"https://github.com/owner/repo/commit/" + hash40},
		{"gitlab subgroup", "https://gitlab.com/group/sub/repo.git", hash40,
			"https://gitlab.com/group/sub/repo/-/commit/" + hash40},
		{"bitbucket", "https://bitbucket.org/owner/repo.git", hash40,
			"https://bitbucket.org/owner/repo/commits/" + hash40},
		{"gitea", "https://gitea.example.com/owner/repo.git", hash40,
			"https://gitea.example.com/owner/repo/commit/" + hash40},
		{"github sha256", "https://github.com/owner/repo.git", hash64,
			"https://github.com/owner/repo/commit/" + hash64},
		{"github strips credentials", "https://user:s3cr3t@github.com/owner/repo.git?token=x#frag", hash40,
			"https://github.com/owner/repo/commit/" + hash40},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, ok := parseHostedRepo(tc.rawurl)
			if !ok {
				t.Fatalf("parseHostedRepo(%q) = false", tc.rawurl)
			}
			if got := repo.commitPage(tc.hash); got != tc.want {
				t.Fatalf("commitPage = %q, want %q", got, tc.want)
			}
		})
	}
}
