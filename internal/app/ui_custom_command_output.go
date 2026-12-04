package app

import (
	"fmt"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// customCommandOutputLimit is how much of a run's output the output dialog
// shows at most, in bytes. What lies beyond is cut off the end, with the
// truncation saying how much, and copying hands over exactly the displayed
// part.
const customCommandOutputLimit = 256 * 1024

// utf8BoundaryCut returns the largest byte offset <= limit that does not split
// a valid multi-byte UTF-8 rune straddling limit. Checking only the boundary
// stays O(1) and leaves the cut intact when invalid bytes appear earlier.
func utf8BoundaryCut(text string, limit int) int {
	if limit >= len(text) {
		return len(text)
	}
	if limit <= 0 {
		return 0
	}
	start := limit
	for start > 0 && !utf8.RuneStart(text[start-1]) {
		start--
	}
	if start > 0 {
		if _, size := utf8.DecodeRuneInString(text[start-1:]); start-1+size > limit {
			return start - 1
		}
	}
	return limit
}

// truncateCustomCommandOutput cuts text to the first customCommandOutputLimit
// bytes, backing off to the last UTF-8 boundary so the display never ends in
// broken multi-byte text, and reports how many bytes of the original are not
// shown.
func truncateCustomCommandOutput(text string) (string, int) {
	if len(text) <= customCommandOutputLimit {
		return text, 0
	}
	cut := utf8BoundaryCut(text, customCommandOutputLimit)
	return text[:cut], len(text) - cut
}

// customCommandOutputDialog shows what a finished custom command printed:
// its name as the title, one status line — the success, or the failure with
// the error text — then the output in monospace inside a bounded scroll,
// or the plain no-output line when the command printed nothing. Copy Output
// hands the clipboard exactly what the scroll shows; Close is the dialog's
// primary button, so Enter closes.
func (a *app) customCommandOutputDialog(c *ui.Context) {
	p := a.pal
	st := customCommandUI(a)
	if !st.outputOpen {
		return
	}
	body := st.outputBody
	dismissed, cancelled, confirmed := dialogFrame(c, p, "custom-command-output", &st.outputOpen, st.outputName, 560, func() {
		ui.Text(c, st.outputStatus).FontSize(12).TextColor(p.muted).SingleLine().Ellipsis("…").MaxWidth(524)
		if body == "" {
			ui.Text(c, "No output.").FontSize(12).TextColor(p.faint)
		} else {
			ui.Scroll(c.Key("custom-command-output-scroll")).FillWidth().MaxHeight(300).Shrink(0).Children(func() {
				ui.Text(c, body).Font("monospace").FontSize(11.5).TextColor(p.text).MaxWidth(524)
			})
			if st.outputDropped > 0 {
				ui.Text(c, fmt.Sprintf("Output truncated: %d bytes not shown.", st.outputDropped)).FontSize(11.5).TextColor(p.muted)
			}
		}
	},
		// The cancel slot carries Copy Output: it copies and the dialog
		// stays, so the action of the slot never runs. Escape and a click
		// outside still leave the dialog, as everywhere.
		dialogAction{key: "custom-command-output-copy", text: "Copy Output", label: "Copy Output"},
		dialogAction{key: "custom-command-output-close", text: "Close", label: "Close", autoFocus: true})
	if cancelled {
		c.WriteClipboard(body)
		return
	}
	if confirmed || dismissed {
		st.outputOpen = false
		st.outputName = ""
		st.outputStatus = ""
		st.outputBody = ""
		st.outputDropped = 0
	}
}
