package ops

import (
	"fmt"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// FindChange returns the change of path in files, matching a rename's
// original path when no change has path itself.
func FindChange(files []git.FileChange, path string) (git.FileChange, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	for _, f := range files {
		if f.OrigPath != "" && f.OrigPath == path {
			return f, true
		}
	}
	return git.FileChange{}, false
}

func discardValidationError(want, got git.FileChange) error {
	switch {
	case got.Status != want.Status:
		return fmt.Errorf("discard validation failed for %s: status changed from %q to %q", want.Path, want.Status, got.Status)
	case got.OrigPath != want.OrigPath:
		return fmt.Errorf("discard validation failed for %s: rename source changed", want.Path)
	default:
		return fmt.Errorf("discard validation failed for %s: working-tree entry changed", want.Path)
	}
}

// validateDiscardTargets rereads the live working tree in the write worker and
// proves every captured target still exists with the same tracked/untracked
// status before repo.Discard may run. Any read or comparison failure returns
// an error and never discards or overwrites a file.
func validateDiscardTargets(repo *git.Repo, targets []git.FileChange) error {
	live, err := repo.Status()
	if err != nil {
		return fmt.Errorf("discard validation failed to read status: %w", err)
	}
	for _, want := range targets {
		got, ok := FindChange(live.Unstaged, want.Path)
		if !ok {
			return fmt.Errorf("discard validation failed: %s is no longer unstaged", want.Path)
		}
		if got.Status != want.Status || got.OrigPath != want.OrigPath {
			return discardValidationError(want, got)
		}
	}
	return nil
}

// DiscardWithGuard revalidates the captured unstaged targets against a fresh
// status read, then discards exactly those entries. It never falls back to a
// broader discard: stale, missing, or unreadable status aborts the operation.
func DiscardWithGuard(repo *git.Repo, targets []git.FileChange, expected []git.DiscardVersion) error {
	if len(targets) == 0 {
		return fmt.Errorf("discard validation failed: no files selected")
	}
	if err := validateDiscardTargets(repo, targets); err != nil {
		return err
	}
	current, err := repo.DiscardVersions(targets)
	if err != nil {
		return err
	}
	if !slices.Equal(current, expected) {
		return fmt.Errorf("the working tree or index changed after the dialog opened. Review the changes before discarding")
	}
	return repo.Discard(targets...)
}

// AmendWithGuard verifies an amend is safe and still aimed at the commit the
// user saw before committing with --amend, then commits through
// AmendWithGuardOptions with the sign-off as the only commit option.
func AmendWithGuard(repo *git.Repo, message, expectedHead string, signedOff bool) error {
	return AmendWithGuardOptions(repo, message, expectedHead, git.CommitOptions{SignedOff: signedOff})
}

// AmendWithGuardOptions verifies an amend is safe and still aimed at the
// commit the user saw before committing with --amend. Any operation in
// progress forbids it: at a rebase conflict stop HEAD is the upstream base
// the replay already reached, not the commit being replayed, so an amend
// there rewrites the base commit and drops the replayed one from history,
// and a merge, cherry-pick, revert or am in progress couples the staged
// resolution into the wrong commit the same way. The one exception is a
// rebase stopped for editing, which Git marks by writing the commit it
// paused on into the amend file of the rebase state — only that stop may
// amend. The commit itself must still be where the dialog captured it: a
// failed read, missing HEAD, or moved HEAD aborts before Git can overwrite
// the original commit or the working tree.
func AmendWithGuardOptions(repo *git.Repo, message, expectedHead string, o git.CommitOptions) error {
	head, err := repo.PathHash("HEAD")
	if err != nil {
		return fmt.Errorf("amend validation failed to read HEAD: %w", err)
	}
	if head == "" {
		return fmt.Errorf("amend validation failed: HEAD is empty")
	}
	if expectedHead == "" {
		return fmt.Errorf("amend validation failed: no expected HEAD was recorded")
	}
	if head != expectedHead {
		return fmt.Errorf("amend validation failed: HEAD moved from %s to %s", ShortChangesHash(expectedHead), ShortChangesHash(head))
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("amend validation failed to read the repository state: %w", err)
	}
	if st.State != "" {
		if st.State != "rebase" {
			return fmt.Errorf("amend validation failed: a %s is in progress; finish or abort it before amending", st.State)
		}
		amendable, err := RebaseAmendStopMatches(repo, head)
		if err != nil {
			return fmt.Errorf("amend validation failed to read the rebase state: %w", err)
		}
		if !amendable {
			return fmt.Errorf("amend validation failed: the rebase did not stop to edit this commit; amending would rewrite the wrong commit")
		}
	}
	return repo.CommitWith(message, true, o)
}

// RebaseAmendStopMatches reports whether the rebase in progress stopped to
// edit the commit HEAD is. When Git pauses on an edit command it records the
// commit it just checked out in the amend file of the rebase-merge state
// directory; every other stop — a conflict, a break, an exec failure — leaves
// no such file, before and after the user resolves and stages, so the file
// is the only stop that may ever amend. The commit hash recorded in it must
// also match the live HEAD: a commit made or an amend completed after the
// stop moves HEAD past the recorded one, and rewriting further than the one
// commit the user was shown is not theirs to make silently.
func RebaseAmendStopMatches(repo *git.Repo, head string) (bool, error) {
	recorded, exists, err := repo.ReadGitFileExists("rebase-merge/amend")
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	return strings.TrimSpace(recorded) == head, nil
}

// ShortChangesHash is the seven-character form of a commit hash.
func ShortChangesHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// FileResetLocalEntries are the local status entries of exactly the paths
// given, staged entries first in the order the status reports them. A path
// is matched by its current name and by the original name of a rename, so
// undoing a rename guards both ends of it. The same function reads the
// snapshot when the dialog opens and the live status in the write worker,
// so only a real change of these paths can differ.
func FileResetLocalEntries(st git.Status, paths []string) []git.FileChange {
	want := func(path, orig string) bool {
		return slices.Contains(paths, path) || (orig != "" && slices.Contains(paths, orig))
	}
	var out []git.FileChange
	for _, f := range st.Staged {
		if want(f.Path, f.OrigPath) {
			out = append(out, f)
		}
	}
	for _, f := range st.Unstaged {
		if want(f.Path, f.OrigPath) {
			out = append(out, f)
		}
	}
	return out
}

// ResetFileWithGuard re-validates the repository against what the dialog
// captured before it restores the files: the status must still be readable,
// the revision must still resolve when it is a commit, and the local entries
// of exactly the reset paths must be unchanged — nothing the write then
// discards may have moved since the user confirmed it. Only then does the
// reset run, reading the empty tree's hash here when the target is the state
// before a root commit. Any check failing returns the error without touching
// the working tree or the index.
func ResetFileWithGuard(repo *git.Repo, rev string, revIsCommit bool, paths []string, local []git.FileChange) error {
	if len(paths) == 0 {
		return fmt.Errorf("cannot reset file: no paths")
	}
	live, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot reset file: reading the repository state failed: %w", err)
	}
	if revIsCommit {
		if rev == "" {
			return fmt.Errorf("cannot reset file: no target revision")
		}
		if _, err := repo.PathHash(rev + "^{commit}"); err != nil {
			return fmt.Errorf("cannot reset file: the target commit %s no longer exists: %w", ShortChangesHash(rev), err)
		}
	}
	if !slices.Equal(FileResetLocalEntries(live, paths), local) {
		return fmt.Errorf("cannot reset file: the local state of %s changed after the dialog opened; review the repository and try again", paths[0])
	}
	if rev == "" {
		rev, err = repo.EmptyTree()
		if err != nil {
			return fmt.Errorf("cannot reset file: reading the empty tree failed: %w", err)
		}
	}
	return repo.ResetFiles(rev, paths...)
}

