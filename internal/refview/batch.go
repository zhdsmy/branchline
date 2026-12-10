package refview

import (
	"errors"
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// BatchRow is one row of the batch dialogs as it was captured when the
// dialog opened, on the UI thread: the selection key the row came from, the
// name the dialog lists, the commit the reference pointed at then — the
// peeled commit for tags — and for remote branches the remote and branch
// names the deletion sends. The worker re-verifies the repository against
// every row before pushing or deleting anything.
type BatchRow struct {
	Key     PickKey
	Name    string
	hash    string
	remote  string
	branch  string
	Checked bool
}

// BatchRows captures the dialog rows of refs in the order given, every
// one checked: the name, the commit the reference points at now, and for
// remote branches the remote and branch parts. The branch part is the name
// past its whole remote: a remote whose own name holds a slash, team/x,
// would otherwise see its branches misread as x/… of the truncated team.
func BatchRows(refs []git.Branch) []BatchRow {
	rows := make([]BatchRow, 0, len(refs))
	for _, rb := range refs {
		branch := strings.TrimPrefix(rb.Name, rb.Remote+"/")
		rows = append(rows, BatchRow{
			Key:     RemoteBranchPickKey(rb.FullName),
			Name:    rb.Name,
			hash:    rb.Hash,
			remote:  rb.Remote,
			branch:  branch,
			Checked: true,
		})
	}
	return rows
}

// BatchTagRows captures the dialog rows of tags in the order given: the
// name and the object the tag peels to now — the commit of a commit tag,
// however deeply nested, or the blob or tree a non-commit tag names — which
// is what the push and delete workers re-verify.
func BatchTagRows(tags []git.Tag) []BatchRow {
	rows := make([]BatchRow, 0, len(tags))
	for _, tag := range tags {
		rows = append(rows, BatchRow{
			Key:     TagPickKey(tag.Name),
			Name:    tag.Name,
			hash:    tag.Hash,
			Checked: true,
		})
	}
	return rows
}

// BatchCheckedCount is how many dialog rows are still checked.
func BatchCheckedCount(rows []BatchRow) int {
	n := 0
	for _, r := range rows {
		if r.Checked {
			n++
		}
	}
	return n
}

// BatchChecked returns the rows still checked, so the submit never reads
// an unchecked one.
func BatchChecked(rows []BatchRow) []BatchRow {
	var out []BatchRow
	for _, r := range rows {
		if r.Checked {
			out = append(out, r)
		}
	}
	return out
}

// BatchDeleteRemoteBranches re-verifies every checked remote branch before
// deleting anything: its tracking reference must still exist and still point
// at the commit the dialog captured. Any check failing refuses the whole
// batch without touching the server — deleting some of the branches would
// lose commits the user never saw listed. The verification is exactly what
// the per-branch delete then re-checks on its own, so a branch moving
// between the two still cannot be deleted: the lease on the verified commit
// keeps every branch someone moved on the server.
func BatchDeleteRemoteBranches(repo *git.Repo, rows []BatchRow) error {
	if len(rows) == 0 {
		return fmt.Errorf("cannot delete remote branches: no branch is checked")
	}
	for _, r := range rows {
		fullRef := "refs/remotes/" + r.remote + "/" + r.branch
		gotOID, err := repo.PathHash(fullRef + "^{commit}")
		if err != nil || gotOID != r.hash {
			return fmt.Errorf("cannot delete remote branches: %s/%s changed after the dialog opened; review the repository and try again", r.remote, r.branch)
		}
	}
	var errs []error
	for _, r := range rows {
		if err := ops.DeleteRemoteBranchWithGuard(repo, r.remote, r.branch, r.hash); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// BatchVerifyTagCommits re-reads every checked tag with the same
// for-each-ref fields the snapshot captured Tag.Hash from, and refuses the
// whole batch — without pushing or deleting anything — when one no longer
// matches what the dialog captured. The comparison takes the peeled object
// when there is one and the reference's own object otherwise, exactly the
// capture's rule: the two readings agree whatever the running git's
// peel depth is, while rev-parse ^{commit} or ^{} answer by rules of
// their own — the commit-only one never matches a tag of a blob or tree
// at all, and the fully peeling one diverges from the capture for a tag
// of a tag on a git whose %(*objectname) peels one level. One command
// reads the whole batch: over SSH every command is a round trip. prefix
// is the operation's refusal lead, such as cannot push tags.
func BatchVerifyTagCommits(repo *git.Repo, prefix string, rows []BatchRow) error {
	if len(rows) == 0 {
		return fmt.Errorf("%s: no tag is checked", prefix)
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.Name)
	}
	objects, err := repo.TagObjectIDs(names)
	if err != nil {
		return fmt.Errorf("%s: reading the tags failed; review the repository and try again: %w", prefix, err)
	}
	for _, r := range rows {
		object, ok := objects[r.Name]
		if !ok || object.Shown() != r.hash {
			return fmt.Errorf("%s: %s changed after the dialog opened; review the repository and try again", prefix, r.Name)
		}
	}
	return nil
}
