package app

import (
	"os"

	"github.com/egoist/mygo/ui"
	"github.com/zhdsmy/branchline/internal/store"
)

// repoDropTarget makes the window's outermost row accept files dragged in
// from other apps, as a folder from Finder: files hovering the window frame
// it in a two pixel accent border, and a dropped folder goes through exactly
// the add-and-open flow of Add Local Repository. The view skips the target
// entirely while a dialog is open, so a drop then falls through unanswered.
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
		e.Border(2, a.pal.accent)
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
		a.addLocalRepoAt(st, prefs, dir)
	})
}
