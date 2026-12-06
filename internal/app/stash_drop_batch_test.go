package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// setupBatchDropStashRepo builds a repository whose stash list is, newest
// first: a duplicate of "shared work" stored a second time, then
// "charlie work", "bravo work", and the original "shared work". The pair
// shares one commit and one reflog message, so the original is the second
// occurrence of its (hash, message) group at stash@{3}.
func setupBatchDropStashRepo(t *testing.T, name string) (repo *gitRepoFixture, sharedHash string) {
	t.Helper()
	repo = newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "shared\n")
	sharedHash = pushStashCLI(t, repo, "shared work")
	sharedMessage := strings.TrimSpace(repo.Git("stash", "list", "--format=%gs", "-1"))
	repo.WriteFile("a.txt", "bravo\n")
	pushStashCLI(t, repo, "bravo work")
	repo.WriteFile("a.txt", "charlie\n")
	pushStashCLI(t, repo, "charlie work")
	repo.Git("stash", "store", "-m", sharedMessage, sharedHash)
	if n := stashCount(t, repo.Path()); n != 4 {
		t.Fatalf("fixture: stash count = %d, want 4", n)
	}
	return repo, sharedHash
}

// openDropBatchDialog opens the Drop Stashes dialog through the context
// menu of the stash row named name.
func openDropBatchDialog(t *testing.T, h *testHarness, name string) {
	t.Helper()
	if err := h.ui.RightClick("Stash " + name); err != nil {
		t.Fatalf("right-click stash row %q: %v\ntexts=%q", name, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Drop Stashes…"); err != nil {
		t.Fatalf("choose Drop Stashes…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !h.ui.HasText("Dropping permanently deletes the checked stashes") {
		t.Fatalf("Drop Stashes dialog did not open for %s; texts=%q", name, h.ui.Texts())
	}
}

// dropStashCheck returns the checkbox of one row of the Drop Stashes
// dialog, failing when it is absent.
func dropStashCheck(t *testing.T, h *testHarness, name string) ui.AccessInfo {
	t.Helper()
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Drop "+name)
	if !ok {
		t.Fatalf("checkbox of %s missing; texts=%q", name, h.ui.Texts())
	}
	return box
}

// Drop Stashes… is a batch operation: it enters the menu only when the
// stash holds at least two entries.
func TestStashDropBatchMenuItemNeedsTwoStashes(t *testing.T) {
	repo := setupStashRepo(t, "stash-batch-single")
	h := openStashApp(t, repo)

	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v", err)
	}
	menu := h.ui.Menu()
	for _, item := range menu {
		if item == "Drop Stashes…" {
			t.Fatalf("menu %q of a single-entry stash carries Drop Stashes…", menu)
		}
	}
	if err := h.ui.ChooseMenuItem("Drop Stashes…"); err == nil {
		t.Fatal("choosing Drop Stashes… on a single-entry stash succeeded")
	}
	h.ui.CloseMenu()

	// A second entry admits the item.
	repo.WriteFile("a.txt", "second\n")
	pushStashCLI(t, repo, "second stash")
	h.app.session.Reload()
	h.drain()
	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v", err)
	}
	menu = h.ui.Menu()
	found := false
	for _, item := range menu {
		if item == "Drop Stashes…" {
			found = true
		}
	}
	if !found {
		t.Fatalf("menu %q of a two-entry stash misses Drop Stashes…", menu)
	}
	h.ui.CloseMenu()
}

