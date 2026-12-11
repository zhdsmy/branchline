package app

// The sidebar's virtual row list. Everything the sidebar scroll area shows
// — the navigation rows, the section headers, the entry rows, and the
// reference and stash rows of the Branches, Remotes, Tags and Stashes
// sections — is one flat table of rows, drawn by a ui.List that builds only
// the rows in view. The table, the folder grouping of the references, the
// grouping of the remote-tracking branches by their remote, and the
// multi-select counts are derived state: they are rebuilt only when one of
// the inputs they are read from changes, so a frame of an unchanged
// repository walks no reference at all.
//
// The inputs of a rebuild are: the sorted reference slices (by backing
// identity, the way the sort caches key themselves), the snapshot's remotes
// and stash slices, the collapse flags of the sections, the revision of the
// collapsed folder set, whether a repository is open, the selection's
// version and length, and the selected stash row. The dialogs of the
// sidebar never enter the list: refsSidebar and stashSidebar mount them
// outside it, as they always did.

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/changesview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/github"
	"github.com/zhdsmy/branchline/internal/refview"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// sidebarRowKind is the class of one row of the sidebar's virtual list.
type sidebarRowKind int

const (
	sidebarRowNav sidebarRowKind = iota
	sidebarRowSpacer
	sidebarRowSection
	sidebarRowNewBranch
	sidebarRowNewRemote
	sidebarRowRemote
	sidebarRowFolder
	sidebarRowBranch
	sidebarRowRemoteBranch
	sidebarRowNewTag
	sidebarRowPushAllTags
	sidebarRowTag
	sidebarRowTagActions
	sidebarRowSaveStash
	sidebarRowStash
	sidebarRowStashActions
	sidebarRowWorktree
	sidebarRowSubmodule
	sidebarRowPullRequest
	sidebarRowPullRequestError
	sidebarRowPlaceholder
)

// sidebarRowEntry is one row of the sidebar's virtual list in display
// order: its key — the list's row identity, stable across the rebuilds rows
// above it shift — and the data its kind draws from. Rows of one kind read
// only the fields of their kind.
type sidebarRowEntry struct {
	kind sidebarRowKind
	key  string

	// Navigation rows.
	label    string
	sfName   string
	fallback *ui.SVG
	target   route

	// Section headers: title and count as shown, collapsed the flag the
	// header toggles, menu the header's context menu — nil for Stashes,
	// which has none — and toggled the callback the header runs after the
	// flip, which remembers the choice in the repository's settings.
	title     string
	count     int
	collapsed *bool
	menu      func(*ui.Menu)
	toggled   func(collapsed bool)

	// Folder rows: the stable ID the collapse remembers, the full path the
	// row reads to assistive technology, the segment it shows, whether the
	// folder is open, and the number of references inside it. count is
	// shared with the section headers.
	folderID   string
	folderPath string
	folderSeg  string
	folderOpen bool

	// depth is the folder nesting of a folder or reference row — 0 at the
	// section's top level — and padLeft the row's left padding with that
	// nesting applied. padLeft is computed when the rows are built, where
	// the section's base indent is known.
	depth   int
	padLeft float32

	// Reference and stash rows.
	branch git.Branch
	remote string
	tag    git.Tag
	stash  git.Stash

	// The upstream marker of a local branch row, computed when the row
	// table is built so drawing only reads it: the count text and what it
	// tells on hover and to assistive technology, or — when the upstream is
	// gone — the icon's telling with trackGone set. A branch without a
	// marker carries empty strings throughout.
	trackText string
	trackTip  string
	trackGone bool

	// The pin and hide marks of a reference row, computed when the row
	// table is built so drawing only reads them: pinned rows stand at the
	// head of their section with the pin marker, hidden rows — the ones
	// the Show Hidden choice reveals, or the checked-out branch, the only
	// hidden rows that reach the table at all — carry the hidden marker.
	pinned bool
	hidden bool

	// Worktree rows: the checkout itself and whether it is the main one —
	// the first of the list git reports — which its Remove Worktree… menu
	// item needs.
	worktree     git.Worktree
	worktreeMain bool

	// Submodule rows: the submodule's path in the repository, the state
	// pieces the row shows — empty for a submodule in step, one whose read
	// failed, or one beyond the state read's limit — and whether the read
	// found it checked out, which the Open menu item's disabling needs.
	submodule     string
	subPieces     []string
	subCheckedOut bool

	// Pull request rows: the pull request, pointing into the section's
	// list, and its number as shown; label carries the accessible name and
	// text the tooltip. The error row reads its text from text as well.
	pr       *github.PullRequest
	prNumber string

	// fullName asks a reference row to show its whole name instead of
	// the last slash segment: the flat rows of the filtered sidebar have
	// no folders ahead of them to shorten against.
	fullName bool

	// Placeholder rows.
	text string
}

