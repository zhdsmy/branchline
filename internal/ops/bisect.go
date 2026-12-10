package ops

import (
	"fmt"

	"github.com/zhdsmy/branchline/internal/git"
)

// BisectIdentity is the bisect the user is looking at when they choose one
// of its actions: its phase, the full hash of the HEAD it sits on, the
// branch or commit it started from, and the words it marks commits with. The
// background worker re-reads the repository and refuses to act when any of
// them no longer matches, so a mark or a reset never lands on a bisect the
// user did not see — one the terminal reset, one whose checkout moved, or a
// different bisect started over the first.
type BisectIdentity struct {
	Phase    git.BisectPhase
	Head     string
	Started  string
	GoodTerm string
	BadTerm  string
}

// StartBisectWithGuard re-validates the repository against what the menu
// captured before it starts the bisect: the status must still be readable,
// no operation may be in progress — including a bisect, which git status
// reports like the others — HEAD and the branch must still be exactly where
// the menu saw them, and the boundary commit must still exist. Only then do
// git bisect start and the first mark run, in that order: with one boundary
// known git checks nothing out, so the repository stays on its branch until
// the second boundary lands. Any check failing returns the error without
// touching the working tree, the index or HEAD.
func StartBisectWithGuard(repo *git.Repo, expectedHead, expectedBranch, targetHash string, good bool) error {
	if targetHash == "" {
		return fmt.Errorf("cannot start bisect: no target commit")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot start bisect: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot start bisect: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot start bisect: HEAD or the current branch changed after the menu opened; review the repository and try again")
	}
	if _, err := repo.PathHash(targetHash + "^{commit}"); err != nil {
		return fmt.Errorf("cannot start bisect: the target commit %s no longer exists: %w", targetHash, err)
	}
	if _, err := repo.Bisect("start"); err != nil {
		return err
	}
	term := "bad"
	if good {
		term = "good"
	}
	_, err = repo.Bisect(term, targetHash)
	return err
}

// MarkBisectCommitWithGuard re-reads the bisect before the mark of the menu
// runs: it must still exist — the terminal may have reset it — must still
// speak the words the menu offered, and must still be searching, because a
// finished bisect has nothing left to mark. Any check failing returns the
// error without running git bisect at all.
func MarkBisectCommitWithGuard(repo *git.Repo, term, targetHash, goodTerm, badTerm string) error {
	switch term {
	case goodTerm, badTerm, "skip":
	default:
		return fmt.Errorf("unknown bisect term %q", term)
	}
	if targetHash == "" {
		return fmt.Errorf("cannot mark the bisect: no target commit")
	}
	prog, ok, err := repo.BisectProgress()
	if err != nil {
		return fmt.Errorf("cannot mark the bisect: reading the bisect state failed: %w", err)
	}
	if !ok {
		return fmt.Errorf("cannot mark the bisect: the bisect is no longer in progress; review the repository and try again")
	}
	if prog.GoodTerm != goodTerm || prog.BadTerm != badTerm {
		return fmt.Errorf("cannot mark the bisect: its terms changed after the menu opened; review the repository and try again")
	}
	if prog.Phase == git.BisectCompleted || prog.Phase == git.BisectAmbiguous {
		return fmt.Errorf("cannot mark the bisect: the search has already finished")
	}
	_, err = repo.Bisect(term, targetHash)
	return err
}

// MarkBisectHeadWithGuard re-reads the bisect before the banner's mark runs:
// it must still exist, still sit on the commit the banner showed, still be
// in the phase the banner described, and still speak the same words. Any of
// it changing — the terminal reset the bisect, a checkout moved HEAD, a new
// bisect started over the old one — refuses the write before git runs: a
// mark landing on a bisect the user never saw would corrupt their search.
func MarkBisectHeadWithGuard(repo *git.Repo, term string, captured BisectIdentity) error {
	switch term {
	case captured.GoodTerm, captured.BadTerm, "skip":
	default:
		return fmt.Errorf("unknown bisect term %q", term)
	}
	if _, _, err := bisectGuardProgress(repo, captured); err != nil {
		return err
	}
	_, err := repo.Bisect(term, captured.Head)
	return err
}

// bisectGuardProgress is the shared re-read of the bisect actions that
// captured the full identity: the bisect must still exist, and its phase,
// HEAD, start point and terms must still be exactly what the user saw.
func bisectGuardProgress(repo *git.Repo, captured BisectIdentity) (git.BisectProgress, bool, error) {
	live, ok, err := repo.BisectProgress()
	if err != nil {
		return live, false, fmt.Errorf("bisect action refused: reading the bisect state failed: %w", err)
	}
	if !ok {
		return live, false, fmt.Errorf("bisect action refused: the bisect is no longer in progress; review the repository and try again")
	}
	if live.Phase != captured.Phase || live.FullHead != captured.Head || live.Started != captured.Started || live.GoodTerm != captured.GoodTerm || live.BadTerm != captured.BadTerm {
		return live, true, fmt.Errorf("bisect action refused: the bisect changed after the action was chosen; review the repository and try again")
	}
	return live, true, nil
}

// EndBisectWithGuard re-reads the bisect before the reset: it only verifies
// that the same bisect is still in progress — active, same start point, same
// words. A checkout or phase change in the terminal does not make resetting
// back to the start point unsafe, whereas a terminal reset followed by a
// different bisect must not be abandoned silently. A failure of the reset
// itself — local changes in the way of the checkout back — returns as git's
// own error: the bisect state stays exactly as it was.
func EndBisectWithGuard(repo *git.Repo, captured BisectIdentity) error {
	live, ok, err := repo.BisectProgress()
	if err != nil {
		return fmt.Errorf("bisect action refused: reading the bisect state failed: %w", err)
	}
	if !ok {
		return fmt.Errorf("bisect action refused: the bisect is no longer in progress; review the repository and try again")
	}
	if live.Started != captured.Started || live.GoodTerm != captured.GoodTerm || live.BadTerm != captured.BadTerm {
		return fmt.Errorf("bisect action refused: a different bisect is now in progress; review the repository and try again")
	}
	_, err = repo.Bisect("reset")
	return err
}

// CaptureBisectIdentity snapshots the bisect the snapshot is showing.
func CaptureBisectIdentity(p git.BisectProgress) BisectIdentity {
	goodTerm, badTerm := BisectTermsOf(p)
	return BisectIdentity{
		Phase:    p.Phase,
		Head:     p.FullHead,
		Started:  p.Started,
		GoodTerm: goodTerm,
		BadTerm:  badTerm,
	}
}

// BisectTermsOf reads the terms of the snapshot's bisect with the defaults
// filled in, so a snapshot predating the terms fields still spells good and
// bad.
func BisectTermsOf(p git.BisectProgress) (goodTerm, badTerm string) {
	goodTerm, badTerm = p.GoodTerm, p.BadTerm
	if goodTerm == "" {
		goodTerm = "good"
	}
	if badTerm == "" {
		badTerm = "bad"
	}
	return goodTerm, badTerm
}
