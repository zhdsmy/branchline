package app

import (
	"fmt"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// bisectUIState is the per-app state of the bisect interface: the End Bisect
// confirmation's draft with the branch or commit it says the reset returns
// to and the identity it captured when it opened, and the repository
// generation they belong to.
type bisectUIState struct {
	repoGen uint64

	endOpen    bool
	endStarted string
	endTarget  ops.BisectIdentity
}

// bisectUI returns the app's bisect state, creating it on first use and
// discarding an open confirmation when the repository generation moved past
// it: a switch or close makes the captured identity meaningless, so nothing
// of the previous repository carries over.
func bisectUI(a *app) *bisectUIState {
	st := featureState(a, func() *bisectUIState { return &bisectUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		st.clearEnd()
	}
	return st
}

// clearEnd closes the End Bisect confirmation and drops the captured
// identity, so a reopened confirmation captures the bisect fresh.
func (st *bisectUIState) clearEnd() {
	st.endOpen = false
	st.endStarted = ""
	st.endTarget = ops.BisectIdentity{}
}

// captureBisectIdentity snapshots the bisect the snapshot is showing.
func captureBisectIdentity(p git.BisectProgress) ops.BisectIdentity {
	goodTerm, badTerm := bisectTermsOf(p)
	return ops.BisectIdentity{
		Phase:    p.Phase,
		Head:     p.FullHead,
		Started:  p.Started,
		GoodTerm: goodTerm,
		BadTerm:  badTerm,
	}
}

// bisectTermTitle capitalizes a bisect term for a button or menu item: the
// command line wants the word verbatim, the interface titles it.
func bisectTermTitle(term string) string {
	if term == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(term)
	return string(unicode.ToUpper(r)) + term[size:]
}

// bisectTermsOf reads the terms of the snapshot's bisect with the defaults
// filled in, so a snapshot predating the terms fields still spells good and
// bad.
func bisectTermsOf(p git.BisectProgress) (goodTerm, badTerm string) {
	goodTerm, badTerm = p.GoodTerm, p.BadTerm
	if goodTerm == "" {
		goodTerm = "good"
	}
	if badTerm == "" {
		badTerm = "bad"
	}
	return goodTerm, badTerm
}

// bisectCountCopy composes the banner's left-to-test count: singular at one
// commit or step, plural otherwise.
func bisectCountCopy(left, steps int) string {
	commits := "commits"
	if left == 1 {
		commits = "commit"
	}
	stepWord := "steps"
	if steps == 1 {
		stepWord = "step"
	}
	return fmt.Sprintf("about %d %s left (%d %s)", left, commits, steps, stepWord)
}

// bisectShortHash shortens a full hash for the banner's copy.
func bisectShortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// commitBisectMenuItems adds the Bisect submenu to the context menu of one
// commit of the History list. Without a bisect it offers the two starts —
// this commit as the bad or the good boundary — disabled while a write runs,
// the repository has no commits, or another operation is in progress, because
// a bisect on top of one would corrupt it. During a bisect the same submenu
// marks this commit in the bisect's own words or skips it, and those disable
// once the search has its answer: git would refuse the marks of a finished
// bisect the same way.
func (a *app) commitBisectMenuItems(m *ui.Menu, cm git.Commit) {
	snap := a.session.Snapshot()
	m.Submenu("Bisect", func(m *ui.Menu) {
		if !snap.Bisecting {
			disabled := a.session.Busy() || !a.session.Loaded() || snap.Status.Head == "" || snap.Status.State != ""
			if m.Item("Start Bisect: This Commit Is Bad").Disabled(disabled).Chosen() {
				a.startBisect(cm, false)
			}
			if m.Item("Start Bisect: This Commit Is Good").Disabled(disabled).Chosen() {
				a.startBisect(cm, true)
			}
			return
		}
		goodTerm, badTerm := bisectTermsOf(snap.Bisect)
		finished := snap.Bisect.Phase == git.BisectCompleted || snap.Bisect.Phase == git.BisectAmbiguous
		disabled := a.session.Busy() || finished
		if m.Item("Mark as " + bisectTermTitle(goodTerm)).Disabled(disabled).Chosen() {
			a.markBisectCommit(cm, goodTerm)
		}
		if m.Item("Mark as " + bisectTermTitle(badTerm)).Disabled(disabled).Chosen() {
			a.markBisectCommit(cm, badTerm)
		}
		if m.Item("Skip").Disabled(disabled).Chosen() {
			a.markBisectCommit(cm, "skip")
		}
	})
}

// startBisect starts a bisect marking the commit cm as the first boundary:
// the bad one by default, the good one when good is set. The HEAD and branch
// the start must still find when it runs are captured here, on the UI thread;
// the background guard refuses the write when either has moved since.
func (a *app) startBisect(cm git.Commit, good bool) {
	if a.session.Busy() {
		return
	}
	snap := a.session.Snapshot()
	expectedHead := snap.Status.Head
	expectedBranch := snap.Status.Branch
	target := cm.Hash
	a.session.Do("Starting bisect", func(repo *git.Repo) error {
		return ops.StartBisectWithGuard(repo, expectedHead, expectedBranch, target, good)
	})
}

// markBisectCommit marks the commit cm of the menu — good, bad or skip in
// the bisect's own words. The terms are captured here, on the UI thread,
// from the bisect the user sees; the background worker re-reads the bisect
// and refuses when it is gone or speaks other words, so a menu mark never
// lands on a bisect the user did not see.
func (a *app) markBisectCommit(cm git.Commit, term string) {
	if a.session.Busy() {
		return
	}
	goodTerm, badTerm := bisectTermsOf(a.session.Snapshot().Bisect)
	target := cm.Hash
	a.session.Do("Marking bisect", func(repo *git.Repo) error {
		return ops.MarkBisectCommitWithGuard(repo, term, target, goodTerm, badTerm)
	})
}

// commitBisectBanner renders the bisect-in-progress banner when a bisect is
// active and mounts the End Bisect confirmation on pages outside History
// (History mounts it in commitActionModals). Keeping the non-History modal
// mount outside the bisecting branch prevents a confirmation left open while
// the terminal resets the bisect from hiding on Local Changes and reappearing
// later on History; because only one page builds per frame, the two mounts
// never both run in the same frame.
func (a *app) commitBisectBanner(c *ui.Context, p palette) bool {
	bisecting := a.session.Snapshot().Status.State == "bisect"
	if bisecting {
		a.bisectBanner(c, p)
	}
	if a.route.page != pageHistory {
		a.bisectEndModal(c)
	}
	return bisecting
}

// bisectBanner renders the bisect-in-progress banner at the top of the
// History and Local Changes pages while a bisect runs: its phase's progress
// or result, the marks in the bisect's own words, and End Bisect. It shares
// the operation banner's wash, edge, padding and role, so the two banners
// read as one interface.
func (a *app) bisectBanner(c *ui.Context, p palette) {
	snap := a.session.Snapshot()
	prog := snap.Bisect
	goodTerm, badTerm := bisectTermsOf(prog)
	goodTitle := bisectTermTitle(goodTerm)
	badTitle := bisectTermTitle(badTerm)
	busy := a.session.Busy()

	var msg string
	var showMarks, showSkip, showShowCommit bool
	switch prog.Phase {
	case git.BisectWaiting:
		msg = bisectWaitingCopy(prog)
		showMarks = true
	case git.BisectSearching:
		msg = "Testing " + bisectShortHash(prog.FullHead) + ": " + bisectCountCopy(prog.Left, prog.Steps) + "."
		showMarks = true
		showSkip = true
	case git.BisectCompleted:
		hash, subject := git.ParseBisectResultHash(prog.Result)
		if hash == "" {
			msg = "First " + badTerm + " commit found."
		} else {
			msg = "First " + badTerm + " commit: " + bisectShortHash(hash)
			if subject != "" {
				msg += " " + subject
			}
		}
		showShowCommit = hash != ""
	case git.BisectAmbiguous:
		msg = "No single first bad commit: only skipped commits are left."
	default:
		return
	}

	bg, edge := operationBannerColors(p)
	// The outer box carries the page inset as padding, exactly as the
	// operation banner does: a margin on a full-width row would push its
	// right edge past the window.
	ui.Box(c.Key("bisect-banner-wrap")).FillWidth().Padding(0, 24, 8, 24).Children(func() {
		ui.Row(c.Key("bisect-banner")).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).Radius(6).
			Background(bg).Border(1, edge).
			Role(ui.RoleStatus).Label("Bisect in progress").Children(func() {
			ui.Text(c, msg).FontSize(12).TextColor(p.text).Grow(1).Shrink(1).MinWidth(0)
			if showMarks {
				// Good stays disabled while HEAD is the bad boundary already:
				// marking it good would contradict the boundary the user just
				// set, and git's own answer is the same refusal.
				goodDisabled := busy || prog.HeadIsBad
				if ui.Button(c.Key("bisect-mark-good"), goodTitle).Label("Bisect Mark " + goodTitle).Disabled(goodDisabled).Clicked() {
					a.markBisectHead(goodTerm)
				}
				if ui.Button(c.Key("bisect-mark-bad"), badTitle).Label("Bisect Mark " + badTitle).Disabled(busy).Clicked() {
					a.markBisectHead(badTerm)
				}
			}
			if showSkip {
				if ui.Button(c.Key("bisect-skip"), "Skip").Label("Bisect Skip").Disabled(busy).Clicked() {
					a.markBisectHead("skip")
				}
			}
			if showShowCommit {
				if ui.Button(c.Key("bisect-show-commit"), "Show Commit").Label("Bisect Show Commit").Disabled(busy).Clicked() {
					a.showBisectResult()
				}
			}
			if ui.Button(c.Key("bisect-end"), "End Bisect").Label("End Bisect").Disabled(busy).Clicked() {
				a.askEndBisect()
			}
		})
	})
}

// bisectWaitingCopy composes the waiting banner's guidance from which
// boundaries the bisect knows: with neither, both are missing; with one, the
// other is what the search waits for, in the bisect's own words.
func bisectWaitingCopy(prog git.BisectProgress) string {
	intro := "Bisect in progress."
	if prog.Started != "" {
		intro = "Bisect started from " + prog.Started + "."
	}
	goodTerm, badTerm := bisectTermsOf(prog)
	switch {
	case !prog.HasGood && !prog.HasBad:
		return intro + " Mark a " + goodTerm + " and a " + badTerm + " commit to start testing."
	case !prog.HasGood:
		return intro + " Mark a " + goodTerm + " commit to start testing."
	default:
		return intro + " Mark a " + badTerm + " commit to start testing."
	}
}

// markBisectHead marks the commit the bisect has checked out — HEAD — in the
// bisect's own words. The identity is captured here, on the UI thread, from
// what the user actually sees; the worker re-reads the bisect and refuses to
// act when it changed underneath.
func (a *app) markBisectHead(term string) {
	if a.session.Busy() {
		return
	}
	captured := captureBisectIdentity(a.session.Snapshot().Bisect)
	a.session.Do("Marking bisect", func(repo *git.Repo) error {
		return ops.MarkBisectHeadWithGuard(repo, term, captured)
	})
}

// showBisectResult jumps the completed bisect's answer into the History
// list: the page switch is the navigation every page switch uses, and
// pendingHistoryReveal locates the commit there, loading page after page
// when the answer sits past the loaded history.
func (a *app) showBisectResult() {
	hash, _ := git.ParseBisectResultHash(a.session.Snapshot().Bisect.Result)
	if hash == "" {
		return
	}
	a.open(route{page: pageHistory})
	a.pendingHistoryReveal(hash)
}

// askEndBisect opens the End Bisect confirmation while the search is still
// open — waiting or searching — because ending it loses the marks made so
// far. A finished bisect has nothing left to lose, so its End Bisect resets
// without asking. The identity is captured here either way: the confirmation
// shows what the user saw, and the worker re-verifies it before the reset.
func (a *app) askEndBisect() {
	if a.session.Busy() {
		return
	}
	captured := captureBisectIdentity(a.session.Snapshot().Bisect)
	if captured.Phase == git.BisectWaiting || captured.Phase == git.BisectSearching {
		st := bisectUI(a)
		st.endOpen = true
		st.endStarted = captured.Started
		st.endTarget = captured
		return
	}
	a.endBisect(captured)
}

// endBisect runs git bisect reset through the session's write path, with
// the captured identity the worker re-verifies before the reset runs.
func (a *app) endBisect(captured ops.BisectIdentity) {
	if a.session.Busy() {
		return
	}
	a.session.Do("Ending bisect", func(repo *git.Repo) error {
		return ops.EndBisectWithGuard(repo, captured)
	})
}

// bisectEndModal is the End Bisect confirmation: ending a search still
// looking for its answer loses the marks made so far, so it asks once more
// before the worker may run — naming the branch or commit the reset returns
// to. The operation loses no user data, so the primary button is not
// destructive and Enter confirms it.
func (a *app) bisectEndModal(c *ui.Context) {
	p := a.pal
	st := bisectUI(a)
	if !st.endOpen {
		return
	}
	where := st.endStarted
	if where == "" {
		where = "the original commit"
	}
	description := "Return to " + where + ". The marks made in this bisect are lost."
	_, cancelled, confirmed := dialogFrame(c, p, "bisect-end-modal", &st.endOpen, "End bisect?", 430, func() {
		ui.Text(c, description).FontSize(13).TextColor(p.muted).MaxWidth(394)
	},
		dialogAction{key: "bisect-end-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "bisect-end-confirm", text: "End Bisect", label: "Confirm End Bisect", disabled: a.session.Busy(), autoFocus: true})
	if cancelled {
		a.closeEndBisectModal()
	}
	if confirmed {
		a.submitEndBisect()
	}
	if !st.endOpen {
		a.closeEndBisectModal()
	}
}

// closeEndBisectModal closes the End Bisect confirmation and drops the
// captured identity, so no stale bisect survives the dialog.
func (a *app) closeEndBisectModal() {
	st := bisectUI(a)
	st.clearEnd()
}

// submitEndBisect starts the reset the confirmation captured. The worker
// re-reads the bisect and refuses when it changed since the user opened the
// confirmation.
func (a *app) submitEndBisect() {
	st := bisectUI(a)
	if a.session.Busy() {
		return
	}
	captured := st.endTarget
	a.closeEndBisectModal()
	a.endBisect(captured)
}
