package app

// Unit tests of the shared arrow count text and the upstream marker the
// sidebar's row table computes for a local branch. The gone-with-counts
// case cannot arise from a real for-each-ref scan — a gone upstream reports
// no ahead or behind — but the computation's contract is the icon alone
// there, and only a synthetic input can pin it.

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

func TestAheadBehindText(t *testing.T) {
	for _, tc := range []struct {
		ahead, behind int
		want          string
	}{
		{0, 0, ""},
		{1, 0, "↑1"},
		{0, 1, "↓1"},
		{2, 0, "↑2"},
		{0, 3, "↓3"},
		{2, 3, "↓3 ↑2"},
		{12, 34, "↓34 ↑12"},
	} {
		if got := aheadBehindText(tc.ahead, tc.behind); got != tc.want {
			t.Errorf("aheadBehindText(%d, %d) = %q, want %q", tc.ahead, tc.behind, got, tc.want)
		}
	}
}

func TestSidebarBranchTrack(t *testing.T) {
	// No upstream at all: no marker whatever the counts say.
	if text, tip, gone := sidebarBranchTrack(git.Branch{Name: "main", Ahead: 2, Behind: 3}); text != "" || tip != "" || gone {
		t.Errorf("no upstream = (%q, %q, %v), want nothing", text, tip, gone)
	}
	// Level with the upstream: no marker.
	if text, tip, gone := sidebarBranchTrack(git.Branch{Name: "main", Upstream: "origin/main"}); text != "" || tip != "" || gone {
		t.Errorf("level = (%q, %q, %v), want nothing", text, tip, gone)
	}
	// Counts with the upstream present: the arrow text and the worded
	// telling, ahead first in words whatever the order of the arrows.
	for _, tc := range []struct {
		ahead, behind int
		text, tip     string
	}{
		{2, 0, "↑2", "origin/main: 2 ahead"},
		{0, 3, "↓3", "origin/main: 3 behind"},
		{2, 3, "↓3 ↑2", "origin/main: 2 ahead, 3 behind"},
	} {
		text, tip, gone := sidebarBranchTrack(git.Branch{Name: "main", Upstream: "origin/main", Ahead: tc.ahead, Behind: tc.behind})
		if text != tc.text || tip != tc.tip || gone {
			t.Errorf("ahead %d behind %d = (%q, %q, %v), want (%q, %q, false)", tc.ahead, tc.behind, text, tip, gone, tc.text, tc.tip)
		}
	}
	// Gone upstream: the icon alone, its telling naming the upstream.
	text, tip, gone := sidebarBranchTrack(git.Branch{Name: "main", Upstream: "origin/main", Gone: true})
	if text != "" || tip != "Upstream origin/main is gone" || !gone {
		t.Errorf("gone = (%q, %q, %v), want the icon alone", text, tip, gone)
	}
	// The impossible synthetic scan — counts on a gone upstream — still
	// shows the icon alone: a deleted upstream never carries a count.
	text, tip, gone = sidebarBranchTrack(git.Branch{Name: "main", Upstream: "origin/main", Gone: true, Ahead: 1, Behind: 1})
	if text != "" || tip != "Upstream origin/main is gone" || !gone {
		t.Errorf("gone with counts = (%q, %q, %v), want the icon alone", text, tip, gone)
	}
	// A gone upstream the configuration does not name reads without it.
	if _, tip, _ := sidebarBranchTrack(git.Branch{Name: "main", Gone: true}); tip != "The upstream branch is gone" {
		t.Errorf("nameless gone tip = %q, want the generic sentence", tip)
	}
}
