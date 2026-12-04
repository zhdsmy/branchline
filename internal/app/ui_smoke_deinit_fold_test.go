package app

// Tests of the wording fixes a signed-build smoke pass wrote down: the
// deinit confirmation's uncommitted-files sentence, and the interactive
// rebase fold validation reading as English.

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// --- deinit confirmation wording ---

// The deinit confirmation of a dirty submodule names the files at risk in
// one sentence that reads as English: the uncommitted changes and untracked
// files of the submodule, counted as one file or several files, are lost.
func TestSubmoduleDeinitWordingUncommittedFiles(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		want  string
	}{
		{"one file", []string{"dirty-one.txt"}, "The uncommitted changes and untracked files in lib (1 file) will be lost."},
		{"several files", []string{"dirty-one.txt", "dirty-two.txt", "dirty-three.txt"}, "The uncommitted changes and untracked files in lib (3 files) will be lost."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			super, _ := newSubmoduleFixture(t, "sm-deinit-wording")
			for _, f := range tc.files {
				super.WriteFile("lib/"+f, "uncommitted bytes\n")
			}

			h := newTestApp(t)
			openSyncRepo(t, h, super.StoreRepo())
			h.drain()

			menu := openSubmoduleMenu(t, h, "lib")
			if err := h.ui.ChooseMenuItem("Deinit Submodule…"); err != nil {
				t.Fatalf("choose Deinit Submodule…: %v; menu=%q", err, menu)
			}
			h.drain()
			h.ui.Frame()
			requireDeinitDialog(t, h)
			if !h.ui.HasText(tc.want) {
				t.Fatalf("the dialog does not show %q; texts=%q", tc.want, h.ui.Texts())
			}
			mustClick(t, h, "Cancel")
			h.drain()
		})
	}
}

// --- fold validation wording ---

// Choosing Squash on the oldest kept commit explains itself as "cannot be
// squashed", choosing Fixup as "cannot be a fixup": both read as sentences,
// and each keeps the start button disabled.
func TestRebaseInteractiveFoldWordingSquashAndFixup(t *testing.T) {
	repo := newGitRepo(t, "ir-fold-wording")
	repo.CommitFile("base.txt", "base\n", "base commit")
	onto := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	hashes := irLinearFixture(t, repo, "ir one", "ir two", "ir three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openIRDialog(t, h, onto, "base commit")
	drainIRPlan(t, h)

	chooseIRAction(t, h, hashes[0], "Pick", "Drop")
	chooseIRAction(t, h, hashes[1], "Pick", "Squash")
	if !hasExactText(h.ui, "The oldest kept commit cannot be squashed: it has no previous commit to fold into.") {
		t.Fatalf("squash validation wording missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Rebase"); !ok || !btn.Disabled {
		t.Fatalf("Rebase with the squash fold = %+v found=%v, want present and disabled", btn, ok)
	}

	chooseIRAction(t, h, hashes[1], "Squash", "Fixup")
	if !hasExactText(h.ui, "The oldest kept commit cannot be a fixup: it has no previous commit to fold into.") {
		t.Fatalf("fixup validation wording missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Rebase"); !ok || !btn.Disabled {
		t.Fatalf("Rebase with the fixup fold = %+v found=%v, want present and disabled", btn, ok)
	}

	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}
