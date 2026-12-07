package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Over a real loopback SSH connection the entry of a server-side commit's
// diff opens the line history of the lines it covers, and the list matches
// the server's own git log -L exactly.
func TestDiffLineHistoryEntryLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	sshHistoryFixture(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHRepoInApp(t, h, repo)
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()
	h.drain()
	h.ui.SetSize(1200, 1500)
	h.app.historyView.splitSize = 150
	h.ui.Frame()

	// "change line one" rewrote the first line of history.txt: the commit's
	// diff covers exactly it.
	subject := "change line one"
	var hash string
	for _, cm := range h.app.session.Snapshot().Commits {
		if cm.Subject == subject {
			hash = cm.Hash
		}
	}
	if hash == "" {
		t.Fatalf("fixture: commit %q missing from the snapshot", subject)
	}
	clickCommitRow(t, h, hash, subject)
	h.drain()
	hoverDiffLine(t, h, ui.RoleInsertion, "one changed", true)

	info := lineHistoryButton(t, h, "Show History of Line 1")
	if info.Disabled {
		t.Fatal("history entry disabled over SSH")
	}
	mustClick(t, h, "Show History of Line 1")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || st.mode != inspectorModeLines {
		t.Fatalf("inspector open=%v mode=%d over SSH, want open in Line History", st.open, st.mode)
	}
	if st.lines.rev != hash || st.lines.start != 1 || st.lines.end != 1 {
		t.Fatalf("SSH line range = %d..%d at %q, want 1..1 at %q", st.lines.start, st.lines.end, st.lines.rev, hash)
	}
	if st.lines.err != nil {
		t.Fatalf("SSH line history errored: %v", st.lines.err)
	}

	// The list matches the server's own git log -L of the line exactly.
	wantOut := srv.RunGit(t, repo.Path, "log", "-L1,1:history.txt", "--format=%H", hash)
	var oracle []string
	for _, line := range strings.Split(wantOut, "\n") {
		line = strings.TrimSpace(line)
		if len(line) == 40 || len(line) == 64 {
			hexOnly := true
			for _, c := range line {
				if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
					hexOnly = false
				}
			}
			if hexOnly {
				oracle = append(oracle, line)
			}
		}
	}
	if len(oracle) == 0 {
		t.Fatal("fixture: the server's git log -L lists no commits")
	}
	if len(st.lines.commits) != len(oracle) {
		t.Fatalf("SSH line history commits = %d, server oracle = %d", len(st.lines.commits), len(oracle))
	}
	for i, h2 := range oracle {
		if st.lines.commits[i].Hash != h2 {
			t.Fatalf("SSH commit %d = %q, oracle = %q", i, st.lines.commits[i].Hash, h2)
		}
	}
	if !h.ui.HasText("Line 1 at " + short7(hash)) {
		t.Fatalf("missing the SSH range badge; texts=%q", h.ui.Texts())
	}
}
