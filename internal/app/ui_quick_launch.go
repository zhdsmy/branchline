package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/zhdsmy/branchline/internal/customcmd"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/refview"
	"github.com/zhdsmy/branchline/internal/sliceid"
	"github.com/zhdsmy/branchline/internal/store"
)

// quickLaunchState is the Quick Launch palette's state of one app instance,
// kept in featureStates. palette is the palette's own state; items is the
// cached item list, built once when the palette opens and rebuilt only when
// one of the inputs it is read from changes: the repository list's revision,
// the open repository, its checked-out branch, the sorted branch and remote
// slices of its snapshot, or the enabled state of any menu command. builds
// counts the builds so tests can prove quiet frames build nothing. The key*
// fields are the inputs the cached list was built from; keyCmdSnap is a small
// value struct so comparing command enablement allocates nothing.
type quickLaunchState struct {
	palette command.State

	items  []command.Item
	builds int
	built  bool

	keyRepoRev       uint64
	keySettingsRev   uint64
	keyActiveID      string
	keyHasRepo       bool
	keyCustomEnabled bool
	keyBranch        string
	keyLocal         []git.Branch
	keyRemote        []git.Branch
	keyRemotes       []string
	keyCmdSnap       commandEnableSnap
}

// quickLaunchUI returns the app's Quick Launch state, creating it on first
// use. It runs on the UI thread.
func (a *app) quickLaunchUI() *quickLaunchState {
	return appFeatureState(a, func() *quickLaunchState {
		st := &quickLaunchState{}
		st.palette.Label = "Quick Launch"
		st.palette.Placeholder = "Go to a repository, branch or command"
		st.palette.EmptyText = "No matching repository, branch or command"
		return st
	})
}

// openQuickLaunch shows the Quick Launch palette, as the File menu's Quick
// Launch… item — or its Cmd-P accelerator — does. The item is disabled while
// a dialog is open, so opening here never stacks the palette on one.
func (a *app) openQuickLaunch() {
	a.quickLaunchUI().palette.Open = true
}

// quickLaunchView mounts the Quick Launch palette. It is called on every
// frame of the main window, open or not, as command.Palette requires; while
// the palette is closed the items argument is nil and nothing is built.
// While it is open the palette counts as a dialog of the main window: it
// draws through mygo's DialogBase rather than the app's dialogFrame, so the
// menu gate would never see it without the increment here.
func (a *app) quickLaunchView(c *ui.Context) {
	st := a.quickLaunchUI()
	var items []command.Item
	if st.palette.Open {
		items = a.quickLaunchItems(st)
	}
	if id, ok := command.Palette(c, &st.palette, items); ok {
		a.chooseQuickLaunch(id)
	}
	if st.palette.Open {
		framedDialogs++
	}
}

// quickLaunchCacheHit reports whether the cached item list is fresh for
// the inputs of this frame: every input the rows are built from, compared
// without copying any of them — the slice inputs by backing store, exactly
// as the build captured them. The settings revision stands on its own here
// rather than riding the repository list's revision: the store advances
// that one on every save today, which would cover the commands by accident,
// but a cache correct only through another key's over-invalidation is not
// correct at all.
func (st *quickLaunchState) quickLaunchCacheHit(repoRev, settingsRev uint64, activeID string, hasRepo, customEnabled bool, branch string, localSorted, remoteSorted []git.Branch, remotes []string, cmdSnap commandEnableSnap) bool {
	return st.built &&
		st.keyCmdSnap == cmdSnap &&
		st.keyRepoRev == repoRev &&
		st.keySettingsRev == settingsRev &&
		st.keyActiveID == activeID &&
		st.keyHasRepo == hasRepo &&
		st.keyCustomEnabled == customEnabled &&
		st.keyBranch == branch &&
		sliceid.Same(st.keyLocal, localSorted) &&
		sliceid.Same(st.keyRemote, remoteSorted) &&
		sliceid.Same(st.keyRemotes, remotes)
}

