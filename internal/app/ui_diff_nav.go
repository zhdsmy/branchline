package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The diff header's change navigation walks the hunks of the diff on
// display: a previous and a next button around the count of the change the
// caret is at. Everything it shows is read from the DiffState as the header
// renders — the count, and which end the buttons disable at — so clicking
// into the diff, the ⌘F8 bindings, or a reload all reflect in it without a
// state copy to keep in step.

// diffNavPosition is the navigation's reading of the diff state at one
// frame: the count the counter shows and the hunk each button targets,
// negative when that end is reached and the button disables.
type diffNavPosition struct {
	count      int // the change the caret is at or past, 0 before the first
	total      int
	prevTarget int
	nextTarget int
}

// diffNavPositionOf reads the navigation's position from the diff state,
// following editor.DiffState.CurrentHunk: inside a change the count is that
// change, between changes it is the one just passed, and before the first
// change none counts yet. Next steps to the change after the counted one;
// Previous steps back off the current change, or back to the one just
// passed when the caret is between changes.
func diffNavPositionOf(st *editor.DiffState) diffNavPosition {
	hunks := st.Hunks()
	pos := diffNavPosition{total: len(hunks), prevTarget: -1, nextTarget: -1}
	if len(hunks) == 0 {
		return pos
	}
	i, inside := st.CurrentHunk()
	pos.count = i + 1
	if next := i + 1; next < len(hunks) {
		pos.nextTarget = next
	}
	prev := i
	if inside {
		prev = i - 1
	}
	if prev >= 0 {
		pos.prevTarget = prev
	}
	return pos
}

// diffNavCounterText is what the counter shows for a position: the count of
// the change the caret is at or past against the total, or a dash for the
// room before the first change.
func diffNavCounterText(pos diffNavPosition) string {
	if pos.count == 0 {
		return fmt.Sprintf("– / %d", pos.total)
	}
	return fmt.Sprintf("%d / %d", pos.count, pos.total)
}

// diffNavCounterWidthText is the counter text at its widest: the count can
// grow up to the total but no further, so measuring the total in both
// places keeps the counter's width — and with it the header's layout — from
// moving as the caret walks the changes.
func diffNavCounterWidthText(pos diffNavPosition) string {
	return fmt.Sprintf("%d / %d", pos.total, pos.total)
}

// diffNavGroupWidth is the width the navigation group takes in the header
// for the fit measurement: the two icon buttons, the counter measured at
// its widest text, and the gaps between them.
func diffNavGroupWidth(c *ui.Context, total int) float32 {
	pos := diffNavPosition{total: total}
	counterW, _ := c.MeasureText(0, ui.Span{Text: diffNavCounterWidthText(pos), Size: 11.5, Weight: 600})
	return 2*diffToolbarIconBtnWidth + 2*diffToolbarGroupGap + counterW
}

// diffNavCount is the number of changes the navigation would walk, or zero
// when the group does not render at all: there is no diff state yet — the
// diff is still reading, failed, or is a binary or image diff — or the diff
// has no changes. Image and binary diffs never build a diff state, and a
// textual diff without changes has no hunks, so the group neither shows nor
// takes room in any of them.
func (d *diffPanel) diffNavCount() int {
	if d.state == nil {
		return 0
	}
	return len(d.state.Hunks())
}

// diffNavGroup renders the change navigation: the previous and next buttons
// and the counter between them. The buttons jump the caret of the diff's
// active side and hand the keyboard to it, so the frame after a click the
// ⌘F8 bindings and the arrow keys act on the diff. Neither button wraps
// around: at the first or the last change the matching button disables and
// its tooltip says why.
func (d *diffPanel) diffNavGroup(c *ui.Context, p palette, pos diffNavPosition) {
	ui.Row(c.Key("diff-nav")).
		Gap(diffToolbarGroupGap).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			prevTip := "Go to the previous change (⇧⌘F8)"
			if pos.prevTarget < 0 {
				prevTip = "No previous change"
			}
			prevBtn := d.diffToolBtn(c, "diff-nav-prev", "Previous Change", prevTip, "chevron.up", fallbackUp, false, pos.prevTarget < 0, p)
			if prevBtn.Clicked() && pos.prevTarget >= 0 {
				d.state.GoToHunk(pos.prevTarget)
				d.state.Focus()
			}

			counterW, _ := c.MeasureText(0, ui.Span{Text: diffNavCounterWidthText(pos), Size: 11.5, Weight: 600})
			ui.Box(c.Key("diff-nav-counter")).
				Width(counterW).
				Shrink(0).
				Center().
				Children(func() {
					ui.Text(c, diffNavCounterText(pos)).
						FontSize(11.5).
						FontWeight(600).
						TextColor(p.muted).
						SingleLine().
						Label("Current Change").
						Value(diffNavCounterText(pos))
				})

			nextTip := "Go to the next change (⌘F8)"
			if pos.nextTarget < 0 {
				nextTip = "No next change"
			}
			nextBtn := d.diffToolBtn(c, "diff-nav-next", "Next Change", nextTip, "chevron.down", fallbackDown, false, pos.nextTarget < 0, p)
			if nextBtn.Clicked() && pos.nextTarget >= 0 {
				d.state.GoToHunk(pos.nextTarget)
				d.state.Focus()
			}
		})
}
