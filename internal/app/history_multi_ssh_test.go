package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/rebaseplan"
)

// Over a real SSH connection the multi-commit squash folds the pair on the
// server with the edited message and the backup ref written there, and the
// multi-commit drop then removes the top pair in one action — every
// assertion read back off the server through a second SSH channel.
func TestHistoryMultiSquashDropLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	// The server chain after the initial commit: q one through q five, each
	// its own file so the replays never conflict.
	remoteCommitFile(t, srv, repo.Path, "q1.txt", "q one\n", "q one")
	q2 := remoteCommitFile(t, srv, repo.Path, "q2.txt", "q two\n", "q two")
	q3 := remoteCommitFile(t, srv, repo.Path, "q3.txt", "q three\n", "q three")
	remoteCommitFile(t, srv, repo.Path, "q4.txt", "q four\n", "q four")
	remoteCommitFile(t, srv, repo.Path, "q5.txt", "q five\n", "q five")
	headBefore := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Part 1: squash the adjacent pair q two + q three with an edited message.
	openMultiSquash(t, h, []string{q2, q3}, []string{"q two", "q three"})
	if !hasExactText(h.ui, "Squash 2 Commits") {
		t.Fatalf("SSH squash dialog title missing; texts=%q", h.ui.Texts())
	}
	drainMultiRead(t, h)
	if got, want := multiRebaseUI(h.app).message, "q two\n\nq three"; got != want {
		t.Fatalf("SSH pre-fill = %q, want %q", got, want)
	}
	if err := h.ui.Click("Commit message"); err != nil {
		t.Fatalf("click Commit message: %v", err)
	}
	h.ui.Command("selectAll")
	h.ui.Type("ssh folded\n\nssh folded body")
	h.ui.Frame()
	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH multi-commit squash failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects := quickRemoteSubjects(t, srv, repo.Path)
	want := []string{"q five", "q four", "ssh folded", "q one", "initial commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("remote log after squash = %v, want %v", subjects, want)
	}
	folded := quickRemoteHashBySubject(t, srv, repo.Path, "ssh folded")
	if msg := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%B", folded)); msg != "ssh folded\n\nssh folded body" {
		t.Fatalf("remote folded message = %q", msg)
	}
	for rel, content := range map[string]string{"q2.txt": "q two", "q3.txt": "q three"} {
		if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "show", folded+":"+rel)); got != content {
			t.Fatalf("remote %s at the folded commit = %q, want %q", rel, got, content)
		}
	}
	// The backup ref of the squash points at the pre-rewrite HEAD on the server.
	backupRef := rebaseplan.BackupRefPreview("main", headBefore)
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", backupRef)); got != headBefore {
		t.Fatalf("remote backup ref %s = %q, want the pre-rewrite HEAD %q", backupRef, got, headBefore)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "show-ref", backupRef)); !strings.Contains(out, backupRef) {
		t.Fatalf("remote show-ref %s = %q, missing the backup ref", backupRef, out)
	}

	// Part 2: drop the top pair in one action — the branch lands on the
	// folded commit.
	h.app.session.Reload()
	h.drain()
	top1 := quickRemoteHashBySubject(t, srv, repo.Path, "q four")
	top2 := quickRemoteHashBySubject(t, srv, repo.Path, "q five")
	headBeforeDrop := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	if headBeforeDrop != top2 {
		t.Fatalf("fixture: HEAD = %q, want the q five tip %q", headBeforeDrop, top2)
	}
	openMultiDrop(t, h, []string{top1, top2}, []string{"q four", "q five"})
	if !hasExactText(h.ui, "Drop 2 Commits?") {
		t.Fatalf("SSH drop dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH multi-commit drop failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects = quickRemoteSubjects(t, srv, repo.Path)
	want = []string{"ssh folded", "q one", "initial commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("remote log after drop = %v, want %v", subjects, want)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main")); got != folded {
		t.Fatalf("remote main after dropping the top pair = %q, want the folded commit %q", got, folded)
	}
	if out := srv.RunShell(t, "git -C "+git.ShellQuote(repo.Path)+" cat-file -e HEAD:q5.txt 2>/dev/null && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("q5.txt of the dropped commit survived on the server: %q", out)
	}
	// Both rewrites left their backup refs on the server.
	backupRefDrop := rebaseplan.BackupRefPreview("main", headBeforeDrop)
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", backupRefDrop)); got != headBeforeDrop {
		t.Fatalf("remote backup ref %s = %q, want the pre-drop HEAD %q", backupRefDrop, got, headBeforeDrop)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("remote working tree dirty after the rewrites: %q", out)
	}
}
