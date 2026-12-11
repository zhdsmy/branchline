package app

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/github"
)

// setupScreenshotSidebarPullRequests captures the Pull Requests section of
// a repository on github.com: a pull request, a draft, and one whose title
// the row cuts short.
func setupScreenshotSidebarPullRequests(t *testing.T) *testHarness {
	t.Helper()
	repo := newGitRepo(t, "branchline")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("remote", "add", "origin", "https://github.com/octo/demo.git")

	h := newSnapshotApp(t)
	installPullRequestsFetch(h, fixedPulls(
		github.PullRequest{Number: 42, Title: "Show pull requests in the sidebar", Author: "alice", Head: "sidebar-prs", HeadRepo: "octo/demo", Base: "main"},
		github.PullRequest{Number: 39, Title: "Tidy the toolbar icons", Author: "bob", Draft: true, Head: "icons", HeadRepo: "bob/demo", Base: "main"},
		github.PullRequest{Number: 35, Title: "Keep the window size when a repository opens in a new tab", Author: "carol", Head: "window-size", HeadRepo: "octo/demo", Base: "main"},
	))
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.drain()
	for _, want := range []string{"Pull Requests", "#42", "Draft"} {
		if countAccessNamed(h.ui, want) == 0 && !h.ui.HasText(want) {
			t.Fatalf("sidebar-pull-requests state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}
