package app

import (
	"context"
	"slices"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// maxTabs bounds the window's repository tabs. Every tab keeps its
// session's snapshot in memory, and past ten the strip's tabs shrink to
// their minimum width and stop showing a readable name.
const maxTabs = 10

// tabLimitToast is what asking for a tab past maxTabs shows instead.
const tabLimitToast = "Close a tab to open another: a window holds 10 tabs at most."

// repoTab is one repository tab: its session, and its interface state while
// the tab is not active. The active tab's interface state lives in the
// app's embedded repoUIState instead, so ui here is empty exactly while its
// tab is active.
type repoTab struct {
	session *session.Session
	ui      repoUIState

	// stripName, stripLabel and stripCloseLabel cache the strip's composed
	// strings of the frame that built them: the steady frame allocates
	// nothing for them, and a rename or an opening recomposes exactly once.
	stripName       string
	stripLabel      string
	stripCloseLabel string
	// stripTip caches the tab's tooltip the same way, composed for
	// stripTipFor.
	stripTip    string
	stripTipFor tabTipKey

	// pending is the repository a tab restored at startup opens the first
	// time it shows, while hasPending is set. Startup loads only the active
	// tab's repository: a window restoring ten tabs runs one load, and asks
	// no SSH credential for a tab the user never looks at.
	pending    store.Repo
	hasPending bool

	// mark is what the strip shows of the last write that finished while
	// the tab was in the background, until the tab shows again.
	mark tabMark
}

// tabMark is the outcome of a write that finished in a background tab.
type tabMark int

const (
	tabMarkNone tabMark = iota
	tabMarkFinished
	tabMarkFailed
)

// noteBackgroundWrite is every session's OnWriteDone. A write finishing in
// the tab on screen shows its own outcome; one finishing in a background
// tab — where its completion runs swapped in — marks that tab in the strip
// and says so in a toast naming the repository, while its error waits in
// the tab for the user to switch back.
func (a *app) noteBackgroundWrite(label string, err error) {
	if !a.inTabSwap() {
		return
	}
	tab := a.currentTab()
	name := tabName(tab)
	if err != nil {
		tab.mark = tabMarkFailed
		a.toast = label + " failed in " + name
		return
	}
	tab.mark = tabMarkFinished
	a.toast = label + " finished in " + name
}

// repo returns the repository tab holds: the one its session has open, or
// the one a restored tab opens once it shows.
func (tab *repoTab) repo() (store.Repo, bool) {
	if tab.hasPending {
		return tab.pending, true
	}
	if tab.session.HasRepo() {
		return tab.session.Meta(), true
	}
	return store.Repo{}, false
}

// tabHolding returns the index of the tab holding the repository id, open
// or waiting to open, or -1 when no tab holds it or id is empty.
func (a *app) tabHolding(id string) int {
	if id == "" {
		return -1
	}
	for i, tab := range a.tabs {
		if meta, ok := tab.repo(); ok && meta.ID == id {
			return i
		}
	}
	return -1
}

// tabsFull reports whether the window already holds maxTabs tabs, showing
// the toast that says so when it does.
func (a *app) tabsFull() bool {
	if len(a.tabs) < maxTabs {
		return false
	}
	a.toast = tabLimitToast
	return true
}

// newRepoTab builds a tab with a fresh session and no repository. The
// session posts through the tab's own wrapper: every completion of its
// reads and writes runs inside runInTab, so a worker finishing after the
// user switched away still mutates the tab it started in — and the eighty
// some write and read callbacks of the interface need no per-tab awareness
// of their own.
func newRepoTab(a *app) *repoTab {
	tab := &repoTab{}
	post := func(fn func()) {
		a.post(func() { a.runInTab(tab, fn) })
	}
	tab.session = session.New(post, a.spawn, a.buildGitRepo)
	return tab
}

// addTab appends an empty tab — a fresh session with no repository —
// without activating it.
func (a *app) addTab() {
	tab := newRepoTab(a)
	a.wireSession(tab.session)
	a.tabs = append(a.tabs, tab)
}

// inTabSwap reports whether a runInTab background callback currently has a
// non-active tab swapped into a.session and a.repoUIState.
func (a *app) inTabSwap() bool {
	return a.session != a.tabs[a.activeTab].session
}

// activateTab moves the tab at index i into the app's live fields (session,
// repoUIState and activeTab) and clears the tab's stored copy so the active
// tab's state lives in one place alone. Callers save or discard the outgoing
// active tab's state before calling it. A tab restored at startup opens its
// repository here, the first time it shows.
func (a *app) activateTab(i int) {
	next := a.tabs[i]
	a.repoUIState = next.ui
	next.ui = repoUIState{}
	a.session = next.session
	a.activeTab = i
	next.mark = tabMarkNone
	if next.hasPending {
		a.openPending(next)
	}
}

// openPending opens the repository the active tab, restored at startup,
// waited to show. It opens the repository's entry as the list holds it now,
// so a rename made meanwhile shows.
func (a *app) openPending(tab *repoTab) {
	meta := tab.pending
	tab.pending, tab.hasPending = store.Repo{}, false
	if a.store != nil {
		if fresh, ok := a.store.Get(meta.ID); ok {
			meta = fresh
		}
	}
	a.openRepo(meta)
}

// restoreTabs reopens the tabs of the last session in their order: at most
// maxTabs of them, skipping repositories gone from the list and any listed
// twice. Only the active tab's repository loads now; the others open the
// first time they show. It reports false, opening nothing, when none of
// the saved tabs is in the list any more. It runs once, at startup, while
// the window holds its first tab alone.
func (a *app) restoreTabs() bool {
	var metas []store.Repo
	for _, id := range a.store.OpenTabs() {
		meta, ok := a.store.Get(id)
		if !ok || slices.ContainsFunc(metas, func(m store.Repo) bool { return m.ID == id }) {
			continue
		}
		metas = append(metas, meta)
		if len(metas) == maxTabs {
			break
		}
	}
	if len(metas) == 0 {
		return false
	}
	activeID, _ := a.store.ActiveTab()
	active := max(slices.IndexFunc(metas, func(m store.Repo) bool { return m.ID == activeID }), 0)
	for range len(metas) - 1 {
		a.addTab()
	}
	for i, meta := range metas {
		if i != active {
			a.tabs[i].pending, a.tabs[i].hasPending = meta, true
		}
	}
	a.tabs[a.activeTab].ui = a.repoUIState
	a.activateTab(active)
	a.openRepo(metas[active])
	return true
}

// switchTab activates the tab at index i: the active tab's interface state
// is stored back into it, the new tab's state moves into the app, and the
// session follows. The state moves as one struct value rather than field
// by field, so a callback holding &a.historyView or a scroll the user left
// mid-glide survives the round trip untouched.
func (a *app) switchTab(i int) {
	if a.inTabSwap() {
		panic("app: switchTab called inside runInTab")
	}
	if i < 0 || i >= len(a.tabs) || i == a.activeTab {
		return
	}
	a.tabs[a.activeTab].ui = a.repoUIState
	a.activateTab(i)
	a.saveTabs()
	a.redraw()
}

// hasTab reports whether tab is still one of the window's tabs: a tab the
// user closed is gone from the list, and work it started must no longer
// publish into it.
func (a *app) hasTab(tab *repoTab) bool {
	for _, t := range a.tabs {
		if t == tab {
			return true
		}
	}
	return false
}

// currentTab returns the tab owning a.session: inside a runInTab swap the
// swapped-in tab, outside it the active tab by the session invariant. The
// active tab is the answer when no tab owns the session.
func (a *app) currentTab() *repoTab {
	for _, t := range a.tabs {
		if t.session == a.session {
			return t
		}
	}
	return a.tabs[a.activeTab]
}

// inTab runs fn with tab's session and interface state active, through
// runInTab, and reports true; a tab the user closed runs nothing and reports
// false, so work it started no longer publishes into it.
func (a *app) inTab(tab *repoTab, fn func()) bool {
	if !a.hasTab(tab) {
		return false
	}
	a.runInTab(tab, fn)
	return true
}

// forEachSession calls fn once with the session of every tab, the active
// one included, skipping tabs without one. It touches the sessions only and
// swaps no interface state, so window-level changes — settings that decide
// how git runs, global view preferences — reach every tab at once.
func (a *app) forEachSession(fn func(*session.Session)) {
	for _, t := range a.tabs {
		if t.session != nil {
			fn(t.session)
		}
	}
}

// postInTab returns the poster every repository-scoped background operation
// uses for its UI-thread completions: a func(func()) captured on the UI
// thread before spawning the worker. Use postInTab whenever the completion
// reads or writes a.session, per-tab featureState, or repoUIState fields;
// use a.post directly only for window-level completions (settings, update
// checks, repository-list management, global dialogs). Completions posted
// through postInTab run inside the tab they started in through inTab, so a
// completion finishing after the user switched away still mutates the tab
// it belongs to; once the tab is closed its completions are dropped.
//
// The capture binds currentTab rather than the active tab's index, because
// they differ inside a runInTab swap: a completion starting follow-up work
// of its own — inside the swap, where the active tab is not the tab it
// belongs to — must still bind the tab it runs in.
func (a *app) postInTab() func(func()) {
	tab := a.currentTab()
	return func(fn func()) {
		a.post(func() {
			a.inTab(tab, fn)
		})
	}
}

// openRepoFrom opens meta for a flow that started in origin — the tab
// current when the flow began, captured on the UI thread — from a
// window-level completion, never inside a tab swap. With the user still in
// origin it opens exactly as openRepo does, switching to a tab already
// holding the repository. Once the user went elsewhere it never takes the
// window away from the tab on screen: a repository already open in some tab
// stays there with a toast, otherwise it opens in origin, or in a new tab
// added behind the strip when origin was closed meanwhile, with a toast
// naming it. The tab on screen and its interface state stay untouched.
func (a *app) openRepoFrom(origin *repoTab, meta store.Repo) {
	if origin == a.tabs[a.activeTab] {
		a.requestOpenRepo(meta)
		return
	}
	if a.tabHolding(meta.ID) >= 0 {
		a.toast = meta.Name + " is already open in its tab"
		return
	}
	// A delayed add must not overwrite a draft in a background tab or
	// activate a new tab during the temporary state swap below.
	if !a.hasTab(origin) || hasCommitDraft(&origin.ui.changesView) {
		if len(a.tabs) >= maxTabs {
			a.toast = meta.Name + " is in the repository list: close a tab to open it."
			return
		}
		a.addTab()
		origin = a.tabs[len(a.tabs)-1]
	}
	a.inTab(origin, func() { a.requestOpenRepo(meta) })
	if opened, ok := origin.repo(); ok && opened.ID == meta.ID {
		a.toast = "Opened " + meta.Name + " in its tab"
	}
}

// cycleTab activates the tab delta positions from the active one, wrapping
// around the strip's ends. With a single tab there is nowhere to go.
func (a *app) cycleTab(delta int) {
	n := len(a.tabs)
	if n < 2 {
		return
	}
	a.switchTab((a.activeTab + delta%n + n) % n)
}

// newTab opens a fresh empty tab — a session with no repository — and
// switches to it. A repository opened afterwards lands in this tab. A
// window already holding maxTabs tabs gets a toast instead.
func (a *app) newTab() {
	if a.tabsFull() {
		return
	}
	a.addTab()
	a.switchTab(len(a.tabs) - 1)
}

// openInNewTab opens meta in a tab of its own. A repository some tab
// already holds switches to that tab, as opening always does; an active tab
// holding no repository takes it in place; otherwise it opens in a new tab
// at the strip's end, unless the window holds maxTabs tabs already.
func (a *app) openInNewTab(meta store.Repo) {
	if i := a.tabHolding(meta.ID); i >= 0 {
		a.switchTab(i)
		return
	}
	if _, held := a.tabs[a.activeTab].repo(); held {
		if a.tabsFull() {
			return
		}
		a.newTab()
	}
	a.openRepo(meta)
}

// closeTabAt closes the tab at index i: its sync state shuts down, its
// file watch stops, its session closes and its interface state is released
// with it. The shared SSH connection of its repository stops when no other
// tab uses it. Closing the active tab activates
// its right-hand neighbor, or the left one when there is none on the
// right. The last remaining tab is never closed here; closing it means
// closing the window, which only the window-level path does.
func (a *app) closeTabAt(i int) {
	if a.inTabSwap() {
		panic("app: closeTabAt called inside runInTab")
	}
	if i < 0 || i >= len(a.tabs) || len(a.tabs) < 2 {
		return
	}
	tab := a.tabs[i]
	// The tab's background machinery ends with it: credential questions
	// still waiting are canceled, so workers parked on them wake and end,
	// the askpass script directory goes once no worker uses it, and the
	// file watch of its working tree stops.
	a.inTab(tab, func() {
		closeTabSyncUI(a)
		stopAutoRefreshWatch(autoRefresh(a))
	})
	leaving := a.lastOnConnection(tab)
	closingActive := i == a.activeTab
	// Closing a tab drops its interface state rather than storing it back:
	// the state dies with the tab. When the active tab closes, the
	// neighbor's own stored state moves in through activateTab.
	if closingActive {
		a.repoUIState = repoUIState{}
	} else {
		tab.ui = repoUIState{}
	}
	a.tabs = slices.Delete(a.tabs, i, i+1)
	tab.session.Close()
	if leaving != nil {
		a.spawn(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = leaving.StopShared(ctx)
		})
	}
	if closingActive {
		// The index shift moves the right-hand neighbor onto i, so no
		// adjustment is the right neighbor; only closing the last tab
		// leaves nothing on the right and takes the left one instead.
		nextIdx := i
		if nextIdx >= len(a.tabs) {
			nextIdx = len(a.tabs) - 1
		}
		a.activateTab(nextIdx)
	} else if i < a.activeTab {
		a.activeTab--
	}
	a.saveTabs()
	a.redraw()
}

