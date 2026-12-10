package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// assertResetDialogOpenWithChoices verifies the Reset dialog is still open
// with the choices the test made: the Hard mode chosen and its agreement
// ticked. Both the rendered dialog and the draft state answer, because a
// dialog that lost its draft would reopen blank rather than disappear.
func assertResetDialogOpenWithChoices(t *testing.T, h *testHarness, what string) {
	t.Helper()
	if !hasExactText(h.ui, "Reset Current Branch to Revision") {
		t.Fatalf("%s: the Reset dialog closed; texts=%q", what, h.ui.Texts())
	}
	st := commitActionsUI(h.app)
	if !st.resetOpen {
		t.Fatalf("%s: resetOpen is false — the draft was cleared", what)
	}
	if st.resetMode != "hard" {
		t.Fatalf("%s: reset mode = %q, want the chosen hard", what, st.resetMode)
	}
	if !st.resetHardAgreed {
		t.Fatalf("%s: the hard-mode agreement was lost", what)
	}
	if radio, ok := h.ui.AccessByRole(ui.RoleRadio, "Hard"); !ok || !radio.Checked {
		t.Fatalf("%s: Hard radio = %+v found=%v, want present and checked", what, radio, ok)
	}
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "I understand, discard all local changes"); !ok || !box.Checked {
		t.Fatalf("%s: agreement checkbox = %+v found=%v, want present and checked", what, box, ok)
	}
}

// assertSnapshotHead verifies the session refreshed to wantHead without
// pinning how many internal load generations the refresh took.
func assertSnapshotHead(t *testing.T, h *testHarness, wantHead, what string) {
	t.Helper()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("%s: snapshot load failed: %v", what, err)
	}
	snap := h.app.session.Snapshot()
	if snap.Status.Head != wantHead {
		t.Fatalf("%s: snapshot HEAD = %q, want %q", what, snap.Status.Head, wantHead)
	}
	if len(snap.Commits) == 0 || snap.Commits[0].Hash != wantHead {
		t.Fatalf("%s: snapshot history missing refreshed commit %q", what, wantHead)
	}
}

// An automatic refresh — every kind of check, whether the repository changed
// or not, whether the check reloads or not — must never close the open Reset
// dialog or drop the choices already made in it. The matrix: the interval
// check unchanged and changed, becoming active unchanged and changed, and
// the file-hint check unchanged and changed; unchanged checks do not reload,
// and changed checks update the snapshot.
func TestAutoRefreshKeepsResetDialogOpen(t *testing.T) {
	repo := newGitRepo(t, "ar-dialog-reset")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.CommitFile("g.txt", "g\n", "add g")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())
	openHistoryPageAfterLoad(t, h)

	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement: %v", err)
	}
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "before any refresh")

	// 1. The interval check with the repository unchanged: no reload.
	genBefore := h.app.session.LoadGeneration()
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the unchanged interval check")
	assertResetDialogOpenWithChoices(t, h, "after the unchanged interval check")
	if got := h.app.session.LoadGeneration() - genBefore; got != 0 {
		t.Fatalf("the unchanged interval check reloaded: load generation advanced by %d, want 0", got)
	}

	// 2. The interval check after a terminal commit: the snapshot picks up the
	// commit — and the dialog and its choices stay.
	hCommit := repo.CommitFile("h.txt", "h\n", "terminal commit")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the changed interval check")
	assertResetDialogOpenWithChoices(t, h, "after the changed interval check")
	assertSnapshotHead(t, h, hCommit, "after the changed interval check")

	// 3. Becoming active with nothing new since: no reload.
	genBefore = h.app.session.LoadGeneration()
	rig.clock.advance(5 * time.Second)
	autoRefreshForeground(h.app, true)
	h.drain()
	checkStamped(t, rig, "the unchanged activation check")
	assertResetDialogOpenWithChoices(t, h, "after the unchanged activation check")
	if got := h.app.session.LoadGeneration() - genBefore; got != 0 {
		t.Fatalf("the unchanged activation check reloaded: load generation advanced by %d, want 0", got)
	}

	// 4. Becoming active after another terminal commit: the snapshot updates.
	iCommit := repo.CommitFile("i.txt", "i\n", "second terminal commit")
	rig.clock.advance(5 * time.Second)
	autoRefreshForeground(h.app, true)
	h.drain()
	checkStamped(t, rig, "the changed activation check")
	assertResetDialogOpenWithChoices(t, h, "after the changed activation check")
	assertSnapshotHead(t, h, iCommit, "after the changed activation check")

	// 5. A file hint whose poll finds the status exactly as loaded: no
	// reload, only the diff re-read.
	genBefore = h.app.session.LoadGeneration()
	rig.clock.advance(5 * time.Second)
	rig.factory.watch(t, 0).hint()
	awaitHint(t, rig)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the unchanged hint check")
	assertResetDialogOpenWithChoices(t, h, "after the unchanged hint check")
	if got := h.app.session.LoadGeneration() - genBefore; got != 0 {
		t.Fatalf("the unchanged hint check reloaded: load generation advanced by %d, want 0", got)
	}

	// 6. A file hint after a real working-tree edit: the snapshot picks up the
	// modified file, and the dialog and its choices still stay.
	repo.WriteFile("f.txt", "v1\nedited in an editor\n")
	rig.clock.advance(5 * time.Second)
	rig.factory.watch(t, 0).hint()
	awaitHint(t, rig)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the changed hint check")
	assertResetDialogOpenWithChoices(t, h, "after the changed hint check")
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("after the changed hint check: snapshot load failed: %v", err)
	}
	foundModified := false
	for _, f := range h.app.session.Snapshot().Status.Unstaged {
		if f.Path == "f.txt" {
			foundModified = true
			break
		}
	}
	if !foundModified {
		t.Fatalf("after the changed hint check: snapshot missing edited f.txt; unstaged=%+v", h.app.session.Snapshot().Status.Unstaged)
	}
}

