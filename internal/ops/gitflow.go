package ops

import (
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// FlowInitialized reports whether Git Flow is initialized in the repository:
// both the production and the development branch are configured.
func FlowInitialized(c git.FlowConfig) bool {
	return c.Main != "" && c.Develop != ""
}

// FlowInitGuarded re-validates the repository against what the dialog
// captured before writing the configuration: the git-flow keys must still
// be exactly what the user saw — including an initialization that happened
// after the click — HEAD and the current branch must not have moved, and
// the production branch must still exist locally.
func FlowInitGuarded(repo *git.Repo, cfg, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot initialize Git Flow: reading the Git Flow configuration failed: %w", flowErr)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot initialize Git Flow: reading the configuration failed: %w", err)
	}
	if live != expectedCfg {
		return fmt.Errorf("cannot initialize Git Flow: the configuration changed after the dialog opened; review the repository and try again")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot initialize Git Flow: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot initialize Git Flow: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot initialize Git Flow: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	if _, err := repo.PathHash("refs/heads/" + cfg.Main); err != nil {
		return fmt.Errorf("cannot initialize Git Flow: the production branch %s no longer exists; review the repository and try again", cfg.Main)
	}
	return repo.FlowInit(cfg)
}

// FlowStartGuarded re-validates the repository against the capture before
// creating anything: the raw configuration must still be initialized and
// identical to what the dialog saw, HEAD, the current branch and the absence
// of an operation must match, and the full branch name must still be free.
func FlowStartGuarded(repo *git.Repo, kind, name string, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot start the %s: reading the Git Flow configuration failed: %w", kind, flowErr)
	}
	if !FlowInitialized(expectedCfg) {
		return fmt.Errorf("cannot start the %s: Git Flow is not initialized; review the repository and try again", kind)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot start the %s: reading the configuration failed: %w", kind, err)
	}
	if !FlowInitialized(live) || live != expectedCfg {
		return fmt.Errorf("cannot start the %s: the Git Flow configuration changed after the dialog opened; review the repository and try again", kind)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot start the %s: reading the repository state failed: %w", kind, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot start the %s: a %s is in progress; finish or abort it first", kind, st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot start the %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", kind)
	}
	_, err = repo.FlowStart(expectedCfg.WithDefaults(), kind, name)
	return err
}

// FlowBranchExpectation pairs one local branch name involved in a finish with
// the commit hash observed in the UI snapshot when the user clicked Finish.
// An empty oid means the branch was absent from the snapshot and must refuse
// before any mutating git command runs.
type FlowBranchExpectation struct {
	Name string
	Oid  string
}

// FlowFinishGuarded re-validates the repository against what the finish
// dialog captured before it merges, tags or deletes anything: the raw
// configuration must still be initialized and identical to what the click
// saw, HEAD and the current branch must match, no operation may be in
// progress, no uncommitted tracked changes may wait, every branch the finish
// involves must exist at its exact captured commit, and any requested tag
// must still be free.
func FlowFinishGuarded(repo *git.Repo, o git.FlowFinishOptions, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, branches []FlowBranchExpectation, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot finish %s: reading the Git Flow configuration failed: %w", o.Branch, flowErr)
	}
	if !FlowInitialized(expectedCfg) {
		return fmt.Errorf("cannot finish %s: Git Flow is not initialized; review the repository and try again", o.Branch)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot finish %s: reading the configuration failed: %w", o.Branch, err)
	}
	if !FlowInitialized(live) || live != expectedCfg {
		return fmt.Errorf("cannot finish %s: the Git Flow configuration changed after the dialog opened; review the repository and try again", o.Branch)
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot finish %s: reading the repository state failed: %w", o.Branch, err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot finish %s: a %s is in progress; finish or abort it first", o.Branch, st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot finish %s: HEAD or the current branch changed after the dialog opened; review the repository and try again", o.Branch)
	}
	if QuickRebaseHasTrackedLocalChanges(st) {
		return fmt.Errorf("cannot finish %s with uncommitted local changes; commit or stash them first", o.Branch)
	}
	for _, br := range branches {
		if br.Oid == "" {
			return fmt.Errorf("cannot finish %s: the branch %s does not exist as a local branch; review the repository and try again", o.Branch, br.Name)
		}
		liveOID, err := repo.PathHash("refs/heads/" + br.Name)
		if err != nil {
			return fmt.Errorf("cannot finish %s: the branch %s no longer exists; review the repository and try again", o.Branch, br.Name)
		}
		if liveOID != br.Oid {
			return fmt.Errorf("cannot finish %s: the branch %s moved after the dialog opened; review the repository and try again", o.Branch, br.Name)
		}
	}
	if o.Kind == "release" || o.Kind == "hotfix" {
		if tag := strings.TrimSpace(o.Tag); tag != "" {
			if _, err := repo.PathHash("refs/tags/" + tag); err == nil {
				return fmt.Errorf("cannot finish %s: a tag named %s already exists; review the repository and try again", o.Branch, tag)
			}
		}
	}
	return repo.FlowFinish(o)
}

