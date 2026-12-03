package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// navRowsContent renders rows numbered from 1, replacing the rows edited
// names with an edited variant, so a diff of it shows one change per edited
// row. Rows are far enough apart in the fixtures that each change is its own
// hunk however wide the context is.
func navRowsContent(n int, edited map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if e, ok := edited[i]; ok {
			fmt.Fprintf(&b, "%s\n", e)
		} else {
			fmt.Fprintf(&b, "row %02d\n", i)
		}
	}
	return b.String()
}

// writeNavRowsFixture commits the rows file and rewrites the edited rows,
// leaving an unstaged modification with one change per edited row.
func writeNavRowsFixture(t *testing.T, repo *gitRepoFixture, path string, n int, editRows ...int) {
	t.Helper()
	edited := map[int]string{}
	for _, r := range editRows {
		edited[r] = fmt.Sprintf("row %02d edited", r)
	}
	repo.CommitFile(path, navRowsContent(n, nil), "base rows")
	repo.WriteFile(path, navRowsContent(n, edited))
}

// diffNavCounter returns the access entry of the diff header's change
// counter, labeled Current Change with the "k / N" count as its value.
func diffNavCounter(h *testHarness) (ui.AccessInfo, bool) {
	return h.ui.Access("Current Change")
}

// requireDiffNavCounter asserts the counter shows exactly the count want.
func requireDiffNavCounter(t *testing.T, h *testHarness, want string) {
	t.Helper()
	counter, ok := diffNavCounter(h)
	if !ok {
		t.Fatalf("Current Change counter missing; texts=%q", h.ui.Texts())
	}
	if counter.Value != want {
		t.Fatalf("change counter = %q, want %q", counter.Value, want)
	}
}

// requireNoDiffNav asserts neither the navigation buttons nor the counter
// are in the accessibility tree.
func requireNoDiffNav(t *testing.T, h *testHarness) {
	t.Helper()
	for _, a := range h.ui.AccessAll() {
		switch a.Name {
		case "Previous Change", "Next Change", "Current Change":
			t.Fatalf("diff navigation %q present although no textual diff with changes is shown; texts=%q", a.Name, h.ui.Texts())
		}
	}
}

// diffNavButton returns the access entry of one navigation button.
func diffNavButton(t *testing.T, h *testHarness, name string) ui.AccessInfo {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("%s missing from the diff header; texts=%q", name, h.ui.Texts())
	}
	return btn
}

// requireDiffNavButton asserts the navigation button's disabled state and
// its tooltip, which is the accessibility description.
func requireDiffNavButton(t *testing.T, h *testHarness, name string, disabled bool, description string) {
	t.Helper()
	btn := diffNavButton(t, h, name)
	if btn.Disabled != disabled {
		t.Fatalf("%s disabled = %v, want %v (entry %+v)", name, btn.Disabled, disabled, btn)
	}
	if btn.Description != description {
		t.Fatalf("%s description = %q, want %q", name, btn.Description, description)
	}
}

// clickDiffLine clicks the text of one diff line, placing the caret of its
// side there, as a user reading the diff does. newOnly picks the new side's
// node where both sides show the line, as in diffAccessNode.
func clickDiffLine(t *testing.T, h *testHarness, role ui.Role, text string, newOnly bool) {
	t.Helper()
	node := diffAccessNode(t, h, role, text, newOnly)
	h.ui.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()
}

// openNavRowsDiff opens the unstaged diff of the rows fixture in the Local
// Changes page.
func openNavRowsDiff(t *testing.T, name, path string, n int, editRows ...int) (*gitRepoFixture, *testHarness) {
	t.Helper()
	repo := newGitRepo(t, name)
	writeNavRowsFixture(t, repo, path, n, editRows...)
	h := openChangesHarness(t, repo)
	mustClick(t, h, "Unstaged "+path)
	h.drain()
	return repo, h
}

