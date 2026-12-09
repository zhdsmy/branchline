package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// fallbackXmark is the geometric fallback of the Dismiss Error close icon,
// kept in this file so ui_kit.go stays limited to shared components.
var fallbackXmark = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4l8 8M12 4l-8 8"/></svg>`)

// syncUIState is the sync state of one repository tab, mounted through
// featureState: the askpass dialog queue, its in-memory AskPass, and
// pre-flight validation errors that session.actionErr has no room for. Every
// field but the lifecycle counters is owned by the UI thread; the dialog
// itself is the only piece background workers touch, through the
// git.Prompter closure.
type syncUIState struct {
	pass        passDialog
	ask         *git.AskPass
	silentAsk   *git.AskPass
	syncErr     string
	lastRepoGen uint64
	fetchDlg    fetchDialogState
	pullDlg     pullDialogState
	pushDlg     pushDialogUIState

	// mu guards the lifecycle counters background workers and the quit-time
	// teardown share. inflight counts running sync workers; closing is set by
	// closeSyncUI, after which the askpass script directory is removed exactly
	// once — immediately when no worker is in flight, or by the last worker
	// finishing, because a worker can still be writing the script directory
	// lazily (AskPass.scriptPath) while Close would read it without a lock.
	mu        sync.Mutex
	inflight  int
	closing   bool
	askClosed bool
}

// syncWorkerStarted records one more in-flight sync worker.
func (st *syncUIState) syncWorkerStarted() {
	st.mu.Lock()
	st.inflight++
	st.mu.Unlock()
}

// syncWorkerDone records the end of one in-flight sync worker; when teardown
// is waiting for it, the last worker to finish removes the askpass script
// directory — the only moment no worker can still be creating it lazily.
func (st *syncUIState) syncWorkerDone() {
	st.mu.Lock()
	st.inflight--
	closeAsk := st.closing && st.inflight == 0 && !st.askClosed
	if closeAsk {
		st.askClosed = true
	}
	st.mu.Unlock()
	if closeAsk {
		st.closeAskPass()
	}
}

// finishSyncClose marks the sync state as closing and removes the askpass
// script directory when no worker is in flight, or defers that to the last
// worker finishing. It is idempotent and never runs while a worker can still
// race the script's lazy creation.
func (st *syncUIState) finishSyncClose() {
	st.mu.Lock()
	st.closing = true
	closeAsk := st.inflight == 0 && !st.askClosed
	if closeAsk {
		st.askClosed = true
	}
	st.mu.Unlock()
	if closeAsk {
		st.closeAskPass()
	}
}

// closeAskPass removes the script directories of both the interactive and the
// silent askpass instances. Callers ensure no sync worker can still be running
// lazily inside AskPass.Env.
func (st *syncUIState) closeAskPass() {
	if st.ask != nil {
		st.ask.Close()
	}
	if st.silentAsk != nil {
		st.silentAsk.Close()
	}
}

// askDirForTest returns the askpass script directory once it has been
// created, for tests asserting the teardown removes it. Creation is
// serialized by the once inside scriptPath, so after Env has returned the
// directory never changes again and no worker can still be assigning it.
func (st *syncUIState) askDirForTest() string {
	if st.ask == nil {
		return ""
	}
	env, err := st.ask.Env()
	if err != nil {
		return ""
	}
	for _, e := range env {
		if path, ok := strings.CutPrefix(e, "SSH_ASKPASS="); ok {
			return filepath.Dir(path)
		}
	}
	return ""
}

// syncUIRetired is the window's quit mark of the sync states: once
// closeSyncUI ran, every lookup returns a closed state instead of a tab's
// own. It lives in appFeatures because quitting retires every tab at once.
type syncUIRetired struct{ retired bool }

func syncRetired(a *app) *syncUIRetired {
	return appFeatureState(a, func() *syncUIRetired { return &syncUIRetired{} })
}

