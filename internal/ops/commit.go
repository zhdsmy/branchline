package ops

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// CheckoutWithGuard re-validates the repository against what the Checkout
// Commit confirmation captured before it detaches HEAD: the status must still
// be readable, no merge, rebase, cherry-pick or revert may be in progress,
// HEAD and the branch must still be exactly where the confirmation saw them,
// and the target commit must still exist. Only then does the checkout run —
// plain, so Git itself refuses when local changes would be overwritten,
// without touching the working tree, the index or HEAD. The checks run on
// every attempt, including the retry a blocked checkout offers: force is the
// retry's choice alone and decides whether git may discard what is in the
// way.
func CheckoutWithGuard(repo *git.Repo, expectedHead, expectedBranch, targetHash string, force bool) error {
	if targetHash == "" {
		return fmt.Errorf("cannot check out: no target commit")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot check out: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot check out: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot check out: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if _, err := repo.PathHash(targetHash + "^{commit}"); err != nil {
		return fmt.Errorf("cannot check out: the target commit %s no longer exists: %w", targetHash, err)
	}
	if force {
		return repo.CheckoutForce(targetHash)
	}
	return repo.Checkout(targetHash)
}

// ResetWithGuard re-validates the repository against what the Reset dialog
// captured before it moves HEAD: the status must still be readable, no merge,
// rebase, cherry-pick or revert may be in progress, HEAD and the branch must
// still be exactly where the dialog saw them, and the target commit must
// still exist. Only then does the reset run. Any check failing returns the
// error without touching the working tree, the index or HEAD — the dialog's
// snapshot of the repository can be stale by the time the write starts, and
// in particular a Hard reset on a moved HEAD must never discard changes the
// user confirmed against a different state.
func ResetWithGuard(repo *git.Repo, expectedHead, expectedBranch, targetHash, mode string, expected *git.HardResetVersion) error {
	switch mode {
	case "soft", "mixed", "hard", "keep":
	default:
		return fmt.Errorf("unknown reset mode %q", mode)
	}
	if expectedHead == "" {
		return fmt.Errorf("cannot reset: the repository has no commits")
	}
	if targetHash == "" {
		return fmt.Errorf("cannot reset: no target commit")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot reset: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot reset: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot reset: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if _, err := repo.PathHash(targetHash + "^{commit}"); err != nil {
		return fmt.Errorf("cannot reset: the target commit %s no longer exists: %w", targetHash, err)
	}
	if mode == "hard" {
		live, err := repo.HardResetVersion(st)
		if err != nil {
			return fmt.Errorf("cannot check changes before reset: %w", err)
		}
		if !expected.Matches(live) {
			return fmt.Errorf("cannot reset: the working tree or index changed. Review the changes and try again")
		}
	}
	return repo.Reset(targetHash, mode)
}

// OperationIdentity is the cherry-pick, revert, merge, rebase or patch
// application the user is looking at when they choose Continue, Skip or
// Abort: its kind, the HEAD it sits on, and the commit it stopped on. The
// background worker re-reads the repository and refuses to act when any of
// the three no longer matches, so a recovery never lands on an operation the
// user did not see. stop records why a rebase paused, empty for the other
// kinds: it is informational, never part of the match the worker re-verifies.
type OperationIdentity struct {
	State  string
	Head   string
	Target string
	Stop   string
}

// Valid reports an identity of a real cherry-pick, revert, merge, rebase or
// stopped mailbox application in progress: the kind must be one of the five
// and the operation must name the commit or patch it stopped on.
func (id OperationIdentity) Valid() bool {
	switch id.State {
	case "cherry-pick", "revert", "merge", "rebase", "am":
	default:
		return false
	}
	return id.Target != ""
}

// hasTrackedLocalChanges reports uncommitted changes of tracked files: any
// staged entry, or an unstaged entry that is neither untracked nor ignored.
func hasTrackedLocalChanges(st git.Status) bool {
	if len(st.Staged) > 0 {
		return true
	}
	for _, f := range st.Unstaged {
		if f.Status != '?' && f.Status != '!' {
			return true
		}
	}
	return false
}

// replayPreflight re-validates the repository against what the replay dialog
// captured, for a single commit and a multi-commit selection alike: the
// status must still be readable, no merge, rebase, cherry-pick or revert may
// be in progress, HEAD and the branch must still be exactly where the dialog
// saw them, and the index and working tree must carry no uncommitted tracked
// changes. Any check failing returns the error before any commit is probed
// or replayed — a cherry-pick or revert over local changes would either
// overwrite them or leave a half-applied state the user never asked for.
func replayPreflight(repo *git.Repo, kind, expectedHead, expectedBranch string) error {
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot %s: reading the repository state failed: %w", kind, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot %s: a %s is in progress; finish or abort it first", kind, st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", kind)
	}
	if hasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot %s with uncommitted local changes; commit or stash them first", kind)
	}
	return nil
}