// The window events a display reconfiguration produces — the keyboard and
// the active state leaving and returning, the window hidden and shown, a
// resize, and the backing scale changing as the window moves between
// displays — must never close the open Reset dialog or drop its choices.
// ui.Modal closes only for a click on its backdrop or Escape, and none of
// these events is one.
func TestWindowEventsKeepResetDialogOpen(t *testing.T) {
	repo := newGitRepo(t, "ar-dialog-window")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.CommitFile("g.txt", "g\n", "add g")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement: %v", err)
	}
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "before any window event")

	// The window loses the keyboard and the active state, as when the
	// application or the display session goes away.
	h.ui.SetFocused(false)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "with the keyboard gone")
	h.ui.SetWindowActive(false)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "inactive")
	h.ui.SetWindowActive(true)
	h.ui.SetFocused(true)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "active and focused again")

	// The window is hidden wholesale, as minimizing or an occluding
	// reconfiguration reports it, and shows again.
	h.ui.SetWindowHidden(true)
	h.ui.SetWindowHidden(false)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "hidden and shown again")

	// The backing scale changes, as moving to a display of another density
	// reports it, and the window resizes with the reconfigured screen.
	h.ui.SetScale(2)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "after the scale change to 2x")
	h.ui.SetSize(1000, 700)
	assertResetDialogOpenWithChoices(t, h, "after the resize")
	h.ui.SetScale(1)
	h.ui.SetSize(1200, 800)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "back at 1x and the original size")

	// The sequence a display reconfiguration produces in one go: keyboard
	// gone, window hidden, scale and size changed, then everything back.
	h.ui.SetFocused(false)
	h.ui.SetWindowHidden(true)
	h.ui.SetScale(2)
	h.ui.SetSize(1440, 900)
	h.ui.SetWindowHidden(false)
	h.ui.SetScale(1)
	h.ui.SetSize(1200, 800)
	h.ui.SetFocused(true)
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "after the full reconfiguration sequence")
}

// Over a real SSH connection the interval check behaves as it does locally:
// the unchanged check does not reload, the check after a commit made on the
// server refreshes the snapshot, and neither closes the open Reset dialog or
// drops the choices already made in it.
func TestAutoRefreshKeepsResetDialogOpenLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	c1 := remoteCommitFile(t, srv, repo.Path, "f.txt", "v1\n", "add f v1")
	remoteCommitFile(t, srv, repo.Path, "g.txt", "g\n", "add g")

	h := newTestApp(t, repo)
	rig := installAutoRefresh(t, h)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial SSH load failed: %v", err)
	}
	tickAutoRefresh(t, h)
	if !rig.state.lastSuccess.Equal(rig.clock.now) {
		t.Fatalf("baseline check did not stamp the clock start: %v, want %v", rig.state.lastSuccess, rig.clock.now)
	}
	openHistoryPageAfterLoad(t, h)

	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement: %v", err)
	}
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "before any refresh")

	// The interval check with the repository unchanged: no reload.
	genBefore := h.app.session.LoadGeneration()
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the unchanged SSH interval check")
	assertResetDialogOpenWithChoices(t, h, "after the unchanged SSH interval check")
	if got := h.app.session.LoadGeneration() - genBefore; got != 0 {
		t.Fatalf("the unchanged SSH interval check reloaded: load generation advanced by %d, want 0", got)
	}

	// A commit lands on the server: the next interval check refreshes the
	// snapshot, and the dialog and its choices still stay.
	serverCommit := remoteCommitFile(t, srv, repo.Path, "h.txt", "h\n", "server commit")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the changed SSH interval check")
	assertResetDialogOpenWithChoices(t, h, "after the changed SSH interval check")
	assertSnapshotHead(t, h, serverCommit, "after the changed SSH interval check")
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected action error: %v", err)
	}
}

