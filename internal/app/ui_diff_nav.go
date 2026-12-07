package app

import (
	"fmt"
	"math"
	"strconv"
	"strings"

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

// diffNavCounterWidth is the counter's width for a total of changes: the
// widest text the counter can show, rounded up to a whole point. The count
// grows up to the total but no further, and 8 is the widest digit, so the
// widest numeric count fills the count's places with 8s; before the first
// change the count is the dash, which is wider than some digits, so the
// width is the larger of the two. Measuring either text alone cuts the
// other at some totals, and measuring the count of the moment moves the
// box — and with it the buttons and the header's layout — as the caret
// walks the changes.
func diffNavCounterWidth(c *ui.Context, total int) float32 {
	totalText := strconv.Itoa(total)
	digits := strings.Repeat("8", len(totalText))
	measure := func(text string) float64 {
		w, _ := c.MeasureText(0, ui.Span{Text: text, Size: 11.5, Weight: 600})
		return float64(w)
	}
	return float32(math.Ceil(max(measure(digits+" / "+totalText), measure("– / "+totalText))))
}

// diffNavGroupWidth is the width the navigation group takes in the header
// for the fit measurement: the two icon buttons, the counter at its fixed
// width, and the gaps between them.
func diffNavGroupWidth(c *ui.Context, total int) float32 {
	return 2*diffToolbarIconBtnWidth + 2*diffToolbarGroupGap + diffNavCounterWidth(c, total)
}

// diffNavGroup renders the change navigation: the previous and next buttons
// and the counter between them. The buttons jump the caret of the diff's
// active side and hand the keyboard to it, so the frame after a click the
// ⌘F8 bindings and the arrow keys act on the diff. Neither button wraps
// around: at the first or the last change the matching button disables and
// its tooltip says why.
//
// ⌘↑ and ⌘↓ are the buttons' keys wherever the focus is — the window's
// shortcuts the group registers while it renders. A key press jumps like
// the click, except it never moves the keyboard focus: it only goes to the
// change, so the focus stays in the commit list, the file list, or the diff
// it was in, and the arrow keys keep acting there. At the first or the last
// change the key does nothing, as the disabled button does when clicked.
// The keys are registered even at the ends, where no target exists: leaving
// them free there would hand ⌘↑ and ⌘↓ to the scroll containers under the
// focus — on macOS they page to the top or the bottom — far from the
// nothing the disabled buttons promise.
func (d *diffPanel) diffNavGroup(c *ui.Context, p palette, pos diffNavPosition) {
	if d.diffNavPrevKey == nil {
		d.diffNavPrevKey = func() { d.diffNavJump(false) }
		d.diffNavNextKey = func() { d.diffNavJump(true) }
	}
	c.OnWindowShortcut(ui.Cmd, ui.KeyUp, d.diffNavPrevKey)
	c.OnWindowShortcut(ui.Cmd, ui.KeyDown, d.diffNavNextKey)
	ui.Row(c.Key("diff-nav")).
		Gap(diffToolbarGroupGap).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			prevTip := "Go to the previous change (⌘↑)"
			if pos.prevTarget < 0 {
				prevTip = "No previous change"
			}
			prevBtn := d.diffToolBtn(c, "diff-nav-prev", "Previous Change", prevTip, "chevron.up", fallbackUp, false, pos.prevTarget < 0, p)
			if prevBtn.Clicked() && pos.prevTarget >= 0 {
				d.state.GoToHunk(pos.prevTarget)
				d.state.Focus()
			}

			ui.Box(c.Key("diff-nav-counter")).
				Width(diffNavCounterWidth(c, pos.total)).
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

			nextTip := "Go to the next change (⌘↓)"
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

// diffNavJump is the navigation's answer to its window shortcuts ⌘↑ (next
// false) and ⌘↓: the jump of the matching button — to the target of the
// change the diff reads at this moment — without the button's focus hand
// over, so the keyboard stays where the user left it. At the end the key
// does nothing, as a click of the disabled button does. The position is
// read anew rather than carried from the frame the shortcut registered in:
// a key delivered beside an editor command of the same frame batch — a ⌘F8
// ahead of it — must step from the caret that command left, the position
// the user acted on, not the one the rendered frame read before it.
func (d *diffPanel) diffNavJump(next bool) {
	if d.state == nil {
		return
	}
	pos := diffNavPositionOf(d.state)
	target := pos.prevTarget
	if next {
		target = pos.nextTarget
	}
	if target >= 0 {
		d.state.GoToHunk(target)
	}
}
