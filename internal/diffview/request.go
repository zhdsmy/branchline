package diffview

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// Kind identifies which Git diff source a Request loads.
type Kind uint8

const (
	// KindNone is the zero request, which loads nothing.
	KindNone Kind = iota
	// KindCommitFile compares one file in a commit against its first parent
	// (or against the empty tree for a root commit).
	KindCommitFile
	// KindUnstaged compares one unstaged working-tree file against the index
	// (or against /dev/null for untracked and ignored files).
	KindUnstaged
	// KindStaged compares one staged file in the index against HEAD.
	KindStaged
	// KindRangeFile compares one file between two arbitrary commits: Commit
	// is the newer side of the range (the target of git diff <base> <target>)
	// and Base the older one.
	KindRangeFile
	// KindWorktreeFile compares one file in Commit against the working tree,
	// as git diff <commit> -- <file>, with untracked files read as new.
	KindWorktreeFile
	// KindLineHistory is no comparison at all: the patch text is already
	// known — git log -L printed it when the line history was read — and the
	// load only parses Patch without running git.
	KindLineHistory
)

// Request describes one file diff to load asynchronously via session.Read.
// Callers build it on the UI thread with plain value types so background
// workers never read live UI state.
type Request struct {
	Kind   Kind
	Commit git.Commit
	File   git.FileChange
	// Base is the hash of the older commit of a range comparison, read only
	// for KindRangeFile: the patch runs git diff <Base> <Commit.Hash>.
	Base string
	// Revision optionally disambiguates reloads (for example, a status or
	// snapshot version) so Load refreshes even when the same file path remains
	// selected after a working-tree or index mutation.
	Revision string
	// IgnoreSpace asks for a diff that ignores whitespace changes, as git
	// diff -w. Load copies the session's current choice into every request on
	// the UI thread so the background worker reads no live state.
	IgnoreSpace bool
	// EntireFile asks for a diff covering the whole file rather than only the
	// changes and their context, copied from the session's choice as
	// IgnoreSpace is.
	EntireFile bool
	// ContextLines is how many unchanged lines show around a change, as git
	// diff -U; it applies where EntireFile does not cover them all. Load
	// copies it from the session's choice as IgnoreSpace.
	ContextLines int
	// Patch is the patch text of a KindLineHistory request: the patch of
	// the tracked lines one commit of the line history made, read ahead of
	// time by git log -L. It is part of the request key: the same commit of
	// the same file patches differently for another range.
	Patch string
}

// CommitFileRequest asks for the diff of one file in commit against the
// commit's first parent.
func CommitFileRequest(commit git.Commit, file git.FileChange) Request {
	return Request{
		Kind:   KindCommitFile,
		Commit: commit,
		File:   file,
	}
}

// UnstagedRequest asks for the unstaged diff of file, its working-tree
// copy against the index. revision tells successive snapshots apart.
func UnstagedRequest(file git.FileChange, revision string) Request {
	file.Staged = false
	return Request{
		Kind:     KindUnstaged,
		File:     file,
		Revision: revision,
	}
}

// StagedRequest asks for the staged diff of file, its index copy against
// HEAD. revision tells successive snapshots apart.
func StagedRequest(file git.FileChange, revision string) Request {
	file.Staged = true
	return Request{
		Kind:     KindStaged,
		File:     file,
		Revision: revision,
	}
}

// RangeFileRequest asks for the diff of one file between the commits
// base and target, as git diff <base> <target> -- <file>. Only the commits'
// hashes are carried: range diffs never diff against the parents.
func RangeFileRequest(base, target git.Commit, file git.FileChange) Request {
	return Request{
		Kind:   KindRangeFile,
		Commit: target,
		Base:   base.Hash,
		File:   file,
	}
}

// WorktreeFileRequest asks for the diff of one file between commit and
// the working tree, as git diff <commit> -- <file>. revision distinguishes
// the working-tree reads of successive snapshots, so a refresh reloads even
// when the same file stays selected.
func WorktreeFileRequest(commit git.Commit, file git.FileChange, revision string) Request {
	return Request{
		Kind:     KindWorktreeFile,
		Commit:   commit,
		File:     file,
		Revision: revision,
	}
}

