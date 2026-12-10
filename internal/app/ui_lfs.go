package app

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// lfsReadScope and lfsPreviewScope are the session.Read scopes of the Git
// LFS dialog: the status read of opening and the preview of a pattern.
// Separate scopes keep a preview from superseding the status read.
const (
	lfsReadScope    = "lfs-status"
	lfsPreviewScope = "lfs-preview"
)

// lfsPreviewCap is how many matching files the preview lists; the rest
// counts into the trailing line.
const lfsPreviewCap = 20

// lfsUIState is the per-app state of the Git LFS dialog: what the status
// read produced, the tracking draft and its preview, the remote choice of
// the objects section, and the bookkeeping of the background reads and the
// prune confirmation. Every field is owned by the UI thread; background
// workers receive captured values only and publish through post.
type lfsUIState struct {
	repoGen uint64

	open bool
	gen  int

	// reading is the status read in flight; the triple noLFS, version and
	// initialized with the patterns is what the last completed read
	// produced. readErr is the failure of it, empty when there is none.
	reading     bool
	readErr     string
	noLFS       bool
	version     string
	initialized bool
	patterns    []string

	// remotes is the repository's remote names captured when the dialog
	// opened; remote is the drop-down's choice, "Default" passing no remote
	// to git-lfs.
	remotes []string
	remote  string

	// trackDraft is the pattern input; the preview fields are the last
	// preview of exactly the draft it ran for, so editing the input drops
	// the stale listing without clearing state every keystroke.
	trackDraft   string
	previewing   bool
	previewErr   string
	previewFor   string
	previewFiles []string

	// pruneConfirming swaps the dialog body for the prune warning: the
	// destructive confirm alone runs the prune.
	pruneConfirming bool

	// filesShown is whether Show Files was clicked; the rest of the files
	// fields is what its read produced: the rows with the locks merged on,
	// the failure of the listing or of the locks alone, and the unborn
	// notice of a repository without commits. forceEligible is the set of
	// paths whose plain unlock failed, arming their Force Unlock button
	// until the next re-read.
	filesShown    bool
	filesReading  bool
	filesErr      string
	filesUnborn   bool
	files         []lfsFileRow
	locksErr      string
	forceEligible map[string]bool

	// forceConfirm swaps the dialog body for the force-unlock warning of
	// one row: the destructive confirm alone runs the unlock with --force.
	forceConfirm *lfsForceConfirm
}

