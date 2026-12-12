package app

import (
	"context"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/diaglog"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
	"github.com/zhdsmy/branchline/internal/update"
)

type pageKind int

const (
	pageChanges pageKind = iota
	pageHistory
)

type route struct {
	page   pageKind
	repoID string
}

// repoUIState is the interface state of one repository tab: navigation,
// scrolling, sidebar folding, the three page states and the per-tab feature
// states. app embeds it anonymously so the fields read exactly as before
// (a.historyView, &a.historyView), and switching tabs swaps one value of
// the struct instead of touching the fields one by one.
type repoUIState struct {
	route          route
	history        []route
	forward        []route
	selectedRepoID string

	navScroll  ui.ScrollState
	pageScroll ui.ScrollState
	scrolled   route
	underTop   bool

	branchesCollapsed bool
	remotesCollapsed  bool
	tagsCollapsed     bool

	// featureStates holds the per-tab feature states defined in their
	// owning ui_*.go files, reached through featureState, so adding a
	// feature does not edit this struct. Application-wide feature states
	// live in appFeatures instead.
	featureStates map[reflect.Type]any
	historyView   historyState
	changesView   changesState
	refsView      refsState
}

// app owns the single-window UI state, repository tabs, repository store, and
// active repository session. New feature states default to per-tab via
// featureState (stored in the embedded repoUIState); only states shared by
// the whole window belong in appFeatureState (stored in appFeatures). All
// fields are accessed on the UI thread; background work publishes updates
// exclusively through post.
type app struct {
	win       *mygo.Window
	store     *store.Store
	session   *session.Session
	pal       palette
	darkKnown bool
	lastDark  bool
	themeGen  int

	// tabs is the window's repository tabs and activeTab the index of the
	// one the interface shows. session is always tabs[activeTab].session,
	// and the active tab's interface state is the embedded repoUIState —
	// its own ui is empty until a switch stores the state back into it.
	// activity is the window's one record of write operations, shared by
	// every tab's session, because a write belongs to the application
	// however many tabs it crosses.
	tabs      []*repoTab
	activeTab int
	activity  *activity.Log

	// repoUIState is the active tab's interface state, mirrored here for the
	// lifetime of its tab: while the tab is active the tab's own copy is
	// empty, and switching away stores this value back into it.
	repoUIState

	// appFeatures holds the application-wide feature states reached through
	// appFeatureState: the states of features that belong to the window
	// rather than to one repository tab, like the settings dialogs, the
	// Quick Launch palette and the SSH host list. Per-tab feature states
	// live in the embedded repoUIState instead.
	appFeatures map[reflect.Type]any

	settings settingsState

	// settingsWin is the open Settings window, nil while closed.
	// settingsOpen mirrors it for headless tests, whose window hook creates
	// no window: both are set when the window opens and cleared by the
	// window's OnClosed callback. The Activity window pair follows the same
	// contract.
	settingsWin  *mygo.Window
	settingsOpen bool
	activityWin  *mygo.Window
	activityOpen bool

	toast string

	// menubar is the application menu bar while it is attached to this app:
	// assigned in Run for the live window, or by tests driving the enabled
	// state updates of their own menu instance. menubarEnabled is the last
	// enabled state applied to each item of menuBarEnabledStates, so the
	// per-frame syncMenuBarEnabled calls MenuItem.SetEnabled only when a
	// state changed. dialogOpen records whether the last built frame of the
	// main window drew a dialog through the shared frame; it gates the menu
	// bar's items both in their enabled state and in what their clicks do.
	menubar        *mygo.Menu
	menubarEnabled map[string]bool
	dialogOpen     bool

	// dockMenuSink installs the Dock menu of recent repositories: in
	// production it is App.Dock.SetMenu, assigned in Run once the window
	// exists; tests substitute a recorder. nil means no Dock integration,
	// and the per-frame revision check skips entirely. dockMenuRev is the
	// store revision the installed menu was built at, advanced by one so
	// the zero value can never match — the first frame with a sink always
	// builds.
	dockMenuSink func(*mygo.Menu)
	dockMenuRev  uint64

	// menubarSink installs the rebuilt menu bar when the settings revision
	// moves (for the Custom Commands submenu) or when a store save changes
	// the Open Recent entries (compared against menubarRecentRepos by ID and
	// label): in production it is mygo.App.SetMenu, assigned in Run once the
	// app exists; tests substitute a recorder. nil means no rebuilds — the
	// menu bar stays the one attached at startup — and the per-frame
	// revision check skips entirely. menubarRev and menubarReposRev are the
	// settings and repository-list revisions the installed bar was last
	// checked at, each advanced by one so the zero value can never match;
	// menubarRecentRepos is the Open Recent list the installed bar holds.
	// menubarAppFn resolves the app the rebuilt bar's clicks act on, as the
	// startup bar's getter does.
	menubarSink        func(*mygo.Menu)
	menubarRev         uint64
	menubarReposRev    uint64
	menubarRecentRepos []recentRepoEntry
	menubarAppFn       func() *app

	// secrets is the login keychain the GitHub token lives in. Nil turns the
	// whole feature off: nothing is read or written, no credential is bound,
	// and the settings section says the keychain is not available. The token
	// itself exists exactly once, in githubToken, read and written on the UI
	// thread alone: the startup load and the keychain writes publish through
	// post, and sync operations capture a copy before they spawn, so no lock
	// is needed and the token never travels past the askpass pipe.
	// githubHostURL is the host the token binds — https://github.com in
	// production — and githubTokenGen discards a keychain read or write a
	// newer one overtook.
	secrets        git.SecretStore
	githubToken    string
	githubHostURL  string
	githubTokenGen uint64

	// Test hooks: nil in production.
	postFn     func(func())
	spawnFn    func(func())
	openRepoFn func(store.Repo) *git.Repo

	// updateNowFn and updateFetchFn are the clock and the request of the
	// update check: nil means the wall clock and the real releases endpoint,
	// and tests substitute both — the clock so the automatic check's schedule
	// is driven by hand, the request so nothing ever reaches the network.
	updateNowFn   func() time.Time
	updateFetchFn func(ctx context.Context) (*update.Release, error)

	// menuSetEnabledFn applies a menu item's enabled state instead of
	// MenuItem.SetEnabled, which posts a native menu update tests have no
	// running event loop for.
	menuSetEnabledFn func(it *mygo.MenuItem, enabled bool)

	// Settings hooks: production implementations assigned in newApp,
	// replaced by recorders in tests. openActivityWindowFn is the same seam
	// for the Activity window.
	openSettingsWindowFn func()
	openActivityWindowFn func()
	applyAppearanceFn    func(mygo.ThemeSource)
}

