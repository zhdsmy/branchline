package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Cherry-pick and Revert on a configured Linux SSH container (sshlab):
// through the History context menu's replay dialogs, picking the side
// branch's commit lands it on main as a new commit with the same diff and
// the original subject, -x appends the origin line, unchecking the commit
// option stages the diff without moving HEAD, and reverting a commit
// restores the tree to its parent's content. A conflicting pick, resolved
// on the server and staged through the real Mark Resolved button, concludes
// through Continue with the resolved bytes and no cherry-pick state left.
func TestConfiguredLinuxCherryPickRevert(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	c1, c2 := remoteReplayAdds(t, srv, repo.Path)

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Plain cherry-pick of the side branch's commit: one new commit on main
	// carrying the same diff and the original subject.
	parentBefore := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main"))
	openCherryPickDialog(t, h, c1, "add side file")
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("cherry-pick on the Linux server failed: %v", err)
	}
	if subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s")); subject != "add side file" {
		t.Fatalf("server new commit subject = %q, want add side file", subject)
	}
	if parent := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD^")); parent != parentBefore {
		t.Fatalf("server cherry-picked commit parent = %q, want pre-pick main %q", parent, parentBefore)
	}
	if diff := srv.RunGit(t, repo.Path, "diff", "HEAD^", "HEAD"); diff != srv.RunGit(t, repo.Path, "diff", c1+"^", c1) {
		t.Fatalf("server cherry-picked diff differs from the original commit: %q", diff)
	}
	if got := srv.ReadFile(t, repo.Path, "side.txt"); string(got) != "side\n" {
		t.Fatalf("server side.txt after pick = %q, want side", string(got))
	}
	if count := srv.RunGit(t, repo.Path, "rev-list", "--count", "HEAD"); count != "3" {
		t.Fatalf("server commit count after pick = %q, want 3", count)
	}

	// Undo the pick externally, then pick again with -x: the commit body
	// names the full hash of the original commit.
	srv.RunGit(t, repo.Path, "reset", "--hard", "-q", c2)
	h.app.session.Reload()
	h.drain()
	openCherryPickDialog(t, h, c1, "add side file")
	if err := h.ui.Click("Append origin commit SHA (-x)"); err != nil {
		t.Fatalf("tick -x checkbox: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("cherry-pick -x on the Linux server failed: %v", err)
	}
	if body := srv.RunGit(t, repo.Path, "log", "-1", "--format=%B"); !strings.Contains(body, "(cherry picked from commit "+c1+")") {
		t.Fatalf("server commit body missing the origin line: %q", body)
	}

	// Undo once more, then pick with Commit the changes unchecked: the diff
	// lands staged while HEAD stays at c2.
	srv.RunGit(t, repo.Path, "reset", "--hard", "-q", c2)
	h.app.session.Reload()
	h.drain()
	openCherryPickDialog(t, h, c1, "add side file")
	if err := h.ui.Click("Commit the changes"); err != nil {
		t.Fatalf("untick Commit the changes: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Cherry-pick"); err != nil {
		t.Fatalf("click Confirm Cherry-pick: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("cherry-pick --no-commit on the Linux server failed: %v", err)
	}
	if head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); head != c2 {
		t.Fatalf("server HEAD moved by the --no-commit pick: %q, want %q", head, c2)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); !strings.Contains(out, "side.txt") {
		t.Fatalf("server staged after --no-commit pick = %q, want side.txt", out)
	}
	if got := srv.ReadFile(t, repo.Path, "side.txt"); string(got) != "side\n" {
		t.Fatalf("server side.txt after --no-commit pick = %q, want side", string(got))
	}

	// Revert c2: one new commit backing the change out, the tree byte-equal
	// to the state before the reverted commit.
	srv.RunGit(t, repo.Path, "reset", "--hard", "-q", c2)
	h.app.session.Reload()
	h.drain()
	treeBeforeRevert := srv.RunGit(t, repo.Path, "rev-parse", c2+"^{tree}")
	openRevertDialog(t, h, c2, "add tip file")
	if err := h.ui.Click("Confirm Revert"); err != nil {
		t.Fatalf("click Confirm Revert: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("revert on the Linux server failed: %v", err)
	}
	if subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s")); subject != `Revert "add tip file"` {
		t.Fatalf("server revert subject = %q, want Revert \"add tip file\"", subject)
	}
	if parent := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD^")); parent != c2 {
		t.Fatalf("server revert commit parent = %q, want %q", parent, c2)
	}
	wantTree := srv.RunGit(t, repo.Path, "rev-parse", c2+"^^{tree}")
	if got := srv.RunGit(t, repo.Path, "rev-parse", "HEAD^{tree}"); got != wantTree {
		t.Fatalf("server tree after revert = %q, want the pre-reverted state %q (reverted commit tree %q)", got, wantTree, treeBeforeRevert)
	}
	if out := srv.RunGit(t, repo.Path, "status", "--porcelain", "--", "tip.txt"); strings.TrimSpace(out) != "" {
		t.Fatalf("server tip.txt still present after revert: %q", out)
	}
	if got := srv.ReadFile(t, repo.Path, "a.txt"); string(got) != "one\n" {
		t.Fatalf("server a.txt after revert = %q, want one", string(got))
	}

	// A conflicting cherry-pick: resolved on the server, staged through the
	// real Mark Resolved button, and concluded through Continue with the
	// resolved bytes and no cherry-pick state left.
	srv.RunGit(t, repo.Path, "reset", "--hard", "-q", c2)
	srv.WriteFile(t, repo.Path, "f.txt", []byte("line\n"))
	srv.RunGit(t, repo.Path, "add", "--", "f.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "f base")
	cp1 := remoteCommitFile(t, srv, repo.Path, "f.txt", "picked\n", "change f to picked")
	cp2 := remoteCommitFile(t, srv, repo.Path, "f.txt", "diverged\n", "change f to diverged")
	h.app.session.Reload()
	h.drain()

	triggerPickConflict(t, h, cp1, "change f to picked")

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
		t.Fatalf("cherry-pick continue on the Linux server failed: %v", err)
	}
	if subject := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s")); subject != "change f to picked" {
		t.Fatalf("server continued commit subject = %q, want change f to picked", subject)
	}
	if parent := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD^")); parent != cp2 {
		t.Fatalf("server continued commit parent = %q, want pre-pick %q", parent, cp2)
	}
	if got := srv.RunGit(t, repo.Path, "show", "HEAD:f.txt"); got != "resolved" {
		t.Fatalf("server committed f.txt = %q, want the resolved bytes", got)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "resolved\n" {
		t.Fatalf("server f.txt after continue = %q, want resolved", string(got))
	}
	if remoteRefExists(t, srv, repo.Path, "CHERRY_PICK_HEAD") {
		t.Fatal("server CHERRY_PICK_HEAD exists after the cherry-pick concluded")
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after continue: %q", out)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("session state after continue = %q, want empty", got)
	}
	bannerGone(t, h)
}
