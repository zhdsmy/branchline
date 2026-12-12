package app

import (
	"path"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/zhdsmy/branchline/internal/store"
)

// tabStripHeight is the height of the repository tab strip, the row the
// page top inset grows by while it shows.
const tabStripHeight = 28

// Below the normal minimum, reserve extra room for the active tab and
// offer the full list of names in a menu.
const (
	tabWidthMin        = 80
	tabWidthMax        = 220
	tabMenuWidth       = 26
	activeCompactWidth = 112
)

// tabStripVisible reports whether the strip shows: with a single tab the
// window looks exactly as it always has, so the strip and its inset exist
// only from the second tab on.
func (a *app) tabStripVisible() bool {
	return len(a.tabs) >= 2
}

// tabName is the title one tab carries in the strip: its repository's
// display name, or the empty tab's placeholder.
func tabName(tab *repoTab) string {
	if meta, _ := tab.repo(); meta.Name != "" {
		return meta.Name
	}
	return "New Tab"
}

// Disambiguate only collisions, keeping the usual one-name tabs short.
func (a *app) tabTitle(tab *repoTab) string {
	name := tabName(tab)
	meta, ok := tab.repo()
	if !ok {
		return name
	}
	place := func(r store.Repo) string {
		if r.Kind == store.SSH {
			return r.Host
		}
		return path.Base(path.Dir(r.Path))
	}
	suffix := ""
	for _, other := range a.tabs {
		if other == tab {
			continue
		}
		if r, ok := other.repo(); ok && r.Name == name {
			suffix = place(meta)
			if suffix == place(r) {
				suffix = meta.Location()
				break
			}
		}
	}
	if suffix == "" {
		return name
	}
	return name + " · " + suffix
}

// tabStrip renders the repository tab strip inside the main box, between
// the floating top bar and the page content. It draws nothing while only
// one tab is open: the single-tab window looks exactly as it always has.
// Empty space on the strip drags the window, as the rest of the window
// chrome does; the tabs themselves switch on click and never drag.
func (a *app) tabStrip(c *ui.Context) {
	if !a.tabStripVisible() {
		return
	}
	p := a.pal
	base := a.pageTopInset(c) - tabStripHeight
	strip := ui.Row(c.Key("repo-tab-strip")).
		Absolute().
		Top(base).
		Left(0).
		Right(0).
		Height(tabStripHeight).
		Background(p.bg).
		Padding(0, 6).
		Gap(2).
		AlignItems(ui.Center).
		DragWindow()
	closeIdx, switchIdx := -1, -1
	markDirty := a.markDirtyTabs()
	width, _ := c.Size()
	count := len(a.tabs)
	available := width - sidebarWidth - 12 - float32(count-1)*2
	var compactWidth float32
	if available < float32(count*tabWidthMin) {
		compactWidth = (available - activeCompactWidth - tabMenuWidth - 2) / float32(count-1)
	}
	strip.Children(func() {
		for i, tab := range a.tabs {
			if clickedClose, clickedTab := a.tabStripTab(c, i, tab, markDirty, compactWidth); clickedClose {
				closeIdx = i
			} else if clickedTab {
				switchIdx = i
			}
		}
		if compactWidth > 0 {
			menu := ui.ButtonBase(c.Key("all-tabs")).Size(tabMenuWidth, 22).Center().Label("All Tabs").Tooltip("All Tabs")
			menu.Children(func() { symbolIcon(c, "chevron.down", fallbackDown, 12, p.text) })
			menu.PopoverMenuButton(func(m *ui.Menu) {
				for i, tab := range a.tabs {
					if m.Item(a.tabTitle(tab)).ID(strconv.Itoa(i)).Checked(i == a.activeTab).Chosen() {
						switchIdx = i
					}
				}
			})
		}
	})
	// Apply clicks only after the loop finishes: closing a tab deletes from
	// a.tabs (and slices.Delete zeroes the trailing slot), so mutating a.tabs
	// mid-iteration would skip or nil-dereference subsequent tabs in the same
	// frame.
	if closeIdx >= 0 {
		a.requestCloseTab(closeIdx)
	} else if switchIdx >= 0 {
		a.switchTab(switchIdx)
	}
	// The hairline closes the strip against the page beneath it: scrolling
	// content slides under the floating top bar, and without the line the
	// strip's bottom edge would read as part of the page.
	ui.Box(c.Key("repo-tab-strip-line")).
		Absolute().
		Top(base + tabStripHeight - 1).
		Left(0).
		Right(0).
		Height(1).
		Background(p.hairline)
}