// The header's navigation walks the changes of a two-change file in both
// directions: the count reads "– / 2" before the first change with Previous
// disabled, next steps to "1 / 2" and "2 / 2" where Next disables, and
// previous steps back. Neither end wraps around. The count follows the diff
// rather than the clicks: switching files and back, and toggling Show Entire
// File off and on, each reload the diff with the caret at its start.
func TestDiffNavNextPrevStepping(t *testing.T) {
	repo := newGitRepo(t, "diffnav-step")
	writeNavRowsFixture(t, repo, "rows.txt", 40, 10, 30)
	writeNavRowsFixture(t, repo, "other.txt", 20, 10)

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Unstaged rows.txt")
	h.drain()

	requireDiffNavCounter(t, h, "– / 2")
	requireDiffNavButton(t, h, "Previous Change", true, "No previous change")
	requireDiffNavButton(t, h, "Next Change", false, "Go to the next change (⌘F8)")

	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")
	// The jump leaves the caret inside the first change, and stepping back
	// off it would land before the first change, where no target is: the
	// navigation is a walk of the changes, so Previous disables instead.
	requireDiffNavButton(t, h, "Previous Change", true, "No previous change")
	requireDiffNavButton(t, h, "Next Change", false, "Go to the next change (⌘F8)")

	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "2 / 2")
	requireDiffNavButton(t, h, "Previous Change", false, "Go to the previous change (⇧⌘F8)")
	requireDiffNavButton(t, h, "Next Change", true, "No next change")

	// Neither end wraps around: the disabled button cannot be clicked
	// further, and Previous Change steps back one change at a time.
	mustClick(t, h, "Previous Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")
	requireDiffNavButton(t, h, "Next Change", false, "Go to the next change (⌘F8)")

	// Switching files reloads the diff: its own count of changes shows,
	// with the caret back at the start.
	mustClick(t, h, "Unstaged other.txt")
	h.drain()
	requireDiffNavCounter(t, h, "– / 1")
	mustClick(t, h, "Unstaged rows.txt")
	h.drain()
	requireDiffNavCounter(t, h, "– / 2")

	// Show Entire File is on for a fresh install; turning it off reloads
	// the diff as git's patch, and the same two changes walk the same way.
	mustClick(t, h, "Show Entire File")
	h.drain()
	requireDiffNavCounter(t, h, "– / 2")
	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")
	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "2 / 2")
	requireDiffNavButton(t, h, "Next Change", true, "No next change")
	mustClick(t, h, "Previous Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")

	// Back on, the diff reloads again with the caret at its start.
	mustClick(t, h, "Show Entire File")
	h.drain()
	requireDiffNavCounter(t, h, "– / 2")
}