func newApp(s *store.Store) *app {
	if s == nil {
		s, _ = store.Open("")
	}
	a := &app{
		store:         s,
		route:         route{page: pageChanges},
		githubHostURL: defaultGitHubHost,
		activity:      activity.New(),
	}
	a.menubarAppFn = func() *app { return a }
	tab := newRepoTab(a)
	a.tabs = []*repoTab{tab}
	a.session = tab.session
	a.openSettingsWindowFn = a.createSettingsWindow
	a.openActivityWindowFn = a.createActivityWindow
	// An entry beginning, finishing or clearing must repaint the open
	// Activity window: the write completions closing entries redraw the main
	// window only, so without this the list would show a finished operation
	// as Running until the next click.
	a.activity.OnChange = func() {
		if a.activityWin != nil {
			a.activityWin.Invalidate()
		}
	}
	a.applyAppearanceFn = mygo.Theme.SetSource
	a.wireSession(a.session)
	return a
}

// wireSession connects one tab's session to the application: the first-load
// hook, the settings reads, the preference writers, the diff choices every
// session of the window shares — read from the store once, so a choice made
// in one tab is every tab's — and the one activity log every session
// shares: a write belongs to the application however many tabs it crosses.
func (a *app) wireSession(s *session.Session) {
	s.Activity = a.activity
	s.OnFirstLoad = a.onRepoFirstLoaded
	s.OnWriteDone = a.noteBackgroundWrite
	s.SettingsFunc = a.store.Settings
	s.DiffPrefs = appFeatureState(a, func() *session.DiffPrefs {
		prefs := a.store.Settings()
		return &session.DiffPrefs{
			IgnoreSpace:  prefs.IgnoreSpace,
			ChangesOnly:  prefs.DiffChangesOnly,
			ContextLines: prefs.DiffContextLines,
			ContextSaved: prefs.DiffContextSaved,
			Wrap:         prefs.DiffWrap,
		}
	})
	s.SetDateOrder(a.store.Settings().DateOrder)
	s.SaveIgnoreSpace = func(v bool) error {
		return saveIgnoreSpacePref(a, v)
	}
	s.SaveDiffChangesOnly = func(v bool) error {
		return saveDiffChangesOnlyPref(a, v)
	}
	s.SaveDiffContextLines = func(v int) error {
		return saveDiffContextLinesPref(a, v)
	}
	s.SaveDiffWrap = func(v bool) error {
		return saveDiffWrapPref(a, v)
	}
}

