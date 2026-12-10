package app

// Sidebar reference sorting: the order menus of the Branches, Remotes and
// Tags section headers, the pure ordering they select, and the helpers the
// sidebar rows consume. The choices are app-wide display settings, saved
// through the store; sorting itself is a pure transformation of a copy of
// the snapshot's slices, which stay in the order git reported.

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/refview"
)

// localBranchSort is the order the Branches section currently shows, a
// value not offered by the menu normalized onto alphabetical. The store is
// nil in some test fixtures; that reads as alphabetical.
func (a *app) localBranchSort() string {
	if a.store == nil {
		return ""
	}
	return refview.NormalizeSort(a.store.Settings().LocalBranchSort, refview.LocalBranchSortChoices)
}

// remoteBranchSort is the order the Remotes section currently shows,
// normalized the same way.
func (a *app) remoteBranchSort() string {
	if a.store == nil {
		return ""
	}
	return refview.NormalizeSort(a.store.Settings().RemoteBranchSort, refview.RemoteBranchSortChoices)
}

// tagSort is the order the Tags section currently shows, normalized the
// same way.
func (a *app) tagSort() string {
	if a.store == nil {
		return ""
	}
	return refview.NormalizeSort(a.store.Settings().TagSort, refview.TagSortChoices)
}

// sortedLocalBranches is the Branches section's copy of the snapshot's
// branches, in the order the settings ask for. The sorted copy is cached on
// the snapshot slice and the order: repeated frames of an unchanged
// snapshot and unchanged settings return the cached copy without sorting.
func (a *app) sortedLocalBranches(branches []git.Branch) []git.Branch {
	order := a.localBranchSort()
	cache := &a.refsView.localSortCache
	if out, ok := cache.Lookup(branches, order); ok {
		return out
	}
	out := refview.SortBranches(branches, order)
	cache.Store(branches, order, out)
	return out
}

// sortedRemoteBranches is the Remotes section's copy of the snapshot's
// remote-tracking branches, in the order the settings ask for. Sorting the
// whole list once keeps every remote's subsequence sorted: filtering it for
// one remote preserves relative order, so every remote shares the one
// cached copy rather than sorting the list again per remote.
func (a *app) sortedRemoteBranches(branches []git.Branch) []git.Branch {
	order := a.remoteBranchSort()
	cache := &a.refsView.remoteSortCache
	if out, ok := cache.Lookup(branches, order); ok {
		return out
	}
	out := refview.SortRemoteBranches(branches, order)
	cache.Store(branches, order, out)
	return out
}

// sortedTags is the Tags section's copy of the snapshot's tags, in the
// order the settings ask for, cached like the branches'.
func (a *app) sortedTags(tags []git.Tag) []git.Tag {
	order := a.tagSort()
	cache := &a.refsView.tagSortCache
	if out, ok := cache.Lookup(tags, order); ok {
		return out
	}
	out := refview.SortTags(tags, order)
	cache.Store(tags, order, out)
	return out
}

// saveLocalBranchSort persists the order of the sidebar Branches section.
// The choice changes nothing but the display, so it is accepted while a
// write is in flight. The store rolls its own failed write back; a failure
// leaves the order unchanged and surfaces as a toast.
func (a *app) saveLocalBranchSort(order string) error {
	cur := a.store.Settings()
	cur.LocalBranchSort = order
	if err := a.store.SetSettings(cur); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveRemoteBranchSort persists the order of the sidebar Remotes section.
func (a *app) saveRemoteBranchSort(order string) error {
	cur := a.store.Settings()
	cur.RemoteBranchSort = order
	if err := a.store.SetSettings(cur); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveTagSort persists the order of the sidebar Tags section.
func (a *app) saveTagSort(order string) error {
	cur := a.store.Settings()
	cur.TagSort = order
	if err := a.store.SetSettings(cur); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// sortRefMenuItems adds the sort order block of a section header menu,
// behind a separator: a disabled heading, then one checkable item per
// order. The current order carries the check mark. Sorting only changes
// the display, so the items stay enabled while a write is in flight; they
// disable only without a store to save the choice into.
func (a *app) sortRefMenuItems(m *ui.Menu, heading string, choices []refview.SortChoice, current string, save func(string) error) {
	m.Separator()
	m.Item(heading).Disabled(true)
	disabled := a.store == nil
	for _, choice := range choices {
		if m.Item(choice.Label).Checked(current == choice.Value).Disabled(disabled).Chosen() {
			_ = save(choice.Value)
		}
	}
}

// branchesSortMenuItems is the Sort Branches block of the Branches section
// header menu.
func (a *app) branchesSortMenuItems(m *ui.Menu) {
	a.sortRefMenuItems(m, "Sort Branches:", refview.LocalBranchSortChoices, a.localBranchSort(), a.saveLocalBranchSort)
}

// remotesSortMenuItems is the Sort Branches block of the Remotes section
// header menu.
func (a *app) remotesSortMenuItems(m *ui.Menu) {
	a.sortRefMenuItems(m, "Sort Branches:", refview.RemoteBranchSortChoices, a.remoteBranchSort(), a.saveRemoteBranchSort)
}

// tagsSortMenuItems is the Sort Tags block of the Tags section header menu.
func (a *app) tagsSortMenuItems(m *ui.Menu) {
	a.sortRefMenuItems(m, "Sort Tags:", refview.TagSortChoices, a.tagSort(), a.saveTagSort)
}