// The dialog lists every entry in list order with the right-clicked one
// pre-checked and the rest unchecked, the warning line underneath, and the
// destructive confirmation counting its checked rows — disabled at zero.
func TestStashDropBatchDialogRowsPrecheckAndButtonCount(t *testing.T) {
	repo, _ := setupBatchDropStashRepo(t, "stash-batch-rows")
	h := openStashApp(t, repo)

	// Right-click the original "shared work", the second occurrence of its
	// duplicate group at stash@{3}.
	openDropBatchDialog(t, h, "stash@{3}")

	// Every entry is listed in list order, each with its checkbox.
	for _, name := range []string{"stash@{0}", "stash@{1}", "stash@{2}", "stash@{3}"} {
		dropStashCheck(t, h, name)
		if !h.ui.HasText(name) {
			t.Fatalf("monospace name %s missing from the dialog; texts=%q", name, h.ui.Texts())
		}
	}
	for _, message := range []string{"charlie work", "bravo work"} {
		if !h.ui.HasText("On main: " + message) {
			t.Fatalf("message %q missing from the dialog; texts=%q", message, h.ui.Texts())
		}
	}
	// The right-clicked row starts checked, the others do not.
	for name, want := range map[string]bool{
		"stash@{0}": false,
		"stash@{1}": false,
		"stash@{2}": false,
		"stash@{3}": true,
	} {
		if box := dropStashCheck(t, h, name); box.Checked != want {
			t.Fatalf("checkbox of %s at open Checked = %v, want %v", name, box.Checked, want)
		}
	}

	// The confirmation counts its checked rows: one at open, two after a
	// tick, disabled at zero. The button's accessible name is its fixed
	// label; the counted text shows as its visible content.
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Drop Stashes"); !ok || btn.Disabled {
		t.Fatalf("button at open = %+v (found=%v), want enabled", btn, ok)
	}
	if _, ok := h.ui.Find("Drop 1 Stash"); !ok {
		t.Fatalf("button text at open is not the singular count; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Drop stash@{1}"); err != nil {
		t.Fatalf("tick stash@{1}: %v", err)
	}
	h.ui.Frame()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Drop Stashes"); !ok || btn.Disabled {
		t.Fatalf("button with two checked = %+v (found=%v), want enabled", btn, ok)
	}
	if _, ok := h.ui.Find("Drop 2 Stashes"); !ok {
		t.Fatalf("button text with two checked is not the plural count; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Drop stash@{1}"); err != nil {
		t.Fatalf("untick stash@{1}: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Drop stash@{3}"); err != nil {
		t.Fatalf("untick stash@{3}: %v", err)
	}
	h.ui.Frame()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Drop Stashes"); !ok || !btn.Disabled {
		t.Fatalf("button with zero checked = %+v (found=%v), want disabled", btn, ok)
	}
	if _, ok := h.ui.Find("Drop 0 Stashes"); !ok {
		t.Fatalf("button text with zero checked missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if n := stashCount(t, repo.Path()); n != 4 {
		t.Fatalf("stash count after cancel = %d, want 4", n)
	}
}

// Confirming deletes exactly the checked entries — the second occurrence of
// a duplicate group among them — and keeps every other entry in order with
// its content.
func TestStashDropBatchDropsCheckedIncludingDuplicateOccurrence(t *testing.T) {
	repo, sharedHash := setupBatchDropStashRepo(t, "stash-batch-drop")
	h := openStashApp(t, repo)

	// Check the original shared-work entry (stash@{3}, the second occurrence
	// of its group) and charlie (stash@{1}), then confirm.
	openDropBatchDialog(t, h, "stash@{3}")
	if err := h.ui.Click("Drop stash@{1}"); err != nil {
		t.Fatalf("tick stash@{1}: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Drop 2 Stashes"); err != nil {
		t.Fatalf("click Drop 2 Stashes: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected batch drop error: %v", err)
	}
	messages := stashMessages(t, repo.Path())
	if len(messages) != 2 {
		t.Fatalf("stash messages after the batch drop = %v, want exactly two entries left", messages)
	}
	if messages[0] != "On main: shared work" || messages[1] != "On main: bravo work" {
		t.Fatalf("remaining entries = %v, want the stored duplicate then bravo work, in order", messages)
	}
	hashes := stashHashes(t, repo.Path())
	if hashes[0] != sharedHash {
		t.Fatalf("remaining newest hash = %q, want the shared-work commit %q", hashes[0], sharedHash)
	}
	// Exactly one occurrence of the shared commit survives: the checked
	// occurrence was deleted, the unchecked one kept.
	count := 0
	for _, hash := range hashes {
		if hash == sharedHash {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("shared commit occurrences = %d, want exactly 1", count)
	}
	if h.ui.HasText("Dropping permanently deletes the checked stashes") {
		t.Fatal("the dialog stayed open after a successful drop")
	}
}

// An unchecked entry dropped externally while the dialog waits shifts every
// position behind it: the confirmation still deletes the checked entries by
// identity, never whatever shifted into their captured positions.
func TestStashDropBatchShiftedPositionsDeleteByIdentity(t *testing.T) {
	repo := newGitRepo(t, "stash-batch-shift")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "alpha\n")
	alphaHash := pushStashCLI(t, repo, "alpha work")
	repo.WriteFile("a.txt", "bystander\n")
	pushStashCLI(t, repo, "bystander work")
	repo.WriteFile("a.txt", "charlie\n")
	charlieHash := pushStashCLI(t, repo, "charlie work")
	repo.WriteFile("a.txt", "delta\n")
	deltaHash := pushStashCLI(t, repo, "delta work")
	// List: [delta, charlie, bystander, alpha].

	h := openStashApp(t, repo)
	// Check alpha (pre-checked by the right click) and charlie.
	openDropBatchDialog(t, h, "stash@{3}")
	if err := h.ui.Click("Drop stash@{1}"); err != nil {
		t.Fatalf("tick stash@{1}: %v", err)
	}
	h.ui.Frame()

	// The bystander at stash@{2} — unchecked — vanishes externally, so the
	// position behind it shifts: alpha moves from stash@{3} up to stash@{2}.
	repo.Git("stash", "drop", "stash@{2}")

	if err := h.ui.Click("Drop 2 Stashes"); err != nil {
		t.Fatalf("click Drop 2 Stashes: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected shifted batch drop error: %v", err)
	}
	if !stashHasHash(t, repo.Path(), deltaHash) {
		t.Fatal("delta — never checked — was deleted in a shifted position")
	}
	if stashHasHash(t, repo.Path(), alphaHash) {
		t.Fatal("checked alpha survived the drop")
	}
	if stashHasHash(t, repo.Path(), charlieHash) {
		t.Fatal("checked charlie survived the drop — a shifted position was deleted in its place")
	}
	if n := stashCount(t, repo.Path()); n != 1 {
		t.Fatalf("stash count after the shifted drop = %d, want exactly 1", n)
	}
}

// A checked entry dropped externally while the dialog waits breaks the
// identity verification: the confirmation errors and not a single entry is
// deleted.
func TestStashDropBatchGuardFailureDeletesNothing(t *testing.T) {
	repo := newGitRepo(t, "stash-batch-guard")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "alpha\n")
	pushStashCLI(t, repo, "alpha work")
	repo.WriteFile("a.txt", "bravo\n")
	bravoHash := pushStashCLI(t, repo, "bravo work")

	h := openStashApp(t, repo)
	// Check alpha (pre-checked) and bravo.
	openDropBatchDialog(t, h, "stash@{1}")
	if err := h.ui.Click("Drop stash@{0}"); err != nil {
		t.Fatalf("tick stash@{0}: %v", err)
	}
	h.ui.Frame()

	// Bravo — checked — vanishes externally while the dialog waits.
	repo.Git("stash", "drop", "stash@{0}")

	if err := h.ui.Click("Drop 2 Stashes"); err != nil {
		t.Fatalf("click Drop 2 Stashes: %v", err)
	}
	h.drain()

	if stashHasHash(t, repo.Path(), bravoHash) {
		t.Fatal("fixture: the externally dropped entry is still in the stash")
	}
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the batch drop with a broken identity produced no ActionErr")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("no Repository Error status after the refusal; texts=%q", h.ui.Texts())
	}
	// Alpha is checked and its identity is intact, yet it must survive: one
	// failure refuses the whole batch.
	if n := stashCount(t, repo.Path()); n != 1 {
		t.Fatalf("stash count after the refused batch = %d, want 1: nothing may be deleted", n)
	}
	messages := stashMessages(t, repo.Path())
	if len(messages) != 1 || messages[0] != "On main: alpha work" {
		t.Fatalf("remaining entries = %v, want alpha work alone", messages)
	}
}

