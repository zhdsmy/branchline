// Package repository coordinates repository reads without depending on the UI,
// persisted preferences, or a particular local/SSH transport. It also holds
// the rule of which folders the file watch of the automatic refresh ignores.
package repository

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/zhdsmy/branchline/internal/git"
)

// Reader is the read side of a Git repository used to build a tab's data.
// Implementations must permit concurrent reads after StatusOpts succeeds,
// and alongside StatusOpts when Options.StatusAlongside is set.
type Reader interface {
	StatusOpts(bool) (git.Status, error)
	Refs() (git.Refs, error)
	RemoteURLs() (map[string]string, error)
	Log(git.LogOptions) ([]git.Commit, error)
	Stashes() ([]git.Stash, error)
	Submodules() ([]string, error)
	Worktrees() ([]git.Worktree, error)
	IndexFlags() ([]git.IndexFlags, error)
	BisectProgress() (git.BisectProgress, bool, error)
}

// Options is captured by the controller before starting a background read.
// The service never reads live tab fields while commands are in flight.
type Options struct {
	ShowIgnored bool
	Log         git.LogOptions
	// SkipCapabilities leaves the optional Git capability probe out of the
	// load. Controllers caching the probe result set it on every refresh
	// after the first successful snapshot so git --version runs once per
	// repository session instead of once per reload.
	SkipCapabilities bool
	// StatusAlongside runs the status read in the same fan-out as the other
	// reads instead of before them. Only a reader with no connection to set
	// up, a local repository, sets it: over SSH the status read opens the
	// shared connection the fan-out then reuses, so a cold connection asks
	// for its credential once.
	StatusAlongside bool
}

// State is the metadata shared by a complete load and a passive status poll.
// A nil RemoteURLs means the optional URL read failed; controllers must retain
// their previous verified URL cache. An empty, non-nil map clears that cache.
type State struct {
	Status     git.Status
	Refs       git.Refs
	Stashes    []git.Stash
	RemoteURLs map[string]string
	Warnings   []error
}

type Snapshot struct {
	State
	PushTargets map[string][32]byte
	Commits     []git.Commit
	Graph       []git.GraphRow
	Submodules  []string
	Worktrees   []git.Worktree
	IndexFlags  []git.IndexFlags
	Bisect      git.BisectProgress
	Bisecting   bool
	More        bool
	// Capabilities is the verified capability probe of the repository's own
	// Git, valid only when HasCapabilities is true. A probe error never fails
	// the load: it lands in CapabilitiesErr with HasCapabilities false, and
	// must not be read as a verified old version or as full feature support.
	Capabilities    git.GitCapabilities
	HasCapabilities bool
	CapabilitiesErr error
	// Flow is the git-flow branch model of the repository's own
	// configuration, valid only when FlowErr is nil. A read error never fails
	// the load: it lands in FlowErr with Flow zero, and must not be read as
	// an uninitialized repository. A reader without the optional interface
	// leaves both zero.
	Flow    git.FlowConfig
	FlowErr error
}

// unattended returns r with its commands kept from connecting to a remote.
// A load and a poll are the app's own reads, and the repository they read may
// come from anyone.
func unattended(r Reader) Reader {
	if repo, ok := r.(*git.Repo); ok {
		return repo.WithoutTransports()
	}
	return r
}

