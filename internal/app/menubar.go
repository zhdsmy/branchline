package app

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/customcmd"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/store"
)

// Menu item IDs of the application menu bar. The dynamic enabled state is
// keyed by these IDs, and tests find items through them with Menu.ItemByID.
const (
	menuIDCheckForUpdates     = "menu.check-for-updates"
	menuIDSettings            = "menu.settings"
	menuIDNewTab              = "menu.file.new-tab"
	menuIDCloseTab            = "menu.file.close-tab"
	menuIDNewRepository       = "menu.file.new-repository"
	menuIDClone               = "menu.file.clone"
	menuIDAddLocalRepository  = "menu.file.add-local-repository"
	menuIDAddSSHRepository    = "menu.file.add-ssh-repository"
	menuIDOpenRecent          = "menu.file.open-recent"
	menuIDScanRepositories    = "menu.file.scan-repositories"
	menuIDQuickLaunch         = "menu.file.quick-launch"
	menuIDLocalChanges        = "menu.view.local-changes"
	menuIDHistory             = "menu.view.history"
	menuIDRefresh             = "menu.view.refresh"
	menuIDActivity            = "menu.view.activity"
	menuIDFetch               = "menu.repository.fetch"
	menuIDQuickFetch          = "menu.repository.quick-fetch"
	menuIDPull                = "menu.repository.pull"
	menuIDQuickPull           = "menu.repository.quick-pull"
	menuIDPush                = "menu.repository.push"
	menuIDQuickPush           = "menu.repository.quick-push"
	menuIDSaveStash           = "menu.repository.save-stash"
	menuIDQuickStash          = "menu.repository.quick-stash"
	menuIDNewBranch           = "menu.repository.new-branch"
	menuIDNewTag              = "menu.repository.new-tag"
	menuIDNewWorktree         = "menu.repository.new-worktree"
	menuIDApplyPatch          = "menu.repository.apply-patch"
	menuIDApplyPatchClipboard = "menu.repository.apply-patch-clipboard"
	menuIDUpdateSubmodules    = "menu.repository.update-submodules"
	menuIDAddSubmodule        = "menu.repository.add-submodule"
	menuIDShowInFinder        = "menu.repository.show-in-finder"
	menuIDOpenInTerminal      = "menu.repository.open-in-terminal"
	menuIDOpenInEditor        = "menu.repository.open-in-editor"
	menuIDCustomCommands      = "menu.repository.custom-commands"
	menuIDReflog              = "menu.repository.reflog"
	menuIDGitignoreTemplate   = "menu.repository.gitignore-template"
	menuIDLFS                 = "menu.repository.lfs"
	menuIDStatistics          = "menu.repository.statistics"
	menuIDRepoSettings        = "menu.repository.settings"
	menuIDPreviousTab         = "menu.window.previous-tab"
	menuIDNextTab             = "menu.window.next-tab"

	// menuIDCustomCommandPrefix starts the ID of every command item of the
	// Custom Commands submenu: the items are dynamic, so their index inside
	// the submenu — never the command name, which commands may share — is
	// what keeps the IDs unique.
	menuIDCustomCommandPrefix = "menu.repository.custom-command."

	// menuIDOpenRecentPrefix starts the ID of every repository item of the
	// Open Recent submenu: the store ID after it identifies the repository
	// the item stands for, so a click reaching a stale item re-checks the
	// list rather than trust the frame the menu was built in.
	menuIDOpenRecentPrefix = "menu.file.open-recent."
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
	var recent []recentRepoEntry
	if a := getApp(); a != nil && a.store != nil {
		recent = recentRepoEntries(a.store.Repos())
	}
	return buildMenuBar(getApp, recent)
}

