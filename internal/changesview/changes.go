package changesview

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// statusSignature identifies the working tree and index contents that
// can change file rows or diffs. HEAD movement matters for amend prefill and
// staged diffs, so it is part of the signature too.
func statusSignature(st git.Status) string {
	var b strings.Builder
	b.WriteString(st.Head)
	for _, f := range st.Unstaged {
		fmt.Fprintf(&b, "\x00U%c\x00%s\x00%s\x00%s", f.Status, f.Path, f.OrigPath, f.Conflict)
	}
	for _, f := range st.Staged {
		fmt.Fprintf(&b, "\x00S%c\x00%s\x00%s", f.Status, f.Path, f.OrigPath)
	}
	return b.String()
}

// DisplayName is the label of a file row: the path, or old → new for a
// rename.
func DisplayName(f git.FileChange) string {
	if f.OrigPath != "" && f.OrigPath != f.Path {
		return f.OrigPath + " → " + f.Path
	}
	return f.Path
}

// CommitPlan is everything one commit needs, captured on the UI thread at
// the moment the commit starts: the draft, the amend choice with the HEAD
// it targets, the signing and hook options, the Push After Commit
// preference, and whether an operation was in progress. Nothing of it is
// read again while git runs or afterwards, so editing the box or the
// settings mid-commit never leaks into the commit in flight — or into a
// commit the user retried from a warning dialog.
type CommitPlan struct {
	Message      string
	Amend        bool
	AmendHead    string
	Options      git.CommitOptions
	PushAfter    bool
	PushTargets  map[string][32]byte
	WarningIndex [32]byte
	// Operation is the Status.State of the capture: a merge, rebase,
	// cherry-pick or revert in progress. The staged files of such a state
	// come from the operation's own commits, so the commit resolving it is
	// never scanned for large files.
	Operation string
}

// UnstageBulkPaths lists the paths a bulk unstage of files passes to Git.
// A staged rename moves back only when its source path is unstaged with
// it, as the per-row Unstage button already does.
func UnstageBulkPaths(files []git.FileChange) []string {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
		if f.Status == 'R' && f.OrigPath != "" && f.OrigPath != f.Path {
			paths = append(paths, f.OrigPath)
		}
	}
	return paths
}

// FolderFiles returns the files of the section the derivation was
// built from — cache.unstaged or cache.staged — that sit under FolderPath
// and that the cache's normalized filter keeps. The folder prefix carries
// its trailing slash so src/app never matches src/application. Entries the
// unmerged status marks 'U' stay out in every section: the unstaged scan
// starts from the whole unstaged list, which holds them, while the section
// the folder row belongs to never does, so a folder action must not stage
// or discard a conflicted file. The scan runs only on demand, when a
// folder button is clicked or a menu item chosen: computing it for every
// folder row of every frame would cost what the tree's derivation saves.
func FolderFiles(files []git.FileChange, filter, folderPath string) []git.FileChange {
	prefix := folderPath + "/"
	var out []git.FileChange
	for _, f := range files {
		if !strings.HasPrefix(f.Path, prefix) {
			continue
		}
		if f.Status == 'U' {
			continue
		}
		if MatchesFilter(f, filter) {
			out = append(out, f)
		}
	}
	return out
}

// DiscardConfirmMessage composes the body of the discard confirmation modal.
// Untracked files ('?' and ignored '!') are counted apart from tracked ones
// because discarding deletes them outright instead of reverting content, and
// every number gets correct English singular or plural.
func DiscardConfirmMessage(targets []git.FileChange) string {
	if len(targets) == 0 {
		return ""
	}
	untracked := 0
	for _, f := range targets {
		if f.Status == '?' || f.Status == '!' {
			untracked++
		}
	}
	tracked := len(targets) - untracked
	noun := func(n int) string {
		if n == 1 {
			return "file"
		}
		return "files"
	}
	switch {
	case tracked > 0 && untracked > 0:
		return fmt.Sprintf("Unstaged changes in %d %s will be lost, and %d untracked %s will be permanently deleted.",
			tracked, noun(tracked), untracked, noun(untracked))
	case untracked > 0:
		return fmt.Sprintf("%d untracked %s will be permanently deleted.", untracked, noun(untracked))
	default:
		return fmt.Sprintf("Unstaged changes in %d %s will be permanently lost.", tracked, noun(tracked))
	}
}
