package app

import (
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/changesview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// Scopes of the all-files view's background reads. They are fixed so a tree
// read and a content read never discard one another, while two reads of the
// same kind supersede each other.
const (
	historyFilesTreeScope    = "history-files-tree"
	historyFilesContentScope = "history-file-content"
)

// The two views the file list header of a single commit switches between:
// the files the commit changes, and every file of the repository at the
// commit. The zero value is Changes.
const (
	historyFilesChangesView = iota
	historyFilesAllView
)

// historyContentKind is what the right pane of the all-files view shows for
// the selected file: its text lines, or the reason there is nothing to
// display as lines.
type historyContentKind uint8

const (
	historyContentText historyContentKind = iota
	historyContentEmpty
	historyContentBinary
	historyContentTooLarge
	historyContentSubmodule
	historyContentSymlink
)

// historyFilesRow is one row of the all-files tree of a commit: either a
// folder row or an entry row. Depth counts rows, not path segments, so the
// children of a folder are exactly one level deeper than it.
type historyFilesRow struct {
	depth int
	// folder is set on a folder row, whose display is its bare name.
	folder  bool
	display string
	// fullPath is the row's complete path inside the repository, which the
	// expansion state keys on and the row identity derives from.
	fullPath string
	// entry is the tree entry of a file row.
	entry git.TreeEntry
}

// historyFilesFolder is the mutable tree buildHistoryFilesIndex assembles
// before the rows derive from it: the entries of the folder itself and its
// subfolders by their next segment.
type historyFilesFolder struct {
	entries []git.TreeEntry
	folders map[string]*historyFilesFolder
	order   []string
}

func (f *historyFilesFolder) child(segment string) *historyFilesFolder {
	if f.folders == nil {
		f.folders = make(map[string]*historyFilesFolder)
	}
	sub, ok := f.folders[segment]
	if !ok {
		sub = &historyFilesFolder{}
		f.folders[segment] = sub
		f.order = append(f.order, segment)
	}
	return sub
}

// historyFilesIndex is the nested folder index of one commit's tree entries.
// It is built once, inside the background read of the tree, and treated as
// immutable afterwards: the UI thread derives rows from it and looks entries
// up by path without ever scanning or sorting the entries again.
type historyFilesIndex struct {
	root   *historyFilesFolder
	byPath map[string]git.TreeEntry
}

// lookup returns the entry of one full path: the blob hash, mode and size a
// file of the tree carries in the index's commit. Folders are not entries,
// so a folder's path answers false.
func (x *historyFilesIndex) lookup(path string) (git.TreeEntry, bool) {
	entry, ok := x.byPath[path]
	return entry, ok
}

// buildHistoryFilesIndex files every entry of the tree under the folder its
// path names and records it by its full path. Entries are treated as opaque:
// paths with spaces, tabs, newlines or non-ASCII names split on slashes like
// any other, and submodule or symlink entries file exactly where blobs do.
func buildHistoryFilesIndex(entries []git.TreeEntry) *historyFilesIndex {
	index := &historyFilesIndex{
		root:   &historyFilesFolder{},
		byPath: make(map[string]git.TreeEntry, len(entries)),
	}
	for _, e := range entries {
		segments := changesview.SplitSlash(e.Path)
		folder := index.root
		for _, segment := range segments[:len(segments)-1] {
			folder = folder.child(segment)
		}
		folder.entries = append(folder.entries, e)
		index.byPath[e.Path] = e
	}
	return index
}

// flattenHistoryFilesRows derives the rows of the tree for one expansion
// set: folder rows before file rows inside every folder, each ordered
// byte-wise by name, one row per folder level without merging single-child
// chains so every level of the path stays visible. Folders are collapsed by
// default: only the root's rows show until a folder's full path enters the
// expansion set, and expansion paths the tree does not have are ignored.
func flattenHistoryFilesRows(index *historyFilesIndex, expanded map[string]bool) []historyFilesRow {
	var rows []historyFilesRow
	flattenHistoryFilesFolder(index.root, "", 0, expanded, &rows)
	return rows
}

// flattenHistoryFilesFolder appends the rows of folder, already at depth, in
// display order: subfolders first byte-ordered by their bare segment, then
// the folder's own entries byte-ordered by path. An expanded subfolder's
// rows follow its row recursively; a collapsed one stops at its own row.
func flattenHistoryFilesFolder(folder *historyFilesFolder, prefix string, depth int, expanded map[string]bool, rows *[]historyFilesRow) {
	segments := append([]string(nil), folder.order...)
	sort.Strings(segments)
	for _, segment := range segments {
		sub := folder.folders[segment]
		full := segment
		if prefix != "" {
			full = prefix + "/" + segment
		}
		*rows = append(*rows, historyFilesRow{
			depth:    depth,
			folder:   true,
			display:  segment,
			fullPath: full,
		})
		if expanded[full] {
			flattenHistoryFilesFolder(sub, full, depth+1, expanded, rows)
		}
	}

	sorted := append([]git.TreeEntry(nil), folder.entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for _, e := range sorted {
		*rows = append(*rows, historyFilesRow{
			depth:    depth,
			display:  path.Base(e.Path),
			fullPath: e.Path,
			entry:    e,
		})
	}
}

// historyFilesView is the state of the all-files view of one commit: the
// tree of the repository at the commit in the left pane, the content of the
// selected file in the right one. All fields are owned by the UI thread;
// the reads publish through session.Read with the fixed scopes above.
type historyFilesView struct {
	// view is the header's choice: the commit's changed files, or the whole
	// tree. It is memory only: a repository switch resets it to Changes.
	view int

	// commit is the commit hash the tree and content state below belong to.
	// Choosing another commit clears both through historyFilesCommitChanged.
	commit string

	// treeCommit is the commit whose tree treeIndex holds, treeReqCommit the
	// commit the in-flight or last started read belongs to. They differ while
	// a read runs, and a completed read applies only while the request still
	// is for its commit, so a result arriving after the selection moved on is
	// dropped.
	treeCommit    string
	treeReqCommit string
	treeIndex     *historyFilesIndex
	treeLoading   bool
	treeErr       error

	// expanded is the set of expanded folder paths, keyed by the folder's
	// full path, and expandRev the revision the row derivation rebuilds on.
	// The set survives choosing another commit — the same folder stays open
	// in the new tree — and clears with the repository.
	expanded  map[string]bool
	expandRev uint64

	// flat is the cached row derivation, valid for one tree index and one
	// expansion revision.
	flat historyFilesFlatCache

	// selFile is the path of the file the content pane shows, "" for none.
	// focusFolder is the folder row the selection rests on, "" while it
	// rests on a file. treeRowSel is the list's selected row index.
	selFile     string
	focusFolder string
	treeRowSel  int
	treeList    ui.ListState

	// The content pane's state: the file and commit the content belongs to,
	// what it is, the text lines of a textual file, the target of a symlink,
	// and the read's progress. contentPath is set exactly when the pane has
	// something settled to show for the file — the lines or the reason there
	// are none — and stays empty while the read is in flight.
	contentPath    string
	contentCommit  string
	contentKind    historyContentKind
	contentLines   []string
	contentTarget  string
	contentLoading bool
	contentErr     error
	contentList    ui.ListState
	contentSel     int

	// clipboard records the path a Copy Path menu choice copied, flushed
	// into the clipboard by the page's frame because the menu build never
	// receives one.
	clipboard    string
	hasClipboard bool
}

// historyFilesFlatCache is the one-entry cache of the flattened rows: the
// tree index and expansion revision they were derived from, the rows, and
// the row lookups by path. Frames of an unchanged tree and expansion reuse
// the rows; expanding a folder or loading another commit's tree rebuilds
// them once.
type historyFilesFlatCache struct {
	index       *historyFilesIndex
	rev         uint64
	rows        []historyFilesRow
	rowByFolder map[string]int
	rowByFile   map[string]int
}

// lookup returns the derivation for the state's tree index and expansion
// revision, building it when either moved on.
func (c *historyFilesFlatCache) lookup(index *historyFilesIndex, rev uint64, expanded map[string]bool) *historyFilesFlatCache {
	if c.index == index && c.rev == rev {
		return c
	}
	c.index = index
	c.rev = rev
	c.rows = flattenHistoryFilesRows(index, expanded)
	c.rowByFolder = make(map[string]int)
	c.rowByFile = make(map[string]int)
	for i, r := range c.rows {
		if r.folder {
			c.rowByFolder[r.fullPath] = i
		} else {
			c.rowByFile[r.fullPath] = i
		}
	}
	return c
}

// historyFilesRowKey is the stable identity of one tree row: the folder's or
// the file's full path, distinguished by kind so a file never collides with
// the folder it sits in.
type historyFilesRowKey struct {
	folder bool
	path   string
}

// clearTree drops the tree state — the index, the read progress and the
// folder focus — keeping the expansion set, which the next commit's tree
// applies to its own paths.
func (st *historyFilesView) clearTree() {
	st.treeCommit = ""
	st.treeReqCommit = ""
	st.treeIndex = nil
	st.treeLoading = false
	st.treeErr = nil
	st.flat = historyFilesFlatCache{}
	st.focusFolder = ""
	st.treeRowSel = -1
	st.treeList = ui.ListState{}
}

// clearContent drops the content pane's state: nothing is selected to show,
// and a read superseded or canceled in flight can no longer land.
func (st *historyFilesView) clearContent() {
	st.contentPath = ""
	st.contentCommit = ""
	st.contentKind = historyContentText
	st.contentLines = nil
	st.contentTarget = ""
	st.contentLoading = false
	st.contentErr = nil
	st.contentList = ui.ListState{}
	st.contentSel = -1
}

// resetForModeChange clears the tree and content state when the detail pane
// leaves the single-commit view — a comparison, several commits, or no
// selection — so nothing of one commit can surface under another through a
// mode round trip.
func (st *historyFilesView) resetForModeChange() {
	st.commit = ""
	st.clearTree()
	st.clearContent()
	st.selFile = ""
}

// resetHistoryFilesForModeChange cancels any in-flight all-files reads and
// clears their transient state when the detail pane is outside single-commit
// mode. Once cleared it is a no-op so steady frames in comparison, multi-select
// or empty-selection modes do no work and never repeatedly cancel reads.
func (a *app) resetHistoryFilesForModeChange() {
	st := &a.historyView.filesView
	if st.commit == "" && st.treeCommit == "" && st.treeReqCommit == "" &&
		st.treeIndex == nil && !st.treeLoading && st.treeErr == nil &&
		st.selFile == "" && st.contentPath == "" && st.contentCommit == "" &&
		!st.contentLoading && st.contentErr == nil && st.focusFolder == "" {
		return
	}
	a.session.CancelRead(historyFilesTreeScope)
	a.session.CancelRead(historyFilesContentScope)
	st.resetForModeChange()
}

// historyFilesCommitChanged tells the all-files state the selection moved to
// commit hash: the tree and content of the commit before leave, while the
// expansion set and the selected file's path stay — the new tree's arrival
// validates the path against its entries. A hash the state already belongs
// to is a no-op, so re-choosing the same commit re-reads nothing.
func (a *app) historyFilesCommitChanged(hash string) {
	st := &a.historyView.filesView
	if st.commit == hash {
		return
	}
	st.commit = hash
	st.clearTree()
	st.clearContent()
}

// startHistoryFilesTreeRead begins the asynchronous read of the commit's
// whole tree under the fixed history-files-tree scope. The nested index is
// built inside the worker, so the UI thread only flattens rows. Results of
// superseded reads are discarded by session.Read itself; done additionally
// checks the request still is for the same commit before applying, so a
// result landing after the selection moved on — or after the user left for
// Changes, where no new read ever supersedes this one — is dropped.
func (a *app) startHistoryFilesTreeRead(hash string) {
	hv := &a.historyView
	st := &hv.filesView
	st.treeReqCommit = hash
	st.treeLoading = true
	st.treeErr = nil
	started := session.Read(a.session, historyFilesTreeScope, func(repo *git.Repo) (*historyFilesIndex, error) {
		entries, err := repo.Tree(hash)
		if err != nil {
			return nil, err
		}
		return buildHistoryFilesIndex(entries), nil
	}, func(index *historyFilesIndex, err error) {
		if st.treeReqCommit != hash || hv.sel != hash {
			// The selection moved on without starting another tree read:
			// this result is stale no matter what the sequence says.
			return
		}
		st.treeLoading = false
		if err != nil {
			st.treeErr = err
			st.treeIndex = nil
			st.treeCommit = ""
			return
		}
		st.treeErr = nil
		st.treeIndex = index
		st.treeCommit = hash
		st.flat = historyFilesFlatCache{}
		// The selection survives the commit switch only while the new tree
		// still has the file; its content is re-read for this commit.
		if st.selFile != "" {
			if entry, ok := index.lookup(st.selFile); ok {
				a.selectHistoryFilesEntry(entry)
			} else {
				st.selFile = ""
			}
		}
	})
	if !started {
		st.treeLoading = false
	}
}

// selectHistoryFilesEntry shows the entry in the content pane. Submodule
// entries and files past the inline size limit never read a blob: their
// pane answers without one. Everything else reads the entry's blob in the
// background under the history-file-content scope. Selecting the file whose
// content — settled or in flight — already is exactly this entry at this
// commit is a no-op, so keyboard travel across rows never re-reads.
func (a *app) selectHistoryFilesEntry(entry git.TreeEntry) {
	hv := &a.historyView
	st := &hv.filesView
	commit := hv.sel
	st.selFile = entry.Path
	if st.contentPath == entry.Path && st.contentCommit == commit {
		if st.contentLoading || st.contentErr == nil {
			return
		}
	}
	path := entry.Path
	st.clearContent()
	switch {
	case entry.Mode == "160000":
		a.session.CancelRead(historyFilesContentScope)
		st.contentKind = historyContentSubmodule
		st.contentPath, st.contentCommit = path, commit
	case entry.Size > defaultMaxDiffBytes:
		a.session.CancelRead(historyFilesContentScope)
		st.contentKind = historyContentTooLarge
		st.contentPath, st.contentCommit = path, commit
	default:
		st.contentLoading = true
		started := session.Read(a.session, historyFilesContentScope, func(repo *git.Repo) (historyFilesContentResult, error) {
			data, err := repo.Blob(entry.Hash)
			if err != nil {
				return historyFilesContentResult{}, err
			}
			return classifyHistoryFilesContent(entry, data), nil
		}, func(res historyFilesContentResult, err error) {
			if st.selFile != path || hv.sel != commit {
				// The selection moved on: a newer file's read or the eager
				// clear owns the pane now.
				return
			}
			st.contentLoading = false
			if err != nil {
				st.contentErr = err
				st.contentPath, st.contentCommit = path, commit
				return
			}
			st.contentErr = nil
			st.contentKind = res.kind
			st.contentLines = res.lines
			st.contentTarget = res.target
			st.contentPath, st.contentCommit = path, commit
		})
		if !started {
			st.contentLoading = false
		}
	}
}

// historyFilesContentResult is the background-worker payload of one blob
// read: the classification the pane shows, with the text lines already
// split and cleaned so the UI thread never scans the content again.
type historyFilesContentResult struct {
	kind   historyContentKind
	lines  []string
	target string
}

// classifyHistoryFilesContent decides what the blob of one entry is: a
// symlink's target, an empty file, a binary file — a NUL within the first
// 8000 bytes — or text. Text lines split on line feeds with nothing after a
// trailing one counting as a line, the carriage return of a CRLF ending
// stripped, and bytes that are not valid UTF-8 replaced by the replacement
// character.
func classifyHistoryFilesContent(entry git.TreeEntry, data []byte) historyFilesContentResult {
	if entry.Mode == "120000" {
		return historyFilesContentResult{kind: historyContentSymlink, target: string(data)}
	}
	if len(data) == 0 {
		return historyFilesContentResult{kind: historyContentEmpty}
	}
	probe := data
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	for _, b := range probe {
		if b == 0 {
			return historyFilesContentResult{kind: historyContentBinary}
		}
	}
	text := strings.ToValidUTF8(string(data), "�")
	parts := strings.Split(text, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	lines := make([]string, len(parts))
	for i, line := range parts {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return historyFilesContentResult{kind: historyContentText, lines: lines}
}

// setHistoryFilesFolderExpanded records the expansion choice of one folder
// row, keyed by the folder's full path. A choice already in effect is a
// no-op, so Right on an open folder and Left on a collapsed one keep the
// derivation cached.
func (a *app) setHistoryFilesFolderExpanded(folderPath string, expanded bool) {
	st := &a.historyView.filesView
	if st.expanded == nil {
		st.expanded = map[string]bool{}
	}
	if st.expanded[folderPath] == expanded {
		return
	}
	st.expanded[folderPath] = expanded
	st.expandRev++
}

// historyAllFilesTree renders the left pane of the all-files view: the
// commit's whole tree as one virtual list of folder and file rows. The read
// starts when the pane first shows for a commit; while it runs the pane
// shows its progress, a failure the error, an empty tree the empty text.
func (a *app) historyAllFilesTree(c *ui.Context, p palette) {
	hv := &a.historyView
	st := &hv.filesView
	if hv.sel != "" && st.treeReqCommit != hv.sel && !st.treeLoading {
		a.startHistoryFilesTreeRead(hv.sel)
	}
	switch {
	case hv.sel == "":
		// Nothing selected; the info section above reports the empty state.
	case st.treeErr != nil:
		ui.Column(c.Key("history-files-tree-error")).Padding(8, 14).Gap(4).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, "Could not list files: "+git.RedactText(st.treeErr.Error())).FontSize(11.5).TextColor(p.danger)
		})
	case st.treeIndex == nil:
		ui.Row(c.Key("history-files-tree-loading")).Padding(8, 14).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, "Loading files…").FontSize(11.5).TextColor(p.faint).SingleLine()
		})
	case len(st.treeIndex.byPath) == 0:
		ui.Row(c.Key("history-files-tree-empty")).Padding(8, 14).FillWidth().Shrink(0).Children(func() {
			ui.Text(c, "No files").FontSize(11.5).TextColor(p.faint).SingleLine()
		})
	default:
		a.historyAllFilesTreeList(c, p)
	}
}

