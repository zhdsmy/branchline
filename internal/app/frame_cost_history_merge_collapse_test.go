//go:build !race

package app

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// frameCostImportForce feeds a fast-import stream that rewinds refs/heads/main
// between each side commit and its merge commit so no temporary side branch
// ref remains on the fixture.
func frameCostImportForce(t *testing.T, repo *gitRepoFixture, stream string) {
	t.Helper()
	cmd := exec.Command("git", "fast-import", "--quiet", "--force")
	cmd.Dir = repo.Path()
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Stdin = strings.NewReader(stream)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import --force: %v\n%s", err, out)
	}
}

// frameCostHistoryHalfMergeRepo builds a 100-commit repository on main: one
// root commit, 49 pairs of (side commit, two-parent merge commit), and one
// plain tip commit ("entry 100"). Selecting the tip commit keeps the detail
// pane identical to the matching linear fixture while ~half of the remaining
// rows in view are merges.
func frameCostHistoryHalfMergeRepo(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	var b strings.Builder
	writeCommit := func(mark int, msg string, from int, merge int, body string) {
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\n", mark)
		fmt.Fprintf(&b, "author Branchline Test <test@branchline.local> %d +0000\n", 1700000000+mark)
		fmt.Fprintf(&b, "committer Branchline Test <test@branchline.local> %d +0000\n", 1700000000+mark)
		fmt.Fprintf(&b, "data %d\n%s\n", len(msg), msg)
		if from > 0 {
			fmt.Fprintf(&b, "from :%d\n", from)
		}
		if merge > 0 {
			fmt.Fprintf(&b, "merge :%d\n", merge)
		}
		fmt.Fprintf(&b, "M 100644 inline f.txt\ndata %d\n%s", len(body), body)
	}
	writeCommit(1, "entry 001", 0, 0, "v1\n")
	prevMain := 1
	nextMark := 2
	for k := 1; k <= 49; k++ {
		sideMark := nextMark
		mergeMark := nextMark + 1
		nextMark += 2
		writeCommit(sideMark, fmt.Sprintf("side  %03d", k), prevMain, 0, fmt.Sprintf("s%d\n", k))
		writeCommit(mergeMark, fmt.Sprintf("merge %03d", k), prevMain, sideMark, fmt.Sprintf("m%d\n", k))
		prevMain = mergeMark
	}
	writeCommit(nextMark, "entry 100", prevMain, 0, "top\n")
	frameCostImportForce(t, repo, b.String())
	return repo
}

// frameCostHistoryLinearSameShape builds a 100-commit linear repository with
// matching commit count, author, timestamp cadence, subject length and top
// commit diff.
func frameCostHistoryLinearSameShape(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	frameCostStream(t, repo, 100, func(i int) [][2]string {
		body := fmt.Sprintf("v%d\n", i)
		if i == 100 {
			body = "top\n"
		}
		return [][2]string{{"f.txt", body}}
	}, func(i int) string {
		return fmt.Sprintf("entry %03d", i)
	})
	return repo
}

// countVisibleMergeButtons counts the Collapse/Expand Merge buttons currently
// mounted in the virtual list's viewport.
func countVisibleMergeButtons(h *testHarness) (collapseCount, expandCount int) {
	for _, n := range h.ui.AccessAll() {
		if n.Role != ui.RoleButton {
			continue
		}
		if strings.HasPrefix(n.Name, "Collapse Merge ") {
			collapseCount++
		} else if strings.HasPrefix(n.Name, "Expand Merge ") {
			expandCount++
		}
	}
	return collapseCount, expandCount
}

