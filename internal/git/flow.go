package git

import (
	"fmt"
	"strings"
)

// FlowConfig is the git-flow branch model stored in the repository.
type FlowConfig struct {
	Main, Develop            string
	Feature, Release, Hotfix string
	Tag                      string
}

// FlowConfigReader is the shared read contract for the git-flow branch
// model, mirroring GitCapabilityReader: implementations read the captured
// repository's own configuration — the server's, for a repository on SSH —
// and the read is a background operation, never rendering. Consumers probe
// for the interface, so a Reader that does not implement it simply carries
// no git-flow state.
type FlowConfigReader interface {
	FlowConfig() (FlowConfig, error)
}

var _ FlowConfigReader = (*Repo)(nil)

// WithDefaults fills the empty keys of c with the conventional git-flow
// values: main and develop as the branches, feature/, release/ and hotfix/
// as the prefixes. The version tag prefix has no convention: it stays as
// configured.
func (c FlowConfig) WithDefaults() FlowConfig {
	if c.Main == "" {
		c.Main = "main"
	}
	if c.Develop == "" {
		c.Develop = "develop"
	}
	if c.Feature == "" {
		c.Feature = "feature/"
	}
	if c.Release == "" {
		c.Release = "release/"
	}
	if c.Hotfix == "" {
		c.Hotfix = "hotfix/"
	}
	return c
}

// FlowInit writes the git-flow config and creates the develop branch.
func (r *Repo) FlowInit(c FlowConfig) error {
	c = c.WithDefaults()
	pairs := [][2]string{
		{"gitflow.branch.master", c.Main},
		{"gitflow.branch.develop", c.Develop},
		{"gitflow.prefix.feature", c.Feature},
		{"gitflow.prefix.release", c.Release},
		{"gitflow.prefix.hotfix", c.Hotfix},
	}
	for _, kv := range pairs {
		if _, err := r.run(quick, "config", kv[0], kv[1]); err != nil {
			return err
		}
	}
	if c.Tag == "" {
		_, _ = r.run(quick, "config", "--unset", "gitflow.prefix.versiontag")
	} else if _, err := r.run(quick, "config", "gitflow.prefix.versiontag", c.Tag); err != nil {
		return err
	}
	if _, err := r.run(quick, "rev-parse", "--verify", "--quiet", "refs/heads/"+c.Develop); err != nil {
		return r.CreateBranch(c.Develop, c.Main, false)
	}
	return nil
}

// FlowStart creates a git-flow branch and checks it out. kind is feature,
// release or hotfix; the full branch name is the configured prefix ahead of
// name. Features and releases start from the development branch, hotfixes
// from the production branch. Local changes the checkout would overwrite
// make git itself refuse: the error surfaces verbatim, no force is applied
// and nothing is stashed. The branch either is created and checked out or
// does not exist at all, because git creates it only as part of the
// successful checkout.
func (r *Repo) FlowStart(c FlowConfig, kind, name string) (branch string, err error) {
	c = c.WithDefaults()
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("start needs a branch name")
	}
	var prefix, base string
	switch kind {
	case "feature":
		prefix, base = c.Feature, c.Develop
	case "release":
		prefix, base = c.Release, c.Develop
	case "hotfix":
		prefix, base = c.Hotfix, c.Main
	default:
		return "", fmt.Errorf("unknown flow branch %s", kind)
	}
	branch = prefix + name
	if err := r.CreateBranch(branch, base, true); err != nil {
		return "", err
	}
	return branch, nil
}

// FlowFinishOptions are the choices of the finish dialog.
type FlowFinishOptions struct {
	// Kind is feature, release, or hotfix.
	Kind string
	// Branch is the full name, such as feature/payments.
	Branch  string
	Main    string
	Develop string
	// Tag is created on the production branch for a release or hotfix.
	// Empty skips the tag. Message makes it annotated.
	Tag, Message string
	// Rebase rebases a feature onto develop before merging it.
	Rebase bool
	// NoFF records a merge commit for a feature. Release and hotfix
	// always record one.
	NoFF bool
	// Delete removes the finished branch after a clean finish.
	Delete bool
	// BackMerge merges the production branch into develop. A feature
	// ignores it. Hotfixes typically back-merge into develop.
	BackMerge bool
}

