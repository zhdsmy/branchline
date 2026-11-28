package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The tests of this file pin the batch of dialogs moved onto the shared
// frame: the sidebar's New Branch and Delete Branch, and the stash sidebar's
// Apply Stash and Drop Stash. Each drives the real entry — the sidebar's New
// Branch row, a branch row's delete button, or the selected stash row's
// action bar — on real repositories.
//
// One focus rule of the shared frame shapes the expectations here, as in
// dialog_remote_ref_test.go: a destructive dialog whose body holds no
// control opens with the focus on cancel, the first focusable control of
// its footer, so Enter there is the cancel click — never the destructive
// confirm, but not nothing either. The merged Delete Branch dialog is such
// a dialog: Enter leaves the branch exactly as it is because it cancels,
// and the dialog closes with the cancel.

// countDialogsNamed returns how many dialog panels in the accessibility
// tree carry the title as their name.
func countDialogsNamed(tt *ui.Tester, title string) int {
	count := 0
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleDialog && a.Name == title {
			count++
		}
	}
	return count
}

// The New Branch dialog renders exactly once, opens with the focus in the
// name field, and Enter in the field is the create: with an illegal name it
// does nothing at all, with a legal one it creates the branch exactly once
// and checks it out while the box stays ticked. Escape closes the dialog
// without creating anything.
func TestDialogBatch8NewBranchEnterAndEscape(t *testing.T) {
	repo := setupSidebarRepo(t, "b8-new-branch")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.Click("New Branch"); err != nil {
		t.Fatalf("click New Branch: %v", err)
	}
	h.ui.Frame()

	if got := countDialogsNamed(h.ui, "New Branch"); got != 1 {
		t.Fatalf("New Branch dialog panels = %d, want exactly 1; texts=%q", got, h.ui.Texts())
	}
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Branch name"); !ok || !field.Focused {
		t.Fatalf("name field at open = %+v found=%v, want present and focused", field, ok)
	}

	// An illegal name keeps Create Branch disabled, and Enter in the field
	// neither creates nor closes.
	h.ui.Type("bad..name")
	h.ui.Frame()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Create Branch"); !ok || !btn.Disabled {
		t.Fatalf("Create Branch with an illegal name = %+v (found=%v), want disabled", btn, ok)
	}
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if branchExists(t, repo, "bad..name") {
		t.Fatal("Enter with an illegal name created a branch")
	}
	if !h.app.refsView.newOpen {
		t.Fatal("Enter with an illegal name closed the dialog")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Enter with an illegal name ran a write that failed: %v", err)
	}

	// A legal name and Enter in the field: exactly one branch, checked out —
	// the box starts ticked — with no error a second submission would raise.
	clearInput(t, h.ui)
	h.ui.Type("release-8")
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.drain()

	if !branchExists(t, repo, "release-8") {
		t.Fatal("Enter with a legal name created no branch")
	}
	if got := currentBranch(t, repo); got != "release-8" {
		t.Fatalf("current branch after the Enter create = %q, want release-8 (checkout was ticked)", got)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the Enter create produced an error — the key submitted twice or not at all: %v", err)
	}
	if h.app.refsView.newOpen {
		t.Fatal("the dialog stayed open after the Enter create")
	}

	// Reopened, Escape closes the dialog and creates nothing.
	if err := h.ui.Click("New Branch"); err != nil {
		t.Fatalf("re-click New Branch: %v", err)
	}
	h.ui.Frame()
	if got := countDialogsNamed(h.ui, "New Branch"); got != 1 {
		t.Fatalf("New Branch dialog panels after reopening = %d, want exactly 1", got)
	}
	h.ui.Type("escape-candidate")
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	h.drain()
	if h.app.refsView.newOpen {
		t.Fatal("Escape did not close the New Branch dialog")
	}
	if branchExists(t, repo, "escape-candidate") {
		t.Fatal("Escape created a branch")
	}
	if got := currentBranch(t, repo); got != "release-8" {
		t.Fatalf("current branch after Escape = %q, want release-8 unchanged", got)
	}
}