// tabStripTab renders one tab of the strip: the repository name truncating
// in the middle, the active tab on the selected wash, and the close button
// of the active or hovered tab, with a dot before the name for uncommitted
// changes and one after it for a write that finished in the background. It
// reports whether the close button or the tab itself was clicked so tabStrip
// can mutate a.tabs after iterating.
func (a *app) tabStripTab(c *ui.Context, i int, tab *repoTab, markDirty bool, compactWidth float32) (clickedClose, clickedTab bool) {
	p := a.pal
	name := a.tabTitle(tab)
	active := i == a.activeTab
	// The key is the position, not the name: a repository forced into two
	// tabs — which only a bug can do — must never panic the strip, and the
	// position is exactly what a click acts on. Integer keys keep the strip
	// free of per-frame key strings: the whole strip must never cost more
	// than two allocations per tab and frame.
	if tab.stripName != name {
		tab.stripName = name
		tab.stripLabel = "Tab '" + name + "'"
		tab.stripCloseLabel = "Close Tab '" + name + "'"
	}
	b := ui.ButtonBase(c.Key(i)).
		Grow(1).
		MinWidth(tabWidthMin).
		MaxWidth(tabWidthMax).
		Height(tabStripHeight - 6).
		Radius(6).
		PaddingX(8).
		Gap(6).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Role(ui.RoleTab).
		Label(tab.stripLabel).
		AccessSelected(active).
		FocusRing(false)
	if compactWidth > 0 {
		if active {
			compactWidth = activeCompactWidth
		}
		b.MinWidth(compactWidth).MaxWidth(compactWidth).PaddingX(3).Gap(2).Clip()
	}
	meta, _ := tab.repo()
	dirty := markDirty && tab.session.HasChanges()
	if key := (tabTipKey{meta.Location(), dirty, tab.mark}); tab.stripTipFor != key {
		tab.stripTipFor = key
		tab.stripTip = key.tip()
	}
	if tab.stripTip != "" {
		b.Tooltip(tab.stripTip)
	}
	bg := ui.Transparent
	switch {
	case active:
		bg = p.selected
	case b.Hovered():
		bg = p.hover
	}
	b.Background(bg)
	b.Children(func() {
		textColor := p.muted
		if active {
			textColor = p.text
		}
		if dirty {
			tabStripDot(c, p.muted)
		}
		ui.Text(c, name).
			FontSize(12.5).
			TextColor(textColor).
			SingleLine().
			TruncateMiddle().
			Grow(1)
		// The background write's mark gives way to the close button. It sits
		// centered in the button's 19 points, so the name keeps its width.
		if tab.mark != tabMarkNone && !active && !b.Hovered() {
			color := p.accent
			if tab.mark == tabMarkFailed {
				color = p.danger
			}
			tabStripDot(c, color).MarginX((19 - 6) / 2)
		}
		if active || b.Hovered() {
			closeBtn := ui.ButtonBase(c.Key(-1)).
				Size(19, 19).
				Center().
				Radius(5).
				Label(tab.stripCloseLabel).
				FocusRing(false)
			closeBtn.Children(func() {
				symbolIcon(c, "xmark", fallbackXmark, 9, p.muted)
			})
			if closeBtn.Clicked() {
				clickedClose = true
			}
		}
	})
	if b.Clicked() {
		clickedTab = true
	}
	return clickedClose, clickedTab
}

