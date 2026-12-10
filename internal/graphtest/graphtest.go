// Package graphtest holds test assertions on the commit lane graph that the
// git package lays out and the history views derive rows from.
package graphtest

import (
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// AssertNoDanglingLanes verifies every lane the graph rows open is
// closed again by the commit it waits for: a lane a bottom segment opens
// toward a commit the walk never lists would hang without an end — exactly
// what the first-parent layout exists to prevent. The simulation reads only
// the segments: a row's SegmentTop lines close every lane merging into the
// row's commit, and each SegmentBottom opens the lane its line continues
// toward. Closing lanes are deleted before the row's bottoms open so a lane
// reused for another commit in the same row tracks the new one.
func AssertNoDanglingLanes(t testing.TB, graph []git.GraphRow) {
	t.Helper()
	open := map[int]bool{}
	for _, row := range graph {
		delete(open, row.Lane)
		for _, s := range row.Segments {
			if s.Kind == git.SegmentTop {
				delete(open, s.From)
			}
		}
		for _, s := range row.Segments {
			if s.Kind == git.SegmentBottom {
				open[s.To] = true
			}
		}
	}
	if len(open) != 0 {
		lanes := []int{}
		for lane := range open {
			lanes = append(lanes, lane)
		}
		t.Fatalf("graph lanes %v never close: lines hang toward commits the walk does not list", lanes)
	}
}

// CloneCommits deep-copies commits, with their Parents and Refs slices, so
// a test can check a derivation left its input untouched.
func CloneCommits(src []git.Commit) []git.Commit {
	out := make([]git.Commit, len(src))
	for i, cm := range src {
		if cm.Parents != nil {
			p := make([]string, len(cm.Parents))
			copy(p, cm.Parents)
			cm.Parents = p
		}
		if cm.Refs != nil {
			r := make([]git.Ref, len(cm.Refs))
			copy(r, cm.Refs)
			cm.Refs = r
		}
		out[i] = cm
	}
	return out
}

// CloneGraph deep-copies graph rows with their Segments slices, so a test
// can check a derivation left its input untouched.
func CloneGraph(src []git.GraphRow) []git.GraphRow {
	out := make([]git.GraphRow, len(src))
	for i, gr := range src {
		if gr.Segments != nil {
			s := make([]git.Segment, len(gr.Segments))
			copy(s, gr.Segments)
			gr.Segments = s
		}
		out[i] = gr
	}
	return out
}
