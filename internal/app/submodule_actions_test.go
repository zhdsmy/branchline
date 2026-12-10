package app

// Tests of the submodule row menu's Init, Sync and Deinit items and the
// writes behind them. Init and Sync never touch the working tree, so they
// run without a confirmation; the write worker still re-reads .gitmodules
// before running, so a submodule removed between the click and the write is
// never touched. Deinit asks first: the dialog reads the submodule's state
// when it opens, says what deinit means and what would be lost, and the
// write worker re-reads both .gitmodules and the state before running — a
// submodule that changed after the dialog opened is never discarded by the
// stale answer.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
)

// submoduleMenuExpectation is the full context menu of a submodule row in
// display order, separators as "-", exactly as h.ui.Menu lists them.
var submoduleMenuExpectation = []string{
	"Open", "Update Submodule", "Init Submodule", "Sync Submodule URL", "Copy Path", "-", "Deinit Submodule…",
}

// requireSubmoduleMenu right-clicks the submodule row and asserts the menu
// is exactly the expected item list, returning it with the menu still open.
func requireSubmoduleMenu(t *testing.T, h *testHarness, path string) []string {
	t.Helper()
	menu := openSubmoduleMenu(t, h, path)
	if len(menu) != len(submoduleMenuExpectation) {
		t.Fatalf("submodule menu %q, want exactly %q", menu, submoduleMenuExpectation)
	}
	for i, w := range submoduleMenuExpectation {
		if menu[i] != w {
			t.Fatalf("submodule menu item %d = %q, want %q; menu %q", i, menu[i], w, menu)
		}
	}
	return menu
}

// requireMenuItemDisabled asserts choosing item in the currently open menu
// fails with the disabled refusal. The menu stays open for the next probe.
func requireMenuItemDisabled(t *testing.T, h *testHarness, item string) {
	t.Helper()
	err := h.ui.ChooseMenuItem(item)
	if err == nil {
		t.Fatalf("%s is enabled, want disabled", item)
	}
	if !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("%s: error %v is not the disabled refusal", item, err)
	}
}

// The submodule row's context menu is Open, Update Submodule, Init
// Submodule, Sync Submodule URL, Copy Path, a separator and Deinit
// Submodule…, in that order.
func TestSubmoduleMenuOrderAndSeparator(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-order")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	menu := requireSubmoduleMenu(t, h, "lib")
	if menu[5] != "-" {
		t.Fatalf("menu item 5 = %q, want the separator before Deinit Submodule…; menu %q", menu[5], menu)
	}
	h.ui.CloseMenu()
}

// A checked-out submodule offers Init disabled — registering it again does
// nothing for it — while Update, Sync, Copy Path and Deinit are enabled.
// One without a working tree offers Init enabled and Deinit disabled
// exactly as Open is.
func TestSubmoduleMenuEnabledByCheckoutState(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-state")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	// In one menu opening: Init is the only disabled item of a checked-out
	// submodule.
	requireSubmoduleMenu(t, h, "lib")
	requireMenuItemDisabled(t, h, "Init Submodule")
	h.ui.CloseMenu()

	// Update runs without a dialog on a clean in-step submodule.
	menu := requireSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("Update Submodule is disabled on a checked-out submodule: %v; menu %q", err, menu)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the probe update failed: %v", err)
	}

	// Sync runs directly.
	menu = requireSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Sync Submodule URL"); err != nil {
		t.Fatalf("Sync Submodule URL is disabled on a checked-out submodule: %v; menu %q", err, menu)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the probe sync failed: %v", err)
	}

	// Copy Path copies.
	h.ui.SetClipboard("")
	menu = requireSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("Copy Path is disabled on a checked-out submodule: %v; menu %q", err, menu)
	}
	if got := h.ui.Clipboard(); !strings.HasSuffix(got, "/lib") {
		t.Fatalf("Copy Path probe copied %q, want the submodule path", got)
	}

	// Deinit opens its confirmation, which Cancel closes.
	menu = requireSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Deinit Submodule…"); err != nil {
		t.Fatalf("Deinit Submodule… is disabled on a checked-out submodule: %v; menu %q", err, menu)
	}
	h.drain()
	h.ui.Frame()
	requireDeinitDialog(t, h)
	mustClick(t, h, "Cancel")
	h.drain()

	// Deinitialized behind the application's back, the reloaded row reads
	// Not checked out: Init enables, Deinit and Open disable.
	super.Git("submodule", "deinit", "-q", "-f", "--", "lib")
	h.app.session.Reload()
	h.drain()
	h.drain()
	requireSubmoduleMenu(t, h, "lib")
	requireMenuItemDisabled(t, h, "Deinit Submodule…")
	requireMenuItemDisabled(t, h, "Open")
	h.ui.CloseMenu()

	menu = requireSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Init Submodule"); err != nil {
		t.Fatalf("Init Submodule is disabled on a submodule that is not checked out: %v; menu %q", err, menu)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the probe init failed: %v", err)
	}
}

