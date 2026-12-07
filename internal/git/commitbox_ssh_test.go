package git_test

// The loopback SSH leg of the CommitBoxConfig matrix: transport-sensitive
// cases run against repositories of a loopback sshd — ~/ expansion under the
// server's HOME, remote include resolution, and broken-config fallback —
// while the local leg covers the full spelling and parsing matrix.

import (
	"path"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// serverCommitBoxOps implements the matrix harness for the repositories of
// one SSH target.
func serverCommitBoxOps(srv *sshtest.Target) commitBoxOps {
	return commitBoxOps{
		initRepo: func(t *testing.T, name string) string {
			t.Helper()
			return srv.InitRepo(t, name)
		},
		appendConfig: func(t *testing.T, dir, text string) {
			t.Helper()
			old := srv.ReadFile(t, dir, ".git/config")
			srv.WriteFile(t, dir, ".git/config", append(old, []byte(text)...))
		},
		writeFile: func(t *testing.T, p, text string) {
			t.Helper()
			srv.RunShellInput(t, "mkdir -p -- "+git.ShellQuote(path.Dir(p))+" && cat > "+git.ShellQuote(p), []byte(text))
		},
		writeInclude: func(t *testing.T, name, text string) string {
			t.Helper()
			scratch := srv.TempDir(t, "cb-inc")
			srv.WriteFile(t, scratch, name, []byte(text))
			return path.Join(scratch, name)
		},
		scratchDir: func(t *testing.T) string {
			t.Helper()
			return srv.TempDir(t, "cb-scratch")
		},
		configWrite: func(t *testing.T, dir string, args ...string) {
			t.Helper()
			srv.RunGit(t, dir, args...)
		},
		newRepo: func(t *testing.T, dir string) *git.Repo {
			t.Helper()
			return srv.Repo(t, dir)
		},
		newCountedRepo: func(t *testing.T, dir string) (*git.Repo, *commitBoxCounter) {
			t.Helper()
			ex := srv.Executor(t, dir)
			counter := &commitBoxCounter{real: ex}
			return git.New(counter), counter
		},
	}
}

// assertCommitBoxTildeTemplate runs the ~/ template case of one leg: the
// merged read cannot expand the tilde itself, so the template falls back to
// the typed --path read, and both sides answer the file inside HOME — which
// the caller pointed at a controlled directory. The non-empty stripped text
// assertion keeps the case honest: a HOME the expansion does not reach would
// read an error on both sides and compare vacuously equal.
func assertCommitBoxTildeTemplate(t *testing.T, ops commitBoxOps, homeDir string) {
	t.Helper()
	dir := ops.initRepo(t, "cb-tilde")
	ops.writeFile(t, path.Join(homeDir, "tpl.txt"), "# tilde\ntilde subject\n")
	ops.configWrite(t, dir, "config", "commit.template", "~/tpl.txt")
	// The merged read plus the fallback's typed path lookup, file read and
	// comment character lookup.
	assertCommitBox(t, ops, dir, 4)
	product, _ := ops.newCountedRepo(t, dir)
	got := product.CommitBoxConfig()
	if got.Template != "tilde subject" {
		t.Fatalf("~/ template = %q (err %v), want the file inside HOME: the expansion never reached it", got.Template, got.TemplateErr)
	}
}

// TestCommitBoxConfigMatrixLoopbackSSH runs the transport-sensitive cases of
// the CommitBoxConfig matrix against repositories of a loopback sshd, with
// the server's HOME under the test's control so the ~/ template case runs
// there too.
func TestCommitBoxConfigMatrixLoopbackSSH(t *testing.T) {
	home := t.TempDir()
	srv := sshtest.StartLoopback(t, sshtest.WithServerEnv("HOME", home))
	ops := serverCommitBoxOps(srv)
	t.Run("TildeTemplate", func(t *testing.T) {
		assertCommitBoxTildeTemplate(t, ops, home)
	})
	t.Run("TemplateThroughInclude", func(t *testing.T) {
		runCommitBoxTemplateThroughInclude(t, ops)
	})
	t.Run("BrokenConfigFallsBack", func(t *testing.T) {
		runCommitBoxBrokenConfigFallsBack(t, ops)
	})
}

// TestCommitBoxTildeTemplateLocal runs the ~/ template case on this machine
// with HOME pointed at a scratch directory.
func TestCommitBoxTildeTemplateLocal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	assertCommitBoxTildeTemplate(t, localCommitBoxOps(), home)
}
