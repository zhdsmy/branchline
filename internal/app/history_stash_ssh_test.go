package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// On a loopback SSH repository the stash rows of the History list work as
// they do locally: the row appears above the commit the stash was made on,
// and selecting it lists the untracked files of the entry — every command
// behind them running on the server.
func TestHistoryStashRowsLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	dir := repo.Path

	// One commit after the stash so the row sits in the middle of the list.
	srv.WriteFile(t, dir, "a.txt", []byte("ssh base\nstashed change\n"))
	srv.WriteFile(t, dir, "new.txt", []byte("ssh untracked\n"))
	srv.RunGit(t, dir, "stash", "push", "-q", "-u", "-m", "ssh saved work")
	srv.WriteFile(t, dir, "b.txt", []byte("later\n"))
	srv.RunGit(t, dir, "add", "b.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "ssh later work")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()

	rowLabel := "Stash stash@{0} On main: ssh saved work"
	texts := h.ui.Texts()
	idxStash := slices.Index(texts, rowLabel)
	if idxStash < 0 {
		t.Fatalf("stash row missing over SSH; texts=%q", texts)
	}
	idxBase := slices.Index(texts, "initial commit")
	idxLater := slices.Index(texts, "ssh later work")
	if !(idxLater < idxStash && idxStash < idxBase) {
		t.Fatalf("SSH row order later=%d stash=%d base=%d, want the stash row above its base", idxLater, idxStash, idxBase)
	}

	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click SSH stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historySingleCommit {
		t.Fatalf("SSH detail pane mode = %v, want the single-commit view", hv.mode)
	}
	var paths []string
	for _, f := range hv.files {
		paths = append(paths, string(f.Status)+":"+f.Path)
	}
	if strings.Join(paths, "|") != "M:a.txt|A:new.txt" {
		t.Fatalf("SSH detail files = %v, want the tracked change and the untracked file", paths)
	}
	if err := h.ui.Click("File new.txt"); err != nil {
		t.Fatalf("click untracked file row over SSH: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "ssh untracked") {
		t.Fatalf("SSH untracked diff insertions = %q, want the file's lines", diffAccessLines(h.ui, ui.RoleInsertion))
	}
}

// The same flow on a configured Linux SSH container: a stash with untracked
// files pushed on the server shows as a History row above the commit it was
// made on, and selecting it lists the untracked file with its diff.
func TestConfiguredLinuxHistoryStashRows(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	dir := repo.Path

	srv.WriteFile(t, dir, "a.txt", []byte("ssh base\nstashed change\n"))
	srv.WriteFile(t, dir, "new.txt", []byte("ssh untracked\n"))
	srv.RunGit(t, dir, "stash", "push", "-q", "-u", "-m", "ssh saved work")
	srv.WriteFile(t, dir, "b.txt", []byte("later\n"))
	srv.RunGit(t, dir, "add", "b.txt")
	srv.RunGit(t, dir, "commit", "-q", "-m", "ssh later work")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()

	rowLabel := "Stash stash@{0} On main: ssh saved work"
	if !h.ui.HasText(rowLabel) {
		t.Fatalf("stash row missing over configured Linux SSH; texts=%q", h.ui.Texts())
	}

	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click stash row over configured Linux SSH: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	hv := &h.app.historyView
	var paths []string
	for _, f := range hv.files {
		paths = append(paths, string(f.Status)+":"+f.Path)
	}
	if strings.Join(paths, "|") != "M:a.txt|A:new.txt" {
		t.Fatalf("configured Linux SSH detail files = %v, want the tracked change and the untracked file", paths)
	}
	if err := h.ui.Click("File new.txt"); err != nil {
		t.Fatalf("click untracked file row over configured Linux SSH: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "ssh untracked") {
		t.Fatalf("configured Linux SSH untracked diff insertions = %q, want the file's lines", diffAccessLines(h.ui, ui.RoleInsertion))
	}
}
