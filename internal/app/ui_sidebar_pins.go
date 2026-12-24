package app

// Pinned and hidden references of the sidebar. Both are per repository,
// stored in the repository's own settings by the full reference name —
// refs/heads/<name> or refs/tags/<name> — exactly as the collapsed folders
// are. A pinned local branch or tag stands at the head of its section,
// ahead of the folders and the unpinned rows, shows its whole name, and
// carries a pin marker after the name; the pinned rows of one section keep
// the order the section's sort setting gives them. A hidden reference
// leaves the sidebar — and its filtered results — until the section
// header's Show Hidden choice reveals it for this opening, drawn faint
// with an eye-slash marker; the checked-out branch is never hidden away,
// it only keeps the marker. Everything is a view choice, so nothing of it
// touches the repository itself, and a pin or hide surviving the deletion
// or renaming of its reference simply shows nothing, exactly as a folder
// collapse of a folder that no longer exists does.

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
	"github.com/zhdsmy/branchline/internal/refview"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// fallbackPin is the diagonal pushpin glyph used on systems without SF
// Symbols, matching the tilted silhouette of pin.fill: a flat cap, tapered
// neck, wide collar flange, and sharp diagonal needle.
var fallbackPin = mustSVG(`<svg viewBox="0 0 16 16" fill="currentColor" stroke="none"><path d="M9.8 2.0L14.0 6.2L13.0 7.2L12.3 6.5L9.8 9.0L11.0 10.2L9.9 11.3L4.7 6.1L5.8 5.0L7.0 6.2L9.5 3.7L8.8 3.0Z"/><path d="M7.3 8.7L2.5 13.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>`)

// fallbackEyeSlash is the geometric hidden glyph used on systems without
// SF Symbols: an eye with a slash through it, stroked like the other
// fallback icons.
var fallbackEyeSlash = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 8s2.2-3.5 5.5-3.5S13.5 8 13.5 8 11.3 11.5 8 11.5 2.5 8 2.5 8z"/><circle cx="8" cy="8" r="1.7"/><path d="M12.8 3.5l-9.5 9"/></svg>`)

// sidebarRefShown reports whether a row whose reference is marked hidden
// enters the row table at all: hidden rows show only under the section's
// Show Hidden choice or as the checked-out branch — hiding never makes the
// current branch disappear, it only keeps the hidden marker on it.
func sidebarRefShown(markedHidden bool, current bool, showHidden bool) bool {
	return !markedHidden || showHidden || current
}

// sidebarPinHideMenuItems adds the Pin or Unpin and Hide or Unhide items to
// a reference row's context menu. name is the full reference name —
// refs/heads/<name> or refs/tags/<name>; current is the checked-out mark of
// a branch, which Hide never applies to because hiding the current branch
// is never allowed. Both are view choices: they never disable while a
// write runs, and Unpin answers on a pinned row exactly as Pin does on an
// unpinned one. The choices are written to the repository's settings, and
// a failed write surfaces as the settings toast while the view keeps the
// user's choice for this opening, exactly as the collapsed folders do.
func (a *app) sidebarPinHideMenuItems(m *ui.Menu, key refview.PickKey, name string, current bool) {
	st := &a.refsView
	if st.sidebarPinned[name] {
		if m.Item("Unpin").Chosen() {
			a.toggleSidebarPin(name)
		}
	} else if m.Item("Pin").Chosen() {
		a.toggleSidebarPin(name)
	}
	if st.sidebarHidden[name] {
		if m.Item("Unhide").Chosen() {
			a.toggleSidebarHidden(key, name, current)
		}
	} else if m.Item("Hide").Disabled(current).Chosen() {
		a.toggleSidebarHidden(key, name, current)
	}
}

// toggleSidebarPin flips the pin of one reference, steps the pin revision
// so the cached row table rebuilds, and saves the choice. Pinned rows are
// always visible, so the selection never prunes for a pin.
func (a *app) toggleSidebarPin(name string) {
	st := &a.refsView
	if st.sidebarPinned == nil {
		st.sidebarPinned = map[string]bool{}
	}
	if st.sidebarPinned[name] {
		delete(st.sidebarPinned, name)
	} else {
		st.sidebarPinned[name] = true
	}
	st.sidebarPinsRev++
	a.saveSidebarPinnedHidden()
}