// syncStateFor returns the current tab's sync state, creating it — and its
// in-memory git.AskPass instances — on first use: each tab has its own
// credential question queue and askpass script directory. It runs on the UI
// thread. Once closeSyncUI has retired the window's states every lookup
// returns a fresh closed state — whose dialog turns questions down and whose
// syncRepo hands out nothing — instead of building an orphaned live one
// behind the teardown.
func syncStateFor(a *app) *syncUIState {
	if syncRetired(a).retired {
		// Return a local closed state so the caller sees a nil ask (no new
		// syncs) without ever reviving the tab's state.
		return &syncUIState{}
	}
	st := featureState(a, func() *syncUIState {
		st := &syncUIState{}
		st.pass.owner = a.session
		st.ask = git.NewAskPass(st.pass.prompter(a))
		st.silentAsk = git.NewAskPass(cancelAllPrompts)
		return st
	})
	if gen := a.session.Generation(); gen != st.lastRepoGen {
		// The tab's own repository switched or closed — the state belongs to
		// one tab and compares against that tab's session only, so a tab
		// switch never gets here: drop validation errors of the old
		// repository and cancel any parked askpass question so its worker is
		// released instead of waiting on a dialog of a repo that is gone.
		st.lastRepoGen = gen
		st.syncErr = ""
		st.pass.cancelAll()
		// The Fetch, Pull and Push dialogs' captured remotes, branches and HEAD
		// belong to the old repository: close them without syncing or
		// remembering anything.
		st.fetchDlg = fetchDialogState{}
		st.pullDlg = pullDialogState{}
		st.pushDlg.clearPushDraft()
		st.pushDlg.repoGen = gen
	}
	return st
}

// shutdown closes one sync state for good: the credential dialog closes —
// every worker parked on a question wakes with cancel and later questions
// are turned down at once — and the askpass script directory goes at once
// when no worker is in flight, or with the last worker finishing. Closing a
// tab and quitting both end a state here.
func (st *syncUIState) shutdown() {
	st.pass.close()
	st.finishSyncClose()
}

// closeTabSyncUI shuts the sync state of the current tab down, as its tab
// closes; a tab that never synced closes a state that holds nothing yet.
func closeTabSyncUI(a *app) {
	syncStateFor(a).shutdown()
}

// closeSyncUIDialog retires the window's sync states and closes every tab's
// askpass dialog: closing the dialogs first releases every worker parked on
// a question and turns questions arriving later down immediately, so the
// worker drain in test teardown cannot hang on a dialog nobody renders
// anymore. The active tab's state is returned without touching its askpass
// script directory yet, so the caller can finish the teardown after its
// workers drain; every other tab's state shuts down at once, its directory
// removal deferred to its last in-flight worker. After the call
// syncStateFor never builds an orphaned live state behind the teardown —
// even when it runs before the first lookup — and a repeated call finds
// the states retired and returns nil.
func (a *app) closeSyncUIDialog() *syncUIState {
	ret := syncRetired(a)
	if ret.retired {
		return nil
	}
	var active *syncUIState
	for _, tab := range a.tabs {
		a.inTab(tab, func() {
			st := syncStateFor(a)
			if tab != a.tabs[a.activeTab] {
				st.shutdown()
				return
			}
			st.pass.close()
			active = st
		})
	}
	ret.retired = true
	return active
}

// closeSyncUIAskPass removes the askpass script's temporary directory. It must
// run only after every background worker has drained: a worker still inside
// git.SSHExecutor.env or git.LocalExecutor.Run can be writing the very a.dir
// field AskPass.Close reads without a lock, and the script file must exist
// for as long as a command can still start with it.
func closeSyncUIAskPass(st *syncUIState) {
	if st != nil {
		st.closeAskPass()
	}
}

// closeSyncUI is the product quit path, registered on mygo.App.OnQuit: it
// shuts down the sync state of every tab — the askpass dialog closes so
// every worker parked on a question wakes with cancel, then the askpass
// script directory goes, at once when no sync worker is in flight, or
// through the last finishing worker when one is, because removing it while
// a worker can still create it lazily would race the lock-free read inside
// AskPass.Close. It is idempotent: a repeated call finds the states retired.
func (a *app) closeSyncUI() {
	if st := a.closeSyncUIDialog(); st != nil {
		st.finishSyncClose()
	}
}

// syncNoteError is an operation that finished without an error but had nothing
// to transfer: pull found nothing to fetch or push had nothing to send. The
// note is shown as a toast instead of an error.
type syncNoteError struct{ note string }

func (e *syncNoteError) Error() string { return e.note }

func syncNote(err error) string {
	var n *syncNoteError
	if errors.As(err, &n) {
		return n.note
	}
	return ""
}

func noted(note string, err error) error {
	if err == nil && note != "" {
		return &syncNoteError{note: note}
	}
	return err
}

// syncActionsEnabled is the one enabled condition of the sync actions —
// the toolbar's Fetch, Pull and Push buttons and the Repository menu's six
// sync items alike: a repository is open and no operation is in flight.
func (a *app) syncActionsEnabled() bool {
	return a.session.HasRepo() && !a.session.Busy()
}

