package app

// Screenshot scene of the commit box with both Options toggles on, at the
// window's minimum width: the button reads Commit and Push, the one-shot
// hint line shows, and the Commit button must sit whole inside the commit
// box rather than pushed out or clipped.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// setupScreenshotCommitBoxOptions drives a repository into the capture
// state through the real menu: Push After Commit and Skip Hooks both
// chosen from the Options menu, one file staged, a draft typed.
func setupScreenshotCommitBoxOptions(t *testing.T) *testHarness {
	t.Helper()
	r := newDetGitRepo(t, "commit-box-options")
	detCommitFile(t, r, screenshotFixtureTime, "a.txt", "one\n", "initial commit")
	r.WriteFile("work.txt", "work\n")

	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	h.drain()

	h.ui.SetSize(880, 580)
	h.ui.Frame()

	mustSnapshotClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "Polish the commit box")

	openCommitOptionsMenu(t, h)
	if err := h.ui.ChooseMenuItem("Push After Commit"); err != nil {
		t.Fatalf("choose Push After Commit: %v\ntexts=%q", err, h.ui.Texts())
	}
	openCommitOptionsMenu(t, h)
	if err := h.ui.ChooseMenuItem("Skip Hooks"); err != nil {
		t.Fatalf("choose Skip Hooks: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	for _, want := range []string{"Commit and Push", "Hooks will not run for this commit."} {
		if !h.ui.HasText(want) {
			t.Fatalf("commit-box-options state missing %q; texts=%q", want, h.ui.Texts())
		}
	}

	// The Commit button sits whole inside the commit area: not pushed out
	// of the row and not clipped at the window's minimum width. The message
	// field's width is the row's width exactly, as the layout tests read it.
	commit, ok := h.ui.AccessByRole(ui.RoleButton, "Commit and Push")
	if !ok {
		t.Fatalf("no Commit and Push button; texts=%q", h.ui.Texts())
	}
	area, ok := h.ui.AccessByRole(ui.RoleTextField, "Commit message")
	if !ok {
		t.Fatalf("no Commit message field; texts=%q", h.ui.Texts())
	}
	areaRight := area.Bounds.X + area.Bounds.W
	if commit.Bounds.X < area.Bounds.X-0.5 || commit.Bounds.X+commit.Bounds.W > areaRight+0.5 {
		t.Fatalf("Commit and Push bounds %+v outside the commit area [%.2f, %.2f]", commit.Bounds, area.Bounds.X, areaRight)
	}
	if commit.Bounds.Y+commit.Bounds.H > 580+0.5 || commit.Bounds.Y < -0.5 {
		t.Fatalf("Commit and Push bounds %+v clipped by the 880x580 window", commit.Bounds)
	}
	return h
}