// toggleSidebarHidden flips the hide of one reference. A row leaving the
// sidebar is never selected: hiding it while the section does not reveal
// hidden rows drops it from the selection, as collapsing its folder does.
func (a *app) toggleSidebarHidden(key refview.PickKey, name string, current bool) {
	st := &a.refsView
	if st.sidebarHidden == nil {
		st.sidebarHidden = map[string]bool{}
	}
	if st.sidebarHidden[name] {
		delete(st.sidebarHidden, name)
	} else {
		st.sidebarHidden[name] = true
		if !st.showHiddenFor(key.Kind) && !current {
			a.dropSidebarRefPick(key)
		}
	}
	st.sidebarPinsRev++
	a.saveSidebarPinnedHidden()
}

// showHiddenFor reports whether the section of the reference kind currently
// reveals its hidden rows: the transient Show Hidden choice of this
// opening.
func (st *refsState) showHiddenFor(kind refview.RefKind) bool {
	if kind == refview.RefTag {
		return st.showHiddenTags
	}
	return st.showHiddenBranches
}

// dropSidebarRefPick removes one reference from the selection, the anchor
// included, stepping the pick version only when something actually left.
func (a *app) dropSidebarRefPick(key refview.PickKey) {
	st := &a.refsView
	changed := false
	if st.pick[key] {
		delete(st.pick, key)
		changed = true
	}
	if st.pickAnchor == key {
		st.pickAnchor = refview.PickKey{}
		changed = true
	}
	if changed {
		st.pickVersion++
	}
}

// setSidebarShowHidden flips the transient Show Hidden choice of one
// section. Unchecking hides the hidden rows again, so the ones now leaving
// the sidebar drop out of the selection — except the checked-out branch,
// which never leaves.
func (a *app) setSidebarShowHidden(kind refview.RefKind, on bool) {
	st := &a.refsView
	if kind == refview.RefTag {
		if st.showHiddenTags == on {
			return
		}
		st.showHiddenTags = on
	} else {
		if st.showHiddenBranches == on {
			return
		}
		st.showHiddenBranches = on
	}
	if !on {
		a.pruneSidebarHiddenPicks(kind)
	}
	st.sidebarPinsRev++
}

// pruneSidebarHiddenPicks drops the selection keys of the hidden
// references of one section — the rows going invisible now — except the
// checked-out branch, whose row stays.
func (a *app) pruneSidebarHiddenPicks(kind refview.RefKind) {
	st := &a.refsView
	current := ""
	if kind == refview.RefLocalBranch {
		current = a.session.Snapshot().Status.Branch
	}
	changed := false
	for key := range st.pick {
		if key.Kind != kind {
			continue
		}
		full := "refs/heads/" + key.Name
		if kind == refview.RefTag {
			full = "refs/tags/" + key.Name
		}
		if st.sidebarHidden[full] && key.Name != current {
			delete(st.pick, key)
			changed = true
		}
	}
	if st.pickAnchor.Kind == kind {
		full := "refs/heads/" + st.pickAnchor.Name
		if kind == refview.RefTag {
			full = "refs/tags/" + st.pickAnchor.Name
		}
		if st.sidebarHidden[full] && st.pickAnchor.Name != current {
			st.pickAnchor = refview.PickKey{}
			changed = true
		}
	}
	if changed {
		st.pickVersion++
	}
}

// hiddenRefCount counts the hidden references of one section that exist in
// the snapshot — the number the section header's Show Hidden item carries.
// A hidden name whose reference is gone counts for nothing: revealing it
// would show no row.
func hiddenRefCount(hidden map[string]bool, prefix string, existing func(name string) bool) int {
	n := 0
	for name := range hidden {
		if rest, ok := strings.CutPrefix(name, prefix); ok && existing(rest) {
			n++
		}
	}
	return n
}

