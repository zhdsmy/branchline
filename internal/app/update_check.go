package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/update"
)

// updateDialogKind is what the update dialog shows: the request in flight,
// or the outcome of the finished one.
type updateDialogKind int

const (
	updateDialogChecking updateDialogKind = iota
	updateDialogAvailable
	updateDialogLatest
	updateDialogFailed
)

// updateCheckState is the update check's state of one app, mounted through
// featureState. Every field is owned by the UI thread: the request runs on
// a spawned worker and its completion publishes through post, exactly as
// the keychain reads of the GitHub token do. The generation drops a
// completion the Cancel button or a newer check superseded.
type updateCheckState struct {
	checking bool
	gen      uint64
	cancel   context.CancelFunc

	// The dialog: open mounts it, kind is what it shows, and the outcome
	// fields fill the result kinds. One state serves the manual check and
	// the automatic prompt alike — the dialog looks the same either way —
	// so a manual check never opens while one already shows.
	open    bool
	kind    updateDialogKind
	version string
	url     string
	pre     bool
	err     string
}

// updateCheckStateOf returns the app's update check state, creating it on
// first use. It runs on the UI thread.
func updateCheckStateOf(a *app) *updateCheckState {
	return featureState(a, func() *updateCheckState { return &updateCheckState{} })
}

// updateNow is the clock the update check reads, replaceable in tests
// through the app's updateNowFn.
func (a *app) updateNow() time.Time {
	if a.updateNowFn != nil {
		return a.updateNowFn()
	}
	return time.Now()
}

// updateFetch runs the update check's request through the app's fetch
// implementation: injected in tests, the default in production, which asks
// the real releases endpoint for anything newer than this build.
func (a *app) updateFetch(ctx context.Context) (*update.Release, error) {
	if a.updateFetchFn != nil {
		return a.updateFetchFn(ctx)
	}
	return update.Latest(ctx, updateAPIBase, releaseVersion)
}

// updateAPIBase is the API root the update check asks in production; it is
// a variable so a test could bind a loopback server instead, exactly as
// githubHostURL does for the token.
const updateAPIBase = "https://api.github.com"

// startUpdateCheck begins one check on a worker: the request runs with a
// context the Cancel button can end, and the completion lands on the UI
// thread through post. A check already in flight is never doubled.
func (a *app) startUpdateCheck() {
	st := updateCheckStateOf(a)
	if st.checking {
		return
	}
	st.checking = true
	st.gen++
	gen := st.gen
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	a.spawn(func() {
		res, err := a.updateFetch(ctx)
		a.post(func() {
			a.finishUpdateCheck(gen, res, err)
		})
	})
}

// cancelUpdateCheck ends the check in flight: the request's context dies,
// the generation drops the completion whenever it arrives, and the state
// reads idle at once.
func (a *app) cancelUpdateCheck() {
	st := updateCheckStateOf(a)
	if !st.checking {
		return
	}
	st.gen++
	st.checking = false
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	a.redraw()
}

// finishUpdateCheck applies one check's completion on the UI thread. A
// completion a cancellation or a newer check superseded — or a check that
// never completed because the request died with it — applies nothing:
// canceled checks record no time. Every completed check, successful or
// failed, records when it ended. An open dialog still waiting in its
// checking state fills with the outcome; anything else is the automatic
// check's business: silence for the up-to-date and the failures, the prompt
// for a newer version not announced yet.
func (a *app) finishUpdateCheck(gen uint64, res *update.Release, err error) {
	st := updateCheckStateOf(a)
	if st.gen != gen {
		return
	}
	st.checking = false
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	if a.store != nil {
		_ = a.store.SetUpdateChecked(a.updateNow())
	}
	if st.open && st.kind == updateDialogChecking {
		if err != nil {
			st.kind = updateDialogFailed
			st.err = err.Error()
			return
		}
		if res == nil {
			st.kind = updateDialogLatest
			return
		}
		st.kind = updateDialogAvailable
		st.version = res.Version.String()
		st.url = res.URL
		st.pre = res.Prerelease
		return
	}
	a.finishAutomaticCheck(res, err)
	a.redraw()
}

