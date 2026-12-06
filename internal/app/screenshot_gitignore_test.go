package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// setupScreenshotGitignoreTemplate captures the Add .gitignore Template
// dialog with the Go template chosen: its rules preview beside the
// template list and the count of untracked files they ignore underneath.
// The fixture's two generated files are exactly what the count reads, so
// the capture shows the count line instead of the empty or loading state.
func setupScreenshotGitignoreTemplate(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	detCommitFile(t, r, screenshotFixtureTime, "main.go", "package main\n\nfunc main() {\n\tprintln(greet(\"branchline\"))\n}\n", "seed program")
	r.WriteFile("coverage.txt", "mode: set\n")
	r.WriteFile("greeter.dylib", "binary\n")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()

	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDGitignoreTemplate)
	h.ui.Frame()
	if !gitignoreTemplateStateOf(h).open {
		t.Fatalf("gitignore-template scene: the dialog did not open; texts=%q", h.ui.Texts())
	}
	selectGitignoreTemplate(t, h, "Go")

	st := gitignoreTemplateStateOf(h)
	if st.selected < 0 || st.templates[st.selected].Name != "Go" {
		t.Fatalf("gitignore-template scene: selection = %d, want Go", st.selected)
	}
	for _, want := range []string{"Add .gitignore Template", "coverage.txt", "vendor/", "Ignores 2 untracked files.", "Cancel", "Add"} {
		if !h.ui.HasText(want) {
			t.Fatalf("gitignore-template scene missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, "Template Go"); !ok || !row.Selected {
		t.Fatalf("gitignore-template scene: the Go row is not the chosen one: %+v %v", row, ok)
	}
	return h
}
