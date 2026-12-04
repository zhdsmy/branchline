package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// appCommand is one menu command of the application: an item of the menu
// bar that carries an ID. The menu bar builds its items from this table,
// and the Quick Launch palette lists the same commands — minus Quick
// Launch… itself — so the title, accelerator and behavior of a command
// have exactly one source. Run is the item's whole action, shared by the
// menu click and the palette choice; the dialog gate of the menu click is
// not part of it — the menu wrapper applies it — while the item's own
// condition checks, such as the sync actions', are, exactly as they were
// inside the menu closures.
type appCommand struct {
	ID    string
	Title string
	// Accelerator is the menu item's accelerator string as mygo takes it,
	// "Shift+CmdOrCtrl+F" or empty for none; the palette draws the same
	// shortcut.
	Accelerator string
	// Menu is the menu the command sits in: "App", "File", "View" or
	// "Repository". The palette details its rows from it.
	Menu string
	Run  func(a *app)
}

// appCommands is every menu command, in menu order: the application menu's
// Settings… first, then the File, View and Repository menus' items. The
// menu bar reads the entries by ID, so its own separators and role items
// stay where they are.
var appCommands = []appCommand{
	{ID: menuIDSettings, Title: "Settings…", Accelerator: "CmdOrCtrl+,", Menu: "App", Run: func(a *app) {
		a.openSettings()
	}},
	{ID: menuIDNewRepository, Title: "New Repository…", Menu: "File", Run: func(a *app) {
		a.showNewRepoDialog()
	}},
	{ID: menuIDClone, Title: "Clone…", Accelerator: "Shift+CmdOrCtrl+N", Menu: "File", Run: func(a *app) {
		a.showCloneDialog()
	}},
	{ID: menuIDAddLocalRepository, Title: "Add Local Repository…", Accelerator: "CmdOrCtrl+O", Menu: "File", Run: func(a *app) {
		a.addLocalRepo(a.reposUI())
	}},
	{ID: menuIDAddSSHRepository, Title: "Add SSH Repository…", Menu: "File", Run: func(a *app) {
		a.reposUI().showSSHForm()
	}},
	{ID: menuIDScanRepositories, Title: "Scan for Repositories…", Menu: "File", Run: func(a *app) {
		a.scanReposShowDialog()
	}},
	{ID: menuIDQuickLaunch, Title: "Quick Launch…", Accelerator: "CmdOrCtrl+P", Menu: "File", Run: func(a *app) {
		a.openQuickLaunch()
	}},
	{ID: menuIDLocalChanges, Title: "Local Changes", Accelerator: "CmdOrCtrl+1", Menu: "View", Run: func(a *app) {
		a.menuShowPage(pageChanges)
	}},
	{ID: menuIDHistory, Title: "History", Accelerator: "CmdOrCtrl+2", Menu: "View", Run: func(a *app) {
		a.menuShowPage(pageHistory)
	}},
	{ID: menuIDRefresh, Title: "Refresh", Accelerator: "CmdOrCtrl+R", Menu: "View", Run: func(a *app) {
		a.session.Reload()
	}},
	{ID: menuIDActivity, Title: "Activity", Accelerator: "Alt+CmdOrCtrl+A", Menu: "View", Run: func(a *app) {
		a.openActivity()
	}},
	{ID: menuIDFetch, Title: "Fetch…", Accelerator: "Shift+CmdOrCtrl+F", Menu: "Repository", Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.openFetchDialog()
		}
	}},
	{ID: menuIDQuickFetch, Title: "Quick Fetch", Accelerator: "Alt+Shift+CmdOrCtrl+F", Menu: "Repository", Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.syncFetch()
		}
	}},
	{ID: menuIDPull, Title: "Pull…", Accelerator: "Shift+CmdOrCtrl+L", Menu: "Repository", Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.openPullDialog()
		}
	}},
	{ID: menuIDQuickPull, Title: "Quick Pull", Accelerator: "Alt+Shift+CmdOrCtrl+L", Menu: "Repository", Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.syncPull()
		}
	}},
	{ID: menuIDPush, Title: "Push…", Accelerator: "Shift+CmdOrCtrl+P", Menu: "Repository", Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.openPushDialog()
		}
	}},
	{ID: menuIDQuickPush, Title: "Quick Push", Accelerator: "Alt+Shift+CmdOrCtrl+P", Menu: "Repository", Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.syncPush()
		}
	}},
	{ID: menuIDSaveStash, Title: "Save Stash…", Accelerator: "Shift+CmdOrCtrl+H", Menu: "Repository", Run: func(a *app) {
		if a.session.HasRepo() {
			a.openSaveStashDialog()
		}
	}},
	{ID: menuIDQuickStash, Title: "Quick Stash", Accelerator: "Alt+Shift+CmdOrCtrl+H", Menu: "Repository", Run: func(a *app) {
		a.quickStash()
	}},
	{ID: menuIDNewBranch, Title: "New Branch…", Accelerator: "Shift+CmdOrCtrl+B", Menu: "Repository", Run: func(a *app) {
		a.menuOpenBranchCreate()
	}},
	{ID: menuIDNewTag, Title: "New Tag…", Accelerator: "Shift+CmdOrCtrl+G", Menu: "Repository", Run: func(a *app) {
		if a.menuCreateEnabled() {
			a.openNewTagDialog("")
		}
	}},
	{ID: menuIDNewWorktree, Title: "New Worktree…", Menu: "Repository", Run: func(a *app) {
		a.menuOpenWorktreeNew()
	}},
	{ID: menuIDApplyPatch, Title: "Apply Patch…", Menu: "Repository", Run: func(a *app) {
		if a.session.HasRepo() {
			a.startPatchPicking()
		}
	}},
	{ID: menuIDUpdateSubmodules, Title: "Update Submodules", Menu: "Repository", Run: func(a *app) {
		if a.menuUpdateSubmodulesEnabled() {
			a.startSubmoduleUpdate(nil, true)
		}
	}},
	{ID: menuIDAddSubmodule, Title: "Add Submodule…", Menu: "Repository", Run: func(a *app) {
		if a.menuAddSubmoduleEnabled() {
			a.openSubmoduleAddDialog()
		}
	}},
	{ID: menuIDShowInFinder, Title: "Show in Finder", Accelerator: "Ctrl+CmdOrCtrl+O", Menu: "Repository", Run: func(a *app) {
		a.showActiveInFinder()
	}},
	{ID: menuIDOpenInTerminal, Title: "Open in Terminal", Accelerator: "Ctrl+CmdOrCtrl+T", Menu: "Repository", Run: func(a *app) {
		a.openActiveInTerminal()
	}},
	{ID: menuIDOpenInEditor, Title: "Open in Editor", Menu: "Repository", Run: func(a *app) {
		if a.menuOpenInEditorEnabled() {
			a.openInEditor(a.session.Meta())
		}
	}},
	{ID: menuIDRepoSettings, Title: "Repository Settings…", Menu: "Repository", Run: func(a *app) {
		if a.session.HasRepo() {
			a.openRepoSettingsDialog()
		}
	}},
}

