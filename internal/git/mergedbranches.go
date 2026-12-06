package git

import (
	"fmt"
	"strings"
)

// MergedBranch is one local branch merged into a target branch: its short
// name and the commit it points at.
type MergedBranch struct {
	Name string
	Hash string
}

// mergedBranchesFormat is the --format of the for-each-ref scan
// MergedBranches parses: the full reference name and the object name,
// separated by the same unit separator the reference scans use.
const mergedBranchesFormat = "%(refname)%1f%(objectname)"

// MergedBranches lists the local branches merged into the target branch
// into — every commit refs/heads/<name> reaches is an ancestor of the
// target — with the commit each points at, the target itself included. It
// is a read only: the repository never changes for it.
//
// The answer comes from one git for-each-ref --merged scan, but that scan
// reports nothing for a target that does not exist exactly as it reports
// nothing when no branch is merged, so the target is verified first: a
// missing branch — or an unborn repository, where no branch exists — is an
// error, never a silent empty list. Callers deleting branches on the answer
// can then refuse to act when the question cannot be answered.
func (r *Repo) MergedBranches(into string) ([]MergedBranch, error) {
	into = strings.TrimSpace(into)
	if into == "" {
		return nil, fmt.Errorf("listing merged branches needs a target branch")
	}
	// show-ref, not rev-parse: rev-parse resolves revision suffixes too, so
	// refs/heads/main~1 would pass verification as a revspec even though no
	// branch of that name exists. show-ref matches exact refs only.
	target := "refs/heads/" + into
	if _, err := r.run(quick, "show-ref", "--verify", "--quiet", target); err != nil {
		return nil, fmt.Errorf("verify branch %s: %w", into, err)
	}
	out, err := r.run(quick, "for-each-ref", "--merged="+target, "--format="+mergedBranchesFormat, "refs/heads")
	if err != nil {
		return nil, fmt.Errorf("scan branches merged into %s: %w", into, err)
	}
	var list []MergedBranch
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, fieldSep, 2)
		if len(f) != 2 || !strings.HasPrefix(f[0], "refs/heads/") {
			continue
		}
		list = append(list, MergedBranch{
			Name: strings.TrimPrefix(f[0], "refs/heads/"),
			Hash: f[1],
		})
	}
	return list, nil
}