// syncToolbar builds the top-right toolbar: repository operation
// busy status, dismissible error status, and the Fetch, Pull, Push actions.
func (a *app) syncToolbar(c *ui.Context) {
	p := a.pal
	st := syncStateFor(a)

	if a.session.Busy() {
		label := a.session.BusyLabel()
		if label == "" {
			label = "Working"
		}
		ui.Row(c.Key("busy-status")).
			Height(24).
			PaddingX(8).
			Radius(6).
			Background(p.hover).
			AlignItems(ui.Center).
			Role(ui.RoleStatus).
			Label("Repository Status").
			Busy(true).
			Children(func() {
				ui.Text(c, label+"…").FontSize(12).TextColor(p.muted).SingleLine()
			})
	} else {
		errText := ""
		if err := a.session.ActionErr(); err != nil {
			errText = git.RedactText(err.Error())
		} else if st.syncErr != "" {
			errText = st.syncErr
		}
		if errText != "" {
			ui.Row(c.Key("action-err")).
				Height(24).
				Padding(0, 4, 0, 8).
				Gap(4).
				Radius(6).
				Background(p.danger.Alpha(0.14)).
				AlignItems(ui.Center).
				Role(ui.RoleStatus).
				Label("Repository Error").
				Children(func() {
					ui.Text(c, errText).FontSize(12).TextColor(p.danger).SingleLine().MaxWidth(240)
					dismiss := iconBtn(c.Key("dismiss-err"), "xmark", fallbackXmark, 10, p.danger, "Dismiss Error", p)
					if dismiss.Clicked() {
						a.session.ClearActionErr()
						st.syncErr = ""
					}
				})
		}
	}

	disabled := !a.syncActionsEnabled()
	// The Fetch button opens the Fetch dialog; holding Option it fetches all
	// remotes as a click always did.
	fetch := toolbarActionBtnTip(c.Key("sync-fetch"), "arrow.triangle.2.circlepath", fallbackSync, "Fetch",
		"Fetch — hold Option to fetch all remotes directly", p, disabled)
	if fetch.Clicked() {
		if fetch.ClickModifiers()&ui.Alt != 0 {
			a.syncFetch()
		} else {
			a.openFetchDialog()
		}
	}
	// The Pull button opens the Pull dialog; holding Option it pulls the
	// upstream as a click always did.
	pull := toolbarActionBtnTip(c.Key("sync-pull"), "arrow.down", fallbackDownArr, "Pull",
		"Pull — hold Option to pull the upstream directly", p, disabled)
	if pull.Clicked() {
		if pull.ClickModifiers()&ui.Alt != 0 {
			a.syncPull()
		} else {
			a.openPullDialog()
		}
	}
	// The Push button opens the Push dialog; holding Option it pushes the
	// current branch as a click always did.
	push := toolbarActionBtnTip(c.Key("sync-push"), "arrow.up", fallbackUpArr, "Push",
		"Push — hold Option to push the current branch directly", p, disabled)
	if push.Clicked() {
		if push.ClickModifiers()&ui.Alt != 0 {
			a.syncPush()
		} else {
			a.openPushDialog()
		}
	}

	// The askpass modal is built from the toolbar pass: ui.Modal mounts into
	// the window-level overlayRoot, so it is not clipped by the toolbar strip.
	// The Push, Fetch and Pull dialogs mount beneath it, so a question of
	// their workers can never hide behind the dialog it belongs to.
	a.pushDialog(c)
	a.fetchDialog(c)
	a.pullDialog(c)
	st.pass.view(c, p)
}

// cancelAllPrompts is the prompter of silentAsk: every interactive question
// arriving from an unattended operation cancels immediately without touching
// the interactive passDialog queue.
func cancelAllPrompts(string) (string, bool) {
	return "", false
}

// syncRepo returns a repository copy whose executor asks through the in-memory
// askpass dialog, and captures the repository generation on the UI thread so
// completions of an older repository can be dropped.
func (a *app) syncRepo() (*git.Repo, uint64) {
	st := syncStateFor(a)
	repo := a.session.Repo()
	if repo == nil || st.ask == nil {
		return nil, a.session.Generation()
	}
	return repoWithAskPass(repo, st.ask, a.tokenCredentials()), a.session.Generation()
}

// silentSyncRepo returns a repository copy whose executor uses the
// non-interactive askpass instance: bound hosting-account credentials still
// answer, while any user question cancels at once without affecting the
// interactive passDialog queue used by concurrent operations such as Clone or
// a manual sync on another repository.
func (a *app) silentSyncRepo() (*git.Repo, uint64) {
	st := syncStateFor(a)
	repo := a.session.Repo()
	if repo == nil || st.silentAsk == nil {
		return nil, a.session.Generation()
	}
	return repoWithAskPass(repo, st.silentAsk, a.tokenCredentials()), a.session.Generation()
}

