package git

// Tests of CommitOptions.NoVerify: a failing pre-commit or commit-msg hook
// blocks the commit it guards, the option carries --no-verify past both for
// a plain commit and an amend, and a commit without the option never passes
// the flag. Hooks live only in the test's own temporary repositories.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// hookRecordingExecutor wraps one executor and records every invocation's
// arguments, for the assertions on the exact commit command line.
type hookRecordingExecutor struct {
	real Executor
	mu   sync.Mutex
	args [][]string
}

func (e *hookRecordingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	e.mu.Lock()
	e.args = append(e.args, append([]string(nil), args...))
	e.mu.Unlock()
	return e.real.Run(ctx, stdin, args...)
}

func (e *hookRecordingExecutor) Describe() string { return e.real.Describe() }

// commitInvocations returns the argument lists of the recorded git commit
// runs.
func (e *hookRecordingExecutor) commitInvocations() [][]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out [][]string
	for _, args := range e.args {
		if len(args) > 0 && args[0] == "commit" {
			out = append(out, append([]string(nil), args...))
		}
	}
	return out
}

// writeTestHook installs an executable hook in the repository's own hooks
// directory and nowhere else.
func writeTestHook(t *testing.T, dir, name, script string) {
	t.Helper()
	path := filepath.Join(dir, ".git", "hooks", name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write hook %s: %v", name, err)
	}
}

// initHookRepo builds one repository with an initial commit, so amends have
// a HEAD to rewrite.
func initHookRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

// stageHookWork writes and stages one file so the commit has content.
func stageHookWork(t *testing.T, dir, name string) {
	t.Helper()
	writeFile(t, dir, name, "work\n")
	gitRun(t, dir, "add", name)
}

func TestCommitNoVerifyPreCommitHook(t *testing.T) {
	dir := initHookRepo(t)
	writeTestHook(t, dir, "pre-commit", "#!/bin/sh\nprintf '%s\\n' 'pre-commit refusing' >&2\nexit 1\n")
	r := New(&LocalExecutor{Dir: dir})

	stageHookWork(t, dir, "blocked.txt")
	err := r.CommitWith("blocked work", false, CommitOptions{})
	if err == nil {
		t.Fatal("commit succeeded past a failing pre-commit hook")
	}
	if !strings.Contains(err.Error(), "pre-commit refusing") {
		t.Fatalf("the hook's output is missing from the error: %v", err)
	}
	if out, lookErr := r.Log(LogOptions{Limit: 1, Revs: []string{"HEAD"}}); lookErr != nil || len(out) != 1 || out[0].Subject != "initial" {
		t.Fatalf("the blocked commit still landed: %+v %v", out, lookErr)
	}

	stageHookWork(t, dir, "allowed.txt")
	if err := r.CommitWith("allowed work", false, CommitOptions{NoVerify: true}); err != nil {
		t.Fatalf("commit with NoVerify blocked by the hook: %v", err)
	}
	if out, lookErr := r.Log(LogOptions{Limit: 1, Revs: []string{"HEAD"}}); lookErr != nil || len(out) != 1 || out[0].Subject != "allowed work" {
		t.Fatalf("the NoVerify commit did not land: %+v %v", out, lookErr)
	}
}

func TestCommitNoVerifyCommitMsgHook(t *testing.T) {
	dir := initHookRepo(t)
	writeTestHook(t, dir, "commit-msg", "#!/bin/sh\nprintf '%s\\n' 'commit-msg refusing' >&2\nexit 1\n")
	r := New(&LocalExecutor{Dir: dir})

	stageHookWork(t, dir, "blocked.txt")
	err := r.CommitWith("blocked work", false, CommitOptions{})
	if err == nil {
		t.Fatal("commit succeeded past a failing commit-msg hook")
	}
	if !strings.Contains(err.Error(), "commit-msg refusing") {
		t.Fatalf("the hook's output is missing from the error: %v", err)
	}

	stageHookWork(t, dir, "allowed.txt")
	if err := r.CommitWith("allowed work", false, CommitOptions{NoVerify: true}); err != nil {
		t.Fatalf("commit with NoVerify blocked by the hook: %v", err)
	}
	if out, lookErr := r.Log(LogOptions{Limit: 1, Revs: []string{"HEAD"}}); lookErr != nil || len(out) != 1 || out[0].Subject != "allowed work" {
		t.Fatalf("the NoVerify commit did not land: %+v %v", out, lookErr)
	}
}

func TestCommitNoVerifyAmend(t *testing.T) {
	dir := initHookRepo(t)
	writeTestHook(t, dir, "pre-commit", "#!/bin/sh\nprintf '%s\\n' 'pre-commit refusing' >&2\nexit 1\n")
	writeTestHook(t, dir, "commit-msg", "#!/bin/sh\nprintf '%s\\n' 'commit-msg refusing' >&2\nexit 1\n")
	r := New(&LocalExecutor{Dir: dir})

	stageHookWork(t, dir, "amend.txt")
	err := r.CommitWith("amended work", true, CommitOptions{})
	if err == nil {
		t.Fatal("amend succeeded past failing hooks")
	}
	if !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("the hook's output is missing from the error: %v", err)
	}

	if err := r.CommitWith("amended work", true, CommitOptions{NoVerify: true}); err != nil {
		t.Fatalf("amend with NoVerify blocked by the hooks: %v", err)
	}
	if msg, lookErr := r.LastMessage(); lookErr != nil || strings.TrimSpace(msg) != "amended work" {
		t.Fatalf("the NoVerify amend did not land: %q %v", msg, lookErr)
	}
}

func TestCommitWithoutNoVerifyPassesNoFlag(t *testing.T) {
	dir := initHookRepo(t)
	rec := &hookRecordingExecutor{real: &LocalExecutor{Dir: dir}}
	r := New(rec)

	stageHookWork(t, dir, "plain.txt")
	if err := r.CommitWith("plain work", false, CommitOptions{}); err != nil {
		t.Fatalf("plain commit: %v", err)
	}
	stageHookWork(t, dir, "skip.txt")
	if err := r.CommitWith("skipped hooks work", false, CommitOptions{NoVerify: true}); err != nil {
		t.Fatalf("NoVerify commit: %v", err)
	}

	commits := rec.commitInvocations()
	if len(commits) != 2 {
		t.Fatalf("recorded %d git commit invocations, want 2: %v", len(commits), commits)
	}
	for _, arg := range commits[0] {
		if arg == "--no-verify" {
			t.Fatalf("the plain commit carried --no-verify: %q", strings.Join(commits[0], " "))
		}
	}
	found := false
	for _, arg := range commits[1] {
		if arg == "--no-verify" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the NoVerify commit missed --no-verify: %q", strings.Join(commits[1], " "))
	}
}
