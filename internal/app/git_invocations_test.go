package app

import (
	"slices"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// Counting what git ran.
//
// Two observation points exist, and each has one trap:
//
//   - The executor. installGitRecorder (or recordingOpenRepoFn before the
//     open) wraps the repository's executor with wrapRecordingExecutor,
//     which records every invocation with no capacity limit and keeps the
//     Worktree, RunShell and DirPath methods the working-tree reads and the
//     remote-shell paths type-assert on. A wrapper cannot carry the askpass
//     binding, though: ops.RepoWithAskPass switches on the concrete executor
//     type, so flows needing a password or an encrypted key must not be
//     wrapped.
//   - The command log. It survives ops.RepoWithAskPass (WithExecutor keeps it),
//     but holds only git.MaxLoggedCommands records and counts the rest as
//     dropped. requireLogNoGit and logCount run requireCommandLogComplete
//     first, so a drop fails the test instead of hiding a command.
//
// Matchers built by gitCall skip the leading -c key=value pairs the app's
// script probes and filters prepend, so they read the subcommand itself.

// installGitRecorder wraps the open repository's executor with a recorder.
// Writes run on shallow copies of the repository that share its executor,
// so the recorder sees reads and writes alike. The cleanup waits for the
// workers before restoring the executor.
func installGitRecorder(t *testing.T, h *testHarness) *commandRecorder {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("no open repository to record")
	}
	rec := &commandRecorder{}
	real := repo.Exec
	repo.Exec = wrapRecordingExecutor(real, rec)
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		repo.Exec = real
	})
	return rec
}

// mark is the number of invocations recorded so far, for countSince.
func (r *commandRecorder) mark() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.args)
}

// countSince counts the invocations recorded after mark that match accepts.
func (r *commandRecorder) countSince(mark int, match func(args []string) bool) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, args := range r.args[mark:] {
		if match(args) {
			n++
		}
	}
	return n
}

// calls copies the recorded invocations that match accepts, or every one
// when match is nil, so a test can read their arguments.
func (r *commandRecorder) calls(match func(args []string) bool) [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [][]string
	for _, args := range r.args {
		if match == nil || match(args) {
			out = append(out, append([]string(nil), args...))
		}
	}
	return out
}

// gitCall matches invocations of the git subcommand sub, past any leading
// -c or -C pairs, whose arguments also hold every one of with.
func gitCall(sub string, with ...string) func(args []string) bool {
	return func(args []string) bool {
		if !gitSubcommandIs(args, sub) {
			return false
		}
		for _, w := range with {
			if !slices.Contains(args, w) {
				return false
			}
		}
		return true
	}
}

// logCount counts the records of l that match accepts, after failing the
// test if l dropped any.
func logCount(t *testing.T, l *git.CommandLog, match func(args []string) bool) int {
	t.Helper()
	requireCommandLogComplete(t, l)
	records, _ := l.Snapshot()
	n := 0
	for _, r := range records {
		if match(r.Args) {
			n++
		}
	}
	return n
}

// requireLogNoGit fails the test if l dropped records or holds one that
// match accepts; what names the command in the failure.
func requireLogNoGit(t *testing.T, l *git.CommandLog, match func(args []string) bool, what string) {
	t.Helper()
	if n := logCount(t, l, match); n != 0 {
		records, _ := l.Snapshot()
		var ran [][]string
		for _, r := range records {
			if match(r.Args) {
				ran = append(ran, r.Args)
			}
		}
		t.Fatalf("%s ran %d time(s), want never: %q", what, n, ran)
	}
}