// dropIfStale reports whether the completion arriving from a sync operation
// still belongs to the open repository; a stale one is dropped silently.
func dropIfStale(a *app, gen uint64) bool {
	return a.session.Generation() != gen
}

// The sync entry points return early when the session is busy: a click
// reaching them mid-operation must leave both the running operation's state
// and the displayed errors untouched.
func (a *app) syncFetch() {
	// Captured on the UI thread by value: the worker never reads the store.
	fetchTags := a.store.Settings().FetchTags
	a.syncFetchOpts(git.FetchOptions{All: true, Prune: true, Tags: fetchTags})
}

// syncFetchOpts runs one fetch with the given options through the session's
// sync lifecycle. A fetch aimed at one remote first confirms the remote is
// still configured — with git remote through refs — so a remote deleted
// after its fetch was asked for is never fetched, and the refusal is the
// error the toolbar shows.
func (a *app) syncFetchOpts(opts git.FetchOptions) {
	if a.session.Busy() {
		return
	}
	st := syncStateFor(a)
	repo, gen := a.syncRepo()
	if repo == nil {
		return
	}
	st.syncErr = ""
	st.syncWorkerStarted()
	if !a.session.doThen("Fetching", func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		if opts.Remote != "" && !opts.All {
			refs, err := repo.Refs()
			if err != nil {
				return err
			}
			if !slices.Contains(refs.Remotes, opts.Remote) {
				return fmt.Errorf("The remote %s no longer exists.", opts.Remote)
			}
		}
		return repo.FetchOpts(opts)
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		// The fetch — success or failure — is the moment the automatic
		// fetch's interval counts from.
		noteRepoFetched(a)
	}) {
		st.syncWorkerDone()
	}
}

func (a *app) syncPull() {
	if a.session.Busy() {
		return
	}
	st := syncStateFor(a)
	repo, gen := a.syncRepo()
	if repo == nil {
		return
	}
	st.syncErr = ""
	st.syncWorkerStarted()
	if !a.session.doThen("Pulling", func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		note, err := repo.PullNote(git.PullOptions{Rebase: false})
		return noted(note, err)
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		// A pull fetches before it merges: its end restarts the automatic
		// fetch's interval like a fetch's does.
		noteRepoFetched(a)
		if note := syncNote(err); note != "" {
			a.session.ClearActionErr()
			a.toast = note
		}
	}) {
		st.syncWorkerDone()
	}
}

// pushTarget is the branch and remote a Push click sends. The worker resolves
// it from live refs so the decision never depends on a stale snapshot. Every
// target names its remote, its local branch and the branch it lands on, so
// the push the user configured through push.default, remote.pushDefault or
// branch.<name>.pushRemote can never redirect it.
type pushTarget struct {
	branch      string
	remote      string
	dest        string
	setUpstream bool
}

// currentBranchOf returns the checked-out branch of refs, nil when detached.
func currentBranchOf(refs git.Refs) *git.Branch {
	for i := range refs.Branches {
		if refs.Branches[i].Current {
			return &refs.Branches[i]
		}
	}
	return nil
}

// defaultRemoteOf is the repository's primary remote: origin when there is
// one, otherwise the first remote.
func defaultRemoteOf(refs git.Refs) string {
	for _, r := range refs.Remotes {
		if r == "origin" {
			return r
		}
	}
	if len(refs.Remotes) > 0 {
		return refs.Remotes[0]
	}
	return ""
}

// Push pre-flight validation messages. The unborn-branch text is checked
// first, so an empty repository or a not yet committed --orphan branch is
// never misread as a detached HEAD.
const (
	errMsgPushDetached = "HEAD is detached: check out a branch to push it."
	errMsgPushUnborn   = "Current branch has no commits yet: make a commit before pushing."
	errMsgPushNoRemote = "The repository has no remote to push to."
	errMsgPushNoBranch = "HEAD does not point to a local branch."
)

// snapshotHeadKind classifies the HEAD state from a loaded snapshot without
// running git: the refs half decides a born branch, and the status half — read
// in the same snapshot — separates an unborn branch (no head yet, but a branch
// name) from a detached HEAD (a head but no branch). The second return value
// is false for every inconsistent combination, so the caller falls through to
// the worker's live probe instead of trusting a snapshot torn by a concurrent
// checkout between its two reads.
func snapshotHeadKind(refs git.Refs, status git.Status) (git.HEADKind, bool) {
	if currentBranchOf(refs) != nil {
		return git.HEADBranch, true
	}
	if status.Head == "" {
		if status.Branch != "" && status.Branch != "(unknown)" {
			return git.HEADUnborn, true
		}
		return 0, false
	}
	if status.Branch == "" {
		return git.HEADDetached, true
	}
	return 0, false
}