// sidebarRowCache is the cached row table of the sidebar's virtual list:
// the inputs the table was built from, so an unchanged frame answers with
// the rows as they are, and the derived state the rows read — the rows in
// display order, the sorted reference slices they were built from, the
// visible references of every section in display order, and the
// multi-select counts of the three reference kinds.
type sidebarRowCache struct {
	valid          bool
	localSorted    []git.Branch
	remoteSorted   []git.Branch
	tagSorted      []git.Tag
	remotes        []string
	stashes        []git.Stash
	worktrees      []git.Worktree
	submodules     []string
	subStateRev    uint64
	branchesColl   bool
	remotesColl    bool
	tagsColl       bool
	stashesColl    bool
	worktreesColl  bool
	submodulesColl bool
	prRev          uint64
	prColl         bool
	closedRev      uint64
	hasRepo        bool
	pickVersion    uint64
	pickLen        int
	stashSelKey    string
	pinsRev        uint64
	filter         string
	rows           []sidebarRowEntry
	localVisible   []git.Branch
	remoteVisible  []git.Branch
	tagVisible     []git.Tag
	localPicks     int
	remotePicks    int
	tagPicks       int
}

// sameSidebarInputs reports whether the cache was built from exactly these
// inputs: the sorted reference slices by backing identity — a hit of the
// sort caches returns the very slice the rebuild kept — the snapshot's
// remotes, stashes and worktrees, the collapse flags of the sections, the
// revision of the collapsed folder set, the repository's presence, the
// selection, the selected stash row, and the normalized filter text. The
// worktrees compare by backing identity exactly as the stashes do: a
// snapshot carrying a different list — a checkout added, removed, reordered
// or re-pointed, or the current mark moved — is never the list the rows
// were built from. Typing that changes only what normalization folds away —
// case, surrounding space — rebuilds nothing: the rows it produces are the
// rows already cached.
func (rc *sidebarRowCache) sameSidebarInputs(
	localSorted, remoteSorted []git.Branch, tagSorted []git.Tag,
	remotes []string, stashes []git.Stash, worktrees []git.Worktree, submodules []string, subStateRev uint64,
	branchesColl, remotesColl, tagsColl, stashesColl, worktreesColl, submodulesColl bool, prRev uint64, prColl bool, closedRev uint64, hasRepo bool,
	pickVersion uint64, pickLen int, stashSelKey string, pinsRev uint64, filter string,
) bool {
	return rc.valid &&
		sliceid.Same(rc.localSorted, localSorted) &&
		sliceid.Same(rc.remoteSorted, remoteSorted) &&
		sliceid.Same(rc.tagSorted, tagSorted) &&
		sliceid.Same(rc.remotes, remotes) &&
		sliceid.Same(rc.stashes, stashes) &&
		sliceid.Same(rc.worktrees, worktrees) &&
		sliceid.Same(rc.submodules, submodules) &&
		rc.subStateRev == subStateRev &&
		rc.branchesColl == branchesColl &&
		rc.remotesColl == remotesColl &&
		rc.tagsColl == tagsColl &&
		rc.stashesColl == stashesColl &&
		rc.worktreesColl == worktreesColl &&
		rc.submodulesColl == submodulesColl &&
		rc.prRev == prRev &&
		rc.prColl == prColl &&
		rc.closedRev == closedRev &&
		rc.hasRepo == hasRepo &&
		rc.pickVersion == pickVersion &&
		rc.pickLen == pickLen &&
		rc.stashSelKey == stashSelKey &&
		rc.pinsRev == pinsRev &&
		rc.filter == filter
}