// replayTargetExists refuses the replay when the target commit the dialog
// captured no longer resolves, exactly as the preflight refuses a moved
// repository: replaying a selection the user never confirmed against would
// apply commits they never chose.
func replayTargetExists(repo *git.Repo, kind, targetHash string) error {
	if _, err := repo.PathHash(targetHash + "^{commit}"); err != nil {
		return fmt.Errorf("cannot %s: the target commit %s no longer exists: %w", kind, targetHash, err)
	}
	return nil
}

// ReplayWithGuard re-validates the repository against what the replay dialog
// captured before it applies a commit: the status must still be readable, no
// merge, rebase, cherry-pick or revert may be in progress, HEAD and the
// branch must still be exactly where the dialog saw them, the index and
// working tree must carry no uncommitted tracked changes, and the target
// commit must still exist. Only then does the replay run. Any check failing
// returns the error without touching the working tree, the index or HEAD —
// a cherry-pick or revert over local changes would either overwrite them or
// leave a half-applied state the user never asked for.
func ReplayWithGuard(repo *git.Repo, kind, expectedHead, expectedBranch, targetHash string, opts git.ReplayOptions) error {
	if kind != "cherry-pick" && kind != "revert" {
		return fmt.Errorf("unknown replay kind %q", kind)
	}
	if targetHash == "" {
		return fmt.Errorf("cannot %s: no target commit", kind)
	}
	if err := replayPreflight(repo, kind, expectedHead, expectedBranch); err != nil {
		return err
	}
	if err := replayTargetExists(repo, kind, targetHash); err != nil {
		return err
	}
	if kind == "revert" {
		return repo.RevertWith(targetHash, opts)
	}
	return repo.CherryPickWith(targetHash, opts)
}

// RecoverOperationWithGuard re-reads the repository before it continues,
// skips or aborts the captured operation. A failed status read, an operation
// whose kind, HEAD or target no longer matches what the user saw, or — for
// Continue — unresolved conflicts each refuse the write before Git runs:
// aborting or advancing the wrong operation would destroy a conflicted state
// the user is still working through. A merge can only continue or abort,
// because git merge has nothing to skip.
func RecoverOperationWithGuard(repo *git.Repo, action string, captured OperationIdentity) error {
	switch action {
	case "continue", "skip", "abort":
	default:
		return fmt.Errorf("unknown recovery action %q", action)
	}
	if captured.State == "merge" && action == "skip" {
		return fmt.Errorf("a merge has nothing to skip")
	}
	live, err := repo.Status()
	if err != nil {
		return fmt.Errorf("%s refused: reading the repository state failed: %w", action, err)
	}
	if live.State != captured.State || live.Head != captured.Head || live.Operation != captured.Target {
		return fmt.Errorf("%s refused: active operation changed", action)
	}
	if action == "continue" && live.Conflicted() {
		return fmt.Errorf("continue refused: resolve conflicts and stage the files first")
	}
	switch action {
	case "continue":
		// A rebase interrupted without REBASE_HEAD is in an unknown state:
		// continuing it automatically could drop or duplicate commits, so the
		// repair check refuses before Git runs. Aborting it stays safe.
		if captured.State == "rebase" {
			if err := repo.RepairInterruptedRebaseTodo(); err != nil {
				return err
			}
		}
		return repo.Continue(captured.State)
	case "skip":
		return repo.Skip(captured.State)
	}
	return repo.Abort(captured.State)
}

// ReplayManyWithGuard re-validates the repository against what the
// multi-commit replay dialog captured before it replays the selection, in
// the same order the single-commit guard checks: the shared preflight of the
// repository state first, then every target commit — all of them, because a
// selection missing any one is not the selection the user confirmed, and a
// partial replay of the ones before it would be a write the user never asked
// for. Only then does the replay run, in the order the caller captured:
// oldest first for a cherry-pick, newest first for a revert. Any check
// failing returns the error without touching the working tree, the index or
// HEAD.
func ReplayManyWithGuard(repo *git.Repo, kind, expectedHead, expectedBranch string, hashes []string, opts git.ReplayOptions) error {
	if kind != "cherry-pick" && kind != "revert" {
		return fmt.Errorf("unknown replay kind %q", kind)
	}
	if len(hashes) == 0 {
		return fmt.Errorf("cannot %s: no target commit", kind)
	}
	if err := replayPreflight(repo, kind, expectedHead, expectedBranch); err != nil {
		return err
	}
	for _, h := range hashes {
		if err := replayTargetExists(repo, kind, h); err != nil {
			return err
		}
	}
	if kind == "revert" {
		return repo.RevertMany(hashes, opts)
	}
	return repo.CherryPickMany(hashes, opts)
}

