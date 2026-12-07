package git_test

// Matrix tests of CommitBoxConfig: every case computes the commit box
// defaults twice in the same repository — once through the previous readers
// CommitTemplateText and CommitGPGSign, once through the merged read — and
// compares the template text, its error text and the signing answer
// verbatim, while a counting executor records the git invocations the merged
// read costs.

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// commitBoxOps is the matrix harness, shaped like the filter matrix's: the
// same cases run against a local repository, a loopback SSH server and a
// configured Linux host by feeding each leg's primitives.
type commitBoxOps struct {
	// initRepo creates a repository with one commit and returns its directory.
	initRepo func(t *testing.T, name string) string
	// appendConfig appends text to the repository's own .git/config, for the
	// forms git config cannot write: valueless keys and exact orderings.
	appendConfig func(t *testing.T, dir, text string)
	// writeFile writes text at an absolute path of the machine the repository
	// lives on.
	writeFile func(t *testing.T, path, text string)
	// writeInclude writes text as a scratch configuration file and returns
	// the absolute path to include.
	writeInclude func(t *testing.T, name, text string) string
	// scratchDir returns a fresh absolute directory path on the machine the
	// repository lives on.
	scratchDir func(t *testing.T) string
	// configWrite runs one git invocation inside dir through the leg's own
	// environment: valued keys, unsets and CLI-quoted values.
	configWrite func(t *testing.T, dir string, args ...string)
	// newRepo builds the repository connection the oracle reads through,
	// without the counter.
	newRepo func(t *testing.T, dir string) *git.Repo
	// newCountedRepo builds the connection the merged read is measured through.
	newCountedRepo func(t *testing.T, dir string) (*git.Repo, *commitBoxCounter)
}

// commitBoxCounter counts every git invocation reaching the executor, with
// no capacity bound.
type commitBoxCounter struct {
	real  git.Executor
	count atomic.Int64
}

func (e *commitBoxCounter) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	e.count.Add(1)
	return e.real.Run(ctx, stdin, args...)
}

func (e *commitBoxCounter) Describe() string { return e.real.Describe() }

// assertCommitBox answers the commit box question both ways in dir and
// compares verbatim: the oracle's template text, template error text and
// signing answer against the merged read's. wantGit is the exact number of
// git invocations the merged read may cost.
func assertCommitBox(t *testing.T, ops commitBoxOps, dir string, wantGit int64) {
	t.Helper()

	oracle := ops.newRepo(t, dir)
	wantTemplate, wantErr := oracle.CommitTemplateText()
	wantSign := oracle.CommitGPGSign()

	product, counter := ops.newCountedRepo(t, dir)
	got := product.CommitBoxConfig()

	if got.Template != wantTemplate {
		t.Fatalf("template = %q, oracle computed %q", got.Template, wantTemplate)
	}
	if errText(got.TemplateErr) != errText(wantErr) {
		t.Fatalf("template error = %q, oracle computed %q", errText(got.TemplateErr), errText(wantErr))
	}
	if got.GPGSign != wantSign {
		t.Fatalf("signing = %v, oracle computed %v", got.GPGSign, wantSign)
	}
	if count := counter.count.Load(); count != wantGit {
		t.Fatalf("git invocations of the merged read = %d, want %d", count, wantGit)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