// sidebarRows is the sidebar's row table, rebuilt when any of its inputs
// changed since the last rebuild and returned cached otherwise. It runs on
// every frame before the list builds — the reference view's generation
// reset already ran at the top of the sidebar, ahead of the filter box —
// so the stash generation reset, the sidebar settings load of a freshly
// opened repository, and the stash selection pruning happen even while
// every section is collapsed — the selection and dialog drafts of a
// switched-away repository never linger. A frame whose inputs are unchanged
// walks no reference at all: reading the sorted slices back out of the sort
// caches is their own one-entry lookup.
func (a *app) sidebarRows() []sidebarRowEntry {
	stash := a.stashUI()
	a.stashResetForRepoGen()
	worktrees := worktreeUI(a)
	a.tagsUI()
	a.loadSidebarRefSettings()

	refs := a.session.Snapshot().Refs
	stashes := a.session.Snapshot().Stashes
	wtList := a.session.Snapshot().Worktrees
	smList := a.session.Snapshot().Submodules
	localSorted := a.sortedLocalBranches(refs.Branches)
	remoteSorted := a.sortedRemoteBranches(refs.Remote)
	tagSorted := a.sortedTags(refs.Tags)

	// The submodule states read of the snapshot this frame shows starts
	// here, before the cache check: a hit must never skip it, and a miss
	// rebuilds against the states the read last published.
	a.submoduleStatesTick()
	a.pullRequestsTick()

	// The input box above the list has already committed this frame's
	// typing into the state, so the selection pruning and the row table
	// of one frame filter by the text the box shows. The pruning runs
	// before the cache check so a selection change it makes rebuilds the
	// table in the same frame the filter changed.
	filter := changesview.NormalizeFilter(a.refsView.sidebarFilter)
	a.pruneSidebarFilterSelection(stashes, filter)

	smState := submoduleUI(a)
	prState := pullRequestsUI(a)
	rc := &a.refsView.sidebarRows
	if rc.sameSidebarInputs(localSorted, remoteSorted, tagSorted, refs.Remotes, stashes, wtList, smList, smState.stateRev,
		a.branchesCollapsed, a.remotesCollapsed, a.tagsCollapsed, stash.collapsed, worktrees.collapsed, smState.collapsed,
		prState.rev, prState.collapsed,
		a.refsView.sidebarClosedRev, a.session.HasRepo(),
		a.refsView.pickVersion, len(a.refsView.pick), stash.selectedKey, a.refsView.sidebarPinsRev, filter) {
		return rc.rows
	}
	a.rebuildSidebarRows(rc, refs, stashes, localSorted, remoteSorted, tagSorted, stash)
	return rc.rows
}

// sidebarBranchFolderRow builds the folder row entry of one folder item:
// the stable ID the collapse remembers, the full path the row reads to
// assistive technology — the remote included for a remote's folders — the
// segment it shows, and the left padding of its nesting on the section's
// base indent.
func sidebarBranchFolderRow(item refview.FolderItem[git.Branch], prefix, labelPrefix string, closed map[string]bool, basePad float32) sidebarRowEntry {
	id := prefix + item.Path
	return sidebarRowEntry{
		kind:       sidebarRowFolder,
		key:        "fold-" + id,
		folderID:   id,
		folderPath: labelPrefix + item.Path,
		folderSeg:  item.Seg,
		folderOpen: !closed[id],
		count:      item.Count,
		depth:      item.Depth,
		padLeft:    basePad + float32(item.Depth)*sidebarFolderIndent,
	}
}

// sidebarBranchLeafRow is the row entry of one local branch leaf: the row's
// identity and indentation, and the upstream marker — the count text and
// its telling, or the gone icon's — computed here, when the row table is
// built, so the row itself only ever reads them.
func sidebarBranchLeafRow(br git.Branch, key string, depth int, padLeft float32, fullName bool) sidebarRowEntry {
	entry := sidebarRowEntry{
		kind: sidebarRowBranch, key: key,
		branch: br, depth: depth, padLeft: padLeft, fullName: fullName,
	}
	entry.trackText, entry.trackTip, entry.trackGone = refview.BranchTrack(br)
	return entry
}

// sidebarTagFolderRow is sidebarBranchFolderRow for the tag tree.
func sidebarTagFolderRow(item refview.FolderItem[git.Tag], prefix string, closed map[string]bool, basePad float32) sidebarRowEntry {
	id := prefix + item.Path
	return sidebarRowEntry{
		kind:       sidebarRowFolder,
		key:        "fold-" + id,
		folderID:   id,
		folderPath: item.Path,
		folderSeg:  item.Seg,
		folderOpen: !closed[id],
		count:      item.Count,
		depth:      item.Depth,
		padLeft:    basePad + float32(item.Depth)*sidebarFolderIndent,
	}
}