// While a repository write runs, the menu's write items disable with Open
// and Copy Path: Init, Sync and Deinit share the busy gate of Update
// Submodule.
func TestSubmoduleMenuWriteItemsDisabledWhileBusy(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-items-busy")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the write worker is held")
	}

	requireSubmoduleMenu(t, h, "lib")
	for _, item := range []string{"Open", "Update Submodule", "Init Submodule", "Sync Submodule URL", "Copy Path", "Deinit Submodule…"} {
		requireMenuItemDisabled(t, h, item)
	}
	h.ui.CloseMenu()

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	h.drain()
}

// With a dialog open the modal layer of the window swallows every click
// and key outside it, so the row menu never opens at all — neither through
// the secondary button nor through the keyboard's menu key: stronger than
// the items' own dialog disabling, which stands for the case the menu
// outlives the dialog's opening.
func TestSubmoduleMenuNeverOpensWithDialogOpen(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-dialog")
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead one")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	// The update confirmation opens through its real pre-write read.
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()
	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open; texts=%q", h.ui.Texts())
	}
	h.ui.Frame()

	scrollSidebarRowIntoView(t, h, "sm-lib")
	if err := h.ui.RightClick("lib"); err != nil {
		t.Fatalf("right-click the row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if got := h.ui.Menu(); len(got) != 0 {
		t.Fatalf("the row menu opened over the dialog: %q", got)
	}
	h.ui.Key(ui.Shift, ui.KeyF10)
	h.ui.Frame()
	if got := h.ui.Menu(); len(got) != 0 {
		t.Fatalf("the row menu opened over the dialog through the menu key: %q", got)
	}
	if !confirmDialogOpen(h) {
		t.Fatal("the dialog closed although nothing dismissed it")
	}

	mustClick(t, h, "Cancel")
	h.drain()
}

// Init Submodule on a deinitialized submodule registers it: the clone's
// configuration gains the .gitmodules URL while the working tree stays
// empty, and the write records one Activity entry holding the init command.
func TestSubmoduleInitRegistersWithoutCheckout(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-init")
	super.Git("submodule", "deinit", "-q", "-f", "--", "lib")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Init Submodule"); err != nil {
		t.Fatalf("choose Init Submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	if got := strings.TrimSpace(super.Git("config", "--get", "submodule.lib.url")); got != sub.Path() {
		t.Fatalf("submodule.lib.url after init = %q, want %q", got, sub.Path())
	}
	entries, err := os.ReadDir(filepath.Join(super.Path(), "lib"))
	if err != nil {
		t.Fatalf("read the submodule directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("init checked out %d entries, want the working tree untouched", len(entries))
	}

	var initEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Init submodule lib") {
			initEntry = e
		}
	}
	if initEntry == nil {
		labels := []string{}
		for _, e := range activityEntries(h) {
			labels = append(labels, e.Label)
		}
		t.Fatalf("no Init submodule entry among the activity entries %q", labels)
	}
	commands := entryCommands(t, initEntry)
	ranInit := false
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "init" {
			ranInit = true
		}
	}
	if !ranInit {
		t.Fatalf("the activity entry holds no git submodule init command; commands %v", commands)
	}
}

