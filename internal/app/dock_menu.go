package app

import (
	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// recentReposLimit is how many recently opened repositories the recent
// lists — the Dock menu and the File menu's Open Recent submenu — show.
const recentReposLimit = 10

// recentRepoEntry is one repository of the recent list: the store ID the
// click acts on and the exact label the menu item shows.
type recentRepoEntry struct {
	id    string
	label string
}

// recentRepoEntries computes the list the Dock menu and the File menu's
// Open Recent submenu share, so the two always agree: the most recently
// opened repositories in the store's own order, local and SSH alike, at
// most recentReposLimit entries. Repositories added by Scan for
// Repositories and never opened carry no opened time and are skipped — the
// list is about going back to what was open. Repositories sharing one name
// all carry their location after it, or the entries could not be told
// apart; the comparison counts only the entries inside the cap.
func recentRepoEntries(repos []store.Repo) []recentRepoEntry {
	names := map[string]int{}
	var list []store.Repo
	for _, r := range repos {
		if r.Opened.IsZero() {
			continue
		}
		if len(list) >= recentReposLimit {
			break
		}
		names[r.Name]++
		list = append(list, r)
	}
	entries := make([]recentRepoEntry, 0, len(list))
	for _, r := range list {
		label := r.Name
		if names[r.Name] > 1 {
			label += " — " + r.Location()
		}
		entries = append(entries, recentRepoEntry{id: r.ID, label: label})
	}
	return entries
}

// appDockMenu builds the menu the Dock icon shows above its standard items:
// the recent list, or nothing when no repository was ever opened, so with
// none the menu is simply empty. Every item remembers the repository it
// stands for: the list can change while the menu is open, and the click
// re-checks rather than trust the frame it was built in.
func (a *app) appDockMenu() *mygo.Menu {
	entries := recentRepoEntries(a.store.Repos())
	items := make([]*mygo.MenuItem, 0, len(entries))
	for _, e := range entries {
		id := e.id
		items = append(items, &mygo.MenuItem{
			ID:    "dock.repo." + id,
			Label: e.label,
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				a.openRecentRepo(id)
			},
		})
	}
	return mygo.NewMenu(items)
}

// openRecentRepo chooses a repository of a recent list — the Dock menu or
// the File menu's Open Recent submenu. The window always comes forward;
// what else happens depends on the moment the click arrives: with a dialog
// open switching would pile a second task on it, so the window is all the
// click does, and the repository already open is left alone. An entry the
// list no longer holds — the menu was built before it was removed — answers
// with a toast instead of opening anything. A recent-list click is a native
// menu event, not input of the window's content, so nothing builds a frame
// for it: the redraw is what makes the switch show.
func (a *app) openRecentRepo(id string) {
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
