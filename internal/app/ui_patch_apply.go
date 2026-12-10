package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// patchFileSizeLimit is the largest patch text the patch actions move: the
// Apply Patch dialog reads no bigger file, Apply Patch from Clipboard takes
// no bigger clipboard text, and Copy as Patch writes no bigger patch. A
// patch bigger than 16 MiB is refused before it is read in, because its
// application through one stdin stream would hold the repository busy for a
// long time on what the user most likely picked by mistake. It is a variable
// rather than a constant so tests can shrink the ceiling instead of building
// patches of 16 MiB; production never changes it.
var patchFileSizeLimit = 16 << 20

// patchClipboardUIState is the tab's clipboard request of the patch actions:
// an Apply Patch from Clipboard click the next frame reads the clipboard for,
// and the repository generation of the click. Neither a menu's choice nor
// the completion of a background read holds a *ui.Context, and mygo's
// clipboard answers only with one, so both directions cross through
// patchApplyDialog — mounted on every frame of the main window — which
// moves the text with the frame's own context. The read request belongs to
// the tab it was clicked in; the text waiting to be written is the window's,
// in patchClipboardWriteState.
type patchClipboardUIState struct {
	readIntent  bool
	readRepoGen uint64
}

// patchClipboardUI returns the tab's clipboard request of the patch actions,
// creating it on first use.
func patchClipboardUI(a *app) *patchClipboardUIState {
	return featureState(a, func() *patchClipboardUIState { return &patchClipboardUIState{} })
}

// patchClipboardWriteState is the window's queue of the patch text a
// finished Copy as Patch read is still waiting to write. It is one for the
// whole window because the clipboard belongs to the machine, not to a tab:
// a read finishing in a tab in the background writes on the next frame of
// whichever tab is on screen. It never resets: a patch read finishing around
// a repository switch is dropped by the read itself, and one recorded before
// the switch is a text like any other the user copies.
type patchClipboardWriteState struct {
	write      string
	writeReady bool
}

// patchClipboardWrites returns the window's patch clipboard write queue,
// creating it on first use.
func patchClipboardWrites(a *app) *patchClipboardWriteState {
	return appFeatureState(a, func() *patchClipboardWriteState { return &patchClipboardWriteState{} })
}

