package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// failFirstDiffCommand matches the git diff invocations of the guarded
// write's diff re-read.
func failFirstDiffCommand(args []string) bool {
	return len(args) > 0 && args[0] == "diff"
}

// Confirming Discard Hunk while re-reading the diff fails reports the error
// and never writes: no git apply runs, the working tree keeps the edit byte
// for byte, and the index and status are exactly as before the confirmation.
func TestDiffLinesReadFailureDiscardHunk(t *testing.T) {
	repo := twoChangeFixture(t, "dlrf-hunk")

	h, cmdLog := openLoggedChangesHarness(t, repo)
	mustClick(t, h, "Unstaged a.txt")
	h.drain()

	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Discard Hunk")
	h.ui.Frame()
	if !h.ui.HasText("Discard this hunk of a.txt?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	injected := fmt.Errorf("injected diff read failure")
	installFailFirstExecutor(t, h, failFirstDiffCommand, injected)

	wantTree := readWorktreeFile(t, repo, "a.txt")
	wantIndex := indexContent(t, repo, "a.txt")
	wantStatus := repo.Git("status", "--porcelain")
	wantCached := repo.Git("diff", "--cached")
	appliesBefore := countGitApplies(cmdLog)

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "injected diff read failure") {
		t.Fatalf("discard hunk error = %v, want the injected diff read failure", err)
	}
	if !h.ui.HasText("injected diff read failure") {
		t.Fatalf("read failure not visible in the page; texts=%q", h.ui.Texts())
	}
	if got := countGitApplies(cmdLog); got != appliesBefore {
		t.Fatalf("git apply ran despite the failed diff read: %d applies before, %d after", appliesBefore, got)
	}
	if got := readWorktreeFile(t, repo, "a.txt"); got != wantTree {
		t.Fatalf("working tree changed despite the failed read: before\n%q\nafter\n%q", wantTree, got)
	}
	if got := indexContent(t, repo, "a.txt"); got != wantIndex {
		t.Fatalf("index changed despite the failed read: before\n%q\nafter\n%q", wantIndex, got)
	}
	if got := repo.Git("status", "--porcelain"); got != wantStatus {
		t.Fatalf("status changed despite the failed read: before %q after %q", wantStatus, got)
	}
	if got := repo.Git("diff", "--cached"); got != wantCached {
		t.Fatalf("staged diff changed despite the failed read: before %q after %q", wantCached, got)
	}
}

// Confirming Discard Lines while re-reading the diff fails reports the error
// and never writes: no git apply runs and the selected lines stay in the
// working tree exactly as they were, the index untouched.
func TestDiffLinesReadFailureDiscardLines(t *testing.T) {
	repo := newGitRepo(t, "dlrf-lines")
	repo.CommitFile("a.txt", linesText("one", "two", "three", "four", "five", "six", "seven"), "initial")
	repo.WriteFile("a.txt", linesText("one", "two", "THREE", "four-NEW", "five", "six", "seven"))

	h, cmdLog := openLoggedChangesHarness(t, repo)
	mustClick(t, h, "Unstaged a.txt")
	h.drain()

	clickDiffLineGutter(t, h, ui.RoleInsertion, "THREE", false)
	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Discard Lines")
	h.ui.Frame()
	if !h.ui.HasText("Do you want to discard the changes in the selected lines?") {
		t.Fatalf("discard lines confirmation did not open; texts=%q", h.ui.Texts())
	}

	injected := fmt.Errorf("injected diff read failure")
	installFailFirstExecutor(t, h, failFirstDiffCommand, injected)

	wantTree := readWorktreeFile(t, repo, "a.txt")
	wantIndex := indexContent(t, repo, "a.txt")
	wantStatus := repo.Git("status", "--porcelain")
	wantCached := repo.Git("diff", "--cached")
	appliesBefore := countGitApplies(cmdLog)

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "injected diff read failure") {
		t.Fatalf("discard lines error = %v, want the injected diff read failure", err)
	}
	if !h.ui.HasText("injected diff read failure") {
		t.Fatalf("read failure not visible in the page; texts=%q", h.ui.Texts())
	}
	if got := countGitApplies(cmdLog); got != appliesBefore {
		t.Fatalf("git apply ran despite the failed diff read: %d applies before, %d after", appliesBefore, got)
	}
	if got := readWorktreeFile(t, repo, "a.txt"); got != wantTree {
		t.Fatalf("working tree changed despite the failed read: before\n%q\nafter\n%q", wantTree, got)
	}
	if got := indexContent(t, repo, "a.txt"); got != wantIndex {
		t.Fatalf("index changed despite the failed read: before\n%q\nafter\n%q", wantIndex, got)
	}
	if got := repo.Git("status", "--porcelain"); got != wantStatus {
		t.Fatalf("status changed despite the failed read: before %q after %q", wantStatus, got)
	}
	if got := repo.Git("diff", "--cached"); got != wantCached {
		t.Fatalf("staged diff changed despite the failed read: before %q after %q", wantCached, got)
	}
}

// Over loopback SSH the same protection holds: confirming Discard Hunk with
// the diff re-read failing reports the error on the server repository and
// leaves its working tree, index and status exactly as they were.
func TestDiffLinesReadFailureDiscardHunkLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}

	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\ntwelve\nthirteen\nfourteen\n"))
	srv.RunGit(t, repo.Path, "add", "--", "a.txt")
	srv.RunGit(t, repo.Path, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "lines")
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\nTHREE\nfour\nfive\nsix\nseven\neight\nnine\nten\neleven\nTWELVE\nthirteen\nfourteen\n"))
	h.app.session.Reload()
	h.drain()

	mustClick(t, h, "Unstaged a.txt")
	h.drain()
	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Discard Hunk")
	h.ui.Frame()
	if !h.ui.HasText("Discard this hunk of a.txt?") {
		t.Fatalf("discard confirmation did not open; texts=%q", h.ui.Texts())
	}

	injected := fmt.Errorf("injected SSH diff read failure")
	installFailFirstExecutor(t, h, failFirstDiffCommand, injected)

	wantTree := string(srv.ReadFile(t, repo.Path, "a.txt"))
	wantIndex := srv.RunGit(t, repo.Path, "show", ":a.txt")
	wantStatus := srv.RunGit(t, repo.Path, "status", "--porcelain")
	wantCached := srv.RunGit(t, repo.Path, "diff", "--cached")

	mustClick(t, h, "Confirm Discard")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil || !strings.Contains(err.Error(), "injected SSH diff read failure") {
		t.Fatalf("SSH discard hunk error = %v, want the injected diff read failure", err)
	}
	if !h.ui.HasText("injected SSH diff read failure") {
		t.Fatalf("read failure not visible in the page; texts=%q", h.ui.Texts())
	}
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != wantTree {
		t.Fatalf("SSH working tree changed despite the failed read: before\n%q\nafter\n%q", wantTree, got)
	}
	if got := srv.RunGit(t, repo.Path, "show", ":a.txt"); got != wantIndex {
		t.Fatalf("SSH index changed despite the failed read: before\n%q\nafter\n%q", wantIndex, got)
	}
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain"); got != wantStatus {
		t.Fatalf("SSH status changed despite the failed read: before %q after %q", wantStatus, got)
	}
	if got := srv.RunGit(t, repo.Path, "diff", "--cached"); got != wantCached {
		t.Fatalf("SSH staged diff changed despite the failed read: before %q after %q", wantCached, got)
	}
}
