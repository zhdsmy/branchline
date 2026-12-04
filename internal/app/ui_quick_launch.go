package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// quickLaunchState is the Quick Launch palette's state of one app instance,
// kept in featureStates. palette is the palette's own state; items is the
// cached item list, built once when the palette opens and rebuilt only when
// one of the inputs it is read from changes: the repository list's revision,
// the open repository, its checked-out branch, the sorted branch and remote
// slices of its snapshot, or the enabled state of any menu command. builds
// counts the builds so tests can prove quiet frames build nothing. The key*
// fields are the inputs the cached list was built from; keyCmdEnabled reuses
// its backing array across frames so the comparison allocates nothing.
type quickLaunchState struct {
	palette command.State

	items  []command.Item
	builds int
	built  bool

	keyRepoRev    uint64
	keyActiveID   string
	keyHasRepo    bool
	keyBranch     string
	keyLocal      []git.Branch
	keyRemote     []git.Branch
	keyRemotes    []string
	keyCmdEnabled []bool
}

// quickLaunchUI returns the app's Quick Launch state, creating it on first
// use. It runs on the UI thread.
func (a *app) quickLaunchUI() *quickLaunchState {
	return featureState(a, func() *quickLaunchState {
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
	branch := snap.Status.Branch

	var rev uint64
	if a.store != nil {
		rev = a.store.ReposRev()
	}
	// The command rows grey by the ungated enabled states: the open palette
	// counts as a dialog of the window, so the gated menu table is false
	// everywhere in exactly the frames this list is needed. The comparison
	// walks the fixed table order against the cached states and recycles
	// their backing array, so a quiet frame allocates nothing for it.
	cmdStates := a.commandEnabledStates()
	cmdUnchanged := len(st.keyCmdEnabled) == len(appCommands)
	if cmdUnchanged {
		for i := range appCommands {
			if quickLaunchCommandEnabled(cmdStates, &appCommands[i]) != st.keyCmdEnabled[i] {
				cmdUnchanged = false
				break
			}
		}
	}
	if st.built &&
		cmdUnchanged &&
		st.keyRepoRev == rev &&
		st.keyActiveID == activeID &&
		st.keyHasRepo == hasRepo &&
		st.keyBranch == branch &&
		sameBackingSlice(st.keyLocal, localSorted) &&
		sameBackingSlice(st.keyRemote, remoteSorted) &&
		sameBackingSlice(st.keyRemotes, snap.Refs.Remotes) {
		return st.items
	}

	var repos []store.Repo
	if a.store != nil {
		// The copy carries the revision it was taken at: a list written
		// between the cheap revision read above and this copy keys on the
		// newer revision, so the next frame compares the truth.
		repos, rev = a.store.ReposWithRev()
	}
	st.items = buildQuickLaunchItems(repos, activeID, hasRepo, localSorted, remoteSorted, snap.Refs.Remotes, cmdStates)
	st.builds++
	st.built = true
	st.keyRepoRev = rev
	st.keyActiveID = activeID
	st.keyHasRepo = hasRepo
	st.keyBranch = branch
	st.keyLocal = localSorted
	st.keyRemote = remoteSorted
	st.keyRemotes = snap.Refs.Remotes
	st.keyCmdEnabled = st.keyCmdEnabled[:0]
	for i := range appCommands {
		st.keyCmdEnabled = append(st.keyCmdEnabled, quickLaunchCommandEnabled(cmdStates, &appCommands[i]))
	}
	return st.items
}

// quickLaunchCommandEnabled is the enabled state of one command for the
// palette's rows and the choice's re-check, the menu bar's reading minus
// the dialog gate: a command the menu bar does not manage — Settings… and
// Activity, whose windows are no part of the window the gate watches — is
// always available, everything else holds the ungated table's entry.
func quickLaunchCommandEnabled(states map[string]bool, c *appCommand) bool {
	enabled, managed := states[c.ID]
	return !managed || enabled
}

// buildQuickLaunchItems assembles the palette's rows. The open repository is
// listed but disabled — switching to it would do nothing — and marked
// Current in its detail. Branches order exactly as the sidebar shows them:
// the folder grouping's leaf order of the sorted list, remote branches
// grouped by their remote in the snapshot's order. The menu commands follow
// in the table's menu order — Settings… first, then File, View and
// Repository — minus Quick Launch… itself: the palette never lists the very
// command that opened it. Their rows grey by the ungated states in
// cmdStates and draw the menu's shortcut. The ID prefixes keep the kinds
// apart whatever the names hold, so no two rows can share an ID.
func buildQuickLaunchItems(repos []store.Repo, activeID string, hasRepo bool, localSorted, remoteSorted []git.Branch, remotes []string, cmdStates map[string]bool) []command.Item {
	items := make([]command.Item, 0, len(repos)+len(localSorted)+len(remoteSorted)+len(appCommands))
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
		return appendQuickLaunchCommands(items, cmdStates)
	}

	_, visible := sidebarGroupRefs(localSorted, func(br git.Branch) string { return br.Name }, "branches:", nil)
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
		_, remoteVisible := sidebarGroupRefs(byRemote[rem], remoteBranchSortName, "remotes:"+rem+":", nil)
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

	return appendQuickLaunchCommands(items, cmdStates)
}

// appendQuickLaunchCommands appends the menu commands of the table in its
// menu order — Settings… first, then File, View and Repository — minus
// Quick Launch… itself: the palette never lists the very command that
// opened it. The rows grey by the ungated enabled states and draw the
// menu's shortcut; one the table cannot spell draws none rather than a
// wrong one, and the tests pin down that every entry converts.
func appendQuickLaunchCommands(items []command.Item, cmdStates map[string]bool) []command.Item {
	for i := range appCommands {
		cmd := &appCommands[i]
		if cmd.ID == menuIDQuickLaunch {
			continue
		}
		it := command.Item{
			ID:       "cmd:" + cmd.ID,
			Title:    cmd.Title,
			Detail:   cmd.Menu + " menu",
			Keywords: "command",
			Disabled: !quickLaunchCommandEnabled(cmdStates, cmd),
		}
		if shortcut, ok := parseMenuAccelerator(cmd.Accelerator); ok {
			it.Shortcut = shortcut
		}
		items = append(items, it)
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
		if !quickLaunchCommandEnabled(a.commandEnabledStates(), cmd) || framedDialogs != 0 {
			return
		}
		cmd.Run(a)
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
				a.revealRefInHistory(localBranchPickKey(br.Name), br.Hash)
				return
			}
		}
		return
	}
	if full, ok := strings.CutPrefix(id, "remote:"); ok {
		for _, rb := range snap.Refs.Remote {
			if rb.FullName == full {
				a.revealRefInHistory(remoteBranchPickKey(rb.FullName), rb.Hash)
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
func (a *app) revealRefInHistory(key sidebarPickKey, hash string) {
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
