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
// unmoved. A conflicted rebase leaves every byte and state file untouched
// when Abort is canceled, and confirming Abort through the banner returns the
// feature ref, the working tree and the index to the pre-rebase state with no
// rebase state directory left.
func TestConfiguredLinuxRebase(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// Clean replay fixture: reuse remoteRebaseDiverged and add a second
	// commit on feature whose path carries a space and non-ASCII characters.
	f1, mainTip := remoteRebaseDiverged(t, srv, repo.Path)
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
	if subj1 := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s", new1)); subj1 != "feature work" {
		t.Fatalf("server replayed first commit subject = %q, want feature work", subj1)
	}
	if subj2 := strings.TrimSpace(srv.RunGit(t, repo.Path, "log", "-1", "--format=%s", newTip)); subj2 != "feature two 说明" {
		t.Fatalf("server replayed second commit subject = %q, want feature two 说明", subj2)
	}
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
	if got := srv.ReadFile(t, repo.Path, "main.txt"); string(got) != "main work\n" {
		t.Fatalf("server main.txt after rebase = %q, want main work", string(got))
	}
	if got := srv.ReadFile(t, repo.Path, "base.txt"); string(got) != "base\n" {
		t.Fatalf("server base.txt after rebase = %q, want base", string(got))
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

	// Rebuild the conflict topology with remoteRebaseConflict so both sides
	// rewrite the same line of f.txt: feature replays onto main and stops on
	// a conflict. Keep an untracked file on disk to prove Abort restores only
	// tracked state and leaves unrelated files untouched.
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	srv.RunGit(t, repo.Path, "branch", "-D", "feature")
	featureTip2, mainTip2 := remoteRebaseConflict(t, srv, repo.Path)
	srv.WriteFile(t, repo.Path, "keep-untracked.txt", []byte("leave untouched\n"))
	fBefore := srv.ReadFile(t, repo.Path, "f.txt")
	indexTreeBefore := strings.TrimSpace(srv.RunGit(t, repo.Path, "write-tree"))
	h.app.session.Reload()
	h.drain()

	// Confirming the rebase stops on the conflict; canceling Abort leaves the
	// server's rebase state and conflicted bytes intact, and confirming Abort
	// restores the branch, index and working tree byte for byte.
	openRebaseDialogFromBranch(t, h, "main")
	drainRebaseInspection(t, h)
	if err := h.ui.Click("Confirm Rebase"); err != nil {
		t.Fatalf("click Confirm Rebase: %v", err)
	}
	h.drain()
	if !clRebaseInProgress(t, srv, repo.Path) {
		t.Fatal("fixture: no rebase state directory on the server during the conflict")
	}
	unmergedDuringConflict := srv.RunGit(t, repo.Path, "ls-files", "-u")
	if !strings.Contains(unmergedDuringConflict, "f.txt") {
		t.Fatalf("fixture: server ls-files -u missing f.txt during rebase conflict: %q", unmergedDuringConflict)
	}
	st := h.app.session.Snapshot().Status
	if st.State != "rebase" || !st.Conflicted() {
		t.Fatalf("fixture: rebase on the server did not stop on a conflict: %+v", st)
	}
	conflictedBytes := srv.ReadFile(t, repo.Path, "f.txt")

	// Cancel on the Abort confirmation leaves the conflict, index, refs and
	// untracked file completely untouched.
	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Abort rebase?") {
		t.Fatalf("abort rebase confirmation missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel on abort rebase confirmation: %v", err)
	}
	h.ui.Frame()
	if hasExactText(h.ui, "Abort rebase?") {
		t.Fatal("abort rebase confirmation still open after Cancel")
	}
	h.drain()
	if !clRebaseInProgress(t, srv, repo.Path) {
		t.Fatal("Cancel removed the server rebase state directory")
	}
	if got := srv.RunGit(t, repo.Path, "ls-files", "-u"); got != unmergedDuringConflict {
		t.Fatalf("Cancel altered server unmerged index entries:\nbefore %q\nafter  %q", unmergedDuringConflict, got)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != string(conflictedBytes) {
		t.Fatalf("Cancel altered server f.txt:\nbefore %q\nafter  %q", string(conflictedBytes), string(got))
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "feature")); got != featureTip2 {
		t.Fatalf("Cancel moved server feature: %q, want %q", got, featureTip2)
	}
	if got := srv.ReadFile(t, repo.Path, "keep-untracked.txt"); string(got) != "leave untouched\n" {
		t.Fatalf("Cancel altered server keep-untracked.txt: %q", string(got))
	}

	// Confirm Abort: branch, HEAD, index tree and working tree all return byte
	// for byte to pre-rebase state, and the untracked file survives.
	if err := h.ui.Click("Abort Operation"); err != nil {
		t.Fatalf("click Abort Operation again: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Abort rebase?") {
		t.Fatalf("abort rebase confirmation missing on second open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Confirm Abort"); err != nil {
		t.Fatalf("click Confirm Abort: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("rebase abort on the Linux server failed: %v", err)
	}

	if branch := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "--abbrev-ref", "HEAD")); branch != "feature" {
		t.Fatalf("server checked out branch after abort = %q, want feature", branch)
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
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "ls-files", "-u")); out != "" {
		t.Fatalf("server unmerged entries survived the abort: %q", out)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "write-tree")); got != indexTreeBefore {
		t.Fatalf("server index tree after abort = %q, want pre-rebase %q", got, indexTreeBefore)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--cached"); out != "" {
		t.Fatalf("server staged diff non-empty after abort: %q", out)
	}
	if out := srv.RunGit(t, repo.Path, "diff"); out != "" {
		t.Fatalf("server working tree diff non-empty after abort: %q", out)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != string(fBefore) {
		t.Fatalf("server f.txt after abort = %q, want pre-rebase %q", string(got), string(fBefore))
	}
	if got := srv.ReadFile(t, repo.Path, "keep-untracked.txt"); string(got) != "leave untouched\n" {
		t.Fatalf("server keep-untracked.txt after abort = %q, want leave untouched", string(got))
	}
	if out := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); out != "?? keep-untracked.txt" {
		t.Fatalf("server status after abort = %q, want only untracked keep-untracked.txt", out)
	}
	if clRebaseInProgress(t, srv, repo.Path) {
		t.Fatal("server rebase state directory survived the abort")
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("session state after abort = %q, want empty", got)
	}
	mergeBannerGone(t, h)
}