// The count follows the caret, not the navigation: clicking a line between
// two changes counts the change just passed, and Previous Change goes back
// to that change rather than one further.
func TestDiffNavPrevBetweenHunks(t *testing.T) {
	_, h := openNavRowsDiff(t, "diffnav-between", "rows.txt", 30, 5, 15, 25)

	st := h.app.changesView.diff.state
	if st == nil {
		t.Fatal("diff state missing")
	}
	if hunks := st.Hunks(); len(hunks) != 3 {
		t.Fatalf("fixture hunks = %+v, want 3 changes", hunks)
	}

	// Row 20 lies between the second and the third change: the second
	// change is the one just passed, so the count reads "2 / 3".
	clickDiffLine(t, h, ui.RoleText, "row 20", true)
	requireDiffNavCounter(t, h, "2 / 3")
	if _, inside := st.CurrentHunk(); inside {
		t.Fatal("row 20 should not be inside a change")
	}

	// Previous Change goes back to the change just passed — the second one,
	// starting at row 15 — not one further back to the first.
	mustClick(t, h, "Previous Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "2 / 3")
	i, inside := st.CurrentHunk()
	if i != 1 || !inside {
		t.Fatalf("caret hunk after Previous Change = (%d, inside %v), want inside the second change (1, true)", i, inside)
	}
	if got := st.CursorPos().Line; got != 14 {
		t.Fatalf("caret line after Previous Change = %d, want 14 (the second change's first line, row 15)", got)
	}
}

// In the split view the navigation follows the side the user last clicked:
// after clicking a line of the old side ahead of a change, Next Change jumps
// to that change in the old side's lines, which differ from the new side's
// once an insertion shifts them, and Previous Change steps back the same way.
func TestDiffNavSplitUsesClickedSide(t *testing.T) {
	repo := newGitRepo(t, "diffnav-split")
	// Replacing row 5 with an edited row and an inserted one makes the first
	// change both remove and add lines, and shifts the new side's line
	// numbers by one below it; the modification at row 18 is the second
	// change, whose new-side line is not the old one's.
	var base, edited strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&base, "row %02d\n", i)
		switch i {
		case 5:
			fmt.Fprintf(&edited, "row 05 edited\ninserted line\n")
		case 18:
			fmt.Fprintf(&edited, "row 18 edited\n")
		default:
			fmt.Fprintf(&edited, "row %02d\n", i)
		}
	}
	repo.CommitFile("rows.txt", base.String(), "base rows")
	repo.WriteFile("rows.txt", edited.String())

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Unstaged rows.txt")
	h.drain()

	st := h.app.changesView.diff.state
	if st == nil {
		t.Fatal("diff state missing")
	}
	hunks := st.Hunks()
	if len(hunks) != 2 {
		t.Fatalf("fixture hunks = %+v, want 2 changes", hunks)
	}
	if hunks[1].OldStart == hunks[1].NewStart {
		t.Fatalf("fixture wrong: the insertion did not shift the second change's lines (%+v)", hunks[1])
	}

	// The deletion of the replaced row 5 exists only on the old side, ahead
	// of the second change: clicking it gives the old side the keyboard, and
	// the count and both buttons read it as inside the first change.
	clickDiffLine(t, h, ui.RoleDeletion, "row 05", false)
	if got := st.ActiveSide(); got != editor.DiffOld {
		t.Fatalf("active side after clicking the deletion = %v, want the old side (%v)", got, editor.DiffOld)
	}
	if got, want := st.CursorPos().Line, hunks[0].OldStart; got != want {
		t.Fatalf("caret line after clicking the deletion = %d, want the first change's old start %d", got, want)
	}
	requireDiffNavCounter(t, h, "1 / 2")
	requireDiffNavButton(t, h, "Next Change", false, "Go to the next change (⌘F8)")

	// Next Change jumps in the old side's lines: the second change starts
	// at the old line of row 18, not the new side's shifted line.
	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "2 / 2")
	if got := st.ActiveSide(); got != editor.DiffOld {
		t.Fatalf("active side after Next Change = %v, want the old side (%v)", got, editor.DiffOld)
	}
	if got, want := st.CursorPos().Line, hunks[1].OldStart; got != want {
		t.Fatalf("caret line after Next Change = %d, want the old side's hunk start %d (the new side's is %d)", got, want, hunks[1].NewStart)
	}

	// Previous Change steps back the same way, to the first change's start
	// in the old side's lines.
	requireDiffNavButton(t, h, "Previous Change", false, "Go to the previous change (⇧⌘F8)")
	mustClick(t, h, "Previous Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")
	if got := st.ActiveSide(); got != editor.DiffOld {
		t.Fatalf("active side after Previous Change = %v, want the old side (%v)", got, editor.DiffOld)
	}
	if got, want := st.CursorPos().Line, hunks[0].OldStart; got != want {
		t.Fatalf("caret line after Previous Change = %d, want the first change's old start %d", got, want)
	}
}

// With the keyboard on the diff — where clicking a navigation button leaves
// it — ⌘F8 steps to the next change and ⇧⌘F8 back, mygo's own bindings.
func TestDiffNavKeyboardNextHunk(t *testing.T) {
	_, h := openNavRowsDiff(t, "diffnav-keys", "rows.txt", 40, 10, 30)

	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")

	h.ui.Key(ui.Cmd, ui.KeyF8)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "2 / 2")

	h.ui.Key(ui.Cmd|ui.Shift, ui.KeyF8)
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")
}