// History rows with merges must stay cheap per frame compared with an equal
// linear history: the merge row's collapse button caches its labels, key and
// hidden-count text instead of formatting strings on every frame.
func TestFrameCostHistoryMergeRows(t *testing.T) {
	linearRepo := frameCostHistoryLinearSameShape(t, "hist-mc-linear")
	linearTip := strings.TrimSpace(linearRepo.Git("rev-parse", "HEAD"))
	hLinear := newTestApp(t)
	openHistoryPage(t, hLinear, linearRepo.StoreRepo())
	hLinear.drain()
	clickCommitRow(t, hLinear, linearTip, "entry 100")
	hLinear.drain()
	linearSpec := frameCostMeasure(t, hLinear)
	linFirst, linLast := hLinear.app.historyView.list.Visible()
	linVisible := linLast - linFirst + 1

	mergeRepo := frameCostHistoryHalfMergeRepo(t, "hist-mc-half")
	mergeTip := strings.TrimSpace(mergeRepo.Git("rev-parse", "HEAD"))
	hMerge := newTestApp(t)
	openHistoryPage(t, hMerge, mergeRepo.StoreRepo())
	hMerge.drain()
	if got := len(hMerge.app.session.Snapshot().Commits); got != 100 {
		t.Fatalf("fixture: merge repo commits = %d, want 100", got)
	}
	clickCommitRow(t, hMerge, mergeTip, "entry 100")
	hMerge.drain()
	expandedSpec := frameCostMeasure(t, hMerge)
	expFirst, expLast := hMerge.app.historyView.list.Visible()
	expVisible := expLast - expFirst + 1
	expCollapseBtns, expExpandBtns := countVisibleMergeButtons(hMerge)
	if expCollapseBtns == 0 || expExpandBtns != 0 {
		t.Fatalf("fixture: expanded merge buttons = %d collapse / %d expand", expCollapseBtns, expExpandBtns)
	}

	// Collapse the top 6 visible merges through their real buttons while the
	// tip commit stays selected, so the viewport carries multiple collapsed
	// merges rendering "+1" alongside expanded merges without altering the
	// detail pane.
	snap := hMerge.app.session.Snapshot()
	collapsed := 0
	for _, cm := range snap.Commits {
		if len(cm.Parents) <= 1 {
			continue
		}
		if collapsed >= 6 {
			break
		}
		mustClick(t, hMerge, collapseMergeButtonLabel(cm.Hash))
		hMerge.ui.Frame()
		collapsed++
	}
	hMerge.drain()
	if hMerge.app.historyView.sel != mergeTip {
		t.Fatalf("fixture: collapsing merges moved selection to %q, want %q", hMerge.app.historyView.sel, mergeTip)
	}
	collapsedSpec := frameCostMeasure(t, hMerge)
	colFirst, colLast := hMerge.app.historyView.list.Visible()
	colVisible := colLast - colFirst + 1
	colCollapseBtns, colExpandBtns := countVisibleMergeButtons(hMerge)
	if colExpandBtns < 6 {
		t.Fatalf("fixture: collapsed Expand Merge buttons = %d, want at least 6", colExpandBtns)
	}

	expDelta := expandedSpec.allocs - linearSpec.allocs
	expPerMerge := expDelta / float64(expCollapseBtns)
	colBtns := colCollapseBtns + colExpandBtns
	colDelta := collapsedSpec.allocs - linearSpec.allocs
	colPerMerge := colDelta / float64(colBtns)

	t.Logf("HistoryMergeRows | linear (%d vis) %.0f allocs %d B %.2f ms | expanded (%d vis, %d merges) %.0f allocs %d B %.2f ms (delta %.1f, %.2f/merge) | collapsed-mix (%d vis, %d+%d merges) %.0f allocs %d B %.2f ms (delta %.1f, %.2f/merge)",
		linVisible, linearSpec.allocs, linearSpec.bytes, linearSpec.ms,
		expVisible, expCollapseBtns, expandedSpec.allocs, expandedSpec.bytes, expandedSpec.ms, expDelta, expPerMerge,
		colVisible, colCollapseBtns, colExpandBtns, collapsedSpec.allocs, collapsedSpec.bytes, collapsedSpec.ms, colDelta, colPerMerge)

	if linearSpec.gitCmds != 0 || expandedSpec.gitCmds != 0 || collapsedSpec.gitCmds != 0 {
		t.Fatalf("frames ran git commands: linear=%d expanded=%d collapsed=%d",
			linearSpec.gitCmds, expandedSpec.gitCmds, collapsedSpec.gitCmds)
	}
	// Each visible merge row renders a ButtonBase + icon box (2 allocs/merge
	// steady-state with cached labels, constant key and cached "+N" text).
	// Allow +4 allocs of frame headroom above 2/merge while still failing if
	// per-frame string formatting regresses on either expanded or collapsed
	// merge rows.
	maxExpDelta := float64(expCollapseBtns)*2 + 4
	if expDelta > maxExpDelta {
		t.Fatalf("expanded merge rows delta = %.0f allocs/frame (%.2f/merge for %d merges), want <= %.0f",
			expDelta, expPerMerge, expCollapseBtns, maxExpDelta)
	}
	maxColDelta := float64(colBtns)*2 + 5
	if colDelta > maxColDelta {
		t.Fatalf("collapsed-mix merge rows delta = %.0f allocs/frame (%.2f/merge for %d merges), want <= %.0f",
			colDelta, colPerMerge, colBtns, maxColDelta)
	}
}
