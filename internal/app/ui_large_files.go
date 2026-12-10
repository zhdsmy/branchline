package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/changesview"
	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
)

// largeFileWarnBytes is the staged size over which a commit warns instead
// of committing: payloads a host would rather serve through Git LFS. It is
// a variable only so the package's tests can lower it; the product never
// changes it, and no setting exposes it.
var largeFileWarnBytes int64 = 50 << 20

// largeFileRowsCap is how many of the listed files the dialog shows; the
// rest counts into the trailing line.
const largeFileRowsCap = 20

// largeFilesError is the commit write's refusal for staged files larger
// than the warning threshold: the listing the scan produced and whether
// Git LFS could track them — installed and initialized — so the dialog
// knows which buttons it may offer. It is no failure: the commit simply
// did not run yet, and the completion clears the write error it would
// otherwise show before opening the dialog.
type largeFilesError struct {
	files    []git.StagedFileSize
	canTrack bool
}

func (e *largeFilesError) Error() string {
	if len(e.files) == 1 {
		return "1 staged file is larger than the warning threshold and not tracked by Git LFS"
	}
	return fmt.Sprintf("%d staged files are larger than the warning threshold and not tracked by Git LFS", len(e.files))
}

// newLargeFilesError builds the refusal for the files the scan found,
// probing whether Git LFS could track them — the one moment those two
// commands run, exactly because only here the answer decides a button.
func newLargeFilesError(repo *git.Repo, files []git.StagedFileSize) error {
	canTrack := false
	if _, err := repo.LFSVersion(); err == nil {
		if initialized, err := repo.LFSInitialized(); err == nil && initialized {
			canTrack = true
		}
	}
	return &largeFilesError{files: files, canTrack: canTrack}
}

// largeFilesUIState is the per-app state of the large-file warning dialog:
// the files the scan refused, whether Git LFS can track them, and the
// captured plan a Commit Anyway commits from. Everything is owned by the
// UI thread; a repository switch discards the whole state.
type largeFilesUIState struct {
	repoGen  uint64
	open     bool
	files    []git.StagedFileSize
	canTrack bool
	plan     changesview.CommitPlan
	planHeld bool
}