// The navigation shows only for a textual diff with changes on display: not
// while the diff is still reading, not for an image diff, and not for a diff
// without content changes. The toolbar the group belongs to still shows in
// each case — the navigation alone is absent, taking no room.
func TestDiffNavHiddenStates(t *testing.T) {
	t.Run("loading", func(t *testing.T) {
		repo := newGitRepo(t, "diffnav-loading")
		writeNavRowsFixture(t, repo, "rows.txt", 40, 10, 30)

		h := openChangesHarness(t, repo)
		h.queue.PauseWorkers()
		mustClick(t, h, "Unstaged rows.txt")
		worker := h.queue.WaitWorker(t)
		h.queue.ResumeWorkers()
		h.ui.Frame()
		if !h.ui.HasText("Loading diff…") {
			t.Fatalf("loading placeholder missing; texts=%q", h.ui.Texts())
		}
		requireNoDiffNav(t, h)
		h.queue.ReleaseWorker(worker)
		h.drain()
		requireDiffNavCounter(t, h, "– / 2")
	})

	t.Run("image diff", func(t *testing.T) {
		repo := newGitRepo(t, "diffnav-image")
		commitImageFile(t, repo, "logo.png", pngImageBytes(t, 32, 32, diffImgRed), "add logo")
		writeImageFile(t, repo, "logo.png", pngImageBytes(t, 32, 32, diffImgBlue))

		h := openChangesHarness(t, repo)
		mustClick(t, h, "Unstaged logo.png")
		h.drain()
		requireNoDiffNav(t, h)
	})

	t.Run("no content changes", func(t *testing.T) {
		repo := newGitRepo(t, "diffnav-nochange")
		repo.CommitFile("script.sh", "#!/bin/sh\necho hi\n", "add script")
		if err := os.Chmod(filepath.Join(repo.Path(), "script.sh"), 0o755); err != nil {
			t.Fatalf("chmod script.sh: %v", err)
		}

		h := openChangesHarness(t, repo)
		mustClick(t, h, "Unstaged script.sh")
		h.drain()
		if !h.ui.HasText("File mode changed") {
			t.Fatalf("mode-change placeholder missing; texts=%q", h.ui.Texts())
		}
		requireNoDiffNav(t, h)
	})
}

// The navigation walks changes however the diff was opened: a commit's file
// on the History page, and a file of a two-commit comparison.
func TestDiffNavHistoryAndCompareEntries(t *testing.T) {
	build := func(t *testing.T, name string) (*gitRepoFixture, string, string) {
		t.Helper()
		repo := newGitRepo(t, name)
		c1 := repo.CommitFile("rows.txt", navRowsContent(40, nil), "base rows")
		c2 := repo.CommitFile("rows.txt", navRowsContent(40, map[int]string{10: "row 10 edited", 30: "row 30 edited"}), "edit rows")
		return repo, c1, c2
	}

	t.Run("history commit file", func(t *testing.T) {
		repo, _, c2 := build(t, "diffnav-history")

		h := newTestApp(t)
		openHistoryPage(t, h, repo.StoreRepo())
		clickCommitRow(t, h, c2, "edit rows")
		h.drain()
		mustClick(t, h, fileRowLabel("rows.txt"))
		h.drain()

		requireDiffNavCounter(t, h, "– / 2")
		mustClick(t, h, "Next Change")
		h.ui.Frame()
		requireDiffNavCounter(t, h, "1 / 2")
	})

	t.Run("compare two commits", func(t *testing.T) {
		repo, c1, c2 := build(t, "diffnav-compare")

		h := newTestApp(t)
		openHistoryPage(t, h, repo.StoreRepo())
		selectComparePair(t, h, c2, "edit rows", c1, "base rows")
		h.drain()

		if hv := &h.app.historyView; hv.mode != historyCompare {
			t.Fatalf("mode = %d, want historyCompare", hv.mode)
		}
		requireDiffNavCounter(t, h, "– / 2")
		mustClick(t, h, "Next Change")
		h.ui.Frame()
		requireDiffNavCounter(t, h, "1 / 2")
	})
}