// Delete Branch of a merged branch is destructive: the check finishing shows
// the confirm button in the danger color and leaves the focus on cancel —
// the single button of the checking state — so Enter is the cancel click:
// the branch survives and the dialog closes harmlessly. Clicking Confirm
// Delete is what deletes.
func TestDialogBatch8DeleteBranchMergedEnterDoesNotDelete(t *testing.T) {
	repo := setupSidebarRepo(t, "b8-del-merged")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.Click("Delete branch merged"); err != nil {
		t.Fatalf("click Delete branch merged: %v", err)
	}
	h.ui.Frame()
	drainDeleteCheck(t, h)

	if !h.ui.HasText("fully merged") {
		t.Fatalf("merged note not shown; texts=%q", h.ui.Texts())
	}
	assertDestructiveFill(t, h.ui, "Confirm Delete")
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Delete"); !ok {
		t.Fatalf("Confirm Delete missing; texts=%q", h.ui.Texts())
	} else if btn.Focused {
		t.Fatal("the destructive Confirm Delete button holds the focus")
	}
	// The focus sat on the lone cancel of the checking state, and nothing
	// moves it when the confirm button appears.
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok || !btn.Focused {
		t.Fatalf("focus is not on cancel once the check answered: %+v found=%v", btn, ok)
	}

	// Enter is the focused cancel's own click: the branch survives, the
	// dialog closes, no write runs.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if !branchExists(t, repo, "merged") {
		t.Fatal("Enter deleted the merged branch — a destructive dialog must never confirm by Enter")
	}
	if h.app.refsView.delOpen {
		t.Fatal("the dialog is still open after Enter on the focused cancel")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Enter ran a write that failed: %v", err)
	}

	// Reopened, the click on Confirm Delete is what deletes.
	if err := h.ui.Click("Delete branch merged"); err != nil {
		t.Fatalf("re-click Delete branch merged: %v", err)
	}
	h.ui.Frame()
	drainDeleteCheck(t, h)
	if err := h.ui.Click("Confirm Delete"); err != nil {
		t.Fatalf("click Confirm Delete: %v", err)
	}
	h.drain()

	if branchExists(t, repo, "merged") {
		t.Fatal("merged branch survived the confirmed delete")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected delete error: %v", err)
	}
}

// Delete Branch of an unmerged branch is destructive: Force Delete starts
// disabled, the explicit agreement enables it, and Enter is never the force
// click — the branch survives it. Clicking Force Delete is what deletes.
func TestDialogBatch8DeleteBranchUnmergedForceFlow(t *testing.T) {
	repo := setupSidebarRepo(t, "b8-del-unmerged")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.Click("Delete branch unmerged"); err != nil {
		t.Fatalf("click Delete branch unmerged: %v", err)
	}
	h.ui.Frame()
	drainDeleteCheck(t, h)

	if !h.ui.HasText("not merged") {
		t.Fatalf("unmerged warning not shown; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Force Delete"); !ok || !btn.Disabled {
		t.Fatalf("Force Delete before the agreement = %+v (found=%v), want disabled", btn, ok)
	} else if btn.Focused {
		t.Fatal("the destructive Force Delete button holds the focus")
	}

	// The agreement enables the button; the click on the box moves the focus
	// onto it. The danger fill is sampled here, with the button enabled: a
	// disabled one renders dimmed whatever its resting color is.
	if err := h.ui.Click("I understand, force delete this branch"); err != nil {
		t.Fatalf("click the force agreement: %v", err)
	}
	h.ui.Frame()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Force Delete"); !ok || btn.Disabled {
		t.Fatalf("Force Delete after the agreement = %+v, want enabled", btn)
	}
	assertDestructiveFill(t, h.ui, "Force Delete")

	// Enter with the agreement in place is never the force click: the key
	// lands on the focused checkbox, which it toggles at most — a toggle
	// takes Space before everything and Enter over nothing here, since the
	// destructive frame registers no window shortcut. The branch survives.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if !branchExists(t, repo, "unmerged") {
		t.Fatal("Enter force-deleted the unmerged branch — a destructive dialog must never confirm by Enter")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Enter ran a write that failed: %v", err)
	}

	// Whatever Enter did to the box, the agreement must be in place for the
	// click below: re-tick it when the key toggled it off.
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "I understand, force delete this branch"); !ok {
		t.Fatalf("force agreement missing after Enter; texts=%q", h.ui.Texts())
	} else if !box.Checked {
		if err := h.ui.Click("I understand, force delete this branch"); err != nil {
			t.Fatalf("re-tick the force agreement: %v", err)
		}
		h.ui.Frame()
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Force Delete"); !ok || btn.Disabled {
		t.Fatalf("Force Delete before the click = %+v, want enabled", btn)
	}
	if err := h.ui.Click("Force Delete"); err != nil {
		t.Fatalf("click Force Delete: %v", err)
	}
	h.drain()

	if branchExists(t, repo, "unmerged") {
		t.Fatal("unmerged branch survived the confirmed Force Delete")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected force delete error: %v", err)
	}
}

