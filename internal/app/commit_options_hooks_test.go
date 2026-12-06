package app

// UI tests of the one-shot Skip Hooks toggle: the failing pre-commit hook
// blocks the ordinary commit, the toggle carries --no-verify past it for the
// next commit only, clears itself on success and holds on failure — and the
// push behind the commit still runs its pre-push hook, because --no-verify
// belongs to the commit alone.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// toggleSkipHooks opens the Options menu and chooses its Skip Hooks item.
func toggleSkipHooks(t *testing.T, h *testHarness) {
	t.Helper()
	openCommitOptionsMenu(t, h)
	if err := h.ui.ChooseMenuItem("Skip Hooks"); err != nil {
		t.Fatalf("choose Skip Hooks: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
}

// requireSkipHooksState asserts the one-shot toggle and its hint line.
func requireSkipHooksState(t *testing.T, h *testHarness, on bool) {
	t.Helper()
	h.ui.Frame()
	if got := h.app.changesView.skipHooks; got != on {
		t.Fatalf("skipHooks = %v, want %v", got, on)
	}
	if has := h.ui.HasText("Hooks will not run for this commit."); has != on {
		t.Fatalf("skip-hooks hint visible = %v, want %v; texts=%q", has, on, h.ui.Texts())
	}
}

// commitInvocationsOf returns the git commit argument lists the recorder
// saw.
func commitInvocationsOf(rec *commandRecorder) [][]string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var out [][]string
	for _, args := range rec.args {
		if gitSubcommandIs(args, "commit") {
			out = append(out, append([]string(nil), args...))
		}
	}
	return out
}

// A failing pre-commit hook blocks the commit through the box; ticking Skip
// Hooks commits past it with --no-verify on the command line, and the toggle
// has cleared itself for the commit after.
func TestSkipHooksCommitBypassesPreCommit(t *testing.T) {
	repo := newGitRepo(t, "cb-hooks-skip")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("work.txt", "work\n")
	writeTestAppHook(t, repo, "pre-commit", "#!/bin/sh\nprintf '%s\\n' 'pre-commit refusing' >&2\nexit 1\n")

	h, rec := openPushAfterHarness(t, repo)

	// Without the toggle the hook blocks: the error reaches the box.
	commitThroughBox(t, h, "blocked work")
	h.drain()
	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("the failing pre-commit hook did not block the commit")
	}
	if !strings.Contains(err.Error(), "pre-commit refusing") {
		t.Fatalf("the hook's output is missing from the box's error: %v", err)
	}
	if !h.ui.HasText("pre-commit refusing") {
		t.Fatalf("the hook error does not show; texts=%q", h.ui.Texts())
	}

	// The toggle shows its one-shot explanation and carries --no-verify.
	// work.txt stayed staged across the blocked commit, so the retry only
	// retypes the draft and clicks.
	toggleSkipHooks(t, h)
	requireSkipHooksState(t, h, true)

	typeCommitMessage(t, h, "hookless work")
	mustClick(t, h, "Commit")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the skip-hooks commit failed: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "hookless work" {
		t.Fatalf("the skip-hooks commit did not land: HEAD %q", subject)
	}

	commits := commitInvocationsOf(rec)
	if len(commits) != 2 {
		t.Fatalf("recorded %d commits, want the blocked one and the skipped one: %v", len(commits), commits)
	}
	for _, arg := range commits[0] {
		if arg == "--no-verify" {
			t.Fatalf("the first commit carried --no-verify before the toggle existed for it: %q", strings.Join(commits[0], " "))
		}
	}
	found := false
	for _, arg := range commits[1] {
		if arg == "--no-verify" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the skip-hooks commit missed --no-verify: %q", strings.Join(commits[1], " "))
	}

	// One shot: the toggle cleared itself and the hint is gone, so the next
	// commit hits the hook again.
	requireSkipHooksState(t, h, false)
	repo.WriteFile("work.txt", "more\n")
	h.app.session.Reload()
	h.drain()
	commitThroughBox(t, h, "blocked again")
	h.drain()
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the hook let the second untoggled commit through: Skip Hooks leaked past one commit")
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "hookless work" {
		t.Fatalf("the second commit landed past the hook: HEAD %q", subject)
	}
}

