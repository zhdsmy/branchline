package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// commandEnableKind names the rule that decides whether an appCommand is
// enabled (before the main window's dialog gate) and whether the dialog gate
// manages it. Keeping the rule on the command table entry keeps the menu bar
// sync, the menu click gate, menuBarEnabledStates and the Quick Launch
// palette on one source of truth without allocating a per-frame state map.
type commandEnableKind uint8

const (
	// cmdEnableExempt marks a command whose window sits outside the main
	// window's dialog gate (Settings…, Activity): it is omitted from
	// menuBarEnabledStates and stays enabled in both the menu bar and the
	// palette.
	cmdEnableExempt commandEnableKind = iota
	// cmdEnableAlways marks a managed command that needs no open repository
	// (the File menu's entries): enabled unless the main window shows a dialog.
	cmdEnableAlways
	cmdEnableHasRepo
	cmdEnableSync
	cmdEnableCreate
	cmdEnableQuickStash
	cmdEnableUpdateSubmodules
	cmdEnableAddSubmodule
	cmdEnableOpenInEditor
	// cmdEnableUpdateCheck marks Check for Updates…: enabled like the File
	// menu's entries, except while a check is already in flight.
	cmdEnableUpdateCheck
)

// commandEnableSnap captures the boolean inputs of every command's
// ungated enabled state on the stack. Every field governs at least one listed
// palette command, so comparing two snapshots is an exact, zero-allocation
// check for whether any command's enabled state changed between frames.
type commandEnableSnap struct {
	hasRepo          bool
	syncOK           bool
	createOK         bool
	quickStashOK     bool
	updateSubmodules bool
	addSubmodule     bool
	openInEditor     bool
	updateCheck      bool
}

// commandEnableSnapshot evaluates the ungated command-enablement inputs of
// the app in O(1) with zero heap allocations.
func (a *app) commandEnableSnapshot() commandEnableSnap {
	return commandEnableSnap{
		hasRepo:          a.session.HasRepo(),
		syncOK:           a.syncActionsEnabled(),
		createOK:         a.menuCreateEnabled(),
		quickStashOK:     a.quickStashEnabled(),
		updateSubmodules: a.menuUpdateSubmodulesEnabled(),
		addSubmodule:     a.menuAddSubmoduleEnabled(),
		openInEditor:     a.menuOpenInEditorEnabled(),
		updateCheck:      a.updateCheckEnabled(),
	}
}

// enabled reports a command's ungated enabled state and whether the main
// window's dialog gate manages it.
func (s commandEnableSnap) enabled(c *appCommand) (enabled, managed bool) {
	switch c.Enable {
	case cmdEnableExempt:
		return true, false
	case cmdEnableAlways:
		return true, true
	case cmdEnableHasRepo:
		return s.hasRepo, true
	case cmdEnableSync:
		return s.syncOK, true
	case cmdEnableCreate:
		return s.createOK, true
	case cmdEnableQuickStash:
		return s.quickStashOK, true
	case cmdEnableUpdateSubmodules:
		return s.updateSubmodules, true
	case cmdEnableAddSubmodule:
		return s.addSubmodule, true
	case cmdEnableOpenInEditor:
		return s.openInEditor, true
	case cmdEnableUpdateCheck:
		return s.updateCheck, true
	default:
		panic("app: unknown command enable kind")
	}
}

// appCommand is one menu command of the application: an item of the menu
// bar that carries an ID. The menu bar builds its items from this table,
// and the Quick Launch palette lists the same commands — minus Quick
// Launch… itself — so the title, accelerator, enabled rule and behavior of a
// command have exactly one source. Run is the item's whole action, shared by
// the menu click and the palette choice; the dialog gate of the menu click
// is not part of it — the menu wrapper applies it — while the item's own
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
	Menu   string
	Enable commandEnableKind
	Run    func(a *app)
}

