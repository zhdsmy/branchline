package app

import (
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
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

	// cache holds the completed read of each scope, keyed by the scope's
	// segmented index, for exactly this opening: switching back to a read
	// scope never runs git again, and closing discards everything.
	cache map[int]git.StatsData
	// summaries memoizes the folded view of one scope and period, since a
	// quiet frame recomputing it would allocate every frame.
	summaries map[statsSummaryKey]git.StatsSummary
	// cachedNow is the moment the first read of this opening finished:
	// the periods measure against it, so a dialog left open does not slide
	// its boundaries under the user's eyes — reopening reads fresh,
	// exactly as the repository's own commits do not update either.
	cachedNow time.Time

	reading   bool
	readScope int
	readSoFar int
	readErr   string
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

// statsReadScope is the session.Read scope of the dialog's streaming read.
const statsReadScope = "statistics"

// openStatisticsDialog opens the Statistics dialog of the active
// repository and starts the background read of the current branch.
// Without a repository there is nothing to count, so the call does
// nothing, exactly as the menu item's disabled state says. Everything of
// an earlier opening — the cache, the summaries, a read in flight — is
// discarded: the generation advancing drops its completions.
func (a *app) openStatisticsDialog() {
	if !a.session.HasRepo() {
		return
	}
	st := statsUI(a)
	gen := st.gen + 1
	*st = statsUIState{
		repoGen: a.session.Generation(),
		open:    true,
		gen:     gen,
	}
	a.startStatsRead(st, st.scope)
}

// closeStatisticsDialog closes the dialog: the generation advancing drops
// the completion of a read still in flight, and canceling the read stops
// its git instead of letting it finish unseen.
func (a *app) closeStatisticsDialog() {
	st := statsUI(a)
	st.open = false
	st.gen++
	a.session.CancelRead(statsReadScope)
}

// startStatsRead reads one scope's commits through the session's read
// machinery: the repository switch or close drops the completion, a scope
// switch supersedes the read still in flight, and the progress arrives on
// the UI thread while the walk runs. Only a finished read enters the
// cache.
func (a *app) startStatsRead(st *statsUIState, scope int) {
	st.reading = true
	st.readScope = scope
	st.readSoFar = 0
	st.readErr = ""
	gen := st.gen
	gitScope := git.StatsScope(scope)
	started := session.ReadStream(a.session, statsReadScope,
		func(repo *git.Repo, emit func(int)) (git.StatsData, error) {
			return repo.StatsCommits(gitScope, emit)
		},
		func(n int) {
			cur := statsUI(a)
			if cur.gen != gen || !cur.open || cur.readScope != scope || !cur.reading {
				return
			}
			cur.readSoFar = n
		},
		func(data git.StatsData, err error) {
			cur := statsUI(a)
			if cur.gen != gen || !cur.open || cur.scope != scope {
				return
			}
			cur.reading = false
			if err != nil {
				cur.readErr = session.RedactError(err).Error()
				return
			}
			if cur.cache == nil {
				cur.cache = map[int]git.StatsData{}
			}
			cur.cache[scope] = data
			if cur.cachedNow.IsZero() {
				cur.cachedNow = statsNow()
			}
		})
	if !started {
		st.reading = false
	}
}

// statsScopeSwitched reacts to the scope segment moving: a scope already
// read this opening shows from the cache without touching git, canceling
// any in-flight read of the previous scope so its late completion or error
// never bleeds into the one now showing; anything else starts its read.
func (a *app) statsScopeSwitched(st *statsUIState) {
	st.gen++
	st.readErr = ""
	st.reading = false
	st.readSoFar = 0
	if _, ok := st.cache[st.scope]; ok {
		a.session.CancelRead(statsReadScope)
		return
	}
	a.startStatsRead(st, st.scope)
}

// statsSummaryFor answers the folded view of one scope and period,
// computing it once per opening and memoizing it: the data never changes
// underneath, so only the user's period switch produces a new summary.
func statsSummaryFor(st *statsUIState, scope, period int) (git.StatsSummary, bool) {
	data, ok := st.cache[scope]
	if !ok {
		return git.StatsSummary{}, false
	}
	key := statsSummaryKey{scope: scope, period: period}
	if sum, ok := st.summaries[key]; ok {
		return sum, true
	}
	now := st.cachedNow
	if now.IsZero() {
		now = statsNow()
	}
	sum := git.SummarizeStats(data, git.StatsPeriod(period), now, time.Local)
	if st.summaries == nil {
		st.summaries = map[statsSummaryKey]git.StatsSummary{}
	}
	st.summaries[key] = sum
	return sum, true
}

// statsCommitCount spells the count the way the dialog does everywhere:
// singular for exactly one.
func statsCommitCount(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return strconv.Itoa(n) + " commits"
}

// statsSummaryLine composes the summary line: totals, authors and the
// earliest and latest dates, one date only when both are the same day.
func statsSummaryLine(sum git.StatsSummary) string {
	commitWord := "commits"
	if sum.TotalCommits == 1 {
		commitWord = "commit"
	}
	authorWord := "authors"
	if sum.TotalAuthors == 1 {
		authorWord = "author"
	}
	dates := sum.Earliest
	if sum.Latest != sum.Earliest {
		dates = sum.Earliest + " – " + sum.Latest
	}
	return fmt.Sprintf("%d %s by %d %s, %s", sum.TotalCommits, commitWord, sum.TotalAuthors, authorWord, dates)
}

// statsDialog is the Statistics dialog: the scope and period segments over
// the summary, the author table and the activity cells of exactly the open
// repository, read once per scope per opening. The read streams in the
// background — its progress counts on screen while it runs — a scope
// already read never runs git again this opening, and closing or switching
// the repository cancels whatever is still counting. It mounts at the
// frame root, so it shows on either page and counts into the menu gate
// with every other dialog.
func (a *app) statsDialog(c *ui.Context) {
	p := a.pal
	st := statsUI(a)
	if !st.open {
		return
	}

	enterClose := false
	_, cancelled, _ := dialogFrame(c, p, "stats-modal", &st.open, "Statistics", 460, func() {
		// Enter closes: the dialog has one button, so the frame registers
		// no shortcut of its own, and the segments never take Enter — a
		// radio answers Space alone, leaving the key free anywhere in the
		// dialog.
		if c.Shortcut(0, ui.KeyEnter) {
			enterClose = true
		}

		ui.Row(c.Key("stats-scope-row")).FillWidth().Justify(ui.Start).Children(func() {
			prev := st.scope
			seg := ui.Segmented(c.Key("stats-scope"), &st.scope, "Current Branch", "All Branches").Label("Statistics Range")
			if seg.Changed() && st.scope != prev {
				a.statsScopeSwitched(st)
			}
		})
		ui.Row(c.Key("stats-period-row")).FillWidth().Justify(ui.Start).Children(func() {
			ui.Segmented(c.Key("stats-period"), &st.period, "All Time", "Last 12 Months", "Last 30 Days").Label("Statistics Period")
		})

		_, haveData := st.cache[st.scope]
		switch {
		case st.reading && st.readScope == st.scope && !haveData:
			text := "Counting commits…"
			if st.readSoFar > 0 {
				text = fmt.Sprintf("Counting commits… %d so far", st.readSoFar)
			}
			ui.Row(c.Key("stats-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Statistics Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).AccessHidden(true)
				ui.Text(c, text).FontSize(12).TextColor(p.muted).SingleLine()
			})
		case !haveData && st.readErr != "":
			ui.Text(c, st.readErr).FontSize(11.5).TextColor(p.danger).MaxWidth(424)
		case !haveData:
			// The first frame of the opening, before the read's state
			// landed, or a superseded read the scope switch dropped.
			ui.Text(c, "Counting commits…").FontSize(12).TextColor(p.muted).SingleLine()
		default:
			a.statsResults(c, p, st)
		}
	},
		dialogAction{key: "stats-close", text: "Close", label: "Close"},
		dialogAction{})
	if cancelled || enterClose || !st.open {
		a.closeStatisticsDialog()
	}
}

// statsResults renders the summary, the author table and the activity
// cells of the cached scope in the period the segment holds: the summary
// line with its merge note, or the empty readings when the repository or
// the period holds no commits.
func (a *app) statsResults(c *ui.Context, p palette, st *statsUIState) {
	data := st.cache[st.scope]
	sum, ok := statsSummaryFor(st, st.scope, st.period)
	if !ok {
		return
	}
	if len(data.Commits) == 0 {
		ui.Text(c, "No commits yet.").FontSize(12.5).TextColor(p.text)
		return
	}
	if sum.TotalCommits == 0 {
		ui.Text(c, "No commits in this period.").FontSize(12.5).TextColor(p.text)
		return
	}

	ui.Text(c, statsSummaryLine(sum)).FontSize(12.5).FontWeight(600).TextColor(p.text).MaxWidth(424)
	ui.Text(c, "Merge commits are not counted.").FontSize(11).TextColor(p.faint)

	ui.Scroll(c.Key("stats-results-scroll")).FillWidth().MaxHeight(216).Shrink(0).Children(func() {
		ui.Column(c).Gap(4).FillWidth().Padding(2, 0, 2, 0).Children(func() {
			for i, row := range sum.Rows {
				key := fmt.Sprintf("stats-author-%d", i)
				ui.Row(c.Key(key)).Gap(8).AlignItems(ui.Center).FillWidth().Children(func() {
					ui.Text(c, fmt.Sprintf("%s <%s>", row.Name, row.Email)).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					ui.Spacer(c)
					ui.Text(c, fmt.Sprintf("%s · %s", statsCommitCount(row.Commits), row.Share)).FontSize(11.5).TextColor(p.muted).SingleLine().Shrink(0)
				})
			}
			if sum.MoreLine != "" {
				ui.Text(c, sum.MoreLine).FontSize(11).TextColor(p.muted)
			}

			maxCount := 0
			for _, b := range sum.Buckets {
				if b.Commits > maxCount {
					maxCount = b.Commits
				}
			}
			for i, b := range sum.Buckets {
				key := fmt.Sprintf("stats-bucket-%d", i)
				access := fmt.Sprintf("%s: %s", b.Label, statsCommitCount(b.Commits))
				ui.Row(c.Key(key)).Gap(8).AlignItems(ui.Center).FillWidth().Label(access).Children(func() {
					ui.Text(c, b.Label).FontSize(11).TextColor(p.muted).SingleLine().Width(76).Shrink(0)
					ui.Row(c).Grow(1).AlignItems(ui.Center).Children(func() {
						if b.Commits > 0 && maxCount > 0 {
							ui.Box(c).Height(8).Radius(2).Grow(float32(b.Commits)).Background(p.accentFill)
						}
						ui.Box(c).Height(1).Grow(float32(maxCount - b.Commits))
					})
					ui.Text(c, strconv.Itoa(b.Commits)).FontSize(11).TextColor(p.muted).SingleLine().Shrink(0)
				})
			}
		})
	})
}
