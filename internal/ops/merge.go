package ops

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// mergeHasTrackedLocalChanges reports uncommitted changes of tracked files:
// any staged entry, or an unstaged entry that is neither untracked nor
// ignored.
func mergeHasTrackedLocalChanges(st git.Status) bool {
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

// MergeWithGuard re-validates the repository against what the merge dialog
// captured before it merges: the source revision must be a safe argument, no
// merge, rebase, cherry-pick or revert may be in progress, the status must
// still be readable, HEAD and the branch must still be exactly where the
// dialog saw them, the index and working tree must carry no uncommitted
// tracked changes, and the source must still resolve to the commit the user
// saw. Only then does the merge run. Any check failing returns the error
// without touching the working tree, the index or HEAD — merging over local
// changes or onto a moved HEAD would either overwrite them or entangle them
// in a merge the user never asked for.
//
// Branches, remote branches and tags arrive as their full reference names so
// the lookup can never be shadowed by a same-named ref of another kind. The
// merge itself runs on the short name whenever it resolves to the same commit
// — Git spells the merge commit's subject after the revision it is given,
// and "Merge branch 'feature'" is what the user knows — and on the full
// reference only when a colliding ref makes the short one resolve elsewhere.
func MergeWithGuard(repo *git.Repo, expectedHead, expectedBranch, sourceRev, expectedSourceOID string, style git.MergeStyle) error {
	switch style {
	case git.MergeFastForward, git.MergeNoFastForward, git.MergeSquash, git.MergeNoCommit:
	default:
		return fmt.Errorf("unknown merge type")
	}
	if sourceRev == "" {
		return fmt.Errorf("cannot merge: no merge source")
	}
	if strings.HasPrefix(sourceRev, "-") || strings.ContainsAny(sourceRev, "\x00\r\n") {
		return fmt.Errorf("cannot merge: invalid source revision")
	}
	if expectedHead == "" {
		return fmt.Errorf("cannot merge: the repository has no commits")
	}
	if expectedBranch != "" && (sourceRev == expectedBranch || sourceRev == "refs/heads/"+expectedBranch) {
		return fmt.Errorf("cannot merge %s into itself", expectedBranch)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot merge: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot merge: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot merge: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if mergeHasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot merge with uncommitted local changes; commit or stash them first")
	}
	gotOID, err := repo.PathHash(sourceRev + "^{commit}")
	if err != nil {
		return fmt.Errorf("cannot merge: merge target %s no longer resolves to a commit: %w", shortRefName(sourceRev), err)
	}
	if expectedSourceOID != "" && gotOID != expectedSourceOID {
		return fmt.Errorf("cannot merge: merge target changed after dialog opened")
	}
	mergeRev := sourceRev
	if short := shortRefName(sourceRev); short != sourceRev {
		if shortOID, err := repo.PathHash(short + "^{commit}"); err == nil && shortOID == gotOID {
			mergeRev = short
		}
	}
	return repo.MergeWith(mergeRev, style)
}

// shortRefName is the user-facing spelling of a full reference name, the
// name the sidebar and the dialogs show. A revision that is no reference —
// the commit hash of a history entry — is returned as it is.
func shortRefName(rev string) string {
	for _, prefix := range []string{"refs/heads/", "refs/remotes/", "refs/tags/"} {
		if strings.HasPrefix(rev, prefix) {
			return strings.TrimPrefix(rev, prefix)
		}
	}
	return rev
}
