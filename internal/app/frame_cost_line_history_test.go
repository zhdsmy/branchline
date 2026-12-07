//go:build !race

package app

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// frameCostLineHistoryRepo builds commits commits of f.txt in one
// fast-import stream, every one rewriting the rangeWidth lines starting at
// line 5, so the line history of that range lists every commit and each
// one's patch covers the width. The working tree is dirtied so the file
// lists in Local Changes.
func frameCostLineHistoryRepo(t *testing.T, name string, commits, rangeWidth int) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	total := rangeWidth + 10
	frameCostStream(t, repo, commits, func(i int) [][2]string {
		var b strings.Builder
		for j := 1; j <= total; j++ {
			if j >= 5 && j < 5+rangeWidth {
				fmt.Fprintf(&b, "version%d line %d\n", i, j)
			} else {
				fmt.Fprintf(&b, "line %d\n", j)
			}
		}
		return [][2]string{{"f.txt", b.String()}}
	}, func(i int) string {
		return fmt.Sprintf("lines-change %d", i)
	})
	// fast-import updates refs without the index; reset it so the working
	// tree modification reads as an unstaged change.
	repo.Git("reset")
	repo.WriteFile("f.txt", repo.Git("show", "HEAD:f.txt")+"dirty\n")
	return repo
}

// The Line History commit list and its diff panel: frames over 20 commits
// with 20-line patches must cost no more per frame than over 200 commits
// with 2000-line ones, and no frame may run a Git command.
func TestFrameCostLineHistory(t *testing.T) {
	small, large := frameCostPair(t, "LineHistory", func(t *testing.T, scale string) *testHarness {
		commits, width := 20, 20
		if scale == "large" {
			commits, width = 200, 2000
		}
		repo := frameCostLineHistoryRepo(t, "linehist-"+scale, commits, width)

		h := openChangesHarness(t, repo)
		chooseFileMenuItem(t, h, "Unstaged f.txt", "Blame…")
		h.drain()
		// The range spans the whole width: rows past the virtual list's
		// window cannot be clicked, so shift-End extends the choice from
		// line 5 to the end of the file — the width plus the unchanging
		// tail, whose lines never enter the patches.
		if err := h.ui.Click("Blame Line 5"); err != nil {
			t.Fatalf("click Blame Line 5: %v", err)
		}
		h.ui.Frame()
		h.ui.Key(ui.Shift, ui.KeyEnd)
		h.ui.Frame()
		// Line 5 scrolled out of the list's window when End moved the view:
		// right-click the last row — it is chosen, so the menu acts on the
		// whole range.
		last := width + 10
		if err := h.ui.RightClick("Blame Line " + strconv.Itoa(last)); err != nil {
			t.Fatalf("right-click Blame Line %d: %v", last, err)
		}
		h.ui.Frame()
		if err := h.ui.ChooseMenuItem("Show History of Lines 5–" + strconv.Itoa(width+10)); err != nil {
			t.Fatalf("choose the range history item: %v; menu=%q", err, h.ui.Menu())
		}
		h.drain()

		st := h.app.fileInspectorUI()
		if len(st.lines.commits) != commits {
			t.Fatalf("fixture: line history commits = %d, want %d", len(st.lines.commits), commits)
		}
		// The newest commit is auto-selected: its patch rewrites every line
		// of the range, so the diff panel holds the width in insertions.
		if d := &st.diff; d.state == nil || d.added < width {
			t.Fatalf("fixture: diff state = %+v added=%d, want at least the %d range lines", d.err, d.added, width)
		}
		return h
	})
	frameCostAssert(t, "LineHistory", small, large)
}
