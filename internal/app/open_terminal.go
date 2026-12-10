package app

import (
	"os"

	"github.com/zhdsmy/branchline/internal/exttool"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// openInTerminal opens the repository in the terminal the settings choose:
// a local repository's folder opens in it directly, while an SSH repository
// goes through a self-deleting .command script that logs the terminal into
// the server and leaves the user's login shell in the repository's
// directory. The work runs in the background — open is a process launch —
// and only ever surfaces a toast: it is no git action, so the session never
// turns busy and no action error records it.
func (a *app) openInTerminal(r store.Repo) {
	if a.store == nil {
		return
	}
	// The settings are read on the UI thread, never by the worker, as every
	// background task of the switcher does.
	prefs := a.store.Settings()
	display, openApp := exttool.TerminalChoice(prefs.Terminal)
	runOpen := exttool.RunOpen
	if st := a.reposUI(); st.openTerminalAppFn != nil {
		runOpen = st.openTerminalAppFn
	}
	a.spawn(func() {
		target := r.Path
		script := ""
		if r.Kind == store.SSH {
			ex, ok := r.ExecutorFor(prefs).(*git.SSHExecutor)
			if !ok {
				a.post(func() {
					a.toast = "Could not open " + display + ": the repository's executor is not SSH"
				})
				return
			}
			path, err := exttool.WriteTerminalScript(ex)
			if err != nil {
				a.post(func() {
					a.toast = "Could not open " + display + ": " + err.Error()
				})
				return
			}
			script, target = path, path
		}
		if err := runOpen(openApp, target); err != nil {
			if script != "" {
				// The terminal never started, so nothing deletes the script;
				// drop it here rather than leave a login command behind.
				_ = os.Remove(script)
			}
			a.post(func() {
				a.toast = "Could not open " + display + ": " + err.Error()
			})
		}
	})
}

// openActiveInTerminal is the ⌃⌘T shortcut: Open in Terminal for the
// repository currently open, a no-op when there is none.
func (a *app) openActiveInTerminal() {
	if !a.session.HasRepo() {
		return
	}
	a.openInTerminal(a.session.Meta())
}

// showActiveInFinder is the ⌃⌘O shortcut: the row menu's Show in Finder for
// the repository currently open. A repository on a server has no folder the
// file manager could show, so the shortcut explains instead.
func (a *app) showActiveInFinder() {
	if !a.session.HasRepo() {
		return
	}
	meta := a.session.Meta()
	if meta.Kind == store.SSH {
		a.toast = "Show in Finder is only for repositories on this Mac."
		return
	}
	showInFinder(a.reposUI(), meta.Path)
}
