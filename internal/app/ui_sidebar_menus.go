package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/refview"
)

// branchesSectionContextMenu is the context menu of the Branches section
// header: creating a branch is possible with the section collapsed, as it
// does not depend on any row the collapse hides. The sort block behind it
// only changes the display, so its items stay enabled while a write is in
// flight.
func (a *app) branchesSectionContextMenu(m *ui.Menu) {
	disabled := !a.session.HasRepo() || a.session.Busy()
	if m.Item("New Branch…").Disabled(disabled).Chosen() {
		a.openNewBranchDialog()
	}
	a.mergedBranchesDeleteMenuItem(m)
	a.branchesSortMenuItems(m)
	a.branchesGitFlowMenu(m)
	a.showHiddenBranchesMenuItem(m)
}

// showHiddenBranchesMenuItem is the transient Show Hidden choice of the
// Branches section header menu: the count of the hidden branches the
// repository still holds, disabled at zero because there would be nothing
// to reveal. The check mark is this opening's choice only — it is never
// written to the settings — and revealing or re-hiding rows is no write,
// so the item never disables while one runs.
func (a *app) showHiddenBranchesMenuItem(m *ui.Menu) {
	existing := map[string]bool{}
	for _, br := range a.session.Snapshot().Refs.Branches {
		existing[br.Name] = true
	}
	count := hiddenRefCount(a.refsView.sidebarHidden, "refs/heads/", func(name string) bool { return existing[name] })
	m.Separator()
	if m.Item(fmt.Sprintf("Show Hidden Branches (%d)", count)).Checked(a.refsView.showHiddenBranches).Disabled(count == 0).Chosen() {
		a.setSidebarShowHidden(refview.RefLocalBranch, !a.refsView.showHiddenBranches)
	}
}

// showHiddenTagsMenuItem is the transient Show Hidden choice of the Tags
// section header menu, exactly as the branches' one.
func (a *app) showHiddenTagsMenuItem(m *ui.Menu) {
	existing := map[string]bool{}
	for _, tag := range a.session.Snapshot().Refs.Tags {
		existing[tag.Name] = true
	}
	count := hiddenRefCount(a.refsView.sidebarHidden, "refs/tags/", func(name string) bool { return existing[name] })
	m.Separator()
	if m.Item(fmt.Sprintf("Show Hidden Tags (%d)", count)).Checked(a.refsView.showHiddenTags).Disabled(count == 0).Chosen() {
		a.setSidebarShowHidden(refview.RefTag, !a.refsView.showHiddenTags)
	}
}

// openNewBranchDialog opens the New Branch dialog with the same fresh draft
// clicking the New Branch sidebar row starts from.
func (a *app) openNewBranchDialog() {
	a.refsView.newOpen = true
	a.refsView.newName = ""
	a.refsView.newCheckout = true
	a.refsView.newNameChanged = false
}

// remotesSectionContextMenu is the context menu of the Remotes section
// header: adding a remote is possible with the section collapsed, as it does
// not depend on any row the collapse hides.
func (a *app) remotesSectionContextMenu(m *ui.Menu) {
	disabled := !a.session.HasRepo() || a.session.Busy()
	if m.Item("Add New Remote…").Disabled(disabled).Chosen() {
		a.openAddRemoteDialog()
	}
	a.remotesSortMenuItems(m)
}

// tagsSectionContextMenu is the context menu of the Tags section header:
// creating a tag is possible with the section collapsed, as it does not
// depend on any row the collapse hides. The tag starts from the default
// target — the commit selected on the History page, HEAD otherwise — exactly
// as clicking the New Tag sidebar entry does.
func (a *app) tagsSectionContextMenu(m *ui.Menu) {
	disabled := !a.session.HasRepo() || a.session.Busy()
	if m.Item("New Tag…").Disabled(disabled).Chosen() {
		a.openNewTagDialog("")
	}
	a.tagsSortMenuItems(m)
	a.showHiddenTagsMenuItem(m)
}

// remoteFetchMenuItem is the first entry of a remote row's context menu:
// fetching only that remote, downloading its new branches and pruning the
// ones deleted there, never the other remotes the repository knows. The
// separator behind it is emitted here as well, so the menu's head stays one
// call in the row.
func (a *app) remoteFetchMenuItem(m *ui.Menu, remote string) {
	if m.Item("Fetch '" + remote + "'").Disabled(a.session.Busy()).Chosen() {
		a.fetchRemote(remote)
	}
	m.Separator()
}

// remoteAutoFetchMenuItem is the automatic fetch's per-remote toggle of a
// remote row's context menu: a checked item while the remote is included in
// automatic fetching. It sits below the fetch entry among the manage entries,
// never ahead of them, so the menu's leading entries keep the order they
// always had.
func (a *app) remoteAutoFetchMenuItem(m *ui.Menu, remote string) {
	if m.Item("Fetch '" + remote + "' Automatically").Checked(repoLocalSettings(a).AutoFetches(remote)).Disabled(a.store == nil).Chosen() {
		a.toggleRemoteAutoFetch(remote)
	}
}

// toggleRemoteAutoFetch flips the remote's inclusion in automatic fetching
// and saves it in the repository's settings: the check mark is nothing but
// the saved preference, so it toggles the same whether the global master
// switch is on or off — excluding a remote fetches nothing. The settings
// write preserves every other per-repository setting, and a failed write
// surfaces as the settings toast, as the other per-repository choices' do.
func (a *app) toggleRemoteAutoFetch(remote string) {
	if a.store == nil {
		return
	}
	id := a.session.Meta().ID
	if id == "" {
		return
	}
	meta, ok := a.store.Get(id)
	if !ok {
		return
	}
	included := meta.Local.AutoFetches(remote)
	if err := a.store.UpdateLocal(id, meta.Local.WithAutoFetch(remote, !included)); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// fetchRemote fetches one remote through the sync worker and its askpass
// dialog, as the toolbar Fetch does for every remote. The remote's name, its
// verified URL and the Fetch Tags preference are captured on the UI thread,
// and the worker re-verifies the remote against the repository before
// fetching: one that was removed since the click, or whose URL no longer
// matches what the user chose, refuses instead of fetching. The fetch is
// strictly scoped to the captured remote — never the whole repository — and
// honors the captured tags preference.
func (a *app) fetchRemote(remote string) {
	if a.session.Busy() {
		return
	}
	expectedRemote := remote
	expectedURL := ""
	if urls := a.session.Snapshot().RemoteURLs; urls != nil {
		expectedURL = urls[remote]
	}
	fetchTags := a.store.Settings().FetchTags
	st := syncStateFor(a)
	repo, gen := a.syncRepo()
	if repo == nil {
		return
	}
	st.syncErr = ""
	st.syncWorkerStarted()
	if !a.session.DoThen("Fetching", func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		liveURL, err := repo.RemoteURL(expectedRemote)
		if err != nil {
			return ops.RedactRemoteErr(fmt.Errorf("cannot fetch remote %s: reading its URL failed, so nothing was fetched: %w", expectedRemote, err))
		}
		if expectedURL != "" && liveURL != expectedURL {
			return fmt.Errorf("cannot fetch remote %s: its URL changed after the menu item was chosen (was %s), so nothing was fetched; review the repository and try again", expectedRemote, git.RedactText(expectedURL))
		}
		return ops.RedactRemoteErr(repo.FetchOpts(git.FetchOptions{Remote: expectedRemote, Prune: true, Tags: fetchTags}))
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		// This fetch is one of the open repository's as much as the toolbar's:
		// its end restarts the automatic fetch's interval.
		noteRepoFetched(a)
	}) {
		st.syncWorkerDone()
	}
}