// The counter's box is wide enough for every count the walk shows, whatever
// the total's digits: before the first change (the dash) and as the count
// steps up to the total the text is never cut to an ellipsis, and neither
// the counter's box width nor the buttons' positions move as the count
// changes. The width is measured from the widest count the total can show —
// digits of 8 for the count's places, or the dash, whichever renders wider —
// so measuring "N / N" cuts the dash and counts like 10 in 11, and measuring
// the count of the moment moves the buttons. The probe's Truncated reads the
// cut of the counter text inside it, so two frames per count read the cut
// that count's layout made.
func TestDiffNavCounterWidthFitsAllCounts(t *testing.T) {
	for _, total := range []int{1, 7, 11} {
		t.Run(fmt.Sprintf("total %d", total), func(t *testing.T) {
			p := paletteForTheme(nil)
			d := &diffPanel{}
			count := 0
			truncated := false
			tt := ui.NewTester(func(c *ui.Context) {
				probe := ui.Box(c.Key("probe"))
				probe.Children(func() {
					d.diffNavGroup(c, p, diffNavPosition{count: count, total: total, prevTarget: 0, nextTarget: 0})
				})
				truncated = probe.Truncated()
			}, 400, 60)

			var wantBoxW float32
			var wantPrev, wantNext ui.Rect
			for count = 0; count <= total; count++ {
				k := count
				tt.Frame()
				tt.Frame()
				text := diffNavCounterText(diffNavPosition{count: k, total: total})
				if truncated {
					t.Errorf("total %d: the count %q is cut to an ellipsis", total, text)
				}
				prev, okPrev := tt.AccessByRole(ui.RoleButton, "Previous Change")
				next, okNext := tt.AccessByRole(ui.RoleButton, "Next Change")
				if !okPrev || !okNext {
					t.Fatalf("total %d: navigation buttons missing (previous %v, next %v); texts=%q", total, okPrev, okNext, tt.Texts())
				}
				if _, ok := tt.Access("Current Change"); !ok {
					t.Fatalf("total %d: the counter is missing; texts=%q", total, tt.Texts())
				}
				boxW := next.Bounds.X - prev.Bounds.X - diffToolbarIconBtnWidth - 2*diffToolbarGroupGap
				if k == 0 {
					wantBoxW, wantPrev, wantNext = boxW, prev.Bounds, next.Bounds
					continue
				}
				if boxW != wantBoxW {
					t.Errorf("total %d: at %q the counter's box is %.4f wide, want the unchanged %.4f", total, text, boxW, wantBoxW)
				}
				if prev.Bounds != wantPrev {
					t.Errorf("total %d: at %q Previous Change moved to %+v, want the unchanged %+v", total, text, prev.Bounds, wantPrev)
				}
				if next.Bounds != wantNext {
					t.Errorf("total %d: at %q Next Change moved to %+v, want the unchanged %+v", total, text, next.Bounds, wantNext)
				}
			}
		})
	}
}