func buildMenuBar(getApp func() *app, recent []recentRepoEntry) *mygo.Menu {
	click := func(entry *appCommand) func(*mygo.MenuItem, *mygo.Window) {
		return func(_ *mygo.MenuItem, _ *mygo.Window) {
			a := getApp()
			if a == nil {
				return
			}
			if entry.Enable != cmdEnableExempt && a.dialogOpen {
				return
			}
			entry.Run(a)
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
		return &mygo.MenuItem{ID: entry.ID, Label: entry.Title, Accelerator: entry.Accelerator, Click: click(entry)}
	}
	appName := mygo.App.Name()
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: appName, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			cmd(menuIDCheckForUpdates),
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
			cmd(menuIDNewTab),
			cmd(menuIDNewRepository),
			cmd(menuIDClone),
			cmd(menuIDAddLocalRepository),
			cmd(menuIDAddSSHRepository),
			openRecentMenuItem(getApp, recent),
			cmd(menuIDScanRepositories),
			cmd(menuIDQuickLaunch),
			mygo.Separator(),
			cmd(menuIDCloseTab),
			// Close Window keeps the role's behavior — closing whichever
			// window is topmost, so it covers the Settings and Activity
			// windows too — while ⌘W moves to Close Tab, leaving the window
			// close on ⇧⌘W as Safari does.
			{Role: mygo.RoleClose, Label: "Close Window", Accelerator: "Shift+CmdOrCtrl+W"},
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
			cmd(menuIDApplyPatchClipboard),
			cmd(menuIDUpdateSubmodules),
			cmd(menuIDAddSubmodule),
			mygo.Separator(),
			cmd(menuIDShowInFinder),
			cmd(menuIDOpenInTerminal),
			cmd(menuIDOpenInEditor),
			mygo.Separator(),
			customCommandsMenuItem(getApp),
			mygo.Separator(),
			cmd(menuIDReflog),
			cmd(menuIDGitignoreTemplate),
			cmd(menuIDLFS),
			cmd(menuIDStatistics),
			cmd(menuIDRepoSettings),
		}},
		{Role: mygo.RoleWindow, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleMinimize},
			{Role: mygo.RoleZoom},
			mygo.Separator(),
			tabCycleMenuItem(getApp, menuIDPreviousTab, "Show Previous Tab", "Ctrl+Shift+Tab", -1),
			tabCycleMenuItem(getApp, menuIDNextTab, "Show Next Tab", "Ctrl+Tab", 1),
			mygo.Separator(),
			{Role: mygo.RoleFront},
		}},
	})
}

// tabCycleMenuItem builds Show Previous Tab or Show Next Tab of the Window
// menu, the items that carry Control-Tab and Control-Shift-Tab. AppKit keeps
// those keys for its own key-view loop and never hands them to the window's
// content as key events; a menu key equivalent is matched before that loop
// runs, so the menu is the only way the keys reach the app, exactly as in
// the browsers' Window menus. The click re-checks the dialog gate, because
// a native menu click can arrive a frame after a dialog opened.
func tabCycleMenuItem(getApp func() *app, id, label, accel string, delta int) *mygo.MenuItem {
	return &mygo.MenuItem{ID: id, Label: label, Accelerator: accel, Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
		a := getApp()
		if a == nil || a.dialogOpen {
			return
		}
		a.cycleTab(delta)
		a.redraw()
	}}
}

// openRecentMenuItem builds the Open Recent submenu of the File menu: the
// recent list the Dock menu shows, computed by the shared recentRepoEntries
// so the two menus always agree — or exactly one disabled placeholder when
// no repository was ever opened, so the menu's shape never depends on the
// list. Choosing an item takes the same path a Dock menu choice takes, so
// the dialog gate and the stale-item toast behave exactly alike; the app
// resolves at click time, and a click arriving before startup assigned it
// does nothing. mygo submenus cannot be mutated in place, so a change of
// the list reaches the menu bar through the same rebuild the settings
// drive; every item remembers the repository it stands for because the
// click re-checks the list rather than trust the frame it was built in.
func openRecentMenuItem(getApp func() *app, entries []recentRepoEntry) *mygo.MenuItem {
	items := make([]*mygo.MenuItem, 0, len(entries)+1)
	if len(entries) == 0 {
		items = append(items, &mygo.MenuItem{Label: "No Recent Repositories", Disabled: true})
	}
	for _, e := range entries {
		id := e.id
		items = append(items, &mygo.MenuItem{
			ID:    menuIDOpenRecentPrefix + id,
			Label: e.label,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if a := getApp(); a != nil {
					a.openRecentRepo(id)
				}
			},
		})
	}
	return &mygo.MenuItem{ID: menuIDOpenRecent, Label: "Open Recent", Submenu: items}
}