// FlowDeinitGuarded re-validates the repository against what the confirmation
// captured before unsetting the git-flow keys.
func FlowDeinitGuarded(repo *git.Repo, expectedCfg git.FlowConfig, expectedHead, expectedBranch string, flowErr error) error {
	if flowErr != nil {
		return fmt.Errorf("cannot deinitialize Git Flow: reading the Git Flow configuration failed: %w", flowErr)
	}
	live, err := repo.FlowConfig()
	if err != nil {
		return fmt.Errorf("cannot deinitialize Git Flow: reading the configuration failed: %w", err)
	}
	if live != expectedCfg {
		return fmt.Errorf("cannot deinitialize Git Flow: the configuration changed after the dialog opened; review the repository and try again")
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("cannot deinitialize Git Flow: reading the repository state failed: %w", err)
	}
	if st.State != "" {
		return fmt.Errorf("cannot deinitialize Git Flow: a %s is in progress; finish or abort it first", st.State)
	}
	if st.Head != expectedHead || st.Branch != expectedBranch {
		return fmt.Errorf("cannot deinitialize Git Flow: HEAD or the current branch changed after the dialog opened; review the repository and try again")
	}
	return repo.FlowDeinit()
}

// FlowKindOf names the flow kind a branch belongs to by its prefix, or "".
// The prefixes compare with the defaults applied, exactly as the git layer
// starts and finishes them; a branch must carry a non-empty name after the
// prefix.
func FlowKindOf(branch string, c git.FlowConfig) string {
	c = c.WithDefaults()
	switch {
	case strings.HasPrefix(branch, c.Feature) && len(branch) > len(c.Feature):
		return "feature"
	case strings.HasPrefix(branch, c.Release) && len(branch) > len(c.Release):
		return "release"
	case strings.HasPrefix(branch, c.Hotfix) && len(branch) > len(c.Hotfix):
		return "hotfix"
	}
	return ""
}

// FlowPrefixOf returns the configured prefix of kind with the defaults
// applied.
func FlowPrefixOf(cfg git.FlowConfig, kind string) string {
	cfg = cfg.WithDefaults()
	switch kind {
	case "feature":
		return cfg.Feature
	case "release":
		return cfg.Release
	}
	return cfg.Hotfix
}

// FlowInitBranchNameProblem is the character legality of one typed branch
// name, without the collision check the new-branch dialog adds.
func FlowInitBranchNameProblem(name string) string {
	switch {
	case strings.HasPrefix(name, "-"):
		return "Name cannot begin with '-'"
	case strings.ContainsAny(name, " \t\r\n"):
		return "Name cannot contain whitespace"
	case strings.HasSuffix(name, "/"):
		return "Name cannot end with '/'"
	}
	return git.RefNameProblem(name)
}
