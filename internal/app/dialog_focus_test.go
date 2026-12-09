package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// The tests of this file pin the initial keyboard focus of the destructive
// confirmation dialogs: a dialog whose primary button discards work — red,
// never armed by Enter — opens with the focus on its cancel button, unless
// its own body asks for the focus with AutoFocus. Every dialog opens through
// its real entry — the sidebar menus and action bars on real repositories —
// and the keys go through the window's input path. Pressing Enter or Space
// at open is the focused cancel's own click: the dialog closes, no checkbox
// is ticked, and no write runs. The focus ring never lands on a body
// checkbox of a freshly opened destructive dialog, where Enter would tick
// the destructive agreement in passing — a toggle takes Space before every
// shortcut and Enter after the shortcuts a destructive dialog never
// registers.

// roleName names the roles a focus failure message can meet; an unnamed one
// falls back to its number.
func roleName(r ui.Role) string {
	switch r {
	case ui.RoleButton:
		return "button"
	case ui.RoleCheckBox:
		return "checkbox"
	case ui.RoleRadio:
		return "radio"
	case ui.RoleTextField:
		return "text field"
	case ui.RolePopUpButton:
		return "pop-up button"
	case ui.RoleText:
		return "text"
	case ui.RoleLink:
		return "link"
	case ui.RoleListItem:
		return "list item"
	default:
		return fmt.Sprintf("role %d", int(r))
	}
}

// focusedElement describes the one element of the last frame that holds the
// keyboard focus, for failure messages that must say where the focus
// actually sits.
func focusedElement(tt *ui.Tester) string {
	for _, a := range tt.AccessAll() {
		if a.Focused {
			return "the " + roleName(a.Role) + " " + strconv.Quote(a.Name)
		}
	}
	return "nothing"
}

// requireCancelFocused fails the test unless the dialog's Cancel button is
// present and holds the keyboard focus, reporting the element that does.
func requireCancelFocused(t *testing.T, h *testHarness) {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel")
	if !ok {
		t.Fatalf("the dialog's Cancel button is missing; texts=%q", h.ui.Texts())
	}
	if !btn.Focused {
		t.Fatalf("the focus is on %s at open, want on the Cancel button", focusedElement(h.ui))
	}
}

// requireDialogClosed fails the test while the frame still counts a dialog
// open in the main window.
func requireDialogClosed(t *testing.T, h *testHarness, what string) {
	t.Helper()
	if h.app.dialogOpen {
		t.Fatalf("%s stayed open after the key, want closed by the focused cancel; texts=%q", what, h.ui.Texts())
	}
}