// The Save Stash dialog keeps its draft — the typed message, the Selected
// files scope and every check mark — through an automatic refresh that
// reloads the snapshot, exactly as the Reset dialog keeps its choices.
func TestAutoRefreshKeepsSaveStashDialogOpen(t *testing.T) {
	repo := newGitRepo(t, "ar-dialog-stash")
	for _, f := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		repo.CommitFile(f, "base\n", "commit "+f)
	}
	repo.WriteFile("a.txt", "base\nchanged a\n")
	repo.WriteFile("b.txt", "base\nchanged b\n")
	repo.WriteFile("c.txt", "base\nchanged c\n")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())

	openSaveStashDialog(t, h)
	writeSaveStashMessage(t, h, "work in progress")
	switchSaveStashToSelected(t, h)
	// Uncheck c.txt: a partial selection is the draft the refresh must not lose.
	if err := h.ui.Click("Stash c.txt"); err != nil {
		t.Fatalf("uncheck c.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if box := mustSaveStashCheck(t, h, "c.txt"); box.Checked {
		t.Fatal("fixture: c.txt still checked after the uncheck click")
	}

	assertStashDraft := func(what string) {
		t.Helper()
		if !hasExactText(h.ui, "Save Stash") {
			t.Fatalf("%s: the Save Stash dialog closed; texts=%q", what, h.ui.Texts())
		}
		st := h.app.stashUI()
		if !st.saveOpen {
			t.Fatalf("%s: saveOpen is false — the draft was cleared", what)
		}
		if st.saveMessage != "work in progress" {
			t.Fatalf("%s: message = %q, want the typed draft", what, st.saveMessage)
		}
		if st.saveScope != stashScopeSelected {
			t.Fatalf("%s: scope = %d, want Selected files", what, st.saveScope)
		}
		if !st.saveChecked["a.txt"] || !st.saveChecked["b.txt"] {
			t.Fatalf("%s: a.txt/b.txt lost their check marks: %v", what, st.saveChecked)
		}
		if st.saveChecked["c.txt"] {
			t.Fatalf("%s: c.txt is checked again — the uncheck was lost", what)
		}
	}
	assertStashDraft("before any refresh")

	// The unchanged interval check.
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the unchanged interval check")
	assertStashDraft("after the unchanged interval check")

	// A hint after an external edit of another file: the status differs, the
	// check reloads, the new file joins the list unchecked, and the draft —
	// including c.txt's missing check — survives.
	repo.WriteFile("d.txt", "base\nchanged d\n")
	rig.clock.advance(5 * time.Second)
	rig.factory.watch(t, 0).hint()
	awaitHint(t, rig)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the changed hint check")
	assertStashDraft("after the changed hint check")
	if box := mustSaveStashCheck(t, h, "d.txt"); box.Checked {
		t.Fatal("d.txt joined the list checked — files new to the list must start unchecked")
	}
}

// The Delete Branches dialog keeps its rows and their check marks through an
// automatic refresh that reloads the snapshot, exactly as the Reset dialog
// keeps its choices.
func TestAutoRefreshKeepsDeleteBranchesDialogOpen(t *testing.T) {
	repo := newGitRepo(t, "ar-dialog-batch")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CommitFile("f.txt", "v1\n", "add f v1")
	for _, br := range []string{"alpha", "beta"} {
		repo.CreateBranch(br)
	}

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())

	selectBranchesForBatch(t, h, "alpha", "beta")
	chooseBatchItem(t, h, "alpha", "Delete 2 Branches…")
	if !hasExactText(h.ui, "Delete Branches") {
		t.Fatalf("the Delete Branches dialog did not open; texts=%q", h.ui.Texts())
	}
	// Uncheck beta: a partial selection is the draft the refresh must not lose.
	if err := h.ui.Click("beta"); err != nil {
		t.Fatalf("uncheck beta: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	assertBatchDraft := func(what string) {
		t.Helper()
		if !hasExactText(h.ui, "Delete Branches") {
			t.Fatalf("%s: the Delete Branches dialog closed; texts=%q", what, h.ui.Texts())
		}
		st := &h.app.refsView
		if !st.batchDelOpen {
			t.Fatalf("%s: batchDelOpen is false — the dialog was cleared", what)
		}
		if len(st.batchDelRows) != 2 {
			t.Fatalf("%s: dialog rows = %d, want the captured 2", what, len(st.batchDelRows))
		}
		for _, row := range st.batchDelRows {
			switch row.name {
			case "alpha":
				if !row.checked {
					t.Fatalf("%s: alpha lost its check mark", what)
				}
			case "beta":
				if row.checked {
					t.Fatalf("%s: beta is checked again — the uncheck was lost", what)
				}
			}
		}
	}
	assertBatchDraft("before any refresh")

	// The unchanged interval check.
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the unchanged interval check")
	assertBatchDraft("after the unchanged interval check")

	// A terminal commit the interval check picks up: the snapshot updates, and
	// the captured rows and their check marks survive.
	gCommit := repo.CommitFile("g.txt", "g\n", "terminal commit")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the changed interval check")
	assertBatchDraft("after the changed interval check")
	assertSnapshotHead(t, h, gCommit, "after the changed interval check")
}