// MultiRebaseWithGuard re-validates the repository against what the
// multi-commit rewrite dialog captured before it rewrites the branch: the
// captured values must be complete, the status must still be readable, no
// merge, rebase, cherry-pick or revert may be in progress, HEAD and the
// branch must still be exactly where the dialog saw them, and the index and
// working tree must carry no uncommitted tracked changes — the backend always
// autostashes, but these actions offer no such choice, so local work is the
// user's to commit or stash first. Then every chosen commit is resolved
// live: it must still exist and must not be a merge commit, because
// interactive rebase replays merges as their changes, which is not what a
// multi-commit rewrite means. The fresh plan of the range — the oldest
// chosen commit's first parent as onto, --root for a root — must contain
// every chosen commit still, adjacent for a squash, and a drop may never be
// the whole branch from its root, which git would leave as a rootless empty
// commit. Only then does the rewrite run, the backup ref written by the
// rebase itself: any check failing returns the error without touching the
// working tree, the index, HEAD or any branch — not even the backup —
// because the dialog's snapshot of the repository can be stale by the time
// the write starts, and replaying a rewrite the user never confirmed against
// would destroy commits. After the rewrite returns, a fresh status read tells
// whether the rebase finished (stopped=false) or stopped on a conflict
// (stopped=true), without turning a conflict stop into an error.
func MultiRebaseWithGuard(repo *git.Repo, action, expectedHead, expectedBranch string, hashes []string, message string) (bool, error) {
	switch action {
	case "squash", "drop":
	default:
		return false, fmt.Errorf("unknown multi-commit rebase action %q", action)
	}
	if expectedHead == "" || expectedBranch == "" {
		return false, fmt.Errorf("cannot rebase: the repository is not on a branch")
	}
	if len(hashes) == 0 {
		return false, fmt.Errorf("cannot rebase: no commits selected")
	}
	if action == "squash" && strings.TrimSpace(message) == "" {
		return false, fmt.Errorf("cannot rebase: the commit message is empty")
	}
	st, err := repo.Status()
	if err != nil {
		return false, fmt.Errorf("cannot rebase: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return false, fmt.Errorf("cannot rebase: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return false, fmt.Errorf("cannot rebase: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if QuickRebaseHasTrackedLocalChanges(st) {
		return false, fmt.Errorf("cannot rebase with uncommitted local changes; commit or stash them first")
	}
	var oldestDetail git.CommitDetail
	for i, h := range hashes {
		detail, err := repo.Detail(h)
		if err != nil {
			return false, fmt.Errorf("cannot rebase: the commit %s no longer exists: %w", IrShort(h), err)
		}
		if len(detail.Parents) > 1 {
			return false, fmt.Errorf("cannot rebase: the commit %s is a merge commit", IrShort(h))
		}
		if i == 0 {
			oldestDetail = detail
		}
	}
	onto := "--root"
	if len(oldestDetail.Parents) > 0 {
		onto = oldestDetail.Parents[0]
	}
	live, err := repo.RebaseRangePlan(onto)
	if err != nil {
		return false, fmt.Errorf("cannot rebase: the commits can no longer be rewritten: %w", err)
	}
	positions := make([]int, len(hashes))
	for i, h := range hashes {
		positions[i] = slices.IndexFunc(live, func(step git.RebaseTodo) bool { return step.Hash == h })
		if positions[i] < 0 {
			return false, fmt.Errorf("cannot rebase: the commit %s is no longer on the current branch", IrShort(h))
		}
	}
	if action == "squash" {
		for i := 1; i < len(positions); i++ {
			if positions[i] != positions[i-1]+1 {
				return false, fmt.Errorf("cannot rebase: the commits are no longer adjacent on the current branch")
			}
		}
	}
	if action == "drop" && onto == "--root" && len(hashes) == len(live) {
		return false, fmt.Errorf("cannot drop every commit of the branch")
	}
	plan := make([]git.RebaseTodo, len(live))
	copy(plan, live)
	switch action {
	case "squash":
		// The oldest chosen commit stays a pick; the rest fold into it, the
		// last of them carrying the edited message for the folded whole.
		for i, pos := range positions {
			if i == 0 {
				continue
			}
			plan[pos].Action = "fixup"
			plan[pos].Subject = ""
			if i == len(positions)-1 {
				plan[pos].PreparedMessage = message
			}
		}
	case "drop":
		for _, pos := range positions {
			plan[pos].Action = "drop"
		}
	}
	if err := repo.RebaseWithOptions(onto, plan, git.RebaseOptions{Backup: true}); err != nil {
		return false, err
	}
	// A rebase that stops on a conflict exits as nil error at the git layer:
	// the write ran, the backup ref is written, and the banner takes over.
	// Read the status once to tell a finished rewrite from a conflict stop
	// without treating a conflict stop as an error.
	after, err := repo.Status()
	if err != nil {
		return false, fmt.Errorf("cannot read the repository state after the rebase: %w", err)
	}
	return after.State == "rebase", nil
}
