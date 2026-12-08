package app

import (
	"testing"
)

// setupScreenshotRepoTabs captures the repository tab strip with three
// tabs — two repositories and one empty New Tab — with the first
// repository's tab active. The capture keeps only the strip and the
// floating top bar: the strip is the whole point of the scene, and the
// pages beneath it are the other scenes' territory.
func setupScreenshotRepoTabs(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	docs := newDetGitRepo(t, "docs-site")
	detCommitFile(t, docs, screenshotFixtureTime, "index.md", "# Docs\n", "Initial docs")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()

	h.app.newTab()
	h.drain()
	h.openRepo(docs.StoreRepo())
	h.drain()

	h.app.newTab()
	h.drain()
	if !h.ui.HasText("No Repository Open") {
		t.Fatalf("the empty tab does not show the empty page; texts=%q", h.ui.Texts())
	}

	h.app.switchTab(0)
	h.drain()
	for _, want := range []string{"Tab 'branchline'", "Tab 'docs-site'", "Tab 'New Tab'"} {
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
