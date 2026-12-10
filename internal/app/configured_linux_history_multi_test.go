package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/rebaseplan"
)

// The multi-commit squash and drop on a configured Linux SSH container
// (sshlab): the pair folds on the server with the edited message and the
// backup ref written there, and dropping the top pair in one action lands
// the branch on the folded commit — every assertion read back off the server
// through a second SSH channel, because the server's Git versions differ
// from the Mac's and the rewrite is theirs to run.
func TestConfiguredLinuxHistoryMultiSquashDrop(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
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
		t.Fatalf("squash dialog title missing; texts=%q", h.ui.Texts())
	}
	drainMultiRead(t, h)
	if got, want := multiRebaseUI(h.app).message, "q two\n\nq three"; got != want {
		t.Fatalf("pre-fill = %q, want %q", got, want)
	}
	if err := h.ui.Click("Commit message"); err != nil {
		t.Fatalf("click Commit message: %v", err)
	}
	h.ui.Command("selectAll")
	h.ui.Type("linux folded\n\nlinux folded body")
	h.ui.Frame()
	if err := h.ui.Click("Squash"); err != nil {
		t.Fatalf("click Squash: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi-commit squash on the Linux server failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects := quickRemoteSubjects(t, srv, repo.Path)
	want := []string{"q five", "q four", "linux folded", "q one", "initial commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("server log after squash = %v, want %v", subjects, want)
	}
	folded := quickRemoteHashBySubject(t, srv, repo.Path, "linux folded")
	if msg := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%B", folded)); msg != "linux folded\n\nlinux folded body" {
		t.Fatalf("server folded message = %q", msg)
	}
	for rel, content := range map[string]string{"q2.txt": "q two", "q3.txt": "q three"} {
		if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "show", folded+":"+rel)); got != content {
			t.Fatalf("server %s at the folded commit = %q, want %q", rel, got, content)
		}
	}
	backupRef := rebaseplan.BackupRefPreview("main", headBefore)
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", backupRef)); got != headBefore {
		t.Fatalf("server backup ref %s = %q, want the pre-rewrite HEAD %q", backupRef, got, headBefore)
	}

	// Part 2: drop the top pair in one action — the branch lands on the
	// folded commit.
	h.app.session.Reload()
	h.drain()
	top1 := quickRemoteHashBySubject(t, srv, repo.Path, "q four")
	top2 := quickRemoteHashBySubject(t, srv, repo.Path, "q five")
	headBeforeDrop := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	openMultiDrop(t, h, []string{top1, top2}, []string{"q four", "q five"})
	if !hasExactText(h.ui, "Drop 2 Commits?") {
		t.Fatalf("drop dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Drop 2 Commits"); err != nil {
		t.Fatalf("click Drop 2 Commits: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi-commit drop on the Linux server failed: %v", err)
	}
	assertMultiDialogClosed(t, h)

	subjects = quickRemoteSubjects(t, srv, repo.Path)
	want = []string{"linux folded", "q one", "initial commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("server log after drop = %v, want %v", subjects, want)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main")); got != folded {
		t.Fatalf("server main after dropping the top pair = %q, want the folded commit %q", got, folded)
	}
	backupRefDrop := rebaseplan.BackupRefPreview("main", headBeforeDrop)
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", backupRefDrop)); got != headBeforeDrop {
		t.Fatalf("server backup ref %s = %q, want the pre-drop HEAD %q", backupRefDrop, got, headBeforeDrop)
	}
	if out := srv.RunShell(t, "git -C "+git.ShellQuote(repo.Path)+" cat-file -e HEAD:q5.txt 2>/dev/null && echo present || echo absent"); strings.TrimSpace(out) != "absent" {
		t.Fatalf("q5.txt of the dropped commit survived on the server: %q", out)
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after the rewrites: %q", out)
	}
}
