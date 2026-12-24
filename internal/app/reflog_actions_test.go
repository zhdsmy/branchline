package app

// UI tests of the Reflog dialog's row menu: New Branch… recovering a
// stranded commit end to end, Checkout Commit… detaching HEAD at it, the
// copy items reaching the clipboard from both pages, and the disabled
// rules of the two write actions. Every test drives the real menu of a
// real row of the dialog opened through the Repository menu.

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// openReflogRowMenu right-clicks the row of one reflog entry through its
// accessible label and verifies the menu opens.
func openReflogRowMenu(t *testing.T, h *testHarness, label string) {
	t.Helper()
	if err := h.ui.RightClick(label); err != nil {
		t.Fatalf("right-click reflog row %q: %v\ntexts=%q", label, err, h.ui.Texts())
	}
}

// chooseReflogRowItem right-clicks the row and chooses the menu item,
// rendering the result.
func chooseReflogRowItem(t *testing.T, h *testHarness, label, item string) {
	t.Helper()
	openReflogRowMenu(t, h, label)
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %q: %v\nmenu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// The row's context menu offers New Branch… and Checkout Commit… on the
// entry's commit, then the three copy items behind a separator.
func TestReflogRowMenuShape(t *testing.T) {
	repo, _, _ := reflogAppFixture(t, "reflog-menu-shape")
	h := openReflogHarness(t, repo)

	openReflogRowMenu(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"))
	menu := h.ui.Menu()
	want := []string{"New Branch…", "Checkout Commit…", "-", "Copy Commit SHA", "Copy Commit Subject", "Copy Commit Info"}
	if len(menu) != len(want) {
		t.Fatalf("reflog row menu = %q, want %q", menu, want)
	}
	for i, w := range want {
		if menu[i] != w {
			t.Fatalf("reflog row menu item %d = %q, want %q (menu %q)", i, menu[i], w, menu)
		}
	}
	h.ui.CloseMenu()
}

// Left-clicking a row selects it — the list highlights it — and opens
// nothing: no menu, no dialog, no navigation.
func TestReflogRowClickOnlySelects(t *testing.T) {
	repo, _, _ := reflogAppFixture(t, "reflog-select")
	h := openReflogHarness(t, repo)

	row := reflogRowLabel("HEAD@{0}", "commit (amend): second amended", "second amended")
	if err := h.ui.Click(row); err != nil {
		t.Fatalf("click reflog row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	h.ui.Frame()
	if got := reflogStateOf(h).selected; got != 0 {
		t.Fatalf("selected row after the click = %d, want 0", got)
	}
	info, ok := h.ui.Access(row)
	if !ok {
		t.Fatalf("the clicked row is missing; texts=%q", h.ui.Texts())
	}
	if !info.Selected {
		t.Error("the clicked row does not read as selected")
	}
	if !reflogStateOf(h).open {
		t.Error("clicking a row closed the dialog")
	}
	if h.app.branchCreateUI().open {
		t.Error("clicking a row opened the New Branch dialog")
	}
	if commitMiscUI(h.app).checkoutOpen {
		t.Error("clicking a row opened the Checkout Commit dialog")
	}
	if menu := h.ui.Menu(); len(menu) != 0 {
		t.Errorf("clicking a row opened a menu: %q", menu)
	}
}

// New Branch… closes the Reflog dialog and opens the New Branch dialog
// with the entry's full commit hash as its source — never the moving
// selector — and the branch it creates points at exactly the dropped
// commit: the recovery the dialog exists for, end to end.
func TestReflogNewBranchRecoversDroppedCommit(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-recover")
	h := openReflogHarness(t, repo)

	// The dropped commit is on no branch: the test would prove nothing if
	// a branch still reached it.
	if out, err := tryGitCommand(repo.Path(), "branch", "--contains", dropped); err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("fixture: the dropped commit is still contained in %q, err %v", out, err)
	}

	chooseReflogRowItem(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"), "New Branch…")

	// The Reflog dialog is gone and only the New Branch dialog remains.
	if reflogStateOf(h).open {
		t.Fatal("the Reflog dialog survived choosing New Branch…")
	}
	if h.ui.HasText("No reflog entries.") || h.ui.HasText("Loading reflog…") {
		t.Error("the Reflog dialog still renders")
	}
	st := h.app.branchCreateUI()
	if !st.open {
		t.Fatalf("the New Branch dialog did not open; texts=%q", h.ui.Texts())
	}
	if st.sourceRef != dropped {
		t.Fatalf("sourceRef = %q, want the entry's full commit hash %q — never the moving selector", st.sourceRef, dropped)
	}
	if st.expectedOID != dropped {
		t.Fatalf("expectedOID = %q, want %q", st.expectedOID, dropped)
	}
	// An entry has no name but its commit's hash, which the dialog says once.
	if !hasExactText(h.ui, short7(dropped)) {
		t.Errorf("start point is not %q alone; texts=%q", short7(dropped), h.ui.Texts())
	}

	// Creating the branch through the dialog recovers the commit: the new
	// branch points at exactly it.
	typeBranchCreateName(t, h, "recovered")
	if btn, ok := confirmBranchCreateButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Create Branch = %+v (found=%v), want enabled", btn, ok)
	}
	if err := h.ui.Click("Confirm New Branch From"); err != nil {
		t.Fatalf("click Confirm New Branch From: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("creating the branch failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/heads/recovered"); got != dropped {
		t.Fatalf("recovered = %q, want the dropped commit %q", got, dropped)
	}
}

// Checkout Commit… closes the Reflog dialog and opens the Checkout Commit
// dialog of the entry's commit; confirming detaches HEAD at it.
func TestReflogCheckoutCommitDetachesHead(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-checkout")
	h := openReflogHarness(t, repo)

	chooseReflogRowItem(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"), "Checkout Commit…")

	if reflogStateOf(h).open {
		t.Fatal("the Reflog dialog survived choosing Checkout Commit…")
	}
	if !hasExactText(h.ui, "HEAD will be detached at "+short7(dropped)+" drop me") {
		t.Fatalf("the Checkout Commit dialog did not open for the dropped commit; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Checkout Commit"); err != nil {
		t.Fatalf("click Confirm Checkout Commit: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the checkout failed: %v", err)
	}
	assertDetached(t, repo.Path(), dropped)
}

// The copy items of the row menu write the clipboard while the dialog is
// open on the History page.
func TestReflogCopyItemsOnHistoryPage(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-copy-history")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openReflogThroughMenu(t, h)
	h.drain()

	row := reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me")
	chooseReflogRowItem(t, h, row, "Copy Commit SHA")
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != dropped {
		t.Fatalf("clipboard = %q, want the dropped commit's full hash %q", got, dropped)
	}
	// Copying never closes the dialog.
	if !reflogStateOf(h).open {
		t.Fatal("copying closed the Reflog dialog")
	}

	chooseReflogRowItem(t, h, row, "Copy Commit Subject")
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != "drop me" {
		t.Fatalf("clipboard = %q, want the subject %q", got, "drop me")
	}
}

// The copy items write the clipboard on the Local Changes page too: the
// flush riding the Checkout Commit dialog's mount covers every page the
// Reflog dialog can open on.
func TestReflogCopyItemsOnChangesPage(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-copy-changes")
	// openReflogHarness leaves the app on the Local Changes page.
	h := openReflogHarness(t, repo)
	if a := h.app; a.route.page != pageChanges {
		t.Fatalf("page = %v, want the Local Changes page", a.route.page)
	}

	chooseReflogRowItem(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"), "Copy Commit SHA")
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != dropped {
		t.Fatalf("clipboard = %q, want the dropped commit's full hash %q", got, dropped)
	}
	if !reflogStateOf(h).open {
		t.Fatal("copying closed the Reflog dialog")
	}
}

// While a repository write is in flight both write actions of the row menu
// are disabled, and the copy items stay enabled.
func TestReflogMenuItemsDisabledWhileBusy(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-busy")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openReflogThroughMenu(t, h)
	h.drain()

	h.queue.PauseWorkers()
	started := h.app.session.Do("Test write", func(*git.Repo) error { return nil })
	if !started {
		t.Fatal("could not start the write")
	}
	w := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("the session is not busy")
	}

	row := reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me")
	openReflogRowMenu(t, h, row)
	for _, item := range []string{"New Branch…", "Checkout Commit…"} {
		err := h.ui.ChooseMenuItem(item)
		if err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("choosing %q while busy = %v, want a disabled error", item, err)
		}
	}
	if err := h.ui.ChooseMenuItem("Copy Commit SHA"); err != nil {
		t.Fatalf("Copy Commit SHA unavailable while busy: %v", err)
	}
	h.ui.Frame()
	if got := h.ui.Clipboard(); got != dropped {
		t.Fatalf("clipboard while busy = %q, want %q", got, dropped)
	}
	if h.app.branchCreateUI().open || commitMiscUI(h.app).checkoutOpen {
		t.Fatal("a disabled menu item opened its dialog")
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(w)
	h.drain()
}

// While an operation is in progress — here a merge with conflicts — the
// Checkout Commit… item of the row menu is disabled, because moving HEAD
// then would corrupt the operation; New Branch… stays enabled because it
// does not touch the working tree.
func TestReflogCheckoutDisabledDuringMerge(t *testing.T) {
	repo := newGitRepo(t, "reflog-merge")
	repo.CommitFile("conflict.txt", "base\n", "base commit")
	repo.CreateBranch("side")
	repo.WriteFile("conflict.txt", "main\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-q", "-m", "main edits")
	repo.Checkout("side")
	repo.WriteFile("conflict.txt", "side\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-q", "-m", "side edits")
	repo.Checkout("main")
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side"); err == nil {
		t.Fatalf("conflicting merge unexpectedly succeeded: %s", out)
	}

	h := openReflogHarness(t, repo)
	if got := h.app.session.Snapshot().Status.State; got != "merge" {
		t.Fatalf("fixture: state = %q, want merge", got)
	}

	openReflogRowMenu(t, h, reflogRowLabel("HEAD@{0}", "checkout: moving from side to main", "main edits"))
	err := h.ui.ChooseMenuItem("Checkout Commit…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Checkout Commit… during a merge = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()
	if commitMiscUI(h.app).checkoutOpen {
		t.Fatal("the checkout dialog opened during a merge")
	}
}

// With HEAD detached at exactly the row's commit, its Checkout Commit…
// item is disabled: the checkout would be a no-op. The detach itself is
// the newest reflog entry, and the row whose commit HEAD already sits at
// is the one the last checkout landed on.
func TestReflogCheckoutDisabledWhenDetachedThere(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-detached")
	repo.Git("checkout", "--detach", dropped)

	h := openReflogHarness(t, repo)
	if got := h.app.session.Snapshot().Status.Branch; got != "" {
		t.Fatalf("fixture: branch = %q, want detached", got)
	}

	// HEAD@{0} is the detach itself: checking out its commit — the dropped
	// one HEAD now sits at — is a no-op, so the item is disabled.
	openReflogRowMenu(t, h, reflogRowLabel("HEAD@{0}", "checkout: moving from main to "+dropped, "drop me"))
	err := h.ui.ChooseMenuItem("Checkout Commit…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Checkout Commit… of the detached-at commit = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()
	if commitMiscUI(h.app).checkoutOpen {
		t.Fatal("the checkout dialog opened for the commit HEAD is already at")
	}
	// The amend row names the amended commit, which HEAD is not at: its
	// item stays enabled and opens the dialog.
	openReflogRowMenu(t, h, reflogRowLabel("HEAD@{1}", "commit (amend): second amended", "second amended"))
	if err := h.ui.ChooseMenuItem("Checkout Commit…"); err != nil {
		t.Fatalf("choose Checkout Commit… of another commit: %v\nmenu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !commitMiscUI(h.app).checkoutOpen {
		t.Fatal("the checkout dialog did not open for the other commit")
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// The New Branch dialog a reflog row opens survives on the Local Changes
// page, where the dialog mounted before it: only one dialog shows at a
// time.
func TestReflogNewBranchDialogOnChangesPage(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-branch-changes")
	h := openReflogHarness(t, repo)
	if a := h.app; a.route.page != pageChanges {
		t.Fatalf("page = %v, want the Local Changes page", a.route.page)
	}

	chooseReflogRowItem(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"), "New Branch…")
	if reflogStateOf(h).open {
		t.Fatal("the Reflog dialog survived choosing New Branch…")
	}
	st := h.app.branchCreateUI()
	if !st.open {
		t.Fatal("the New Branch dialog did not open on the Local Changes page")
	}
	if st.sourceRef != dropped {
		t.Fatalf("sourceRef = %q, want %q", st.sourceRef, dropped)
	}
	if !h.ui.HasText("Start point:") {
		t.Fatalf("the New Branch dialog does not render; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}

// Choosing Checkout Commit… from the Reflog dialog while on the History
// page mounts exactly one Checkout Commit modal: commitActionModals owns
// the mount on History and reflogModals skips it there.
func TestReflogCheckoutCommitOnHistoryPageMountsSingleModal(t *testing.T) {
	repo, dropped, _ := reflogAppFixture(t, "reflog-checkout-history-single")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v, want History", h.app.route.page)
	}
	openReflogThroughMenu(t, h)
	h.drain()

	chooseReflogRowItem(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"), "Checkout Commit…")
	if reflogStateOf(h).open {
		t.Fatal("the Reflog dialog survived choosing Checkout Commit… on History")
	}
	if !commitMiscUI(h.app).checkoutOpen {
		t.Fatal("the Checkout Commit dialog did not open on History")
	}
	if framedDialogs != 1 {
		t.Fatalf("framedDialogs = %d, want 1 (duplicate checkoutCommitModal mount)", framedDialogs)
	}
	confirmCount := 0
	for _, info := range h.ui.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "Confirm Checkout Commit" {
			confirmCount++
		}
	}
	if confirmCount != 1 {
		t.Fatalf("Confirm Checkout Commit button count = %d, want 1", confirmCount)
	}
	if !hasExactText(h.ui, "HEAD will be detached at "+short7(dropped)+" drop me") {
		t.Fatalf("Checkout Commit dialog text missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
}
