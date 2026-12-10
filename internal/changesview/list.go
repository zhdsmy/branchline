package changesview

import (
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// RowKind distinguishes the rows of the single virtual list the
// Local Changes file pane is built of: section headers, the hairlines
// between sections, empty-section hints, the file rows and, in the tree,
// the folder rows of the unstaged and staged sections.
type RowKind uint8

const (
	RowConflictHeader RowKind = iota + 1
	RowConflicted
	RowDividerConflict
	RowUnstagedHeader
	RowUnstaged
	RowUnstagedFolder
	RowUnstagedEmpty
	RowDividerUnstaged
	RowStagedHeader
	RowStaged
	RowStagedFolder
	RowStagedEmpty
)

// Row is one row of the Local Changes file list. File rows carry
// their change; folder rows carry their depth, merged display name, full
// path and the number of files under them; structural rows are identified
// by their kind alone.
type Row struct {
	Kind       RowKind
	File       git.FileChange
	Depth      int
	Display    string
	FolderPath string
	Count      int
}

// RowKey is the stable identity of one row: the section it belongs
// to and the file or folder path inside that section. Structural rows use
// their kind as the section and an empty path, which is unique because no
// file path is empty.
type RowKey struct {
	section RowKind
	path    string
}

// Key returns the row's identity, the key the virtual list tracks the row
// by.
func (r Row) Key() RowKey {
	if r.Kind == RowUnstagedFolder || r.Kind == RowStagedFolder {
		return RowKey{section: r.Kind, path: r.FolderPath}
	}
	return RowKey{section: r.Kind, path: r.File.Path}
}

// ListCache derives everything the Local Changes file pane computes
// from one snapshot and one filter text: the status signature
// syncChangesRepoState compares, the conflicted/ordinary split of the
// unstaged files, the filtered file lists of the three sections, the row
// sequence of the virtual list, and path indexes that replace the linear
// scans the selection lookup and the conflict rows ran every frame. The
// derivation is valid only for the exact snapshot slices it was built from:
// a snapshot reload replaces the slices wholesale rather than mutating them
// in place, so sharing a backing array and length with the current snapshot
// is proof the contents are unchanged, and any new read misses and
// recomputes. Keeping the source slices in the cache keeps their backing
// arrays alive, so a new snapshot can never reuse a cached array's address.
// The signature, the split and the path indexes do not depend on the
// filter, the view mode or the collapse state; only the shown lists and the
// row sequence do. The collapse sets enter the derivation by reference but
// are compared only through collapseRev, which every collapse choice bumps:
// comparing the maps every frame would cost what the tree saves.
type ListCache struct {
	valid bool

	head      string
	Unstaged  []git.FileChange
	Staged    []git.FileChange
	conflicts []git.ConflictStage
	Filter    string

	tree              bool
	collapseRev       uint64
	collapsedUnstaged map[string]bool
	collapsedStaged   map[string]bool

	Signature       string
	Conflicted      []git.FileChange
	Ordinary        []git.FileChange
	ShownConflicted []git.FileChange
	ShownOrdinary   []git.FileChange
	ShownStaged     []git.FileChange
	Rows            []Row
	unstagedByPath  map[string]git.FileChange
	unstagedByOrig  map[string]git.FileChange
	stagedByPath    map[string]git.FileChange
	stagedByOrig    map[string]git.FileChange
	stageByPath     map[string]git.ConflictStage
}

// Invalidate drops the cached derivation, for example when the repository
// session resets its per-repository state.
func (c *ListCache) Invalidate() {
	*c = ListCache{}
}

// Lookup returns the derivation for st, building it when the snapshot
// slices it was derived from are gone. Head movement alone also rebuilds:
// the signature covers it for amend prefill and staged diffs. A rebuild
// keeps the filter, view mode and collapse version of the previous
// derivation: the signature, split and path indexes lookup callers read are
// the same for every filter, and the rows are consumed only through
// LookupFiltered, which rebuilds again when any of them changed.
func (c *ListCache) Lookup(st git.Status) *ListCache {
	if c.valid &&
		c.head == st.Head &&
		sliceid.Same(c.Unstaged, st.Unstaged) &&
		sliceid.Same(c.Staged, st.Staged) &&
		sliceid.Same(c.conflicts, st.Conflicts) {
		return c
	}
	c.build(st, c.Filter, c.tree, c.collapseRev, c.collapsedUnstaged, c.collapsedStaged)
	return c
}

// LookupFiltered returns the derivation for st under the given raw filter
// text, view mode and collapse state, rebuilding when any of them moved on
// since the last build. Typing, staging, toggling the view, collapsing a
// folder and reloading recompute the row sequence once; the frames in
// between reuse it without allocating.
func (c *ListCache) LookupFiltered(st git.Status, rawFilter string, tree bool, collapseRev uint64, collapsedUnstaged, collapsedStaged map[string]bool) *ListCache {
	filter := NormalizeFilter(rawFilter)
	cached := c.Lookup(st)
	if cached.Filter == filter &&
		cached.tree == tree &&
		cached.collapseRev == collapseRev {
		return cached
	}
	c.build(st, filter, tree, collapseRev, collapsedUnstaged, collapsedStaged)
	return c
}

// NormalizeFilter is the matching form of the raw text typed into
// the filter box: surrounding space gone, case folded. An empty result
// means no filter.
func NormalizeFilter(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// MatchesFilter reports whether f stays in the list under the
// normalized filter: a case-insensitive substring of its path or, for a
// rename, of the path it was renamed from.
func MatchesFilter(f git.FileChange, filter string) bool {
	if filter == "" {
		return true
	}
	if strings.Contains(strings.ToLower(f.Path), filter) {
		return true
	}
	return f.OrigPath != "" && strings.Contains(strings.ToLower(f.OrigPath), filter)
}

// filterFileChanges is files reduced to the entries the normalized filter
// keeps, in their original order. Without a filter it is files itself.
func filterFileChanges(files []git.FileChange, filter string) []git.FileChange {
	if filter == "" {
		return files
	}
	var shown []git.FileChange
	for _, f := range files {
		if MatchesFilter(f, filter) {
			shown = append(shown, f)
		}
	}
	return shown
}

// build recomputes every derived value from st, the normalized filter, the
// view mode and the collapse state at collapseRev.
func (c *ListCache) build(st git.Status, filter string, tree bool, collapseRev uint64, collapsedUnstaged, collapsedStaged map[string]bool) {
	c.valid = true
	c.head = st.Head
	c.Unstaged = st.Unstaged
	c.Staged = st.Staged
	c.conflicts = st.Conflicts
	c.Filter = filter
	c.tree = tree
	c.collapseRev = collapseRev
	c.collapsedUnstaged = collapsedUnstaged
	c.collapsedStaged = collapsedStaged

	c.Signature = statusSignature(st)
	c.Conflicted, c.Ordinary = splitConflictedChanges(st.Unstaged)

	c.unstagedByPath = make(map[string]git.FileChange, len(st.Unstaged))
	c.unstagedByOrig = make(map[string]git.FileChange, len(st.Unstaged))
	for _, f := range st.Unstaged {
		c.unstagedByPath[f.Path] = f
		if f.OrigPath != "" {
			c.unstagedByOrig[f.OrigPath] = f
		}
	}
	c.stagedByPath = make(map[string]git.FileChange, len(st.Staged))
	c.stagedByOrig = make(map[string]git.FileChange, len(st.Staged))
	for _, f := range st.Staged {
		c.stagedByPath[f.Path] = f
		if f.OrigPath != "" {
			c.stagedByOrig[f.OrigPath] = f
		}
	}
	c.stageByPath = make(map[string]git.ConflictStage, len(st.Conflicts))
	for _, cs := range st.Conflicts {
		c.stageByPath[cs.Path] = cs
	}

	c.ShownConflicted = filterFileChanges(c.Conflicted, filter)
	c.ShownOrdinary = filterFileChanges(c.Ordinary, filter)
	c.ShownStaged = filterFileChanges(st.Staged, filter)

	// The tree groups the unstaged and staged sections; the conflicted
	// section stays flat either way. Under a filter every folder is
	// expanded, so the collapse sets do not reach the build.
	expandAll := filter != ""
	var unstagedRows, stagedRows []TreeRow
	if tree {
		unstagedRows = BuildTree(c.ShownOrdinary, collapsedUnstaged, expandAll)
		stagedRows = BuildTree(c.ShownStaged, collapsedStaged, expandAll)
	}

	rows := make([]Row, 0, len(c.ShownOrdinary)+len(c.ShownConflicted)+len(c.ShownStaged)+7)
	if len(c.ShownConflicted) > 0 {
		rows = append(rows, Row{Kind: RowConflictHeader})
		for _, f := range c.ShownConflicted {
			rows = append(rows, Row{Kind: RowConflicted, File: f})
		}
		rows = append(rows, Row{Kind: RowDividerConflict})
	}
	rows = append(rows, Row{Kind: RowUnstagedHeader})
	if len(c.ShownOrdinary) == 0 {
		rows = append(rows, Row{Kind: RowUnstagedEmpty})
	} else if tree {
		rows = appendTreeRows(rows, unstagedRows, RowUnstagedFolder, RowUnstaged)
	} else {
		for _, f := range c.ShownOrdinary {
			rows = append(rows, Row{Kind: RowUnstaged, File: f, Display: DisplayName(f)})
		}
	}
	rows = append(rows, Row{Kind: RowDividerUnstaged})
	rows = append(rows, Row{Kind: RowStagedHeader})
	if len(c.ShownStaged) == 0 {
		rows = append(rows, Row{Kind: RowStagedEmpty})
	} else if tree {
		rows = appendTreeRows(rows, stagedRows, RowStagedFolder, RowStaged)
	} else {
		for _, f := range c.ShownStaged {
			rows = append(rows, Row{Kind: RowStaged, File: f, Display: DisplayName(f)})
		}
	}
	c.Rows = rows
}

// appendTreeRows translates the flattened tree rows of one section into the
// list rows of its folder and file kinds.
func appendTreeRows(rows []Row, treeRows []TreeRow, folderKind, fileKind RowKind) []Row {
	for _, tr := range treeRows {
		if tr.Folder {
			rows = append(rows, Row{Kind: folderKind, Depth: tr.Depth, Display: tr.Display, FolderPath: tr.FullPath, Count: tr.Count})
		} else {
			rows = append(rows, Row{Kind: fileKind, File: tr.File, Depth: tr.Depth, Display: tr.Display})
		}
	}
	return rows
}

// LookupUnstaged finds path among the unstaged entries, matching Path first
// and OrigPath second, exactly as ops.FindChange does, without a scan.
func (c *ListCache) LookupUnstaged(path string) (git.FileChange, bool) {
	if f, ok := c.unstagedByPath[path]; ok {
		return f, true
	}
	if f, ok := c.unstagedByOrig[path]; ok {
		return f, true
	}
	return git.FileChange{}, false
}

// LookupStaged finds path among the staged entries, as LookupUnstaged does
// for the unstaged ones.
func (c *ListCache) LookupStaged(path string) (git.FileChange, bool) {
	if f, ok := c.stagedByPath[path]; ok {
		return f, true
	}
	if f, ok := c.stagedByOrig[path]; ok {
		return f, true
	}
	return git.FileChange{}, false
}

// LookupConflictStage returns the unmerged stage metadata of path, replacing
// the per-row linear scan of Status.ConflictStage.
func (c *ListCache) LookupConflictStage(path string) (git.ConflictStage, bool) {
	cs, ok := c.stageByPath[path]
	return cs, ok
}

// splitConflictedChanges partitions the unstaged entries of a status into the
// conflicted ones and the ordinary ones, keeping each list in its original
// order. The conflicted files render in their own section so a quick Stage or
// Discard never applies to a file Git has not merged yet.
func splitConflictedChanges(files []git.FileChange) (conflicted, unstaged []git.FileChange) {
	for _, f := range files {
		if f.Status == 'U' {
			conflicted = append(conflicted, f)
		} else {
			unstaged = append(unstaged, f)
		}
	}
	return conflicted, unstaged
}
