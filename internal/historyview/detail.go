package historyview

import (
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// DetailResult is the background-worker payload of one commit-detail
// read: the full commit metadata and the files it changes.
type DetailResult struct {
	Detail git.CommitDetail
	Files  []git.FileChange
	// UntrackedFrom is the index the untracked files of a stash start at in
	// files; it is len(files) for a commit or a stash without untracked
	// files.
	UntrackedFrom int
}

// DetailFileIndex finds the row of f in the detail's file list:
// its path and status, falling back to the path alone. A path can appear
// twice in a stash's list — deleted among the tracked changes and added
// among the untracked files — so the status joins the match first.
func DetailFileIndex(files []git.FileChange, f git.FileChange) int {
	for i, other := range files {
		if other.Path == f.Path && other.Status == f.Status {
			return i
		}
	}
	for i, other := range files {
		if other.Path == f.Path {
			return i
		}
	}
	return -1
}

// CommitInfo is the multi-line text Copy Commit Info puts on the clipboard:
// the full hash, the author with their email, the author time formatted to
// the minute — an empty line for a commit without one — and, separated by a
// blank line, the subject.
func CommitInfo(cm git.Commit) string {
	when := ""
	if !cm.Date.IsZero() {
		when = cm.Date.Format("2006-01-02 15:04")
	}
	return strings.Join([]string{cm.Hash, cm.Author + " <" + cm.AuthorEmail + ">", when, "", cm.Subject}, "\n")
}
