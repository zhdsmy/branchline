package rebaseplan

import (
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/ops"
)

// ActionNames are the actions one row of the interactive rebase plan can
// take, in the order the choice list offers them.
var ActionNames = []string{"Pick", "Reword", "Edit", "Squash", "Fixup", "Drop"}

// ActionDisplay capitalizes the backend's lowercase action for the choice
// list, or returns it unchanged when it already is one of them.
func ActionDisplay(action string) string {
	for _, name := range ActionNames {
		if strings.EqualFold(name, action) {
			return name
		}
	}
	return action
}

// Row is one commit of the plan as the form edits it. It is
// a heap object the choice control binds to directly, so changing an action
// or moving rows around can never write the plan of another commit: the row
// travels with its hash wherever the order puts it, and every mutation —
// action, move up, move down — resolves its target by the full hash in the
// current order, never by a slice index or a captured position.
type Row struct {
	Hash    string
	Subject string
	Author  string
	Action  string
}

// MoveRow moves the row of hash one step in direction dir —
// +1 toward the top of the form, which is later in the execution order, -1
// toward the bottom, which is earlier — and reports whether rows really
// changed places: a move off either end of the plan swaps nothing, so it
// invalidates nothing either. The row is found by its full hash in the
// current order: a move and a second move of the same frame both act on where
// the commit actually is, never on a captured position.
func MoveRow(rows []*Row, hash string, dir int) bool {
	idx := -1
	for i, row := range rows {
		if row.Hash == hash {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	to := idx + dir
	if to < 0 || to >= len(rows) {
		return false
	}
	rows[idx], rows[to] = rows[to], rows[idx]
	return true
}

// MoveRowAfter applies one drag drop to the execution
// order: the row of hash moves so it executes right after the row of after —
// the display row below the insertion line — and the empty after, the line
// past the bottom row, makes it the oldest commit of the replay. It reports
// whether rows really changed places: a drop right after where the row
// already executes, or onto the empty target of a row already oldest, swaps
// nothing, so it invalidates nothing either. Both rows are found by their
// full hash in the current order; a hash that is missing — or the dragged
// row's own — is no position at all.
func MoveRowAfter(rows []*Row, hash, after string) bool {
	from := -1
	for i, row := range rows {
		if row.Hash == hash {
			from = i
			break
		}
	}
	if from < 0 {
		return false
	}
	if after == "" {
		if from == 0 {
			return false
		}
		moved := rows[from]
		copy(rows[1:from+1], rows[:from])
		rows[0] = moved
		return true
	}
	if after == hash {
		return false
	}
	j := -1
	for i, row := range rows {
		if row.Hash == after {
			j = i
			break
		}
	}
	if j < 0 {
		return false
	}
	// Compute the landing position before mutating: removing the dragged row
	// first, its target shifts one toward the front when the row came from
	// before it.
	moved := rows[from]
	rest := make([]*Row, 0, len(rows)-1)
	rest = append(rest, rows[:from]...)
	rest = append(rest, rows[from+1:]...)
	jj := j
	if from < j {
		jj--
	}
	if jj+1 == from {
		// The row already executes right after its target.
		return false
	}
	out := slices.Insert(rest, jj+1, moved)
	copy(rows, out)
	return true
}

// Problem reports the one plan defect the form refuses
// to start with: a squash or fixup on the oldest kept commit, which has no
// previous commit to fold into. The backend refuses the same plan, but the
// form catches it before any write starts so the user fixes the draft
// instead of reading a backend error; the fold choice is a property of the
// whole plan — reordering moves the boundary — so it is a validation error
// with the start button disabled, not a disabled option.
func Problem(rows []*Row) string {
	kept := false
	for _, row := range rows {
		switch row.Action {
		case "Squash":
			if !kept {
				return "The oldest kept commit cannot be squashed: it has no previous commit to fold into."
			}
		case "Fixup":
			if !kept {
				return "The oldest kept commit cannot be a fixup: it has no previous commit to fold into."
			}
		}
		if row.Action != "Drop" {
			kept = true
		}
	}
	return ""
}

// BackupRefPreview names the backup ref the rebase would write, exactly as
// the backend composes it: refs/backup/<branch>-<short head> with the slashes
// of the branch name turned to dashes, so the preview the user confirms is
// the ref they can look up afterwards.
func BackupRefPreview(branch, head string) string {
	name := strings.TrimSpace(branch)
	name = strings.ReplaceAll(name, "/", "-")
	if name == "" {
		name = "HEAD"
	}
	return "refs/backup/" + name + "-" + ops.IrShort(head)
}
