package ops

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// rebaseHasTrackedLocalChanges reports uncommitted changes of tracked files:
// any staged entry, or an unstaged entry that is neither untracked nor
// ignored.
func rebaseHasTrackedLocalChanges(st git.Status) bool {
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

// RebaseWithGuard re-validates the repository against what the Rebase dialog
// captured before it replays the current branch: the status must still be
// readable, no merge, rebase, cherry-pick or revert may be in progress, HEAD
// and the branch must still be exactly where the dialog saw them, the target
// revision must still name the commit it named then, and --update-refs asks
// the executor's Git itself whether it knows the flag. Without autostash the
// index and working tree must carry no uncommitted tracked changes. Only
// then does the rebase run. Any check failing returns the error without
// touching the working tree, the index, HEAD or any branch — the dialog's
// snapshot of the repository can be stale by the time the write starts, and
// a rebase that moved onto a moved target or over local changes would destroy
// state the user never confirmed against.
func RebaseWithGuard(repo *git.Repo, expectedHead, expectedBranch, ontoRev, expectedOntoOID string, opts git.RebaseOntoOptions) error {
	if ontoRev == "" || strings.HasPrefix(ontoRev, "-") || strings.ContainsAny(ontoRev, "\x00\r\n") {
		return fmt.Errorf("cannot rebase: invalid target revision")
	}
	if expectedHead == "" || expectedBranch == "" {
		return fmt.Errorf("cannot rebase: the repository is not on a branch")
	}
	if ontoRev == expectedBranch || ontoRev == "refs/heads/"+expectedBranch {
		return fmt.Errorf("cannot rebase: the target is the current branch")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot rebase: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot rebase: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot rebase: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if !opts.Stash && rebaseHasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot rebase with uncommitted local changes; commit or stash them first, or choose Stash and reapply local changes")
	}
	gotOID, err := repo.PathHash(ontoRev + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot rebase: the target revision %s no longer resolves to a commit: %w", shortRefName(ontoRev), err)
	}
	if expectedOntoOID != "" && gotOID != expectedOntoOID {
		return fmt.Errorf("cannot rebase: rebase target changed after the dialog opened; review the repository and try again")
	}
	if opts.UpdateRefs {
		caps, err := repo.Capabilities()
		if err != nil {
			return fmt.Errorf("cannot rebase with --update-refs: the Git version could not be verified: %w", err)
		}
		if !caps.RebaseUpdateRefs {
			return fmt.Errorf("cannot rebase with --update-refs: it requires Git 2.38 or newer")
		}
	}
	return repo.RebaseOnto(ontoRev, opts)
}

// QuickRebaseHasTrackedLocalChanges reports uncommitted changes of tracked
// files: any staged entry, or an unstaged entry that is neither untracked nor
// ignored.
func QuickRebaseHasTrackedLocalChanges(st git.Status) bool {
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

// QuickRebaseWithGuard re-validates the repository against what the quick
// rebase dialog captured before it rewrites the branch: the captured values
// must be complete, the status must still be readable, no merge, rebase,
// cherry-pick or revert may be in progress, HEAD and the branch must still be
// exactly where the dialog saw them, and the index and working tree must
// carry no uncommitted tracked changes — the backend always autostashes, but
// these actions offer no such choice, so local work is the user's to commit
// or stash first. Then the target is resolved live: it must not be a merge
// commit — interactive rebase replays merges as their changes, which is not
// what a single-commit rewrite means — and, for the fold actions, the parent
// must still be the target's own first parent and no merge either. The fresh
// plan read refuses a base that is not an ancestor of HEAD — as when the
// commit was right-clicked on another forked branch — and a range with a
// merge inside it, and the captured commits must sit in it adjacent. Only
// then does the rebase run. Any check failing returns the error without
// touching the working tree, the index, HEAD or any branch: the dialog's
// snapshot of the repository can be stale by the time the write starts, and
// replaying a rewrite the user never confirmed against would destroy commits.
func QuickRebaseWithGuard(repo *git.Repo, action, expectedHead, expectedBranch, targetHash, parentHash, message string) error {
	switch action {
	case "reword", "edit", "squash-parent", "fixup-parent", "drop":
	default:
		return fmt.Errorf("unknown quick rebase action %q", action)
	}
	if expectedHead == "" || expectedBranch == "" {
		return fmt.Errorf("cannot rebase: the repository is not on a branch")
	}
	if targetHash == "" {
		return fmt.Errorf("cannot rebase: no target commit")
	}
	if (action == "reword" || action == "squash-parent") && strings.TrimSpace(message) == "" {
		return fmt.Errorf("cannot rebase: the commit message is empty")
	}
	if (action == "squash-parent" || action == "fixup-parent") && parentHash == "" {
		return fmt.Errorf("cannot rebase: no parent commit to fold into")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot rebase: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot rebase: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot rebase: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if QuickRebaseHasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot rebase with uncommitted local changes; commit or stash them first")
	}
	targetDetail, err := repo.Detail(targetHash)
	if err != nil {
		return fmt.Errorf("cannot rebase: the target commit %s no longer exists: %w", IrShort(targetHash), err)
	}
	if len(targetDetail.Parents) > 1 {
		return fmt.Errorf("cannot rebase: the target commit %s is a merge commit", IrShort(targetHash))
	}
	var onto string
	switch action {
	case "squash-parent", "fixup-parent":
		parentDetail, err := repo.Detail(parentHash)
		if err != nil {
			return fmt.Errorf("cannot rebase: the parent commit %s no longer exists: %w", IrShort(parentHash), err)
		}
		if len(parentDetail.Parents) > 1 {
			return fmt.Errorf("cannot rebase: the parent commit %s is a merge commit", IrShort(parentHash))
		}
		if len(targetDetail.Parents) == 0 || targetDetail.Parents[0] != parentHash {
			return fmt.Errorf("cannot rebase: the target commit's parent changed after the dialog opened; review the repository and try again")
		}
		onto = "--root"
		if len(parentDetail.Parents) > 0 {
			onto = parentDetail.Parents[0]
		}
	default:
		onto = "--root"
		if len(targetDetail.Parents) > 0 {
			onto = targetDetail.Parents[0]
		}
	}
	live, err := repo.RebaseRangePlan(onto)
	if err != nil {
		return fmt.Errorf("cannot rebase: the commit can no longer be rewritten: %w", err)
	}
	targetIndex := slices.IndexFunc(live, func(step git.RebaseTodo) bool { return step.Hash == targetHash })
	if targetIndex < 0 {
		return fmt.Errorf("cannot rebase: the target commit %s is no longer on the current branch", IrShort(targetHash))
	}
	if action == "squash-parent" || action == "fixup-parent" {
		if targetIndex == 0 || live[targetIndex-1].Hash != parentHash {
			return fmt.Errorf("cannot rebase: the parent commit %s is no longer immediately before the target", IrShort(parentHash))
		}
	}
	plan := make([]git.RebaseTodo, len(live))
	copy(plan, live)
	switch action {
	case "reword":
		plan[targetIndex].Action = "pick"
		plan[targetIndex].PreparedMessage = message
	case "edit":
		plan[targetIndex].Action = "edit"
	case "squash-parent":
		plan[targetIndex].Action = "fixup"
		plan[targetIndex].Subject = ""
		plan[targetIndex].PreparedMessage = message
	case "fixup-parent":
		plan[targetIndex].Action = "fixup"
		plan[targetIndex].Subject = ""
		plan[targetIndex].PreparedMessage = ""
	case "drop":
		plan[targetIndex].Action = "drop"
	}
	return repo.RebaseWithOptions(onto, plan, git.RebaseOptions{})
}

// IrShort abbreviates a commit hash the way the commit list does, for the
// accessibility labels of the plan rows.
func IrShort(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// InteractiveRebaseWithGuard re-validates the repository against what the
// Interactive Rebase form captured before it rewrites the branch, keeping
// the signature the interactive rebase tests call directly. The guarded
// write itself lives in InteractiveRebaseWithOptionsGuard; this is it with
// no options set.
func InteractiveRebaseWithGuard(repo *git.Repo, expectedHead, expectedBranch, onto string, plan []git.RebaseTodo) error {
	return InteractiveRebaseWithOptionsGuard(repo, expectedHead, expectedBranch, onto, plan, git.RebaseOptions{})
}

// sameRebaseCommitSet reports whether the captured plan and the freshly read
// one name exactly the same commits. With onto and HEAD verified unmoved the
// range can only change when the commits inside it were rewritten, so the
// comparison is a set, not an order: the captured order is the user's own
// editing and never a reason to refuse.
func sameRebaseCommitSet(plan []git.RebaseTodo, live []git.RebaseTodo) bool {
	if len(plan) != len(live) {
		return false
	}
	seen := make(map[string]int, len(plan))
	for _, step := range plan {
		seen[step.Hash]++
	}
	for _, step := range live {
		seen[step.Hash]--
		if seen[step.Hash] < 0 {
			return false
		}
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

// InteractiveRebaseWithOptionsGuard re-validates the repository against what
// the Interactive Rebase form captured before it rewrites the branch: the
// status must still be readable, no merge, rebase, cherry-pick or revert may
// be in progress, HEAD and the branch must still be exactly where the form
// saw them, the index and working tree must carry no uncommitted tracked
// changes — the backend always autostashes, but this form offers no such
// choice, so local work is the user's to commit or stash first — a freshly
// read plan must contain exactly the commits the form captured, and an
// update-refs write asks the executor's Git itself, live, whether it knows
// the capability. Only then does the rebase run. Any check failing returns
// the error without touching the working tree, the index, HEAD or any branch:
// the form's snapshot of the repository can be stale by the time the write
// starts, and replaying a plan the user never saw would rewrite commits they
// never confirmed against. The backup ref is part of that invariant: it is
// written by the rebase itself, so a refused write creates no ref, moves no
// branch and leaves no trace — not even the backup the user asked for,
// because a backup of a rebase that never happened is a lie about what
// happened.
func InteractiveRebaseWithOptionsGuard(repo *git.Repo, expectedHead, expectedBranch, onto string, plan []git.RebaseTodo, opts git.RebaseOptions) error {
	if onto == "" || strings.HasPrefix(onto, "-") || strings.ContainsAny(onto, "\x00\r\n") {
		return fmt.Errorf("cannot rebase: invalid target revision")
	}
	if expectedHead == "" || expectedBranch == "" {
		return fmt.Errorf("cannot rebase: the repository is not on a branch")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot rebase: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot rebase: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot rebase: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if rebaseHasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot rebase with uncommitted local changes; commit or stash them first")
	}
	live, err := repo.RebaseRangePlan(onto)
	if err != nil {
		return fmt.Errorf("cannot rebase: the plan can no longer be read: %w", err)
	}
	if !sameRebaseCommitSet(plan, live) {
		return fmt.Errorf("cannot rebase: the commits in the rebase range changed after the dialog opened; review the repository and try again")
	}
	if opts.UpdateRefs {
		caps, err := repo.Capabilities()
		if err != nil {
			return fmt.Errorf("cannot rebase with --update-refs: the Git version could not be verified: %w", err)
		}
		if !caps.RebaseUpdateRefs {
			return fmt.Errorf("cannot rebase with --update-refs: it requires Git 2.38 or newer")
		}
	}
	return repo.RebaseWithOptions(onto, plan, opts)
}