// customCommandsMenuItem builds the Custom Commands submenu of the
// Repository menu: the supported repository-targeted commands in the order
// the settings hold them, or exactly one disabled placeholder when there are
// none, so the menu's shape never depends on the settings. The items enable
// and act through the same conditions the frame sync applies — an open and
// loaded repository with no write in flight and no dialog of the main
// window — and the click re-reads them, because a native menu click can
// arrive a frame after the state changed. The repository path is read at
// click time: the menu the user opens may be frames older than the
// repository it runs against.
func customCommandsMenuItem(getApp func() *app) *mygo.MenuItem {
	var cmds []store.CustomCommand
	if a := getApp(); a != nil && a.store != nil {
		cmds = customcmd.ForTarget(a.store.Settings().Commands, "repository")
	}
	items := make([]*mygo.MenuItem, 0, len(cmds)+1)
	if len(cmds) == 0 {
		items = append(items, &mygo.MenuItem{Label: "No Custom Commands", Disabled: true})
	}
	for i, c := range cmds {
		name := c.Name
		items = append(items, &mygo.MenuItem{
			ID:    menuIDCustomCommandPrefix + strconv.Itoa(i),
			Label: name,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				if a := getApp(); a != nil {
					a.menuCustomCommandChosen(name)
				}
			},
		})
	}
	return &mygo.MenuItem{ID: menuIDCustomCommands, Label: "Custom Commands", Submenu: items}
}

// customCommandsMenuEnabled is the one enabled condition of the repository
// custom commands, in the menu bar and the Quick Launch palette alike: a
// repository is open and finished loading, and no operation is in flight.
// The main window's dialog gate is not part of it — the menu bar sync and
// the menu click apply that on top, the palette exempts itself — exactly as
// the command table entries treat it.
func (a *app) customCommandsMenuEnabled() bool {
	return a.session.HasRepo() && a.session.Loaded() && !a.session.Busy()
}

// menuCustomCommandChosen runs the repository custom command the menu item
// stands for, with the gates of the click re-checked at click time: a click
// arriving through a disabled item — the native menu can answer one a frame
// before the state reached it — or on top of an open dialog does nothing.
// The repository is the one open now, never the one the menu was built
// against.
func (a *app) menuCustomCommandChosen(name string) {
	if a.dialogOpen || !a.customCommandsMenuEnabled() {
		return
	}
	values := customcmd.Values("repository", a.session.Meta().Path, "", "", "")
	a.customCommandChosen("repository", name, values)
	a.redraw()
}

