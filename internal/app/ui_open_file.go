// Opening a file of a changed-file row outside the app: the Open, Open
// With… and Quick Look entries heading the context menus of the History
// detail, the two-commit comparison and Local Changes. A version of a commit
// has no file on this Mac, so it reads out as a read-only snapshot first;
// a file of Local Changes in a repository of this machine opens as the
// working-tree file itself, while one on a server reads its working-tree
// version over the connection into a snapshot the same way.
package app

import (
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/exttool"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// openFileAction is the way a file row's version leaves the app: in the
// default application, in an application the user picks, or in the Quick
// Look panel.
type openFileAction int

const (
	openFileDefault openFileAction = iota
	openFileWithApp
	openFileQuickLook
)

// openFileState is the per-app run state of opening files outside the app.
// All fields are owned by the UI thread. The injected seams survive every
// reset because they never reset: tests replace them before the state is
// first used and capture every open, preview and application choice instead
// of ever launching a real application or showing a real dialog.
type openFileState struct {
	// open is the default application opening a file; nil uses
	// mygo.Shell.OpenPath.
	open func(string) error
	// preview is the Quick Look panel opening a file; nil uses
	// mygo.Shell.PreviewItem.
	preview func(string) error
	// openWith runs open -a of one application on a file; nil uses
	// runTerminalOpen.
	openWith func(appPath, file string) error
	// pickApp asks the user for the application of Open With…; nil uses
	// pickOpenWithApp.
	pickApp func(*mygo.Window) (string, error)

	// picking is one Open With… application picker out: a second choice of
	// Open With… while it is showing does nothing.
	picking bool
}

// openFileUI returns the app's state of opening files, creating it on first
// use — the first time one of the entries is chosen.
func openFileUI(a *app) *openFileState {
	return appFeatureState(a, func() *openFileState { return &openFileState{} })
}

// pickOpenWithApp is the system open dialog of Open With…: one application
// of /Applications, packages staying single files the application open can
// be named by. It runs inside a background worker, never on the UI thread;
// tests replace openFileState.pickApp instead.
func pickOpenWithApp(parent *mygo.Window) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      parent,
		Title:       "Open With",
		DefaultPath: "/Applications",
		ButtonLabel: "Open",
		Filters: []mygo.FileFilter{
			{Name: "Applications", Extensions: []string{"app"}},
		},
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}
	return paths[0], nil
}

// openFileMenuItems heads a changed-file row's context menu with Open, Open
// With… and Quick Look and the separator closing their group. deleted
// disables all three: a file the working tree no longer has has nothing to
// open — the versions of a commit always exist, so their rows pass false.
func (a *app) openFileMenuItems(m *ui.Menu, deleted bool, start func(openFileAction)) {
	disabled := deleted || !a.session.HasRepo()
	if m.Item("Open").ID("file-open").Disabled(disabled).Chosen() {
		start(openFileDefault)
	}
	if m.Item("Open With…").ID("file-open-with").Disabled(disabled).Chosen() {
		start(openFileWithApp)
	}
	if m.Item("Quick Look").ID("file-quick-look").Disabled(disabled).Chosen() {
		start(openFileQuickLook)
	}
	m.Separator()
}

// quickLookFileRow is the Space of one file row: the same Quick Look the
// row's context menu offers, answered by the same target. A row whose
// entries are disabled — or a window with no repository open, the condition
// the menu grays the entries with — answers nothing: no panel and no toast,
// as pressing a key a row cannot act on means nothing.
func (a *app) quickLookFileRow(disabled bool, start func(openFileAction)) {
	if disabled || !a.session.HasRepo() {
		return
	}
	start(openFileQuickLook)
}

// openCommittedFile starts opening the version of path at rev in the chosen
// way: a file the commit deleted opens at its first parent instead, which
// the caller passes as rev, and a renamed file reads at its new path, which
// the caller passes as path. The revision, path and snapshot parent are
// captured on the UI thread — as is the repository the click happened in,
// which serves the read even after the user has switched to another one —
// while the content read and the snapshot write run in one background
// worker. The snapshot is never deleted: the application reading it is out
// of the app's hands, so the stale-snapshot sweep of the external diff
// integration owns its removal.
func (a *app) openCommittedFile(action openFileAction, rev, filePath string) {
	repo := a.session.Repo()
	if repo == nil {
		return
	}
	parent := externalDiffUI(a).snapshotParent
	produce := func() (string, error) {
		data, err := repo.BlobContent(git.BlobSide{Rev: rev, Path: filePath})
		if err != nil {
			return "", err
		}
		return writeOpenSnapshot(parent, filePath, data)
	}
	a.startOpenFile(action, filePath, produce)
}