// tabStripDot draws one of the strip's status dots. The tab's tooltip says
// what its dots mean, and assistive technology reads it as the tab's
// description: what is inside a tab is presentational. The dots go unkeyed,
// as keys would cost the strip an allocation each a frame, and they hold
// no state a shifted position could lose.
func tabStripDot(c *ui.Context, color ui.Color) ui.Element {
	return ui.Box(c).
		Size(6, 6).
		Shrink(0).
		Radius(3).
		Background(color)
}

// tabTipKey is what a tab's tooltip says: its repository's location and the
// dots it shows.
type tabTipKey struct {
	loc   string
	dirty bool
	mark  tabMark
}

// tip composes the tooltip: the location, then a line for each dot.
func (k tabTipKey) tip() string {
	lines := make([]string, 0, 3)
	if k.loc != "" {
		lines = append(lines, k.loc)
	}
	if k.dirty {
		lines = append(lines, "Uncommitted changes")
	}
	switch k.mark {
	case tabMarkFinished:
		lines = append(lines, "Finished in the background")
	case tabMarkFailed:
		lines = append(lines, "Failed in the background")
	}
	return strings.Join(lines, "\n")
}

// tabStripPrefs caches the Mark tabs with uncommitted changes setting for
// the strip, read again only when the settings revision moves.
type tabStripPrefs struct {
	rev       uint64
	markDirty bool
}

// markDirtyTabs reports whether the strip marks tabs with uncommitted
// changes, without cloning the settings on a frame they did not change.
func (a *app) markDirtyTabs() bool {
	st := appFeatureState(a, func() *tabStripPrefs { return &tabStripPrefs{} })
	// One past the revision, so the zero state reads the setting once.
	if rev := a.store.SettingsRev() + 1; st.rev != rev {
		st.rev = rev
		st.markDirty = a.store.Settings().MarkDirtyTabs
	}
	return st.markDirty
}

// keyWindow names the window of the application that holds the keyboard
// focus, for the Close Tab command's choice of what ⌘W closes.
type keyWindow int

const (
	keyWindowMain keyWindow = iota
	keyWindowSettings
	keyWindowActivity
)

// keyWindowOfFn resolves which window of the application is key: the
// Settings or Activity window when one of them holds the focus, the main
// window otherwise. It is a variable because IsFocused panics in headless
// tests: production reads the windows, tests substitute their own answer.
var keyWindowOfFn = func(a *app) keyWindow {
	if a.settingsWin != nil && a.settingsWin.IsFocused() {
		return keyWindowSettings
	}
	if a.activityWin != nil && a.activityWin.IsFocused() {
		return keyWindowActivity
	}
	return keyWindowMain
}

// closeAppWindowFn closes one window of the application, as the role item
// closes the topmost one. It is a variable so tests record the close
// instead of needing real windows.
var closeAppWindowFn = func(a *app, w keyWindow) {
	switch w {
	case keyWindowSettings:
		if a.settingsWin != nil {
			a.settingsWin.Close()
		}
	case keyWindowActivity:
		if a.activityWin != nil {
			a.activityWin.Close()
		}
	default:
		if a.win != nil {
			a.win.Close()
		}
	}
}

// closeTabCommand is the File menu's Close Tab: with the Settings or
// Activity window key it closes that window, exactly as ⌘W always did;
// in the main window it closes the current tab once several exist, and
// the window itself when the last tab is the only one.
func (a *app) closeTabCommand() {
	if key := keyWindowOfFn(a); key != keyWindowMain {
		closeAppWindowFn(a, key)
		return
	}
	if len(a.tabs) < 2 {
		closeAppWindowFn(a, keyWindowMain)
		return
	}
	a.requestCloseTab(a.activeTab)
}