// post schedules fn on the UI thread against whichever tab is active when
// fn runs. Use post directly only for window-level completions (settings,
// update checks, repository-list management, global dialogs); background
// completions that read or write a.session, per-tab featureState, or
// repoUIState must capture a.postInTab() on the UI thread before spawning
// so they return to their owning tab and drop if that tab closes.
func (a *app) post(fn func()) {
	if a.postFn != nil {
		a.postFn(fn)
		return
	}
	if a.win == nil {
		return
	}
	a.win.Update(func() {
		fn()
		a.redraw()
	})
}

func (a *app) spawn(fn func()) {
	if a.spawnFn != nil {
		a.spawnFn(fn)
		return
	}
	go fn()
}

func (a *app) buildGitRepo(meta store.Repo) *git.Repo {
	if a.openRepoFn != nil {
		return a.openRepoFn(meta)
	}
	if a.store != nil {
		prefs := a.store.Settings()
		return git.New(meta.ExecutorFor(prefs))
	}
	return session.DefaultOpenGitRepo(meta)
}

func (a *app) redraw() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *app) activeRepoID() string {
	if a.session == nil || !a.session.HasRepo() {
		return ""
	}
	return a.session.Meta().ID
}

// openRepo opens meta in the active session and records it as the active
// repository in the store when it has a persisted ID. A repository another
// tab already holds is never opened twice: the window switches to that tab
// instead, and no git read runs for it — the tab's session already holds
// the repository loaded, unless the tab was restored at startup and shows
// for the first time, which is when it loads.
func (a *app) openRepo(meta store.Repo) {
	if meta.ID != a.activeRepoID() {
		if i := a.tabHolding(meta.ID); i >= 0 {
			if a.inTabSwap() {
				// Switching tabs mid-swap would corrupt the swapped-out
				// active tab's state; defer the switch until runInTab
				// restores the session invariant.
				target := a.tabs[i]
				a.post(func() {
					for j, t := range a.tabs {
						if t == target {
							a.switchTab(j)
							return
						}
					}
				})
				return
			}
			a.switchTab(i)
			return
		}
	}
	if a.activeRepoID() != meta.ID {
		a.history = nil
		a.forward = nil
	}
	a.selectedRepoID = meta.ID
	a.route.repoID = meta.ID
	a.session.Open(meta)
	if a.store != nil && meta.ID != "" {
		_ = a.store.Touch(meta.ID)
		a.saveTabs()
	}
}

// requestOpenRepo handles user requests. An already open tab is safe to
// activate, but replacing a session must not detach its running write.
func (a *app) requestOpenRepo(meta store.Repo) {
	if meta.ID != "" && meta.ID == a.activeRepoID() {
		return
	}
	if a.tabHolding(meta.ID) < 0 {
		if a.session.BusyLabel() == autoFetchLabel && !a.inTabSwap() {
			a.openInNewTab(meta)
			return
		}
		if a.session.Busy() {
			a.toast = "Wait for the running operation in '" + tabName(a.currentTab()) + "' to finish before replacing its repository."
			return
		}
		if a.session.HasRepo() && hasCommitDraft(&a.changesView) {
			a.openInNewTab(meta)
			return
		}
	}
	a.openRepo(meta)
}

// switchRepoByID opens the repository identified by id from the store.
func (a *app) switchRepoByID(id string) bool {
	if a.store == nil || id == "" {
		return false
	}
	if id == a.activeRepoID() {
		return true
	}
	meta, ok := a.store.Get(id)
	if !ok {
		return false
	}
	a.requestOpenRepo(meta)
	return true
}

