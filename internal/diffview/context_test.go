package diffview

import (
	"fmt"
	"testing"
)

// The Decrease Context Lines tooltip says what the button does while it
// can be clicked, and why it cannot once the entire file shows or the
// count already is none.
func TestContextLessTooltipStates(t *testing.T) {
	if got := ContextLessTooltip(false, true); got != "Show fewer unchanged lines around changes" {
		t.Errorf("enabled = %q, want the action", got)
	}
	if got := ContextLessTooltip(true, false); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on = %q, want the Show Entire File reason", got)
	}
	if got := ContextLessTooltip(false, false); got != "Already showing no unchanged lines around changes" {
		t.Errorf("at zero lines = %q, want the minimum reason", got)
	}
	// The entire-file reason wins when both apply: turning it off is what
	// unblocks the button either way.
	if got := ContextLessTooltip(true, true); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on away from zero = %q, want the Show Entire File reason", got)
	}
}

// The Increase Context Lines tooltip says what the button does while it
// can be clicked, and why it cannot once the entire file shows or the
// count already is the widest tier, whose number comes from the tiers.
func TestContextMoreTooltipStates(t *testing.T) {
	if got := ContextMoreTooltip(false, true); got != "Show more unchanged lines around changes" {
		t.Errorf("enabled = %q, want the action", got)
	}
	if got := ContextMoreTooltip(true, false); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on = %q, want the Show Entire File reason", got)
	}
	most := ContextTiers[len(ContextTiers)-1]
	want := fmt.Sprintf("Already showing the most unchanged lines (%d) around changes", most)
	if got := ContextMoreTooltip(false, false); got != want {
		t.Errorf("at the widest tier = %q, want %q", got, want)
	}
	if got := ContextMoreTooltip(true, true); got != "Turn off Show Entire File to change the context lines" {
		t.Errorf("entire file on away from the widest tier = %q, want the Show Entire File reason", got)
	}
}
