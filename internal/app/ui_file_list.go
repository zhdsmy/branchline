package app

import (
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sliceid"
)

// changedFileList renders the files of a commit or a comparison as a
// virtual list: only the rows in view are built, so a frame costs the same
// however many files the commit changed. sel is the view's file selection,
// which the list owns while it shows: clicking a row — or moving to it with
// the arrow keys — writes it, and the list's Changed then runs selectFile
// for the views to load the file's diff. Choosing the row already chosen
// reports no change, so a second click never reloads a diff.
//
// The rows paint the selection themselves in the neutral wash, exactly as
// the hand-rolled rows did; the list's own selection and hover fills are
// made transparent in the theme copy, so nothing paints twice and the
// inactive-window fade the accent would take never shows. The scroll state
// is the caller's; resetting it together with the file selection puts the
// list back at its first row, and the state never survives its files.
//
// menu is the context menu of a row (nil for none) and selectFile the
// action of choosing one. What differs between the three views — the diff
// they load and whether rows carry a menu at all — stays in those handlers;
// the rows themselves are identical. resolve is the open target of a row,
// nil where the rows offer no opening at all: with it, Space on the list
// previews the selected row exactly as the row's Quick Look menu entry
// does, while nothing in the row needs opening stays silent.
func (a *app) changedFileList(c *ui.Context, state *ui.ListState, files []git.FileChange, p palette, sel *int, menu func(m *ui.Menu, f git.FileChange), selectFile func(i int, f git.FileChange), resolve fileOpenResolver) {
	keys := fileRowKeys(files)
	state.Key = func(row int) any { return keys[row] }
	state.Label = func(row int) string { return "File " + files[row].Path }
	state.Selected = sel
	// The rows paint the selection themselves and the theme copy below makes
	// the list's own fills transparent, so the accent never shows; KeepAccent
	// keeps the list in that (invisible) accent even without the focus, where
	// it would otherwise paint its unfocused-selection gray underneath the
	// row's own translucent wash and darken the chosen row.
	state.KeepAccent = true

	listTheme := *c.Theme()
	listTheme.Accent = ui.Transparent
	listTheme.SurfaceHover = ui.Transparent
	ui.Themed(c.Key("files-theme"), &listTheme).
		Grow(1).FillWidth().MinHeight(0).Background(ui.Transparent).
		Children(func() {
			list := ui.List(c.Key("files-scroll"), state, len(files)).
				Grow(1).FillWidth().MinHeight(0).Padding(4, 0).
				Rows(func(r ui.ListRow) {
					changedFileRow(r.Context, r.Hovered(), p, files[r.Index], r.Selected(), menu)
				})
			if list.Changed() && *sel >= 0 && *sel < len(files) {
				selectFile(*sel, files[*sel])
			}
			if resolve != nil && state.Shortcut(c, 0, ui.KeySpace) && *sel >= 0 && *sel < len(files) {
				a.quickLookFileRow(resolve(a, files[*sel]))
			}
		})
}

// fileRowKey is the key of a row git reports twice for one path: the path
// and the row's status letter — as a file removed from the index but kept
// on disk, which is deleted among the tracked changes and untracked at
// once — plus the row's place among the path's rows, so rows identical in
// both still key apart and can never panic the list.
type fileRowKey struct {
	path   string
	status byte
	n      int
}

// fileRowKeys keys every row of the list. A path only one row shows keys
// by the path alone, so the row keeps its key — and with it the list's
// selection — when the file's status letter changes under it, as a
// modified file deleted on disk does. The path's first row keeps the plain
// key when git reports it twice, and the further rows key by path, status
// and place; the list requires unique keys, and two rows of one key panic
// the frame.
//
// The derivation is one pass over the files, so it runs once per file
// slice rather than once a frame: the virtual list's frames cost the same
// however many files the commit changed. The memo keys on the slice
// itself, as the views' derivations do — a reload replaces the slice
// wholesale rather than mutating it — and keeps it whole, so a later slice
// can never reuse its backing array and read the keys of another list.
func fileRowKeys(files []git.FileChange) []any {
	fileRowKeyMemo.mu.Lock()
	defer fileRowKeyMemo.mu.Unlock()
	if fileRowKeyMemo.valid && sliceid.Same(fileRowKeyMemo.src, files) {
		return fileRowKeyMemo.keys
	}
	keys := deriveFileRowKeys(files)
	fileRowKeyMemo.valid = true
	fileRowKeyMemo.src = files
	fileRowKeyMemo.keys = keys
	return keys
}

