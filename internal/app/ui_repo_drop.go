package app

import (
	"os"

	"github.com/egoist/mygo/ui"
	"github.com/zhdsmy/branchline/internal/store"
)

// repoDropTarget makes the window's outermost row accept files dragged in
// from other apps, as a folder from Finder: files hovering the window paint
// a two pixel inner accent stroke over the children without shifting layout,
// and a dropped folder goes through exactly the add-and-open flow of Add
// Local Repository. The view skips the target while a dialog is open, so the
// hover highlight clears and a drop falls through unanswered.
//
// What was dropped cannot be inspected before the drop — the toolkit hands
// over only paths — so the highlight shows for any files, and the first
// checks run after it: several paths at once, or one path that is not a
// folder, are refused with a toast without adding anything. Reading whether
// the path is a folder touches the file system, so it joins the root lookup
// of addLocalRepoAt inside the same background worker; the UI thread never
// stats the disk.
func (a *app) repoDropTarget(e ui.Element) {
	over := e.FileDragOver()
	if over {
		accent := a.pal.accent
		e.DrawOver(func(p *ui.Painter, r ui.Rect) {
			p.Stroke(r, accent, 0, 2)
		})
	}
	paths := e.DroppedFiles()
	if len(paths) == 0 {
		return
	}
	if len(paths) > 1 {
		a.toast = "Drop one folder at a time."
		return
	}
	dir := paths[0]
	st := a.reposUI()
	origin := a.currentTab()
	var prefs store.Settings
	if a.store != nil {
		prefs = a.store.Settings()
	}
	a.spawn(func() {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			a.post(func() {
				a.toast = "Drop a folder to add it as a repository."
			})
			return
		}
		a.addLocalRepoAt(st, origin, prefs, dir)
	})
}
