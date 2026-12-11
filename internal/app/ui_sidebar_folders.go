package app

// Sidebar reference folders. References whose names hold slashes — feature/ui/menu,
// v1/rc1, the part of a remote-tracking branch after its remote — group into
// folder rows, one row per name segment: feature/ui/menu shows as the folders
// feature and ui with the branch menu inside. A folder with a single child is
// never merged into one row. Folder rows stand where their first member sorts
// in the section's order — the order the Sort Branches and Sort Tags menus
// already give the flat list, folder-grouping choices included — and the
// references inside a folder keep exactly that order, so choosing any of the
// sort orders reorders the tree exactly as it reordered the flat list.
//
// Folders start expanded; collapsing one remembers it in the repository's
// SidebarClosed settings list by the folder's stable ID — branches:feature/ui,
// remotes:origin:feature, tags:v1 — and the collapse of the four sections
// remembers in SidebarSections. Both are per repository: opening or switching
// repositories reads them back, so a folder collapsed in one repository shows
// expanded under the same name in another until it is collapsed there too.
//
// Collapsing a folder — or one of its ancestor folders — deselects the
// references inside it, because the sidebar's selection only ever holds
// rows the user can see; collapsing a whole section hides its rows without
// touching the selection, exactly as it always did. Range clicks select
// along the rows as shown, so a hidden row can never join a range either.

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/refview"
)

// sidebarFolderIndent is how many points one folder level indents the rows
// under it.
const sidebarFolderIndent = 12

// fallbackFolder is the original geometric folder glyph used on systems
// without SF Symbols, stroked like the other fallback icons.
var fallbackFolder = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2 4.5v7a1 1 0 0 0 1 1h10a1 1 0 0 0 1-1V6a1 1 0 0 0-1-1H8L6.8 3.5H3a1 1 0 0 0-1 1z"/></svg>`)

// sidebarFolderRow is one folder row of the sidebar: a chevron like the
// section headers', a folder icon, the folder's segment as its only text,
// and the count of the references inside it, subfolders included. The
// accessible name is the folder's full path — remotes included for the
// folders of a remote — so it never collides with a same-named folder of
// another scope or remote, and the expanded state reads to assistive
// technology exactly as the section headers' does. Clicking toggles the
// folder and remembers the choice in the repository's settings.
func (a *app) sidebarFolderRow(c *ui.Context, entry sidebarRowEntry) {
	p := a.pal
	open := entry.folderOpen
	row := ui.ButtonBase(c.Key("foldbtn-"+entry.folderID)).
		Height(24).
		Padding(0, 10, 0, entry.padLeft).
		Gap(5).
		Radius(6).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Focusable().
		Label(entry.folderPath).
		Tooltip(entry.folderPath).
		Expanded(open).
		FocusRing(false)
	if row.Hovered() {
		row.Background(p.hover)
	}
	iconName, fb := "chevron.down", fallbackDown
	if !open {
		iconName, fb = "chevron.right", fallbackFwd
	}
	row.Children(func() {
		symbolIcon(c, iconName, fb, 9, p.faint)
		symbolIcon(c, "folder", fallbackFolder, 12, p.faint)
		ui.Text(c, entry.folderSeg).FontSize(12).TextColor(p.muted).SingleLine().Shrink(1).MinWidth(0)
		ui.Spacer(c)
		ui.Text(c, fmt.Sprint(entry.count)).FontSize(11).TextColor(p.faint).SingleLine()
	})
	if row.Clicked() {
		a.toggleSidebarFolder(entry.folderID)
	}
}

// toggleSidebarFolder flips one folder's collapse, remembers the choice in
// the repository's SidebarClosed settings, and drops the references inside
// the folder from the selection when it collapses: a hidden row is never
// selected. The view changes either way — a failed write surfaces as the
// settings toast while the folder stays as the user chose for this opening —
// and only a toggle writes, never a read.
func (a *app) toggleSidebarFolder(id string) {
	st := &a.refsView
	if st.sidebarClosed == nil {
		st.sidebarClosed = map[string]bool{}
	}
	collapsed := !st.sidebarClosed[id]
	if collapsed {
		st.sidebarClosed[id] = true
		a.pruneSidebarFolderPicks(id)
	} else {
		delete(st.sidebarClosed, id)
	}
	st.sidebarClosedRev++
	a.saveSidebarClosed()
}

// pruneSidebarFolderPicks drops the selection keys of the references inside
// the collapsing folder id — the folder's own rows and every nested
// folder's, which share its path prefix — and the anchor when it names one
// of them, so a range click after the collapse starts fresh instead of
// reaching hidden rows. The pick version steps only when something actually
// left the selection.
func (a *app) pruneSidebarFolderPicks(id string) {
	scope, remote, path := refview.FolderIDOf(id)
	if path == "" {
		return
	}
	var kind refview.RefKind
	var base string
	switch scope {
	case "branches":
		kind = refview.RefLocalBranch
		base = path + "/"
	case "tags":
		kind = refview.RefTag
		base = path + "/"
	case "remotes":
		kind = refview.RefRemoteBranch
		base = "refs/remotes/" + remote + "/" + path + "/"
	default:
		return
	}
	st := &a.refsView
	changed := false
	if st.pickAnchor.Kind == kind && strings.HasPrefix(st.pickAnchor.Name, base) {
		st.pickAnchor = refview.PickKey{}
		changed = true
	}
	for key := range st.pick {
		if key.Kind == kind && strings.HasPrefix(key.Name, base) {
			delete(st.pick, key)
			changed = true
		}
	}
	if changed {
		st.pickVersion++
	}
}

