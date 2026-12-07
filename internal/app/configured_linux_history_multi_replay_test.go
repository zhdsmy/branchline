package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// The multi-commit cherry-pick and revert on a configured Linux SSH
// container (sshlab): the side branch's three commits land on main oldest
// first through the multi-select menu, reverting the three landed copies in
// one action returns the tree to the pre-pick state, and a conflicting
// middle pick — resolved on the server and staged through the real Mark
// Resolved button — concludes through Continue with the third commit still
// applying. Every assertion reads the server's repository through a second
// SSH channel, because the server's Git versions differ from the Mac's and
// the sequencer is theirs to run.
func TestConfiguredLinuxHistoryMultiReplay(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	side := remoteMultiPickSide(t, srv, repo.Path)
	s1, s2, s3 := side[0], side[1], side[2]

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Part 1: cherry-pick the three side commits in one action — they land
	// oldest first, each a new commit carrying its own diff.
	openMultiReplay(t, h, []string{s3, s1, s2}, []string{"s3 add file", "s1 add file", "s2 rewrite f"}, "cherry-pick")
	if !hasExactText(h.ui, "Cherry-pick 3 Commits") {
		t.Fatalf("dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi cherry-pick on the Linux server failed: %v", err)
	}
	subjects := quickRemoteSubjects(t, srv, repo.Path)
	want := []string{"s3 add file", "s2 rewrite f", "s1 add file", "add tip file", "base commit", "initial commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("server log after multi cherry-pick = %v, want %v", subjects, want)
	}
	landed := []string{
		strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD~2")),
		strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD~1")),
		strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")),
	}
	for i, src := range side {
		if landed[i] == src {
			t.Fatalf("landed commit %d is the original %s, want a new commit", i, src)
		}
		if got, want := srv.RunGit(t, repo.Path, "diff", landed[i]+"^", landed[i]), srv.RunGit(t, repo.Path, "diff", src+"^", src); got != want {
			t.Fatalf("server landed diff of %s differs:\ngot  %q\nwant %q", src, got, want)
		}
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "side line\n" {
		t.Fatalf("server f.txt after picks = %q, want side line", string(got))
	}

	// Part 2: revert the three landed copies in one action — newest first —
	// and the tree returns to exactly the pre-pick state.
	h.app.session.Reload()
	h.drain()
	treeBeforeRevert := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", landed[0]+"^^{tree}"))
	openMultiReplay(t, h, landed, []string{"s1 add file", "s2 rewrite f", "s3 add file"}, "revert")
	if !hasExactText(h.ui, "Revert 3 Commits") {
		t.Fatalf("revert dialog title missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Revert"); err != nil {
		t.Fatalf("click Confirm Revert: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("multi revert on the Linux server failed: %v", err)
	}
	subjects = quickRemoteSubjects(t, srv, repo.Path)
	want = append([]string{`Revert "s1 add file"`, `Revert "s2 rewrite f"`, `Revert "s3 add file"`},
		"s3 add file", "s2 rewrite f", "s1 add file", "add tip file", "base commit", "initial commit")
	if !slices.Equal(subjects, want) {
		t.Fatalf("server log after multi revert = %v, want %v", subjects, want)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD^{tree}")); got != treeBeforeRevert {
		t.Fatalf("server tree after reverts = %q, want the pre-pick tree %q", got, treeBeforeRevert)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "line\n" {
		t.Fatalf("server f.txt after reverts = %q, want line", string(got))
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after reverts: %q", out)
	}
	bannerGone(t, h)

	// Part 3: main rewrites f.txt its own way, so picking the three side
	// commits again conflicts inside the middle one after the first applied.
	// Resolving on the server and continuing finishes the whole sequence:
	// the middle commit lands with the resolution and the third applies.
	srv.WriteFile(t, repo.Path, "f.txt", []byte("diverged\n"))
	srv.RunGit(t, repo.Path, "add", "--", "f.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "main diverges")
	tip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	h.app.session.Reload()
	h.drain()
	openMultiReplay(t, h, []string{s1, s2, s3}, []string{"s1 add file", "s2 rewrite f", "s3 add file"}, "cherry-pick")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	st := h.app.session.Snapshot().Status
	if st.State != "cherry-pick" || !st.Conflicted() {
		t.Fatalf("fixture: no conflicting cherry-pick on the server: %+v", st)
	}
	if st.Operation != s2 {
		t.Fatalf("operation target = %q, want the middle commit %q", st.Operation, s2)
	}
	if subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s")); subject != "s1 add file" {
		t.Fatalf("first pick missing before the conflict: subject %q", subject)
	}
	if head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD~1")); head != tip {
		t.Fatalf("first pick not on top of main's divergence: parent %q, want %q", head, tip)
	}

	srv.WriteFile(t, repo.Path, "f.txt", []byte("resolved\n"))
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Mark Resolved f.txt"); err != nil {
		t.Fatalf("click Mark Resolved f.txt: %v", err)
	}
	h.drain()
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Continue Operation"); !ok || btn.Disabled {
		t.Fatalf("Continue Operation after staging = %+v found=%v, want enabled", btn, ok)
	}
	if err := h.ui.Click("Continue Operation"); err != nil {
		t.Fatalf("click Continue Operation: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("continue of the multi cherry-pick on the Linux server failed: %v", err)
	}
	subjects = quickRemoteSubjects(t, srv, repo.Path)
	if !slices.Equal(subjects[:3], []string{"s3 add file", "s2 rewrite f", "s1 add file"}) {
		t.Fatalf("server log after continue = %v, want the three picks on top", subjects[:5])
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "resolved\n" {
		t.Fatalf("server f.txt after continue = %q, want resolved", string(got))
	}
	if got := srv.ReadFile(t, repo.Path, "s3.txt"); string(got) != "side three\n" {
		t.Fatalf("server s3.txt after continue = %q, want side three", string(got))
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after continue: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("session state after continue = %q, want empty", got)
	}
	bannerGone(t, h)
}