// rebuildSidebarRows recomputes the cached row table from the current
// inputs: the folder grouping of the references — or, while the filter box
// holds text, the flat matching subset of every section — the multi-select
// counts, the remote-tracking branches grouped by their remote in one pass
// over the sorted list, and the rows themselves in the order the sidebar
// shows them. The stash selection prunes here: it is the only read of it
// that walks the stash list, and the rebuild runs exactly when the list or
// the selection changed. The row count is len(refs)+len(folders)+
// len(stashes)+a constant, so the rebuild is proportional to the data once,
// not per frame. The filter is not a parameter: it is state of the view the
// table belongs to, read here exactly as the selection and the collapsed
// folders are, and the cache check ahead of the rebuild guarantees the text
// the rebuild reads is the text the check compared.
func (a *app) rebuildSidebarRows(rc *sidebarRowCache, refs git.Refs, stashes []git.Stash, localSorted, remoteSorted []git.Branch, tagSorted []git.Tag, stash *stashUIState) {
	closed := a.refsView.sidebarClosed
	if closed == nil {
		closed = map[string]bool{}
	}
	filter := changesview.NormalizeFilter(a.refsView.sidebarFilter)
	filtering := filter != ""

	// The pin and hide choices shape every section before anything groups:
	// a hidden reference leaves the sidebar unless the section reveals its
	// hidden rows or it is the checked-out branch, and a pinned reference
	// leaves the folder tree to stand at the section's head in its place.
	// The pinned and unpinned partitions keep the order the sorted slice
	// gives them, so the pinned rows of the head sort exactly as the rows
	// of the section do.
	st := &a.refsView
	pinned := st.sidebarPinned
	hidden := st.sidebarHidden
	showHiddenBranches := st.showHiddenBranches
	var localPinned []git.Branch
	var localUnpinned []git.Branch
	var localShown []git.Branch
	for _, br := range localSorted {
		if !sidebarRefShown(hidden[br.FullName], br.Current, showHiddenBranches) {
			continue
		}
		localShown = append(localShown, br)
		if pinned[br.FullName] {
			localPinned = append(localPinned, br)
		} else {
			localUnpinned = append(localUnpinned, br)
		}
	}
	var localItems []refview.FolderItem[git.Branch]
	var localVisible []git.Branch
	if filtering {
		localVisible = sidebarFilterRefs(localShown, func(br git.Branch) string { return br.Name }, filter)
	} else {
		var localVisibleIdx []int
		localItems, localVisibleIdx = refview.GroupRefs(localUnpinned, func(br git.Branch) string { return br.Name }, "branches:", closed)
		localVisible = make([]git.Branch, 0, len(localPinned)+len(localVisibleIdx))
		localVisible = append(localVisible, localPinned...)
		for _, i := range localVisibleIdx {
			localVisible = append(localVisible, localUnpinned[i])
		}
	}

	// Group the remote-tracking branches by their remote in one pass over
	// the sorted list: the display walks the remotes in the snapshot's
	// order, each remote's branches in their sorted subsequence — never one
	// scan of the whole list per remote.
	byRemote := make(map[string][]git.Branch, len(refs.Remotes))
	for _, rb := range remoteSorted {
		byRemote[rb.Remote] = append(byRemote[rb.Remote], rb)
	}

	// remoteGroup carries one remote's rows of the Rebuild: its folder
	// grouping or its flat matches under the filter, the visible branches
	// in display order, and how many of its branches match. The collapse
	// of the section hides rows without changing what the flat display
	// order would be, so the slices compute exactly the same either way.
	type remoteGroup struct {
		items   []refview.FolderItem[git.Branch]
		visible []git.Branch
		matches int
	}
	groups := make(map[string]*remoteGroup, len(refs.Remotes))
	var remoteVisible []git.Branch
	for _, rem := range refs.Remotes {
		g := &remoteGroup{}
		if filtering {
			g.visible = sidebarFilterRefs(byRemote[rem], func(rb git.Branch) string { return rb.Name }, filter)
			g.matches = len(g.visible)
		} else {
			var visibleIdx []int
			g.items, visibleIdx = refview.GroupRefs(byRemote[rem], refview.RemoteBranchSortName, "remotes:"+rem+":", closed)
			for _, i := range visibleIdx {
				g.visible = append(g.visible, byRemote[rem][i])
			}
		}
		groups[rem] = g
		remoteVisible = append(remoteVisible, g.visible...)
	}
	remoteMatchCount := 0
	for _, rem := range refs.Remotes {
		if groups[rem].matches > 0 {
			remoteMatchCount++
		}
	}

	var tagPinned []git.Tag
	var tagUnpinned []git.Tag
	var tagShown []git.Tag
	for _, tag := range tagSorted {
		if !sidebarRefShown(hidden["refs/tags/"+tag.Name], false, st.showHiddenTags) {
			continue
		}
		tagShown = append(tagShown, tag)
		if pinned["refs/tags/"+tag.Name] {
			tagPinned = append(tagPinned, tag)
		} else {
			tagUnpinned = append(tagUnpinned, tag)
		}
	}
	var tagItems []refview.FolderItem[git.Tag]
	var tagVisible []git.Tag
	if filtering {
		tagVisible = sidebarFilterRefs(tagShown, func(tag git.Tag) string { return tag.Name }, filter)
	} else {
		var tagVisibleIdx []int
		tagItems, tagVisibleIdx = refview.GroupRefs(tagUnpinned, func(tag git.Tag) string { return tag.Name }, "tags:", closed)
		tagVisible = make([]git.Tag, 0, len(tagPinned)+len(tagVisibleIdx))
		tagVisible = append(tagVisible, tagPinned...)
		for _, i := range tagVisibleIdx {
			tagVisible = append(tagVisible, tagUnpinned[i])
		}
	}

	// The stashes matching the filter by the text their rows show; without
	// a filter every stash matches, exactly as the unfiltered list shows
	// them all.
	stashMatches := 0
	for _, s := range stashes {
		if sidebarFilterMatch(sidebarStashFilterText(s), filter) {
			stashMatches++
		}
	}

	pick := a.refsView.pick
	localPicks := refview.PickCount(pick, localVisible)
	tagPicks := refview.TagPickCount(pick, tagVisible)

	// The lone selected tag is the one row an action bar unfolds under;
	// with two or more tags selected — or none — no bar shows.
	expandedTag := ""
	if tagPicks == 1 {
		for _, tag := range tagVisible {
			if pick[refview.TagPickKey(tag.Name)] {
				expandedTag = tag.Name
				break
			}
		}
	}

	if stash.selectedKey != "" && a.session.Loaded() {
		present := false
		for i := range stashes {
			if stashRowKey(stashes[i]) == stash.selectedKey {
				present = true
				break
			}
		}
		if !present {
			stash.selectedKey = ""
		}
	}

	rows := make([]sidebarRowEntry, 0, len(localSorted)+len(remoteSorted)+len(tagSorted)+len(stashes)+24)
	rows = append(rows,
		sidebarRowEntry{kind: sidebarRowNav, key: "nav-Changes", label: "Changes", sfName: "square.and.pencil", fallback: fallbackDiff, target: route{page: pageChanges}},
		sidebarRowEntry{kind: sidebarRowNav, key: "nav-History", label: "History", sfName: "clock", fallback: fallbackHist, target: route{page: pageHistory}},
		sidebarRowEntry{kind: sidebarRowSpacer, key: "nav-gap"},
	)

	// The section counts are the matching counts while the filter narrows
	// the list — the count of the remotes holding a match for Remotes —
	// and exactly the counts they always were without it: the references
	// of the whole section, collapsed folders included.
	branchCount := len(refs.Branches)
	if filtering {
		branchCount = len(localVisible)
	}
	rows = append(rows, sidebarRowEntry{
		kind: sidebarRowSection, key: "sec-Branches", title: "Branches", count: branchCount,
		collapsed: &a.branchesCollapsed, menu: a.branchesSectionContextMenu,
		toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionBranches, collapsed) },
	})
	if !a.branchesCollapsed {
		if a.session.HasRepo() {
			rows = append(rows, sidebarRowEntry{kind: sidebarRowNewBranch, key: "row-new-branch"})
		}
		switch {
		case len(refs.Branches) == 0:
			rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-branches", text: "No branches"})
		case filtering:
			if len(localVisible) == 0 {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-branches", text: "No matches"})
			}
			for _, br := range localVisible {
				rows = append(rows, sidebarBranchLeafRow(br, "br-"+br.FullName, 0, 10, true))
			}
		default:
			// The pinned rows stand at the section's head, ahead of the
			// folders and the unpinned rows, showing their whole names: the
			// folders they left no longer shorten them.
			for _, br := range localPinned {
				rows = append(rows, sidebarBranchLeafRow(br, "br-"+br.FullName, 0, 10, true))
			}
			for _, item := range localItems {
				if item.Folder {
					rows = append(rows, sidebarBranchFolderRow(item, "branches:", "", closed, 10))
				} else {
					rows = append(rows, sidebarBranchLeafRow(localUnpinned[item.Leaf], "br-"+localUnpinned[item.Leaf].FullName, item.Depth, 10+float32(item.Depth)*sidebarFolderIndent, false))
				}
			}
		}
	}

	remoteCount := len(refs.Remotes)
	if filtering {
		remoteCount = remoteMatchCount
	}
	rows = append(rows, sidebarRowEntry{
		kind: sidebarRowSection, key: "sec-Remotes", title: "Remotes", count: remoteCount,
		collapsed: &a.remotesCollapsed, menu: a.remotesSectionContextMenu,
		toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionRemotes, collapsed) },
	})
	if !a.remotesCollapsed {
		if a.session.HasRepo() {
			rows = append(rows, sidebarRowEntry{kind: sidebarRowNewRemote, key: "row-new-remote"})
		}
		switch {
		case len(refs.Remotes) == 0:
			rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-remotes", text: "No remotes"})
		case filtering:
			// A remote whose branches all fall out of the filter loses its
			// row entirely; the section says so when none survived at all.
			if remoteMatchCount == 0 {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-remotes", text: "No matches"})
			}
			for _, rem := range refs.Remotes {
				g := groups[rem]
				if g.matches == 0 {
					continue
				}
				rows = append(rows, sidebarRowEntry{kind: sidebarRowRemote, key: "rem-" + rem, remote: rem})
				for _, rb := range g.visible {
					rows = append(rows, sidebarRowEntry{
						kind: sidebarRowRemoteBranch, key: "rem-br-" + rb.FullName,
						branch: rb, depth: 0, padLeft: 29, fullName: true,
					})
				}
			}
		default:
			for _, rem := range refs.Remotes {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowRemote, key: "rem-" + rem, remote: rem})
				for _, item := range groups[rem].items {
					if item.Folder {
						rows = append(rows, sidebarBranchFolderRow(item, "remotes:"+rem+":", rem+"/", closed, 29))
					} else {
						rows = append(rows, sidebarRowEntry{
							kind: sidebarRowRemoteBranch, key: "rem-br-" + byRemote[rem][item.Leaf].FullName,
							branch: byRemote[rem][item.Leaf], depth: item.Depth, padLeft: 29 + float32(item.Depth)*sidebarFolderIndent,
						})
					}
				}
			}
		}
	}
	remotePicks := refview.RemotePickCount(pick, remoteVisible)

	tagCount := len(refs.Tags)
	if filtering {
		tagCount = len(tagVisible)
	}
	rows = append(rows, sidebarRowEntry{
		kind: sidebarRowSection, key: "sec-Tags", title: "Tags", count: tagCount,
		collapsed: &a.tagsCollapsed, menu: a.tagsSectionContextMenu,
		toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionTags, collapsed) },
	})
	if !a.tagsCollapsed {
		if a.session.HasRepo() {
			rows = append(rows, sidebarRowEntry{kind: sidebarRowNewTag, key: "row-new-tag"})
		}
		if a.session.HasRepo() && len(refs.Tags) > 0 && len(refs.Remotes) > 0 {
			rows = append(rows, sidebarRowEntry{kind: sidebarRowPushAllTags, key: "row-push-all-tags"})
		}
		switch {
		case len(refs.Tags) == 0:
			rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-tags", text: "No tags"})
		case filtering:
			if len(tagVisible) == 0 {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-tags", text: "No matches"})
			}
			for _, tag := range tagVisible {
				rows = append(rows, sidebarRowEntry{
					kind: sidebarRowTag, key: "tag-" + tag.Name,
					tag: tag, depth: 0, padLeft: 10, fullName: true,
				})
				if tag.Name == expandedTag {
					rows = append(rows, sidebarRowEntry{kind: sidebarRowTagActions, key: "tagrow-actions-" + tag.Name, tag: tag})
				}
			}
		default:
			tagRow := func(tag git.Tag, depth int, padLeft float32, fullName bool) {
				rows = append(rows, sidebarRowEntry{
					kind: sidebarRowTag, key: "tag-" + tag.Name,
					tag: tag, depth: depth, padLeft: padLeft, fullName: fullName,
				})
				if tag.Name == expandedTag {
					rows = append(rows, sidebarRowEntry{kind: sidebarRowTagActions, key: "tagrow-actions-" + tag.Name, tag: tag})
				}
			}
			// The pinned tags stand at the section's head, as the pinned
			// branches do, ahead of the folders and the unpinned rows.
			for _, tag := range tagPinned {
				tagRow(tag, 0, 10, true)
			}
			for _, item := range tagItems {
				if item.Folder {
					rows = append(rows, sidebarTagFolderRow(item, "tags:", closed, 10))
				} else {
					tag := tagUnpinned[item.Leaf]
					tagRow(tag, item.Depth, 10+float32(item.Depth)*sidebarFolderIndent, false)
				}
			}
		}
	}

	stashCount := len(stashes)
	if filtering {
		stashCount = stashMatches
	}
	rows = append(rows, sidebarRowEntry{
		kind: sidebarRowSection, key: "sec-Stashes", title: "Stashes", count: stashCount, collapsed: &stash.collapsed,
		toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionStashes, collapsed) },
	})
	if !stash.collapsed {
		if a.session.HasRepo() {
			rows = append(rows, sidebarRowEntry{kind: sidebarRowSaveStash, key: "row-save-stash"})
		}
		switch {
		case len(stashes) == 0:
			rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-stashes", text: "No stashes"})
		default:
			shown := 0
			for _, s := range stashes {
				if !sidebarFilterMatch(sidebarStashFilterText(s), filter) {
					continue
				}
				shown++
				rows = append(rows, sidebarRowEntry{kind: sidebarRowStash, key: "stashrow-" + stashRowKey(s), stash: s})
				if stash.selectedKey != "" && stashRowKey(s) == stash.selectedKey {
					rows = append(rows, sidebarRowEntry{kind: sidebarRowStashActions, key: "stashrow-actions-" + stashRowKey(s), stash: s})
				}
			}
			if filtering && shown == 0 {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-stashes", text: "No matches"})
			}
		}
	}

	// The Worktrees section stands last, after Stashes, and exists only
	// while linked checkouts do: the snapshot's list holds the main checkout
	// alone otherwise, and a repository of one checkout shows neither the
	// header nor a row — the screenshots of a plain repository never change.
	// The rows keep git's order, the count is every checkout including the
	// main one, and the filter narrows them by directory and branch name
	// exactly as it narrows the other sections.
	wtList := a.session.Snapshot().Worktrees
	if len(wtList) > 1 {
		wtState := worktreeUI(a)
		wtMatches := 0
		for _, wt := range wtList {
			if sidebarWorktreeMatches(wt, filter) {
				wtMatches++
			}
		}
		wtCount := len(wtList)
		if filtering {
			wtCount = wtMatches
		}
		rows = append(rows, sidebarRowEntry{
			kind: sidebarRowSection, key: "sec-Worktrees", title: "Worktrees", count: wtCount, collapsed: &wtState.collapsed,
			toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionWorktrees, collapsed) },
		})
		if !wtState.collapsed {
			shown := 0
			for i, wt := range wtList {
				if !sidebarWorktreeMatches(wt, filter) {
					continue
				}
				shown++
				rows = append(rows, sidebarRowEntry{
					kind: sidebarRowWorktree, key: "wt-" + wt.Path, worktree: wt, worktreeMain: i == 0,
				})
			}
			if filtering && shown == 0 {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-worktrees", text: "No matches"})
			}
		}
	}

	// The Submodules section stands last, after Worktrees, and exists only
	// while the repository records submodules: a repository without them
	// shows neither the header nor a row — the screenshots of a plain
	// repository never change. The rows keep .gitmodules' order, the count
	// is every recorded submodule, the filter narrows them by path exactly
	// as it narrows the other sections, and the state pieces are the ones
	// the background read published for this snapshot.
	smList := a.session.Snapshot().Submodules
	smState := submoduleUI(a)
	if len(smList) > 0 {
		smMatches := 0
		for _, subPath := range smList {
			if sidebarSubmoduleMatches(subPath, filter) {
				smMatches++
			}
		}
		smCount := len(smList)
		if filtering {
			smCount = smMatches
		}
		rows = append(rows, sidebarRowEntry{
			kind: sidebarRowSection, key: "sec-Submodules", title: "Submodules", count: smCount, collapsed: &smState.collapsed,
			toggled: func(collapsed bool) { a.sidebarSectionToggled(sidebarSectionSubmodules, collapsed) },
		})
		if !smState.collapsed {
			shown := 0
			for _, subPath := range smList {
				if !sidebarSubmoduleMatches(subPath, filter) {
					continue
				}
				shown++
				row := sidebarRowEntry{kind: sidebarRowSubmodule, key: "sm-" + subPath, submodule: subPath}
				if s, ok := smState.states[subPath]; ok {
					row.subPieces = submoduleStatePieces(s)
					row.subCheckedOut = s.CheckedOut()
				}
				rows = append(rows, row)
			}
			if filtering && shown == 0 {
				rows = append(rows, sidebarRowEntry{kind: sidebarRowPlaceholder, key: "ph-submodules", text: "No matches"})
			}
		}
	}

	// The Pull Requests section stands last of all, after Submodules, and
	// exists only while the preferred hosted remote is a repository on
	// github.com: every other repository's screenshots never change.
	rows = a.pullRequestRows(rows, filter)

	// The reference rows read their pin and hide marks out of the table,
	// never the sets: drawing one frame of an unchanged repository looks
	// nothing up. The marks are of the reference the row is, no matter
	// whether it reached the table pinned, grouped or filtered.
	for i := range rows {
		switch rows[i].kind {
		case sidebarRowBranch:
			rows[i].pinned = pinned[rows[i].branch.FullName]
			rows[i].hidden = hidden[rows[i].branch.FullName]
		case sidebarRowTag:
			rows[i].pinned = pinned["refs/tags/"+rows[i].tag.Name]
			rows[i].hidden = hidden["refs/tags/"+rows[i].tag.Name]
		}
	}

	*rc = sidebarRowCache{
		valid:          true,
		localSorted:    localSorted,
		remoteSorted:   remoteSorted,
		tagSorted:      tagSorted,
		remotes:        refs.Remotes,
		stashes:        stashes,
		worktrees:      wtList,
		submodules:     smList,
		subStateRev:    smState.stateRev,
		branchesColl:   a.branchesCollapsed,
		remotesColl:    a.remotesCollapsed,
		tagsColl:       a.tagsCollapsed,
		stashesColl:    stash.collapsed,
		worktreesColl:  worktreeUI(a).collapsed,
		submodulesColl: smState.collapsed,
		prRev:          pullRequestsUI(a).rev,
		prColl:         pullRequestsUI(a).collapsed,
		closedRev:      a.refsView.sidebarClosedRev,
		hasRepo:        a.session.HasRepo(),
		pickVersion:    a.refsView.pickVersion,
		pickLen:        len(pick),
		stashSelKey:    stash.selectedKey,
		pinsRev:        a.refsView.sidebarPinsRev,
		filter:         filter,
		rows:           rows,
		localVisible:   localVisible,
		remoteVisible:  remoteVisible,
		tagVisible:     tagVisible,
		localPicks:     localPicks,
		remotePicks:    remotePicks,
		tagPicks:       tagPicks,
	}
}

