package ops

import (
	"fmt"
	"path"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// SubmoduleUpdateTarget is one submodule an update would move: its path and
// the state the confirmation dialog showed for it, which the write worker
// re-verifies before running.
type SubmoduleUpdateTarget struct {
	Path  string
	State git.SubmoduleState
}

// SubmoduleUpdatePlan is what one click of Update Submodule or Update
// Submodules established on the UI thread: the submodules the update covers
// — all of them when all is set — their states as read just then, and the
// risky subset the confirmation dialog lists.
type SubmoduleUpdatePlan struct {
	Targets []SubmoduleUpdateTarget
	All     bool
	Risky   []SubmoduleUpdateTarget
}

// UpdateSubmodulesGuarded re-reads the live submodule list before running:
// the update runs only while every target is still a submodule of the
// repository. When the user confirmed a dialog, the states of the targets
// read again as well and must match what the dialog showed exactly — a
// submodule that moved, gained commits or changed files since the
// confirmation is never updated by it. Only then does git submodule update
// run: once for every submodule when the menu item asked for all of them.
func UpdateSubmodulesGuarded(repo *git.Repo, plan SubmoduleUpdatePlan, confirmed bool) error {
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot update submodules: read .gitmodules: %w", err)
	}
	liveSet := make(map[string]bool, len(live))
	for _, p := range live {
		liveSet[p] = true
	}
	for _, target := range plan.Targets {
		if !liveSet[target.Path] {
			return fmt.Errorf("cannot update submodule %s: it is no longer recorded in .gitmodules, so nothing was updated; review the repository and open the menu again", target.Path)
		}
	}
	if plan.All {
		planned := make(map[string]bool, len(plan.Targets))
		for _, target := range plan.Targets {
			planned[target.Path] = true
		}
		for _, p := range live {
			if !planned[p] {
				return fmt.Errorf("cannot update submodules: %s was added to .gitmodules after the update started, so nothing was updated; review the repository and open the menu again", p)
			}
		}
	}
	if confirmed {
		for _, target := range plan.Targets {
			s, err := repo.SubmoduleStateOf(target.Path)
			if err != nil {
				return fmt.Errorf("cannot update submodule %s: reading its state failed, so nothing was updated; review the repository and open the menu again: %w", target.Path, err)
			}
			if s != target.State {
				return fmt.Errorf("cannot update submodule %s: its state changed after the update was confirmed, so nothing was updated; review the submodule and open the menu again", target.Path)
			}
		}
	}
	if plan.All {
		return repo.SubmoduleUpdatePath("")
	}
	for _, target := range plan.Targets {
		if err := repo.SubmoduleUpdatePath(target.Path); err != nil {
			return err
		}
	}
	return nil
}

// AddSubmoduleGuarded re-reads the live submodule list before running: the
// add runs only while the target folder is still free of .gitmodules. A
// folder that became a submodule after the dialog's submit is refused
// without git submodule add ever running; one already on disk or in the
// index without a .gitmodules entry is git's own error, which the dialog
// shows. Only then does the add run, with the recursion the checkbox asked
// for.
func AddSubmoduleGuarded(repo *git.Repo, url, folder string, recursive bool) error {
	resolved := git.SubmoduleFolder(url, folder)
	resolvedClean := path.Clean(resolved)
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot add submodule %s: read .gitmodules: %w", resolved, err)
	}
	for _, p := range live {
		if path.Clean(p) == resolvedClean {
			return fmt.Errorf("cannot add submodule %s: the folder is already a submodule of this repository, so nothing was added; review the repository and open the menu again", resolved)
		}
	}
	return repo.SubmoduleAddAt(url, folder, recursive)
}

