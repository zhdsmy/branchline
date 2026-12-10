package app

import (
	"fmt"
	"path"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/changesview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// historyTreeCache derives the rows of one changed-file tree from its file
// list and the collapse state, exactly as changesview.ListCache does for Local
// Changes: the derivation is valid only for the exact files slice it was
// built from, which the loads replace wholesale rather than mutate, so
// sharing a backing array and length proves the contents unchanged. The
// collapse set enters by revision: comparing the map every frame would cost
// what the tree saves. The indexes below are built once with the rows and
// answer the per-frame selection and click lookups without scanning the
// list.
type historyTreeCache struct {
	valid       bool
	listID      string
	files       []git.FileChange
	collapseRev uint64

	rows        []changesview.TreeRow
	rowByFile   map[string]int
	rowByFolder map[string]int
	flatByPath  map[string]int
}

// lookup returns the derivation for the list's files at collapseRev,
// building it when the identity, the slice or the revision moved on since
// the last build. Choosing another commit, swapping a comparison's
// direction, collapsing a folder and retrying a failed read each recompute
// the rows once; the frames in between reuse them without allocating.
func (c *historyTreeCache) lookup(listID string, files []git.FileChange, collapseRev uint64, collapsed map[string]bool) *historyTreeCache {
	if c.valid && c.listID == listID && sliceid.Same(c.files, files) && c.collapseRev == collapseRev {
		return c
	}
	c.valid = true
	c.listID = listID
	c.files = files
	c.collapseRev = collapseRev
	c.rows = changesview.BuildTree(files, collapsed, false)
	c.rowByFile = make(map[string]int, len(files))
	c.rowByFolder = make(map[string]int)
	for i, r := range c.rows {
		if r.Folder {
			c.rowByFolder[r.FullPath] = i
		} else {
			c.rowByFile[r.File.Path] = i
		}
	}
	c.flatByPath = make(map[string]int, len(files))
	for i, f := range files {
		c.flatByPath[f.Path] = i
	}
	return c
}

// rowOfFile is the row the selection rests on while file is the chosen one:
// its own row when it shows, the nearest collapsed ancestor folder when it
// is hidden inside one, or -1 when it is nowhere. The first ancestor found
// walking the path upward is the nearest one visible: an expanded ancestor
// would show everything above it, so no folder closer to the file can sit
// in the rows.
func (c *historyTreeCache) rowOfFile(filePath string) int {
	if row, ok := c.rowByFile[filePath]; ok {
		return row
	}
	for dir := path.Dir(filePath); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if row, ok := c.rowByFolder[dir]; ok {
			return row
		}
	}
	return -1
}

// historyTreeRowKey is the stable identity of one tree row: the folder's
// merged path or the file's path, distinguished by kind so a file never
// collides with the folder it sits in. It differs from the flat list's
// plain path keys, so switching the view never carries a selection index
// across by accident.
type historyTreeRowKey struct {
	folder bool
	path   string
}

// historyTreeView is the per-list state of one changed-file tree: the
// cached row derivation, the selected row, the folder focus and the identity
// of the file list the focus belongs to. The History page's three
// changed-file lists — the single commit's, the two-commit comparison's and
// the working-tree comparison's — each hold one, so the rows and the focus
// of one never leak into another; the single commit's is embedded in the
// history state itself.
type historyTreeView struct {
	// treeRows is the cached derivation of the tree rows, valid for one
	// list's files and one collapse revision.
	treeRows historyTreeCache
	// treeRowSel is the selected row of the tree, a row index rather than
	// the file index the flat list's selection is.
	treeRowSel int
	// treeFocus is the merged path of the folder row the selection rests on,
	// "" while it rests on the selected file.
	treeFocus string
	// treeListID is the identity of the file list the focus belongs to: the
	// commit hash of the single-commit list, the base and target hashes of a
	// two-commit comparison — swapping the direction is a new list — or the
	// commit hash of a working-tree comparison, whose refreshes keep the
	// focus while the focused folder and selected file stay present.
	treeListID string
}

