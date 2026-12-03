package app

// UI tests of the issue tracker links in commit messages: the rules load in
// the background when a repository opens, matching text in the History and
// search commit details renders as a link, clicking it opens the substituted
// URL, and without rules the details render exactly as before.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// writeCloneTrackerRules writes a clone-local issuetracker file into the
// fixture's git directory.
func writeCloneTrackerRules(t *testing.T, repo *gitRepoFixture, content string) {
	t.Helper()
	gitDir := repo.Path() + "/.git"
	if err := os.WriteFile(filepath.Join(gitDir, "issuetracker"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// accessLink finds the accessibility node of the link showing text.
func accessLink(t *testing.T, h *testHarness, text string) ui.AccessInfo {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleLink, text)
	if !ok {
		t.Fatalf("no link showing %q; texts=%q", text, h.ui.Texts())
	}
	return info
}

// clickAccess clicks the center of an accessibility node.
func clickAccess(t *testing.T, h *testHarness, info ui.AccessInfo) {
	t.Helper()
	h.ui.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	h.ui.Frame()
}

// With a clone-local rule in place, the History commit detail links the
// matching text of the subject and the body, and clicking a link opens the
// URL with the groups substituted.
func TestIssueLinksInHistoryDetail(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "il-hist")
	writeCloneTrackerRules(t, repo, "[issuetracker \"x\"]\n\tregex = \"#(\\\\d+)\"\n\turl = https://tracker.example.com/issues/$1\n")
	hash := repo.CommitFile("a.txt", "one\n", "fix #42 now\n\nmore about #43 here")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()

	clickCommitRow(t, h, hash, "fix #42 now")
	h.ui.Frame()
	h.drain()

	link42 := accessLink(t, h, "#42")
	link43 := accessLink(t, h, "#43")

	clickAccess(t, h, link42)
	urls := h.ui.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://tracker.example.com/issues/42" {
		t.Fatalf("opened URLs = %v, want the substituted issue URL", urls)
	}
	clickAccess(t, h, link43)
	urls = h.ui.OpenedURLs()
	if len(urls) != 2 || urls[1] != "https://tracker.example.com/issues/43" {
		t.Fatalf("opened URLs after body link = %v", urls)
	}
}

// The search result detail shows the same links.
func TestIssueLinksInSearchDetail(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "il-search")
	writeCloneTrackerRules(t, repo, "[issuetracker \"x\"]\n\tregex = \"#(\\\\d+)\"\n\turl = https://tracker.example.com/issues/$1\n")
	hash := repo.CommitFile("a.txt", "one\n", "fix #77 now")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	openSearchView(t, h)
	submitSearchQuery(t, h, "#77")
	h.drain()

	if err := h.ui.Click(searchRowLabel(hash, "fix #77 now")); err != nil {
		t.Fatalf("click the search result row: %v; texts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	link := accessLink(t, h, "#77")
	clickAccess(t, h, link)
	urls := h.ui.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://tracker.example.com/issues/77" {
		t.Fatalf("opened URLs = %v", urls)
	}
}

// Shared rules of the working tree's .issuetracker link too, and a
// clone-local rule matching at the same position wins over the shared one.
func TestIssueLinksSharedAndCloneOrder(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "il-shared")
	repo.WriteFile(".issuetracker", "[issuetracker \"s\"]\n\tregex = \"#(\\\\d+)\"\n\turl = https://shared.example.com/$1\n")
	writeCloneTrackerRules(t, repo, "[issuetracker \"c\"]\n\tregex = \"#(\\\\d+)\"\n\turl = https://clone.example.com/$1\n")
	hash := repo.CommitFile("a.txt", "one\n", "fix #42")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	clickCommitRow(t, h, hash, "fix #42")
	h.ui.Frame()
	h.drain()

	clickAccess(t, h, accessLink(t, h, "#42"))
	urls := h.ui.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://clone.example.com/42" {
		t.Fatalf("opened URLs = %v, want the clone rule ahead of the shared one", urls)
	}
}

// Without any rules the detail renders the message as before: no link at
// all, and the exact subject text shows.
func TestIssueLinksAbsentWithoutRules(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "il-none")
	hash := repo.CommitFile("a.txt", "one\n", "fix #42 now")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	clickCommitRow(t, h, hash, "fix #42 now")
	h.ui.Frame()
	h.drain()

	if _, ok := h.ui.AccessByRole(ui.RoleLink, "#42"); ok {
		t.Fatal("a link showed although no rules exist")
	}
	if !h.ui.HasText("fix #42 now") {
		t.Fatalf("the subject text is missing; texts=%q", h.ui.Texts())
	}
	if got := len(h.ui.OpenedURLs()); got != 0 {
		t.Fatalf("opened URLs = %d, want none", got)
	}
}
