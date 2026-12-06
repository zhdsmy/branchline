package app

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// setupScreenshotHistoryAllFiles captures the History commit detail in the
// All Files view: the whole tree of the repository at the commit with the
// chain of folders expanded one level deep, and the content of the selected
// twenty-line file filling the right pane. Every commit carries a fixed
// committer date and the interactions — choosing the commit, switching the
// view, expanding the folders, selecting the file — go through their real
// controls.
func setupScreenshotHistoryAllFiles(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	base := screenshotFixtureTime
	detCommitFile(t, r, base, "README.md", "# Branchline fixture\n\nA deterministic repository for UI screenshots.\n", "Initial project skeleton")

	// One commit with a chain of folders, a wider folder, a root file and
	// the twenty-line file the content pane shows.
	var render strings.Builder
	render.WriteString("package main\n")
	for i := 2; i <= 20; i++ {
		fmt.Fprintf(&render, "\nfunc render%d() {\n\tprintln(%d)\n}\n", i, i)
	}
	files := map[string]string{
		"src/core/engine/main.go":   "package main\n\nfunc main() {\n\trun()\n}\n",
		"src/core/engine/render.go": render.String(),
		"docs/guide/intro.md":       "# Guide\n\nGetting started.\n",
		"docs/guide/usage.md":       "# Usage\n\nUse it well.\n",
		"notes.txt":                 "the plan\n",
	}
	for path, content := range files {
		r.WriteFile(path, content)
	}
	r.Git("add", "--", "src/core/engine/main.go", "src/core/engine/render.go", "docs/guide/intro.md", "docs/guide/usage.md", "notes.txt")
	r.gitAt(base.Add(time.Hour), "commit", "-q", "-m", "Build the engine and write the guide")
	head := strings.TrimSpace(r.Git("rev-parse", "HEAD"))

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "History")
	h.drain()
	mustSnapshotClick(t, h, commitRowLabel(head, "Build the engine and write the guide"))
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	for _, folder := range []string{"Folder src", "Folder src/core", "Folder src/core/engine"} {
		mustSnapshotClick(t, h, folder)
		h.ui.Frame()
	}
	mustSnapshotClick(t, h, fileRowLabel("src/core/engine/render.go"))
	h.drain()
	h.ui.Frame()

	st := &h.app.historyView.filesView
	if st.contentPath != "src/core/engine/render.go" || len(st.contentLines) == 0 {
		t.Fatalf("history-all-files state content = %q with %d lines; texts=%q", st.contentPath, len(st.contentLines), h.ui.Texts())
	}
	for _, want := range []string{"Folder src", "Folder src/core", "Folder docs", "package main"} {
		if !h.ui.HasText(want) {
			t.Fatalf("history-all-files state missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	return h
}