// At the minimum window width every diff header control, the navigation
// group included, stays inside the header and no two controls overlap.
func TestDiffNavHeaderControlsFitAtMinWidth(t *testing.T) {
	_, h := openNavRowsDiff(t, "diffnav-minwidth", "rows.txt", 40, 10, 30)

	navControlNames := []string{
		"Previous Change", "Next Change", "Current Change",
		"Show Entire File", "Decrease Context Lines", "Increase Context Lines", "Wrap Lines",
		"Ignore Whitespace", "Split", "Unified",
	}

	// assertFit requires every control of the diff header — the navigation
	// group included — inside the header's bounds, with visible area, and
	// no two controls of one row overlapping.
	assertFit := func(width int) {
		t.Helper()
		header := diffHeaderBounds(t, h)
		if right := header.X + header.W; right > float32(width)+0.5 {
			t.Fatalf("at %d points the diff header's right edge %.2f passes the window", width, right)
		}
		var controls []ui.AccessInfo
		for _, name := range navControlNames {
			control, ok := h.ui.Access(name)
			if !ok {
				t.Fatalf("%s missing at %d points; texts=%q", name, width, h.ui.Texts())
			}
			b := control.Bounds
			if b.W <= 0 || b.H <= 0 {
				t.Fatalf("%s has no visible area at %d points: %+v", name, width, b)
			}
			if b.X < header.X-0.5 || b.X+b.W > header.X+header.W+0.5 {
				t.Fatalf("%s horizontal bounds [%.2f, %.2f] outside the diff header [%.2f, %.2f] at %d points",
					name, b.X, b.X+b.W, header.X, header.X+header.W, width)
			}
			if b.Y < header.Y-0.5 || b.Y+b.H > header.Y+header.H+0.5 {
				t.Fatalf("%s vertical bounds [%.2f, %.2f] outside the diff header [%.2f, %.2f] at %d points",
					name, b.Y, b.Y+b.H, header.Y, header.Y+header.H, width)
			}
			controls = append(controls, control)
		}
		// No two controls of one row overlap: rows share their horizontal
		// span, so an overlap of boxes on the same line means the layout
		// squeezed one control into another.
		for i, a := range controls {
			for _, b := range controls[i+1:] {
				vertical := min(a.Bounds.Y+a.Bounds.H, b.Bounds.Y+b.Bounds.H) - max(a.Bounds.Y, b.Bounds.Y)
				if vertical < 4 {
					continue
				}
				horizontal := min(a.Bounds.X+a.Bounds.W, b.Bounds.X+b.Bounds.W) - max(a.Bounds.X, b.Bounds.X)
				if horizontal > 0.5 {
					t.Fatalf("%s [%.2f, %.2f] overlaps %s [%.2f, %.2f] horizontally at %d points",
						a.Name, a.Bounds.X, a.Bounds.X+a.Bounds.W, b.Name, b.Bounds.X, b.Bounds.X+b.Bounds.W, width)
				}
			}
		}
	}

	// The minimum window width compacts the header, and the navigation
	// leads the second row before the other content choices.
	resize(t, h, 880, 700)
	assertFit(880)
	prev, _ := h.ui.Access("Previous Change")
	titleRow, okTitle := h.ui.AccessByRole(ui.RoleButton, "Split")
	if !okTitle {
		t.Fatal("Split missing")
	}
	if prev.Bounds.Y <= titleRow.Bounds.Y {
		t.Fatalf("Previous Change (y=%.1f) is not in the second row below the first (y=%.1f) in the compact header", prev.Bounds.Y, titleRow.Bounds.Y)
	}
	entire, okEntire := h.ui.AccessByRole(ui.RoleButton, "Show Entire File")
	if !okEntire {
		t.Fatal("Show Entire File missing")
	}
	if prev.Bounds.X >= entire.Bounds.X {
		t.Fatalf("the navigation group (x=%.1f) is not ahead of the toolbar buttons (x=%.1f) in the compact header's second row", prev.Bounds.X, entire.Bounds.X)
	}

	mustClick(t, h, "Next Change")
	h.ui.Frame()
	requireDiffNavCounter(t, h, "1 / 2")

	// Sweeping wider, the header eventually fits everything in one row —
	// where Split shares the first row with the navigation again — and at
	// no width in between is a control clipped out of the header. The
	// sweep is what a width the fit measurement drops or miscounts cannot
	// slip past: too narrow a measurement picks the one-row layout while
	// the real controls still need more room than the window has, and the
	// fit check catches the clipped control at the width that exposes it.
	oneRow := func() bool {
		t.Helper()
		split, okSplit := h.ui.AccessByRole(ui.RoleButton, "Split")
		prev, okPrev := h.ui.Access("Previous Change")
		if !okSplit || !okPrev {
			return false
		}
		return split.Bounds.Y < prev.Bounds.Y+prev.Bounds.H && prev.Bounds.Y < split.Bounds.Y+split.Bounds.H
	}
	foundOneRow := false
	for width := 888; width <= 1400; width += 8 {
		resize(t, h, width, 700)
		assertFit(width)
		if oneRow() {
			foundOneRow = true
			break
		}
	}
	if !foundOneRow {
		t.Fatal("no width up to 1400 points fits the header in one row: the fit measurement never lets the compact layout go")
	}
}
