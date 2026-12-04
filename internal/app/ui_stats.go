package app

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// statsNow is the clock the statistics dialog reads, a test seam as the
// package's other package-level hooks are: the screenshot scene pins it to
// the fixture's present so the period and its buckets never move with the
// day the test runs. Tests replace it and restore the original with their
// cleanup.
var statsNow = time.Now

// statsUIState is the per-app state of the Statistics dialog: the scope
// and period choices, the reads cached per scope for this opening, the
// bookkeeping of the background read and the summaries computed per
// period. Every field is owned by the UI thread; background workers
// receive captured values only and publish through post.
type statsUIState struct {
	repoGen uint64

	open   bool
	gen    int
	scope  int
	period int

	cache      map[int]git.StatsData
	summaries  map[statsSummaryKey]git.StatsSummary
	reading    bool
	readScope  int
	readSoFar  int
	readErr    string
	cachedNow  time.Time
}

// statsSummaryKey keys the computed summaries of one opening: the scope
// the data was read for and the period it counts.
type statsSummaryKey struct {
	scope  int
	period int
}

// statsUI returns the app's dialog state, discarding everything of a
// repository the session moved past: the reads and the cache belong to the
// repository the dialog was opened for, so a repository switch closes the
// dialog and a completion arriving afterwards is dropped by the generation
// that survived the reset.
func statsUI(a *app) *statsUIState {
	st := featureState(a, func() *statsUIState { return &statsUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		monotonic := st.gen + 1
		*st = statsUIState{repoGen: gen, gen: monotonic}
	}
	return st
}

// openStatisticsDialog opens the Statistics dialog of the active
// repository and starts the background read of the current branch.
// Without a repository there is nothing to count, so the call does
// nothing, exactly as the menu item's disabled state says.
func (a *app) openStatisticsDialog() {
	if !a.session.HasRepo() {
		return
	}
}

// closeStatisticsDialog closes the dialog: the generation advancing drops
// the completion of a read still in flight, and the read's git stops.
func (a *app) closeStatisticsDialog() {
	st := statsUI(a)
	st.open = false
	st.gen++
	a.session.cancelRead(statsReadScope)
}

// statsReadScope is the sessionRead scope of the dialog's streaming read.
const statsReadScope = "statistics"

// statsDialog is the Statistics dialog, mounted at the frame root so it
// shows on either page and counts into the menu gate with every other
// dialog.
func (a *app) statsDialog(c *ui.Context) {
	st := statsUI(a)
	if !st.open {
		return
	}
}