// historyAllFilesTreeList renders the rows of the tree as one virtual list.
// The selection the list shows is derived fresh every frame: it rests on the
// focused folder while that folder is a row, and on the selected file while
// its row shows. Up and Down move between the rows through the list itself:
// landing on a file row selects the file for the content pane, landing on a
// folder row moves only the focus. Right expands a collapsed folder row and
// Left collapses an open one; a click, Space or Enter toggles it.
func (a *app) historyAllFilesTreeList(c *ui.Context, p palette) {
	hv := &a.historyView
	st := &hv.filesView
	cache := st.flat.lookup(st.treeIndex, st.expandRev, st.expanded)

	desired := -1
	if st.focusFolder != "" {
		if row, ok := cache.rowByFolder[st.focusFolder]; ok {
			desired = row
		} else {
			st.focusFolder = ""
		}
	}
	if desired < 0 && st.selFile != "" {
		if row, ok := cache.rowByFile[st.selFile]; ok {
			desired = row
		}
	}
	st.treeList.Key = func(row int) any {
		r := cache.rows[row]
		return historyFilesRowKey{folder: r.folder, path: r.fullPath}
	}
	st.treeList.Label = func(row int) string {
		r := cache.rows[row]
		if r.folder {
			return r.fullPath
		}
		return "File " + r.fullPath
	}
	st.treeList.Selected = &st.treeRowSel
	// Choose rather than a bare write: the selection is derived fresh every
	// frame, so the list's own tracking must never apply.
	st.treeList.Choose(desired)
	st.treeList.KeepAccent = true

	listTheme := *c.Theme()
	listTheme.Accent = ui.Transparent
	listTheme.SurfaceHover = ui.Transparent
	ui.Themed(c.Key("history-all-files-theme"), &listTheme).
		Grow(1).FillWidth().MinHeight(0).Background(ui.Transparent).
		Children(func() {
			list := ui.List(c.Key("history-all-files-scroll"), &st.treeList, len(cache.rows)).
				Grow(1).FillWidth().MinHeight(0).Padding(4, 0).
				Rows(func(r ui.ListRow) {
					a.historyAllFilesRow(r.Context, r.Hovered(), p, cache.rows[r.Index], r.Selected())
				})
			if list.Changed() && st.treeRowSel >= 0 && st.treeRowSel < len(cache.rows) {
				a.historyAllFilesRowChosen(cache.rows[st.treeRowSel])
			}
			if st.treeRowSel >= 0 && st.treeRowSel < len(cache.rows) {
				if row := cache.rows[st.treeRowSel]; row.folder {
					expanded := st.expanded[row.fullPath]
					if expanded {
						if st.treeList.Shortcut(c, 0, ui.KeyLeft) {
							a.setHistoryFilesFolderExpanded(row.fullPath, false)
						}
					} else if st.treeList.Shortcut(c, 0, ui.KeyRight) {
						a.setHistoryFilesFolderExpanded(row.fullPath, true)
					}
				}
			}
			// Space acts on the row the selection rests on: a folder row
			// activates as its click does, a file row previews its version
			// at the commit exactly as its Quick Look menu entry does. Focus
			// rests on the list for file rows or on a folder button inside
			// it, so the list stays in the focus chain and its non-yielding
			// shortcut always receives Space.
			if st.treeList.Shortcut(c, 0, ui.KeySpace) && st.treeRowSel >= 0 && st.treeRowSel < len(cache.rows) {
				if row := cache.rows[st.treeRowSel]; row.folder {
					a.activateHistoryAllFilesFolder(row)
				} else {
					a.quickLookFileRow(historyAllFilesOpenTarget(a, row.entry))
				}
			}
		})
}

