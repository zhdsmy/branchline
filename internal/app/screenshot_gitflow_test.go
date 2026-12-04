package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// setupScreenshotGitFlowFinishRelease drives the Finish Release dialog open
// on release/1.2.0 with the tag input pre-filled from the version tag prefix:
// the capture shows the branch, the step list and the two checkboxes at
// their defaults.
func setupScreenshotGitFlowFinishRelease(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	r.CreateBranch("develop")
	r.Git("checkout", "-q", "develop")
	detCommitFile(t, r, screenshotFixtureTime.Add(7*time.Hour), "dev.txt", "develop work\n", "Develop iteration")
	r.Git("checkout", "-q", "-b", "release/1.2.0")
	detCommitFile(t, r, screenshotFixtureTime.Add(8*time.Hour), "rel.txt", "release notes\n", "Prepare the release")
	gitFlowConfigure(r)

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	// The finish entry of the header submenu opens the dialog: release/1.2.0
	// is the current branch.
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", "Finish Release 'release/1.2.0'…"); err != nil {
		t.Fatalf("choose Finish Release: %v\nmenu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Finish Release") {
		t.Fatalf("gitflow-finish-release state missing the dialog; texts=%q", h.ui.Texts())
	}
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Tag"); !ok || field.Value != "v1.2.0" {
		t.Fatalf("gitflow-finish-release tag prefill = %q found=%v, want v1.2.0", field.Value, ok)
	}
	return h
}