// largeFilesUI returns the app's dialog state, discarding everything of a
// repository the session moved past: the captured plan of a commit the
// user never retried belongs to the repository the dialog was opened for,
// so a switch closes the dialog and drops it — and returning to the
// original repository never resurrects a warning whose answer never came.
func largeFilesUI(a *app) *largeFilesUIState {
	st := featureState(a, func() *largeFilesUIState { return &largeFilesUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		*st = largeFilesUIState{repoGen: gen}
	}
	return st
}

// openLargeFilesDialog records the refusal's files and the captured plan
// and opens the dialog: the commit box keeps exactly what the user typed,
// and the buttons answer from these values alone.
func (a *app) openLargeFilesDialog(plan changesview.CommitPlan, files []git.StagedFileSize, canTrack bool) {
	st := largeFilesUI(a)
	*st = largeFilesUIState{
		repoGen:  a.session.Generation(),
		open:     true,
		files:    files,
		canTrack: canTrack,
		plan:     plan,
		planHeld: true,
	}
}

// closeLargeFilesDialog closes the dialog and drops the captured plan: an
// answered warning — Cancel, Escape, or either button — never carries its
// commit into a later opening.
func closeLargeFilesDialog(st *largeFilesUIState) {
	repoGen := st.repoGen
	*st = largeFilesUIState{repoGen: repoGen}
}

// largeFileWarnSizeText renders the threshold of the body sentence without
// a fractional part a round number never needs: 50 MB, not 50.0 MB.
func largeFileWarnSizeText() string {
	return strings.Replace(diffview.FormatBytes(int(largeFileWarnBytes)), ".0 ", " ", 1)
}

// largeFilesDialog renders the warning the commit scan raised: the files
// over the threshold with their sizes, the hint for a machine or
// repository without Git LFS, and the three answers — Cancel doing
// nothing, Commit Anyway retrying the captured plan without the scan, and
// Track with Git LFS recording the files and renormalizing them without
// committing. Enter is the rightmost button: Track when it exists,
// Commit Anyway otherwise. Escape is Cancel.
func (a *app) largeFilesDialog(c *ui.Context) {
	p := a.pal
	st := largeFilesUI(a)
	if !st.open {
		return
	}
	busy := a.session.Busy()

	cancel := dialogAction{key: "largefiles-cancel", text: "Cancel", label: "Cancel"}
	commitAnyway := dialogAction{
		key:      "largefiles-commit-anyway",
		text:     "Commit Anyway",
		label:    "Commit Anyway",
		disabled: busy,
	}
	primary := commitAnyway
	var extra []dialogAction
	if st.canTrack {
		commitAnyway.onClick = func() { a.commitAnywayLargeFiles() }
		extra = append(extra, commitAnyway)
		primary = dialogAction{
			key:       "largefiles-track",
			text:      "Track with Git LFS",
			label:     "Track with Git LFS",
			autoFocus: true,
			disabled:  busy,
		}
	} else {
		primary.autoFocus = true
	}

	dismissed, cancelled, confirmed := dialogFrame(c, p, "largefiles-modal", &st.open, "Large Files Not in Git LFS", 520, func() {
		ui.Text(c, "These staged files are larger than "+largeFileWarnSizeText()+" and are not tracked by Git LFS. Hosting services may reject them when you push.").FontSize(12.5).TextColor(p.text).MaxWidth(484)
		shown := st.files
		if len(shown) > largeFileRowsCap {
			shown = shown[:largeFileRowsCap]
		}
		ui.Column(c.Key("largefiles-list")).Gap(3).FillWidth().Children(func() {
			for i, f := range shown {
				ui.Row(c.Key("largefiles-row-" + strconv.Itoa(i))).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, f.Path).FontSize(11.5).Font("monospace").TextColor(p.text).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
					ui.Text(c, diffview.FormatBytes(int(f.Size))).FontSize(11.5).TextColor(p.muted).SingleLine().Shrink(0)
				})
			}
		})
		if len(st.files) > largeFileRowsCap {
			ui.Text(c, "and "+strconv.Itoa(len(st.files)-largeFileRowsCap)+" more").FontSize(11).TextColor(p.muted)
		}
		if !st.canTrack {
			ui.Text(c, "Set up Git LFS in Repository → Git LFS… to track these files.").FontSize(11).TextColor(p.muted).MaxWidth(484)
		}
	}, cancel, primary, extra...)

	switch {
	case confirmed:
		if st.canTrack {
			a.trackLargeFiles()
		} else {
			a.commitAnywayLargeFiles()
		}
	case cancelled || dismissed:
		closeLargeFilesDialog(st)
	}
}

// commitAnywayLargeFiles retries the commit the dialog captured, without
// the scan this time: everything after it — the clearing, the signing
// reset, the Push After Commit chain — is exactly a direct commit's. The
// dialog closes and its values drop: one answer, one use.
func (a *app) commitAnywayLargeFiles() {
	st := largeFilesUI(a)
	if !st.open || !st.planHeld || a.session.Busy() {
		return
	}
	plan := st.plan
	closeLargeFilesDialog(st)
	a.runCommitPlan(plan, false)
}

// trackLargeFiles records every listed file in .gitattributes and
// renormalizes its staged copy through the session's write path. Nothing
// commits: the pointers and the attributes file wait in the index for the
// user's own commit, and the toast counts what was tracked.
func (a *app) trackLargeFiles() {
	st := largeFilesUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	paths := make([]string, 0, len(st.files))
	for _, f := range st.files {
		paths = append(paths, f.Path)
	}
	closeLargeFilesDialog(st)
	a.session.DoThen("Track with Git LFS", func(repo *git.Repo) error {
		return repo.LFSTrackFiles(paths)
	}, func(err error) {
		if err != nil {
			return
		}
		noun := "files"
		if len(paths) == 1 {
			noun = "file"
		}
		a.toast = "Tracked " + strconv.Itoa(len(paths)) + " " + noun + " with Git LFS"
	})
}
