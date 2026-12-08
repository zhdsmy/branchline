package app

import (
	"context"
	"time"

	"github.com/egoist/mygo"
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

	// The automatic prompt waiting for every other dialog to close: its
	// version, pre-release flag and download page, captured at the check's
	// completion. Empty means nothing waits.
	pendingVersion   string
	pendingURL       string
	pendingPre       bool
	pendingAvailable bool

	// runOnMain hands the production timers' beats to the UI thread: nil in
	// tests, which call updateCheckTick directly.
	runOnMain func(func())
}

// updateCheckStateOf returns the app's update check state, creating it on
// first use. It runs on the UI thread.
func updateCheckStateOf(a *app) *updateCheckState {
	return appFeatureState(a, func() *updateCheckState { return &updateCheckState{} })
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

// finishAutomaticCheck is the automatic check's share of one completion —
// the manual dialog never asked for it. Failure and up-to-date are silent;
// a newer version waits in pendingVersion for the frame to prompt with,
// unless the prompt already announced exactly it: one version interrupts
// the user at most once.
func (a *app) finishAutomaticCheck(res *update.Release, err error) {
	if err != nil || res == nil {
		return
	}
	version := res.Version.String()
	if a.store != nil {
		if _, notified := a.store.UpdateCheck(); notified == version {
			return
		}
	}
	st := updateCheckStateOf(a)
	st.pendingVersion = version
	st.pendingURL = res.URL
	st.pendingPre = res.Prerelease
	st.pendingAvailable = true
}

// updateCheckDue is the scheduling rule of the automatic check, a pure
// decision over exactly its three inputs: the moment, when the last check
// completed — the zero time meaning never — and whether the user switched
// the automatic check off. Disabled never checks; never-checked checks at
// once; afterwards a check is due once twenty-four hours passed since the
// last one, so a check by hand counts toward the same daily budget.
func updateCheckDue(now, last time.Time, disabled bool) bool {
	if disabled {
		return false
	}
	if last.IsZero() {
		return true
	}
	return !now.Before(last.Add(24 * time.Hour))
}

// updateCheckTick is one beat of the automatic check's schedule, run on the
// UI thread: the production timers hand it one after startup and one a
// minute, tests drive it directly. The setting is re-read every time, so
// switching automatic checking off stops the next due check without
// restarting anything. At most one check is ever in flight.
func updateCheckTick(a *app) {
	if a.store == nil {
		return
	}
	checkedAt, _ := a.store.UpdateCheck()
	if !updateCheckDue(a.updateNow(), checkedAt, a.store.Settings().DisableUpdateCheck) {
		return
	}
	a.startUpdateCheck()
}

// startUpdateChecks wires the automatic check into a run of the
// application: one beat about ten seconds after startup so the first check
// does not race the window opening, then one a minute. Each beat only hands
// updateCheckTick to the UI thread through the state's run-on-main handoff
// and draws nothing — a beat that starts no check costs no frame. Tests
// build their apps through newApp instead, where none of this starts, and
// drive updateCheckTick directly.
func startUpdateChecks(a *app) {
	st := updateCheckStateOf(a)
	st.runOnMain = mygo.RunOnMain
	done := make(chan struct{})
	mygo.App.OnQuit(func() { close(done) })
	beat := func() {
		if st.runOnMain != nil {
			st.runOnMain(func() { updateCheckTick(a) })
		}
	}
	go func() {
		startup := time.NewTimer(10 * time.Second)
		defer startup.Stop()
		select {
		case <-startup.C:
			beat()
		case <-done:
			return
		}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				beat()
			}
		}
	}()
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
// last of the frame's dialogs. One dialog serves every state: checking
// first, then the result in place. The buttons follow the state — Cancel
// alone while checking, Later and Open Download Page for a newer version, a
// single OK for the other outcomes.
//
// The frame is also where the automatic prompt appears: the completion only
// records the version as pending, and the first frame that drew no dialog
// before this point — no other dialog of the window, no dialog of the
// update check itself — turns the pending version into the open dialog and
// records it as announced in the same step, so one version interrupts at
// most once even if the app quits with the prompt still showing.
func (a *app) updateCheckDialog(c *ui.Context) {
	p := a.pal
	st := updateCheckStateOf(a)
	if st.pendingAvailable && !st.open && framedDialogs == 0 && a.store != nil {
		st.pendingAvailable = false
		st.open = true
		st.kind = updateDialogAvailable
		st.version = st.pendingVersion
		st.url = st.pendingURL
		st.pre = st.pendingPre
		st.err = ""
		st.pendingVersion = ""
		st.pendingURL = ""
		st.pendingPre = false
		if st.version != "" {
			_ = a.store.SetUpdateNotified(st.version)
		}
	}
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