// quickLaunchItems is the palette's item list: repositories in the
// switcher's order, then the open repository's local branches and remote
// branches in the sidebar's order, then the menu commands in menu order.
// The list is cached: a frame whose inputs are unchanged returns the cached
// slice without walking a reference, and only a change of the repository
// list, the open repository, its branches or the enabled state of any
// command rebuilds.
func (a *app) quickLaunchItems(st *quickLaunchState) []command.Item {
	snap := a.session.Snapshot()
	localSorted := a.sortedLocalBranches(snap.Refs.Branches)
	remoteSorted := a.sortedRemoteBranches(snap.Refs.Remote)
	activeID := a.activeRepoID()
	hasRepo := a.session.HasRepo()
	customEnabled := a.customCommandsMenuEnabled()
	branch := snap.Status.Branch

	var rev, settingsRev uint64
	if a.store != nil {
		rev = a.store.ReposRev()
		settingsRev = a.store.SettingsRev()
	}
	// The command rows grey by the ungated enabled states: the open palette
	// counts as a dialog of the window, so the gated menu table is false
	// everywhere in exactly the frames this list is needed. Comparing the
	// stack snapshot against the cached one allocates nothing on quiet frames.
	// The settings revision joins the key so a command added, renamed or
	// deleted in the settings rebuilds the rows, and customEnabled joins it
	// directly so a repository loading or turning busy invalidates the custom
	// rows on its own rather than riding on another command's snapshot field —
	// neither read copies anything.
	cmdSnap := a.commandEnableSnapshot()
	if st.quickLaunchCacheHit(rev, settingsRev, activeID, hasRepo, customEnabled, branch, localSorted, remoteSorted, snap.Refs.Remotes, cmdSnap) {
		return st.items
	}

	var repos []store.Repo
	var cmds []store.CustomCommand
	if a.store != nil {
		// The copy carries the revision it was taken at: a list written
		// between the cheap revision read above and this copy keys on the
		// newer revision, so the next frame compares the truth. The settings
		// follow the same rule.
		repos, rev = a.store.ReposWithRev()
		cmds, settingsRev = a.store.CommandsWithRev()
	}
	st.items = buildQuickLaunchItems(repos, activeID, hasRepo, localSorted, remoteSorted, snap.Refs.Remotes, cmdSnap, cmds, customEnabled)
	st.builds++
	st.built = true
	st.keyRepoRev = rev
	st.keySettingsRev = settingsRev
	st.keyActiveID = activeID
	st.keyHasRepo = hasRepo
	st.keyCustomEnabled = customEnabled
	st.keyBranch = branch
	st.keyLocal = localSorted
	st.keyRemote = remoteSorted
	st.keyRemotes = snap.Refs.Remotes
	st.keyCmdSnap = cmdSnap
	return st.items
}

// buildQuickLaunchItems assembles the palette's rows. The open repository is
// listed but disabled — switching to it would do nothing — and marked
// Current in its detail. Branches order exactly as the sidebar shows them:
// the folder grouping's leaf order of the sorted list, remote branches
// grouped by their remote in the snapshot's order. The menu commands follow
// in the table's menu order — Settings… first, then File, View and
// Repository — minus Quick Launch… itself: the palette never lists the very
// command that opened it. Their rows grey by the ungated states in
// cmdSnap and draw the menu's shortcut. The ID prefixes keep the kinds
// apart whatever the names hold, so no two rows can share an ID.
func buildQuickLaunchItems(repos []store.Repo, activeID string, hasRepo bool, localSorted, remoteSorted []git.Branch, remotes []string, cmdSnap commandEnableSnap, cmds []store.CustomCommand, customEnabled bool) []command.Item {
	items := make([]command.Item, 0, len(repos)+len(localSorted)+len(remoteSorted)+len(appCommands)+len(cmds))
	for _, r := range repos {
		it := command.Item{
			ID:       "repo:" + r.ID,
			Title:    r.Name,
			Detail:   r.Location(),
			Keywords: "repository",
		}
		if r.ID == activeID && activeID != "" {
			it.Disabled = true
			it.Detail = "Current · " + it.Detail
		}
		items = append(items, it)
	}
	if !hasRepo {
		return appendQuickLaunchCustomCommands(appendQuickLaunchCommands(items, cmdSnap), cmds, customEnabled)
	}

	_, visible := refview.GroupRefs(localSorted, func(br git.Branch) string { return br.Name }, "branches:", nil)
	for _, idx := range visible {
		br := localSorted[idx]
		detail := "Branch"
		if br.Current {
			detail = "Current branch"
		}
		items = append(items, command.Item{
			ID:       "branch:" + br.FullName,
			Title:    br.Name,
			Detail:   detail,
			Keywords: "branch",
		})
	}

	// Group the sorted remote-tracking branches by their remote in one
	// pass, exactly as the sidebar's row table does: the display walks the
	// remotes in the snapshot's order, each remote's branches in their
	// sorted subsequence.
	byRemote := make(map[string][]git.Branch, len(remotes))
	for _, rb := range remoteSorted {
		byRemote[rb.Remote] = append(byRemote[rb.Remote], rb)
	}
	for _, rem := range remotes {
		_, remoteVisible := refview.GroupRefs(byRemote[rem], refview.RemoteBranchSortName, "remotes:"+rem+":", nil)
		for _, idx := range remoteVisible {
			rb := byRemote[rem][idx]
			items = append(items, command.Item{
				ID:       "remote:" + rb.FullName,
				Title:    rb.Name,
				Detail:   "Remote branch",
				Keywords: "remote branch",
			})
		}
	}

	return appendQuickLaunchCustomCommands(appendQuickLaunchCommands(items, cmdSnap), cmds, customEnabled)
}

