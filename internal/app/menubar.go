package app

import (
	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// Menu item IDs of the application menu bar. The dynamic enabled state is
// keyed by these IDs, and tests find items through them with Menu.ItemByID.
const (
	menuIDSettings           = "menu.settings"
	menuIDNewRepository      = "menu.file.new-repository"
	menuIDClone              = "menu.file.clone"
	menuIDAddLocalRepository = "menu.file.add-local-repository"
	menuIDAddSSHRepository   = "menu.file.add-ssh-repository"
	menuIDScanRepositories   = "menu.file.scan-repositories"
	menuIDQuickLaunch        = "menu.file.quick-launch"
	menuIDLocalChanges       = "menu.view.local-changes"
	menuIDHistory            = "menu.view.history"
	menuIDRefresh            = "menu.view.refresh"
	menuIDActivity           = "menu.view.activity"
	menuIDFetch              = "menu.repository.fetch"
	menuIDQuickFetch         = "menu.repository.quick-fetch"
	menuIDPull               = "menu.repository.pull"
	menuIDQuickPull          = "menu.repository.quick-pull"
	menuIDPush               = "menu.repository.push"
	menuIDQuickPush          = "menu.repository.quick-push"
	menuIDSaveStash          = "menu.repository.save-stash"
	menuIDQuickStash         = "menu.repository.quick-stash"
	menuIDNewBranch          = "menu.repository.new-branch"
	menuIDNewTag             = "menu.repository.new-tag"
	menuIDNewWorktree        = "menu.repository.new-worktree"
	menuIDApplyPatch         = "menu.repository.apply-patch"
	menuIDUpdateSubmodules   = "menu.repository.update-submodules"
	menuIDAddSubmodule       = "menu.repository.add-submodule"
	menuIDShowInFinder       = "menu.repository.show-in-finder"
	menuIDOpenInTerminal     = "menu.repository.open-in-terminal"
	menuIDOpenInEditor       = "menu.repository.open-in-editor"
	menuIDRepoSettings       = "menu.repository.settings"
)

// appMenuBar builds the whole application menu bar: the application menu with
// Settings…, File, Edit, View, Repository and Window. The application menus
// Run installs close over the mainApp variable, so getApp resolves the app at
// click time and a click arriving before Run's WhenReady assigned it is a
// no-op; tests pass their own app's getter instead.
//
// The items carrying an ID come from the appCommands table: their titles,
// accelerators and actions live there once, so the Quick Launch palette
// lists the same commands. Separators, role items and the order of the
// items are the menu bar's own and never moved here.
//
// A Click runs on the main thread, where the application state lives, so it
// mutates that state directly rather than posting. Menu clicks are native
// menu events, not input of the window's content, so nothing builds a frame
// for them: the redraw after the action is what makes an opened dialog or a
// switched page show.
//
// While the main window shows a dialog the items of the File, View and
// Repository menus do nothing: their click could arrive through an
// accelerator the native menu answers even for a disabled item, or before
// the frame that disables them, and a dialog opened or an operation started
// on top of the open one is exactly what the gate exists to refuse. The
// click gate reads the same source as the enabled state — a dialog counted
// in the last frame of the main window, applied to exactly the items
// menuBarEnabledStates manages — so the two never disagree. Settings… and
// Activity are exempt: their windows are not part of the main window, and
// the Edit menu stays live for copying out of a dialog's text fields.
//
// The enabled state of the managed items is not decided here: the items
// start enabled, and the per-frame syncMenuBarEnabled applies the real
// state once the menu is attached.
func appMenuBar(getApp func() *app) *mygo.Menu {
	click := func(fn func(a *app)) func(*mygo.MenuItem, *mygo.Window) {
		return func(it *mygo.MenuItem, _ *mygo.Window) {
			a := getApp()
			if a == nil {
				return
			}
			if _, managed := a.menuBarEnabledStates()[it.ID]; managed && a.dialogOpen {
				return
			}
			fn(a)
			a.redraw()
		}
	}
	// cmd builds the menu item of one table entry. The entry is the single
	// source of the item's ID, title, accelerator and action; a missing
	// entry is a programming error the menu shape test would pin down.
	cmd := func(id string) *mygo.MenuItem {
		entry := appCommandOf(id)
		if entry == nil {
			panic("app: menu item without a command table entry: " + id)
		}
		return &mygo.MenuItem{ID: entry.ID, Label: entry.Title, Accelerator: entry.Accelerator, Click: click(entry.Run)}
	}
	appName := mygo.App.Name()
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: appName, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			mygo.Separator(),
			cmd(menuIDSettings),
			mygo.Separator(),
			{Role: mygo.RoleServices},
			mygo.Separator(),
			{Role: mygo.RoleHide},
			{Role: mygo.RoleHideOthers},
			{Role: mygo.RoleUnhide},
			mygo.Separator(),
			{Role: mygo.RoleQuit},
		}},
		{Label: "File", Submenu: []*mygo.MenuItem{
			cmd(menuIDNewRepository),
			cmd(menuIDClone),
			cmd(menuIDAddLocalRepository),
			cmd(menuIDAddSSHRepository),
			cmd(menuIDScanRepositories),
			cmd(menuIDQuickLaunch),
			mygo.Separator(),
			{Role: mygo.RoleClose},
		}},
		{Role: mygo.RoleEditMenu},
		{Label: "View", Submenu: []*mygo.MenuItem{
			cmd(menuIDLocalChanges),
			cmd(menuIDHistory),
			mygo.Separator(),
			cmd(menuIDRefresh),
			cmd(menuIDActivity),
			mygo.Separator(),
			{Role: mygo.RoleToggleFullScreen},
		}},
		{Label: "Repository", Submenu: []*mygo.MenuItem{
			cmd(menuIDFetch),
			cmd(menuIDQuickFetch),
			cmd(menuIDPull),
			cmd(menuIDQuickPull),
			cmd(menuIDPush),
			cmd(menuIDQuickPush),
			mygo.Separator(),
			cmd(menuIDSaveStash),
			cmd(menuIDQuickStash),
			mygo.Separator(),
			cmd(menuIDNewBranch),
			cmd(menuIDNewTag),
			cmd(menuIDNewWorktree),
			mygo.Separator(),
			cmd(menuIDApplyPatch),
			cmd(menuIDUpdateSubmodules),
			cmd(menuIDAddSubmodule),
			mygo.Separator(),
			cmd(menuIDShowInFinder),
			cmd(menuIDOpenInTerminal),
			cmd(menuIDOpenInEditor),
			mygo.Separator(),
			cmd(menuIDRepoSettings),
		}},
		{Role: mygo.RoleWindowMenu},
	})
}