// The destructive confirmation is never armed by Enter or Space: both close
// the dialog through the focused cancel, deleting nothing, while clicking
// the button itself still drops.
func TestStashDropBatchEnterAndSpaceNeverDrop(t *testing.T) {
	repo := newGitRepo(t, "stash-batch-keys")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "alpha\n")
	pushStashCLI(t, repo, "alpha work")
	repo.WriteFile("a.txt", "bravo\n")
	pushStashCLI(t, repo, "bravo work")

	h := openStashApp(t, repo)

	openDropBatchDialog(t, h, "stash@{0}")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if h.ui.HasText("Dropping permanently deletes the checked stashes") {
		t.Fatal("Enter did not close the dialog through cancel")
	}
	if n := stashCount(t, repo.Path()); n != 2 {
		t.Fatalf("stash count after Enter = %d, want 2: Enter must never drop", n)
	}

	openDropBatchDialog(t, h, "stash@{0}")
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	if h.ui.HasText("Dropping permanently deletes the checked stashes") {
		t.Fatal("Space did not close the dialog through cancel")
	}
	if n := stashCount(t, repo.Path()); n != 2 {
		t.Fatalf("stash count after Space = %d, want 2: Space must never drop", n)
	}

	// The positive control: the button itself drops.
	openDropBatchDialog(t, h, "stash@{0}")
	if err := h.ui.Click("Drop 1 Stash"); err != nil {
		t.Fatalf("click Drop 1 Stash: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected positive-control drop error: %v", err)
	}
	if n := stashCount(t, repo.Path()); n != 1 {
		t.Fatalf("stash count after the positive control = %d, want 1", n)
	}
}