// While the merged check is still running the Delete Branch dialog draws
// cancel alone, focused, as the frame's one-button footer. Enter there is
// the cancel click: the dialog closes, the in-flight check is invalidated,
// and its late answer neither reopens the dialog nor repopulates the state.
func TestDialogBatch8DeleteBranchCheckingEnterCancelsTheCheck(t *testing.T) {
	repo := setupSidebarRepo(t, "b8-del-checking")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Pause new workers so the merged check spawned below stays in flight.
	h.queue.PauseWorkers()
	defer h.queue.ResumeWorkers()

	if err := h.ui.Click("Delete branch merged"); err != nil {
		t.Fatalf("click Delete branch merged: %v", err)
	}
	h.ui.Frame()

	// The check worker exists and is held before running.
	check := h.queue.WaitWorker(t)

	if !h.ui.HasText("Checking whether the branch is merged") {
		t.Fatalf("checking-in-progress note not shown; texts=%q", h.ui.Texts())
	}
	dlg := requireDialog(t, h, "Delete Branch")
	if names := dialogButtonsIn(t, h, dlg); len(names) != 1 || names[0] != "Cancel" {
		t.Fatalf("buttons inside the checking dialog = %v, want exactly [Cancel]", names)
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok || !btn.Focused {
		t.Fatalf("Cancel while checking = %+v found=%v, want present and focused", btn, ok)
	}

	// Enter is the focused cancel's click: the dialog closes and invalidates
	// the check.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if h.app.refsView.delOpen {
		t.Fatal("Enter did not close the checking dialog")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleDialog, "Delete Branch"); ok {
		t.Fatal("the Delete Branch dialog is still open after Enter")
	}

	// Released, the late answer lands nowhere: nothing reopens, nothing of
	// the dialog's state repopulates.
	h.queue.ReleaseWorker(check)
	h.queue.ResumeWorkers()
	h.drain()
	if h.app.refsView.delOpen {
		t.Fatal("the late check answer reopened the dialog")
	}
	if st := &h.app.refsView; st.delTarget != "" || st.delChecking || st.delErr != nil || st.delMerged {
		t.Fatalf("the late check answer repopulated the closed dialog: %+v", st)
	}
	if !branchExists(t, repo, "merged") {
		t.Fatal("merged branch vanished behind the canceled check")
	}
}

