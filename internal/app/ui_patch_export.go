package app

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// savePatchPathFn shows the system save panel for Save as Patch and returns
// the chosen path, or "" when the user cancels. It is a package-level
// variable so tests can substitute a picker that never shows the system
// dialog; callers read it on the UI thread before spawning so background
// workers never race with test swaps.
var savePatchPathFn = func(opts mygo.SaveDialogOptions) (string, error) {
	return mygo.Dialog.Save(opts)
}

// savePatchMenuItem is the commit context menu entry exporting the commit as
// a mailbox patch file. It disables exactly as Compare to Local Changes
// does: while a repository write is in flight the read would race the write,
// and before the first snapshot the repository answer the patch describes
// does not exist yet.
func (a *app) savePatchMenuItem(m *ui.Menu, cm git.Commit) {
	disabled := a.session.Busy() || !a.session.Loaded()
	if m.Item("Save as Patch…").Disabled(disabled).Chosen() {
		a.startPatchExport(cm)
	}
}

// startPatchExport runs the Save as Patch flow: ask where to save with the
// system save panel, then read the commit's mailbox patch and write it to
// the chosen path. Everything the workers need is captured here on the UI
// thread — the commit by value, the picker, the window — so neither worker
// reads interface state. The save panel blocks for as long as the user takes
// to answer it, so it runs in the background as pickParentFolder does; a
// cancel or an error of the panel ends the flow silently, without touching
// git or any file.
func (a *app) startPatchExport(cm git.Commit) {
	win := a.win
	pick := savePatchPathFn
	opts := mygo.SaveDialogOptions{
		Parent:      win,
		Title:       "Save as Patch",
		DefaultPath: git.PatchFileName(1, cm.Subject),
		Filters:     []mygo.FileFilter{{Name: "Patches", Extensions: []string{"patch"}}},
	}
	a.spawn(func() {
		path, err := pick(opts)
		if err != nil || path == "" {
			return
		}
		a.post(func() {
			a.exportPatch(cm.Hash, path)
		})
	})
}

// exportPatch reads the mailbox patch of hash in the background and writes
// it to path on this Mac, toasting the outcome. The write happens inside the
// read's worker, only after the read succeeded, so a failing git never
// creates or truncates the target. The scope keys on the target path: a
// second export to the same path supersedes the first instead of interleaving
// writes with it, while exports to different paths run independently.
func (a *app) exportPatch(hash, path string) {
	scope := "patch-export:" + path
	sessionRead(a.session, scope, func(repo *git.Repo) (struct{}, error) {
		patch, err := repo.FormatPatch(hash)
		if err != nil {
			return struct{}{}, err
		}
		if err := writePatchFile(path, patch); err != nil {
			return struct{}{}, err
		}
		return struct{}{}, nil
	}, func(_ struct{}, err error) {
		if err != nil {
			a.toast = "Cannot save patch: " + err.Error()
			return
		}
		a.toast = "Saved " + filepath.Base(path)
	})
}

// writePatchFile writes patch to path atomically: the content goes to a
// temporary file in the same directory first and is renamed over the target
// only once it is complete, so a write failing halfway never leaves half a
// patch behind and the target keeps its previous content until the rename.
// Any failure removes the temporary file.
func writePatchFile(path, patch string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	// On any failure after this the temporary file is removed; a successful
	// rename moves it to the target, where nothing removes it.
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(patch); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	complete = true
	return nil
}
