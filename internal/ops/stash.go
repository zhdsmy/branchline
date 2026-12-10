package ops

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// Reasons a stash cannot be saved, shared by the dialog's live explanation
// and the write worker's last-moment verification so the user hears one
// wording for one cause.
const (
	StashErrUnborn    = "Cannot stash before the first commit."
	StashErrNoChanges = "No local changes to stash."
	StashErrNoTracked = "No tracked local changes to stash."
)

// StashTarget is the identity of one stash entry captured on the UI thread
// when a dialog opens or a direct action starts: its reflog name at that
// moment, its commit and message, the selection occurrence inside its
// (hash, message) group, and the size of that group. A write worker
// re-verifies the group size against the live reflog before touching
// anything, so an entry added, moved or removed while the dialog waited is
// never mistaken for the target and a different entry shifted into the
// target's old reflog position is never applied or deleted in its place.
type StashTarget struct {
	Name       string
	Hash       string
	Message    string
	Selection  git.StashSelection
	GroupCount int
}

// stashGroupCount counts the entries sharing hash and the whitespace-trimmed
// message, the identity group a selection is verified against.
func stashGroupCount(stashes []git.Stash, hash, message string) int {
	hash = strings.TrimSpace(hash)
	message = strings.TrimSpace(message)
	count := 0
	for _, s := range stashes {
		if s.Hash == hash && strings.TrimSpace(s.Message) == message {
			count++
		}
	}
	return count
}

// guardStashSelection is the shared last-moment verification of every stash
// write: the live reflog must be readable, and the target's (hash, message)
// group must still hold exactly as many entries as when the user chose the
// operation. A group that grew or shrank means the reflog moved since the
// capture, and positional resolution could hit the wrong entry.
func guardStashSelection(repo *git.Repo, sel git.StashSelection, expectedGroupCount int) error {
	live, err := repo.Stashes()
	if err != nil {
		return fmt.Errorf("read stash list before operation: %w", err)
	}
	if got := stashGroupCount(live, sel.Hash, sel.Message); got != expectedGroupCount {
		return fmt.Errorf("stash list changed before operation (matching entries: was %d, now %d)", expectedGroupCount, got)
	}
	return nil
}

// StashDropWithGuard deletes exactly the captured entry and nothing when the
// verification fails: no read failure, shift or disappearance deletes any
// stash.
func StashDropWithGuard(repo *git.Repo, sel git.StashSelection, expectedGroupCount int) error {
	if err := guardStashSelection(repo, sel, expectedGroupCount); err != nil {
		return err
	}
	return repo.StashDropEntry(sel)
}

// StashApplyWithGuard applies or pops exactly the captured entry after the
// same verification.
func StashApplyWithGuard(repo *git.Repo, sel git.StashSelection, expectedGroupCount int, opts git.StashApplyOptions) error {
	if err := guardStashSelection(repo, sel, expectedGroupCount); err != nil {
		return err
	}
	return repo.StashApplyEntryWith(sel, opts)
}

// StashSaveWithGuard re-reads the live working tree before pushing because
// the dialog's snapshot answer can be stale by the time the write runs, and
// git stash push exits successfully without creating anything when there is
// nothing to save: a silent empty success must become an error instead.
func StashSaveWithGuard(repo *git.Repo, message string, includeUntracked bool) error {
	live, err := repo.Status()
	if err != nil {
		return err
	}
	if live.Head == "" {
		return fmt.Errorf("%s", StashErrUnborn)
	}
	if includeUntracked {
		if len(live.Staged)+len(live.Unstaged) == 0 {
			return fmt.Errorf("%s", StashErrNoChanges)
		}
	} else if !StashHasTrackedChanges(live) {
		return fmt.Errorf("%s", StashErrNoTracked)
	}
	return repo.StashPushWith(git.StashOptions{Message: message, Untracked: includeUntracked})
}