// mergedBranchesTarget is the branch the merged-branch deletion reads
// against: the repository's MainBranch setting when a branch of that name
// exists locally, main otherwise, master when there is no main, and empty
// when none of them is a local branch — the menu item disables then,
// because the question merged into what would have no answer.
func mergedBranchesTarget(local store.RepoSettings, branches []git.Branch) string {
	have := map[string]bool{}
	for _, br := range branches {
		have[br.Name] = true
	}
	if mb := strings.TrimSpace(local.MainBranch); mb != "" && have[mb] {
		return mb
	}
	if have["main"] {
		return "main"
	}
	if have["master"] {
		return "master"
	}
	return ""
}

// mergedBranchesDeleteMenuItem is the merged-branch deletion entry of the
// Branches section header menu, right behind New Branch: the branches
// merged into the target, deleted through the shared batch dialog. It
// disables when no target exists, while a write runs, and while an
// operation is in progress — the batch deletion itself refuses those too,
// so the item never opens a dialog that can only fail.
func (a *app) mergedBranchesDeleteMenuItem(m *ui.Menu) {
	snap := a.session.Snapshot()
	target := mergedBranchesTarget(repoLocalSettings(a), snap.Refs.Branches)
	disabled := target == "" || !a.session.HasRepo() || a.session.Busy() || snap.Status.State != ""
	label := "Delete Branches Merged…"
	if target != "" {
		label = "Delete Branches Merged into " + target + "…"
	}
	if m.Item(label).Disabled(disabled).Chosen() {
		a.openMergedBranchesDelete(target)
	}
}

// openMergedBranchesDelete reads the branches merged into target in the
// background — a read only, superseded by another choice and dropped with
// the repository generation — and opens the batch deletion dialog over
// exactly the ones the snapshot agrees with: in the merged list, at the
// commit the read still reports, never the target itself, never a branch
// checked out here or in another worktree — git refuses to delete those —
// and never a pinned branch, hidden ones included. An empty remainder
// answers with the toast instead of opening an empty dialog, and a failed
// read surfaces as the error's own text.
func (a *app) openMergedBranchesDelete(target string) {
	session.Read(a.session, "sidebar-merged-branches", func(r *git.Repo) ([]git.MergedBranch, error) {
		return r.MergedBranches(target)
	}, func(list []git.MergedBranch, err error) {
		if err != nil {
			a.toast = git.RedactText(err.Error())
			return
		}
		merged := make(map[string]string, len(list))
		for _, mb := range list {
			merged[mb.Name] = mb.Hash
		}
		st := &a.refsView
		snap := a.session.Snapshot()
		var branches []git.Branch
		for _, br := range snap.Refs.Branches {
			hash, ok := merged[br.Name]
			if !ok || hash != br.Hash {
				continue
			}
			if br.Name == target || br.Current || ops.BranchCheckedOutInWorktree(snap.Worktrees, br.Name) {
				continue
			}
			if st.sidebarPinned[br.FullName] {
				continue
			}
			branches = append(branches, br)
		}
		if len(branches) == 0 {
			a.toast = "No other branches are merged into " + target + "."
			return
		}
		a.openBatchDeleteDialog(branches)
	})
}

// saveSidebarPinnedHidden writes the pinned and hidden reference names into
// the repository's settings as sorted, deduplicated lists, preserving every
// other setting. A failed write surfaces as the settings toast while the
// view keeps the user's choice for this opening, exactly as the other
// sidebar settings do.
func (a *app) saveSidebarPinnedHidden() {
	if a.store == nil || !a.session.HasRepo() {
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
	local := meta.Local
	local.PinnedRefs = sortedRefNames(a.refsView.sidebarPinned)
	local.HiddenRefs = sortedRefNames(a.refsView.sidebarHidden)
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// sortedRefNames is the sorted list of the reference names of a set map,
// empty when the set is.
func sortedRefNames(set map[string]bool) []string {
	var out []string
	for name := range set {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// sidebarMarkerIcon draws one of the row markers the pin and hide choices
// add after a reference row's name: a small box reading its meaning to
// assistive technology and on hover, the symbol inside it.
func sidebarMarkerIcon(c *ui.Context, sfName string, fallback *ui.SVG, label string, color ui.Color) {
	size := float32(10)
	if sfName == "pin.fill" {
		size = 11
	}
	ui.Box(c).Size(13, 13).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
		Role(ui.RoleImage).Label(label).Tooltip(label).
		Children(func() {
			symbolIcon(c, sfName, fallback, size, color)
		})
}