// Sync Submodule URL copies the .gitmodules URL — changed behind the
// application's back and not committed — into the clone's configuration and
// the submodule's own remote.
func TestSubmoduleSyncCopiesNewURL(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-sync")

	// Move the source repository aside and point .gitmodules at the new
	// location without committing the change.
	moved := filepath.Join(filepath.Dir(sub.Path()), "sm-sync-moved-src")
	if err := os.Rename(sub.Path(), moved); err != nil {
		t.Fatalf("move the submodule source: %v", err)
	}
	super.Git("config", "--file", ".gitmodules", "submodule.lib.url", moved)

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Sync Submodule URL"); err != nil {
		t.Fatalf("choose Sync Submodule URL: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sync failed: %v", err)
	}
	if got := strings.TrimSpace(super.Git("config", "--get", "submodule.lib.url")); got != moved {
		t.Fatalf("submodule.lib.url after sync = %q, want %q", got, moved)
	}
	if got := submoduleGit(t, super, "lib", "config", "--get", "remote.origin.url"); got != moved {
		t.Fatalf("remote.origin.url after sync = %q, want %q", got, moved)
	}

	var syncEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Sync submodule URL lib") {
			syncEntry = e
		}
	}
	if syncEntry == nil {
		t.Fatalf("no Sync submodule URL entry among %d activity entries", len(activityEntries(h)))
	}
	commands := entryCommands(t, syncEntry)
	ranSync := false
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "sync" {
			ranSync = true
		}
	}
	if !ranSync {
		t.Fatalf("the activity entry holds no git submodule sync command; commands %v", commands)
	}
}

// A submodule removed from .gitmodules between the click and the write is
// never initialized or synced: the worker re-reads the submodule list and
// refuses, and neither git submodule init nor sync runs.
func TestSubmoduleInitSyncRefusesWhenPathRemoved(t *testing.T) {
	for _, tc := range []struct {
		name string
		item string
		verb string
	}{
		{"init", "Init Submodule", "init"},
		{"sync", "Sync Submodule URL", "sync"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			super, _ := newSubmoduleFixture(t, "sm-guard-"+tc.name)
			if tc.verb == "init" {
				// Init enables only on a submodule not checked out.
				super.Git("submodule", "deinit", "-q", "-f", "--", "lib")
			}

			h := newTestApp(t)
			openSyncRepo(t, h, super.StoreRepo())
			h.drain()

			h.queue.PauseWorkers()
			menu := openSubmoduleMenu(t, h, "lib")
			if err := h.ui.ChooseMenuItem(tc.item); err != nil {
				t.Fatalf("choose %s: %v; menu=%q", tc.item, err, menu)
			}
			writeWorker := h.queue.WaitWorker(t)
			super.Git("config", "--file", ".gitmodules", "--remove-section", "submodule.lib")
			h.queue.ResumeWorkers()
			h.queue.ReleaseWorker(writeWorker)
			h.drain()

			err := h.app.session.ActionErr()
			if err == nil {
				t.Fatalf("%s of a removed submodule succeeded, want the guard's refusal", tc.item)
			}
			if !strings.Contains(err.Error(), "no longer recorded in .gitmodules") {
				t.Fatalf("%s error = %q, want the .gitmodules guard refusal", tc.item, err)
			}
			for _, e := range activityEntries(h) {
				commands := entryCommands(t, e)
				for _, cmd := range commands {
					if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && (cmd.Args[1] == "init" || cmd.Args[1] == "sync") {
						t.Fatalf("git submodule %s ran although the guard must refuse; entry %q commands %v", cmd.Args[1], e.Label, commands)
					}
				}
			}
		})
	}
}

// deinitDialogText is the body sentence only the deinit confirmation
// carries: its presence proves the dialog opened.
const deinitDialogText = "Update Submodule checks it out again."

