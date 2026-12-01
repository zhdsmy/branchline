package app

import (
	"strings"
	"testing"
	"time"
)

// setupScreenshotHistoryCompareTree captures the two-commit comparison with
// its changed files as a tree: two nested folder levels under services, a
// wider folder of two files, the wider folder collapsed and the diff of the
// selected file filling the right pane. Every commit carries a fixed
// committer date and the interactions — choosing the pair, switching the
// view, collapsing the folder — go through their real controls.
func setupScreenshotHistoryCompareTree(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	base := screenshotFixtureTime
	c1 := detCommitFile(t, r, base, "README.md", "# Branchline fixture\n\nA deterministic repository for UI screenshots.\n", "Initial project skeleton")

	// The target commit changes a two-level folder tree, a wider folder of
	// two files and a root file, so the comparison tree shows nesting, the
	// counts and a depth-0 file.
	files := map[string]string{
		"services/api/server/handler.go": "package server\n\nfunc handle() {\n\trespond()\n}\n",
		"services/api/server/routes.go":  "package server\n\nfunc routes() {\n\tmount()\n}\n",
		"services/web/app/main.ts":       "export function main() {\n\tboot()\n}\n",
		"docs/guide/intro.md":            "# Guide\n\nGetting started.\n",
		"docs/guide/usage.md":            "# Usage\n\nUse it well.\n",
		"notes.txt":                      "the plan\n",
	}
	paths := make([]string, 0, len(files))
	for path, content := range files {
		r.WriteFile(path, content)
		paths = append(paths, path)
	}
	r.Git(append([]string{"add", "--"}, paths...)...)
	r.gitAt(base.Add(time.Hour), "commit", "-q", "-m", "Build the services and write the guide")
	c2 := strings.TrimSpace(r.Git("rev-parse", "HEAD"))

	h := newSnapshotApp(t)
	openHistoryPage(t, h, r.StoreRepo())
	h.drain()
	selectComparePair(t, h, c2, "Build the services and write the guide", c1, "Initial project skeleton")
	mustSnapshotClick(t, h, "Show as Tree")
	h.ui.Frame()
	mustSnapshotClick(t, h, "Folder docs/guide, 2 files")
	h.ui.Frame()
	mustSnapshotClick(t, h, fileRowLabel("services/api/server/handler.go"))
	h.drain()

	for _, want := range []string{"Folder services/api/server, 2 files", "Folder docs/guide, 2 files"} {
		if _, ok := historyFolderShown(h, want); !ok {
			t.Fatalf("history-compare-tree state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if historyFileRowShown(h, "docs/guide/intro.md") {
		t.Fatalf("history-compare-tree state did not collapse the docs folder; texts=%q", h.ui.Texts())
	}
	if got := h.app.historyView.diff.req.File.Path; got != "services/api/server/handler.go" {
		t.Fatalf("history-compare-tree state diff path = %q, want services/api/server/handler.go", got)
	}
	return h
}
