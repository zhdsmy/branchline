package app

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
)

// activityViewState is the Activity window's own state: the entry the list
// selected. The records themselves live on the app, so closing and
// reopening the window loses nothing but this selection.
type activityViewState struct {
	pick *activity.Entry
}

func activityUI(a *app) *activityViewState {
	return appFeatureState(a, func() *activityViewState { return &activityViewState{} })
}

// openActivity opens the Activity window, or focuses the one already open:
// the menu item and the shortcut never create a second window.
func (a *app) openActivity() {
	if a.activityOpen {
		if w := a.activityWin; w != nil {
			if w.IsMinimized() {
				w.Restore()
			}
			w.Show()
			w.Focus()
			mygo.App.Focus()
		}
		return
	}
	a.activityOpen = true
	a.openActivityWindowFn()
}

// createActivityWindow is the production window hook: it opens the Activity
// window and wires its close to clear the tracked reference, so the next
// ⌥⌘A opens a fresh window.
func (a *app) createActivityWindow() {
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:           "Activity",
		Width:           720,
		Height:          440,
		MinWidth:        560,
		MinHeight:       320,
		BackgroundColor: "light-dark(#fbfbfc, #151619)",
		Content:         ui.View(a.activityView),
	})
	a.activityWin = w
	w.OnClosed(a.closeActivityWindow)
}

// closeActivityWindow records the Activity window closing. The production
// window's OnClosed callback runs it; tests call it to exercise the reopen
// path without a real window.
func (a *app) closeActivityWindow() {
	a.activityWin = nil
	a.activityOpen = false
}

// activityView renders the Activity window: a header row with Clear Finished,
// the list of records newest first on the left, and the selected record's
// commands on the right.
func (a *app) activityView(c *ui.Context) {
	p := applyPalette(c, a.themeGen)
	l := a.activity
	st := activityUI(a)

	ui.Column(c).Fill().Children(func() {
		ui.Row(c.Key("activity-header")).FillWidth().Padding(10, 14).AlignItems(ui.Center).Children(func() {
			ui.Spacer(c)
			clear := ui.Button(c.Key("activity-clear"), "Clear Finished").Disabled(!l.HasFinished())
			if clear.Clicked() {
				l.ClearFinished()
			}
		})
		ui.Box(c).Height(1).FillWidth().Background(p.hairline)
		if len(l.Entries) == 0 {
			ui.Column(c).Grow(1).FillWidth().Center().Children(func() {
				ui.Text(c, "No Activity").FontSize(13).TextColor(p.muted)
			})
			return
		}
		ui.Row(c).Grow(1).FillWidth().MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.activityList(c, p, l, st)
			ui.Box(c).Width(1).FillHeight().Background(p.hairline)
			a.activityDetails(c, p, l, st)
		})
	})
}

// selectedActivityEntry resolves what the details pane shows: the row the
// user picked while it still exists, or the newest record. The newest is the
// fallback rather than a blank pane because a record the list shows is the
// one the user most likely wants to watch finish.
func selectedActivityEntry(l *activity.Log, st *activityViewState) *activity.Entry {
	for _, e := range l.Entries {
		if e == st.pick {
			return e
		}
	}
	if len(l.Entries) > 0 {
		return l.Entries[len(l.Entries)-1]
	}
	return nil
}

// activityList builds the record rows, newest first. A row's accessible name
// carries the operation, the repository and the state, so assistive
// technology reads one record in full without the detail pane.
func (a *app) activityList(c *ui.Context, p palette, l *activity.Log, st *activityViewState) {
	ui.Column(c).Width(280).FillHeight().Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(6).Gap(2).Children(func() {
				selected := selectedActivityEntry(l, st)
				for i := len(l.Entries) - 1; i >= 0; i-- {
					e := l.Entries[i]
					row := ui.Row(c.Key("activity-row-"+strconv.Itoa(e.Seq))).
						FillWidth().
						Padding(6, 8).
						Radius(5).
						Focusable().
						Role(ui.RoleListItem).
						Label("Activity " + e.Label + ", " + e.Repo + ", " + e.Status()).
						AccessSelected(e == selected)
					switch {
					case e == selected:
						row.Background(p.selected)
					case row.Hovered():
						row.Background(p.hover)
					}
					row.Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, e.Label).FontSize(12.5).TextColor(p.text).SingleLine().Ellipsis("…")
							ui.Text(c, e.Repo+"  ·  "+e.Status()+"  ·  "+activity.FormatDuration(e.Duration(l.Clock()))).
								FontSize(11).TextColor(p.muted).SingleLine().Ellipsis("…")
						})
					})
					if row.Clicked() {
						st.pick = e
					}
				}
			})
		})
	})
}

// activityDetails builds the selected record's pane: the operation, the
// repository and the timing, the failure text when it failed, and the Git
// commands in the order they ran with their output.
func (a *app) activityDetails(c *ui.Context, p palette, l *activity.Log, st *activityViewState) {
	e := selectedActivityEntry(l, st)
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Padding(12, 16).Gap(6).Children(func() {
		if e == nil {
			ui.Column(c).Fill().Center().Children(func() {
				ui.Text(c, "No Activity").FontSize(13).TextColor(p.muted)
			})
			return
		}
		ui.Text(c, e.Label).FontSize(14).FontWeight(600).TextColor(p.text)
		ui.Text(c, "Repository: "+e.Repo).FontSize(12).TextColor(p.muted).Selectable()
		ui.Text(c, "Started: "+e.Start.Format("2006-01-02 15:04:05")).FontSize(12).TextColor(p.muted).Selectable()
		statusLine := "Status: " + e.Status() + "  ·  Duration: " + activity.FormatDuration(e.Duration(l.Clock()))
		ui.Text(c, statusLine).FontSize(12).TextColor(p.muted).Selectable()
		ui.Box(c).Height(1).FillWidth().Background(p.hairline)
		cmds, dropped := e.Commands()
		ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for i, cmd := range cmds {
					key := c.Key("activity-cmd-" + strconv.Itoa(i))
					ui.Text(key, cmd.Command).FontSize(12).Font("monospace").FontWeight(600).TextColor(p.text).Selectable()
					if cmd.ExitCode != 0 {
						ui.Text(c, "Exit code "+strconv.Itoa(cmd.ExitCode)).FontSize(12).Font("monospace").TextColor(p.danger).Selectable()
					}
					if cmd.Stdout != "" {
						ui.Text(c, cmd.Stdout).FontSize(12).Font("monospace").TextColor(p.text).Selectable()
					}
					if cmd.Stderr != "" {
						stderrColor := p.text
						if cmd.ExitCode != 0 {
							stderrColor = p.danger
						}
						ui.Text(c, cmd.Stderr).FontSize(12).Font("monospace").TextColor(stderrColor).Selectable()
					}
				}
				if dropped > 0 {
					ui.Text(c, fmt.Sprintf("… %s not recorded", pluralCommands(dropped))).FontSize(12).Font("monospace").TextColor(p.muted).Selectable()
				}
				if e.Err != "" {
					ui.Text(c, e.Err).FontSize(12).Font("monospace").TextColor(p.danger).Selectable()
				}
			})
		})
	})
}

// pluralCommands writes the count of dropped commands with its noun.
func pluralCommands(n int) string {
	if n == 1 {
		return "1 more command"
	}
	return strconv.Itoa(n) + " more commands"
}