// requireDeinitDialog asserts the deinit confirmation is in the window.
func requireDeinitDialog(t *testing.T, h *testHarness) {
	t.Helper()
	if !h.ui.HasText(deinitDialogText) {
		t.Fatalf("the deinit confirmation dialog did not open; texts=%q", h.ui.Texts())
	}
}

// The dialog of a clean submodule explains the deinit and offers no
// checkbox — there is nothing to lose — and confirming empties the working
// tree, unregisters the submodule in this clone, keeps .git/modules and
// leaves .gitmodules and the index byte for byte; the row then reads Not
// checked out with Open and Deinit disabled and Init enabled.
func TestSubmoduleDeinitCleanThroughDialog(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-clean")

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
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files"); ok {
		t.Fatalf("the clean submodule's dialog shows the discard checkbox; texts=%q", h.ui.Texts())
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Deinit Submodule")
	if !ok {
		t.Fatalf("the dialog's Deinit button missing; texts=%q", h.ui.Texts())
	}
	if btn.Disabled {
		t.Fatal("the Deinit button is disabled for a clean submodule")
	}

	gitmodulesBefore, err := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if err != nil {
		t.Fatal(err)
	}
	indexBefore := strings.TrimSpace(super.Git("ls-files", "-s"))

	mustClick(t, h, "Deinit")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("deinit of the clean submodule failed: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(super.Path(), "lib"))
	if err != nil {
		t.Fatalf("read the submodule directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("the deinitialized working tree holds %d entries, want 0", len(entries))
	}
	out, err := tryGitCommand(super.Path(), "config", "--get", "submodule.lib.url")
	if err == nil || strings.TrimSpace(out) != "" {
		t.Fatalf("submodule.lib.url after deinit = %q err=%v, want unregistered", out, err)
	}
	if _, err := os.Stat(filepath.Join(super.Path(), ".git", "modules", "lib", "HEAD")); err != nil {
		t.Fatalf(".git/modules/lib lost after deinit: %v", err)
	}
	gitmodulesAfter, err := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if err != nil {
		t.Fatal(err)
	}
	if string(gitmodulesAfter) != string(gitmodulesBefore) {
		t.Fatalf(".gitmodules changed by deinit:\n%q\nwant byte for byte:\n%q", gitmodulesAfter, gitmodulesBefore)
	}
	if got := strings.TrimSpace(super.Git("ls-files", "-s")); got != indexBefore {
		t.Fatalf("the index changed by deinit:\n%q\nwant:\n%q", got, indexBefore)
	}

	// The reloaded row reads Not checked out, with Open and Deinit disabled
	// and Init enabled again.
	h.drain()
	scrollSidebarRowIntoView(t, h, "sm-lib")
	if !h.ui.HasText("Not checked out") {
		t.Fatalf("the row does not read Not checked out after deinit; texts=%q", h.ui.Texts())
	}
	requireSubmoduleMenu(t, h, "lib")
	requireMenuItemDisabled(t, h, "Deinit Submodule…")
	requireMenuItemDisabled(t, h, "Open")
	h.ui.CloseMenu()
}

// The dialog of a submodule holding uncommitted files counts them, shows
// the discard checkbox unchecked and keeps Deinit disabled until the user
// ticks it; the checked box then deinitializes, discarding the files.
func TestSubmoduleDeinitDirtyDialogNeedsDiscard(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-dirty")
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
	if !h.ui.HasText("The uncommitted changes and untracked files in lib (1 file) will be lost.") {
		t.Fatalf("the dialog does not count the uncommitted file; texts=%q", h.ui.Texts())
	}
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files")
	if !ok {
		t.Fatalf("the discard checkbox missing; texts=%q", h.ui.Texts())
	}
	if box.Checked {
		t.Fatal("the discard checkbox opens checked")
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Deinit Submodule")
	if !ok {
		t.Fatalf("the dialog's Deinit button missing; texts=%q", h.ui.Texts())
	}
	if !btn.Disabled {
		t.Fatal("the Deinit button is enabled although the discard box is unchecked")
	}

	if err := h.ui.Click("Also discard uncommitted changes and untracked files"); err != nil {
		t.Fatalf("tick the discard checkbox: %v", err)
	}
	h.ui.Frame()
	btn, _ = h.ui.AccessByRole(ui.RoleButton, "Confirm Deinit Submodule")
	if btn.Disabled {
		t.Fatal("the Deinit button stays disabled after the discard box is ticked")
	}
	mustClick(t, h, "Deinit")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("deinit with discard confirmed failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(super.Path(), "lib", "dirty.txt")); !os.IsNotExist(err) {
		t.Fatalf("dirty.txt survived the confirmed discard: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(super.Path(), "lib"))
	if err != nil {
		t.Fatalf("read the submodule directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("the deinitialized working tree holds %d entries, want 0", len(entries))
	}
}

// Canceling the deinit confirmation runs nothing: no write enters the
// Activity log and the submodule stands exactly as it was.
func TestSubmoduleDeinitCancelRunsNothing(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-cancel")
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

	mustClick(t, h, "Cancel")
	h.drain()

	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Deinit submodule") {
			t.Fatalf("Cancel still ran the write %q", e.Label)
		}
		commands := entryCommands(t, e)
		for _, cmd := range commands {
			if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "deinit" {
				t.Fatalf("git submodule deinit ran although the dialog was canceled; entry %q commands %v", e.Label, commands)
			}
		}
	}
	assertFileBytes(t, super, "lib/dirty.txt", "dirty bytes\n")
	if h.ui.HasText(deinitDialogText) {
		t.Fatal("the dialog stayed open after Cancel")
	}
}

// A submodule that gains a file after its confirmation dialog opened is
// never deinitialized by the stale answer: the write worker re-reads the
// state, refuses before running, and git submodule deinit never runs.
func TestSubmoduleDeinitStateChangedRefuses(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-stale")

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

	h.queue.PauseWorkers()
	mustClick(t, h, "Deinit")
	writeWorker := h.queue.WaitWorker(t)
	super.WriteFile("lib/late.txt", "appeared after the dialog\n")
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("deinit of a changed submodule succeeded, want the re-check's refusal")
	}
	for _, e := range activityEntries(h) {
		commands := entryCommands(t, e)
		for _, cmd := range commands {
			if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "deinit" {
				t.Fatalf("git submodule deinit ran although the state changed; entry %q commands %v", e.Label, commands)
			}
		}
	}
	assertFileBytes(t, super, "lib/late.txt", "appeared after the dialog\n")
	if _, err := os.Stat(filepath.Join(super.Path(), "lib", "subfile.txt")); err != nil {
		t.Fatalf("the submodule's files are gone although deinit was refused: %v", err)
	}
}

// A submodule removed from .gitmodules between the dialog and the write is
// never deinitialized: the worker's first re-read refuses. The submodule's
// index entry survives the removal, so this refusal is the path guard's
// alone, not the state re-read's.
func TestSubmoduleDeinitRefusesWhenPathRemoved(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-removed")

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

	h.queue.PauseWorkers()
	mustClick(t, h, "Deinit")
	writeWorker := h.queue.WaitWorker(t)
	super.Git("config", "--file", ".gitmodules", "--remove-section", "submodule.lib")
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("deinit of a removed submodule succeeded, want the guard's refusal")
	}
	for _, e := range activityEntries(h) {
		commands := entryCommands(t, e)
		for _, cmd := range commands {
			if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "deinit" {
				t.Fatalf("git submodule deinit ran although the path was removed; entry %q commands %v", e.Label, commands)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(super.Path(), "lib", "subfile.txt")); err != nil {
		t.Fatalf("the submodule's files are gone although deinit was refused: %v", err)
	}
}

// A submodule added but not yet committed has the addition staged, which
// the state read cannot see — the submodule's own working tree is clean —
// so the dialog opens without a checkbox and the write reaches git without
// force. Git's own refusal is the answer then, byte for byte, and nothing
// is deleted: the cloned files stay exactly as they were.
func TestSubmoduleDeinitNewlyAddedPassesGitRefusalThrough(t *testing.T) {
	allowFileProtocol(t)
	sub := newGitRepo(t, "sm-deinit-newsrc")
	sub.CommitFile("subfile.txt", "sub one\n", "sub one")
	super := newGitRepo(t, "sm-deinit-new")
	super.CommitFile("main.txt", "main\n", "main commit")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "lib")
	// The addition is never committed: the gitlink only sits in the index.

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
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files"); ok {
		t.Fatalf("the just-added submodule's dialog shows the discard checkbox; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Deinit")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("deinit of a just-added submodule succeeded although git refuses it without force")
	}
	if !strings.Contains(err.Error(), "local modifications") {
		t.Fatalf("the answer %q is not git's own refusal", err)
	}
	assertFileBytes(t, super, "lib/subfile.txt", "sub one\n")
	entries, derr := os.ReadDir(filepath.Join(super.Path(), "lib"))
	if derr != nil {
		t.Fatalf("read the submodule directory: %v", derr)
	}
	if len(entries) == 0 {
		t.Fatal("the working tree emptied although git refused the deinit")
	}
}

// The dialog of a submodule ahead of the recorded commit says the commits
// stay in the repository's git directory, on no branch reachable only
// through the reflog.
func TestSubmoduleDeinitAheadDialogNotesReflog(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-ahead")
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead one")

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
	if !h.ui.HasText("1 commit ahead of the recorded commit stay") {
		t.Fatalf("the dialog does not count the ahead commit; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("commits on no branch can then only be found in its reflog.") {
		t.Fatalf("the dialog does not warn about the reflog; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Cancel")
	h.drain()
}

// Switching to another repository while the pre-dialog state read of
// Deinit Submodule… is still running discards the stale read: the deinit
// confirmation never opens on the newly opened repository.
func TestSubmoduleDeinitCheckDiscardedOnRepoSwitch(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-switch")
	other := newGitRepo(t, "sm-deinit-other")
	other.CommitFile("other.txt", "other\n", "other commit")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Deinit Submodule…"); err != nil {
		t.Fatalf("choose Deinit Submodule…: %v; menu=%q", err, menu)
	}
	checkWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	h.openRepo(other.StoreRepo())
	h.queue.ReleaseWorker(checkWorker)
	h.drain()
	h.drain()

	if h.ui.HasText(deinitDialogText) {
		t.Fatalf("deinit confirmation opened after switching repository; texts=%q", h.ui.Texts())
	}
	if h.app.dialogOpen {
		t.Fatalf("a stale dialog stayed open after repository switch; texts=%q", h.ui.Texts())
	}
}

// Opening another dialog while the pre-dialog state read of Deinit
// Submodule… is still running keeps the deinit confirmation from opening on
// top of it: only the already-open dialog stays on screen.
func TestSubmoduleDeinitCheckSkippedWhenAnotherDialogOpens(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-other-dialog")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Deinit Submodule…"); err != nil {
		t.Fatalf("choose Deinit Submodule…: %v; menu=%q", err, menu)
	}
	checkWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	openAddSubmoduleFromMenu(t, h, rig)
	if !h.app.dialogOpen || framedDialogs != 1 {
		t.Fatalf("before stale deinit check finishes: dialogOpen=%v framedDialogs=%d, want true and 1", h.app.dialogOpen, framedDialogs)
	}

	h.queue.ReleaseWorker(checkWorker)
	h.drain()

	if h.ui.HasText(deinitDialogText) {
		t.Fatalf("deinit confirmation opened over an already-open dialog; texts=%q", h.ui.Texts())
	}
	if !addSubmoduleDialogOpen(h) {
		t.Fatalf("the already-open Add Submodule dialog disappeared; texts=%q", h.ui.Texts())
	}
	if framedDialogs != 1 {
		t.Fatalf("framedDialogs = %d, want 1", framedDialogs)
	}
	mustClick(t, h, "Cancel")
	h.drain()
}

// Before the background submodule state read lands, a checked-out submodule
// row carries no state yet, so Init Submodule is enabled while Deinit and
// Open stay disabled. Choosing Init Submodule on an already-registered,
// checked-out submodule succeeds harmlessly without modifying its working
// tree or uncommitted files.
func TestSubmoduleInitWhileStateUnreadIsHarmlessOnCheckedOut(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-init-unread")
	super.WriteFile("lib/subfile.txt", "local modification\n")
	super.WriteFile("lib/untracked.txt", "keep untracked\n")
	other := newGitRepo(t, "sm-init-unread-other")
	other.CommitFile("other.txt", "other\n", "other commit")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	// Collapse the Submodules section, switch away and back so the section
	// stays collapsed on reopen with no cached state for this generation.
	mustClick(t, h, "Submodules")
	h.ui.Frame()
	h.openRepo(other.StoreRepo())
	h.drain()
	h.openRepo(super.StoreRepo())
	h.drain()

	// Expanding the section starts the background state read; hold it so the
	// row renders before any state lands.
	h.queue.PauseWorkers()
	mustClick(t, h, "Submodules")
	h.ui.Frame()
	stateWorker := h.queue.WaitWorker(t)
	h.ui.Frame()

	requireSubmoduleMenu(t, h, "lib")
	requireMenuItemDisabled(t, h, "Open")
	requireMenuItemDisabled(t, h, "Deinit Submodule…")
	h.queue.ResumeWorkers()
	if err := h.ui.ChooseMenuItem("Init Submodule"); err != nil {
		t.Fatalf("Init Submodule disabled while state unread: %v", err)
	}
	h.queue.ReleaseWorker(stateWorker)
	h.drain()
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Init Submodule on already-registered checked-out submodule failed: %v", err)
	}
	if got := strings.TrimSpace(super.Git("config", "--get", "submodule.lib.url")); got != sub.Path() {
		t.Fatalf("submodule.lib.url = %q, want %q", got, sub.Path())
	}
	assertFileBytes(t, super, "lib/subfile.txt", "local modification\n")
	assertFileBytes(t, super, "lib/untracked.txt", "keep untracked\n")
}

// Pressing Enter never confirms the destructive Deinit confirmation dialog
// even after the discard checkbox is ticked and focused (arming the Deinit
// button), and the Deinit button disables while a repository write is in
// flight.
func TestSubmoduleDeinitDialogEnterDoesNotConfirmAndBusyDisables(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-deinit-enter-busy")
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

	// Tick and focus the checkbox so the primary button is enabled and focus
	// is not on Cancel: Enter now reaches any dialog-level shortcut, which a
	// destructive dialog must not register.
	if err := h.ui.Click("Also discard uncommitted changes and untracked files"); err != nil {
		t.Fatalf("tick the discard checkbox: %v", err)
	}
	h.ui.Frame()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Deinit Submodule")
	if !ok || btn.Disabled {
		t.Fatalf("Confirm Deinit Submodule after ticking discard = %+v (ok=%v), want enabled", btn, ok)
	}

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	requireDeinitDialog(t, h)
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Deinit submodule") {
			t.Fatalf("Enter confirmed the destructive deinit dialog: %q", e.Label)
		}
	}
	assertFileBytes(t, super, "lib/dirty.txt", "dirty bytes\n")

	// While a write runs, the primary button disables even with discard ticked.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	btn, ok = h.ui.AccessByRole(ui.RoleButton, "Confirm Deinit Submodule")
	if !ok {
		t.Fatalf("Confirm Deinit Submodule button missing while busy; texts=%q", h.ui.Texts())
	}
	if !btn.Disabled {
		t.Fatal("Confirm Deinit Submodule stayed enabled while session is busy")
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	h.drain()

	mustClick(t, h, "Cancel")
	h.drain()
	assertFileBytes(t, super, "lib/dirty.txt", "dirty bytes\n")
}
