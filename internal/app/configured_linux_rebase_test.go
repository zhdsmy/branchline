package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clRebaseInProgress reports whether the server repository carries an
// interrupted rebase, checking both state directories because the merge
// backend (rebase-merge) and the am backend (rebase-apply) of different Git
// versions leave different ones.
func clRebaseInProgress(t *testing.T, srv *sshtest.Target, dir string) bool {
	t.Helper()
	return remotePathExists(t, srv, dir, ".git/rebase-merge") || remotePathExists(t, srv, dir, ".git/rebase-apply")
}

// Rebase on a configured Linux SSH container (sshlab): the sidebar rebase
// dialog replays the feature branch's two commits — one adding a file whose
// name has a space and non-ASCII characters — on top of the main tip with
// byte-identical diffs, a merge base equal to the main tip and main itself
// unmoved. A conflicted rebase, aborted through the banner's real Abort
// confirmation, returns the feature ref, the working tree and the index to
// the pre-rebase state with no rebase state directory left.
func TestConfiguredLinuxRebase(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// Clean replay fixture: feature branched off the base, both sides ahead.
	srv.WriteFile(t, repo.Path, "base.txt", []byte("base\n"))
	srv.RunGit(t, repo.Path, "add", "--", "base.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "base commit")
	srv.RunGit(t, repo.Path, "branch", "feature")
	mainTip := remoteCommitFile(t, srv, repo.Path, "main.txt", "main work\n", "main work")
	srv.RunGit(t, repo.Path, "checkout", "-q", "feature")
	f1 := remoteCommitFile(t, srv, repo.Path, "feature.txt", "feature work\n", "feature one")
	f2 := remoteCommitFile(t, srv, repo.Path, "docs/说明 one.txt", "说明内容\n", "feature two 说明")
	featureTip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature"))
	if featureTip != f2 {
		t.Fatalf("fixture: feature tip = %q, want %q", featureTip, f2)
	}
	diff1Before := srv.RunGit(t, repo.Path, "diff", f1+"^", f1)
	diff2Before := srv.RunGit(t, repo.Path, "diff", f2+"^", f2)

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Clean replay: both feature commits land on top of the main tip.
	openRebaseDialogFromBranch(t, h, "main")
	drainRebaseInspection(t, h)
	if err := h.ui.Click("Confirm Rebase"); err != nil {
		t.Fatalf("click Confirm Rebase: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("clean rebase on the Linux server failed: %v", err)
	}

	newTip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature"))
	if newTip == featureTip {
		t.Fatalf("server feature did not move after rebase: %q", newTip)
	}
	if base := strings.TrimSpace(srv.RunGit(t, repo.Path, "merge-base", "main", "feature")); base != mainTip {
		t.Fatalf("server merge-base of main and feature = %q, want main tip %q", base, mainTip)
	}
	if grandparent := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature~2")); grandparent != mainTip {
		t.Fatalf("server feature~2 after rebase = %q, want main tip %q", grandparent, mainTip)
	}
	if count := srv.RunGit(t, repo.Path, "rev-list", "--count", mainTip+"..feature"); count != "2" {
		t.Fatalf("server replayed commit count = %q, want 2", count)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main")); got != mainTip {
		t.Fatalf("server main moved by the rebase: %q, want %q", got, mainTip)
	}
	new1 := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature~1"))
	if diff1After := srv.RunGit(t, repo.Path, "diff", new1+"^", new1); diff1After != diff1Before {
		t.Fatalf("server replayed first commit diff changed:\nbefore %q\nafter  %q", diff1Before, diff1After)
	}
	if diff2After := srv.RunGit(t, repo.Path, "diff", newTip+"^", newTip); diff2After != diff2Before {
		t.Fatalf("server replayed second commit diff changed:\nbefore %q\nafter  %q", diff2Before, diff2After)
	}
	if got := srv.RunGit(t, repo.Path, "show", newTip+":docs/说明 one.txt"); got != "说明内容" {
		t.Fatalf("server committed docs/说明 one.txt = %q, want 说明内容", got)
	}
	if got := srv.ReadFile(t, repo.Path, "docs/说明 one.txt"); string(got) != "说明内容\n" {
		t.Fatalf("server working tree docs/说明 one.txt = %q, want 说明内容", string(got))
	}
	if got := srv.ReadFile(t, repo.Path, "feature.txt"); string(got) != "feature work\n" {
		t.Fatalf("server feature.txt after rebase = %q, want feature work", string(got))
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree dirty after rebase: %q", out)
	}
	if clRebaseInProgress(t, srv, repo.Path) {
		t.Fatal("server rebase state directory exists after the clean rebase")
	}
	if branch := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD")); branch != "feature" {
		t.Fatalf("server checked out branch after rebase = %q, want feature", branch)
	}

	// Rebuild the same topology so both sides rewrite the same line of f.txt:
	// feature replays onto main and stops on a conflict.
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	srv.WriteFile(t, repo.Path, "f.txt", []byte("line\n"))
	srv.RunGit(t, repo.Path, "add", "--", "f.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "f base")
	fBase := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	mainTip2 := remoteCommitFile(t, srv, repo.Path, "f.txt", "main\n", "main edits")
	srv.RunGit(t, repo.Path, "checkout", "-q", "-B", "feature", fBase)
	featureTip2 := remoteCommitFile(t, srv, repo.Path, "f.txt", "feature\n", "feature edits")
	fBefore := srv.ReadFile(t, repo.Path, "f.txt")
	h.app.session.Reload()
	h.drain()

	// Confirming the rebase stops on the conflict; the abort confirmation is
	// driven through the banner's real buttons.
	openRebaseDialogFromBranch(t, h, "main")
	drainRebaseInspection(t, h)
	if err := h.ui.Click("Confirm Rebase"); err != nil {
		t.Fatalf("click Confirm Rebase: %v", err)
	}
	h.drain()
	st := h.app.session.Snapshot().Status
	if st.State != "rebase" || !st.Conflicted() {
		t.Fatalf("fixture: rebase on the server did not stop on a conflict: %+v", st)
	}
	if !clRebaseInProgress(t, srv, repo.Path) {
		t.Fatal("fixture: no rebase state directory on the server during the conflict")
	}

	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Abort rebase?") {
		t.Fatalf("abort rebase confirmation missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("rebase abort on the Linux server failed: %v", err)
	}

	if head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature")); head != featureTip2 {
		t.Fatalf("server feature after abort = %q, want pre-rebase %q", head, featureTip2)
	}
	if head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); head != featureTip2 {
		t.Fatalf("server HEAD after abort = %q, want pre-rebase %q", head, featureTip2)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main")); got != mainTip2 {
		t.Fatalf("server main moved by the aborted rebase: %q, want %q", got, mainTip2)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != string(fBefore) {
		t.Fatalf("server f.txt after abort = %q, want pre-rebase %q", string(got), string(fBefore))
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "" {
		t.Fatalf("server working tree or index dirty after abort: %q", out)
	}
	if clRebaseInProgress(t, srv, repo.Path) {
		t.Fatal("server rebase state directory survived the abort")
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("session state after abort = %q, want empty", got)
	}
	mergeBannerGone(t, h)
}
