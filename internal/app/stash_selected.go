package app

import (
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// stashFileEntry is one row of the Save Stash dialog's Selected files list:
// a file with uncommitted changes, keyed by its path. A staged rename keeps
// its original path so the stash can take both halves.
type stashFileEntry struct {
	path     string
	origPath string
	status   byte
}

// stashSelectedFiles builds the file list of the Save Stash dialog's
// Selected files scope from one status: every staged or unstaged change to
// a tracked file, plus the untracked files when they are included. Ignored
// files never enter the list — git stash never touches them. A file changed
// both staged and unstaged appears once, under the staged entry, whose
// rename carries the original path the stash needs.
func stashSelectedFiles(st git.Status, includeUntracked bool) []stashFileEntry {
	var files []stashFileEntry
	seen := map[string]bool{}
	add := func(f git.FileChange) {
		if seen[f.Path] {
			return
		}
		seen[f.Path] = true
		files = append(files, stashFileEntry{path: f.Path, origPath: f.OrigPath, status: f.Status})
	}
	for _, f := range st.Staged {
		if f.Status == '!' {
			continue
		}
		add(f)
	}
	for _, f := range st.Unstaged {
		if f.Status == '!' || (f.Status == '?' && !includeUntracked) {
			continue
		}
		add(f)
	}
	return files
}

// stashFilePaths returns the path arguments one entry contributes to the
// stash: its path, and for a rename the original path as well, because
// stashing the new path alone would leave the old path's deletion behind
// in the index.
func stashFilePaths(e stashFileEntry) []string {
	if e.status == 'R' && e.origPath != "" && e.origPath != e.path {
		return []string{e.origPath, e.path}
	}
	return []string{e.path}
}

// stashSaveSelectedProblem explains why the Selected files scope cannot
// submit right now, or "" when it can: a repository before its first
// commit, a conflicted working tree, or no file checked. It reads the
// loaded snapshot only; the write worker re-checks the live repository
// before pushing.
func stashSaveSelectedProblem(st git.Status, files []stashFileEntry, checked map[string]bool) string {
	if st.Head == "" {
		return ops.StashErrUnborn
	}
	if ops.StashStatusHasConflicts(st) {
		return ops.StashErrConflicts
	}
	for _, f := range files {
		if checked[f.path] {
			return ""
		}
	}
	return ops.StashErrSelectFiles
}

// stashSaveReconcile drops the check marks of files no longer in the list,
// so a file whose changes were reverted while the dialog was open cannot be
// stashed, and one reappearing afterwards starts unchecked. Files new to
// the list are simply absent from the map, which reads as unchecked.
func stashSaveReconcile(files []stashFileEntry, checked map[string]bool) {
	for path := range checked {
		present := false
		for _, f := range files {
			if f.path == path {
				present = true
				break
			}
		}
		if !present {
			delete(checked, path)
		}
	}
}

// stashSaveSubmitPaths collects the paths the dialog's check marks cover,
// in the list's order, expanding renames to both of their paths.
func stashSaveSubmitPaths(files []stashFileEntry, checked map[string]bool) []string {
	var paths []string
	for _, f := range files {
		if checked[f.path] {
			paths = append(paths, stashFilePaths(f)...)
		}
	}
	return paths
}

// stashSaveAllChecked marks every file of the list checked: the starting
// point of the Selected files scope chosen from the sidebar.
func stashSaveAllChecked(files []stashFileEntry, checked map[string]bool) {
	for path := range checked {
		delete(checked, path)
	}
	for _, f := range files {
		checked[f.path] = true
	}
}

// stashScopeAll and stashScopeSelected are the values of the dialog's
// saveScope: stashing the whole working tree, or only the checked files.
const (
	stashScopeAll      = 0
	stashScopeSelected = 1
)