// fileRowKeyMemo is the one-entry cache behind fileRowKeys: the file slice
// the keys were derived from, retained whole, and the keys. Frames of an
// unchanged file list hit it and derive nothing. The lists of one window
// never alternate in a frame — a page shows one at a time — so one entry
// misses only on the load replacing the slice. The mutex is for the tests
// driving windows of their own; the view thread holds it for nanoseconds.
var fileRowKeyMemo struct {
	mu    sync.Mutex
	valid bool
	src   []git.FileChange
	keys  []any
}

// deriveFileRowKeys builds the row keys of one file list, as fileRowKeys
// describes them.
func deriveFileRowKeys(files []git.FileChange) []any {
	counts := make(map[string]int, len(files))
	dups := false
	for _, f := range files {
		counts[f.Path]++
		if counts[f.Path] > 1 {
			dups = true
		}
	}
	keys := make([]any, len(files))
	if !dups {
		for i, f := range files {
			keys[i] = f.Path
		}
		return keys
	}
	seen := make(map[string]int, len(files))
	for i, f := range files {
		seen[f.Path]++
		if counts[f.Path] == 1 || seen[f.Path] == 1 {
			keys[i] = f.Path
		} else {
			keys[i] = fileRowKey{path: f.Path, status: f.Status, n: seen[f.Path]}
		}
	}
	return keys
}

// changedFileRow renders one file row: the status badge, the path — both
// paths of a rename — and the selected or hovered background. The list the
// row is in owns the interaction; the row only draws, and carries the
// context menu where the view gives one.
func changedFileRow(c *ui.Context, hovered bool, p palette, f git.FileChange, selected bool, menu func(m *ui.Menu, file git.FileChange)) {
	row := ui.Row(c).
		Height(24).
		FillWidth().
		PaddingX(14).
		Gap(7).
		AlignItems(ui.Center)
	switch {
	case selected:
		row.Background(p.selected)
	case hovered:
		row.Background(p.hover)
	}
	if menu != nil {
		row.ContextMenu(func(m *ui.Menu) {
			menu(m, f)
		})
	}
	row.Children(func() {
		col := historyStatusColor(p, f.Status)
		ui.Box(c).Size(16, 16).Radius(4).Background(col.Alpha(0.18)).Center().Shrink(0).Children(func() {
			ui.Text(c, string(f.Status)).FontSize(9.5).FontWeight(700).TextColor(col).SingleLine()
		})
		name := f.Path
		if f.OrigPath != "" && f.OrigPath != f.Path {
			name = f.OrigPath + " → " + f.Path
		}
		ui.Text(c, name).FontSize(11.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}

// changedFileTreeRow renders one file row of a tree view: the same status
// badge, background and context menu as the flat row, but indented by the
// row's depth and displaying the tree's display name — the bare file name,
// with the original path of a rename after the arrow — because the folders
// are rows of their own.
func changedFileTreeRow(c *ui.Context, hovered bool, p palette, r changesTreeRow, selected bool, menu func(m *ui.Menu, file git.FileChange)) {
	f := r.file
	row := ui.Row(c).
		Height(24).
		FillWidth().
		PaddingStart(14 + changesTreeIndent*float32(r.depth)).
		PaddingEnd(14).
		Gap(7).
		AlignItems(ui.Center)
	switch {
	case selected:
		row.Background(p.selected)
	case hovered:
		row.Background(p.hover)
	}
	if menu != nil {
		row.ContextMenu(func(m *ui.Menu) {
			menu(m, f)
		})
	}
	row.Children(func() {
		col := historyStatusColor(p, f.Status)
		ui.Box(c).Size(16, 16).Radius(4).Background(col.Alpha(0.18)).Center().Shrink(0).Children(func() {
			ui.Text(c, string(f.Status)).FontSize(9.5).FontWeight(700).TextColor(col).SingleLine()
		})
		ui.Text(c, r.display).FontSize(11.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
}