// historyAllFilesRowChosen applies a selection the list reports: a file row
// becomes the selected file and its content loads; a folder row moves only
// the focus, the content of the file chosen before keeps showing.
func (a *app) historyAllFilesRowChosen(row historyFilesRow) {
	st := &a.historyView.filesView
	if row.folder {
		st.focusFolder = row.fullPath
		return
	}
	st.focusFolder = ""
	a.selectHistoryFilesEntry(row.entry)
}

// historyAllFilesRow builds one row of the tree, dispatching on the row
// kind.
func (a *app) historyAllFilesRow(c *ui.Context, hovered bool, p palette, row historyFilesRow, selected bool) {
	if row.folder {
		a.historyAllFilesFolderRow(c, hovered, p, row, selected)
		return
	}
	a.historyAllFilesFileRow(c, hovered, p, row, selected)
}

// historyAllFilesFolderRow renders one folder of the tree: its indentation,
// the expansion arrow and the bare name. Clicking the row, or pressing space
// or enter on it, toggles the expansion and rests the selection on the row.
// The row paints the selection the list hands it.
func (a *app) historyAllFilesFolderRow(c *ui.Context, hovered bool, p palette, row historyFilesRow, selected bool) {
	st := &a.historyView.filesView
	expanded := st.expanded[row.fullPath]

	b := ui.ButtonBase(c.Key("history-all-folder-" + row.fullPath)).
		FillWidth().
		MinWidth(0).
		Height(24).
		PaddingStart(14 + changesTreeIndent*float32(row.depth)).
		PaddingEnd(14).
		Gap(4).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Label("Folder " + row.fullPath).
		Expanded(expanded).
		FocusRing(false)
	bg := ui.Transparent
	switch {
	case selected:
		bg = p.selected
	case hovered || b.Hovered():
		bg = p.hover
	}
	b.Background(bg)
	b.Children(func() {
		ui.Box(c).Width(14).Shrink(0).Center().Children(func() {
			icon, fb := "chevron.down", fallbackDown
			if !expanded {
				icon, fb = "chevron.right", fallbackFwd
			}
			symbolIcon(c, icon, fb, 10, p.faint)
		})
		ui.Text(c, row.display).FontSize(11.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
	b.ContextMenu(func(m *ui.Menu) {
		a.historyAllFilesFolderMenu(m, row.fullPath)
	})
	if b.Clicked() {
		a.activateHistoryAllFilesFolder(row)
	}
}

// activateHistoryAllFilesFolder is the activation of a folder row of the
// all-files tree: the focus rests on it and its expansion toggles. The
// row's click and the Space the selection reaches it through share the one
// act.
func (a *app) activateHistoryAllFilesFolder(row historyFilesRow) {
	st := &a.historyView.filesView
	st.focusFolder = row.fullPath
	a.setHistoryFilesFolderExpanded(row.fullPath, !st.expanded[row.fullPath])
}

// historyAllFilesFileRow renders one entry of the tree: an icon for the
// entry's kind — submodule and symlink rows read apart from plain files —
// and the bare name, indented by depth. The list the row is in owns the
// interaction; the row only draws and carries the entry's context menu.
func (a *app) historyAllFilesFileRow(c *ui.Context, hovered bool, p palette, row historyFilesRow, selected bool) {
	r := ui.Row(c).
		Height(24).
		FillWidth().
		PaddingStart(14 + changesTreeIndent*float32(row.depth)).
		PaddingEnd(14).
		Gap(5).
		AlignItems(ui.Center)
	switch {
	case selected:
		r.Background(p.selected)
	case hovered:
		r.Background(p.hover)
	}
	entry := row.entry
	r.ContextMenu(func(m *ui.Menu) {
		a.historyAllFilesFileMenu(m, entry)
	})
	r.Children(func() {
		icon, fb := "doc", fallbackFileDoc
		switch entry.Mode {
		case "160000":
			icon, fb = "shippingbox", fallbackSubmodule
		case "120000":
			icon, fb = "link", fallbackLinkIcon
		}
		ui.Box(c).Width(14).Shrink(0).Center().Children(func() {
			symbolIcon(c, icon, fb, 10, p.faint)
		})
		ui.Text(c, row.display).FontSize(11.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}

// fallbackFileDoc is the geometric document glyph used for a plain file row
// on systems without SF Symbols.
var fallbackFileDoc = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M4 1.5h5l3 3v10H4v-13z"/><path d="M9 1.5v3h3"/></svg>`)

// fallbackLinkIcon is the geometric chain-link glyph of a symlink row used
// on systems without SF Symbols.
var fallbackLinkIcon = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M6.5 9.5a3 3 0 0 0 4.2 0l2-2a3 3 0 0 0-4.2-4.2l-1.2 1.2"/><path d="M9.5 6.5a3 3 0 0 0-4.2 0l-2 2a3 3 0 0 0 4.2 4.2l1.2-1.2"/></svg>`)

// historyFileContentPane renders the right pane of the all-files view in
// place of the diff panel: the selected file's content at the commit. The
// header names the file — middle-ellipsized — and its size; the body is the
// content state: the read's progress or failure, the reason there is
// nothing to show as lines, or the lines themselves.
func (a *app) historyFileContentPane(c *ui.Context, p palette) {
	hv := &a.historyView
	st := &hv.filesView
	if st.selFile == "" {
		placeholderCard(c, "Select a file to view its contents", "", "", p)
		return
	}
	// The entry's size fills the header once the tree it belongs to has
	// loaded; while it is still in flight the entry is unknown and the
	// header shows nothing for it.
	var entry git.TreeEntry
	if st.treeIndex != nil {
		entry, _ = st.treeIndex.lookup(st.selFile)
	}
	ui.Column(c.Key("history-file-content")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Row(c.Key("history-file-content-header")).Height(30).FillWidth().PaddingX(12).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, st.selFile).FontSize(12.5).FontWeight(600).TextColor(p.text).SingleLine().TruncateMiddle().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Spacer(c)
			ui.Text(c, formatDiffBytes(int(entry.Size))).FontSize(11).TextColor(p.faint).SingleLine().Shrink(0)
		})
		ui.Box(c).Height(1).FillWidth().Background(p.hairline).Shrink(0)
		switch {
		case st.contentLoading:
			placeholderCard(c, "Loading…", st.selFile, "", p)
		case st.contentErr != nil:
			ui.Column(c.Key("history-file-content-error")).Grow(1).FillWidth().Center().Padding(24).Gap(8).Children(func() {
				ui.Text(c, "Failed to load file").FontSize(16).FontWeight(600).TextColor(p.danger).TextAlign(ui.Center)
				ui.Text(c, git.RedactText(st.contentErr.Error())).FontSize(12.5).TextColor(p.muted).TextAlign(ui.Center).MaxWidth(520)
			})
		case st.contentPath != st.selFile:
			placeholderCard(c, "Loading…", st.selFile, "", p)
		default:
			a.historyFileContentBody(c, p, entry)
		}
	})
}

// historyFileContentBody renders the settled content of the selected file:
// the virtual list of its lines for a text file, or the one-line reason
// there is nothing to show as lines.
func (a *app) historyFileContentBody(c *ui.Context, p palette, entry git.TreeEntry) {
	st := &a.historyView.filesView
	switch st.contentKind {
	case historyContentSubmodule:
		placeholderCard(c, "Submodule at "+diffShortHash(entry.Hash), st.selFile, "", p)
	case historyContentTooLarge:
		placeholderCard(c, "This file is too large to show.", st.selFile, "", p)
	case historyContentSymlink:
		placeholderCard(c, "Symbolic link to "+st.contentTarget, st.selFile, "", p)
	case historyContentEmpty:
		placeholderCard(c, "Empty file", st.selFile, "", p)
	case historyContentBinary:
		placeholderCard(c, "Binary file", st.selFile, "", p)
	default:
		a.historyFileContentLines(c, p)
	}
}

// historyFileContentLines renders the lines of the selected file as a
// virtual list: the line number at the left, the line's text in the code
// font, each line single-line ellipsized, exactly as the blame rows draw
// them. Splitting and cleaning the lines happened in the background read,
// so drawing frames never scan the content.
func (a *app) historyFileContentLines(c *ui.Context, p palette) {
	st := &a.historyView.filesView
	st.contentList.Key = func(row int) any {
		return row + 1
	}
	st.contentList.Label = func(row int) string {
		return "Line " + strconv.Itoa(row+1)
	}
	st.contentList.Selected = &st.contentSel

	listTheme := *c.Theme()
	ui.Themed(c.Key("history-file-lines-theme"), &listTheme).
		Grow(1).FillWidth().MinHeight(0).Background(ui.Transparent).
		Children(func() {
			ui.List(c.Key("history-file-lines-scroll"), &st.contentList, len(st.contentLines)).
				Grow(1).FillWidth().MinHeight(0).Label("File Content").
				Rows(func(r ui.ListRow) {
					a.historyFileContentLineRow(r.Context, p, r.Index, st.contentLines[r.Index], len(st.contentLines))
				})
		})
}

// historyFileContentLineRow draws one line of the file: its number and its
// text. The monospace face follows the code font size preference exactly as
// the blame rows do, the row growing with it.
func (a *app) historyFileContentLineRow(c *ui.Context, p palette, index int, text string, total int) {
	rowHeight := float32(20)
	codeSize := float32(11.5)
	if sz := normalizedDiffFontSize(a.store.Settings()); sz > 0 {
		codeSize = sz
		rowHeight = max(rowHeight, sz+8.5)
	}
	numWidth := float32(len(strconv.Itoa(total)))*7 + 14
	ui.Row(c).
		Height(rowHeight).
		FillWidth().
		PaddingX(12).
		Gap(8).
		AlignItems(ui.Center).
		Children(func() {
			ui.Text(c, strconv.Itoa(index+1)).Font("monospace").FontSize(11).TextColor(p.faint).SingleLine().Width(numWidth).Shrink(0).TextAlign(ui.End)
			ui.Text(c, text).Font("monospace").FontSize(codeSize).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).Grow(1)
		})
}

// historyAllFilesOpenTarget is the open target of a file row of the
// all-files tree: the file's version at the commit the tree lists. A
// submodule entry is a commit object, not a blob — there is no file version
// to open — so its rows are disabled.
func historyAllFilesOpenTarget(a *app, entry git.TreeEntry) (bool, func(openFileAction)) {
	rev := a.historyView.sel
	path := entry.Path
	submodule := entry.Mode == "160000"
	return submodule, func(action openFileAction) {
		a.openCommittedFile(action, rev, path)
	}
}

// historyAllFilesFileMenu is the context menu of a file row of the tree:
// the open entries acting on the file's version at the tree's commit, then
// File History and Blame pinned at that commit, then Copy Path. A submodule
// entry has neither a blob to open nor a file to inspect: every entry but
// Copy Path is disabled on its rows.
func (a *app) historyAllFilesFileMenu(m *ui.Menu, entry git.TreeEntry) {
	hv := &a.historyView
	rev := hv.sel
	path := entry.Path
	submodule := entry.Mode == "160000"
	openDisabled, startOpen := historyAllFilesOpenTarget(a, entry)
	a.openFileMenuItems(m, openDisabled, startOpen)
	if m.Item("File History…").ID("file-history").Disabled(submodule).Chosen() {
		a.openFileInspector(pageHistory, inspectorModeHistory, path, rev)
	}
	if m.Item("Blame…").ID("file-blame").Disabled(submodule).Chosen() {
		a.openFileInspector(pageHistory, inspectorModeBlame, path, rev)
	}
	m.Separator()
	if m.Item("Copy Path").ID("file-copy-path").Chosen() {
		hv.filesView.clipboard = path
		hv.filesView.hasClipboard = true
	}
}

// historyAllFilesFolderMenu is the context menu of a folder row: Copy Path
// alone, copying the folder's repository-relative path.
func (a *app) historyAllFilesFolderMenu(m *ui.Menu, folderPath string) {
	hv := &a.historyView
	if m.Item("Copy Path").ID("folder-copy-path").Chosen() {
		hv.filesView.clipboard = folderPath
		hv.filesView.hasClipboard = true
	}
}
