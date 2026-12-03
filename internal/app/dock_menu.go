package app

import (
	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// dockMenuLimit is how many recently opened repositories the Dock menu lists.
const dockMenuLimit = 10

// appDockMenu builds the menu the Dock icon shows above its standard items:
// the most recently opened repositories, in the store's own order, local and
// SSH alike. Repositories added by Scan for Repositories and never opened
// carry no opened time and are skipped — the menu is about going back to
// what was open, so with none it is simply empty. Repositories sharing one
// name all carry their location after it, or the entries could not be told
// apart. Every item remembers the repository it stands for: the list can
// change while the menu is open, and the click re-checks rather than trust
// the frame it was built in.
func (a *app) appDockMenu() *mygo.Menu {
	repos := a.store.Repos()
	names := map[string]int{}
	var list []store.Repo
	for _, r := range repos {
		if r.Opened.IsZero() {
			continue
		}
		if len(list) >= dockMenuLimit {
			break
		}
		names[r.Name]++
		list = append(list, r)
	}
	items := make([]*mygo.MenuItem, 0, len(list))
	for _, r := range list {
		label := r.Name
		if names[r.Name] > 1 {
			label += " — " + r.Location()
		}
		id := r.ID
		items = append(items, &mygo.MenuItem{
			ID:    "dock.repo." + id,
			Label: label,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.dockOpenRepo(id)
			},
		})
	}
	return mygo.NewMenu(items)
}

// dockOpenRepo chooses a repository of the Dock menu. The window always comes
// forward; what else happens depends on the moment the click arrives: with a
// dialog open switching would pile a second task on it, so the window is all
// the click does, and the repository already open is left alone. An entry the
// list no longer holds — the menu was built before it was removed — answers
// with a toast instead of opening anything. A Dock menu click is a native
// menu event, not input of the window's content, so nothing builds a frame
// for it: the redraw is what makes the switch show.
func (a *app) dockOpenRepo(id string) {
	a.showMainWindow()
	if a.dialogOpen {
		return
	}
	if !a.switchRepoByID(id) {
		a.toast = "This repository is no longer in the list."
	}
	a.redraw()
}

// syncDockMenu installs the Dock menu of recent repositories once per frame —
// but only once per change: the store's revision moves on every save, so a
// frame whose comparison still matches the revision the installed menu was
// built at does nothing and allocates nothing. The first frame with a sink
// builds the startup menu. Reinstalling is the only refresh the Dock honors:
// mutating the menu in place would never reach it.
func (a *app) syncDockMenu() {
	if a.dockMenuSink == nil || a.store == nil {
		return
	}
	rev := a.store.ReposRev()
	if rev+1 == a.dockMenuRev {
		return
	}
	a.dockMenuRev = rev + 1
	a.dockMenuSink(a.appDockMenu())
}
