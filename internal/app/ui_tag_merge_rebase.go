package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// tagMergeRebaseMenuItems adds the Merge and Rebase items to the context menu
// of one tag of the sidebar, between the push and the delete items.
//
// Both dialogs receive the tag's full reference name as the revision and the
// commit the tag names as the pinned object id. git.Tag.Hash is the peeled
// commit — the for-each-ref parse replaces an annotated tag's object id with
// the target commit — and the guards of the merge and the rebase resolve the
// revision with an explicit "^{commit}" peel before comparing, so the full
// reference and the peeled commit hash describe exactly the same object for
// lightweight and annotated tags alike. The full reference is unambiguous
// where the bare name is not: a branch may share the tag's name, and Git's
// resolution of a bare name prefers the tag only by accident of the tag
// sharing it — the user who picked the tag means the tag. The short name
// stays what the menu items and the dialogs show.
func (a *app) tagMergeRebaseMenuItems(m *ui.Menu, tag git.Tag) {
	snap := a.session.Snapshot()
	m.Separator()
	// Merging the commit HEAD already is changes nothing, so the Merge item
	// disables on the tag naming it, exactly as the commit entry does —
	// besides the shared write, operation and unborn-repository conditions.
	mergeLabel := "Merge into " + mergeIntoLabel(snap.Status.Branch) + "…"
	mergeDisabled := a.session.Busy() || snap.Status.State != "" || snap.Status.Head == "" || tag.Hash == snap.Status.Head
	if m.Item(mergeLabel).Disabled(mergeDisabled).Chosen() {
		a.openMergeDialog("refs/tags/"+tag.Name, tag.Name, tag.Hash)
	}
	// Rebasing onto the commit HEAD already is can never apply, and a rebase
	// needs a branch to move, so a detached HEAD disables the item the same
	// way the branch and commit entries do.
	current := rebaseCurrentLabel(snap.Status.Branch)
	rebaseLabel := "Rebase on '" + tag.Name + "'…"
	if current != "" {
		rebaseLabel = "Rebase " + current + " on '" + tag.Name + "'…"
	}
	rebaseDisabled := a.session.Busy() || snap.Status.State != "" || snap.Status.Head == "" || snap.Status.Branch == "" || tag.Hash == snap.Status.Head
	if m.Item(rebaseLabel).Disabled(rebaseDisabled).Chosen() {
		a.openRebaseModal("refs/tags/"+tag.Name, tag.Name, tag.Hash)
	}
}