// sshExecutorOf returns the executor of s's repository when it runs over
// SSH, nil for a local repository or a session with none open.
func sshExecutorOf(s *session.Session) *git.SSHExecutor {
	if !s.HasRepo() || s.Repo() == nil {
		return nil
	}
	ex, _ := s.Repo().Exec.(*git.SSHExecutor)
	return ex
}

// lastOnConnection returns the SSH executor of tab's repository when no
// other tab's repository shares its connection, nil otherwise. Closing the
// last tab on a connection stops it rather than leaving it open for
// ControlPersist's ten minutes; the stop lets a terminal login riding it
// run on, and failing it changes nothing the user could act on.
func (a *app) lastOnConnection(tab *repoTab) *git.SSHExecutor {
	ex := sshExecutorOf(tab.session)
	if ex == nil {
		return nil
	}
	for _, t := range a.tabs {
		if other := sshExecutorOf(t.session); t != tab && other != nil && other.ControlPath() == ex.ControlPath() {
			return nil
		}
	}
	return ex
}

// saveTabs persists the tab session: the repositories open in tabs or
// waiting to open in a restored one, in tab order with the empty ones skipped, and the active tab's repository — the
// empty string while an empty tab is active. The write failing surfaces as
// a toast, exactly as the other settings writes do.
func (a *app) saveTabs() {
	if a.store == nil {
		return
	}
	var ids []string
	for _, tab := range a.tabs {
		if meta, ok := tab.repo(); ok && meta.ID != "" {
			ids = append(ids, meta.ID)
		}
	}
	active := ""
	if meta, ok := a.tabs[a.activeTab].repo(); ok {
		active = meta.ID
	}
	if err := a.store.SetTabSession(ids, active, true); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// runInTab runs fn with tab's session and interface state active: directly
// when the tab is the active one, otherwise by moving its state into the
// app for the duration and restoring the active tab's afterwards — through
// defer, so a panic inside fn unwinds the swap too. Completions of the
// tab's session always arrive here, so a write finishing after the user
// switched away clears the draft of the tab it started in, not the one on
// screen.
//
// The swap exists for the length of one callback: the session invariant
// a.session == a.tabs[a.activeTab].session is broken while it runs, so a
// nested runInTab — which no correct flow can produce, since callbacks are
// posted one per task — panics instead of swapping twice, even when the
// inner call names the tab that is active outside the swap. runInTab does
// not move activeTab: the interface keeps showing the active tab, only the
// state the callback mutates is the owning tab's.
func (a *app) runInTab(tab *repoTab, fn func()) {
	if a.inTabSwap() {
		panic("app: runInTab nested inside another tab swap")
	}
	if tab == a.tabs[a.activeTab] {
		fn()
		return
	}
	prevUI := a.repoUIState
	prevSession := a.session
	a.repoUIState = tab.ui
	tab.ui = repoUIState{}
	a.session = tab.session
	defer func() {
		tab.ui = a.repoUIState
		a.repoUIState = prevUI
		a.session = prevSession
	}()
	fn()
}