// lfsUI returns the app's dialog state, discarding everything of a
// repository the session moved past: the read results, the draft and the
// preview belong to the repository the dialog was opened for, so a
// repository switch closes the dialog and a completion arriving afterwards
// is dropped by the generation that survived the reset.
func lfsUI(a *app) *lfsUIState {
	st := featureState(a, func() *lfsUIState { return &lfsUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		monotonic := st.gen + 1
		*st = lfsUIState{repoGen: gen, gen: monotonic}
	}
	return st
}

// openLFSDialog opens the Git LFS dialog of the active repository and
// starts the background read of its status. Without a repository there is
// nothing to read, so the call does nothing, exactly as the menu item's
// disabled state says. Everything of an earlier opening is discarded: the
// generation advancing drops its completions.
func (a *app) openLFSDialog() {
	if !a.session.HasRepo() {
		return
	}
	st := lfsUI(a)
	gen := st.gen + 1
	*st = lfsUIState{
		repoGen: a.session.Generation(),
		open:    true,
		gen:     gen,
		remotes: slices.Clone(a.session.Snapshot().Refs.Remotes),
		remote:  "Default",
	}
	a.startLFSRead(st)
}

// closeLFSDialog closes the dialog: the generation advancing drops the
// completion of a read still in flight, and canceling the reads stops
// their git instead of letting them finish unseen.
func (a *app) closeLFSDialog() {
	st := lfsUI(a)
	st.open = false
	st.gen++
	a.session.CancelRead(lfsReadScope)
	a.session.CancelRead(lfsPreviewScope)
	a.session.CancelRead(lfsFilesScope)
}

// lfsStatus is what one status read produces.
type lfsStatus struct {
	version     string
	noLFS       bool
	initialized bool
	patterns    []string
}

// startLFSRead reads the dialog's status through the session's read
// machinery: the version first — git answering that lfs is not one of its
// commands is the not-installed state, not an error — then the
// initialization probe, and the tracked patterns only when the repository
// is initialized. The repository switch or close drops the completion.
func (a *app) startLFSRead(st *lfsUIState) {
	st.reading = true
	st.readErr = ""
	gen := st.gen
	started := session.Read(a.session, lfsReadScope, func(repo *git.Repo) (lfsStatus, error) {
		version, err := repo.LFSVersion()
		if err != nil {
			if errors.Is(err, git.ErrNoLFS) {
				return lfsStatus{noLFS: true}, nil
			}
			return lfsStatus{}, err
		}
		out := lfsStatus{version: version}
		initialized, err := repo.LFSInitialized()
		if err != nil {
			return lfsStatus{}, err
		}
		out.initialized = initialized
		if initialized {
			patterns, err := repo.LFSTrackedPatterns()
			if err != nil {
				return lfsStatus{}, err
			}
			out.patterns = patterns
		}
		return out, nil
	}, func(res lfsStatus, err error) {
		cur := lfsUI(a)
		if cur.gen != gen || !cur.open {
			return
		}
		cur.reading = false
		if err != nil {
			cur.readErr = session.RedactError(err).Error()
			return
		}
		cur.noLFS = res.noLFS
		cur.version = res.version
		cur.initialized = res.initialized
		cur.patterns = res.patterns
	})
	if !started {
		st.reading = false
	}
}

// lfsHost is where the repository's git runs, as the dialog says it: this
// Mac, or the host of an SSH repository as the rest of the app displays it.
func lfsHost(a *app) string {
	if a.session.Meta().Kind == store.SSH {
		return a.session.Meta().Host
	}
	return "this Mac"
}

// submitLFSSetup runs git lfs install through the session's write path and
// re-reads the status when it finished, so the dialog leaves the
// not-set-up state on its own.
func (a *app) submitLFSSetup() {
	st := lfsUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	a.session.DoThen("Set Up Git LFS", func(repo *git.Repo) error {
		return repo.LFSInstall()
	}, func(err error) {
		if err == nil {
			cur := lfsUI(a)
			if cur.open {
				a.startLFSRead(cur)
			}
		}
	})
}

// lfsTrackPattern is the pattern of the input, trimmed. An input of
// whitespace alone is no pattern.
func (st *lfsUIState) lfsTrackPattern() string {
	return strings.TrimSpace(st.trackDraft)
}

// startLFSPreview reads the working-tree files the draft pattern would put
// in Git LFS, through the session's read machinery in the preview's own
// scope: a new preview supersedes the one in flight, and close drops the
// completion.
func (a *app) startLFSPreview() {
	st := lfsUI(a)
	pattern := st.lfsTrackPattern()
	if !st.open || pattern == "" || a.session.Busy() {
		return
	}
	st.previewing = true
	st.previewErr = ""
	gen := st.gen
	started := session.Read(a.session, lfsPreviewScope, func(repo *git.Repo) ([]string, error) {
		return repo.LFSMatches([]string{pattern})
	}, func(files []string, err error) {
		cur := lfsUI(a)
		if cur.gen != gen || !cur.open {
			return
		}
		cur.previewing = false
		if err != nil {
			cur.previewErr = session.RedactError(err).Error()
			cur.previewFor = pattern
			cur.previewFiles = nil
			return
		}
		cur.previewFor = pattern
		cur.previewFiles = files
	})
	if !started {
		st.previewing = false
	}
}

// submitLFSTrack records the draft pattern in .gitattributes through the
// session's write path. A finished track re-reads the status — the new
// pattern enters the list — and clears the input.
func (a *app) submitLFSTrack() {
	st := lfsUI(a)
	pattern := st.lfsTrackPattern()
	if !st.open || pattern == "" || a.session.Busy() {
		return
	}
	a.session.DoThen("Track Git LFS Pattern", func(repo *git.Repo) error {
		return repo.LFSTrackAll([]string{pattern})
	}, func(err error) {
		if err != nil {
			return
		}
		cur := lfsUI(a)
		if cur.open {
			cur.trackDraft = ""
			cur.previewing = false
			cur.previewFor = ""
			cur.previewFiles = nil
			cur.previewErr = ""
			a.session.CancelRead(lfsPreviewScope)
			// The re-read restarts even when one is already in flight —
			// a read the session supersedes answers nothing — so a second
			// track finishing while the first one's re-read still runs,
			// the ordinary case on a server, never strands the list.
			a.startLFSRead(cur)
		}
	})
}

// lfsObjectRemote is the remote the objects section passes to git-lfs:
// empty for the Default choice, so git-lfs picks its own.
func (st *lfsUIState) lfsObjectRemote() string {
	if st.remote == "Default" {
		return ""
	}
	return st.remote
}

// submitLFSFetch runs git lfs fetch for the drop-down's remote through the
// session's write path, the toast naming the finish.
func (a *app) submitLFSFetch() {
	st := lfsUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	remote := st.lfsObjectRemote()
	a.session.DoThen("Fetch Git LFS Objects", func(repo *git.Repo) error {
		return repo.LFSFetch(remote)
	}, func(err error) {
		if err == nil {
			a.toast = "Git LFS fetch finished"
		}
	})
}

// submitLFSPull runs git lfs pull for the drop-down's remote through the
// session's write path, the toast naming the finish.
func (a *app) submitLFSPull() {
	st := lfsUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	remote := st.lfsObjectRemote()
	a.session.DoThen("Pull Git LFS Objects", func(repo *git.Repo) error {
		return repo.LFSPull(remote)
	}, func(err error) {
		if err == nil {
			a.toast = "Git LFS pull finished"
			// A pull downloads the objects of the checkout: the rows of the
			// files listing can turn downloaded, so it re-reads.
			a.lfsFilesReReadAfterWrite()
		}
	})
}

// submitLFSPrune runs the confirmed prune through the session's write
// path, the toast naming the finish.
func (a *app) submitLFSPrune() {
	st := lfsUI(a)
	if !st.open || a.session.Busy() {
		return
	}
	st.pruneConfirming = false
	a.session.DoThen("Prune Git LFS Objects", func(repo *git.Repo) error {
		return repo.LFSPrune()
	}, func(err error) {
		if err == nil {
			a.toast = "Git LFS prune finished"
		}
	})
}

// lfsDialog is the Git LFS dialog of the open repository: the version,
// initialization and tracked patterns read in the background on open, the
// setup for a repository without the filters, the tracking input with its
// preview, and the fetch, pull and prune of the objects section. The
// dialog mounts at the frame root, so it shows on either page and counts
// into the menu gate with every other dialog.
func (a *app) lfsDialog(c *ui.Context) {
	p := a.pal
	st := lfsUI(a)
	if !st.open {
		return
	}
	busy := a.session.Busy()

	// The footer has the single Close button, except while one of the two
	// confirmations shows: then Cancel and the destructive confirm, the
	// cancel autofocused and Enter never arming the operation. The prune
	// and the force unlock never confirm at once — arming either needs the
	// ordinary body showing.
	cancel := dialogAction{key: "lfs-close", text: "Close", label: "Close"}
	primary := dialogAction{}
	confirming := false
	if st.pruneConfirming {
		confirming = true
		cancel = dialogAction{key: "lfs-prune-cancel", text: "Cancel", label: "Cancel"}
		primary = dialogAction{key: "lfs-prune-confirm", text: "Prune", label: "Confirm Prune", destructive: true, disabled: busy}
	} else if st.forceConfirm != nil {
		confirming = true
		cancel = dialogAction{key: "lfs-force-cancel", text: "Cancel", label: "Cancel"}
		primary = dialogAction{key: "lfs-force-confirm", text: "Force Unlock", label: "Confirm Force Unlock", destructive: true, disabled: busy}
	}

	enterClose := false
	dismissed, cancelled, confirmed := dialogFrame(c, p, "lfs-modal", &st.open, "Git LFS", 480, func() {
		if st.pruneConfirming {
			// The confirmation replaces the dialog body with the warning
			// alone, leaving only Cancel and the destructive Confirm Prune
			// in the footer.
			ui.Text(c, "Prune deletes local copies of Git LFS objects that recent commits no longer need. Git LFS keeps objects that have not been pushed.").FontSize(12).FontWeight(600).TextColor(p.text).MaxWidth(444)
			return
		}
		if st.forceConfirm != nil {
			// The force-unlock confirmation is the same shape: the warning
			// alone for a body, naming whose lock the force removes.
			ui.Text(c, lfsUnlockForceWarning(st.forceConfirm.path, st.forceConfirm.owner)).FontSize(12).FontWeight(600).TextColor(p.text).MaxWidth(444)
			return
		}
		if c.Shortcut(0, ui.KeyEnter) {
			// Enter closes: the dialog has one button, so the frame
			// registers no shortcut of its own — except the inputs take
			// Enter first. The confirmations register none either:
			// their primary is destructive.
			enterClose = true
		}
		a.lfsDialogBody(c, p, st, busy)
	}, cancel, primary)
	if confirmed {
		if st.forceConfirm != nil {
			a.submitLFSForceUnlock()
		} else {
			a.submitLFSPrune()
		}
	} else if cancelled {
		switch {
		case st.pruneConfirming:
			// Cancel answers the confirmation alone: back to the dialog,
			// nothing ran.
			st.pruneConfirming = false
		case st.forceConfirm != nil:
			st.forceConfirm = nil
		default:
			a.closeLFSDialog()
		}
	} else if dismissed && confirming {
		// Escape or clicking outside answers the confirmation alone,
		// matching Cancel and keeping the dialog and its draft open; a
		// second Escape closes the dialog.
		st.pruneConfirming = false
		st.forceConfirm = nil
		st.open = true
	} else if enterClose || !st.open {
		a.closeLFSDialog()
	}
}

// lfsDialogBody renders the status the read produced: the checking line
// while the first read runs, the not-installed notice, the not-set-up
// state with its setup, or the initialized sections.
func (a *app) lfsDialogBody(c *ui.Context, p palette, st *lfsUIState, busy bool) {
	if st.reading {
		ui.Row(c.Key("lfs-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Git LFS Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).AccessHidden(true)
			ui.Text(c, "Checking Git LFS…").FontSize(12).TextColor(p.muted).SingleLine()
		})
		if st.version == "" {
			return
		}
	}
	if st.readErr != "" {
		ui.Text(c, st.readErr).FontSize(11.5).TextColor(p.danger).MaxWidth(444)
		return
	}
	if st.version == "" && !st.noLFS {
		return
	}

	if st.noLFS {
		ui.Text(c, "Git LFS is not installed on "+lfsHost(a)+".").FontSize(12.5).TextColor(p.text).MaxWidth(444)
		ui.Text(c, "Install git-lfs, then open this dialog again.").FontSize(12).TextColor(p.muted).MaxWidth(444)
		return
	}

	ui.Text(c, st.version).FontSize(12.5).FontWeight(600).TextColor(p.text).SingleLine()

	if !st.initialized {
		ui.Text(c, "Git LFS is not set up for this repository.").FontSize(12).TextColor(p.text).MaxWidth(444)
		scope := "your global Git configuration"
		if a.session.Meta().Kind == store.SSH {
			scope = "the global Git configuration on " + lfsHost(a)
		}
		ui.Text(c, "Adds the Git LFS filters to "+scope+" and the Git LFS hooks to this repository.").FontSize(11.5).TextColor(p.muted).MaxWidth(444)
		ui.Row(c.Key("lfs-setup-row")).FillWidth().Justify(ui.Start).Children(func() {
			if ui.Button(c.Key("lfs-setup"), "Set Up Git LFS").Label("Set Up Git LFS").Disabled(busy).Clicked() && !busy {
				a.submitLFSSetup()
			}
		})
		return
	}

	a.lfsTrackedSection(c, p, st, busy)
	a.lfsObjectsSection(c, p, st, busy)
	a.lfsFilesSection(c, p, st, busy)
}

// lfsTrackedSection renders the tracked patterns: the list, the pattern
// input with its preview and track buttons, and the two explanation lines.
func (a *app) lfsTrackedSection(c *ui.Context, p palette, st *lfsUIState, busy bool) {
	ui.Text(c, "Tracked Patterns").FontSize(13).FontWeight(600).TextColor(p.text)
	if len(st.patterns) == 0 {
		ui.Text(c, "No patterns are tracked yet.").FontSize(12).TextColor(p.muted)
	} else {
		ui.Scroll(c.Key("lfs-patterns-scroll")).FillWidth().MaxHeight(96).Shrink(0).Children(func() {
			ui.Column(c).Gap(2).FillWidth().Children(func() {
				for i, pattern := range st.patterns {
					ui.Text(c.Key(fmt.Sprintf("lfs-pattern-%d", i)), pattern).FontSize(12).Font("monospace").TextColor(p.text).SingleLine()
				}
			})
		})
	}
	ui.Text(c, "Only the top-level .gitattributes is listed; patterns of subfolders are not.").FontSize(11).TextColor(p.faint).MaxWidth(444)

	pattern := st.lfsTrackPattern()
	ui.Row(c.Key("lfs-track-row")).Gap(6).AlignItems(ui.Center).FillWidth().Children(func() {
		ui.TextInput(c.Key("lfs-track-input"), &st.trackDraft).Grow(1).MinWidth(0).Placeholder("*.psd").Label("Pattern to Track").Disabled(busy)
		if ui.Button(c.Key("lfs-preview"), "Preview").Label("Preview Matches").Disabled(busy || pattern == "" || st.previewing).Clicked() && pattern != "" && !busy {
			a.startLFSPreview()
		}
		if ui.Button(c.Key("lfs-track"), "Track").Label("Track Pattern").Disabled(busy || pattern == "").Clicked() && pattern != "" && !busy {
			a.submitLFSTrack()
		}
	})
	ui.Text(c, "Files committed before tracking stay in Git history as they are; only later changes go through Git LFS.").FontSize(11).TextColor(p.faint).MaxWidth(444)

	if st.previewing {
		ui.Row(c.Key("lfs-preview-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Git LFS Preview Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).AccessHidden(true)
			ui.Text(c, "Previewing…").FontSize(12).TextColor(p.muted).SingleLine()
		})
	} else if st.previewFor != "" && st.previewFor == pattern {
		if st.previewErr != "" {
			ui.Text(c, st.previewErr).FontSize(11.5).TextColor(p.danger).MaxWidth(444)
		} else if len(st.previewFiles) == 0 {
			ui.Text(c, "No files match yet.").FontSize(12).TextColor(p.muted)
		} else {
			ui.Scroll(c.Key("lfs-preview-scroll")).FillWidth().MaxHeight(120).Shrink(0).Children(func() {
				ui.Column(c).Gap(2).FillWidth().Children(func() {
					shown := st.previewFiles
					if len(shown) > lfsPreviewCap {
						shown = shown[:lfsPreviewCap]
					}
					for i, file := range shown {
						ui.Text(c.Key(fmt.Sprintf("lfs-preview-file-%d", i)), file).FontSize(11.5).Font("monospace").TextColor(p.text).SingleLine()
					}
					if len(st.previewFiles) > lfsPreviewCap {
						ui.Text(c, "and "+strconv.Itoa(len(st.previewFiles)-lfsPreviewCap)+" more").FontSize(11).TextColor(p.muted)
					}
				})
			})
		}
	}
}

// lfsObjectsSection renders the objects section: the remote drop-down and
// the fetch, pull and prune buttons.
func (a *app) lfsObjectsSection(c *ui.Context, p palette, st *lfsUIState, busy bool) {
	ui.Text(c, "Objects").FontSize(13).FontWeight(600).TextColor(p.text)
	ui.Row(c.Key("lfs-objects-row")).Gap(8).AlignItems(ui.Center).FillWidth().Children(func() {
		options := append([]string{"Default"}, st.remotes...)
		if !slices.Contains(options, st.remote) {
			options = append(options, st.remote)
		}
		ui.Select(c.Key("lfs-remote"), &st.remote, options).Label("LFS Remote").Disabled(busy)
		if ui.Button(c.Key("lfs-fetch"), "Fetch").Label("Fetch Git LFS Objects").Disabled(busy).Clicked() && !busy {
			a.submitLFSFetch()
		}
		if ui.Button(c.Key("lfs-pull"), "Pull").Label("Pull Git LFS Objects").Disabled(busy).Clicked() && !busy {
			a.submitLFSPull()
		}
		if ui.Button(c.Key("lfs-prune"), "Prune").Label("Prune Git LFS Objects").Disabled(busy).Clicked() && !busy {
			st.pruneConfirming = true
		}
	})
}