// pickPatchFileFn shows the system open dialog of the Apply Patch menu item:
// a single file, filtered to patches but accepting any file. It is a
// package-level variable so tests can substitute a picker that never shows
// the system dialog; callers read it on the UI thread before spawning so
// background workers never race with test swaps.
var pickPatchFileFn = func(parent *mygo.Window, title string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      parent,
		Title:       title,
		ButtonLabel: "Choose",
		Filters: []mygo.FileFilter{
			{Name: "Patch Files", Extensions: []string{"patch", "diff"}},
			{Name: "All Files", Extensions: []string{"*"}},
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

// patchApplyUIState is the per-app state of the Apply Patch dialog: the patch
// bytes captured once when the file was read, the option draft, the
// generation discarding the completions of a closed, reopened or re-optioned
// dialog, and the running apply. gen only ever grows — across closes,
// reopens, option changes and repository resets — so a background completion
// carrying an older number is always stale, never merely unlucky.
type patchApplyUIState struct {
	repoGen uint64

	open     bool
	picking  bool
	gen      int
	fileName string
	// fromClipboard marks a patch read from the clipboard rather than a
	// file: the dialog's source row reads Clipboard under Source: then,
	// and the success toast names the clipboard instead of a file name.
	fromClipboard bool
	// patch is immutable once stored: the check and apply workers read it
	// without copying, so nothing may write into the slice afterwards.
	patch []byte

	stage     bool
	threeWay  bool
	reverse   bool
	commit    bool
	canCommit bool

	checking  bool
	checkDone bool
	checkLine string
	checkTone patchCheckTone

	applying bool
	applyErr string
}

// patchCheckTone is the severity of the prediction line, choosing its color.
type patchCheckTone int

const (
	patchCheckNone patchCheckTone = iota
	patchCheckClean
	patchCheckConflict
	patchCheckCannot
)

// patchApplyUI returns the app's apply-patch state, creating it on first use
// and discarding every open draft when the repository generation moved past
// it: the patch was chosen for the repository it was read against, and the
// checks and the application belong to that repository. The generation
// survives the reset so completions of the old repository's dialog stay stale.
func patchApplyUI(a *app) *patchApplyUIState {
	st := featureState(a, func() *patchApplyUIState { return &patchApplyUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		monotonic := st.gen + 1
		*st = patchApplyUIState{repoGen: gen, gen: monotonic}
	}
	return st
}

// startPatchPicking is the Apply Patch… menu item: the system open dialog and
// the file read both run in the background, as the clone dialog's folder
// picker does, and the answer lands on the UI thread through post. A second
// click while a picker is still out does nothing, and a picker finishing
// after the state moved on — the repository switched, another pick started —
// is dropped by the generation. Canceling the picker does nothing at all.
func (a *app) startPatchPicking() {
	st := patchApplyUI(a)
	if st.picking {
		return
	}
	st.picking = true
	st.gen++
	gen := st.gen
	win := a.win
	pick := pickPatchFileFn
	post := a.postInTab()
	a.spawn(func() {
		path, err := pick(win, "Apply Patch")
		if err != nil || path == "" {
			post(func() {
				cur := patchApplyUI(a)
				if cur.gen == gen {
					cur.picking = false
				}
			})
			return
		}
		data, readErr := readPatchFile(path)
		post(func() {
			cur := patchApplyUI(a)
			if cur.gen != gen {
				return
			}
			cur.picking = false
			if readErr != nil {
				a.toast = "Cannot apply patch: " + readErr.Error()
				return
			}
			a.openPatchApplyDialog(path, data)
		})
	})
}

// readPatchFile reads at most patchFileSizeLimit+1 bytes of path, so an
// oversized patch is refused without ever loading it whole. An unreadable,
// empty or oversized file is an error the menu flow shows as a toast; no
// dialog opens and git never runs for it.
func readPatchFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, int64(patchFileSizeLimit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > patchFileSizeLimit {
		return nil, fmt.Errorf("the file is larger than 16 MiB")
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("the file is empty")
	}
	return data, nil
}

// openPatchApplyDialog opens the Apply Patch dialog for the patch bytes read
// from path. The whole draft starts fresh: nothing of an earlier dialog —
// options, results, errors — carries over. The first prediction starts at
// once, because the Apply button waits on it.
func (a *app) openPatchApplyDialog(path string, data []byte) {
	a.openPatchApplySource(filepath.Base(path), false, data)
}

// openPatchApplySource is the one opening of the Apply Patch dialog both
// sources share: name is what the dialog's source row shows — the file's
// base name under File:, or Clipboard under Source: — and clipboard marks
// which of the two it is, for the row's label and the success toast.
func (a *app) openPatchApplySource(name string, clipboard bool, data []byte) {
	st := patchApplyUI(a)
	gen := st.gen + 1
	*st = patchApplyUIState{
		repoGen:       a.session.Generation(),
		open:          true,
		gen:           gen,
		fileName:      name,
		fromClipboard: clipboard,
		patch:         data,
		canCommit:     git.PatchHasCommitHeader(data),
	}
	a.startPatchCheck(st)
}

// startPatchFromClipboard is the Apply Patch from Clipboard menu item. A
// menu item's Click runs outside any frame, without a *ui.Context — the
// only voice the clipboard answers — so the click records the request and
// patchApplyDialog, mounted on every frame of the main window, reads the
// text with the next frame's own context: what is on the clipboard then,
// not what was there at the click.
func (a *app) startPatchFromClipboard() {
	clip := patchClipboardUI(a)
	clip.readIntent = true
	clip.readRepoGen = a.session.Generation()
}

// openClipboardPatch consumes the clipboard request of the menu item with
// the frame's clipboard. An empty or whitespace-only clipboard and one over
// the size limit are refused with a toast before anything opens, so no git
// command ever runs for them; anything else opens the same Apply Patch
// dialog a file opens, with Clipboard as its source.
func (a *app) openClipboardPatch(text string) {
	if strings.TrimSpace(text) == "" {
		a.toast = "The clipboard holds no patch"
		return
	}
	if len(text) > patchFileSizeLimit {
		a.toast = "The clipboard patch is larger than 16 MiB"
		return
	}
	a.openPatchApplySource("Clipboard", true, []byte(text))
}

// closePatchApplyDialog closes the Apply Patch dialog. The generation
// advancing discards the completion of a check or apply still in flight:
// their results belong to the open dialog, and a closed one has nowhere to
// put them.
func (a *app) closePatchApplyDialog() {
	st := patchApplyUI(a)
	st.open = false
	st.gen++
}

// startPatchCheck runs the prediction of the current options in the
// background. Everything the worker needs is captured on the UI thread: the
// repository, the immutable patch bytes and the two options git apply --check
// answers for — Reverse and Stage. The generation advancing on every option
// change and close means a late answer of an older check is dropped instead
// of overwriting the newer one.
func (a *app) startPatchCheck(st *patchApplyUIState) {
	repo := a.session.Repo()
	if repo == nil {
		st.checking = false
		return
	}
	st.checking = true
	st.checkLine = ""
	st.checkTone = patchCheckNone
	st.gen++
	gen := st.gen
	patch := st.patch
	opts := git.ApplyOptions{Reverse: st.reverse, Stage: st.stage}
	post := a.postInTab()
	a.spawn(func() {
		pred := repo.PredictPatch(patch, opts)
		post(func() {
			cur := patchApplyUI(a)
			if !cur.open || cur.gen != gen {
				return
			}
			cur.checking = false
			cur.checkDone = true
			cur.checkLine, cur.checkTone = patchCheckText(pred)
		})
	})
}

// patchCheckText writes the prediction for the dialog. A conflict gets the
// three-way hint because that option is exactly what may still bring the
// patch in; everything else is git's own wording.
func patchCheckText(pred git.PatchPrediction) (string, patchCheckTone) {
	switch {
	case pred.Clean:
		return "Applies cleanly.", patchCheckClean
	case pred.Conflicts:
		return "Conflicts: " + pred.Message + " A three-way merge may still apply it.", patchCheckConflict
	default:
		return "Cannot apply: " + pred.Message, patchCheckCannot
	}
}

// patchApplyDialog is the modal applying a patch file to the repository: the
// file name, the four options of git apply, the live prediction of the
// current options, and the outcome of the apply itself. Create commits is
// only for mailbox patches and excludes Reverse — a patch applied as commits
// cannot be reversed — so each of the two disables the other. The prediction
// re-runs whenever Reverse or Stage changes because they change what git
// apply --check answers; the other options re-run it as well so the line
// always belongs to the options on screen. While the apply itself runs, every
// control and every way out of the dialog shuts: dismissing it would strand
// the user with the outcome nowhere visible.
func (a *app) patchApplyDialog(c *ui.Context) {
	p := a.pal
	if out := patchClipboardWrites(a); out.writeReady {
		out.writeReady = false
		c.WriteClipboard(out.write)
		out.write = ""
	}
	clip := patchClipboardUI(a)
	if clip.readIntent {
		clip.readIntent = false
		if a.session.HasRepo() && a.session.Generation() == clip.readRepoGen {
			a.openClipboardPatch(c.ReadClipboard())
		}
	}
	st := patchApplyUI(a)
	if !st.open {
		return
	}
	applyDisabled := a.session.Busy() || st.applying || !st.checkDone
	_, cancelled, confirmed := dialogFrame(c, p, "patch-apply-modal", &st.open, "Apply Patch", 480, func() {
		sourceLabel := "File:"
		if st.fromClipboard {
			sourceLabel = "Source:"
		}
		ui.Field(c, sourceLabel, func() {
			ui.Text(c, st.fileName).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…")
		})
		if ui.Checkbox(c.Key("patch-apply-stage"), &st.stage, "Stage changes").Disabled(st.applying).Changed() {
			a.startPatchCheck(st)
		}
		if ui.Checkbox(c.Key("patch-apply-threeway"), &st.threeWay, "Three-way merge").Disabled(st.applying).Changed() {
			a.startPatchCheck(st)
		}
		if ui.Checkbox(c.Key("patch-apply-reverse"), &st.reverse, "Reverse").Disabled(st.applying || st.commit).Changed() {
			if st.reverse {
				// A reversed apply is never a mailbox application: the two
				// operations contradict, and git am refuses the combination.
				st.commit = false
			}
			a.startPatchCheck(st)
		}
		if ui.Checkbox(c.Key("patch-apply-commit"), &st.commit, "Create commits").Disabled(st.applying || !st.canCommit || st.reverse).Changed() {
			if st.commit {
				st.reverse = false
			}
			a.startPatchCheck(st)
		}
		if st.checking {
			ui.Text(c, "Checking…").FontSize(12).TextColor(p.muted)
		} else if st.checkLine != "" {
			color := p.muted
			switch st.checkTone {
			case patchCheckClean:
				color = p.success
			case patchCheckConflict:
				color = p.warning
			case patchCheckCannot:
				color = p.danger
			}
			ui.Text(c, st.checkLine).FontSize(12).TextColor(color).MaxWidth(444)
		}
		if st.applyErr != "" {
			ui.Text(c, st.applyErr).FontSize(12).TextColor(p.danger).MaxWidth(444)
		}
	},
		dialogAction{key: "patch-apply-cancel", text: "Cancel", label: "Cancel", disabled: st.applying},
		dialogAction{key: "patch-apply-confirm", text: "Apply", label: "Confirm Apply Patch", disabled: applyDisabled, autoFocus: true})
	if cancelled {
		a.closePatchApplyDialog()
	} else if confirmed {
		a.submitPatchApply(st)
	} else if !st.open {
		a.closePatchApplyDialog()
	}
}

// submitPatchApply runs the apply the dialog describes through the session's
// write path, so the Activity window records it as "Applying patch" with the
// git commands it ran. The patch bytes and the options are captured on the UI
// thread; the worker never reads the dialog. The completion writes back only
// while the dialog is still the one the click happened in: a success closes
// the dialog and toasts the file name, a failure keeps the dialog open with
// git's own words — git apply changes nothing when it fails, so the working
// tree and index the user sees still match what the dialog described.
func (a *app) submitPatchApply(st *patchApplyUIState) {
	if st.applying || a.session.Busy() {
		return
	}
	patch := st.patch
	opts := git.ApplyOptions{
		Stage:    st.stage,
		ThreeWay: st.threeWay,
		Reverse:  st.reverse,
		Commit:   st.commit,
	}
	name := st.fileName
	clipboard := st.fromClipboard
	st.applying = true
	st.checking = false
	st.applyErr = ""
	st.gen++
	gen := st.gen
	started := a.session.DoThen("Applying patch", func(repo *git.Repo) error {
		_, err := repo.ApplyPatchWith(patch, opts)
		return err
	}, func(err error) {
		cur := patchApplyUI(a)
		if cur.gen != gen {
			return
		}
		cur.applying = false
		if err != nil {
			cur.applyErr = strings.TrimSpace(git.RedactText(err.Error()))
			return
		}
		cur.open = false
		cur.gen++
		if clipboard {
			a.toast = "Applied the patch from the clipboard"
		} else {
			a.toast = "Applied " + name
		}
	})
	if !started {
		st.applying = false
	}
}
