package app

// Tests of the tooltips that say why a control is disabled: the context
// line steppers of the diff toolbar and the search's Show in History
// button. The tooltip text functions are covered state by state, and the
// real controls prove the disabled button still shows its tooltip under
// the pointer, which is where the user looks for the reason.

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The Decrease Context Lines tooltip says what the button does while it
// can be clicked, and why it cannot once the entire file shows or the
// count already is none.
func TestDisabledTooltipContextLessStates(t *testing.T) {
	if got := diffContextLessTooltip(false, true); got != "Show fewer unchanged lines around changes" {
		t.Errorf("enabled = %q, want the action", got)
	}
	if got := diffContextLessTooltip(true, false); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on = %q, want the Show Entire File reason", got)
	}
	if got := diffContextLessTooltip(false, false); got != "Already showing no unchanged lines around changes" {
		t.Errorf("at zero lines = %q, want the minimum reason", got)
	}
	// The entire-file reason wins when both apply: turning it off is what
	// unblocks the button either way.
	if got := diffContextLessTooltip(true, true); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on away from zero = %q, want the Show Entire File reason", got)
	}
}

// The Increase Context Lines tooltip says what the button does while it
// can be clicked, and why it cannot once the entire file shows or the
// count already is the widest tier, whose number comes from the tiers.
func TestDisabledTooltipContextMoreStates(t *testing.T) {
	if got := diffContextMoreTooltip(false, true); got != "Show more unchanged lines around changes" {
		t.Errorf("enabled = %q, want the action", got)
	}
	if got := diffContextMoreTooltip(true, false); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on = %q, want the Show Entire File reason", got)
	}
	most := diffContextTiers[len(diffContextTiers)-1]
	want := fmt.Sprintf("Already showing the most unchanged lines (%d) around changes", most)
	if got := diffContextMoreTooltip(false, false); got != want {
		t.Errorf("at the widest tier = %q, want %q", got, want)
	}
	if got := diffContextMoreTooltip(true, true); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on away from the widest tier = %q, want the Show Entire File reason", got)
	}
}

// The Show in History tooltip says what the button does once a result is
// chosen, and why it cannot be clicked while none is.
func TestDisabledTooltipShowInHistoryStates(t *testing.T) {
	if got := showInHistoryTooltip(true); got != "Show the selected commit in the history graph" {
		t.Errorf("with a selection = %q, want the action", got)
	}
	if got := showInHistoryTooltip(false); got != "Select a search result to show its commit in the history graph" {
		t.Errorf("without a selection = %q, want the reason", got)
	}
}

// hoverButtonCenter rests the pointer on the control the accessibility
// tree names, past the delay a tooltip needs, and settles the frame it
// shows in.
func hoverButtonCenter(t *testing.T, h *testHarness, infoName string) {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, infoName)
	if !ok {
		t.Fatalf("%q missing; texts=%q", infoName, h.ui.Texts())
	}
	b := btn.Bounds
	if b.W == 0 {
		t.Fatalf("%q has no visible bounds %+v", infoName, b)
	}
	h.ui.Move(b.X+b.W/2, b.Y+b.H/2)
	h.ui.Advance(1200 * time.Millisecond)
	h.ui.Frame()
}

// A disabled Decrease Context Lines button — the entire file is on in a
// fresh install — shows why it cannot be clicked when the pointer rests
// on it, and not the action it would do.
func TestDisabledTooltipContextButtonHover(t *testing.T) {
	_, h := openRowsDiff(t, 16)

	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Decrease Context Lines")
	if !ok {
		t.Fatalf("Decrease Context Lines missing; texts=%q", h.ui.Texts())
	}
	if !btn.Disabled {
		t.Fatal("Decrease Context Lines is enabled although the entire file shows")
	}

	hoverButtonCenter(t, h, "Decrease Context Lines")

	if !h.ui.HasText("Turn off Show Entire File to change the context lines") {
		t.Fatalf("the disabled button's tooltip did not say why; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Show fewer unchanged lines around changes") {
		t.Fatal("the disabled button shows the enabled action as its tooltip")
	}
}

// The Show in History button shows its tooltip under the pointer. The
// button only renders with results, and the first result is selected as
// the search lands — the disabled reason of showInHistoryTooltip is the
// defensive case the unit test above covers, since the results list does
// not offer deselecting the one row it has. What a real hover can prove is
// the wiring: the tooltip under the pointer is the one the button's state
// asks for, here the enabled action.
func TestDisabledTooltipShowInHistoryHover(t *testing.T) {
	repo := newGitRepo(t, "tipt-search")
	repo.CommitFile("needle.txt", "needle\n", "plant the needle")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openSearchView(t, h)
	submitSearchQuery(t, h, "needle")
	st := searchState(h)
	if len(st.results) == 0 || st.selHash == "" {
		t.Fatalf("results = %d selHash = %q, want the first match selected", len(st.results), st.selHash)
	}

	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Show in History")
	if !ok {
		t.Fatalf("Show in History missing; texts=%q", h.ui.Texts())
	}
	if btn.Disabled {
		t.Fatal("Show in History is disabled although a result is selected")
	}

	hoverButtonCenter(t, h, "Show in History")

	if !h.ui.HasText("Show the selected commit in the history graph") {
		t.Fatalf("the enabled button's tooltip did not show; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Select a search result to show its commit in the history graph") {
		t.Fatal("the enabled button shows the nothing-selected reason as its tooltip")
	}
}
