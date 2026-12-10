package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/ops"
)

const (
	irResultRowHeight     float32 = 22
	irResultRowGap        float32 = 2
	irResultListMaxHeight float32 = 132
)

// interactiveRebaseResult is one commit the rebase leaves behind: the fold
// chain it comes from, newest first across the list the preview shows. hash
// and short are the chain head's, title its subject — or the first line of
// the message draft when the chain carries one — folded counts the squash
// and fixup rows of the chain, and reworded and edit mark the head's own
// action.
type interactiveRebaseResult struct {
	hash     string
	short    string
	title    string
	folded   int
	reworded bool
	edit     bool
}

// interactiveRebaseResults compiles the plan rows into the commits the
// rebase produces, newest first as every list of the form shows them. Every
// fold chain is one result commit: its squash and fixup rows fold in and its
// drop rows — inside the chain or beside it — never appear. The chains come
// from the caller so the one scan the derived cache already paid serves the
// fold count of every chain: a chain runs contiguously from its parent to
// its tail, because a drop row neither starts a chain nor breaks one.
func interactiveRebaseResults(rows []*interactiveRebaseRow, chains []interactiveRebaseFoldChain, drafts map[string]string) []interactiveRebaseResult {
	results := make([]interactiveRebaseResult, 0, len(chains))
	for i := len(chains) - 1; i >= 0; i-- {
		chain := chains[i]
		parent := rows[chain.parent]
		folded := 0
		for j := chain.parent + 1; j <= chain.tail; j++ {
			switch rows[j].action {
			case "Squash", "Fixup":
				folded++
			}
		}
		title := parent.subject
		if parent.action == "Reword" || (len(chain.squash) > 0 && parent.action != "Edit") {
			if draft, ok := drafts[parent.hash]; ok {
				first, _, _ := strings.Cut(draft, "\n")
				title = strings.TrimRight(first, "\r")
			}
		}
		results = append(results, interactiveRebaseResult{
			hash:     parent.hash,
			short:    ops.IrShort(parent.hash),
			title:    title,
			folded:   folded,
			reworded: parent.action == "Reword",
			edit:     parent.action == "Edit",
		})
	}
	return results
}

// interactiveRebaseResultSummary is the one-line account of the rebase's
// outcome: the commit count, singular as it comes down to one, with the
// folded and dropped tallies the plan carries — each named only when it is
// not zero.
func interactiveRebaseResultSummary(results []interactiveRebaseResult, drops int) string {
	folded := 0
	for _, r := range results {
		folded += r.folded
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

// interactiveRebaseResultSection renders the rebase result preview below
// the plan list: the summary line with the Show Result toggle beside it —
// collapsed every time the form opens, never a saved setting — and, while
// expanded, the result commits newest first in a short list that scrolls
// past a few rows. A plan still loading, unreadable or invalid renders
// neither: nothing the form could show then is the outcome of a rebase the
// user can start.
func (a *app) interactiveRebaseResultSection(c *ui.Context, p palette, st *interactiveRebaseUIState, derived *irDerivedCache) {
	if st.loading || st.readErr != nil || derived.problem != "" {
		return
	}
	results := derived.results
	summary := interactiveRebaseResultSummary(results, derived.drops)
	ui.Row(c.Key("ir-result-summary")).FillWidth().Gap(8).AlignItems(ui.Center).
		Role(ui.RoleStatus).Label("Rebase Result").
		Children(func() {
			ui.Text(c, summary).FontSize(12).TextColor(p.muted).SingleLine()
			toggle := "Show Result"
			if st.resultExpanded {
				toggle = "Hide Result"
			}
			if ui.Button(c.Key("ir-result-toggle"), toggle).Label(toggle).FontSize(11).Padding(2, 6).Shrink(0).Clicked() {
				st.resultExpanded = !st.resultExpanded
			}
		})
	if !st.resultExpanded {
		return
	}
	st.resultList.Key = func(row int) any { return results[row].hash }
	st.resultList.Label = func(row int) string { return "Rebase result " + results[row].short + " " + results[row].title }
	ui.List(c.Key("ir-result-scroll"), &st.resultList, len(results)).
		Label("Rebase Result Commits").
		Height(interactiveRebaseListHeight(len(results), irResultRowHeight, irResultRowGap, irResultListMaxHeight)).
		Gap(irResultRowGap).FillWidth().
		Rows(func(r ui.ListRow) {
			a.interactiveRebaseResultRow(r.Context, p, results[r.Index])
		})
}

// interactiveRebaseResultRow renders one commit of the rebase result list:
// the chain head's short hash in monospace, the title it will carry —
// single-line, ellipsized — and the marks the chain earns, reworded, stops
// for edit and the folded count, in that order.
func (a *app) interactiveRebaseResultRow(c *ui.Context, p palette, result interactiveRebaseResult) {
	var marks []string
	if result.reworded {
		marks = append(marks, "Reworded")
	}
	if result.edit {
		marks = append(marks, "Stops for edit")
	}
	if result.folded > 0 {
		marks = append(marks, fmt.Sprintf("+%d folded", result.folded))
	}
	ui.Row(c.Key("ir-result-row-" + result.hash)).Height(irResultRowHeight).FillWidth().Gap(8).AlignItems(ui.Center).PaddingX(4).Children(func() {
		ui.Text(c, result.short).Font("monospace").FontSize(11).TextColor(p.muted).Width(56).Shrink(0).SingleLine()
		ui.Text(c, result.title).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		if len(marks) > 0 {
			ui.Text(c, strings.Join(marks, " ")).FontSize(11).TextColor(p.muted).SingleLine().Shrink(0)
		}
	})
}