// openStartupRepo opens BRANCHLINE_OPEN when set, otherwise the tabs of the
// last session, or failing those the last active or most recently opened
// repository stored in internal/store. When none exist, the window stays in
// the empty repository state.
func (a *app) openStartupRepo() {
	if raw := strings.TrimSpace(os.Getenv("BRANCHLINE_OPEN")); raw != "" {
		target, err := resolveRepoTarget(raw)
		if err != nil {
			a.toast = "Cannot open BRANCHLINE_OPEN: " + err.Error()
			return
		}
		if a.store != nil {
			if saved, addErr := a.store.Add(target); addErr == nil {
				target = saved
			}
		}
		a.openRepo(target)
		return
	}
	if a.store == nil || a.restoreTabs() {
		return
	}
	if activeID, set := a.store.ActiveTab(); set && activeID != "" {
		if meta, ok := a.store.Get(activeID); ok {
			a.openRepo(meta)
			return
		}
	}
	if repos := a.store.Repos(); len(repos) > 0 {
		a.openRepo(repos[0])
	}
}

func (a *app) showMainWindow() {
	if a.win == nil {
		return
	}
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Show()
	a.win.Focus()
	mygo.App.Focus()
}

// openUserStore opens the user's repository list. notice is the startup
// message the user must see when the file was corrupt: where its backup
// is, or that the changes of this run will not be saved.
func openUserStore() (s *store.Store, notice string) {
	s, notice, _ = store.OpenUserNotice(os.LookupEnv, func() (string, error) {
		return mygo.App.Path(mygo.PathUserData)
	})
	return s, notice
}

// Run starts the Branchline desktop application and blocks until it quits.
func Run() error {
	dataDir, dataDirOverridden, err := configureDataDir(os.LookupEnv, mygo.App.SetPath)
	if err != nil {
		return err
	}
	if !mygo.App.RequestSingleInstanceLock() {
		if dataDirOverridden {
			return store.DataDirSingleInstanceError(dataDir)
		}
		return nil
	}
	// The diagnostics log lives in the logs directory — inside the data
	// directory when one is configured — and starts writing once this process
	// owns the single-instance lock: a rejected second launch leaves the live
	// instance's log untouched, and a test or library caller that never runs
	// this line leaves logging off entirely.
	if logs, logErr := mygo.App.Path(mygo.PathLogs); logErr == nil {
		diaglog.SetDir(logs)
		datadir := "default"
		if dataDirOverridden {
			datadir = "override"
		}
		diaglog.Log("start", "pid", strconv.Itoa(os.Getpid()), "datadir", datadir)
	}
	var mainApp *app
	menubar := appMenuBar(func() *app { return mainApp })
	deepLinks := &deepLinkRouter{}
	mygo.App.WhenReady(func() {
		s, notice := openUserStore()
		a := newApp(s)
		a.secrets = &git.Keychain{}
		if notice != "" {
			a.toast = notice
		}
		a.menubar = menubar
		a.applyStartupAppearance()
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:                mygo.App.Name(),
			Width:                1180,
			Height:               780,
			MinWidth:             880,
			MinHeight:            580,
			StateKey:             "main",
			TitleBarStyle:        mygo.TitleBarHidden,
			TitleBarHeight:       topBarTotalHeight,
			TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
			Vibrancy:             mygo.VibrancySidebar,
			BackgroundColor:      "light-dark(#fbfbfc, #151619)",
			Content:              ui.View(a.view),
		})
		mainApp = a
		a.dockMenuSink = mygo.App.Dock.SetMenu
		a.menubarSink = mygo.App.SetMenu
		a.menubarAppFn = func() *app { return mainApp }
		mygo.App.OnQuit(a.closeSyncUI)
		a.loadGitHubToken()
		startUpdateChecks(a)
		startAutoRefresh(a)
		a.openStartupRepo()
		// Links that arrived before the app existed — the one it may have
		// been launched with — flush after the startup repository opened,
		// in the order they arrived.
		deepLinks.start(a)
	})
	mygo.App.OnActivate(func(bool) {
		if mainApp != nil {
			mainApp.showMainWindow()
		}
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		if mainApp != nil {
			mainApp.showMainWindow()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		mygo.App.Quit()
	})
	// Registered before Run so the URL the app was launched with reaches the
	// router: it queues while mainApp does not exist yet and hands over
	// directly afterwards.
	mygo.App.OnOpenURL(deepLinks.receive)
	// The menu bar is the one appMenuBar built above; its items act on the
	// app WhenReady assigns to mainApp, resolved when each click runs.
	mygo.App.SetMenu(menubar)
	return mygo.App.Run()
}
