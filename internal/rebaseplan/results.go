package rebaseplan

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/ops"
)

// Result is one commit the rebase leaves behind: the fold
// chain it comes from, newest first across the list the preview shows. hash
// and short are the chain head's, title its subject — or the first line of
// the message draft when the chain carries one — folded counts the squash
// and fixup rows of the chain, and reworded and edit mark the head's own
// action.
type Result struct {
	Hash     string
	Short    string
	Title    string
	Folded   int
	Reworded bool
	Edit     bool
}

// Results compiles the plan rows into the commits the
// rebase produces, newest first as every list of the form shows them. Every
// fold chain is one result commit: its squash and fixup rows fold in and its
// drop rows — inside the chain or beside it — never appear. The chains come
// from the caller so the one scan the derived cache already paid serves the
// fold count of every chain: a chain runs contiguously from its parent to
// its tail, because a drop row neither starts a chain nor breaks one.
func Results(rows []*Row, chains []FoldChain, drafts map[string]string) []Result {
	results := make([]Result, 0, len(chains))
	for i := len(chains) - 1; i >= 0; i-- {
		chain := chains[i]
		parent := rows[chain.Parent]
		folded := 0
		for j := chain.Parent + 1; j <= chain.Tail; j++ {
			switch rows[j].Action {
			case "Squash", "Fixup":
				folded++
			}
		}
		title := parent.Subject
		if parent.Action == "Reword" || (len(chain.Squash) > 0 && parent.Action != "Edit") {
			if draft, ok := drafts[parent.Hash]; ok {
				first, _, _ := strings.Cut(draft, "\n")
				title = strings.TrimRight(first, "\r")
			}
		}
		results = append(results, Result{
			Hash:     parent.Hash,
			Short:    ops.IrShort(parent.Hash),
			Title:    title,
			Folded:   folded,
			Reworded: parent.Action == "Reword",
			Edit:     parent.Action == "Edit",
		})
	}
	return results
}

// ResultSummary is the one-line account of the rebase's
// outcome: the commit count, singular as it comes down to one, with the
// folded and dropped tallies the plan carries — each named only when it is
// not zero.
func ResultSummary(results []Result, drops int) string {
	folded := 0
	for _, r := range results {
		folded += r.Folded
	}
	n := len(results)
	commits := "commits"
	if n == 1 {
		commits = "commit"
	}
	var extras []string
	if folded > 0 {
		extras = append(extras, fmt.Sprintf("%d folded", folded))
	}
	if drops > 0 {
		extras = append(extras, fmt.Sprintf("%d dropped", drops))
	}
	if len(extras) == 0 {
		return fmt.Sprintf("After the rebase: %d %s.", n, commits)
	}
	return fmt.Sprintf("After the rebase: %d %s (%s).", n, commits, strings.Join(extras, ", "))
}