// Load returns a complete snapshot or an error. Failed required reads never
// become a successful partial snapshot capable of erasing an existing tab.
// Status runs first to establish a shared SSH connection before fan-out,
// unless o.StatusAlongside lets it join the fan-out. Either way a failed
// status read is the only error the load reports.
func Load(r Reader, o Options) (Snapshot, error) {
	r = unattended(r)
	o.Log.Revs = slices.Clone(o.Log.Revs)
	if o.Log.Limit <= 0 {
		o.Log.Limit = 500
	}
	var s Snapshot
	var statusErr error
	var wg sync.WaitGroup
	if o.StatusAlongside {
		wg.Go(func() { s.Status, statusErr = r.StatusOpts(o.ShowIgnored) })
	} else if s.Status, statusErr = r.StatusOpts(o.ShowIgnored); statusErr != nil {
		return Snapshot{}, fmt.Errorf("read status: %w", statusErr)
	}
	jobs := []struct {
		name string
		read func() error
	}{
		{"references", func() (e error) { s.Refs, e = r.Refs(); return }},
		{"history", func() (e error) { s.Commits, e = r.Log(o.Log); return }},
		{"stashes", func() (e error) { s.Stashes, e = r.Stashes(); return }},
		{"submodules", func() (e error) { s.Submodules, e = r.Submodules(); return }},
		{"worktrees", func() (e error) { s.Worktrees, e = r.Worktrees(); return }},
		{"index flags", func() (e error) { s.IndexFlags, e = r.IndexFlags(); return }},
		{"bisect", func() (e error) { s.Bisect, s.Bisecting, e = r.BisectProgress(); return }},
	}
	errs := make([]error, len(jobs))
	for i, job := range jobs {
		wg.Go(func() {
			if err := job.read(); err != nil {
				errs[i] = fmt.Errorf("read %s: %w", job.name, err)
			}
		})
	}
	wg.Go(func() {
		s.RemoteURLs, s.Warnings = readURLs(r)
		if reader, ok := r.(interface {
			PushTargetID(string) ([32]byte, error)
		}); ok && len(s.RemoteURLs) > 0 {
			s.PushTargets = make(map[string][32]byte, len(s.RemoteURLs))
			for remote := range s.RemoteURLs {
				id, err := reader.PushTargetID(remote)
				if err != nil {
					s.Warnings = append(s.Warnings, err)
					continue
				}
				s.PushTargets[remote] = id
			}
		}
	})
	// The capability probe is optional and rides the same fan-out the other
	// reads use, so it adds neither a worker nor a round-trip of its own and
	// benefits from the connection StatusOpts already established. Its error
	// never joins errs: a repository that opens fine must stay open when
	// git --version cannot run or cannot be parsed, and callers decide what
	// a failed probe means instead of mistaking it for a version answer.
	if !o.SkipCapabilities {
		if cr, ok := r.(git.GitCapabilityReader); ok {
			wg.Go(func() {
				caps, err := cr.Capabilities()
				if err != nil {
					s.CapabilitiesErr = err
					return
				}
				s.Capabilities = caps
				s.HasCapabilities = true
			})
		}
	}
	// The git-flow configuration rides the same fan-out as the capability
	// probe: one command per load, no worker of its own. Its error never
	// joins errs either — a repository whose git-flow keys cannot be read
	// opens fine, and the caller decides what the missing answer means
	// instead of mistaking it for an uninitialized repository.
	if fr, ok := r.(git.FlowConfigReader); ok {
		wg.Go(func() {
			flow, err := fr.FlowConfig()
			if err != nil {
				s.FlowErr = err
				return
			}
			s.Flow = flow
		})
	}
	wg.Wait()
	if statusErr != nil {
		return Snapshot{}, fmt.Errorf("read status: %w", statusErr)
	}
	if err := errors.Join(errs...); err != nil {
		return Snapshot{}, err
	}
	if s.Bisecting {
		s.Status.State = "bisect"
	}
	git.FixRefKinds(s.Commits, s.Refs)
	if o.Log.FirstParent {
		s.Graph = git.FirstParentGraph(s.Commits)
	} else {
		s.Graph = git.Graph(s.Commits)
	}
	s.More = len(s.Commits) >= o.Log.Limit
	return s, nil
}

// Poll reads only metadata needed to decide whether a tab needs a full reload.
// Status runs first and alone: it establishes a shared SSH connection, and a
// failure there stops the poll, avoiding repeated authentication attempts.
// The references, stashes and remote URLs are then read side by side. When
// a required read fails, the references error wins over the stashes error,
// so the reported error does not depend on which read finished first.
func Poll(r Reader, showIgnored bool) (State, error) {
	r = unattended(r)
	var s State
	var err error
	if s.Status, err = r.StatusOpts(showIgnored); err != nil {
		return State{}, err
	}
	var refsErr, stashesErr error
	var wg sync.WaitGroup
	wg.Go(func() { s.Refs, refsErr = r.Refs() })
	wg.Go(func() { s.Stashes, stashesErr = r.Stashes() })
	wg.Go(func() { s.RemoteURLs, s.Warnings = readURLs(r) })
	wg.Wait()
	if refsErr != nil {
		return State{}, refsErr
	}
	if stashesErr != nil {
		return State{}, stashesErr
	}
	return s, nil
}

func readURLs(r Reader) (map[string]string, []error) {
	urls, err := r.RemoteURLs()
	if err != nil {
		return nil, []error{fmt.Errorf("read remote URLs: %w", err)}
	}
	if urls == nil {
		urls = map[string]string{}
	}
	return urls, nil
}