// openLocalChangeFile starts opening a file of Local Changes in the chosen
// way. A repository of this machine hands the working-tree file itself to
// the application after a stat proves it is still a regular file — a
// submodule's directory is not one, nor is the path of a file deleted behind
// the menu's back — while a repository on a server reads the server's
// working-tree file into a read-only snapshot here, because no application
// of this Mac could reach the server's path.
func (a *app) openLocalChangeFile(action openFileAction, f git.FileChange) {
	repo := a.session.Repo()
	if repo == nil || f.Status == 'D' {
		return
	}
	filePath := f.Path
	if a.session.Meta().Kind == store.SSH {
		parent := externalDiffUI(a).snapshotParent
		produce := func() (string, error) {
			data, err := repo.BlobContent(git.BlobSide{Rev: "worktree", Path: filePath})
			if err != nil {
				return "", err
			}
			return writeOpenSnapshot(parent, filePath, data)
		}
		a.startOpenFile(action, filePath, produce)
		return
	}
	produce := func() (string, error) {
		root, err := repo.TopLevel()
		if err != nil {
			return "", err
		}
		full := filepath.Join(root, filepath.FromSlash(filePath))
		info, err := os.Stat(full)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file", filePath)
		}
		return full, nil
	}
	a.startOpenFile(action, filePath, produce)
}

// writeOpenSnapshot stores data as the read-only remote version of repoPath
// inside a fresh snapshot folder of parent, returning the file's path. The
// folder is left behind on purpose: when the application reading it is done
// is unknowable, so the sweep of stale snapshot folders owns the removal,
// failures included.
func writeOpenSnapshot(parent, repoPath string, data []byte) (string, error) {
	if parent == "" {
		parent = os.TempDir()
	}
	snap, err := exttool.NewSnapshot(parent)
	if err != nil {
		return "", err
	}
	return snap.Write("remote", repoPath, data, false)
}

// openFileErrToast formats the single failure toast for any step of opening
// a file, redacting credentials that may appear in git or system error text.
func openFileErrToast(name string, err error) string {
	return "Cannot open " + name + ": " + git.RedactText(err.Error())
}

// startOpenFile runs one open pipeline after its click on the UI thread:
// produce resolves the file to open in the background — reading a version
// into a snapshot, or checking the working-tree file is still there — and
// the opening then follows the action. The default application and the
// Quick Look panel are launch requests safe on the UI thread, exactly as
// the remote editing copies open, so their results post back and the seams
// run there; open -a is a process launch and runs in the worker. Every
// failure of the pipeline surfaces as one toast naming the file, and no
// step after it runs.
func (a *app) startOpenFile(action openFileAction, repoPath string, produce func() (string, error)) {
	st := openFileUI(a)
	open, preview, openWith := st.open, st.preview, st.openWith
	name := path.Base(repoPath)
	fail := func(err error) {
		msg := openFileErrToast(name, err)
		a.post(func() {
			a.toast = msg
		})
	}
	openDefault := func(file string) {
		var err error
		if open != nil {
			err = open(file)
		} else {
			err = mygo.Shell.OpenPath(file)
		}
		if err != nil {
			a.toast = openFileErrToast(name, err)
		}
	}
	openQuickLook := func(file string) {
		var err error
		if preview != nil {
			err = preview(file)
		} else {
			err = mygo.Shell.PreviewItem(file)
		}
		if err != nil {
			a.toast = openFileErrToast(name, err)
		}
	}
	switch action {
	case openFileWithApp:
		if st.picking {
			return
		}
		st.picking = true
		pick := st.pickApp
		if pick == nil {
			pick = pickOpenWithApp
		}
		win := a.win
		a.spawn(func() {
			appPath, err := pick(win)
			if err != nil {
				msg := openFileErrToast(name, err)
				a.post(func() {
					st.picking = false
					a.toast = msg
				})
				return
			}
			a.post(func() {
				st.picking = false
			})
			if appPath == "" {
				// Canceling the picker ends the whole flow: nothing is read,
				// no snapshot folder is created and nothing opens.
				return
			}
			file, err := produce()
			if err != nil {
				fail(err)
				return
			}
			launch := openWith
			if launch == nil {
				launch = runTerminalOpen
			}
			if err := launch(appPath, file); err != nil {
				fail(err)
			}
		})
	case openFileQuickLook:
		a.spawn(func() {
			file, err := produce()
			if err != nil {
				fail(err)
				return
			}
			a.post(func() { openQuickLook(file) })
		})
	default:
		a.spawn(func() {
			file, err := produce()
			if err != nil {
				fail(err)
				return
			}
			a.post(func() { openDefault(file) })
		})
	}
}