// resolvePushTarget applies the push decision to refs and the HEAD state,
// sharing the Push dialog's defaults: the source side is validated before the
// destination side, so an unborn branch reports before a missing remote
// exactly like a detached HEAD does. A branch with a live upstream pushes to
// the upstream's remote and the branch it tracks there; a branch without one
// publishes to the default remote under its own name with upstream tracking —
// the upstream that cannot be split against the configured remotes, because
// its remote was deleted since the tracking was set up, counts as none. An
// unborn branch, a detached HEAD, or a remoteless repository is a pre-flight
// validation error. The resolved target always names its remote and branches
// explicitly: the push never falls back to a bare git push, so neither
// push.default nor the pushRemote configuration can redirect or widen it.
func resolvePushTarget(refs git.Refs, headKind git.HEADKind) (pushTarget, error) {
	switch headKind {
	case git.HEADUnborn:
		return pushTarget{}, errors.New(errMsgPushUnborn)
	case git.HEADDetached:
		return pushTarget{}, errors.New(errMsgPushDetached)
	}
	b := currentBranchOf(refs)
	if b == nil {
		return pushTarget{}, errors.New(errMsgPushNoBranch)
	}
	if upRemote, upBranch, ok := liveUpstreamOf(*b, refs.Remotes); ok {
		return pushTarget{branch: b.Name, remote: upRemote, dest: upBranch}, nil
	}
	remote := defaultRemoteOf(refs)
	if remote == "" {
		return pushTarget{}, errors.New(errMsgPushNoRemote)
	}
	return pushTarget{branch: b.Name, remote: remote, dest: b.Name, setUpstream: true}, nil
}

func (a *app) syncPush() {
	if a.session.Busy() {
		return
	}
	st := syncStateFor(a)
	repo, gen := a.syncRepo()
	if repo == nil {
		return
	}
	st.syncErr = ""
	a.session.ClearActionErr()

	// Pre-flight validation runs on the UI thread against the loaded snapshot:
	// an unborn branch, a detached HEAD, or a remoteless repository shows a
	// dismissible error without starting git. The snapshot
	// is trusted only when the last load succeeded; a failed load — an SSH
	// repository whose encrypted key had no askpass yet, or a repository that
	// broke after opening — defers validation to the worker, which probes refs
	// and the HEAD state live through the askpass-enabled repository. An
	// inconsistent snapshot classification also falls through to the worker,
	// so a checkout landing between the snapshot's two reads is never misread.
	// The worker re-reads refs either way, so a branch checked out after the
	// last snapshot still publishes correctly and never to the wrong upstream.
	if a.session.Loaded() && a.session.LoadErr() == nil {
		snap := a.session.Snapshot()
		if headKind, ok := snapshotHeadKind(snap.Refs, snap.Status); ok {
			if _, err := resolvePushTarget(snap.Refs, headKind); err != nil {
				st.syncErr = err.Error()
				return
			}
		}
	}

	st.syncWorkerStarted()
	if !a.session.doThen("Pushing", func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		refs, err := repo.Refs()
		if err != nil {
			return err
		}
		// A born branch never pays for the probe: only when no current branch
		// is among the refs does the worker classify HEAD live, so the hot
		// path adds no process or SSH round-trip. The probe preserves the
		// error of a corrupt repository or a dropped connection instead of
		// misreading it as unborn or detached.
		headKind := git.HEADBranch
		if currentBranchOf(refs) == nil {
			headKind, _, err = repo.HeadState()
			if err != nil {
				return err
			}
			if headKind == git.HEADBranch {
				// HEAD moved onto a born branch between Refs and HeadState:
				// re-read once so the target names that branch rather than a
				// stale or empty one.
				refs, err = repo.Refs()
				if err != nil {
					return err
				}
			}
		}
		target, err := resolvePushTarget(refs, headKind)
		if err != nil {
			return err
		}
		// Every resolved target carries an explicit remote, source branch and
		// destination branch, so the push never delegates its choice of refs
		// to the user's push.default or pushRemote configuration.
		note, err := repo.PushNote(target.remote, target.branch, target.dest, target.setUpstream, false, false)
		return noted(note, err)
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		if note := syncNote(err); note != "" {
			a.session.ClearActionErr()
			a.toast = note
		}
	}) {
		st.syncWorkerDone()
	}
}