// FlowFinishSteps lists the operations a finish performs, in order, as the
// user knows them. The checkouts moving HEAD between the operations are
// part of them. The finish dialog shows this list ahead of the confirmation,
// and the error of a finish stopped midway names its remaining elements, so
// the two never disagree about what the finish does.
func FlowFinishSteps(o FlowFinishOptions) []string {
	branch := strings.TrimSpace(o.Branch)
	mainName := strings.TrimSpace(o.Main)
	develop := strings.TrimSpace(o.Develop)
	var steps []string
	switch o.Kind {
	case "feature":
		if o.Rebase {
			steps = append(steps, "rebase "+branch+" onto "+develop)
		}
		steps = append(steps, "merge "+branch+" into "+develop)
	case "release", "hotfix":
		steps = append(steps, "merge "+branch+" into "+mainName)
		if strings.TrimSpace(o.Tag) != "" {
			steps = append(steps, "create tag "+strings.TrimSpace(o.Tag))
		}
		if o.BackMerge {
			steps = append(steps, "merge "+mainName+" into "+develop)
		}
	}
	if o.Delete {
		steps = append(steps, "delete "+branch)
	}
	return steps
}

// FlowStoppedError is the error of a finish Git stopped midway: a merge or
// rebase hit a conflict and the operation stays in progress, unresolved, for
// the user. Stopped is the step Git stopped at, Remaining the steps that
// never ran, in the order the finish would have performed them. The branch
// is never deleted after a stop, so the user can resolve the conflict and
// run the remaining steps by hand.
type FlowStoppedError struct {
	Kind      string
	Branch    string
	Stopped   string
	Remaining []string
	Err       error
}

func (e *FlowStoppedError) Error() string {
	if len(e.Remaining) == 0 {
		return fmt.Sprintf("the finish of %s stopped at %s; resolve the conflicts and commit, then finish the branch by hand", e.Branch, e.Stopped)
	}
	return fmt.Sprintf("the finish of %s stopped at %s; these steps were not run: %s; resolve the conflicts and commit, then run them by hand",
		e.Branch, e.Stopped, strings.Join(e.Remaining, ", "))
}

func (e *FlowStoppedError) Unwrap() error { return e.Err }

