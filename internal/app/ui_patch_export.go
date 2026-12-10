package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// errPatchExportSuperseded marks a local write skipped because a newer export
// targeting the same path superseded it before rename.
var errPatchExportSuperseded = errors.New("patch export superseded")

// patchExportUIState coordinates concurrent local writes of Save as Patch:
// latest tracks the newest export sequence per cleaned destination path so a
// superseded export never overwrites a newer one, and ioMu serializes the
// background writes without ever blocking the UI thread. It is the window's:
// the file on disk is one whichever tab an export starts in, so only the
// export started last to a path counts.
type patchExportUIState struct {
	seqMu  sync.Mutex
	latest map[string]uint64
	ioMu   sync.Mutex
}

func patchExportUI(a *app) *patchExportUIState {
	return appFeatureState(a, func() *patchExportUIState {
		return &patchExportUIState{latest: map[string]uint64{}}
	})
}

func (st *patchExportUIState) nextSeq(key string) uint64 {
	st.seqMu.Lock()
	defer st.seqMu.Unlock()
	seq := st.latest[key] + 1
	st.latest[key] = seq
	return seq
}

func (st *patchExportUIState) isLatest(key string, seq uint64) bool {
	st.seqMu.Lock()
	defer st.seqMu.Unlock()
	return st.latest[key] == seq
}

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
	repoGen := a.session.Generation()
	opts := mygo.SaveDialogOptions{
		Parent:      win,
		Title:       "Save as Patch",
		DefaultPath: git.PatchFileName(1, cm.Subject),
		Filters:     []mygo.FileFilter{{Name: "Patches", Extensions: []string{"patch"}}},
	}
	post := a.postInTab()
	a.spawn(func() {
		path, err := pick(opts)
		if err != nil || path == "" {
			return
		}
		post(func() {
			if a.session.Generation() != repoGen {
				return
			}
			a.exportPatch(cm.Hash, path)
		})
	})
}

// copyPatchMenuItem is the commit context menu entry copying the commit's
// mailbox patch onto the clipboard. It disables exactly as Save as Patch
// does — the read is the same one, and it would race a write in flight or
// answer for a repository whose first snapshot is not in yet.
func (a *app) copyPatchMenuItem(m *ui.Menu, cm git.Commit) {
	disabled := a.session.Busy() || !a.session.Loaded()
	if m.Item("Copy as Patch").Disabled(disabled).Chosen() {
		hash := cm.Hash
		a.copyPatchReader(func(repo *git.Repo) (string, error) {
			return repo.FormatPatch(hash)
		})
	}
}

// copyFilePatchMenuItem is the changed-file row's entry copying the commit's
// patch of exactly this one file. The read is FormatPatchFiles with the
// file's paths: a rename or a copy passes both the original and the current
// path, because the path-limited git show spells the change as a rename only
// when both ends of it are inside the pathspec — the new path alone yields a
// patch that adds a file rather than moving it. It disables exactly as the
// commit menu's Copy as Patch does.
func (a *app) copyFilePatchMenuItem(m *ui.Menu, commit git.Commit, f git.FileChange) {
	disabled := a.session.Busy() || !a.session.Loaded()
	if m.Item("Copy as Patch").Disabled(disabled).Chosen() {
		hash := commit.Hash
		paths := []string{f.Path}
		if (f.Status == 'R' || f.Status == 'C') && f.OrigPath != "" && f.OrigPath != f.Path {
			paths = append(paths, f.OrigPath)
		}
		a.copyPatchReader(func(repo *git.Repo) (string, error) {
			return repo.FormatPatchFiles(hash, paths...)
		})
	}
}

// copyPatchReader reads a patch text through read in the background and
// copies it onto the clipboard. The read runs through session.Read like the
// Save as Patch export's — the same read function for the commit menu's
// entry — so a canceled, superseded or repo-switched read never copies
// anything, and a copy chosen twice keeps only the newer one's result. A
// patch over the size limit never reaches the clipboard: it would hold the
// clipboard with megabytes of text the Apply Patch dialog refuses to apply
// anyway. The write itself cannot happen here — neither the menu's choice
// nor this completion holds a *ui.Context — so the text is recorded for
// patchApplyDialog, which every frame of the main window passes, to write
// with the frame's own context.
func (a *app) copyPatchReader(read func(*git.Repo) (string, error)) {
	session.Read(a.session, "patch-copy", read, func(patch string, err error) {
		if err != nil {
			a.toast = "Cannot copy patch: " + strings.TrimSpace(git.RedactText(err.Error()))
			return
		}
		if len(patch) > patchFileSizeLimit {
			a.toast = "Cannot copy patch: it is larger than 16 MiB"
			return
		}
		out := patchClipboardWrites(a)
		out.write = patch
		out.writeReady = true
		a.toast = "Patch copied"
	})
}

// exportPatch reads the mailbox patch of hash in the background and writes
// it to path on this Mac, through the generic patch export of
// exportPatchReader.
func (a *app) exportPatch(hash, path string) {
	a.exportPatchReader(path, func(repo *git.Repo) (string, error) {
		return repo.FormatPatch(hash)
	})
}

// exportPatchReader reads a patch text through read in the background and
// writes it to path on this Mac, toasting the outcome. The read runs through
// session.Read without touching disk, so a canceled, superseded or
// repo-switched read never writes anything. Once the read succeeds on the UI
// thread, the local write runs serialized against other exports and checks
// the target path's sequence before creating the temporary file and before
// renaming, so an older export never overwrites a newer one to the same path
// and every completed write or failure reports its toast.
func (a *app) exportPatchReader(path string, read func(*git.Repo) (string, error)) {
	st := patchExportUI(a)
	key := filepath.Clean(path)
	seq := st.nextSeq(key)
	scope := "patch-export:" + key
	session.Read(a.session, scope, read, func(patch string, err error) {
		if err != nil {
			a.toast = "Cannot save patch: " + strings.TrimSpace(git.RedactText(err.Error()))
			return
		}
		if !st.isLatest(key, seq) {
			return
		}
		// Captured here on the UI thread, inside the read's completion:
		// postInTab binds the tab this completion itself runs in, so the
		// outcome toast lands in the tab the export belongs to even when the
		// user switched away before the read finished.
		post := a.postInTab()
		a.spawn(func() {
			st.ioMu.Lock()
			var writeErr error
			if !st.isLatest(key, seq) {
				writeErr = errPatchExportSuperseded
			} else {
				writeErr = writePatchFile(path, patch, func() bool {
					return st.isLatest(key, seq)
				})
			}
			st.ioMu.Unlock()
			if errors.Is(writeErr, errPatchExportSuperseded) {
				return
			}
			post(func() {
				if writeErr != nil {
					a.toast = "Cannot save patch: " + strings.TrimSpace(git.RedactText(writeErr.Error()))
					return
				}
				a.toast = "Saved " + filepath.Base(path)
			})
		})
	})
}

// writePatchFile writes patch to path atomically: the content goes to a
// temporary file in the same directory first and is renamed over the target
// only once it is complete, so a write failing halfway never leaves half a
// patch behind and the target keeps its previous content until the rename.
// Replacing an existing regular file keeps its permission bits instead of
// widening them; a new file is created with mode 0644. Any failure or
// superseding export removes the temporary file.
func writePatchFile(path, patch string, stillCurrent func() bool) error {
	dir := filepath.Dir(path)
	perm := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		perm = info.Mode().Perm()
	}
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
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if stillCurrent != nil && !stillCurrent() {
		return errPatchExportSuperseded
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	complete = true
	return nil
}