// Apply Stash is not destructive: its confirm button opens focused, so Enter
// is the click — the stash applies exactly once and, with the deletion box
// ticked, leaves the reflog. Further Enter presses while the apply is still
// in flight start nothing more.
func TestDialogBatch8ApplyStashEnterAppliesOnce(t *testing.T) {
	repo := setupIndexedStashRepo(t, "b8-apply-enter")
	h := openStashApp(t, repo)

	clickStashRow(t, h, "stash@{0}")
	if err := h.ui.Click("Apply…"); err != nil {
		t.Fatalf("click Apply…: %v", err)
	}
	h.ui.Frame()

	if got := countDialogsNamed(h.ui, "Apply Stash"); got != 1 {
		t.Fatalf("Apply Stash dialog panels = %d, want exactly 1; texts=%q", got, h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Apply Stash"); !ok || !btn.Focused {
		t.Fatalf("Confirm Apply Stash at open = %+v found=%v, want present and focused", btn, ok)
	}

	// Tick the deletion choice: the click moves the focus onto the box, so
	// the Enter below reaches the frame's window shortcut, the only Enter
	// path the frame itself implements — the exact measure of one submission.
	if err := h.ui.Click("Delete stash after applying"); err != nil {
		t.Fatalf("tick Delete stash after applying: %v", err)
	}
	h.ui.Frame()

	h.queue.PauseWorkers()
	defer h.queue.ResumeWorkers()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()

	// The one write the Enter must start. A second consumer of the same key
	// — or of the further presses below — would meet the session's busy
	// state and go nowhere, so the worker count is the exact measure.
	worker := h.queue.WaitWorker(t)
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the apply is held")
	}
	if h.app.stashUI().applyOpen {
		t.Fatal("the dialog stayed open behind the in-flight apply")
	}

	// Enter with the apply in flight starts nothing more: the queue holds no
	// second worker. The focus fell back behind the closed dialog, but every
	// control that could open it again is disabled while the write runs.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.queue.mu.Lock()
	extra := len(h.queue.gated)
	h.queue.mu.Unlock()
	if extra != 0 {
		t.Fatalf("Enter mid-apply spawned %d further worker(s), want none", extra)
	}

	h.queue.ReleaseWorker(worker)
	h.queue.ResumeWorkers()
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("apply by Enter failed: %v", err)
	}
	if n := stashCount(t, repo.Path()); n != 0 {
		t.Fatalf("stash count after the Enter pop = %d, want 0: exactly one apply ran and the box was ticked", n)
	}
	if got := stagedPaths(t, repo.Path()); got != "a.txt" {
		t.Fatalf("staged paths after the Enter pop = %q, want a.txt restored as staged", got)
	}
}

// Drop Stash is destructive: the confirm button paints in the danger color
// and never holds the focus, which opens on cancel — the body holds no
// control — so Enter is the cancel click: the stash survives and the dialog
// closes harmlessly. Clicking Drop Stash is what deletes.
func TestDialogBatch8DropStashEnterDoesNotDrop(t *testing.T) {
	repo := setupStashRepo(t, "b8-drop-enter")
	h := openStashApp(t, repo)
	want := stashHashes(t, repo.Path())

	openDropDialog(t, h, "stash@{0}")

	if got := countDialogsNamed(h.ui, "Drop Stash"); got != 1 {
		t.Fatalf("Drop Stash dialog panels = %d, want exactly 1; texts=%q", got, h.ui.Texts())
	}
	assertDestructiveFill(t, h.ui, "Confirm Drop Stash")
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Drop Stash"); !ok {
		t.Fatalf("Confirm Drop Stash missing; texts=%q", h.ui.Texts())
	} else if btn.Focused {
		t.Fatal("the destructive Drop Stash button holds the focus at open")
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok || !btn.Focused {
		t.Fatalf("focus is not on cancel at the destructive dialog's open: %+v found=%v", btn, ok)
	}

	// Enter is the focused cancel's own click: the entry survives untouched,
	// the dialog closes, no write runs.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if got := stashHashes(t, repo.Path()); len(got) != len(want) {
		t.Fatalf("stash after Enter = %v, want unchanged %v — Enter must never drop", got, want)
	}
	if h.app.stashUI().dropOpen {
		t.Fatal("the dialog is still open after Enter on the focused cancel")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Enter ran a write that failed: %v", err)
	}

	// Reopened, the click on Drop Stash is what deletes. The row never lost
	// its selection — the cancel that closed the dialog touches nothing of
	// the sidebar — so the action bar is still open under it and clicking
	// the row anew would only deselect it.
	if err := h.ui.Click("Drop…"); err != nil {
		t.Fatalf("click Drop… again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if !h.ui.HasText("This cannot be undone") {
		t.Fatalf("Drop Stash dialog did not reopen; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Drop Stash"); err != nil {
		t.Fatalf("click Confirm Drop Stash: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected drop error: %v", err)
	}
	if n := stashCount(t, repo.Path()); n != 0 {
		t.Fatalf("stash count after the confirmed drop = %d, want 0", n)
	}
}