// appCommandOf is the table entry of the command with this ID, nil for an
// ID no command carries.
func appCommandOf(id string) *appCommand {
	for i := range appCommands {
		if appCommands[i].ID == id {
			return &appCommands[i]
		}
	}
	return nil
}

// parseMenuAccelerator converts the accelerator string of a command table
// entry — the spelling mygo's menus take, "Shift+CmdOrCtrl+F" — into the
// shortcut the Quick Launch palette draws. CmdOrCtrl is the platform's
// shortcut modifier, exactly as the menu reads it; the key is one letter,
// one digit or a comma, the only keys the menu bar accelerates. An empty
// accelerator converts to the zero shortcut, which draws nothing. Anything
// the table cannot spell — an unknown modifier, an unrecognized key —
// reports failure rather than guessing a key the menu would not bind.
func parseMenuAccelerator(accel string) (command.Shortcut, bool) {
	if accel == "" {
		return command.Shortcut{}, true
	}
	parts := strings.Split(accel, "+")
	key, mods := parts[len(parts)-1], parts[:len(parts)-1]
	var out command.Shortcut
	for _, m := range mods {
		switch m {
		case "CmdOrCtrl":
			out.Mods |= ui.Cmd
		case "Shift":
			out.Mods |= ui.Shift
		case "Ctrl":
			out.Mods |= ui.Ctrl
		case "Alt":
			out.Mods |= ui.Alt
		default:
			return command.Shortcut{}, false
		}
	}
	switch {
	case len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z':
		out.Key = ui.KeyA + ui.Key(key[0]-'A')
	case len(key) == 1 && key[0] >= 'a' && key[0] <= 'z':
		out.Key = ui.KeyA + ui.Key(key[0]-'a')
	case len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		out.Key = ui.Key0 + ui.Key(key[0]-'0')
	case key == ",":
		out.Key = ui.KeyComma
	default:
		return command.Shortcut{}, false
	}
	return out, true
}