// A failing commit keeps the toggle: staged with a stale index lock in the
// way, the skip-hooks commit fails for a reason hooks have nothing to do
// with, the lock leaves, the retry succeeds, and only then the toggle
// clears.
func TestSkipHooksKeepsOnFailure(t *testing.T) {
	repo := newGitRepo(t, "cb-hooks-failkeep")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("work.txt", "work\n")

	h, _ := openPushAfterHarness(t, repo)
	toggleSkipHooks(t, h)
	requireSkipHooksState(t, h, true)

	// Stage first, then drop a stale index lock: the commit fails on it,
	// past anything a hook could do.
	mustClick(t, h, "Stage work.txt")
	h.drain()
	lock := filepath.Join(repo.Path(), ".git", "index.lock")
	if err := os.WriteFile(lock, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	typeCommitMessage(t, h, "unlucky work")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the index-locked commit reported success")
	}
	requireSkipHooksState(t, h, true)

	// Lock gone, same draft, same toggle: the retry lands and clears it.
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	mustClick(t, h, "Commit")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the retry failed: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "unlucky work" {
		t.Fatalf("the retried commit did not land: HEAD %q", subject)
	}
	requireSkipHooksState(t, h, false)
}

// Skip Hooks is the commit's alone: the push behind it still runs the
// pre-push hook, which writes its marker file as proof.
func TestSkipHooksPushAfterCommitStillRunsPrePush(t *testing.T) {
	repo := newGitRepo(t, "cb-hooks-prepush")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "work\n")
	writeTestAppHook(t, repo, "pre-commit", "#!/bin/sh\nexit 1\n")
	marker := filepath.Join(t.TempDir(), "pre-push-ran")
	writeTestAppHook(t, repo, "pre-push", "#!/bin/sh\ntouch "+shellQuoteForTest(marker)+"\nexit 0\n")

	h, _ := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	toggleSkipHooks(t, h)
	commitThroughBox(t, h, "hookless pushed work")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the commit with push failed: %v", err)
	}
	head := headOf(t, repo)
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("bare refs/heads/main = %q, want %q", got, head)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the pre-push hook never ran behind the skip-hooks commit: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "hookless pushed work" {
		t.Fatalf("the commit did not land: HEAD %q", subject)
	}
}

// Amending with Skip Hooks passes --no-verify alongside --amend past failing
// pre-commit and commit-msg hooks and clears the one-shot toggle afterwards.
func TestSkipHooksAmendBypassesHooks(t *testing.T) {
	repo := newGitRepo(t, "cb-hooks-amend")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("work.txt", "work\n")
	writeTestAppHook(t, repo, "pre-commit", "#!/bin/sh\nprintf '%s\\n' 'pre-commit refusing amend' >&2\nexit 1\n")
	writeTestAppHook(t, repo, "commit-msg", "#!/bin/sh\nprintf '%s\\n' 'commit-msg refusing amend' >&2\nexit 1\n")

	h, rec := openPushAfterHarness(t, repo)

	// Without Skip Hooks, the failing hooks block the amend.
	selectAmend(t, h)
	h.drain()
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "amended past hooks")
	mustClick(t, h, "Commit")
	h.drain()
	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("the failing hooks did not block the amend")
	}
	if !strings.Contains(err.Error(), "refusing amend") {
		t.Fatalf("hook output missing from amend error: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "initial commit" {
		t.Fatalf("blocked amend still landed: HEAD %q", subject)
	}

	// With Skip Hooks ticked, the amend passes --amend and --no-verify and clears the toggle.
	toggleSkipHooks(t, h)
	requireSkipHooksState(t, h, true)
	mustClick(t, h, "Commit")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("skip-hooks amend failed: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "amended past hooks" {
		t.Fatalf("skip-hooks amend did not update HEAD: %q", subject)
	}
	commits := commitInvocationsOf(rec)
	if len(commits) != 2 {
		t.Fatalf("recorded %d commit invocations, want 2: %v", len(commits), commits)
	}
	var hasAmend, hasNoVerify bool
	for _, arg := range commits[1] {
		if arg == "--amend" {
			hasAmend = true
		}
		if arg == "--no-verify" {
			hasNoVerify = true
		}
	}
	if !hasAmend || !hasNoVerify {
		t.Fatalf("skip-hooks amend args = %q, want both --amend and --no-verify", strings.Join(commits[1], " "))
	}
	requireSkipHooksState(t, h, false)
}

// shellQuoteForTest quotes one path for a hook script, enough for the
// temporary paths the tests build, which never hold single quotes.
func shellQuoteForTest(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