// sidebarRowView draws one row of the sidebar's virtual list. The row
// builders are the ones the scroll area always used, unchanged in what they
// paint beyond the folder indentation and the shortened reference text the
// entries carry; the sorted slices and the pick counts they read come from
// the cache the row table was built with, so drawing walks nothing.
func (a *app) sidebarRowView(c *ui.Context, entry sidebarRowEntry) {
	rc := &a.refsView.sidebarRows
	switch entry.kind {
	case sidebarRowNav:
		a.navSidebarRow(c, entry)
	case sidebarRowSpacer:
		ui.Box(c).Height(6)
	case sidebarRowSection:
		hdr := sidebarSectionHeader(c, entry.title, entry.count, entry.collapsed, a.pal, entry.toggled)
		if entry.menu != nil {
			hdr.ContextMenu(entry.menu)
		}
	case sidebarRowNewBranch:
		a.newBranchRow(c)
	case sidebarRowNewRemote:
		a.newRemoteRow(c)
	case sidebarRowRemote:
		a.remoteRow(c, entry.remote)
	case sidebarRowFolder:
		a.sidebarFolderRow(c, entry)
	case sidebarRowBranch:
		inflight := a.refsView.delOpen && a.refsView.delChecking
		a.branchRow(c, entry, inflight, rc.localVisible, rc.localPicks)
	case sidebarRowRemoteBranch:
		a.remoteBranchRow(c, entry.branch, a.session.Snapshot().Refs, rc.remoteVisible, rc.remotePicks, entry.padLeft, entry.fullName)
	case sidebarRowNewTag:
		a.tagsSidebarHeaderActions(c)
	case sidebarRowPushAllTags:
		a.pushAllTagsSidebarEntry(c)
	case sidebarRowTag:
		a.tagRow(c, entry.tag, rc.tagVisible, rc.tagPicks, entry.padLeft, entry.fullName, entry.pinned, entry.hidden)
	case sidebarRowTagActions:
		a.tagRowActions(c, entry.tag)
	case sidebarRowSaveStash:
		a.saveStashRow(c)
	case sidebarRowStash:
		a.stashRow(c, entry.stash)
	case sidebarRowStashActions:
		a.stashActionBar(c, entry.stash, a.session.Busy())
	case sidebarRowWorktree:
		a.worktreeRow(c, entry.worktree, entry.worktreeMain)
	case sidebarRowSubmodule:
		a.submoduleRow(c, entry)
	case sidebarRowPullRequest:
		a.pullRequestRow(c, entry)
	case sidebarRowPullRequestError:
		a.pullRequestErrorRow(c, entry)
	case sidebarRowPlaceholder:
		a.refPlaceholderRow(c, entry.text)
	}
}

// navSidebarRow is one navigation row of the sidebar, reading the entries
// the row table carries: exactly the Changes and History rows the sidebar
// always opened with.
func (a *app) navSidebarRow(c *ui.Context, entry sidebarRowEntry) {
	badge := ""
	if entry.target.page == pageChanges && a.session.HasRepo() && a.session.Loaded() {
		st := a.session.Snapshot().Status
		if n := len(st.Unstaged) + len(st.Staged); n > 0 {
			badge = fmt.Sprint(n)
		}
	}
	a.navRow(c, entry.label, entry.sfName, entry.fallback, entry.target, badge)
}
