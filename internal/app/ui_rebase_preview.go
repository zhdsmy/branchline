package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/rebaseplan"
)

const (
	irResultRowHeight     float32 = 22
	irResultRowGap        float32 = 2
	irResultListMaxHeight float32 = 132
)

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
	summary := rebaseplan.ResultSummary(results, derived.drops)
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
	st.resultList.Key = func(row int) any { return results[row].Hash }
	st.resultList.Label = func(row int) string { return "Rebase result " + results[row].Short + " " + results[row].Title }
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
func (a *app) interactiveRebaseResultRow(c *ui.Context, p palette, result rebaseplan.Result) {
	var marks []string
	if result.Reworded {
		marks = append(marks, "Reworded")
	}
	if result.Edit {
		marks = append(marks, "Stops for edit")
	}
	if result.Folded > 0 {
		marks = append(marks, fmt.Sprintf("+%d folded", result.Folded))
	}
	ui.Row(c.Key("ir-result-row-" + result.Hash)).Height(irResultRowHeight).FillWidth().Gap(8).AlignItems(ui.Center).PaddingX(4).Children(func() {
		ui.Text(c, result.Short).Font("monospace").FontSize(11).TextColor(p.muted).Width(56).Shrink(0).SingleLine()
		ui.Text(c, result.Title).FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
		if len(marks) > 0 {
			ui.Text(c, strings.Join(marks, " ")).FontSize(11).TextColor(p.muted).SingleLine().Shrink(0)
		}
	})
}
