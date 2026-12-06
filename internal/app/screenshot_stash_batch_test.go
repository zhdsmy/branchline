package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// setupScreenshotDropStashesDialog captures the Drop Stashes confirmation
// of a three-entry stash with two rows checked: the right-clicked entry
// pre-checked and one more ticked, the warning underneath, and the counted
// destructive confirmation.
func setupScreenshotDropStashesDialog(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "branchline")
	detCommitFile(t, r, screenshotFixtureTime, "alpha.txt", "alpha base\n", "seed alpha")
	r.WriteFile("alpha.txt", "alpha base\nfirst touch\n")
	r.gitAt(screenshotFixtureTime.Add(time.Hour), "stash", "push", "-q", "--include-untracked", "-m", "wip one")
	r.WriteFile("alpha.txt", "alpha base\nsecond touch\n")
	r.gitAt(screenshotFixtureTime.Add(2*time.Hour), "stash", "push", "-q", "--include-untracked", "-m", "wip two")
	r.WriteFile("alpha.txt", "alpha base\nthird touch\n")
	r.gitAt(screenshotFixtureTime.Add(3*time.Hour), "stash", "push", "-q", "--include-untracked", "-m", "wip three")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	if err := h.ui.RightClick("Stash stash@{1}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Drop Stashes…"); err != nil {
		t.Fatalf("choose Drop Stashes…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if err := h.ui.Click("Drop stash@{0}"); err != nil {
		t.Fatalf("tick stash@{0}: %v", err)
	}
	h.ui.Frame()
	if !h.ui.HasText("Dropping permanently deletes the checked stashes") {
		t.Fatalf("drop-stashes-dialog state missing its warning; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Drop Stashes"); !ok {
		t.Fatalf("drop-stashes-dialog state missing the confirmation button; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("Drop 2 Stashes"); !ok {
		t.Fatalf("drop-stashes-dialog state missing the counted confirmation; texts=%q", h.ui.Texts())
	}
	return h
}