// sidebarSectionKind identifies one collapsible sidebar section.
type sidebarSectionKind int

const (
	sidebarSectionBranches sidebarSectionKind = iota
	sidebarSectionRemotes
	sidebarSectionTags
	sidebarSectionStashes
	sidebarSectionWorktrees
	sidebarSectionSubmodules
	sidebarSectionPullRequests
)

// sidebarSectionToggled runs after the user flipped a section's collapse:
// the new state saves into the repository's SidebarSections. The selection
// is untouched — collapsing a section hides rows without changing what is
// selected, exactly as it always did; only collapsing a folder or one of
// its ancestors deselects the references inside it.
func (a *app) sidebarSectionToggled(section sidebarSectionKind, collapsed bool) {
	a.saveSidebarSectionCollapsed(section, collapsed)
}

// sidebarCollapsedFromSettings reads one section's collapse out of the
// repository settings: a saved pointer holds the expanded state, so a
// missing one keeps the original default — expanded.
func sidebarCollapsedFromSettings(saved *bool) bool {
	return saved != nil && !*saved
}

// loadSidebarRefSettings reads the repository's sidebar settings into the
// view state once per repository opening: the collapsed folders of
// SidebarClosed and the section collapse of SidebarSections, stashes
// included. It runs on the UI thread from the sidebar row table's input
// gathering, after the repository-generation reset, so the state of one
// repository never leaks into another. A store without the repository — or
// no store at all — reads as the defaults, everything expanded.
func (a *app) loadSidebarRefSettings() {
	st := &a.refsView
	if st.sidebarClosedLoaded {
		return
	}
	st.sidebarClosedLoaded = true
	st.sidebarClosed = map[string]bool{}
	st.sidebarPinned = map[string]bool{}
	st.sidebarHidden = map[string]bool{}
	a.branchesCollapsed = false
	a.remotesCollapsed = false
	a.tagsCollapsed = false
	a.stashUI().collapsed = false
	worktreeUI(a).collapsed = false
	submoduleUI(a).collapsed = false
	pullRequestsUI(a).collapsed = false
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
	for _, folder := range meta.Local.SidebarClosed {
		st.sidebarClosed[folder] = true
	}
	for _, name := range meta.Local.PinnedRefs {
		st.sidebarPinned[name] = true
	}
	for _, name := range meta.Local.HiddenRefs {
		st.sidebarHidden[name] = true
	}
	sections := meta.Local.SidebarSections
	a.branchesCollapsed = sidebarCollapsedFromSettings(sections.Branches)
	a.remotesCollapsed = sidebarCollapsedFromSettings(sections.Remotes)
	a.tagsCollapsed = sidebarCollapsedFromSettings(sections.Tags)
	a.stashUI().collapsed = sidebarCollapsedFromSettings(sections.Stashes)
	worktreeUI(a).collapsed = sidebarCollapsedFromSettings(sections.Worktrees)
	submoduleUI(a).collapsed = sidebarCollapsedFromSettings(sections.Submodules)
	pullRequestsUI(a).collapsed = sidebarCollapsedFromSettings(sections.PullRequests)
}

// saveSidebarClosed writes the collapsed folder IDs into the repository's
// SidebarClosed settings, preserving every other setting. A failed write
// surfaces as the settings toast while the view keeps the user's choice for
// this opening, exactly as the other sidebar settings do.
func (a *app) saveSidebarClosed() {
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
	closed := make([]string, 0, len(a.refsView.sidebarClosed))
	for folder := range a.refsView.sidebarClosed {
		closed = append(closed, folder)
	}
	slices.Sort(closed)
	local := meta.Local
	local.SidebarClosed = closed
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// saveSidebarSectionCollapsed writes one section's collapse into the
// repository's SidebarSections as its expanded state, preserving the other
// sections and settings. A failed write surfaces as the settings toast while
// the section stays as the user chose for this opening.
func (a *app) saveSidebarSectionCollapsed(section sidebarSectionKind, collapsed bool) {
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
	expanded := !collapsed
	local := meta.Local
	switch section {
	case sidebarSectionBranches:
		local.SidebarSections.Branches = &expanded
	case sidebarSectionRemotes:
		local.SidebarSections.Remotes = &expanded
	case sidebarSectionTags:
		local.SidebarSections.Tags = &expanded
	case sidebarSectionStashes:
		local.SidebarSections.Stashes = &expanded
	case sidebarSectionWorktrees:
		local.SidebarSections.Worktrees = &expanded
	case sidebarSectionSubmodules:
		local.SidebarSections.Submodules = &expanded
	case sidebarSectionPullRequests:
		local.SidebarSections.PullRequests = &expanded
	}
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}
