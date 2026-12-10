package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// The confirmation dialog of a custom command exists because the user asked
// to be asked before the command runs: the command is arbitrary, and the
// whole point of the dialog is that a key pressed in passing never runs it.
// It opens with the focus on Cancel, so Enter and Space at open are the
// cancel click — the dialog closes and nothing runs — while clicking Run is
// still the way through.

// openCustomCommandConfirm opens the confirmation dialog of the Tag branch
// command through the real sidebar menu of feature/x and renders the frame
// the dialog settles on.
func openCustomCommandConfirm(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err != nil {
		t.Fatalf("choose Tag branch: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Tag branch"?`) {
		t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
	}
}

// requireCustomCommandNeverRan fails the test when the Tag branch command
// left any trace: the tag it would create or an activity entry of its name.
func requireCustomCommandNeverRan(t *testing.T, h *testHarness, repo *gitRepoFixture) {
	t.Helper()
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/cb-feature/x"); err == nil {
		t.Fatalf("the command tagged although it must not run: %q", out)
	}
	for _, e := range activityEntries(h) {
		if e.Label == "Tag branch" {
			t.Fatal("the command recorded an activity entry although it must not run")
		}
	}
}

// Opening the custom command confirmation puts the focus on Cancel, and
// Enter or Space at open is the cancel click: the dialog closes and the
// command never runs. Clicking Run instead runs it exactly as before.
func TestCustomCommandConfirmFocusEnterSpaceCancel(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-focus-cancel")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag branch", Command: "tag cb-${branch} ${sha}", Kind: "git", Target: "branch", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Enter at open is the focused cancel's click, and Run carries the
	// destructive danger fill.
	openCustomCommandConfirm(t, h)
	assertDestructiveFill(t, h.ui, "Run")
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the custom command confirmation")
	if customCommandUI(h.app).confirmOpen {
		t.Fatal("the confirmation state is still open after Enter")
	}
	requireCustomCommandNeverRan(t, h, repo)

	// Space at open is the same cancel click.
	openCustomCommandConfirm(t, h)
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the custom command confirmation")
	if customCommandUI(h.app).confirmOpen {
		t.Fatal("the confirmation state is still open after Space")
	}
	requireCustomCommandNeverRan(t, h, repo)

	// Clicking Run is unchanged: the command runs.
	openCustomCommandConfirm(t, h)
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the confirmed command failed: %v", err)
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/cb-feature/x"); err != nil {
		t.Fatalf("the confirmed command did not tag: %v\n%s", err, out)
	}
	if !h.ui.HasText("Tag branch finished") {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
}