// Opening the Deinit Submodule confirmation of a submodule holding
// uncommitted files puts the focus on Cancel, not on the discard checkbox
// the body carries. Enter at open is the cancel click: the dialog closes
// with the box unticked, and no submodule deinit or discard runs.
func TestDialogFocusDeinitSubmoduleEnterCancels(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "df-deinit-enter")
	super.WriteFile("lib/dirty.txt", "dirty bytes\n")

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

	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files")
	if !ok {
		t.Fatalf("the discard checkbox missing; texts=%q", h.ui.Texts())
	}
	if box.Checked {
		t.Fatal("the discard checkbox opens checked")
	}
	if box.Focused {
		t.Fatalf("the discard checkbox holds the focus at open — Enter ticks it in passing; focus is on %s", focusedElement(h.ui))
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the deinit confirmation")
	if submoduleUI(h.app).deinitOpen {
		t.Fatal("the deinit dialog state is still open after Enter")
	}
	for _, e := range activityEntries(h) {
		if strings.Contains(e.label, "Deinit submodule") {
			t.Fatalf("Enter ran the destructive write %q", e.label)
		}
		commands := entryCommands(t, e)
		for _, cmd := range commands {
			if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "deinit" {
				t.Fatalf("git submodule deinit ran although Enter must cancel; entry %q commands %v", e.label, commands)
			}
		}
	}
	assertFileBytes(t, super, "lib/dirty.txt", "dirty bytes\n")
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// The keyboard path into the destructive choice stays open: Tab reaches the
// discard checkbox from the focused cancel, Space ticks it, and the
// confirmation the click then runs deinitializes exactly as before.
func TestDialogFocusDeinitSubmoduleTabSpaceTicksAndConfirms(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "df-deinit-tab")
	super.WriteFile("lib/dirty.txt", "dirty bytes\n")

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
	requireCancelFocused(t, h)

	// Shift+Tab walks backwards from cancel, past the disabled Deinit
	// button, onto the body's own first control: the discard checkbox.
	h.ui.Key(ui.Shift, ui.KeyTab)
	h.ui.Frame()
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files")
	if !ok {
		t.Fatalf("the discard checkbox missing; texts=%q", h.ui.Texts())
	}
	if !box.Focused {
		t.Fatalf("Shift+Tab did not reach the discard checkbox; focus is on %s", focusedElement(h.ui))
	}
	if box.Checked {
		t.Fatal("the discard checkbox is checked before Space")
	}

	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	box, ok = h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files")
	if !ok || !box.Checked {
		t.Fatalf("Space did not tick the focused checkbox: %+v found=%v", box, ok)
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Deinit Submodule")
	if !ok || btn.Disabled {
		t.Fatalf("Confirm Deinit Submodule after Space = %+v (ok=%v), want enabled", btn, ok)
	}

	mustClick(t, h, "Deinit")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the keyboard-armed deinit failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(super.Path(), "lib"))
	if err != nil {
		t.Fatalf("read the submodule directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("the deinitialized working tree holds %d entries, want 0 — the keyboard-confirmed write did not run", len(entries))
	}
}

// Opening the Reset confirmation puts the focus on Cancel, not on the
// body's radios. Enter at open is the cancel click: the dialog closes, no
// reset runs, and the working tree is exactly as it was.
func TestDialogFocusResetEnterCancels(t *testing.T) {
	repo := newGitRepo(t, "df-reset-enter")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.WriteFile("f.txt", "v2\n")
	repo.Git("add", "--", "f.txt")
	repo.Git("commit", "-m", "update f to v2")
	c2 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("f.txt", "dirty\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openResetModalOnMain(t, h, c1, "add f v1")

	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the reset confirmation")
	if commitActionsUI(h.app).resetOpen {
		t.Fatal("the reset dialog state is still open after Enter")
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); got != c2 {
		t.Fatalf("HEAD moved although Enter must cancel: %q, want %q", got, c2)
	}
	assertFileBytes(t, repo, "f.txt", "dirty\n")
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// Opening the Delete Branches batch confirmation puts the focus on Cancel,
// not on the first row's checkbox or the remote-deletion box. Enter at open
// is the cancel click: the dialog closes unticked and nothing is deleted,
// locally or on the server.
func TestDialogFocusBatchDeleteBranchesEnterCancels(t *testing.T) {
	repo := newGitRepo(t, "df-batch-branches")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	for _, br := range []string{"rb1", "rb2"} {
		repo.CreateBranch(br)
	}
	bareDir := repo.AddBareRemote("origin")
	repo.Git("push", "-q", "origin", "rb1:refs/heads/rb1", "rb2:refs/heads/rb2")
	for _, br := range []string{"rb1", "rb2"} {
		repo.Git("branch", "--set-upstream-to", "origin/"+br, br)
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	selectBranchesForBatch(t, h, "rb1", "rb2")
	chooseBatchItem(t, h, "rb1", "Delete 2 Branches…")
	if !hasExactText(h.ui, "Delete Branches") {
		t.Fatalf("Delete Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also delete corresponding remote branches"); !ok {
		t.Fatalf("remote deletion checkbox missing; texts=%q", h.ui.Texts())
	}
	row, ok := h.ui.AccessByRole(ui.RoleCheckBox, "rb1")
	if !ok {
		t.Fatalf("the rb1 row checkbox missing; texts=%q", h.ui.Texts())
	}
	if row.Focused {
		t.Fatalf("the first row checkbox holds the focus at open — Enter unticks the branch in passing; focus is on %s", focusedElement(h.ui))
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Delete Branches dialog")
	if h.app.refsView.batchDelOpen {
		t.Fatal("the batch delete dialog state is still open after Enter")
	}
	for _, br := range []string{"rb1", "rb2"} {
		if !branchExists(t, repo, br) {
			t.Fatalf("%s is gone although Enter must cancel", br)
		}
		if gitOutTrim(t, bareDir, "branch", "--list", br) == "" {
			t.Fatalf("origin/%s is gone although Enter must cancel", br)
		}
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// The Delete Branch confirmation of an unmerged branch — the force-delete
// agreement's dialog — answers its asynchronous check with the focus still
// on Cancel. Enter there is the cancel click: the branch survives, the
// agreement stays unticked, and no delete runs.
func TestDialogFocusDeleteBranchUnmergedEnterCancels(t *testing.T) {
	repo := setupSidebarRepo(t, "df-del-branch")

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
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "I understand, force delete this branch")
	if !ok {
		t.Fatalf("the force agreement checkbox missing; texts=%q", h.ui.Texts())
	}
	if box.Focused {
		t.Fatalf("the force agreement checkbox holds the focus — Enter ticks it in passing; focus is on %s", focusedElement(h.ui))
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Delete Branch dialog")
	if h.app.refsView.delOpen {
		t.Fatal("the Delete Branch dialog state is still open after Enter")
	}
	if !branchExists(t, repo, "unmerged") {
		t.Fatal("Enter deleted the unmerged branch")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// The Delete Tag confirmation answers its verification with the focus on
// Cancel. Enter there is the cancel click: the tag survives.
func TestDialogFocusDeleteTagEnterCancels(t *testing.T) {
	repo, _, _ := tagsSidebarRepo(t, "df-del-tag")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openTagDeleteDialog(t, h, "lw")
	h.drain()
	if !h.ui.HasText("Lightweight tag") {
		t.Fatalf("the verification answer did not land; texts=%q", h.ui.Texts())
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Delete Tag dialog")
	if h.app.tagsUI().delOpen {
		t.Fatal("the Delete Tag dialog state is still open after Enter")
	}
	if !tagRefExists(t, repo, "lw") {
		t.Fatal("Enter deleted the tag")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// Opening the Delete Tags batch confirmation puts the focus on Cancel, not
// on a row checkbox or the remote-deletion box. Enter at open is the cancel
// click: the tags survive locally and on the server.
func TestDialogFocusBatchDeleteTagsEnterCancels(t *testing.T) {
	repo, _, _ := refBatchFixture(t, "df-batch-tags")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	selectTagsForBatch(t, h, "rel-1", "rel-2")
	chooseBatchItem(t, h, "rel-1", "Delete 2 Tags…")
	if !hasExactText(h.ui, "Delete Tags") {
		t.Fatalf("Delete Tags dialog did not open; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also delete from remotes"); !ok {
		t.Fatalf("remote deletion checkbox missing; texts=%q", h.ui.Texts())
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Delete Tags dialog")
	if h.app.refsView.tdOpen {
		t.Fatal("the Delete Tags dialog state is still open after Enter")
	}
	for _, tag := range []string{"rel-1", "rel-2"} {
		if !tagRefExists(t, repo, tag) {
			t.Fatalf("%s is gone although Enter must cancel", tag)
		}
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// Opening the Delete Remote Branches batch confirmation puts the focus on
// Cancel, not on a row checkbox. Enter at open is the cancel click: the
// branches survive on the server and their tracking references stay.
func TestDialogFocusBatchDeleteRemoteBranchesEnterCancels(t *testing.T) {
	repo, origin, _ := refBatchFixture(t, "df-batch-rb")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	selectRemoteBranchesForBatch(t, h, "origin/alpha", "origin/beta")
	chooseBatchItem(t, h, "origin/alpha", "Delete 2 Remote Branches…")
	if !hasExactText(h.ui, "Delete Remote Branches") {
		t.Fatalf("Delete Remote Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Delete Remote Branches dialog")
	if h.app.refsView.rbdOpen {
		t.Fatal("the Delete Remote Branches dialog state is still open after Enter")
	}
	for _, br := range []string{"alpha", "beta"} {
		if !bareHasBranch(t, origin, br) {
			t.Fatalf("origin/%s is gone although Enter must cancel", br)
		}
		if !trackingRefExists(t, repo, "origin/"+br) {
			t.Fatalf("the tracking reference of origin/%s is gone although Enter must cancel", br)
		}
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// Opening the Remove Worktree confirmation puts the focus on Cancel, not on
// the force checkbox the body always carries. Enter at open is the cancel
// click: the dialog closes with the box unticked and the checkout exactly
// as it was.
func TestDialogFocusRemoveWorktreeEnterCancels(t *testing.T) {
	repo, linked := worktreeFixture(t, "df-wt-remove", "linked", "topic")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	menu := openWorktreeMenu(t, h, linked)
	if err := h.ui.ChooseMenuItem("Remove Worktree…"); err != nil {
		t.Fatalf("choose Remove Worktree…: %v; menu=%q", err, menu)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Remove Worktree") {
		t.Fatalf("remove dialog did not open; texts=%q", h.ui.Texts())
	}
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also delete uncommitted changes and untracked files")
	if !ok {
		t.Fatalf("force checkbox missing; texts=%q", h.ui.Texts())
	}
	if box.Focused {
		t.Fatalf("the force checkbox holds the focus at open — Enter ticks it in passing; focus is on %s", focusedElement(h.ui))
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Remove Worktree dialog")
	if worktreeUI(h.app).remOpen {
		t.Fatal("the Remove Worktree dialog state is still open after Enter")
	}
	if _, err := os.Stat(linked); err != nil {
		t.Fatalf("the linked checkout is gone although Enter must cancel: %v", err)
	}
	if out := repo.Git("worktree", "list", "--porcelain"); !strings.Contains(out, linked) {
		t.Fatalf("git forgot the checkout although Enter must cancel:\n%s", out)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// Opening the Drop Stash confirmation puts the focus on Cancel. Enter at
// open is the cancel click: the stash entry survives.
func TestDialogFocusDropStashEnterCancels(t *testing.T) {
	repo := setupStashRepo(t, "df-stash-drop")
	h := openStashApp(t, repo)
	want := stashHashes(t, repo.Path())

	openDropDialog(t, h, "stash@{0}")
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Drop Stash dialog")
	if h.app.stashUI().dropOpen {
		t.Fatal("the Drop Stash dialog state is still open after Enter")
	}
	if got := stashHashes(t, repo.Path()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("stash after Enter = %v, want unchanged %v — Enter must cancel, never drop", got, want)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// Regression of the non-destructive frame: the Fetch dialog keeps opening
// with the focus on its autofocused primary button, so Enter at open is the
// confirm — the fetch runs — and the body's checkboxes are never toggled in
// passing.
func TestDialogFocusFetchEnterStillConfirms(t *testing.T) {
	repo := newGitRepo(t, "df-fetch-enter")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	peerHead := pushPeerCommit(t, bareDir, "main", "p.txt", "p\n", "peer commit")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	openToolbarFetchDialog(t, h)
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Fetch"); !ok || !btn.Focused {
		t.Fatalf("Confirm Fetch not focused at open: %+v found=%v, want present and focused; focus is on %s", btn, ok, focusedElement(h.ui))
	}
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Prune remote-tracking branches")
	if !ok || !box.Checked {
		t.Fatalf("the prune box at open = %+v found=%v, want present and checked by default", box, ok)
	}

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if syncStateFor(h.app).fetchDlg.open {
		t.Fatal("the Fetch dialog stayed open after Enter")
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("fetch by Enter failed: %v", err)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "refs/remotes/origin/main")); got != peerHead {
		t.Fatalf("origin/main = %q, want %q — Enter must still confirm a non-destructive dialog", got, peerHead)
	}
	// The fetch ran through the unchanged choices: the prune default is the
	// sheet the dialog opened with, and no toggle flipped in passing.
	if !h.store.Sheet(store.FetchPrune, false) {
		t.Fatal("the prune sheet flipped off although Enter must not toggle a checkbox")
	}
}

// The destructive frame's one exception, driven on dialogFrame itself
// because no production destructive dialog carries it today: a dialog
// whose body takes the focus itself with AutoFocus declares it with
// keepBodyFocus on the cancel action, and the frame's cancel autofocus
// must not steal the body's focus — while the same destructive dialog
// without the declaration opens with the focus on cancel.
func TestDialogFocusBodyAutoFocusKeepsFocus(t *testing.T) {
	build := func(keepBodyFocus bool) *ui.Tester {
		open := true
		name := ""
		return ui.NewTester(func(c *ui.Context) {
			p := paletteForTheme(c.Theme())
			dialogFrame(c, p, "synthetic-modal", &open, "Synthetic", 430, func() {
				ui.TextInput(c.Key("synthetic-input"), &name).Label("Synthetic Name").AutoFocus()
			},
				dialogAction{key: "synthetic-cancel", text: "Cancel", label: "Cancel", keepBodyFocus: keepBodyFocus},
				dialogAction{key: "synthetic-confirm", text: "Destroy", label: "Confirm Destroy", destructive: true})
		}, 800, 600)
	}

	t.Run("keepBodyFocus leaves the focus in the body", func(t *testing.T) {
		tt := build(true)
		tt.Frame()
		if field, ok := tt.AccessByRole(ui.RoleTextField, "Synthetic Name"); !ok || !field.Focused {
			t.Fatalf("the body's autofocused input = %+v found=%v, want present and focused — the frame's cancel must not steal the focus the body took", field, ok)
		}
		if btn, ok := tt.AccessByRole(ui.RoleButton, "Cancel"); !ok || btn.Focused {
			t.Fatalf("Cancel = %+v found=%v, want present and unfocused while the body holds the focus", btn, ok)
		}
	})

	t.Run("no keepBodyFocus lands on cancel", func(t *testing.T) {
		tt := build(false)
		tt.Frame()
		if field, ok := tt.AccessByRole(ui.RoleTextField, "Synthetic Name"); !ok || field.Focused {
			t.Fatalf("the input = %+v found=%v, want present and unfocused — the cancel autofocus wins undeclared", field, ok)
		}
		if btn, ok := tt.AccessByRole(ui.RoleButton, "Cancel"); !ok || !btn.Focused {
			t.Fatalf("Cancel = %+v found=%v, want present and focused at open", btn, ok)
		}
	})
}

// Pressing Space at open on a destructive dialog with a discard checkbox
// activates the focused Cancel button instead of toggling the checkbox: the
// dialog closes, the discard option stays unticked, and no git write runs.
func TestDialogFocusDeinitSubmoduleSpaceCancels(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "df-deinit-space")
	super.WriteFile("lib/dirty.txt", "dirty bytes\n")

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

	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files")
	if !ok {
		t.Fatalf("the discard checkbox missing; texts=%q", h.ui.Texts())
	}
	if box.Checked || box.Focused {
		t.Fatalf("the discard checkbox at open = %+v, want unchecked and unfocused", box)
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the deinit confirmation")
	if st := submoduleUI(h.app); st.deinitOpen || st.deinitDiscard {
		t.Fatalf("deinit dialog state after Space = open:%v discard:%v, want both false", st.deinitOpen, st.deinitDiscard)
	}
	for _, e := range activityEntries(h) {
		if strings.Contains(e.label, "Deinit submodule") {
			t.Fatalf("Space ran the destructive write %q", e.label)
		}
		commands := entryCommands(t, e)
		for _, cmd := range commands {
			if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "deinit" {
				t.Fatalf("git submodule deinit ran although Space must cancel; entry %q commands %v", e.label, commands)
			}
		}
	}
	assertFileBytes(t, super, "lib/dirty.txt", "dirty bytes\n")
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the cancel produced an action error: %v", err)
	}
}

// A dialog that opens non-destructive and turns destructive mid-flight keeps
// the keyboard focus on the control the user just interacted with instead of
// jumping to Cancel. Opening Push starts non-destructive without focusing
// Cancel; ticking Force push flips the dialog to destructive on a later
// frame, and the focus stays on the Force checkbox so Space toggles it back
// off rather than pressing Cancel.
func TestDialogFocusPushMidFlightDestructiveKeepsFocus(t *testing.T) {
	repo, bareDir, _ := aheadFixture(t, "df-push-midflight")
	pushPeerCommit(t, bareDir, "main", "peer.txt", "peer\n", "peer diverging commit")
	before := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main"))

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	openToolbarPushDialog(t, h)
	if cancel, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok {
		t.Fatalf("Cancel missing at Push open; texts=%q", h.ui.Texts())
	} else if cancel.Focused {
		t.Fatal("Cancel took the focus at open of the non-destructive Push dialog")
	}

	if err := h.ui.Click("Force push (with lease)"); err != nil {
		t.Fatalf("click Force push (with lease): %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Force Push"); !ok {
		t.Fatalf("Confirm Force Push missing after ticking Force; texts=%q", h.ui.Texts())
	} else if btn.Focused {
		t.Fatal("the destructive Confirm Force Push button took the focus when Force was ticked")
	}
	if cancel, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok {
		t.Fatalf("Cancel missing after ticking Force; texts=%q", h.ui.Texts())
	} else if cancel.Focused {
		t.Fatal("Cancel stole the focus when Push turned destructive mid-flight")
	}
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Force push (with lease)")
	if !ok || !box.Checked || !box.Focused {
		t.Fatalf("Force push checkbox after click = %+v found=%v, want checked and focused; focus is on %s", box, ok, focusedElement(h.ui))
	}

	// Space acts on the still-focused checkbox rather than closing via Cancel.
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	h.drain()

	if !pushDialogUI(h.app).open || !h.app.dialogOpen {
		t.Fatal("Space closed the Push dialog instead of unticking the focused Force checkbox")
	}
	box, ok = h.ui.AccessByRole(ui.RoleCheckBox, "Force push (with lease)")
	if !ok || box.Checked || !box.Focused {
		t.Fatalf("Force push checkbox after Space = %+v found=%v, want unchecked and focused; focus is on %s", box, ok, focusedElement(h.ui))
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != before {
		t.Fatalf("bare refs/heads/main = %q, want unchanged %q", got, before)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected action error: %v", err)
	}
}

// Single-button dialogs keep the initial focus on their sole cancel button
// even when their body holds focusable controls: opening Signing Key puts
// the focus on Cancel rather than on the Default key row, so Enter closes
// the dialog cleanly.
func TestDialogFocusSingleButtonSigningKeyEnterCancels(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "df-sign-key-single")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	commitSignInstallLocalFakeGPG(t, repo)

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.ui.Frame()
	h.drain()

	row, ok := h.ui.AccessByRole(ui.RoleListItem, "Signing key Default")
	if !ok {
		t.Fatalf("Signing key Default row missing; texts=%q", h.ui.Texts())
	}
	if row.Focused {
		t.Fatalf("Signing key Default holds the focus at open instead of Cancel; focus is on %s", focusedElement(h.ui))
	}
	requireCancelFocused(t, h)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()

	requireDialogClosed(t, h, "the Signing Key dialog")
	if h.app.changesView.signKeyOpen {
		t.Fatal("the Signing Key dialog state is still open after Enter")
	}
}