// The two points of a commit a changed file can be reset to: exactly the
// state the commit left it in, or the state it had before the commit —
// which undoes the commit's change to the file alone.
const (
	FileResetAt = iota
	FileResetBefore
)

// FileResetTarget resolves where the reset takes the file: the revision it
// is restored to, whether that revision is a commit the guard must still
// find, and how the dialog names it. "At" is the commit itself; "before" is
// its first parent — of a merge commit as of any other — or, for a root
// commit, the empty tree read in the write worker.
func FileResetTarget(mode int, commit git.Commit) (rev string, revIsCommit bool, revDesc string) {
	if mode == FileResetAt {
		return commit.Hash, true, ShortChangesHash(commit.Hash)
	}
	if len(commit.Parents) > 0 {
		return commit.Parents[0], true, ShortChangesHash(commit.Parents[0])
	}
	return "", false, ""
}

// FileResetDirtyPaths are the paths of the reset with uncommitted changes,
// in the order the captured status entries report them: the paths the dialog
// warns about because the reset discards what is not committed.
func FileResetDirtyPaths(local []git.FileChange) []string {
	var out []string
	seen := map[string]bool{}
	add := func(path string) {
		if path != "" && !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	for _, f := range local {
		add(f.Path)
		add(f.OrigPath)
	}
	return out
}