// menuShowPage switches the main page from the View menu. The items are
// disabled without an open repository, and the click mirrors that condition,
// so a click arriving before the per-frame update cannot navigate an empty
// window either.
func (a *app) menuShowPage(page pageKind) {
	if !a.session.HasRepo() {
		return
	}
	a.open(route{page: page})
}

// menuCreateEnabled is the enabled condition of the New Branch…, New Tag…
// and New Worktree… menu items, the menu spelling of the branch row context
// menu's condition: no write in flight and a commit to start from. The menu
// always starts at the current branch or HEAD, so the row's per-row hash is
// the snapshot HEAD.
func (a *app) menuCreateEnabled() bool {
	return !a.session.Busy() && a.session.Snapshot().Status.Head != ""
}

// menuOpenBranchCreate opens the New Branch dialog from the Repository menu:
// starting at the current branch's commit, or at the commit HEAD points at
// when HEAD is detached. The source reference the dialog re-reads in its
// write guard is the branch's full reference for a branch, "HEAD" for a
// detached head; both resolve through the same rev-parse the guard runs. A
// click without a determinable start commit — no repository, an unborn
// branch, a write in flight — does nothing, mirroring the disabled item.
func (a *app) menuOpenBranchCreate() {
	if !a.menuCreateEnabled() {
		return
	}
	snap := a.session.Snapshot()
	hash := snap.Status.Head
	sourceRef, label := "HEAD", "HEAD"
	if cur := currentBranchOf(snap.Refs); cur != nil && cur.Hash != "" {
		sourceRef, label, hash = cur.FullName, cur.Name, cur.Hash
	}
	a.openBranchCreateDialog(sourceRef, label, hash)
}

// menuOpenInEditorEnabled is the enabled condition of the Open in Editor
// menu item, the menu spelling of the repository row's context menu: a
// repository on this Mac. A repository on a server has no local folder the
// editor could open, and without a repository there is nothing to open.
func (a *app) menuOpenInEditorEnabled() bool {
	return a.session.HasRepo() && a.session.Meta().Kind != store.SSH
}