// historyFileViewToggle renders the header icon button switching a
// changed-file list on the History page between the flat list and the tree.
// The three lists pass their own widget key and share the one view choice.
func (a *app) historyFileViewToggle(c *ui.Context, key string, p palette) {
	label := "Show as Tree"
	icon, fb := "list.bullet.indent", fallbackTreeList
	if a.historyView.treeMode {
		label = "Show as List"
		icon, fb = "list.bullet", fallbackFlatList
	}
	if iconBtn(c.Key(key), icon, fb, 13, p.muted, label, p).Clicked() {
		a.toggleHistoryTree()
	}
}

// toggleHistoryTree switches the changed-file lists between the flat list
// and the tree, as toggleChangesTree does for Local Changes: the view
// changes either way and the choice is then written to the repository's
// settings under its own field, a failed write surfacing as the settings
// toast while the view keeps the choice for this opening. The three lists of
// the History page share the one choice, so a toggle anywhere applies to
// each of them. The folder focus leaves with the view: the same file stays
// selected, and the diff keeps showing.
func (a *app) toggleHistoryTree() {
	hv := &a.historyView
	hv.treeMode = !hv.treeMode
	hv.treeFocus = ""
	hv.compare.tree.treeFocus = ""
	hv.compareLocal.tree.treeFocus = ""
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
	local := meta.Local
	local.Diff.HistoryFileListTree = hv.treeMode
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// setHistoryFolderCollapsed records the collapse choice of one folder row,
// keyed by the merged folder path. A choice already in effect is a no-op,
// so Right on an open folder and Left on a collapsed one keep the
// derivation cached.
func (a *app) setHistoryFolderCollapsed(folderPath string, collapsed bool) {
	hv := &a.historyView
	if hv.treeCollapsed == nil {
		hv.treeCollapsed = map[string]bool{}
	}
	if hv.treeCollapsed[folderPath] == collapsed {
		return
	}
	hv.treeCollapsed[folderPath] = collapsed
	hv.treeCollapseRev++
}

// historyFileTree renders the files of the selected commit grouped in
// folders: the single-commit instance of the shared tree, keyed on the
// commit and loading the commit's diffs, with the rows carrying the commit's
// context menu.
func (a *app) historyFileTree(c *ui.Context, p palette) {
	hv := &a.historyView
	a.historyFileTreeList(c, p, &hv.historyTreeView, hv.sel, hv.files, &hv.fileSel, &hv.fileList,
		func(m *ui.Menu, f git.FileChange) {
			a.historyFileContextMenu(m, hv.commit, f)
		},
		func(f git.FileChange) {
			if hv.sel != "" {
				hv.diff.Load(a.session, "history-diff", commitFileDiffRequest(hv.commit, f))
			}
		},
		historyFileOpenTarget)
}

// historyFileTreeList renders one changed-file list grouped in folders, as
// one virtual list of folder and file rows; the single commit, the two-commit
// comparison and the working-tree comparison each render their files through
// it with their own tree state, file selection, context menu and diff
// request. listID is the identity of the file list: the derivation and the
// folder focus belong to it, so a new list — another commit, another pair or
// a swapped direction — starts without the focus of the one before. The
// selection the list shows is derived from the file selection and the folder
// focus before the list builds: it rests on the folder treeFocus names while
// that folder is a row, and on the chosen file otherwise — its own row, or
// the nearest collapsed folder hiding it, so collapsing the folder of the
// selected file moves the selection onto the folder row while the diff keeps
// showing. Up and Down move between the rows through the list itself;
// landing on a file row loads its diff, landing on a folder row moves only
// the focus.
//
// resolve is the open target of a file row, nil where rows offer no opening:
// Space on the list previews the selected file row exactly as its Quick Look
// menu entry does, while on a folder row it activates the folder exactly as
// a click does.
func (a *app) historyFileTreeList(c *ui.Context, p palette, tv *historyTreeView, listID string, files []git.FileChange, fileSel *int, fileList *ui.ListState, menu func(m *ui.Menu, f git.FileChange), loadDiff func(f git.FileChange), resolve fileOpenResolver) {
	hv := &a.historyView
	cache := tv.treeRows.lookup(listID, files, hv.treeCollapseRev, hv.treeCollapsed)
	if tv.treeListID != listID {
		tv.treeListID = listID
		tv.treeFocus = ""
	}

	desired := -1
	if tv.treeFocus != "" {
		if row, ok := cache.rowByFolder[tv.treeFocus]; ok {
			desired = row
		} else {
			tv.treeFocus = ""
		}
	}
	if desired < 0 && *fileSel >= 0 && *fileSel < len(files) {
		desired = cache.rowOfFile(files[*fileSel].Path)
	}
	fileList.Key = func(row int) any {
		r := cache.rows[row]
		return historyTreeRowKey{folder: r.Folder, path: rowKeyPath(r)}
	}
	fileList.Label = func(row int) string {
		r := cache.rows[row]
		if r.Folder {
			return historyTreeFolderLabel(r)
		}
		return "File " + r.File.Path
	}
	fileList.Selected = &tv.treeRowSel
	// Choose rather than a bare write: the list otherwise takes a selection
	// left at the row it chose last for its item staying put, and moves it
	// with that item as rows come and go. Here the selection is derived
	// fresh every frame, so the list's own tracking must never apply.
	fileList.Choose(desired)
	// The rows paint the selection themselves and the theme copy below makes
	// the list's own fills transparent, so the accent never shows; KeepAccent
	// keeps the list in that (invisible) accent even without the focus, where
	// it would otherwise paint its unfocused-selection gray underneath the
	// row's own translucent wash and darken the chosen row.
	fileList.KeepAccent = true

	listTheme := *c.Theme()
	listTheme.Accent = ui.Transparent
	listTheme.SurfaceHover = ui.Transparent
	ui.Themed(c.Key("files-theme"), &listTheme).
		Grow(1).FillWidth().MinHeight(0).Background(ui.Transparent).
		Children(func() {
			list := ui.List(c.Key("files-scroll"), fileList, len(cache.rows)).
				Grow(1).FillWidth().MinHeight(0).Padding(4, 0).
				Rows(func(r ui.ListRow) {
					a.historyTreeRow(r.Context, r.Hovered(), p, tv, cache.rows[r.Index], r.Selected(), menu)
				})
			if list.Changed() && tv.treeRowSel >= 0 && tv.treeRowSel < len(cache.rows) {
				a.historyTreeRowChosen(tv, cache, tv.treeRowSel, fileSel, loadDiff)
			}
			// Right expands a collapsed folder row and Left collapses an open
			// one, on the row the selection rests on. A file row answers
			// neither: the keys move rows in an outline, but the tree rows
			// here carry no nesting of their own under a file.
			if tv.treeRowSel >= 0 && tv.treeRowSel < len(cache.rows) {
				if row := cache.rows[tv.treeRowSel]; row.Folder {
					collapsed := hv.treeCollapsed[row.FullPath]
					if collapsed {
						if fileList.Shortcut(c, 0, ui.KeyRight) {
							a.setHistoryFolderCollapsed(row.FullPath, false)
						}
					} else if fileList.Shortcut(c, 0, ui.KeyLeft) {
						a.setHistoryFolderCollapsed(row.FullPath, true)
					}
				}
			}
			// Space acts on the row the selection rests on: a folder row
			// activates as its click does, a file row previews as its Quick
			// Look menu entry does. Focus rests on the list for file rows or
			// on a folder button inside it, so the list stays in the focus
			// chain and its non-yielding shortcut always receives Space.
			if resolve != nil && fileList.Shortcut(c, 0, ui.KeySpace) && tv.treeRowSel >= 0 && tv.treeRowSel < len(cache.rows) {
				if row := cache.rows[tv.treeRowSel]; row.Folder {
					a.activateHistoryTreeFolder(tv, row)
				} else {
					a.quickLookFileRow(resolve(a, row.File))
				}
			}
		})
}

// rowKeyPath is the path half of a row's key: the merged path of a folder
// row, the file path of a file row.
func rowKeyPath(r changesview.TreeRow) string {
	if r.Folder {
		return r.FullPath
	}
	return r.File.Path
}

// historyTreeFolderLabel is the accessibility name of a folder row: its
// merged path and the count of files under it at every level.
func historyTreeFolderLabel(r changesview.TreeRow) string {
	noun := "files"
	if r.Count == 1 {
		noun = "file"
	}
	return fmt.Sprintf("%s, %d %s", r.FullPath, r.Count, noun)
}

// historyTreeRowChosen applies a selection the list reports: a file row
// becomes the chosen file and its diff loads; a folder row moves only the
// focus, the diff of the file chosen before keeps showing.
func (a *app) historyTreeRowChosen(tv *historyTreeView, cache *historyTreeCache, row int, fileSel *int, loadDiff func(f git.FileChange)) {
	r := cache.rows[row]
	if r.Folder {
		tv.treeFocus = r.FullPath
		return
	}
	tv.treeFocus = ""
	if flat, ok := cache.flatByPath[r.File.Path]; ok {
		*fileSel = flat
	}
	loadDiff(r.File)
}

// activateHistoryTreeFolder is the activation of a folder row: the focus
// rests on it and its collapse toggles. The row's click and the Space the
// selection reaches it through share the one act.
func (a *app) activateHistoryTreeFolder(tv *historyTreeView, row changesview.TreeRow) {
	tv.treeFocus = row.FullPath
	a.setHistoryFolderCollapsed(row.FullPath, !a.historyView.treeCollapsed[row.FullPath])
}

// historyTreeRow builds one row of a changed-file tree, dispatching on the
// row kind.
func (a *app) historyTreeRow(c *ui.Context, hovered bool, p palette, tv *historyTreeView, row changesview.TreeRow, selected bool, menu func(m *ui.Menu, f git.FileChange)) {
	if row.Folder {
		a.historyTreeFolderRow(c, hovered, p, tv, row, selected)
		return
	}
	changedFileTreeRow(c, hovered, p, row, selected, menu)
}

// historyTreeFolderRow renders one folder of the tree: its indentation,
// the collapse arrow, the merged name and the count of files under it at
// every level. Clicking the row, or pressing space or enter on it, toggles
// the collapse and rests the selection on the row; it carries no context
// menu. The row paints the selection the list hands it, so the folder
// hiding the selected file reads as the selected one. The button's name
// carries the Folder word the row's own list-item label does not, so a
// click by name lands on the control unambiguously.
func (a *app) historyTreeFolderRow(c *ui.Context, hovered bool, p palette, tv *historyTreeView, row changesview.TreeRow, selected bool) {
	hv := &a.historyView
	collapsed := hv.treeCollapsed[row.FullPath]

	b := ui.ButtonBase(c.Key("history-folder-" + row.FullPath)).
		FillWidth().
		MinWidth(0).
		Height(24).
		PaddingStart(14 + changesTreeIndent*float32(row.Depth)).
		PaddingEnd(14).
		Gap(4).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Label("Folder " + historyTreeFolderLabel(row)).
		Expanded(!collapsed).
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
			if collapsed {
				icon, fb = "chevron.right", fallbackFwd
			}
			symbolIcon(c, icon, fb, 10, p.faint)
		})
		ui.Text(c, row.Display).FontSize(11.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		ui.Spacer(c)
		noun := "files"
		if row.Count == 1 {
			noun = "file"
		}
		ui.Text(c, fmt.Sprintf("%d %s", row.Count, noun)).FontSize(11).TextColor(p.faint).SingleLine().Shrink(0)
	})
	if b.Clicked() {
		a.activateHistoryTreeFolder(tv, row)
	}
}
