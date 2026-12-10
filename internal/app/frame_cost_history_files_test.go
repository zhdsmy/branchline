//go:build !race

package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// frameCostHistoryFilesTreeHarness drives the all-files tree of a commit
// holding n files inside one big folder — expanded, so every file is a row —
// and scrolls the list to its middle, the steady state the measurement
// starts from.
func frameCostHistoryFilesTreeHarness(t *testing.T, scale string, small, large int) *testHarness {
	t.Helper()
	n := small
	if scale == "large" {
		n = large
	}
	repo := newGitRepo(t, "hist-files-tree-"+scale)
	frameCostStream(t, repo, 2, func(i int) [][2]string {
		if i == 1 {
			return [][2]string{{"seed.txt", "seed\n"}}
		}
		files := make([][2]string, 0, n)
		for j := 0; j < n; j++ {
			files = append(files, [2]string{
				fmt.Sprintf("big/file-%05d.txt", j),
				fmt.Sprintf("content %d\n", j),
			})
		}
		return files
	}, func(i int) string {
		return fmt.Sprintf("commit %d", i)
	})
	hash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, hash, "commit 2")
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	st := &h.app.historyView.filesView
	if len(st.treeIndex.ByPath) < n {
		t.Fatalf("fixture: tree entries = %d, want at least the %d files", len(st.treeIndex.ByPath), n)
	}
	// Expand the big folder: every file of it is a row now.
	mustClick(t, h, "Folder big")
	h.ui.Frame()
	rows := len(st.flat.Rows)
	if rows < n {
		t.Fatalf("fixture: rows = %d, want at least the %d files", rows, n)
	}
	st.treeList.ScrollTo(rows/2, ui.Center)
	h.ui.Frame()
	h.ui.Frame()
	if first, _ := st.treeList.Visible(); first == 0 {
		t.Fatal("fixture: the list did not scroll to its middle")
	}
	return h
}

// The rows of the all-files tree flatten once when the tree or an expansion
// choice changes — never per frame: drawing frames over the middle of a
// 5000-entry tree must cost no more in allocations, bytes and time than over
// a 500-entry one, and no frame may run a Git command.
func TestFrameCostHistoryFilesTree(t *testing.T) {
	small, large := frameCostPair(t, "HistoryFilesTree", func(t *testing.T, scale string) *testHarness {
		return frameCostHistoryFilesTreeHarness(t, scale, 500, 5000)
	})
	frameCostAssert(t, "HistoryFilesTree", small, large)
	if large.bytes > small.bytes*3/2+4096 {
		t.Fatalf("HistoryFilesTree large = %d B/frame grows past small %d×1.5+4096 = %d", large.bytes, small.bytes, small.bytes*3/2+4096)
	}
}

// frameCostHistoryFilesContentHarness drives the all-files content pane of a
// root file with n lines and scrolls the line list to its middle, the steady
// state the measurement starts from.
func frameCostHistoryFilesContentHarness(t *testing.T, scale string, small, large int) *testHarness {
	t.Helper()
	n := small
	if scale == "large" {
		n = large
	}
	var b strings.Builder
	for j := 1; j <= n; j++ {
		fmt.Fprintf(&b, "line %d of the big content file\n", j)
	}
	repo := newGitRepo(t, "hist-files-lines-"+scale)
	repo.WriteFile("big.txt", b.String())
	repo.Git("add", "--", "big.txt")
	repo.Git("commit", "-m", "big content")
	hash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, hash, "big content")
	h.drain()
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	mustClick(t, h, fileRowLabel("big.txt"))
	h.drain()
	st := &h.app.historyView.filesView
	if len(st.contentLines) != n {
		t.Fatalf("fixture: content lines = %d, want %d", len(st.contentLines), n)
	}
	st.contentList.ScrollTo(n/2, ui.Center)
	h.ui.Frame()
	h.ui.Frame()
	if first, _ := st.contentList.Visible(); first == 0 {
		t.Fatal("fixture: the content list did not scroll to its middle")
	}
	return h
}

// The lines of the content pane split and clean inside the background read —
// never per frame: drawing frames over the middle of a 20000-line file must
// cost no more in allocations, bytes and time than over a 200-line one, and
// no frame may run a Git command.
func TestFrameCostHistoryFilesContent(t *testing.T) {
	small, large := frameCostPair(t, "HistoryFilesContent", func(t *testing.T, scale string) *testHarness {
		return frameCostHistoryFilesContentHarness(t, scale, 200, 20000)
	})
	frameCostAssert(t, "HistoryFilesContent", small, large)
	if large.bytes > small.bytes*3/2+4096 {
		t.Fatalf("HistoryFilesContent large = %d B/frame grows past small %d×1.5+4096 = %d", large.bytes, small.bytes, small.bytes*3/2+4096)
	}
}