// finishAutomaticCheck is the automatic check's share of one completion;
// the manual dialog never asked for it. Item 4 starts no automatic checks,
// so this is where the scheduling of the next step lands.
func (a *app) finishAutomaticCheck(res *update.Release, err error) {
	// Filled in with the automatic check: silence for errors and the
	// up-to-date, the deferred prompt for a newer version not announced yet.
}

// checkForUpdatesManual is the menu item's action: the dialog opens in its
// checking state and the request starts at once. While a check is already
// in flight — the automatic one's silent pass — or a dialog already shows,
// the choice does nothing, exactly as the item's disabled state says.
func (a *app) checkForUpdatesManual() {
	st := updateCheckStateOf(a)
	if st.checking || st.open {
		return
	}
	st.open = true
	st.kind = updateDialogChecking
	st.version = ""
	st.url = ""
	st.pre = false
	st.err = ""
	a.startUpdateCheck()
}

// updateCheckEnabled is the enabled state of Check for Updates… before the
// dialog gate: always, except while a check is in flight.
func (a *app) updateCheckEnabled() bool {
	return !updateCheckStateOf(a).checking
}

// closeUpdateDialog closes the dialog and cancels the request behind it
// when one is still running: closing is the one way out of the checking
// state, so it is always the cancellation there.
func (a *app) closeUpdateDialog() {
	st := updateCheckStateOf(a)
	st.open = false
	if st.kind == updateDialogChecking {
		a.cancelUpdateCheck()
	}
}

// updateCheckDialog mounts the Check for Updates dialog at the frame root,
// beside the other frame-mounted dialogs. One dialog serves every state:
// checking first, then the result in place. The buttons follow the state —
// Cancel alone while checking, Later and Open Download Page for a newer
// version, a single OK for the other outcomes.
func (a *app) updateCheckDialog(c *ui.Context) {
	p := a.pal
	st := updateCheckStateOf(a)
	if !st.open {
		return
	}

	cancel := dialogAction{key: "update-cancel", text: "Cancel", label: "Cancel"}
	primary := dialogAction{}
	switch st.kind {
	case updateDialogAvailable:
		cancel = dialogAction{key: "update-later", text: "Later", label: "Later"}
		primary = dialogAction{key: "update-open", text: "Open Download Page", label: "Open Download Page", autoFocus: true}
	case updateDialogLatest, updateDialogFailed:
		cancel = dialogAction{key: "update-ok", text: "OK", label: "OK"}
	}

	dismissed, cancelled, confirmed := dialogFrame(c, p, "update-check-modal", &st.open, "Check for Updates", 420, func() {
		switch st.kind {
		case updateDialogChecking:
			ui.Text(c, "Checking for updates…").FontSize(12.5).TextColor(p.muted).Wrap()
		case updateDialogAvailable:
			ui.Text(c, "Branchline "+st.version+" is available. You have "+releaseVersion+".").FontSize(12.5).TextColor(p.text).Wrap()
			if st.pre {
				ui.Text(c, "This is a pre-release.").FontSize(12).TextColor(p.muted).Wrap()
			}
		case updateDialogLatest:
			ui.Text(c, "Branchline "+releaseVersion+" is the latest version.").FontSize(12.5).TextColor(p.text).Wrap()
		case updateDialogFailed:
			ui.Text(c, "Could not check for updates.").FontSize(12.5).TextColor(p.text).Wrap()
			ui.Text(c, st.err).FontSize(11.5).TextColor(p.danger).Wrap()
		}
	}, cancel, primary)

	if confirmed && st.kind == updateDialogAvailable {
		url := st.url
		a.closeUpdateDialog()
		a.openRemoteWebURL(url)
		return
	}
	if cancelled || dismissed {
		a.closeUpdateDialog()
	}
}
