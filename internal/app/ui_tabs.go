package app

import (
	"strconv"

	"github.com/egoist/mygo/ui"
)

// tabStripHeight is the height of the repository tab strip, the row the
// page top inset grows by while it shows.
const tabStripHeight = 28

// tabWidthMin and tabWidthMax bound one tab's width: the strip's width is
// shared equally between the tabs, but a tab never grows past 220 points
// nor shrinks below 80 — names that do not fit truncate in the middle.
const (
	tabWidthMin = 80
	tabWidthMax = 220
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
	if name := tab.session.Meta().Name; name != "" {
		return name
	}
	return "New Tab"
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
	strip.Children(func() {
		for i, tab := range a.tabs {
			a.tabStripTab(c, i, tab)
		}
	})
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
// of the active or hovered tab. Clicking the tab switches to it; clicking
// its close button closes that tab, active or not.
func (a *app) tabStripTab(c *ui.Context, i int, tab *repoTab) {
	p := a.pal
	name := tabName(tab)
	active := i == a.activeTab
	// The key is the position, not the name: a repository forced into two
	// tabs — which only a bug can do — must never panic the strip, and the
	// position is exactly what a click acts on.
	b := ui.ButtonBase(c.Key("tab-"+strconv.Itoa(i))).
		Grow(1).
		MinWidth(tabWidthMin).
		MaxWidth(tabWidthMax).
		Height(tabStripHeight - 6).
		Radius(6).
		PaddingX(8).
		Gap(6).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Role(ui.RoleTab).
		Label("Tab '" + name + "'").
		AccessSelected(active).
		FocusRing(false)
	if loc := tab.session.Meta().Location(); loc != "" {
		b.Tooltip(loc)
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
		ui.Text(c, name).
			FontSize(12.5).
			TextColor(textColor).
			SingleLine().
			TruncateMiddle()
		ui.Spacer(c)
		if active || b.Hovered() {
			closeBtn := iconBtn(c.Key("close-"+name), "xmark", fallbackXmark, 9, p.muted, "Close Tab '"+name+"'", p)
			if closeBtn.Clicked() {
				a.closeTabAt(i)
			}
		}
	})
	if b.Clicked() {
		a.switchTab(i)
	}
}