// StashHasTrackedChanges reports whether the status holds any change to a
// tracked file, staged or not. Untracked and ignored entries do not count.
func StashHasTrackedChanges(st git.Status) bool {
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

// Reasons the Selected files scope of the Save Stash dialog cannot submit,
// shared by the dialog's live explanation and the write worker's last-moment
// verification so the user hears one wording for one cause.
const (
	StashErrSelectFiles   = "Select at least one file to stash."
	StashErrConflicts     = "Cannot stash while files have conflicts."
	stashErrSelectedEmpty = "The selected files have no changes to stash."
)

// StashStatusHasConflicts reports whether the status holds any unmerged
// file. Git cannot write a partial stash while the index has unmerged
// entries at all — even for paths the conflict does not touch — so one
// conflicted file blocks the operation whichever files are chosen.
func StashStatusHasConflicts(st git.Status) bool {
	for _, f := range st.Unstaged {
		if f.Status == 'U' {
			return true
		}
	}
	return false
}

// stashPathsToSave re-reads the live working tree at the last moment before
// a partial stash and keeps only the selected paths that still have changes
// the chosen options would stash: tracked changes always, untracked files
// only when they are included. It returns false when the live repository
// cannot be stashed by these paths at all, and the caller must not push.
func stashPathsToSave(live git.Status, selected []string, includeUntracked bool) ([]string, bool) {
	if live.Head == "" || StashStatusHasConflicts(live) {
		return nil, false
	}
	type change struct {
		status   byte
		origPath string
	}
	changes := map[string]change{}
	for _, f := range live.Staged {
		if f.Status == '!' {
			continue
		}
		if _, ok := changes[f.Path]; !ok {
			changes[f.Path] = change{status: f.Status, origPath: f.OrigPath}
		}
	}
	for _, f := range live.Unstaged {
		if f.Status == '!' || f.Status == 'U' {
			continue
		}
		if _, ok := changes[f.Path]; !ok {
			changes[f.Path] = change{status: f.Status, origPath: f.OrigPath}
		}
	}
	var paths []string
	kept := map[string]bool{}
	for _, path := range selected {
		if kept[path] {
			continue
		}
		c, ok := changes[path]
		if !ok || (c.status == '?' && !includeUntracked) {
			continue
		}
		kept[path] = true
		if c.status == 'R' && c.origPath != "" && c.origPath != path && !kept[c.origPath] {
			kept[c.origPath] = true
			paths = append(paths, c.origPath)
		}
		paths = append(paths, path)
	}
	return paths, true
}

// StashSaveSelectedWithGuard re-reads the live working tree before pushing
// because the dialog's snapshot answer can be stale by the time the write
// runs: the paths the user checked may have been reverted behind the
// dialog's back, and a partial stash of nothing must be an error instead of
// the empty success git would report.
func StashSaveSelectedWithGuard(repo *git.Repo, message string, selected []string, includeUntracked bool) error {
	live, err := repo.Status()
	if err != nil {
		return err
	}
	if live.Head == "" {
		return fmt.Errorf("%s", StashErrUnborn)
	}
	if StashStatusHasConflicts(live) {
		return fmt.Errorf("%s", StashErrConflicts)
	}
	paths, ok := stashPathsToSave(live, selected, includeUntracked)
	if !ok || len(paths) == 0 {
		return fmt.Errorf("%s", stashErrSelectedEmpty)
	}
	return repo.StashPaths(message, paths)
}

// StashDropBatchWithGuard re-verifies every target against the live reflog
// before deleting anything: a read failure or one entry whose (hash,
// message) group changed size since the dialog opened refuses the whole
// batch — deleting some of the entries would lose stashes the user never
// saw confirmed. Only then does one StashDropEntries run, resolving every
// selection against the same live list and deleting from the largest index
// down, so a shifted position deletes the entry the user checked and never
// whatever moved into its captured place.
func StashDropBatchWithGuard(repo *git.Repo, targets []StashTarget) error {
	if len(targets) == 0 {
		return fmt.Errorf("cannot drop stashes: no stash is checked")
	}
	for _, target := range targets {
		if err := guardStashSelection(repo, target.Selection, target.GroupCount); err != nil {
			return err
		}
	}
	selections := make([]git.StashSelection, 0, len(targets))
	for _, target := range targets {
		selections = append(selections, target.Selection)
	}
	return repo.StashDropEntries(selections)
}
