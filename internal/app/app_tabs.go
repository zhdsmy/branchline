package app

// repoTab is one repository tab: its session, and its interface state while
// the tab is not active. The active tab's interface state lives in the
// app's embedded repoUIState instead, so ui here is empty exactly while its
// tab is active.
type repoTab struct {
	session *repoSession
	ui      repoUIState

	// stripName, stripLabel and stripCloseLabel cache the strip's composed
	// strings of the frame that built them: the steady frame allocates
	// nothing for them, and a rename or an opening recomposes exactly once.
	stripName       string
	stripLabel      string
	stripCloseLabel string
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
	tab.session = newRepoSession(post, a.spawn, a.buildGitRepo)
	return tab
}

// addTab appends an empty tab — a fresh session with no repository —
// without activating it. The interface offers no way to open a tab yet;
// only tests drive this and switchTab.
func (a *app) addTab() {
	tab := newRepoTab(a)
	a.wireSession(tab.session)
	a.tabs = append(a.tabs, tab)
}

// switchTab activates the tab at index i: the active tab's interface state
// is stored back into it, the new tab's state moves into the app, and the
// session follows. The state moves as one struct value rather than field
// by field, so a callback holding &a.historyView or a scroll the user left
// mid-glide survives the round trip untouched.
func (a *app) switchTab(i int) {
	if i < 0 || i >= len(a.tabs) || i == a.activeTab {
		return
	}
	a.tabs[a.activeTab].ui = a.repoUIState
	next := a.tabs[i]
	a.repoUIState = next.ui
	next.ui = repoUIState{}
	a.session = next.session
	a.activeTab = i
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

// postInTab returns the poster an interface operation starting in the
// current repository tab uses for its background completions: a func(func())
// captured on the UI thread, before the worker starts. Completions posted
// through it run inside runInTab with the tab they started in, so a
// completion finishing after the user switched away still mutates the tab
// it belongs to; once the tab is closed its completions are dropped.
//
// The capture binds the tab owning the current session rather than the
// active tab's index, because they differ inside a runInTab swap: a
// completion starting follow-up work of its own — inside the swap, where
// the active tab is not the tab it belongs to — must still bind the tab it
// runs in. Outside a swap the two are the same tab by the session
// invariant.
func (a *app) postInTab() func(func()) {
	tab := a.tabs[a.activeTab]
	for _, t := range a.tabs {
		if t.session == a.session {
			tab = t
			break
		}
	}
	return func(fn func()) {
		a.post(func() {
			if !a.hasTab(tab) {
				return
			}
			a.runInTab(tab, fn)
		})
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
// switches to it. A repository opened afterwards lands in this tab.
func (a *app) newTab() {
	a.addTab()
	a.switchTab(len(a.tabs) - 1)
}

// closeTabAt closes the tab at index i: its session closes and its
// interface state is released with it. Closing the active tab activates
// its right-hand neighbor, or the left one when there is none on the
// right. The last remaining tab is never closed here; closing it means
// closing the window, which only the window-level path does.
func (a *app) closeTabAt(i int) {
	if i < 0 || i >= len(a.tabs) || len(a.tabs) < 2 {
		return
	}
	tab := a.tabs[i]
	// Closing the active tab drops its interface state rather than storing
	// it back: the state dies with the tab. The neighbor's own stored
	// state moves in untouched, exactly as a switch to it would move it.
	if i == a.activeTab {
		a.repoUIState = repoUIState{}
	}
	a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
	tab.session.Close()
	if i == a.activeTab {
		// The index shift moves the right-hand neighbor onto i, so no
		// adjustment is the right neighbor; only closing the last tab
		// leaves nothing on the right and takes the left one instead.
		if a.activeTab >= len(a.tabs) {
			a.activeTab = len(a.tabs) - 1
		}
		next := a.tabs[a.activeTab]
		a.repoUIState = next.ui
		next.ui = repoUIState{}
		a.session = next.session
	} else if i < a.activeTab {
		a.activeTab--
	}
	a.redraw()
	a.saveTabs()
}

// saveTabs persists the tab session: the repositories open in tabs, in tab
// order with the empty ones skipped, and the active tab's repository — the
// empty string while an empty tab is active. The write failing surfaces as
// a toast, exactly as the other settings writes do.
func (a *app) saveTabs() {
	if a.store == nil {
		return
	}
	var ids []string
	for _, tab := range a.tabs {
		if tab.session.HasRepo() && tab.session.Meta().ID != "" {
			ids = append(ids, tab.session.Meta().ID)
		}
	}
	active := ""
	if cur := a.tabs[a.activeTab]; cur.session.HasRepo() {
		active = cur.session.Meta().ID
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
	if a.session != a.tabs[a.activeTab].session {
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
