package app

import (
	"github.com/zhdsmy/branchline/internal/exttool"
	"github.com/zhdsmy/branchline/internal/store"
)

// scanInstalledEditors finds the editors installed on this Mac. It is a
// package-level variable so tests can substitute a scan of their own folders
// — the real one only reads the file system, but a test must count its runs.
var scanInstalledEditors = func() []exttool.Editor {
	return exttool.ScanEditors(exttool.EditorSearchDirs())
}

// scanGeneralEditors looks for installed editors in the background for the
// General settings page, which a per-frame render must never do itself. The
// result posts back to the UI thread and is cached on the settings state;
// the generation discards a late answer a newer scan already superseded —
// for example one posted after the window closed and opened again, where the
// fresh scan's own answer is the one the page should show.
func (a *app) scanGeneralEditors() {
	s := &a.settings
	s.editorScanGen++
	gen := s.editorScanGen
	s.editorsReady = false
	s.editorApps = nil
	scan := scanInstalledEditors
	a.spawn(func() {
		editors := scan()
		a.post(func() {
			if gen != s.editorScanGen {
				return
			}
			s.editorApps = editors
			s.editorsReady = true
			if a.settingsWin != nil {
				a.settingsWin.Invalidate()
			}
		})
	})
}

// openInEditor opens a local repository's folder in the editor the settings
// choose: the saved editor when it is still installed, otherwise the first
// one found. The settings are read on the UI thread, never by the worker,
// as every background task of the switcher does; the scan and the launch
// run in the background since both touch the file system or start a process.
// Like Open in Terminal this only ever surfaces a toast: it is no git
// action, so the session never turns busy and no action error records it.
func (a *app) openInEditor(r store.Repo) {
	if a.store == nil {
		return
	}
	saved := a.store.Settings().Editor
	runOpen := exttool.RunOpen
	if st := a.reposUI(); st.openEditorAppFn != nil {
		runOpen = st.openEditorAppFn
	}
	scan := scanInstalledEditors
	a.spawn(func() {
		choice := exttool.EditorChoice(saved, scan())
		if choice.Name == "" {
			a.post(func() {
				a.toast = exttool.NoSupportedEditorToast()
			})
			return
		}
		if err := runOpen(choice.Path, r.Path); err != nil {
			a.post(func() {
				a.toast = "Could not open " + choice.Name + ": " + err.Error()
			})
		}
	})
}