// While a write runs Drop Stashes… is disabled in the context menu.
func TestStashDropBatchMenuItemDisabledWhileBusy(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-batch-busy")
	h := openStashApp(t, repo)

	clickStashRow(t, h, "stash@{0}")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Pop"); err != nil {
		t.Fatalf("click inline Pop: %v", err)
	}
	worker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy with the pop held")
	}

	if err := h.ui.RightClick("Stash stash@{1}"); err != nil {
		t.Fatalf("right-click stash row while busy: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Drop Stashes…"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Drop Stashes… while busy = %v, want a disabled refusal", err)
	}
	h.ui.CloseMenu()

	h.queue.ReleaseWorker(worker)
	h.drain()
}

// Switching repositories closes the Drop Stashes dialog: the captured
// identities belong to the repository they were taken from.
func TestStashDropBatchDialogClosesOnRepoSwitch(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-batch-switch-a")
	h := openStashApp(t, repo)

	openDropBatchDialog(t, h, "stash@{0}")

	repoB := newGitRepo(t, "stash-batch-switch-b")
	repoB.CommitFile("b.txt", "b\n", "initial commit")
	repoB.WriteFile("b.txt", "more\n")
	pushStashCLI(t, repoB, "other repo stash")
	h.openRepo(repoB.StoreRepo())
	h.drain()

	if h.ui.HasText("Dropping permanently deletes the checked stashes") {
		t.Fatal("the Drop Stashes dialog survived the repository switch")
	}
	if st := h.app.stashUI(); st.dropBatchOpen {
		t.Fatal("the batch drop dialog state survived the repository switch")
	}
}

// Clicking either the monospace reflog name or the message text toggles its
// row's checkbox without leaving a list-selection highlight behind, while
// every row keeps a unique checkbox accessible label and long lists stay
// bounded inside the scroll container.
func TestStashDropBatchClickTextTogglesAndScrolls(t *testing.T) {
	repo, _ := setupBatchDropStashRepo(t, "stash-batch-click-text")
	h := openStashApp(t, repo)

	openDropBatchDialog(t, h, "stash@{3}")

	// Clicking the monospace reflog name toggles stash@{1}.
	if err := h.ui.Click("stash@{1}"); err != nil {
		t.Fatalf("click monospace name stash@{1}: %v", err)
	}
	h.ui.Frame()
	if box := dropStashCheck(t, h, "stash@{1}"); !box.Checked {
		t.Fatal("clicking stash@{1} text did not check its row")
	}
	if _, ok := h.ui.Find("Drop 2 Stashes"); !ok {
		t.Fatalf("button did not advance to Drop 2 Stashes; texts=%q", h.ui.Texts())
	}

	// Clicking the message text toggles stash@{2} on and back off.
	if err := h.ui.Click("On main: bravo work"); err != nil {
		t.Fatalf("click message text of stash@{2}: %v", err)
	}
	h.ui.Frame()
	if box := dropStashCheck(t, h, "stash@{2}"); !box.Checked {
		t.Fatal("clicking message text did not check stash@{2}")
	}
	if _, ok := h.ui.Find("Drop 3 Stashes"); !ok {
		t.Fatalf("button did not advance to Drop 3 Stashes; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("On main: bravo work"); err != nil {
		t.Fatalf("re-click message text of stash@{2}: %v", err)
	}
	h.ui.Frame()
	if box := dropStashCheck(t, h, "stash@{2}"); box.Checked {
		t.Fatal("re-clicking message text did not uncheck stash@{2}")
	}

	// Every checkbox label is unique and no list-row selection exists inside
	// the dialog.
	seenBoxes := map[string]bool{}
	for _, node := range h.ui.AccessAll() {
		if node.Role == ui.RoleCheckBox {
			if seenBoxes[node.Name] {
				t.Fatalf("duplicate checkbox accessible label %q", node.Name)
			}
			seenBoxes[node.Name] = true
		}
		if node.Selected {
			t.Fatalf("unexpected selected node %+v inside Drop Stashes dialog", node)
		}
	}
	if len(seenBoxes) != 4 {
		t.Fatalf("checkbox count in Drop Stashes dialog = %d, want 4", len(seenBoxes))
	}

	// Many entries cap the list inside the scroll region so the footer stays
	// visible within the window.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	for i := 0; i < 12; i++ {
		repo.WriteFile("a.txt", fmt.Sprintf("many-%d\n", i))
		pushStashCLI(t, repo, fmt.Sprintf("extra stash %d", i))
	}
	h.app.session.Reload()
	h.drain()

	openDropBatchDialog(t, h, "stash@{0}")
	confirmBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Drop Stashes")
	if !ok {
		t.Fatal("Confirm Drop Stashes button missing with 16 entries")
	}
	if confirmBtn.Bounds.Y+confirmBtn.Bounds.H > 800 {
		t.Fatalf("Confirm Drop Stashes button overflowed the window: bounds=%+v", confirmBtn.Bounds)
	}
}
