package ops

import (
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// PullDialogBranches is the branch choice of one remote: the remote-tracking
// branches captured when the dialog opened, without the remote prefix and
// without the remote's HEAD symbolic reference, in the order the snapshot
// listed them.
func PullDialogBranches(remoteRefs []git.Branch, remote string) []string {
	var names []string
	seen := map[string]bool{}
	for _, rb := range remoteRefs {
		if rb.Remote != remote {
			continue
		}
		short := strings.TrimPrefix(rb.Name, rb.Remote+"/")
		if short == "" || short == "HEAD" || seen[short] {
			continue
		}
		seen[short] = true
		names = append(names, short)
	}
	return names
}

// PullDialogBranchDefault picks the branch the choice starts on: the current
// branch's upstream branch when it is on this remote and the choice lists
// it, else the branch sharing the current branch's name, else the first.
func PullDialogBranchDefault(branches []string, upRemote, upBranch, remote, into string) string {
	if upRemote == remote && upBranch != "" && slices.Contains(branches, upBranch) {
		return upBranch
	}
	if into != "" && slices.Contains(branches, into) {
		return into
	}
	if len(branches) > 0 {
		return branches[0]
	}
	return ""
}