// appCommands is every menu command, in menu order: the application menu's
// Settings… first, then the File, View and Repository menus' items. The
// menu bar reads the entries by ID, so its own separators and role items
// stay where they are.
var appCommands = []appCommand{
	{ID: menuIDCheckForUpdates, Title: "Check for Updates…", Menu: "App", Enable: cmdEnableUpdateCheck, Run: func(a *app) {
		a.checkForUpdatesManual()
	}},
	{ID: menuIDSettings, Title: "Settings…", Accelerator: "CmdOrCtrl+,", Menu: "App", Enable: cmdEnableExempt, Run: func(a *app) {
		a.openSettings()
	}},
	{ID: menuIDNewTab, Title: "New Tab", Accelerator: "CmdOrCtrl+T", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.newTab()
	}},
	{ID: menuIDNewRepository, Title: "New Repository…", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.showNewRepoDialog()
	}},
	{ID: menuIDClone, Title: "Clone…", Accelerator: "Shift+CmdOrCtrl+N", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.showCloneDialog()
	}},
	{ID: menuIDAddLocalRepository, Title: "Add Local Repository…", Accelerator: "CmdOrCtrl+O", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.addLocalRepo(a.reposUI())
	}},
	{ID: menuIDAddSSHRepository, Title: "Add SSH Repository…", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.reposUI().showSSHForm()
	}},
	{ID: menuIDScanRepositories, Title: "Scan for Repositories…", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.scanReposShowDialog()
	}},
	{ID: menuIDQuickLaunch, Title: "Quick Launch…", Accelerator: "CmdOrCtrl+P", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.openQuickLaunch()
	}},
	{ID: menuIDCloseTab, Title: "Close Tab", Accelerator: "CmdOrCtrl+W", Menu: "File", Enable: cmdEnableAlways, Run: func(a *app) {
		a.closeTabCommand()
	}},
	{ID: menuIDLocalChanges, Title: "Local Changes", Accelerator: "CmdOrCtrl+1", Menu: "View", Enable: cmdEnableHasRepo, Run: func(a *app) {
		a.menuShowPage(pageChanges)
	}},
	{ID: menuIDHistory, Title: "History", Accelerator: "CmdOrCtrl+2", Menu: "View", Enable: cmdEnableHasRepo, Run: func(a *app) {
		a.menuShowPage(pageHistory)
	}},
	{ID: menuIDRefresh, Title: "Refresh", Accelerator: "CmdOrCtrl+R", Menu: "View", Enable: cmdEnableHasRepo, Run: func(a *app) {
		a.session.Reload()
	}},
	{ID: menuIDActivity, Title: "Activity", Accelerator: "Alt+CmdOrCtrl+A", Menu: "View", Enable: cmdEnableExempt, Run: func(a *app) {
		a.openActivity()
	}},
	{ID: menuIDFetch, Title: "Fetch…", Accelerator: "Shift+CmdOrCtrl+F", Menu: "Repository", Enable: cmdEnableSync, Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.openFetchDialog()
		}
	}},
	{ID: menuIDQuickFetch, Title: "Quick Fetch", Accelerator: "Alt+Shift+CmdOrCtrl+F", Menu: "Repository", Enable: cmdEnableSync, Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.syncFetch()
		}
	}},
	{ID: menuIDPull, Title: "Pull…", Accelerator: "Shift+CmdOrCtrl+L", Menu: "Repository", Enable: cmdEnableSync, Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.openPullDialog()
		}
	}},
	{ID: menuIDQuickPull, Title: "Quick Pull", Accelerator: "Alt+Shift+CmdOrCtrl+L", Menu: "Repository", Enable: cmdEnableSync, Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.syncPull()
		}
	}},
	{ID: menuIDPush, Title: "Push…", Accelerator: "Shift+CmdOrCtrl+P", Menu: "Repository", Enable: cmdEnableSync, Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.openPushDialog()
		}
	}},
	{ID: menuIDQuickPush, Title: "Quick Push", Accelerator: "Alt+Shift+CmdOrCtrl+P", Menu: "Repository", Enable: cmdEnableSync, Run: func(a *app) {
		if a.syncActionsEnabled() {
			a.syncPush()
		}
	}},
	{ID: menuIDSaveStash, Title: "Save Stash…", Accelerator: "Shift+CmdOrCtrl+H", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.openSaveStashDialog()
		}
	}},
	{ID: menuIDQuickStash, Title: "Quick Stash", Accelerator: "Alt+Shift+CmdOrCtrl+H", Menu: "Repository", Enable: cmdEnableQuickStash, Run: func(a *app) {
		a.quickStash()
	}},
	{ID: menuIDNewBranch, Title: "New Branch…", Accelerator: "Shift+CmdOrCtrl+B", Menu: "Repository", Enable: cmdEnableCreate, Run: func(a *app) {
		a.menuOpenBranchCreate()
	}},
	{ID: menuIDNewTag, Title: "New Tag…", Accelerator: "Shift+CmdOrCtrl+G", Menu: "Repository", Enable: cmdEnableCreate, Run: func(a *app) {
		if a.menuCreateEnabled() {
			a.openNewTagDialog("")
		}
	}},
	{ID: menuIDNewWorktree, Title: "New Worktree…", Menu: "Repository", Enable: cmdEnableCreate, Run: func(a *app) {
		a.menuOpenWorktreeNew()
	}},
	{ID: menuIDApplyPatch, Title: "Apply Patch…", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.startPatchPicking()
		}
	}},
	{ID: menuIDApplyPatchClipboard, Title: "Apply Patch from Clipboard", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.startPatchFromClipboard()
		}
	}},
	{ID: menuIDUpdateSubmodules, Title: "Update Submodules", Menu: "Repository", Enable: cmdEnableUpdateSubmodules, Run: func(a *app) {
		if a.menuUpdateSubmodulesEnabled() {
			a.startSubmoduleUpdate(nil, true)
		}
	}},
	{ID: menuIDAddSubmodule, Title: "Add Submodule…", Menu: "Repository", Enable: cmdEnableAddSubmodule, Run: func(a *app) {
		if a.menuAddSubmoduleEnabled() {
			a.openSubmoduleAddDialog()
		}
	}},
	{ID: menuIDShowInFinder, Title: "Show in Finder", Accelerator: "Ctrl+CmdOrCtrl+O", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		a.showActiveInFinder()
	}},
	{ID: menuIDOpenInTerminal, Title: "Open in Terminal", Accelerator: "Ctrl+CmdOrCtrl+T", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		a.openActiveInTerminal()
	}},
	{ID: menuIDOpenInEditor, Title: "Open in Editor", Menu: "Repository", Enable: cmdEnableOpenInEditor, Run: func(a *app) {
		if a.menuOpenInEditorEnabled() {
			a.openInEditor(a.session.Meta())
		}
	}},
	{ID: menuIDReflog, Title: "Reflog…", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.openReflogDialog()
		}
	}},
	{ID: menuIDGitignoreTemplate, Title: "Add .gitignore Template…", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.openGitignoreTemplateDialog()
		}
	}},
	{ID: menuIDLFS, Title: "Git LFS…", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.openLFSDialog()
		}
	}},
	{ID: menuIDStatistics, Title: "Statistics…", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
		if a.session.HasRepo() {
			a.openStatisticsDialog()
		}
	}},
	{ID: menuIDRepoSettings, Title: "Repository Settings…", Menu: "Repository", Enable: cmdEnableHasRepo, Run: func(a *app) {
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

// Explicit key tables keep accelerator parsing independent of mygo's internal
// Key constant ordering.
var (
	accelLetterKeys = [26]ui.Key{
		ui.KeyA, ui.KeyB, ui.KeyC, ui.KeyD, ui.KeyE, ui.KeyF, ui.KeyG,
		ui.KeyH, ui.KeyI, ui.KeyJ, ui.KeyK, ui.KeyL, ui.KeyM, ui.KeyN,
		ui.KeyO, ui.KeyP, ui.KeyQ, ui.KeyR, ui.KeyS, ui.KeyT, ui.KeyU,
		ui.KeyV, ui.KeyW, ui.KeyX, ui.KeyY, ui.KeyZ,
	}
	accelDigitKeys = [10]ui.Key{
		ui.Key0, ui.Key1, ui.Key2, ui.Key3, ui.Key4,
		ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9,
	}
)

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
		out.Key = accelLetterKeys[key[0]-'A']
	case len(key) == 1 && key[0] >= 'a' && key[0] <= 'z':
		out.Key = accelLetterKeys[key[0]-'a']
	case len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		out.Key = accelDigitKeys[key[0]-'0']
	case key == ",":
		out.Key = ui.KeyComma
	default:
		return command.Shortcut{}, false
	}
	return out, true
}
