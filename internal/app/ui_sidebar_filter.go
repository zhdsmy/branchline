package app

// The sidebar filter. The box between the repository switcher and the
// sidebar's row list narrows the Branches, Remotes, Tags and Stashes
// sections to the references and stashes whose shown name holds the typed
// text: case-insensitive, surrounding space ignored, a plain substring —
// local branches and tags by their full name, remote-tracking branches by
// their name with the remote, stashes by the text their row shows.
//
// While the box holds text the three reference sections flatten: no folder
// rows, the matching references at the section's top depth in their usual
// sorted order, each row showing its full name instead of the last slash
// segment. A remote with no matching branch loses its row; a section with
// no matches at all says so where its empty placeholder stood. The entry
// rows — New Branch, New Remote, Push All Tags, Save Stash — stay exactly
// where they were. Folders neither collapse nor remember anything under
// the filter: clearing the box brings the tree back exactly as it was.
//
// The text lives in the repository-scoped refsState, so switching
// repositories starts with an empty box, and it is never written to the
// settings: a filter is a momentary lens, not a view preference. The
// normalized text is an input of the cached row table, so a frame of an
// unchanged filter rebuilds nothing, and the selection prunes exactly when
// the normalized text changes: the rows a filter hides are never selected.

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/refview"
)

// sidebarFilterRow renders the filter box between the repository switcher
// and the sidebar's row list: a full-width input whose text the reference
// and stash sections filter by, with a Clear button while it holds any
// text. With no repository open there is nothing to filter, so the row is
// hidden entirely. The input is an ordinary stop of the keyboard's focus
// order, exactly as the filter box of the Changes page is: Tab reaches it
// from the repository switcher and moves on into the list's rows.
func (a *app) sidebarFilterRow(c *ui.Context) {
	if !a.session.HasRepo() {
		return
	}
	st := &a.refsView
	ui.Row(c.Key("sidebar-filter")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c.Key("sidebar-filter-input"), &st.sidebarFilter).
			Grow(1).
			Placeholder("Filter").
			Label("Filter Sidebar")
		if st.sidebarFilter != "" {
			if ui.Button(c.Key("sidebar-filter-clear"), "Clear").Label("Clear Sidebar Filter").FontSize(11).Padding(2, 6).Clicked() {
				st.sidebarFilter = ""
			}
		}
	})
}

// sidebarFilterMatch reports whether name, already the matching form of a
// reference's or stash row's text, stays in the list under the normalized
// filter: a case-insensitive substring, where an empty filter keeps
// everything. The caller lowercases the name once per row; the filter is
// normalized once per frame.
func sidebarFilterMatch(lowerName, filter string) bool {
	return filter == "" || strings.Contains(lowerName, filter)
}

// sidebarRefFilterName is the lowercased matching form of one reference
// row's name: the full name of a local branch or tag, the remote-included
// short name of a remote-tracking branch.
func sidebarRefFilterName(kind refview.RefKind, name string) string {
	if kind == refview.RefRemoteBranch {
		name = strings.TrimPrefix(name, "refs/remotes/")
	}
	return strings.ToLower(name)
}

// sidebarFilterRefs is sorted reduced to the references the normalized
// filter keeps, in their original order, matched by the case-folded name
// name gives: the full name of a local branch or tag, the remote-included
// short name of a remote-tracking branch. The one loop serves the three
// reference sections of the filtered sidebar alike.
func sidebarFilterRefs[T any](sorted []T, name func(T) string, filter string) []T {
	var kept []T
	for _, ref := range sorted {
		if sidebarFilterMatch(strings.ToLower(name(ref)), filter) {
			kept = append(kept, ref)
		}
	}
	return kept
}

// sidebarStashFilterText is the matching form of one stash row's text:
// exactly the message or fallback name the row shows, lowercased.
func sidebarStashFilterText(s git.Stash) string {
	return strings.ToLower(stashDisplayMessage(s.Message, s.Name))
}

// pruneSidebarFilterSelection drops the selection rows a changed filter
// hides. It runs only when the normalized filter text moved on since the
// last frame: what the user can see of the selection changes exactly then —
// keystrokes that normalize to the same text, repository reloads, section
// collapses and folder toggles never move it — so the selection walks its
// keys once per filter change instead of once per frame. The pick version
// steps only when something actually left the selection, so a filter
// matching everything selected rebuilds the row table for the text alone.
//
// A pick whose name holds the filter stays, whether its section or folder
// shows or not: collapsing sections hides rows without touching the
// selection, and the filter inherits that exactly. Everything else leaves,
// the anchor included, so a range click after filtering never reaches a
// hidden row. The selected stash clears when its row's text no longer
// matches, exactly as it does when the stash itself disappears.
//
// Clearing the box is the one change that hides rows without filtering
// them: the flat list had no folders, so a reference picked there can sit
// inside a folder the tree brings back collapsed. The clear re-applies the
// collapse of every remembered folder to the selection, exactly as
// collapsing that folder itself would have.
func (a *app) pruneSidebarFilterSelection(stashes []git.Stash, filter string) {
	st := &a.refsView
	if st.sidebarFilterNorm == filter {
		return
	}
	st.sidebarFilterNorm = filter
	if filter == "" {
		for id, closed := range st.sidebarClosed {
			if closed {
				a.pruneSidebarFolderPicks(id)
			}
		}
		return
	}
	changed := false
	if st.pickAnchor.Name != "" && !sidebarFilterMatch(sidebarRefFilterName(st.pickAnchor.Kind, st.pickAnchor.Name), filter) {
		st.pickAnchor = refview.PickKey{}
		changed = true
	}
	for key := range st.pick {
		if !sidebarFilterMatch(sidebarRefFilterName(key.Kind, key.Name), filter) {
			delete(st.pick, key)
			changed = true
		}
	}
	if changed {
		st.pickVersion++
	}
	if selected := a.stashUI().selectedKey; selected != "" {
		for _, s := range stashes {
			if stashRowKey(s) == selected && !sidebarFilterMatch(sidebarStashFilterText(s), filter) {
				a.stashUI().selectedKey = ""
				break
			}
		}
	}
}
