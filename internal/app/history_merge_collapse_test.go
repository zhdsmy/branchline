package app

import (
	"reflect"
	"testing"

	"github.com/zhdsmy/branchline/internal/graphtest"
)

// Collapsing a merge on the History page never mutates the session
// snapshot's commits, their Parents slices, or its Graph rows and Segments.
func TestHistoryMergeCollapseUISnapshotUnchanged(t *testing.T) {
	repo, merge, _, _ := mergeCollapseUIRepo(t, "mgc-snap-immutable")
	h := newTestApp(t)
	openMergeCollapseHistory(t, h, repo)

	snapBefore := h.app.session.Snapshot()
	wantCommits := graphtest.CloneCommits(snapBefore.Commits)
	wantGraph := graphtest.CloneGraph(snapBefore.Graph)

	if err := h.ui.Click(collapseMergeButtonLabel(merge)); err != nil {
		t.Fatalf("collapse click: %v", err)
	}
	h.ui.Frame()
	h.drain()
	assertSideRowsGone(t, h)

	snapAfter := h.app.session.Snapshot()
	if !reflect.DeepEqual(snapAfter.Commits, wantCommits) {
		t.Fatalf("session snapshot Commits mutated after collapse:\ngot  %+v\nwant %+v", snapAfter.Commits, wantCommits)
	}
	if !reflect.DeepEqual(snapAfter.Graph, wantGraph) {
		t.Fatalf("session snapshot Graph mutated after collapse:\ngot  %+v\nwant %+v", snapAfter.Graph, wantGraph)
	}
	for i, cm := range snapAfter.Commits {
		if len(cm.Parents) != len(wantCommits[i].Parents) || !reflect.DeepEqual(cm.Parents, wantCommits[i].Parents) {
			t.Fatalf("snapshot commit %d parents = %v, want %v", i, cm.Parents, wantCommits[i].Parents)
		}
	}
}