// menuUpdateSubmodulesEnabled is the enabled condition of the Update
// Submodules menu item: the repository records submodules and no operation
// is in flight. The click mirrors the condition, so a click arriving before
// the per-frame update — or through an acceleratorless click of a disabled
// item — cannot start the update either; the worker re-reads the submodule
// list before running either way.
func (a *app) menuUpdateSubmodulesEnabled() bool {
	return a.session.HasRepo() && !a.session.Busy() && len(a.session.Snapshot().Submodules) > 0
}

// commandEnabledStates computes the enabled state of every command the
// menu bar manages, before the dialog gate: the states the menu items
// would hold with no dialog open. The state follows the repository first:
// the six sync items share the toolbar's condition, New Branch…, New Tag…
// and New Worktree… share the create condition of the reference context
// menus, Quick Stash shares its own working-tree condition, Open in Editor
// needs a repository on this Mac, and the page, Finder, Terminal, Save
// Stash…, Apply Patch… and Repository Settings… items need only an open
// repository. Refresh joins them: with no repository open a reload answers
// nothing, so the item is disabled rather than clickable for no effect.
// The File menu's entries alone have no repository side at all.
//
// menuBarEnabledStates gates this table with the dialog count for the
// menu bar. The Quick Launch palette reads the ungated table instead: the
// open palette itself counts as a dialog of the window, so the gated table
// is false everywhere in exactly the frames the palette needs it.
//
// Settings… and Activity are no entries of the table on purpose: their
// windows are not part of the main window the gate watches, and opening
// either never conflicts with a dialog.
func (a *app) commandEnabledStates() map[string]bool {
	syncOK := a.syncActionsEnabled()
	createOK := a.menuCreateEnabled()
	hasRepo := a.session.HasRepo()
	return map[string]bool{
		menuIDNewRepository:      true,
		menuIDClone:              true,
		menuIDAddLocalRepository: true,
		menuIDAddSSHRepository:   true,
		menuIDScanRepositories:   true,
		menuIDQuickLaunch:        true,
		menuIDLocalChanges:       hasRepo,
		menuIDHistory:            hasRepo,
		menuIDRefresh:            hasRepo,
		menuIDFetch:              syncOK,
		menuIDQuickFetch:         syncOK,
		menuIDPull:               syncOK,
		menuIDQuickPull:          syncOK,
		menuIDPush:               syncOK,
		menuIDQuickPush:          syncOK,
		menuIDSaveStash:          hasRepo,
		menuIDQuickStash:         a.quickStashEnabled(),
		menuIDNewBranch:          createOK,
		menuIDNewTag:             createOK,
		menuIDNewWorktree:        createOK,
		menuIDApplyPatch:         hasRepo,
		menuIDUpdateSubmodules:   a.menuUpdateSubmodulesEnabled(),
		menuIDAddSubmodule:       a.menuAddSubmoduleEnabled(),
		menuIDShowInFinder:       hasRepo,
		menuIDOpenInTerminal:     hasRepo,
		menuIDOpenInEditor:       a.menuOpenInEditorEnabled(),
		menuIDRepoSettings:       hasRepo,
	}
}

// menuBarEnabledStates computes the enabled state of every menu item the
// menu bar manages: commandEnabledStates with the dialog gate of the main
// window over it, so a frame that drew a dialog disables every managed
// item and nothing a menu click would do — opening a second dialog over
// the first, starting a git operation, moving the page under the dialog —
// runs while one is open.
func (a *app) menuBarEnabledStates() map[string]bool {
	states := a.commandEnabledStates()
	if a.dialogOpen {
		for id := range states {
			states[id] = false
		}
	}
	return states
}

// syncMenuBarEnabled applies the enabled state of the managed menu items
// once per frame. MenuItem.SetEnabled posts a native menu update for every
// call, so only a change is applied: the last state applied to an item is
// remembered in a.menubarEnabled, and an item absent from it — the first
// frame after the menu was attached — is applied once, since the template
// starts every item enabled.
func (a *app) syncMenuBarEnabled() {
	if a.menubar == nil {
		return
	}
	if a.menubarEnabled == nil {
		a.menubarEnabled = map[string]bool{}
	}
	apply := a.menuSetEnabledFn
	if apply == nil {
		apply = func(it *mygo.MenuItem, enabled bool) { it.SetEnabled(enabled) }
	}
	for id, want := range a.menuBarEnabledStates() {
		if got, ok := a.menubarEnabled[id]; ok && got == want {
			continue
		}
		a.menubarEnabled[id] = want
		if it := a.menubar.ItemByID(id); it != nil {
			apply(it, want)
		}
	}
}