// appendQuickLaunchCommands appends the menu commands of the table in its
// menu order — Settings… first, then File, View and Repository — minus
// Quick Launch… itself: the palette never lists the very command that
// opened it. The rows grey by the ungated enabled states and draw the
// menu's shortcut; one the table cannot spell draws none rather than a
// wrong one, and the tests pin down that every entry converts.
func appendQuickLaunchCommands(items []command.Item, cmdSnap commandEnableSnap) []command.Item {
	for i := range appCommands {
		cmd := &appCommands[i]
		if cmd.ID == menuIDQuickLaunch {
			continue
		}
		enabled, _ := cmdSnap.enabled(cmd)
		it := command.Item{
			ID:       "cmd:" + cmd.ID,
			Title:    cmd.Title,
			Detail:   cmd.Menu + " menu",
			Keywords: "command",
			Disabled: !enabled,
		}
		if shortcut, ok := parseMenuAccelerator(cmd.Accelerator); ok {
			it.Shortcut = shortcut
		}
		items = append(items, it)
	}
	return items
}

// appendQuickLaunchCustomCommands appends the repository-targeted custom
// commands after the menu commands, in the order the settings hold them.
// They grey by the same condition the menu items of the Custom Commands
// submenu share — an open and loaded repository with no write in flight —
// without the dialog gate: the open palette itself is that dialog, exactly
// as it is for the menu command rows. The ID carries the command's index
// and its name: the index keeps two same-named commands apart, which the
// palette's ID uniqueness requires, and the name is what the choice looks
// the command up by, since the run resolves the first command of the name
// either way.
func appendQuickLaunchCustomCommands(items []command.Item, cmds []store.CustomCommand, enabled bool) []command.Item {
	supported := customcmd.ForTarget(cmds, "repository")
	for i, cmd := range supported {
		items = append(items, command.Item{
			ID:       "custom:" + strconv.Itoa(i) + ":" + cmd.Name,
			Title:    cmd.Name,
			Detail:   "Custom command",
			Keywords: "custom command",
			Disabled: !enabled,
		})
	}
	return items
}

// chooseQuickLaunch applies the row the palette reported: a repository
// switches exactly as the Repository Switcher's rows switch; a local or
// remote branch locates the commit it points at in the History page; a
// command runs its table action exactly as the menu click would. The
// palette is already closed when the choice arrives. Nothing here runs a git
// write or checks a branch out.
//
// A command executes only when it still is what its row showed: the row
// can be stale the moment it is chosen — another operation may have
// started since the list was built — so the enabled state is computed
// anew at the choice. The menu bar's click gate is no use here: it reads
// the dialog count of the previous frame, in which the open palette
// itself was one dialog, so it would veto every command. The choice
// applies the gate's meaning to this frame instead: a frame that already
// drew a dialog — one a worker's completion opened moments ago — refuses
// the command, exactly as the disabled menu item would.
func (a *app) chooseQuickLaunch(id string) {
	if cmdID, ok := strings.CutPrefix(id, "cmd:"); ok {
		cmd := appCommandOf(cmdID)
		if cmd == nil {
			return
		}
		if enabled, _ := a.commandEnableSnapshot().enabled(cmd); !enabled || framedDialogs != 0 {
			return
		}
		cmd.Run(a)
		a.redraw()
		return
	}
	if rest, ok := strings.CutPrefix(id, "custom:"); ok {
		// The row can be stale the moment it is chosen, exactly as a menu
		// command's can: the enabled state is computed anew at the choice,
		// and a frame that already drew a dialog refuses the run, as the
		// disabled menu item would. The repository is the one open now —
		// the row never captured it.
		sep := strings.IndexByte(rest, ':')
		if sep < 0 {
			return
		}
		name := rest[sep+1:]
		if name == "" || !a.customCommandsMenuEnabled() || framedDialogs != 0 {
			return
		}
		values := customcmd.Values("repository", a.session.Meta().Path, "", "", "")
		a.customCommandChosen("repository", name, values)
		a.redraw()
		return
	}
	if repoID, ok := strings.CutPrefix(id, "repo:"); ok {
		a.switchRepoByID(repoID)
		return
	}
	snap := a.session.Snapshot()
	if full, ok := strings.CutPrefix(id, "branch:"); ok {
		for _, br := range snap.Refs.Branches {
			if br.FullName == full {
				a.revealRefInHistory(refview.LocalBranchPickKey(br.Name), br.Hash)
				return
			}
		}
		return
	}
	if full, ok := strings.CutPrefix(id, "remote:"); ok {
		for _, rb := range snap.Refs.Remote {
			if rb.FullName == full {
				a.revealRefInHistory(refview.RemoteBranchPickKey(rb.FullName), rb.Hash)
				return
			}
		}
	}
}

// revealRefInHistory jumps the History page to the commit one of the
// sidebar's references points at: the sidebar's selection narrows to the
// reference's row alone, any History sub-view covering the commit list is
// closed, and the commit is located through the shared pending reveal,
// which grows the loaded history page by page when the commit sits past
// it. Nothing is checked out and no write runs.
func (a *app) revealRefInHistory(key refview.PickKey, hash string) {
	if hash == "" {
		return
	}
	a.selectOnlySidebarRef(key)
	a.closeHistorySearch()
	if a.fileInspectorActive(pageHistory) {
		a.closeFileInspector()
	}
	a.open(route{page: pageHistory})
	a.pendingHistoryReveal(hash)
}