// FlowFinish merges a git-flow branch. A conflict stops the finish and
// leaves Git's operation in progress, with the branch still there: the error
// is a FlowStoppedError naming the stopped step and the steps that never
// ran. Local and SSH repositories use the same Git commands.
func (r *Repo) FlowFinish(o FlowFinishOptions) error {
	branch := strings.TrimSpace(o.Branch)
	mainName := strings.TrimSpace(o.Main)
	develop := strings.TrimSpace(o.Develop)
	if branch == "" {
		return fmt.Errorf("finish needs a branch")
	}
	steps := FlowFinishSteps(o)
	stepIndex := func(label string) int {
		for i, s := range steps {
			if s == label {
				return i
			}
		}
		return len(steps)
	}
	// stoppedAt reports a conflict stop: label is the step Git stopped at,
	// err what git answered. The remaining steps are everything after it in
	// the list the user confirmed.
	stoppedAt := func(label string, err error) error {
		at := stepIndex(label)
		remaining := []string{}
		if at+1 < len(steps) {
			remaining = append(remaining, steps[at+1:]...)
		}
		return &FlowStoppedError{Kind: o.Kind, Branch: branch, Stopped: label, Remaining: remaining, Err: err}
	}
	// mergeOrRebase runs one merge or rebase of the chain: a command error
	// with an operation in progress is a conflict stop, everything else the
	// error itself.
	mergeOrRebase := func(label string, run func() error) error {
		err := run()
		if err != nil && r.state() != "" {
			return stoppedAt(label, err)
		}
		if err != nil {
			return err
		}
		if r.state() != "" {
			return stoppedAt(label, fmt.Errorf("%s stopped", strings.SplitN(label, " ", 2)[0]))
		}
		return nil
	}
	switch o.Kind {
	case "feature":
		if develop == "" {
			return fmt.Errorf("finish needs a develop branch")
		}
		if o.Rebase {
			if err := r.Checkout(branch); err != nil {
				return err
			}
			if err := mergeOrRebase("rebase "+branch+" onto "+develop, func() error {
				return r.Rebase(develop)
			}); err != nil {
				return err
			}
		}
		if err := r.Checkout(develop); err != nil {
			return err
		}
		style := MergeFastForward
		if o.NoFF {
			style = MergeNoFastForward
		}
		if err := mergeOrRebase("merge "+branch+" into "+develop, func() error {
			return r.MergeWith(branch, style)
		}); err != nil {
			return err
		}
		if o.Delete {
			return r.DeleteBranch(branch, false)
		}
		return nil
	case "release", "hotfix":
		if mainName == "" {
			return fmt.Errorf("finish needs a production branch")
		}
		if err := r.Checkout(mainName); err != nil {
			return err
		}
		if err := mergeOrRebase("merge "+branch+" into "+mainName, func() error {
			return r.MergeWith(branch, MergeNoFastForward)
		}); err != nil {
			return err
		}
		if tag := strings.TrimSpace(o.Tag); tag != "" {
			if err := r.CreateTag(tag, "HEAD", strings.TrimSpace(o.Message)); err != nil {
				return err
			}
		}
		if o.BackMerge {
			if develop == "" {
				return fmt.Errorf("back-merge needs a develop branch")
			}
			if err := r.Checkout(develop); err != nil {
				return err
			}
			if err := mergeOrRebase("merge "+mainName+" into "+develop, func() error {
				return r.MergeWith(mainName, MergeNoFastForward)
			}); err != nil {
				return err
			}
		}
		if o.Delete {
			return r.DeleteBranch(branch, false)
		}
		return nil
	default:
		return fmt.Errorf("unknown flow branch %s", o.Kind)
	}
}

// FlowDeinit removes the git-flow config. The branches stay.
func (r *Repo) FlowDeinit() error {
	for _, key := range []string{
		"gitflow.branch.master", "gitflow.branch.develop", "gitflow.prefix.feature",
		"gitflow.prefix.release", "gitflow.prefix.hotfix", "gitflow.prefix.versiontag",
	} {
		if _, err := r.run(quick, "config", "--unset", key); err != nil && ExitCode(err) != 5 {
			return err
		}
	}
	return nil
}

// FlowConfig reads the git-flow config in a single git invocation. A
// repository without any of the keys answers the zero configuration and no
// error: git exits 1 when --get-regexp matches nothing, which is the empty
// answer, not a failure. Keys set to the empty string — the version tag
// prefix is often one — read as empty strings; the NUL-delimited output
// keeps them distinct from the entries around them.
func (r *Repo) FlowConfig() (FlowConfig, error) {
	out, err := r.run(quick, "config", "-z", "--get-regexp", `^gitflow\.(branch|prefix)\.`)
	if err != nil {
		if ExitCode(err) == 1 {
			return FlowConfig{}, nil
		}
		return FlowConfig{}, err
	}
	var c FlowConfig
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		// Entries are key\nvalue; a key with no value at all prints without
		// the newline. git-flow keys always carry a value — possibly empty —
		// so the newline form is the only one to parse.
		key, value, _ := strings.Cut(entry, "\n")
		switch key {
		case "gitflow.branch.master":
			c.Main = value
		case "gitflow.branch.develop":
			c.Develop = value
		case "gitflow.prefix.feature":
			c.Feature = value
		case "gitflow.prefix.release":
			c.Release = value
		case "gitflow.prefix.hotfix":
			c.Hotfix = value
		case "gitflow.prefix.versiontag":
			c.Tag = value
		}
	}
	return c, nil
}