// syncMenuBarRebuild rebuilds the menu bar when the settings moved past the
// revision the installed bar was built at (for Custom Commands), or when a
// repository-list save changed the Open Recent entries (ID or label). mygo
// menus mutate only at their own layer — a submenu's items cannot be swapped
// in place — so the whole bar is built again, as the Dock menu's revision
// sync reinstalls the Dock menu. Quiet frames compare the two revisions
// alone and allocate nothing. Because store saves unrelated to Open Recent
// (appearance, tab sessions, update-check timestamps) also advance
// ReposRev, a ReposRev change without a settings change computes the recent
// list once and skips the rebuild whenever the entries still match the
// installed bar, advancing menubarReposRev so subsequent frames stay quiet.
// The rebuilt items start enabled by template, so the enabled-state memory
// is cleared and the frame's syncMenuBarEnabled applies every state again.
// menubarRev and menubarReposRev are each advanced by one so the zero value
// can never match — the first frame with a sink always rebuilds, replacing
// the startup bar the app was not yet part of.
func (a *app) syncMenuBarRebuild() {
	if a.menubarSink == nil || a.store == nil || a.menubarAppFn == nil {
		return
	}
	settingsRev := a.store.SettingsRev()
	reposRev := a.store.ReposRev()
	settingsChanged := settingsRev+1 != a.menubarRev
	reposChanged := reposRev+1 != a.menubarReposRev
	if !settingsChanged && !reposChanged {
		return
	}
	recent := a.menubarRecentRepos
	if reposChanged {
		var repos []store.Repo
		repos, reposRev = a.store.ReposWithRev()
		recent = recentRepoEntries(repos)
		if !settingsChanged && slices.Equal(recent, a.menubarRecentRepos) {
			a.menubarReposRev = reposRev + 1
			return
		}
	}
	a.menubarRev = settingsRev + 1
	a.menubarReposRev = reposRev + 1
	a.menubarRecentRepos = recent
	bar := buildMenuBar(a.menubarAppFn, recent)
	a.menubar = bar
	a.menubarEnabled = nil
	a.menubarSink(bar)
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
	if cur := ops.CurrentBranchOf(snap.Refs); cur != nil && cur.Hash != "" {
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
	snap := a.commandEnableSnapshot()
	states := make(map[string]bool, len(appCommands))
	for i := range appCommands {
		c := &appCommands[i]
		if enabled, managed := snap.enabled(c); managed {
			states[c.ID] = enabled
		}
	}
	return states
}

// menuBarEnabledStates computes the enabled state of every menu item the
// menu bar manages: commandEnabledStates with the dialog gate of the main
// window over it, so a frame that drew a dialog disables every managed
// item and nothing a menu click would do — opening a second dialog over
// the first, starting a git operation, moving the page under the dialog —
// runs while one is open. The dynamic items of the Custom Commands submenu
// join the table by their shared condition, so the managed set the tests
// read covers them too.
func (a *app) menuBarEnabledStates() map[string]bool {
	states := a.commandEnabledStates()
	if a.menubar != nil {
		if parent := a.menubar.ItemByID(menuIDCustomCommands); parent != nil {
			enabled := a.customCommandsMenuEnabled()
			for _, it := range parent.Submenu {
				if it.Click != nil {
					states[it.ID] = enabled
				}
			}
		}
		// The repository items of the Open Recent submenu join the table
		// enabled: switching the repository is never the busy side of an
		// operation, exactly as the Dock menu answers the same choices at
		// any time, so the dialog gate alone greys them.
		if parent := a.menubar.ItemByID(menuIDOpenRecent); parent != nil {
			for _, it := range parent.Submenu {
				if it.Click != nil {
					states[it.ID] = true
				}
			}
		}
	}
	// The tab cycling items of the Window menu join the table enabled, as
	// the Open Recent items do: with a single tab they cycle to the same
	// tab, so the dialog gate alone greys them.
	states[menuIDPreviousTab] = true
	states[menuIDNextTab] = true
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
// starts every item enabled. Reading commandEnableSnapshot directly keeps
// quiet frames free of per-frame map allocations while staying on the same
// table as menuBarEnabledStates.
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
	snap := a.commandEnableSnapshot()
	for i := range appCommands {
		c := &appCommands[i]
		want, managed := snap.enabled(c)
		if !managed {
			continue
		}
		if a.dialogOpen {
			want = false
		}
		if got, ok := a.menubarEnabled[c.ID]; ok && got == want {
			continue
		}
		a.menubarEnabled[c.ID] = want
		if it := a.menubar.ItemByID(c.ID); it != nil {
			apply(it, want)
		}
	}

	// The dynamic items of the Custom Commands submenu share one enabled
	// state, so the parent item's ID keys it in the same memory: the item
	// itself is a submenu and never greys, but the ID is constant across
	// rebuilds, which the command items' index-keyed ones are not. Only a
	// change applies, exactly as for the table items, and the rebuild's
	// cleared memory applies it once per rebuild.
	if parent := a.menubar.ItemByID(menuIDCustomCommands); parent != nil {
		want := a.customCommandsMenuEnabled()
		if a.dialogOpen {
			want = false
		}
		if got, ok := a.menubarEnabled[menuIDCustomCommands]; !ok || got != want {
			a.menubarEnabled[menuIDCustomCommands] = want
			for _, it := range parent.Submenu {
				if it.Click != nil {
					apply(it, want)
				}
			}
		}
	}

	// The repository items of the Open Recent submenu share their enabled
	// state the same way: nothing but the dialog gate greys them, so one
	// memory keyed by the parent item's constant ID applies a change to
	// every item — and quiet frames, or a list change under an unchanged
	// gate, apply nothing.
	if parent := a.menubar.ItemByID(menuIDOpenRecent); parent != nil {
		want := !a.dialogOpen
		if got, ok := a.menubarEnabled[menuIDOpenRecent]; !ok || got != want {
			a.menubarEnabled[menuIDOpenRecent] = want
			for _, it := range parent.Submenu {
				if it.Click != nil {
					apply(it, want)
				}
			}
		}
	}

	// The tab cycling items answer the dialog gate alone; each keeps its own
	// memory, so only a change applies.
	for _, id := range [...]string{menuIDPreviousTab, menuIDNextTab} {
		want := !a.dialogOpen
		if got, ok := a.menubarEnabled[id]; ok && got == want {
			continue
		}
		a.menubarEnabled[id] = want
		if it := a.menubar.ItemByID(id); it != nil {
			apply(it, want)
		}
	}
}
