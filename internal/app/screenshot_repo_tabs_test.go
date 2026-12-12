package app

import (
	"testing"
)

// setupScreenshotRepoTabs captures the repository tab strip with four
// tabs — three repositories and one empty New Tab — with the first
// repository's tab active. The second has uncommitted changes and a write
// that finished in the background, the third one that failed there, so the
// strip shows each of its dots. The capture keeps only the strip and the
// floating top bar: the strip is the whole point of the scene, and the
// pages beneath it are the other scenes' territory.
func setupScreenshotRepoTabs(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	docs := newDetGitRepo(t, "docs-site")
	detCommitFile(t, docs, screenshotFixtureTime, "index.md", "# Docs\n", "Initial docs")
	docs.WriteFile("draft.md", "# Draft\n")
	api := newDetGitRepo(t, "api-server")
	detCommitFile(t, api, screenshotFixtureTime, "main.go", "package main\n", "Initial server")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()

	for _, repo := range []*gitRepoFixture{docs, api} {
		h.app.newTab()
		h.drain()
		h.openRepo(repo.StoreRepo())
		h.drain()
	}

	h.app.newTab()
	h.drain()
	if !h.ui.HasText("No Repository Open") {
		t.Fatalf("the empty tab does not show the empty page; texts=%q", h.ui.Texts())
	}

	h.app.switchTab(0)
	h.drain()
	h.app.tabs[1].mark = tabMarkFinished
	h.app.tabs[2].mark = tabMarkFailed
	h.ui.Frame()
	if got := tabsWithDot(t, h, dotUncommitted); len(got) != 1 || got[0] != "docs-site" {
		t.Fatalf("repo-tabs state: tabs with uncommitted changes = %q, want [docs-site]", got)
	}
	for _, want := range []string{"Tab 'branchline'", "Tab 'docs-site'", "Tab 'api-server'", "Tab 'New Tab'"} {
		found := false
		for _, n := range tabStripNodes(t, h) {
			if n.Name == want {
				found = true
			}
		}
		if !found {
			names := []string{}
			for _, n := range tabStripNodes(t, h) {
				names = append(names, n.Name)
			}
			t.Fatalf("repo-tabs state missing %q; tabs = %q", want, names)
		}
	}
	return h
}

func setupScreenshotCompactTabs(t *testing.T) *testHarness {
	t.Helper()
	h := newSnapshotApp(t)
	for i, name := range []string{"docs", "client", "tools", "api", "server", "ui", "tests", "web", "infra", "branchline"} {
		if i > 0 {
			h.app.newTab()
		}
		h.openRepo(newDetGitRepo(t, name).StoreRepo())
		h.drain()
	}
	h.ui.SetSize(880, 580)
	h.ui.Frame()
	return h
}

func setupScreenshotRemoveDraft(t *testing.T) *testHarness {
	t.Helper()
	h := setupScreenshotRepoTabs(t)
	h.app.tabs[1].ui.changesView.message = "Update documentation"
	h.app.removeRepo(h.app.reposUI(), h.app.tabs[1].session.Meta())
	h.ui.Frame()
	if !h.ui.HasText("Remove Repository from List?") {
		t.Fatal("missing draft warning")
	}
	return h
}
