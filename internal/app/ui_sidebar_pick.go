package app

// Sidebar multi-selection of references. The selection model keys every
// pickable row by its reference kind and name: local branches by their short
// name, remote branches by their full reference name so same-named branches
// of different remotes — or a branch layout whose slashes cut both ways —
// never collide, and tags by their name. The selection holds rows of one
// kind at a time: clicking a row of another kind, with or without modifier
// keys, acts as a plain click and the selection restarts from that row.
// Clicking a row selects it alone, Cmd-click adds the row or takes it out,
// Shift-click selects the range from the anchor row to the clicked one in
// the order the sidebar shows the rows — remote branches may span remotes —
// and a right click on a row outside the selection narrows the selection to
// that row before its menu opens.

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/refview"
)

// clickSidebarRef applies one click on a reference row to the selection. A
// click on a row of a different kind than the selection belongs to acts as a
// plain click whatever modifiers it carried: the selection holds rows of one
// kind at a time, so it restarts from this row. Otherwise a plain click
// selects only this row and makes it the anchor; Cmd-click toggles this row
// and becomes the anchor, seeding the anchor into an empty selection first;
// Shift-click selects the range from the anchor row to this one along the
// keys in the order the sidebar shows the rows. A Shift-click whose anchor
// is no longer in the shown list — a row a refresh dropped, or no click ever
// landed — acts as a plain click.
//
// orderedKeys builds the rows' keys in display order; it runs only for a
// Shift-click with a live anchor, so painting never builds the list, and a
// plain or Cmd-click never pays for it either. Every path changes the
// selection or the anchor, so the pick version steps once per click,
// invalidating the sidebar's cached row list and pick counts.
func (a *app) clickSidebarRef(key refview.PickKey, mods ui.Modifiers, orderedKeys func() []refview.PickKey) {
	st := &a.refsView
	defer func() { st.pickVersion++ }()
	if st.pick == nil {
		st.pick = map[refview.PickKey]bool{}
	}
	if kind, ok := refview.PickKindOf(st.pick, st.pickAnchor); ok && kind != key.Kind {
		// Rows of one kind at a time: the click restarts the selection here,
		// exactly as a plain click.
		mods = 0
	}
	switch {
	case mods&ui.Shift != 0 && st.pickAnchor.Name != "":
		keys := orderedKeys()
		from, to := -1, -1
		for i, k := range keys {
			if k == st.pickAnchor {
				from = i
			}
			if k == key {
				to = i
			}
		}
		if from < 0 || to < 0 {
			st.pick = map[refview.PickKey]bool{key: true}
			st.pickAnchor = key
			return
		}
		if from > to {
			from, to = to, from
		}
		st.pick = map[refview.PickKey]bool{}
		for _, k := range keys[from : to+1] {
			st.pick[k] = true
		}
	case mods&ui.Cmd != 0:
		if len(st.pick) == 0 && st.pickAnchor.Name != "" && st.pickAnchor != key {
			// Nothing is selected — every row was toggled back out — so the
			// anchor the range clicks still start from joins first, as it
			// would have been had the rows never left the selection.
			st.pick[st.pickAnchor] = true
		}
		if st.pick[key] {
			delete(st.pick, key)
		} else {
			st.pick[key] = true
		}
		st.pickAnchor = key
	default:
		st.pick = map[refview.PickKey]bool{key: true}
		st.pickAnchor = key
	}
}

// clickSidebarBranch applies one click on a local branch row: the range keys
// of a Shift-click follow ordered, the branches in the order the sidebar
// shows them.
func (a *app) clickSidebarBranch(name string, mods ui.Modifiers, ordered []git.Branch) {
	a.clickSidebarRef(refview.LocalBranchPickKey(name), mods, func() []refview.PickKey {
		keys := make([]refview.PickKey, 0, len(ordered))
		for _, br := range ordered {
			keys = append(keys, refview.LocalBranchPickKey(br.Name))
		}
		return keys
	})
}

// clickSidebarRemoteBranch applies one click on a remote-tracking branch
// row: the range keys of a Shift-click follow ordered, the visible
// remote-tracking branches in the order the sidebar shows them — remote by
// remote, each remote's branches in the folder-expanded order — so a range
// may span remotes and never covers a row a collapsed folder hides.
func (a *app) clickSidebarRemoteBranch(rb git.Branch, mods ui.Modifiers, ordered []git.Branch) {
	a.clickSidebarRef(refview.RemoteBranchPickKey(rb.FullName), mods, func() []refview.PickKey {
		keys := make([]refview.PickKey, 0, len(ordered))
		for _, b := range ordered {
			keys = append(keys, refview.RemoteBranchPickKey(b.FullName))
		}
		return keys
	})
}

// clickSidebarTag applies one click on a tag row: the range keys of a
// Shift-click follow sorted, the tags in the order the sidebar shows them.
func (a *app) clickSidebarTag(name string, mods ui.Modifiers, sorted []git.Tag) {
	a.clickSidebarRef(refview.TagPickKey(name), mods, func() []refview.PickKey {
		keys := make([]refview.PickKey, 0, len(sorted))
		for _, tag := range sorted {
			keys = append(keys, refview.TagPickKey(tag.Name))
		}
		return keys
	})
}

// clearSidebarPick empties the selection, keeping the anchor where it is: a
// range click after the deselection still starts from the row the selection
// last centered on, exactly as it does after rows are toggled out one by
// one.
func (a *app) clearSidebarPick() {
	a.refsView.pick = map[refview.PickKey]bool{}
	a.refsView.pickVersion++
}

// selectOnlySidebarBranch narrows the selection to the one branch a right
// click landed on outside the selection: the menu then offered is the
// branch's own, exactly as if the row had been clicked first.
func (a *app) selectOnlySidebarBranch(name string) {
	a.selectOnlySidebarRef(refview.LocalBranchPickKey(name))
}

// selectOnlySidebarRef narrows the selection to the one row a right click
// landed on outside the selection: the menu then offered is the row's own,
// exactly as if the row had been clicked first.
func (a *app) selectOnlySidebarRef(key refview.PickKey) {
	a.refsView.pick = map[refview.PickKey]bool{key: true}
	a.refsView.pickAnchor = key
	a.refsView.pickVersion++
}
