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
// the open repository, its checked-out branch, or the sorted branch and
// remote slices of its snapshot. builds counts the builds so tests can prove
// quiet frames build nothing. The key* fields are the inputs the cached list
// was built from.
type quickLaunchState struct {
	palette command.State

	items  []command.Item
	builds int
	built  bool

	keyRepoRev  uint64
	keyActiveID string
	keyHasRepo  bool
	keyBranch   string
	keyLocal    []git.Branch
	keyRemote   []git.Branch
	keyRemotes  []string
}

// quickLaunchUI returns the app's Quick Launch state, creating it on first
// use. It runs on the UI thread.
func (a *app) quickLaunchUI() *quickLaunchState {
	return featureState(a, func() *quickLaunchState {
		st := &quickLaunchState{}
		st.palette.Label = "Quick Launch"
		st.palette.Placeholder = "Go to a repository or branch"
		st.palette.EmptyText = "No matching repository or branch"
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
// branches in the sidebar's order. The list is cached: a frame whose inputs
// are unchanged returns the cached slice without walking a reference, and
// only a change of the repository list, the open repository or its branches
// rebuilds.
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
	if st.built &&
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
	st.items = buildQuickLaunchItems(repos, activeID, hasRepo, localSorted, remoteSorted, snap.Refs.Remotes)
	st.builds++
	st.built = true
	st.keyRepoRev = rev
	st.keyActiveID = activeID
	st.keyHasRepo = hasRepo
	st.keyBranch = branch
	st.keyLocal = localSorted
	st.keyRemote = remoteSorted
	st.keyRemotes = snap.Refs.Remotes
	return st.items
}

// buildQuickLaunchItems assembles the palette's rows. The open repository is
// listed but disabled — switching to it would do nothing — and marked
// Current in its detail. Branches order exactly as the sidebar shows them:
// the folder grouping's leaf order of the sorted list, remote branches
// grouped by their remote in the snapshot's order. The ID prefixes keep the
// three kinds apart whatever the names hold, so no two rows can share an ID.
func buildQuickLaunchItems(repos []store.Repo, activeID string, hasRepo bool, localSorted, remoteSorted []git.Branch, remotes []string) []command.Item {
	items := make([]command.Item, 0, len(repos)+len(localSorted)+len(remoteSorted))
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
		return items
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
	return items
}

// chooseQuickLaunch applies the row the palette reported: a repository
// switches exactly as the Repository Switcher's rows switch; a local or
// remote branch locates the commit it points at in the History page. The
// palette is already closed when the choice arrives. Nothing here runs a git
// write or checks a branch out.
func (a *app) chooseQuickLaunch(id string) {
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