// requestCloseTab asks to close the tab at index i: a write running in its
// session refuses the close outright with a toast — the session cannot end
// mid-write — and a commit message drafted in the tab asks once before the
// close discards it. Everything else closes at once.
func (a *app) requestCloseTab(i int) {
	if i < 0 || i >= len(a.tabs) || len(a.tabs) < 2 {
		return
	}
	tab := a.tabs[i]
	if tab.session.Busy() {
		a.toast = "Wait for the running operation in '" + tabName(tab) + "' to finish before closing its tab."
		a.redraw()
		return
	}
	if a.confirmDraftLoss(tab, false) {
		return
	}
	a.closeTabAt(i)
}

func hasCommitDraft(s *changesState) bool {
	return strings.TrimSpace(s.message) != "" && !commitTemplateUnedited(s)
}

func (a *app) confirmDraftLoss(tab *repoTab, remove bool) bool {
	if !hasCommitDraft(a.tabChangesState(tab)) {
		return false
	}
	*tabStripUI(a) = tabStripUIState{
		confirmTab: tab, confirmOrigin: a.tabs[a.activeTab],
		generation: tab.session.Generation(), remove: remove,
	}
	a.redraw()
	return true
}

// tabChangesState is the Changes state of tab, wherever the tab's interface
// state currently lives: inside the app while the tab is active, in the
// tab's own copy otherwise. Its message is the commit message drafted in the
// tab; the unedited commit template is no draft of the user's.
func (a *app) tabChangesState(tab *repoTab) *changesState {
	if tab == a.tabs[a.activeTab] {
		return &a.changesView
	}
	return &tab.ui.changesView
}

// tabStripUIState is the strip's application-wide dialog state: the tab a
// close confirmation is open for and the tab that was active when the
// confirmation opened. It lives in appFeatures because the dialog belongs
// to the window, not to the tab it asks about — the question is whether
// confirmTab may close, even when it is a background tab.
type tabStripUIState struct {
	confirmTab    *repoTab
	confirmOrigin *repoTab
	generation    uint64
	remove        bool
}

func tabStripUI(a *app) *tabStripUIState {
	return appFeatureState(a, func() *tabStripUIState { return &tabStripUIState{} })
}

// tabCloseConfirmDialog mounts the close confirmation of a drafted commit
// message: it stays open while confirmTab still exists and the active tab
// has not changed from confirmOrigin — switching away answers no — and
// confirming closes confirmTab without switching away from an untouched
// origin tab when confirmTab was in the background.
func (a *app) tabCloseConfirmDialog(c *ui.Context) {
	st := tabStripUI(a)
	tab := st.confirmTab
	if tab == nil {
		return
	}
	if !a.hasTab(tab) || a.tabs[a.activeTab] != st.confirmOrigin || tab.session.Generation() != st.generation {
		*st = tabStripUIState{}
		return
	}
	open := true
	name := a.tabTitle(tab)
	title, action := "Close Tab?", "Close Tab"
	if st.remove {
		title, action = "Remove Repository from List?", "Remove from List"
	}
	dismissed, cancelled, confirmed := dialogFrame(c, a.pal, "tab-close-confirm", &open, title, 430, func() {
		ui.Text(c, "The commit message you typed in '"+name+"' will be lost.").FontSize(13).TextColor(a.pal.muted).MaxWidth(390)
		if st.remove {
			ui.Text(c, "Your files will stay on disk.").FontSize(13).TextColor(a.pal.muted)
		}
	},
		dialogAction{key: "tab-close-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "tab-close-confirm", text: action, label: action, destructive: true})
	if confirmed {
		remove := st.remove
		*st = tabStripUIState{}
		if remove {
			a.removeConfirmedRepo(a.reposUI(), tab.session.Meta())
			return
		}
		for i, t := range a.tabs {
			if t == tab {
				if t.session.Busy() {
					a.toast = "Wait for the running operation in '" + tabName(t) + "' to finish before closing its tab."
					a.redraw()
					return
				}
				a.closeTabAt(i)
				return
			}
		}
		return
	}
	if cancelled || dismissed || !open {
		*st = tabStripUIState{}
	}
}