// Valid reports whether the request names everything its kind needs to
// load.
func (r Request) Valid() bool {
	if r.Kind == KindNone || r.File.Path == "" {
		return false
	}
	switch r.Kind {
	case KindCommitFile, KindWorktreeFile:
		if r.Commit.Hash == "" {
			return false
		}
	case KindRangeFile:
		if r.Commit.Hash == "" || r.Base == "" {
			return false
		}
	case KindLineHistory:
		// The patch may be empty: git log -L lists a merge commit whose
		// resolution touched the tracked lines without printing a patch for
		// it, and the panel then shows its empty state.
		if r.Commit.Hash == "" {
			return false
		}
	}
	return true
}

// Key identifies the request: two requests with the same key load the
// same diff.
func (r Request) Key() string {
	parent := ""
	if len(r.Commit.Parents) > 0 {
		parent = r.Commit.Parents[0]
	}
	return strconv.Itoa(int(r.Kind)) + "\x00" +
		r.Commit.Hash + "\x00" +
		parent + "\x00" +
		r.Base + "\x00" +
		r.File.Path + "\x00" +
		r.File.OrigPath + "\x00" +
		string([]byte{r.File.Status}) + "\x00" +
		strconv.FormatBool(r.File.Staged) + "\x00" +
		r.Revision + "\x00" +
		strconv.FormatBool(r.IgnoreSpace) + "\x00" +
		strconv.FormatBool(r.EntireFile) + "\x00" +
		strconv.Itoa(r.ContextLines) + "\x00" +
		r.Patch
}

// Title is the file label of the diff header: the path, or old → new for
// a rename.
func (r Request) Title() string {
	if r.File.OrigPath != "" && r.File.OrigPath != r.File.Path {
		return r.File.OrigPath + " → " + r.File.Path
	}
	return r.File.Path
}

// Badge is the source label of the diff header: the commit, the range,
// or the staged or unstaged side.
func (r Request) Badge() string {
	switch r.Kind {
	case KindCommitFile, KindLineHistory:
		return r.Commit.Short()
	case KindRangeFile:
		return ShortHash(r.Base) + "…" + r.Commit.Short()
	case KindWorktreeFile:
		return r.Commit.Short() + "…Local"
	case KindUnstaged:
		return "Unstaged"
	case KindStaged:
		return "Staged"
	default:
		return ""
	}
}

// ShortHash shortens a full hash the way git.Commit.Short does, for the
// base commit a range request carries as a plain string.
func ShortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

// HasBinaryMarker reports whether raw patch text shows a binary diff: a
// Binary files line or a GIT binary patch.
func HasBinaryMarker(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch" {
			return true
		}
	}
	return false
}

// The diff header's compactness levels, richest first: the change
// statistics hide before the single row gives way to two, where the toolbar
// choices move under the title so every control keeps its room. The title
// shrinks and ellipsizes on its own at every level.
const (
	HeaderFull = iota
	HeaderNoStats
	HeaderCompact
)

// HeaderLevelFor picks the richest level whose fixed content fits
// avail DIPs of header content width. controls is the width the controls
// always take in one row; statsExtra and badgeExtra are the width the
// statistics and the badge add when they render, each including the row
// gap they bring. The level depends only on avail and the content, so a
// width that stays put keeps the same layout frame after frame.
func HeaderLevelFor(avail, controls, statsExtra, badgeExtra float32) int {
	if avail <= 0 {
		return HeaderFull
	}
	const slack = 2
	if avail >= controls+statsExtra+badgeExtra+slack {
		return HeaderFull
	}
	if avail >= controls+badgeExtra+slack {
		return HeaderNoStats
	}
	return HeaderCompact
}

// FormatBytes formats a byte count as B, or as KB or MB with one decimal.
func FormatBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
