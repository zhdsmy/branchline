package git

import (
	"bytes"
	"strconv"
	"strings"
)

// quickPathSearchMax is how many files QuickPathSearch walks the history of
// at most. Git answers a walk of exact paths from the changed-path Bloom
// filters of the commit-graph; 64 of them still take well under a second
// on a history of 200,000 commits.
const quickPathSearchMax = 64

// QuickPathSearch is the fast first answer of a file search: the commits
// that changed one of the files in the index whose path matches the search
// — the files as they are named now. It lists them with ls-files, giving it
// the very pathspecs Search gives git log, and walks the history of exactly
// those paths from the same starting points and up to the same limit. A
// walk of exact paths can skip most commits through the commit-graph's
// changed-path Bloom filters; the pattern of the full search makes git diff
// every commit's tree.
//
// The answer is a part of Search's: it leaves out the commits that changed
// only a deleted file, a file under the name it had before a rename, or a
// file that exists only on another branch. It is nil, with nothing to
// report, when there is no quick answer: o is no file search or asks for a
// later page, or no file or more than quickPathSearchMax files of the index
// match. A repository without an index — a bare one — fails ls-files; that
// error, like any other, is returned for the caller to ignore, since Search
// reports the failures that matter.
func (r *Repo) QuickPathSearch(o SearchOptions) ([]Commit, error) {
	q := strings.TrimSpace(o.Query)
	if o.Field != SearchPath || q == "" || o.Skip > 0 {
		return nil, nil
	}
	out, err := r.run(quick, append([]string{"ls-files", "-z", "--"}, pathSearchSpecs(q, o.MatchCase, o.Paths)...)...)
	if err != nil {
		return nil, err
	}
	var files []string
	for name := range bytes.SplitSeq(out, []byte{0}) {
		// An unmerged file is listed once per conflict stage, one entry
		// after the other: the index is sorted by path.
		if len(name) == 0 || (len(files) > 0 && files[len(files)-1] == string(name)) {
			continue
		}
		if len(files) == quickPathSearchMax {
			return nil, nil
		}
		files = append(files, string(name))
	}
	if len(files) == 0 {
		return nil, nil
	}
	args := []string{"log", "--topo-order", "--decorate=short", "--format=" + logFormat, "-n", strconv.Itoa(o.limit())}
	// Every command without a glob pathspec runs with --literal-pathspecs,
	// so the file names go to git exactly as ls-files printed them.
	args = append(append(appendSearchRevs(args, o.Revs), "--"), files...)
	out, err = r.run(slow, args...)
	if err != nil {
		return nil, err
	}
	return ParseLog(out), nil
}
