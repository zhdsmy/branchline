package app

import (
	"errors"
	"slices"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// autoFetchState is the automatic background fetch state of one app, mounted
// through featureState. All fields are owned by the UI thread: the tick that
// reads them and the fetch completions that write them both run there.
//
// repoGen is the repository generation lastFetch belongs to. Opening a
// repository — the first tick of a new generation — stamps the opening time:
// the automatic fetch never fires right after an opening, only once a full
// interval has passed. Every fetch of the open repository that ends —
// manual or automatic, successful or not — moves the stamp forward to its
// completion, so the automatic fetch always waits a full interval after the
// last fetch the repository saw.
type autoFetchState struct {
	repoGen   uint64
	lastFetch time.Time
}

func autoFetch(a *app) *autoFetchState {
	return featureState(a, func() *autoFetchState {
		// The zero generation never matches an opened repository's, so the
		// first tick of a repository session always primes the stamp — even
		// when the state is only created after the repository is already
		// open.
		return &autoFetchState{}
	})
}

// noteRepoFetched records the end of one fetch of the open repository —
// manual or automatic, successful or failed — as the moment the next
// automatic fetch's interval counts from. It runs only for completions of
// the current repository generation; the generation adoption here is what a
// manual fetch finished before the first tick ever primed the stamp needs,
// so the tick does not overwrite the fresher stamp with the opening time.
// The fetch may have moved the pull requests too: the tab's list reads again.
func noteRepoFetched(a *app) {
	st := autoFetch(a)
	st.repoGen = a.session.Generation()
	st.lastFetch = autoRefresh(a).clock()
	a.markUserFetched(a.session.Meta().ID)
	a.markPullRequestsStale()
}

// userFetched reports whether the user has fetched in the repository of the
// list with id. The automatic fetch waits for that: a fetch runs the programs
// the repository's own configuration names, and one from someone else must
// not get to run them by being opened. After the user's own fetch, the
// automatic one only repeats what they have done.
func (a *app) userFetched(id string) bool {
	if a.store == nil {
		return false
	}
	entry, ok := a.store.Get(id)
	return ok && !entry.Local.AwaitFetch
}

// markUserFetched lets the automatic fetch start in the repository of the
// list with id. Should the save fail, it waits for the user's next fetch.
func (a *app) markUserFetched(id string) {
	if a.store != nil {
		_ = a.store.MarkFetched(id)
	}
}

// autoFetchTick is the automatic fetch's share of one refresh tick, run on
// the UI thread once a second in production. It starts at most one automatic
// fetch, only when every condition holds:
//
//   - automatic fetching is on in the settings;
//   - the user has fetched in the repository before;
//   - a full fetch interval passed since the repository opened or the last
//     fetch of it ended;
//   - a repository is open and its snapshot loaded, with the session idle,
//     no un-dismissed manual action error, and no sync operation in flight;
//   - the last frame drew no dialog — a fetch starting beneath one the user
//     is answering would redraw under it;
//   - at least one remote is not excluded in the repository's settings.
//
// The refresh's own gates — the foreground and the status-update switch —
// do not apply: the automatic fetch serves the repository whether or not
// the application is in front.
func autoFetchTick(a *app) {
	st := autoFetch(a)
	now := autoRefresh(a).clock()
	gen := a.session.Generation()
	if !a.session.HasRepo() {
		return
	}
	if st.repoGen != gen {
		// A fresh repository session: the opening is the stamp the first
		// interval counts from, so no automatic fetch fires right after one.
		st.repoGen = gen
		st.lastFetch = now
		return
	}
	if a.store == nil {
		return
	}
	prefs := a.store.Settings()
	if !prefs.AutoFetch {
		return
	}
	minutes := prefs.FetchMinutes
	if minutes < 1 {
		minutes = 10
	}
	interval := time.Duration(minutes) * time.Minute
	if now.Sub(st.lastFetch) < interval {
		return
	}
	if !a.session.Loaded() || a.session.Loading() || a.session.Busy() || a.session.ActionErr() != nil || syncInFlight(a) {
		return
	}
	if framedDialogs != 0 {
		return
	}
	if !a.userFetched(a.session.Meta().ID) {
		return
	}
	snap := a.session.Snapshot()
	local := repoLocalSettings(a)
	var included []string
	for _, remote := range snap.Refs.Remotes {
		if local.AutoFetches(remote) {
			included = append(included, remote)
		}
	}
	if len(included) == 0 {
		return
	}
	startAutoFetch(a, included, prefs.FetchTags)
}

// repoLocalSettings is the live per-repository settings of the open
// repository, read through the store so a change just written never waits
// for a session mirror. Without a store entry — an ad-hoc repository the
// store never learned — the session's own copy answers.
func repoLocalSettings(a *app) store.RepoSettings {
	meta := a.session.Meta()
	if a.store != nil && meta.ID != "" {
		if stored, ok := a.store.Get(meta.ID); ok {
			return stored.Local
		}
	}
	return meta.Local
}

const autoFetchLabel = "Auto-fetching"

// startAutoFetch begins one automatic fetch through the session's write
// path, as a manual fetch does: the session reads busy as "Auto-fetching"
// for the duration, the commands record into the Activity, and the end of
// the write reloads the snapshot. The differences are the three things an
// unattended operation owes the user:
//
//   - a question never opens: the fetch uses its own non-interactive askpass
//     instance whose prompter cancels every question at once, without ever
//     silencing the interactive dialog for concurrent operations;
//   - a failure never surfaces: the completion clears the action error the
//     write path would otherwise show, and the manual sync error is never
//     touched — the Activity entry is the only record of the failure;
//   - a completion of a repository since switched away from drops, exactly
//     as a manual fetch's does.
//
// A fetch covering every remote is the toolbar fetch's shape — all remotes
// at once, pruning, tags as the preference says; one covering only some
// fetches each remote on its own, skipping any remote deleted between the
// tick and the worker reaching it, and continuing past a single remote's
// failure so one unreachable remote never starves the healthy ones.
func startAutoFetch(a *app, remotes []string, fetchTags bool) {
	if a.session.Busy() {
		return
	}
	syncSt := syncStateFor(a)
	repo, gen := a.silentSyncRepo()
	if repo == nil {
		return
	}
	all := len(remotes) == len(a.session.Snapshot().Refs.Remotes)
	included := slices.Clone(remotes)
	syncSt.syncWorkerStarted()
	if !a.session.DoThen(autoFetchLabel, func(taskRepo *git.Repo) error {
		defer syncSt.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		if all {
			return repo.FetchOpts(git.FetchOptions{All: true, Prune: true, Tags: fetchTags})
		}
		var fetchErrs []error
		for _, remote := range included {
			refs, err := repo.Refs()
			if err != nil {
				fetchErrs = append(fetchErrs, err)
				break
			}
			if !slices.Contains(refs.Remotes, remote) {
				// Deleted between the scheduling tick and here: nothing to
				// fetch, and nothing to report.
				continue
			}
			if err := repo.FetchOpts(git.FetchOptions{Remote: remote, Prune: true, Tags: fetchTags}); err != nil {
				fetchErrs = append(fetchErrs, err)
			}
		}
		return errors.Join(fetchErrs...)
	}, func(err error) {
		if dropIfStale(a, gen) {
			return
		}
		noteRepoFetched(a)
		if err != nil {
			// The write path stored the failure as the session's action
			// error; an unattended fetch may not show one. The manual sync
			// error is untouched either way.
			a.session.ClearActionErr()
		}
	}) {
		syncSt.syncWorkerDone()
	}
}
