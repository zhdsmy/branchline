package app

import (
	"strings"
	"testing"
)

// Loopback SSH: the all-files tree of a commit in a repository reached
// through sshd lists every file, the content of one file reads over the
// same connection, and Blame opened from a tree row pins the commit the
// tree belongs to — the same results the local repository gives.
func TestHistoryAllFilesLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "tree/inner/alpha.txt", []byte("ssh alpha one\nssh alpha two\n"))
	srv.WriteFile(t, repo.Path, "tree/beta.txt", []byte("ssh beta\n"))
	srv.WriteFile(t, repo.Path, "root.txt", []byte("ssh root\n"))
	srv.RunGit(t, repo.Path, "add", "--", "tree/inner/alpha.txt", "tree/beta.txt", "root.txt")
	srv.RunGit(t, repo.Path, "-c", "user.name=Branchline Test", "-c", "user.email=test@branchline.local", "commit", "-m", "ssh tree files")
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, head, "ssh tree files")
	h.drain()

	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	// The whole tree reads over SSH: every file of the commit shows once
	// its folder expands.
	for _, label := range []string{"Folder tree", "File root.txt"} {
		if !hasExactText(h.ui, label) {
			t.Fatalf("SSH tree row %q missing; texts=%q", label, h.ui.Texts())
		}
	}
	mustClick(t, h, "Folder tree")
	h.ui.Frame()
	mustClick(t, h, "Folder tree/inner")
	h.ui.Frame()
	if !historyFileRowShown(h, "tree/inner/alpha.txt") {
		t.Fatalf("SSH tree missing alpha.txt; texts=%q", h.ui.Texts())
	}

	// The content reads over the same connection.
	mustClick(t, h, fileRowLabel("tree/inner/alpha.txt"))
	h.drain()
	texts := historyContentTexts(h)
	if !strings.Contains(texts, "ssh alpha one") || !strings.Contains(texts, "ssh alpha two") {
		t.Fatalf("SSH content missing the file's lines; texts=%q", texts)
	}
	st := &h.app.historyView.filesView
	if st.contentPath != "tree/inner/alpha.txt" || len(st.contentLines) != 2 {
		t.Fatalf("SSH content = %q with %d lines, want alpha.txt with 2", st.contentPath, len(st.contentLines))
	}
	if st.contentLines[0] != "ssh alpha one" {
		t.Fatalf("SSH content lines = %q", st.contentLines)
	}

	// Blame from the tree row pins the commit the tree belongs to, and its
	// lines match the porcelain blame at that commit.
	if err := h.ui.RightClick(fileRowLabel("tree/inner/alpha.txt")); err != nil {
		t.Fatalf("right-click SSH file row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Blame…"); err != nil {
		t.Fatalf("choose Blame…: %v", err)
	}
	h.drain()
	fi := h.app.fileInspectorUI()
	if fi.blameRev != head {
		t.Fatalf("SSH blame rev = %q, want the tree's commit %q", fi.blameRev, head)
	}
	assertBlameLinesMatchPorcelain(t, fi.blameLines,
		srv.RunGit(t, repo.Path, "blame", "--porcelain", "-w", head, "--", "tree/inner/alpha.txt"))
}
