package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// setupScreenshotApplyPatchDialog opens the Apply Patch dialog on the History
// page of the rich fixture repository with a mailbox patch that applies
// cleanly: the capture shows the file name, all four options unticked, the
// clean prediction line, and Create commits enabled because the patch carries
// a commit header. The patch is a format-patch of a scratch commit made on a
// detached HEAD on top of main, so its context matches the repository as it
// is, and the scratch commit's branch never enters the sidebar.
func setupScreenshotApplyPatchDialog(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")

	r.Git("checkout", "-q", "--detach")
	detCommitFile(t, r, screenshotFixtureTime.Add(7*time.Hour), "patchwork.txt", "patchwork\n", "Add patchwork notes")
	patch := r.Git("format-patch", "--stdout", "-1")
	r.Git("checkout", "-q", "main")
	if !strings.HasPrefix(patch, "From ") {
		t.Fatalf("fixture: no mailbox patch produced:\n%s", patch)
	}
	patchPath := filepath.Join(t.TempDir(), "series.patch")
	if err := os.WriteFile(patchPath, []byte(patch), 0o644); err != nil {
		t.Fatalf("write patch file: %v", err)
	}

	h := newSnapshotApp(t)
	rig := installMenuBar(h)
	h.openRepo(r.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "History")
	h.drain()

	stubPatchPicker(t, func() (string, error) { return patchPath, nil })
	clickMenuItem(t, rig, menuIDApplyPatch)
	h.drain()

	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("apply-patch state missing the clean prediction; texts=%q", h.ui.Texts())
	}
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !ok || box.Disabled {
		t.Fatalf("apply-patch state: Create commits = %+v found=%v, want enabled", box, ok)
	}
	return h
}
