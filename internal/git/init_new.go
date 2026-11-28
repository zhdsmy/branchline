package git

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
)

// InitNew creates the folder named name inside the executor's directory and
// initializes a Git repository there whose initial branch is branch, on this
// Mac or on the server of an SSH executor. The parent folder is created with
// the folders above it first, so it may not exist yet. A file or folder
// already named name is never initialized into — that is what Create
// Repository Here does — and never touched: the error names the collision.
// A git init that fails undoes what the create itself made — the .git the
// init wrote, and the folder when nothing else is in it — so fixing the
// toolchain and creating again is never refused as a collision with the
// create's own leftovers; anything else the folder holds keeps the folder.
// An empty branch means main. The answer is the working tree root the
// repository itself reports, which for a server path written with ~/ is the
// absolute home path the server answers.
func InitNew(ex Executor, name, branch string) (string, error) {
	if err := CheckCloneName(name); err != nil {
		return "", err
	}
	if branch == "" {
		branch = "main"
	}
	// The branch is validated before any folder exists, so a refusal leaves
	// nothing behind.
	if err := validateInitBranch(branch); err != nil {
		return "", err
	}
	if err := EnsureDir(ex); err != nil {
		return "", err
	}
	if pathExists(ex, name) {
		return "", fmt.Errorf("a file or folder named %q already exists", name)
	}
	child := childExecutor(ex, name)
	if child == nil {
		return "", fmt.Errorf("git init: this executor cannot create a folder")
	}
	if err := EnsureDir(child); err != nil {
		return "", err
	}
	repo := New(child)
	if err := repo.Init(branch); err != nil {
		// The failure is the answer either way: the cleanup is best effort,
		// and its own errors never replace the init's.
		_ = removeFailedInit(ex, name)
		return "", err
	}
	return repo.TopLevel()
}

// removeFailedInit undoes what the create of a failed git init made: the
// .git the init wrote is removed always, the folder itself only when it
// then stands empty — anything else in it was never the create's, so the
// folder and its content stay. The name passed git's folder-name check
// before any folder was made, as removeTree's does.
func removeFailedInit(ex Executor, name string) error {
	switch e := ex.(type) {
	case *LocalExecutor:
		dir := filepath.Join(e.Dir, name)
		_ = os.RemoveAll(filepath.Join(dir, ".git"))
		return os.Remove(dir)
	case *SSHExecutor:
		ctx, cancel := context.WithTimeout(context.Background(), quick)
		defer cancel()
		_, err := e.RunShell(ctx, "cd "+RemotePath(e.Dir)+" && rm -rf -- "+ShellQuote(name+"/.git")+" && rmdir -- "+ShellQuote(name))
		return err
	}
	return nil
}

// childExecutor is the executor of the folder named name inside the
// executor's own directory: a copy of it with only the directory moved,
// which keeps the git program, the login, the keys and every other setting
// of the parent. nil for an executor this package cannot descend into.
func childExecutor(ex Executor, name string) Executor {
	switch e := ex.(type) {
	case *LocalExecutor:
		child := *e
		child.Dir = filepath.Join(e.Dir, name)
		return &child
	case *SSHExecutor:
		child := *e
		child.Dir = path.Join(e.Dir, name)
		return &child
	}
	return nil
}
