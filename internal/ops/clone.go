package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// ExpandCloneHome expands a leading ~/ of the parent folder input, as the
// executors expand their directory.
func ExpandCloneHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

// CloneInto is the worker half of the clone: validate the parent folder,
// refuse an existing target without touching it, create the parent folder,
// and clone through an executor running in it. The answer is the clone's
// working tree root, rather than the target as typed: git resolves the
// symlinks of the parent folder, so adding the same repository through its
// canonical path afterwards finds the clone's entry. The returned error
// already reads for the user; the caller decides how much of it to show.
// The clone and the commands after it record into log, the Activity entry's.
func CloneInto(ctx context.Context, url, parentInput, name string, prefs store.Settings, ask *git.AskPass, creds []git.Credential, log *git.CommandLog) (string, error) {
	parent := ExpandCloneHome(parentInput)
	if !filepath.IsAbs(parent) {
		return "", fmt.Errorf("the parent folder must be an absolute path: %s", parentInput)
	}
	target := filepath.Join(parent, name)
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("%s already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("cannot look at %s: %w", target, err)
	}
	ex := store.Repo{Kind: store.Local, Path: parent}.ExecutorFor(prefs)
	if err := git.EnsureDir(ex); err != nil {
		return "", err
	}
	repo := RepoWithAskPass(git.New(ex), ask, creds).WithCommandLog(log)
	if err := repo.CloneInto(ctx, git.CloneOptions{URL: url, Name: name, Recurse: prefs.UpdateSubmodules}); err != nil {
		return "", err
	}
	topRepo := RepoWithAskPass(git.New(store.Repo{Kind: store.Local, Path: target}.ExecutorFor(prefs)), ask, creds).WithCommandLog(log)
	return topRepo.TopLevel()
}

// CloneIntoSSH is the worker half of the server clone: create the parent
// folder on the server, clone into it through the executor of the parsed
// address, and read the clone's working tree root. The root is what the
// repository is saved as, rather than the address as typed: the server
// answers ~/ with the absolute home, and a path through a symlink with the
// canonical one. As in CloneInto, the clone and the commands after it record
// into log.
func CloneIntoSSH(ctx context.Context, url string, remote store.Repo, name string, prefs store.Settings, ask *git.AskPass, log *git.CommandLog) (string, error) {
	ex := remote.ExecutorFor(prefs)
	repo := RepoWithAskPass(git.New(ex), ask, nil).WithCommandLog(log)
	if err := git.EnsureDir(repo.Exec); err != nil {
		return "", err
	}
	if err := repo.CloneInto(ctx, git.CloneOptions{URL: url, Name: name, Recurse: prefs.UpdateSubmodules}); err != nil {
		return "", err
	}
	child := remote
	child.Path = path.Join(remote.Path, name)
	topRepo := RepoWithAskPass(git.New(child.ExecutorFor(prefs)), ask, nil).WithCommandLog(log)
	top, err := topRepo.TopLevel()
	if err != nil {
		return "", err
	}
	return top, nil
}
