package ops

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// The three ways the dialog creates a worktree: a new branch starting at a
// captured commit, an existing branch checked out as it is, or a new local
// branch tracking a remote one.
const (
	WorktreeNewBranch = iota
	WorktreeNewExisting
	WorktreeNewTracking
)

// BranchCheckedOutInWorktree reports whether the branch is checked out in
// any worktree of the snapshot's list — the main one or a linked one. git
// refuses a second checkout of it anywhere, so the menu item and the write
// guard both ask.
func BranchCheckedOutInWorktree(worktrees []git.Worktree, branch string) bool {
	for _, wt := range worktrees {
		if wt.Branch == branch {
			return true
		}
	}
	return false
}

// WorktreeNewParams is everything the write worker needs, captured on the
// UI thread when the dialog is submitted: the mode with its branch names,
// the source reference and the exact commit it pointed at when the dialog
// opened, the target folder, and whether the new checkout opens afterwards.
type WorktreeNewParams struct {
	Mode        int
	SourceRef   string
	Branch      string
	Remote      string
	Name        string
	ExpectedOID string
	Folder      string
	OpenAfter   bool
}

// CreateWorktreeWithGuard re-validates the repository against what the New
// Worktree dialog captured before it creates anything:
//
//   - a new branch requires its start point — the reference the dialog was
//     opened from — to still resolve to exactly the captured commit, and the
//     new name still free;
//   - an existing branch must still exist at exactly the captured commit and
//     must not be checked out in any worktree, re-read live: a branch
//     deleted while the dialog waited must never silently become a new
//     branch starting at HEAD;
//   - a remote branch must still point at the captured commit and no local
//     branch of the typed name may exist: one created while the dialog
//     waited must never be checked out as it is.
//
// Only then does the create run. Any check failing returns the error
// without touching a ref or a directory — git worktree add never runs. The
// folder itself is never inspected here: git rejects an existing non-empty
// directory with its own error, which the write path shows redacted like
// every write error.
func CreateWorktreeWithGuard(repo *git.Repo, params WorktreeNewParams) error {
	if strings.TrimSpace(params.Folder) == "" {
		return fmt.Errorf("cannot create worktree: no folder")
	}
	if params.ExpectedOID == "" {
		return fmt.Errorf("cannot create worktree: missing expected commit")
	}
	switch params.Mode {
	case WorktreeNewExisting:
		if params.Branch == "" {
			return fmt.Errorf("cannot create worktree: no branch")
		}
		gotOID, err := repo.PathHash("refs/heads/" + params.Branch)
		if err != nil {
			return fmt.Errorf("cannot create worktree: the branch %s no longer exists; review the repository and try again", params.Branch)
		}
		if gotOID != params.ExpectedOID {
			return fmt.Errorf("cannot create worktree: the branch %s moved after the dialog opened; review the repository and try again", params.Branch)
		}
		worktrees, err := repo.Worktrees()
		if err != nil {
			return fmt.Errorf("cannot create worktree: read worktree list: %w", err)
		}
		if BranchCheckedOutInWorktree(worktrees, params.Branch) {
			return fmt.Errorf("cannot create worktree: the branch %s is already checked out in another worktree", params.Branch)
		}
		return repo.WorktreeAddAt(params.Folder, params.Branch, "")
	case WorktreeNewTracking:
		if problem := ValidateBranchName(params.Name); problem != "" || params.Name == "" {
			return fmt.Errorf("cannot create worktree: invalid branch name %q", params.Name)
		}
		if params.Remote == "" || !strings.Contains(params.Remote, "/") {
			return fmt.Errorf("cannot create worktree: invalid remote branch")
		}
		gotOID, err := repo.PathHash("refs/remotes/" + params.Remote + "^{commit}")
		if err != nil {
			return fmt.Errorf("cannot create worktree: the remote branch %s no longer resolves to a commit; review the repository and try again", params.Remote)
		}
		if gotOID != params.ExpectedOID {
			return fmt.Errorf("cannot create worktree: the remote branch %s moved after the dialog opened; review the repository and try again", params.Remote)
		}
		if _, err := repo.PathHash("refs/heads/" + params.Name); err == nil {
			return fmt.Errorf("cannot create worktree: a branch named %s already exists", params.Name)
		}
		return repo.WorktreeAddRemote(params.Folder, params.Remote, params.Name)
	default:
		if problem := ValidateBranchName(params.Name); problem != "" || params.Name == "" {
			return fmt.Errorf("cannot create worktree: invalid branch name %q", params.Name)
		}
		if params.SourceRef == "" {
			return fmt.Errorf("cannot create worktree: no start point")
		}
		sourceOID, err := repo.PathHash(params.SourceRef + "^{commit}")
		if err != nil {
			return fmt.Errorf("cannot create worktree: the start point no longer exists; review the repository and try again")
		}
		if sourceOID != params.ExpectedOID {
			return fmt.Errorf("cannot create worktree: the start point moved after the dialog opened; review the repository and try again")
		}
		if _, err := repo.PathHash("refs/heads/" + params.Name); err == nil {
			return fmt.Errorf("cannot create worktree: a branch named %s already exists", params.Name)
		}
		return repo.WorktreeCreateAt(params.Folder, params.Name, params.ExpectedOID)
	}
}

// RemoveWorktreeWithGuard re-reads the live worktree list before deleting:
// the removal runs only when the captured path still names a checkout that
// is neither the main one nor the current one. A checkout removed outside
// the app while the dialog waited is therefore never touched — git worktree
// remove does not even run — and neither is a checkout the user moved into
// or one that became the main one. The force choice is exactly the
// dialog's: uncommitted changes refuse the removal with git's own error
// unless the checkbox was ticked.
func RemoveWorktreeWithGuard(repo *git.Repo, path string, force bool) error {
	if path == "" {
		return fmt.Errorf("cannot remove worktree: no path")
	}
	list, err := repo.Worktrees()
	if err != nil {
		return fmt.Errorf("cannot remove worktree: read worktree list: %w", err)
	}
	for i, wt := range list {
		if wt.Path != path {
			continue
		}
		if i == 0 {
			return fmt.Errorf("cannot remove worktree %s: it is the main worktree", path)
		}
		if wt.Current {
			return fmt.Errorf("cannot remove worktree %s: it is the current worktree", path)
		}
		return repo.WorktreeRemove(path, force)
	}
	return fmt.Errorf("cannot remove worktree %s: it is no longer a worktree of this repository", path)
}
