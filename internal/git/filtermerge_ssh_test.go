package git_test

// The SSH legs of the merged filter-configuration matrix: the same cases as
// the local leg run against repositories of a loopback sshd, proving the
// merged read and the worktree-scope skip are transport-independent.

import (
	"path"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// serverFilterMergeOps implements the matrix harness for the repositories of
// one SSH target. appendConfig only ever targets the main repository's
// directory: a linked worktree's .git is a file, not a directory.
func serverFilterMergeOps(srv *sshtest.Target) filterMergeOps {
	return filterMergeOps{
		initRepo: func(t *testing.T, name string) string {
			t.Helper()
			return srv.InitRepo(t, name)
		},
		addLinkedWorktree: func(t *testing.T, dir, branch string) string {
			t.Helper()
			linked := srv.RootDir + "/fmwt-" + branch
			srv.RunGit(t, dir, "worktree", "add", "-q", "-b", branch, linked)
			return linked
		},
		appendConfig: func(t *testing.T, dir, text string) {
			t.Helper()
			old := srv.ReadFile(t, dir, ".git/config")
			srv.WriteFile(t, dir, ".git/config", append(old, []byte(text)...))
		},
		appendMainWorktreeConfig: func(t *testing.T, dir, text string) {
			t.Helper()
			full := dir + "/.git/config.worktree"
			script := "cat -- " + git.ShellQuote(full) + " 2>/dev/null || true"
			old := srv.RunShell(t, script)
			srv.RunShellInput(t, "cat > "+git.ShellQuote(full), append([]byte(old), []byte(text)...))
		},
		writeInclude: func(t *testing.T, name, text string) string {
			t.Helper()
			scratch := srv.TempDir(t, "fm-inc")
			srv.WriteFile(t, scratch, name, []byte(text))
			return path.Join(scratch, name)
		},
		configWrite: func(t *testing.T, dir string, args ...string) {
			t.Helper()
			srv.RunGit(t, dir, args...)
		},
		newRepo: func(t *testing.T, dir string) *git.Repo {
			t.Helper()
			return srv.Repo(t, dir)
		},
		newRecordingRepo: func(t *testing.T, dir string) (*git.Repo, *filterMergeRecorder) {
			t.Helper()
			ex := srv.Executor(t, dir)
			rec := newFilterMergeRecorder(ex)
			return git.New(rec), rec
		},
	}
}

// TestFilterMergeMatrixLoopbackSSH runs the merged filter-configuration
// matrix against repositories of a loopback sshd.
func TestFilterMergeMatrixLoopbackSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	runFilterMergeMatrix(t, serverFilterMergeOps(srv))
}
