package git

import (
	"fmt"
	"strconv"
	"strings"
)

// LineHistoryCommit is a commit that changed one line range of one file,
// with the patch of exactly that range as git log -L prints it: only the
// hunks overlapping the tracked lines, without the commit's other changes.
// Path is the name the file carried in the commit — the new side of the
// patch — which the walk across a rename changes over the list.
type LineHistoryCommit struct {
	Commit
	Path  string
	Patch string
}

// lineHistoryDefaultLimit caps the walk a caller without a limit asks for.
const lineHistoryDefaultLimit = 200

// LineHistory returns the commits that changed lines start through end of
// path at rev — HEAD when rev is empty — newest first, as git log -L walks
// them: the evolution of exactly those lines, following the file across
// renames, through merges, and past the commits that changed nothing of
// the range. start counts from 1, and end may reach past
// the file's lines only as far as the git of the repository allows. Invalid
// input — a start before line 1, an end before the start, an empty path —
// is refused before git runs.
func (r *Repo) LineHistory(path string, start, end int, rev string, limit int) ([]LineHistoryCommit, error) {
	if start < 1 {
		return nil, fmt.Errorf("line range starts before the first line: %d", start)
	}
	if end < start {
		return nil, fmt.Errorf("line range ends before it starts: %d < %d", end, start)
	}
	if path == "" {
		return nil, fmt.Errorf("missing file")
	}
	if rev == "" {
		rev = "HEAD"
	}
	if limit <= 0 {
		limit = lineHistoryDefaultLimit
	}

	// The prefixes are pinned beside the flags: a repository configuring
	// diff.noprefix or its own src and dst prefixes would rewrite the ---
	// and +++ lines the paths are read from, and log.showSignature or color
	// would corrupt the records. -L cannot share the command line with a
	// pathspec, so the revision is the only positional argument, behind
	// --end-of-options when it starts with a dash.
	args := []string{
		"-c", "diff.noprefix=false",
		"-c", "diff.mnemonicPrefix=false",
		"-c", "diff.srcPrefix=a/",
		"-c", "diff.dstPrefix=b/",
		"log",
		"-L" + strconv.Itoa(start) + "," + strconv.Itoa(end) + ":" + path,
		"--decorate=short",
		"--no-color",
		"--no-ext-diff",
		"--format=%x1e%H%x1f%P%x1f%an%x1f%ae%x1f%at%x1f%D%x1f%s",
		"-n", strconv.Itoa(limit),
	}
	args = withEndOfOptions(args, rev)
	out, err := r.run(slow, args...)
	if err != nil {
		return nil, err
	}
	return parseLineHistory(out)
}

// parseLineHistory parses git log -L with the record separator leading
// every commit: the commit's metadata in the fields of logFormat, then its
// patch of the tracked lines, up to the next record. The metadata up to the
// first line feed is exactly a record of ParseLog's input, which parses it;
// the patch is what follows it, the blank line between them and the blank
// framing of the record dropped. The path is the patch's new side: -L
// follows the file across renames, so it changes over the list. A byte 0x1e
// inside the patch itself — a tracked line carrying it — ends that patch
// early, as it does in every record-separated format here.
func parseLineHistory(out []byte) ([]LineHistoryCommit, error) {
	var commits []LineHistoryCommit
	for _, rec := range strings.Split(string(out), "\x1e") {
		if rec == "" {
			continue
		}
		meta, rest, _ := strings.Cut(rec, "\n")
		parsed := ParseLog([]byte(meta + "\x1e"))
		if len(parsed) != 1 {
			return nil, fmt.Errorf("git log -L: unparseable record %q", firstLine(meta))
		}
		patch := trimBlankLines(rest)
		if patch != "" && !strings.HasPrefix(patch, "diff --git ") {
			return nil, fmt.Errorf("git log -L: record of %s carries no diff: %q", parsed[0].Hash, firstLine(patch))
		}
		commits = append(commits, LineHistoryCommit{
			Commit: parsed[0],
			Path:   lineHistoryPath(patch),
			Patch:  patch,
		})
	}
	return commits, nil
}

// trimBlankLines drops the empty lines framing s — none of its lines of one
// or more spaces, which are context lines of the patch and stay.
func trimBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// lineHistoryPath reads the new-side path of a patch: the +++ line, minus
// its marker and the b/ prefix the command's pinned configuration guarantees,
// unquoted when git C-quoted it. A patch of a deletion names /dev/null and
// has no new path.
func lineHistoryPath(patch string) string {
	i := strings.Index(patch, "\n+++ ")
	if i < 0 {
		return ""
	}
	rest := patch[i+len("\n+++ "):]
	end := strings.IndexByte(rest, '\n')
	if end >= 0 {
		rest = rest[:end]
	}
	// A path holding a space is followed by a tab that delimits it, and one
	// holding a tab or newline is C-quoted instead, so a raw tab never is
	// part of the path.
	if tab := strings.IndexByte(rest, '\t'); tab >= 0 {
		rest = rest[:tab]
	}
	rest = strings.TrimSuffix(rest, "\r")
	if rest == "/dev/null" {
		return ""
	}
	if uq, err := strconv.Unquote(rest); err == nil {
		rest = uq
	}
	return strings.TrimPrefix(rest, "b/")
}