// SubmoduleInitSyncGuarded re-reads the live submodule list before running:
// the write runs only while the path is still a submodule of the
// repository. Only then does git submodule init — or init plus sync — run.
func SubmoduleInitSyncGuarded(repo *git.Repo, subPath string, sync bool) error {
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot read .gitmodules: %w", err)
	}
	recorded := false
	for _, p := range live {
		if p == subPath {
			recorded = true
			break
		}
	}
	if !recorded {
		verb := "init"
		if sync {
			verb = "sync"
		}
		return fmt.Errorf("cannot %s submodule %s: it is no longer recorded in .gitmodules, so nothing ran; review the repository and open the menu again", verb, subPath)
	}
	if sync {
		return repo.SubmoduleSync(subPath)
	}
	return repo.SubmoduleInit(subPath)
}

// DeinitSubmoduleGuarded re-reads the live submodule list and the
// submodule's state before running: the deinit runs only while the path is
// still recorded in .gitmodules and the state is exactly what the
// confirmation dialog showed — a submodule that gained or lost commits or
// files since the answer was given is never discarded by it. Only then does
// git submodule deinit run, with force exactly when the user ticked the
// discard checkbox; without it git's own refusal of a dirty submodule is
// the answer, and nothing is deleted.
func DeinitSubmoduleGuarded(repo *git.Repo, subPath string, shown git.SubmoduleState, force bool) error {
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot deinit submodule %s: read .gitmodules: %w", subPath, err)
	}
	recorded := false
	for _, p := range live {
		if p == subPath {
			recorded = true
			break
		}
	}
	if !recorded {
		return fmt.Errorf("cannot deinit submodule %s: it is no longer recorded in .gitmodules, so nothing ran; review the repository and open the menu again", subPath)
	}
	state, err := repo.SubmoduleStateOf(subPath)
	if err != nil {
		return fmt.Errorf("cannot deinit submodule %s: reading its state failed, so nothing ran; review the repository and open the menu again: %w", subPath, err)
	}
	if state != shown {
		return fmt.Errorf("cannot deinit submodule %s: its state changed after the dialog was confirmed, so nothing ran; review the submodule and open the menu again", subPath)
	}
	return repo.SubmoduleDeinit(subPath, force)
}

// SubmoduleAddProblem says why the dialog's draft cannot be added, empty
// when it can. The validation runs on the UI thread without a git command:
// the URL needs something in it, and the folder — resolved against the URL
// as the add resolves it — must stay inside the repository: not empty, not
// the repository root itself, without a .. segment, and not starting with a
// .git segment. Whether the folder exists or is already staged is git's
// call, reported by the write.
func SubmoduleAddProblem(url, folder string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return "Enter a repository URL."
	}
	resolved := git.SubmoduleFolder(url, folder)
	for _, seg := range strings.Split(resolved, "/") {
		if seg == ".." {
			return "The folder must not contain '..'."
		}
	}
	clean := path.Clean(resolved)
	switch {
	case resolved == "" || clean == "" || clean == ".":
		return "The folder must be a path inside the repository."
	case clean == ".git" || strings.HasPrefix(clean, ".git/"):
		return "The folder must not start with '.git'."
	}
	return ""
}

// JoinSubmodulePath joins the repository's directory and the submodule's
// path inside it. Both sides are slash paths — a server path is one always,
// and the app runs where the local separator is the slash — so joining
// never depends on where the repository is.
func JoinSubmodulePath(base, rel string) string {
	return path.Join(base, rel)
}

// ResolveSubmoduleTopLevel resolves the top level of the checked-out
// submodule at subPath, through the executor the worktree resolution uses:
// a copy rooted in the submodule's directory, so the answer is the real
// path of the working tree on this machine or the server's.
func ResolveSubmoduleTopLevel(repo *git.Repo, subPath string) (string, error) {
	switch ex := repo.Exec.(type) {
	case *git.LocalExecutor:
		copy := *ex
		copy.Dir = JoinSubmodulePath(ex.Dir, subPath)
		return repo.WithExecutor(&copy).TopLevel()
	case *git.SSHExecutor:
		copy := *ex
		copy.Dir = JoinSubmodulePath(ex.Dir, subPath)
		return repo.WithExecutor(&copy).TopLevel()
	default:
		return "", fmt.Errorf("cannot resolve the submodule path for this connection")
	}
}
