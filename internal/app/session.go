package app

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/repository"
	"github.com/zhdsmy/branchline/internal/store"
)

const (
	defaultLocalLogLimit = 500
	defaultSSHLogLimit   = 1000
	defaultLoadMoreStep  = 500
)

// repoSession coordinates repository reads and mutations for the active
// repository without blocking the UI thread.
//
// All fields on repoSession are owned by the UI thread. Background workers
// receive only immutable parameters captured on the UI thread (the *git.Repo
// instance, repository.Options, and caller-captured inputs) and publish their
// results back through post (Window.Update in production, or a controlled UI
// queue in tests).
type repoSession struct {
	post     func(func())
	spawn    func(func())
	openRepo func(store.Repo) *git.Repo

	meta    store.Repo
	hasRepo bool
	repo    *git.Repo

	// repoGen identifies the currently open repository session. Every Open or
	// Close advances repoGen so completions from an earlier repository are
	// discarded even if they finish after the new repository loads.
	repoGen uint64
	// loadGen identifies the active snapshot read within the current repoGen.
	// Reload and write start both advance loadGen so an older read cannot
	// overwrite newer state or clear a newer request's loading flag.
	loadGen uint64
	// readSeq tracks per-scope generation numbers for auxiliary reads
	// (such as commit details or file diffs) created via sessionRead.
	readSeq map[string]uint64
	// readCancels holds the cancel function of each scope's in-flight
	// sessionRead, keyed by scope with one entry per read: canceling a read
	// stops the Git its worker runs instead of letting it finish unseen.
	// An entry is compared by identity before deletion or cancellation, so
	// a read finishing late never removes or cancels the read that replaced
	// it — even after Open or Close reset the scope's sequence numbers.
	readCancels map[string]*readCancel

	// commitGraphTried marks the repository paths a commit-graph write has
	// been tried for in this run of the app. It survives Open and Close on
	// purpose: one try per path per run, however often the repository is
	// reopened or reloaded.
	commitGraphTried map[string]bool

	logLimit    int
	showIgnored bool
	// ignoreSpace is the diff panel's global ignore-whitespace choice. The UI
	// thread captures it into diff requests before background workers run, so
	// workers never read this field.
	ignoreSpace bool
	// saveIgnoreSpace persists the ignore-whitespace choice. It is wired once
	// when the app is created; tests without a store leave it nil.
	saveIgnoreSpace func(bool) error

	// diffChangesOnly, diffContextLines, diffContextSaved and diffWrap are
	// the diff panel's global toolbar choices: only the changed lines rather
	// than the entire file, the unchanged lines around a change, and whether
	// long lines wrap. As with ignoreSpace the UI thread captures them into
	// diff requests and states before background workers run, so workers
	// never read these fields.
	diffChangesOnly  bool
	diffContextLines int
	// diffContextSaved marks the context line count explicitly chosen, since
	// 0 is a choice; without it the count reads as the default of 3.
	diffContextSaved bool
	diffWrap         bool
	// The save callbacks persist one diff toolbar choice each. They are wired
	// once when the app is created; tests without a store leave them nil.
	saveDiffChangesOnly  func(bool) error
	saveDiffContextLines func(int) error
	saveDiffWrap         func(bool) error

	// settingsFn reads the app's persisted settings, wired when the app is
	// created. Tests building a session alone leave it nil, and Settings then
	// returns the zero value, which keeps every view option at its default.
	settingsFn func() store.Settings
	// dateOrder sorts the history by committer date rather than topology, as
	// git log --date-order does; SetDateOrder reloads when the choice changes.
	dateOrder bool

	// historyCurrentBranch and historyFirstParent are the repository's two
	// history filters: only the commits HEAD reaches instead of every
	// branch, remote branch and tag, and only the first parent of a merge,
	// as git log --first-parent does. Both are read from the repository's
	// settings when it opens and persist there; they are independent, and
	// either changing reloads the history.
	historyCurrentBranch bool
	historyFirstParent   bool
	// historyHideStashes leaves the stash entries out of the History list.
	// It is read from the repository's settings when it opens and persists
	// there; changing it only rearranges the display rows, so it never
	// reloads.
	historyHideStashes bool
	// historyBranch limits the history to the commits of one branch, named
	// by its full reference — refs/heads/feat or refs/remotes/origin/feat.
	// It is read from the repository's settings when it opens and persists
	// there; when set it takes precedence over historyCurrentBranch, and
	// either changing reloads the history.
	historyBranch string

	snapshot repository.Snapshot
	loaded   bool
	loading  bool
	loadErr  error

	// Git capability state of the current repository generation. The probe
	// runs once per repository session inside the first successful snapshot
	// load; capsLoaded marks a verified answer, capsErr a detection failure
	// that a user can retry explicitly, and capsRetrying guards the explicit
	// background retry against re-entry. A capsErr is never a verified old
	// version, and neither state survives Open or Close. capsGen counts the
	// executor rebuilds of the session: the rebuild invalidates the probe
	// answer of the program it replaces, and a retry completion issued
	// before it is dropped by comparing the generation the retry started
	// with.
	caps         git.GitCapabilities
	capsLoaded   bool
	capsErr      error
	capsRetrying bool
	capsGen      uint64

	busy      bool
	busyLabel string
	actionErr error

	// activity is the application's record of write operations. doThen opens
	// one entry per write on the UI thread and closes it in the completion
	// callback — before the repository-generation check, because the record
	// of an operation that ran must end even when its user-facing result is
	// dropped for a repository switch.
	activity *activityLog

	// onFirstLoad runs on the UI thread once per repository generation,
	// right after the first snapshot load succeeds, so secondary
	// per-repository reads start only once the repository is open and
	// never spawn a second worker alongside the initial load.
	onFirstLoad func()
}

func newRepoSession(post, spawn func(func()), openRepo func(store.Repo) *git.Repo) *repoSession {
	if post == nil {
		post = func(fn func()) {}
	}
	if spawn == nil {
		spawn = func(fn func()) { go fn() }
	}
	if openRepo == nil {
		openRepo = defaultOpenGitRepo
	}
	return &repoSession{
		post:             post,
		spawn:            spawn,
		openRepo:         openRepo,
		readSeq:          map[string]uint64{},
		readCancels:      map[string]*readCancel{},
		commitGraphTried: map[string]bool{},
		activity:         newActivityLog(),
	}
}

// defaultOpenGitRepo builds a *git.Repo for either a local checkout or an SSH
// server repository using the existing store and git executor constructors.
func defaultOpenGitRepo(meta store.Repo) *git.Repo {
	return git.New(meta.Executor())
}

// resolveRepoTarget parses a startup target from BRANCHLINE_OPEN, accepting
// either an SSH address (user@host:/path or ssh://...) or a local directory.
func resolveRepoTarget(raw string) (store.Repo, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return store.Repo{}, errors.New("empty repository path")
	}
	if store.IsAddress(raw) {
		r, err := store.ParseAddress(raw)
		if err != nil {
			return store.Repo{}, err
		}
		if r.Name == "" {
			r.Name = store.DefaultName(r.Path)
		}
		return r, nil
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return store.Repo{}, err
	}
	abs = filepath.Clean(abs)
	return store.Repo{
		Kind: store.Local,
		Path: abs,
		Name: store.DefaultName(abs),
	}, nil
}

// Open switches the session to meta, invalidates any in-flight reads or writes
// from the previous repository, and begins loading a fresh snapshot.
func (s *repoSession) Open(meta store.Repo) {
	s.repoGen++
	s.loadGen++
	clear(s.readSeq)
	s.cancelAllReads()

	s.meta = meta
	s.hasRepo = true
	s.repo = s.openRepo(meta)

	s.snapshot = repository.Snapshot{}
	s.loaded = false
	s.loading = false
	s.loadErr = nil
	s.busy = false
	s.busyLabel = ""
	s.actionErr = nil

	s.caps = git.GitCapabilities{}
	s.capsLoaded = false
	s.capsErr = nil
	s.capsRetrying = false
	s.capsGen = 0

	if meta.Kind == store.SSH {
		s.logLimit = defaultSSHLogLimit
	} else {
		s.logLimit = defaultLocalLogLimit
	}
	s.historyCurrentBranch = meta.Local.HistoryCurrentBranch
	s.historyFirstParent = meta.Local.HistoryFirstParent
	s.historyHideStashes = meta.Local.HistoryHideStashes
	s.historyBranch = meta.Local.HistoryBranch
	s.Reload()
}

// Close detaches the active repository and invalidates any in-flight work.
func (s *repoSession) Close() {
	s.repoGen++
	s.loadGen++
	clear(s.readSeq)
	s.cancelAllReads()

	s.meta = store.Repo{}
	s.hasRepo = false
	s.repo = nil
	s.snapshot = repository.Snapshot{}
	s.loaded = false
	s.loading = false
	s.loadErr = nil
	s.busy = false
	s.busyLabel = ""
	s.actionErr = nil

	s.caps = git.GitCapabilities{}
	s.capsLoaded = false
	s.capsErr = nil
	s.capsRetrying = false
	s.capsGen = 0
}

// redactedError scrubs credentials out of an error's text while keeping the
// error itself: Error reads redacted for every display of it, and Unwrap
// returns the original error so errors.Is, errors.As and type checks keep
// working on it. The redacted text is computed once, at construction.
type redactedError struct {
	err  error
	text string
}

func (e *redactedError) Error() string { return e.text }
func (e *redactedError) Unwrap() error { return e.err }

// redactSessionError wraps err so that reading its text can never show a
// credential a Git command or hook echoed into the output. Write results and
// load failures can carry remote URLs with embedded passwords or tokens, and
// the places that display them read the error text as-is.
func redactSessionError(err error) error {
	if err == nil {
		return nil
	}
	return &redactedError{err: err, text: git.RedactText(err.Error())}
}

// Reload starts an asynchronous repository.Load using options captured on the
// UI thread. While a mutating write is in progress (s.busy), Reload is a no-op
// because doThen unconditionally schedules a fresh Reload upon completion.
// Stale completions are ignored without clearing newer state.
func (s *repoSession) Reload() {
	if !s.hasRepo || s.repo == nil || s.busy {
		return
	}
	repo := s.repo
	repoGen := s.repoGen
	s.loadGen++
	loadGen := s.loadGen
	opts := s.loadOptions()

	s.loading = true
	s.loadErr = nil

	s.spawn(func() {
		snap, err := repository.Load(repo, opts)
		s.post(func() {
			if s.repoGen != repoGen || s.loadGen != loadGen {
				return
			}
			s.loading = false
			if err != nil {
				s.loadErr = redactSessionError(err)
				return
			}
			firstLoad := !s.loaded
			s.snapshot = snap
			s.loaded = true
			s.loadErr = nil
			s.considerCommitGraph(snap.More)
			if !opts.SkipCapabilities {
				// The first successful load of this repository carries the
				// one probe result; every later refresh skips it. A probing
				// load without a probe (a reader that cannot answer) leaves
				// the state untouched, so a plain session reload never
				// erases a verified answer either.
				if snap.HasCapabilities {
					s.caps = snap.Capabilities
					s.capsLoaded = true
					s.capsErr = nil
				} else if snap.CapabilitiesErr != nil {
					s.caps = git.GitCapabilities{}
					s.capsLoaded = false
					s.capsErr = snap.CapabilitiesErr
				}
			}
			if firstLoad && s.onFirstLoad != nil {
				s.onFirstLoad()
			}
		})
	})
}

// LoadMore grows the history log limit and loads the next page of commits.
// With a settled snapshot in place — no write busy, no read in flight — only
// the new page is fetched and appended, instead of reloading the whole
// snapshot. While a write operation is busy or a read is already running,
// the updated logLimit is recorded and the read is deferred to a full
// reload, exactly as before.
func (s *repoSession) LoadMore(step int) {
	if !s.hasRepo || s.repo == nil {
		return
	}
	if step <= 0 {
		step = defaultLoadMoreStep
	}
	if s.busy || s.loading || !s.loaded || len(s.snapshot.Commits) == 0 {
		s.logLimit += step
		s.Reload()
		return
	}
	s.logLimit += step
	s.loadMorePage(step)
}

// loadMorePage fetches only the next page of the history off the UI thread
// and appends it to the loaded commits, keeping the rest of the snapshot
// untouched. Appending is only sound while the loaded commits still read as
// they did when they were captured, so two checks verify that. The reference
// tips are re-read and compared with the captured ones: a branch rewritten
// anywhere inside the loaded prefix — an amend or rebase of commits the
// pages already hold — moves its tip without touching the seam, and the
// comparison is the only check that sees it. The fetch also starts one
// commit before the loaded tail, and the overlap verifies the walk itself:
// a detached HEAD moving without a ref, or any shift of the seam region,
// breaks it. A failed check or a failed read falls back to a full reload.
// A reload, write or repository switch in the meantime invalidates the
// completion through the generation pair, and it is discarded.
func (s *repoSession) loadMorePage(step int) {
	repo := s.repo
	repoGen := s.repoGen
	s.loadGen++
	loadGen := s.loadGen
	// Everything the worker needs is captured on the UI thread. The base
	// slice is never mutated in place anywhere, so the worker can read it
	// while the UI thread goes on; the merged commits are a fresh slice.
	base := s.snapshot.Commits
	n := len(base)
	lastHash := base[n-1].Hash
	logOpts := s.loadOptions().Log
	logOpts.Revs = slices.Clone(logOpts.Revs)
	logOpts.Limit = step + 1
	logOpts.Skip = n - 1
	refs := s.snapshot.Refs
	wantTips := refTips(refs)

	s.loading = true
	s.loadErr = nil

	s.spawn(func() {
		page, logErr := repo.Log(logOpts)
		// Refs are re-read after the walk: a tip moving between the two
		// reads is caught, and a tip moving after them lands in the window
		// no snapshot read could close either.
		freshRefs, refsErr := repo.Refs()
		tipsIntact := refsErr == nil && maps.Equal(refTips(freshRefs), wantTips)
		// The history is unchanged when the tips stand where the capture
		// left them and the walk still reaches the commit the capture ended
		// on; an empty or shifted walk cannot be joined either.
		continuous := logErr == nil && len(page) > 0 && page[0].Hash == lastHash && tipsIntact
		var merged []git.Commit
		var graph []git.GraphRow
		more := false
		if continuous {
			git.FixRefKinds(page, freshRefs)
			merged = make([]git.Commit, 0, n+len(page)-1)
			merged = append(merged, base...)
			merged = append(merged, page[1:]...)
			if logOpts.FirstParent {
				graph = git.FirstParentGraph(merged)
			} else {
				graph = git.Graph(merged)
			}
			// A full page means the walk was cut off by the limit, so older
			// commits remain; a short page reached the end of the history.
			more = len(page) == step+1
		}
		s.post(func() {
			if s.repoGen != repoGen || s.loadGen != loadGen {
				return
			}
			if !continuous {
				// The history moved underneath the pagination, or the page
				// could not be read at all: only a complete reload yields a
				// consistent snapshot. The log limit was already grown.
				s.loading = false
				s.Reload()
				return
			}
			s.loading = false
			s.loadErr = nil
			s.snapshot.Commits = merged
			s.snapshot.Graph = graph
			s.snapshot.More = more
		})
	})
}

// refTips maps every branch, remote branch and tag of refs to the commit it
// points at. The tips are what a mutation of the history always moves —
// even one rewriting commits already loaded — while the rest of the refs
// record (upstream tracking, checkout state) does not affect the walk.
func refTips(refs git.Refs) map[string]string {
	tips := make(map[string]string, len(refs.Branches)+len(refs.Remote)+len(refs.Tags))
	for _, b := range refs.Branches {
		tips[b.FullName] = b.Hash
	}
	for _, b := range refs.Remote {
		tips[b.FullName] = b.Hash
	}
	for _, t := range refs.Tags {
		tips["refs/tags/"+t.Name] = t.Hash
	}
	return tips
}

// do executes a mutating Git operation off the UI thread. It sets the busy
// state, rejects concurrent re-entry while busy, reloads the snapshot after
// completion, and retains any write error separately from snapshot load errors.
//
// Callers must capture all mutable UI inputs on the UI thread before calling
// do; fn must use only its *git.Repo argument and captured values.
func (s *repoSession) do(label string, fn func(*git.Repo) error) bool {
	return s.doThen(label, fn, nil)
}

// doThen behaves like do and additionally invokes after on the UI thread once
// the write completes (only if the session is still on the same repository).
// Reload is scheduled before after runs; after must not assume the reload has
// already finished.
//
// Every write opens one Activity entry on the UI thread, and fn receives a
// copy of the session repository whose Git invocations record into it. The
// entry closes in the completion callback before the repository-generation
// check: an operation whose user-facing completion a repository switch drops
// still ran, so its record ends with the outcome instead of staying open.
func (s *repoSession) doThen(label string, fn func(*git.Repo) error, after func(error)) bool {
	if !s.hasRepo || s.repo == nil || fn == nil || s.busy {
		return false
	}
	entry := s.activity.begin(s.meta.Name, label)
	repo := s.repo.WithCommandLog(entry.log)
	repoGen := s.repoGen
	// Advance loadGen so an in-flight read started before this write cannot
	// publish pre-mutation state while or after the write runs.
	s.loadGen++
	s.loading = false
	s.busy = true
	s.busyLabel = label
	s.actionErr = nil

	s.spawn(func() {
		err := fn(repo)
		s.post(func() {
			s.activity.finishEntry(entry, err)
			if s.repoGen != repoGen {
				return
			}
			s.busy = false
			s.busyLabel = ""
			s.actionErr = redactSessionError(err)
			s.Reload()
			if after != nil {
				after(err)
			}
		})
	})
	return true
}

// readCancel is one in-flight sessionRead's cancel function, boxed so a
// completion can tell its own entry in readCancels from a successor's by
// identity: sequence numbers cannot do it, because Open and Close restart
// every scope's numbering.
type readCancel struct {
	cancel context.CancelFunc
}

// sessionRead runs a scoped asynchronous read (for example commit detail or
// file diff) off the UI thread and invokes done on the UI thread only if both
// the repository generation and the scope's request sequence still match.
//
// The read's work runs on a copy of the repository whose context is canceled
// when the read is superseded by another read of the same scope, canceled
// through cancelRead, or dropped by Open or Close, so a long-running Git
// command stops instead of finishing unseen. Only reads of the same scope
// supersede one another; other scopes keep running.
func sessionRead[T any](s *repoSession, scope string, work func(*git.Repo) (T, error), done func(T, error)) bool {
	if work == nil {
		return false
	}
	return sessionReadStream(s, scope, func(repo *git.Repo, _ func(struct{})) (T, error) {
		return work(repo)
	}, nil, done)
}

// sessionReadStream is sessionRead for reads that produce results in pieces:
// work may call emit with intermediate values while it runs, and each one
// reaches progress on the UI thread ahead of done. emit is for the worker
// goroutine of this one read only and must not be called after work returns.
//
// A batch is delivered only while both the repository generation and the
// scope's request sequence still match, exactly like the result: batches of
// a canceled or superseded read are dropped whenever they arrive. post is a
// FIFO queue — one mutex-protected slice drained in order — so the batches
// of one read, all posted by its single worker goroutine, run in the order
// work emitted them and always before that read's done.
func sessionReadStream[T, P any](s *repoSession, scope string, work func(*git.Repo, func(P)) (T, error), progress func(P), done func(T, error)) bool {
	if s == nil || !s.hasRepo || s.repo == nil || work == nil || done == nil {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	repo := s.repo.WithContext(ctx)
	repoGen := s.repoGen
	seq := s.readSeq[scope] + 1
	s.readSeq[scope] = seq
	entry := &readCancel{cancel: cancel}
	if prev := s.readCancels[scope]; prev != nil {
		prev.cancel()
	}
	s.readCancels[scope] = entry

	emit := func(p P) {
		if progress == nil {
			return
		}
		s.post(func() {
			if s.repoGen != repoGen || s.readSeq[scope] != seq {
				return
			}
			progress(p)
		})
	}

	s.spawn(func() {
		res, err := work(repo, emit)
		cancel()
		s.post(func() {
			// The read is over whatever becomes of its result: its context
			// is released and its entry leaves the table, unless a successor
			// of the same scope already replaced it — that entry is theirs.
			if s.readCancels[scope] == entry {
				delete(s.readCancels, scope)
			}
			if s.repoGen != repoGen || s.readSeq[scope] != seq {
				return
			}
			done(res, err)
		})
	})
	return true
}

// cancelRead invalidates any in-flight sessionRead for scope so late results
// are discarded when a caller clears its selection, and cancels the read's
// context so its Git stops.
func (s *repoSession) cancelRead(scope string) {
	if s == nil {
		return
	}
	s.readSeq[scope]++
	if entry := s.readCancels[scope]; entry != nil {
		entry.cancel()
		delete(s.readCancels, scope)
	}
}

// cancelAllReads cancels every in-flight sessionRead and empties the table.
// Open and Close call it: reads of a repository that is no longer active
// would be discarded on completion, so their Git stops now instead.
func (s *repoSession) cancelAllReads() {
	for scope, entry := range s.readCancels {
		entry.cancel()
		delete(s.readCancels, scope)
	}
}

func (s *repoSession) loadOptions() repository.Options {
	limit := s.logLimit
	if limit <= 0 {
		limit = defaultLocalLogLimit
	}
	log := git.LogOptions{
		Limit:       limit,
		DateOrder:   s.dateOrder,
		FirstParent: s.historyFirstParent,
	}
	if s.historyBranch != "" {
		// A single branch walks from its full reference, ahead of the current
		// branch scope; --ignore-missing reads a reference the user deleted
		// or renamed since as no commits instead of failing the load. The
		// first-parent filter stacks onto the walk as it does onto every
		// other scope.
		log.Revs = []string{s.historyBranch}
		log.IgnoreMissing = true
	} else if s.historyCurrentBranch {
		// The current branch is what HEAD reaches, detached or not; an
		// unborn HEAD answers no commits rather than failing the load. The
		// first-parent filter does not scope the revisions: it is git log
		// --first-parent of whatever the branch scope walks, so with every
		// branch in view each branch's tip starts its own first-parent chain.
		log.Revs = []string{"HEAD"}
	}
	return repository.Options{
		ShowIgnored: s.showIgnored,
		Log:         log,
		// Once this repository generation has a verified answer or a
		// detection failure, ordinary reloads, pagination, and post-write
		// refreshes never run git --version again; only an explicit retry
		// re-probes after a failure.
		SkipCapabilities: s.capsLoaded || s.capsErr != nil,
	}
}

// Settings returns the app's persisted settings, or the zero value in tests
// that build a session alone: every view option then reads as its default.
func (s *repoSession) Settings() store.Settings {
	if s.settingsFn == nil {
		return store.Settings{}
	}
	return s.settingsFn()
}

// DateOrder reports whether the history sorts by committer date rather than
// topology.
func (s *repoSession) DateOrder() bool { return s.dateOrder }

// SetDateOrder records the history ordering and reloads the snapshot when it
// changes, so the log is walked again with the new order.
func (s *repoSession) SetDateOrder(on bool) {
	if s.dateOrder == on {
		return
	}
	s.dateOrder = on
	s.Reload()
}

// HistoryCurrentBranch reports whether the history shows only the commits
// HEAD reaches instead of every branch, remote branch and tag.
func (s *repoSession) HistoryCurrentBranch() bool { return s.historyCurrentBranch }

// HistoryFirstParent reports whether the history follows only the first
// parent of a merge, as git log --first-parent does.
func (s *repoSession) HistoryFirstParent() bool { return s.historyFirstParent }

// SetHistoryFilters records the two history filters and reloads the snapshot
// when either changes, so the log is walked again with the new choice; a call
// changing nothing is a no-op. The session's own meta copy mirrors the choice
// because the settings a view reads from it must never contradict what the
// session shows, even before or instead of the store write the caller makes.
func (s *repoSession) SetHistoryFilters(currentBranch, firstParent bool) {
	if s.historyCurrentBranch == currentBranch && s.historyFirstParent == firstParent {
		return
	}
	s.historyCurrentBranch = currentBranch
	s.historyFirstParent = firstParent
	s.meta.Local.HistoryCurrentBranch = currentBranch
	s.meta.Local.HistoryFirstParent = firstParent
	s.Reload()
}

// HistoryBranch reports the full reference of the single branch the history
// is limited to — refs/heads/feat or refs/remotes/origin/feat — or "" when
// no single-branch filter is set.
func (s *repoSession) HistoryBranch() string { return s.historyBranch }

// SetHistoryBranch records the single-branch filter for this opening and
// reloads the snapshot when the reference changes, so the log is walked
// again from the new branch; a call with the reference already set is a
// no-op. The session's own meta copy mirrors the choice as SetHistoryFilters
// mirrors the two filters: the settings a view reads from it must never
// contradict what the session shows.
func (s *repoSession) SetHistoryBranch(ref string) {
	if s.historyBranch == ref {
		return
	}
	s.historyBranch = ref
	s.meta.Local.HistoryBranch = ref
	s.Reload()
}

// HistoryHideStashes reports whether the History list leaves the stash
// entries out instead of showing them above the commits they were made on.
func (s *repoSession) HistoryHideStashes() bool { return s.historyHideStashes }

// SetHistoryHideStashes records the show-stashes choice for this opening.
// The choice changes only which rows the History list draws — the snapshot,
// the log walk and the pagination never depend on it — so nothing reloads:
// the display rows are derived again from the snapshot already in memory.
// The session's own meta copy mirrors the choice as SetHistoryFilters does.
func (s *repoSession) SetHistoryHideStashes(hide bool) {
	if s.historyHideStashes == hide {
		return
	}
	s.historyHideStashes = hide
	s.meta.Local.HistoryHideStashes = hide
}

// RebuildExecutor replaces the executor of the active repository with a fresh
// one, so changes to how git itself is run — its program, its PATH, its
// traces — take effect without reopening the repository. The metadata and the
// log limit are kept. While no write is in progress the snapshot reloads at
// once; a write in progress is not interrupted, and its automatic reload
// already runs on the new executor. The capability probe of the replaced
// program is cleared with the executor: the next load probes the new one,
// and the probe generation advancing discards the completion of a retry the
// old program still has in flight.
func (s *repoSession) RebuildExecutor() {
	if !s.hasRepo {
		return
	}
	s.repo = s.openRepo(s.meta)
	s.caps = git.GitCapabilities{}
	s.capsLoaded = false
	s.capsErr = nil
	s.capsRetrying = false
	s.capsGen++
	if !s.busy {
		s.Reload()
	}
}

// IgnoreSpace reports whether file diffs ignore whitespace changes.
func (s *repoSession) IgnoreSpace() bool { return s.ignoreSpace }

// SetIgnoreSpace records the ignore-whitespace choice. The choice only takes
// effect after it is persisted: when the save callback fails, the in-memory
// value is left unchanged and the error is returned, so a view can keep its
// previous rendering instead of reloading.
func (s *repoSession) SetIgnoreSpace(v bool) error {
	if s.saveIgnoreSpace != nil {
		if err := s.saveIgnoreSpace(v); err != nil {
			return err
		}
	}
	s.ignoreSpace = v
	return nil
}

// saveIgnoreSpacePref writes the ignore-whitespace choice to the store,
// leaving every other setting untouched. A failure is surfaced as a toast:
// the toggle is a global preference rather than diff content, so the panel's
// own error area — reserved for diff load failures — is not the place for it.
func saveIgnoreSpacePref(a *app, v bool) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.IgnoreSpace = v
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// DiffChangesOnly reports whether file diffs show only the changed lines and
// their context rather than the entire file.
func (s *repoSession) DiffChangesOnly() bool { return s.diffChangesOnly }

// DiffEntireFile reports whether file diffs show the entire file; it is the
// inverse of DiffChangesOnly, phrased for the toolbar's on/off button.
func (s *repoSession) DiffEntireFile() bool { return !s.diffChangesOnly }

// SetDiffChangesOnly records the changes-only choice. As with the other diff
// toolbar choices it takes effect only once persisted: a failed save leaves
// the in-memory value unchanged and returns the error, so a view keeps its
// previous rendering instead of reloading.
func (s *repoSession) SetDiffChangesOnly(v bool) error {
	if s.saveDiffChangesOnly != nil {
		if err := s.saveDiffChangesOnly(v); err != nil {
			return err
		}
	}
	s.diffChangesOnly = v
	return nil
}

// DiffContextLines is the chosen number of unchanged lines around a change,
// as git diff -U: 3 until one is chosen, then the choice, 0 included.
func (s *repoSession) DiffContextLines() int {
	if !s.diffContextSaved {
		return defaultDiffContextLines
	}
	return s.diffContextLines
}

// SetDiffContextLines records the context line count; negative counts read
// as none, as git diff -U0. The choice takes effect only once persisted, as
// SetDiffChangesOnly's does.
func (s *repoSession) SetDiffContextLines(v int) error {
	if v < 0 {
		v = 0
	}
	if s.saveDiffContextLines != nil {
		if err := s.saveDiffContextLines(v); err != nil {
			return err
		}
	}
	s.diffContextLines = v
	s.diffContextSaved = true
	return nil
}

// DiffWrap reports whether long diff lines wrap rather than scroll sideways.
func (s *repoSession) DiffWrap() bool { return s.diffWrap }

// SetDiffWrap records the line-wrapping choice. It takes effect only once
// persisted, as SetDiffChangesOnly's does.
func (s *repoSession) SetDiffWrap(v bool) error {
	if s.saveDiffWrap != nil {
		if err := s.saveDiffWrap(v); err != nil {
			return err
		}
	}
	s.diffWrap = v
	return nil
}

// saveDiffChangesOnlyPref writes the changes-only choice to the store,
// leaving every other setting untouched; a failure is surfaced as a toast,
// as the ignore-whitespace choice's is.
func saveDiffChangesOnlyPref(a *app, v bool) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.DiffChangesOnly = v
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveDiffContextLinesPref writes the context line count to the store with
// its explicit-choice marker, leaving every other setting untouched; a
// failure is surfaced as a toast, as the ignore-whitespace choice's is.
func saveDiffContextLinesPref(a *app, v int) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.DiffContextLines = v
	settings.DiffContextSaved = true
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// saveDiffWrapPref writes the line-wrapping choice to the store, leaving
// every other setting untouched; a failure is surfaced as a toast, as the
// ignore-whitespace choice's is.
func saveDiffWrapPref(a *app, v bool) error {
	if a.store == nil {
		return nil
	}
	settings := a.store.Settings()
	settings.DiffWrap = v
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
		return err
	}
	return nil
}

// DiffTabWidth is the diff viewer's tab width of this repository: its own
// choice when one of 2, 4 or 8 is set, the global width otherwise. A stored
// value outside 2, 4 and 8 reads as unset, and a global 0 passes through as
// 0 — the framework default of 4 — exactly as before. Every diff of the
// repository reads the width here, so the repository setting is the one
// override a global preference never contradicts.
func (s *repoSession) DiffTabWidth() int {
	if w := s.meta.Local.TabWidth; w == 2 || w == 4 || w == 8 {
		return w
	}
	return s.Settings().DiffTabWidth
}

// setMetaTabWidth records the repository's own tab width in the session's
// meta copy, mirroring the store write the caller made, as SetHistoryFilters
// mirrors the history filters: the width a view reads from the session must
// never contradict what was just saved.
func (s *repoSession) setMetaTabWidth(width int) {
	s.meta.Local.TabWidth = width
}

func (s *repoSession) HasRepo() bool                 { return s.hasRepo }
func (s *repoSession) Meta() store.Repo              { return s.meta }
func (s *repoSession) Repo() *git.Repo               { return s.repo }
func (s *repoSession) Snapshot() repository.Snapshot { return s.snapshot }
func (s *repoSession) Loaded() bool                  { return s.loaded }
func (s *repoSession) Loading() bool                 { return s.loading }
func (s *repoSession) LoadErr() error                { return s.loadErr }
func (s *repoSession) Busy() bool                    { return s.busy }
func (s *repoSession) BusyLabel() string             { return s.busyLabel }
func (s *repoSession) ActionErr() error              { return s.actionErr }
func (s *repoSession) ClearActionErr()               { s.actionErr = nil }
func (s *repoSession) Generation() uint64            { return s.repoGen }

// RetryGitCapabilities re-probes the current repository's Git version in the
// background after a detection failure. It returns false when there is no
// repository, no recorded detection failure, or a retry already in flight.
// The probe runs through sessionRead, so a completion arriving after the
// repository switched or closed is discarded with the other stale reads and
// never touches the new repository's capability state. A completion of a
// retry issued before an executor rebuild is discarded the same way: it
// answers for the program the rebuild replaced, and the probe generation it
// started with no longer matches.
func (s *repoSession) RetryGitCapabilities() bool {
	if s == nil || !s.hasRepo || s.repo == nil || s.capsLoaded || s.capsErr == nil || s.capsRetrying {
		return false
	}
	s.capsRetrying = true
	capsGen := s.capsGen
	if !sessionRead(s, "git-capabilities", func(repo *git.Repo) (git.GitCapabilities, error) {
		return repo.Capabilities()
	}, func(caps git.GitCapabilities, err error) {
		if s.capsGen != capsGen {
			return
		}
		s.capsRetrying = false
		if err != nil {
			s.caps = git.GitCapabilities{}
			s.capsLoaded = false
			s.capsErr = err
			return
		}
		s.caps = caps
		s.capsLoaded = true
		s.capsErr = nil
	}) {
		s.capsRetrying = false
		return false
	}
	return true
}

// GitCapabilities returns the verified capability answer of the current
// repository generation. The bool is false while the first probe is still in
// flight and after a detection failure: an unverified state must never read
// as an answer.
func (s *repoSession) GitCapabilities() (git.GitCapabilities, bool) {
	if s.capsLoaded && s.capsErr == nil {
		return s.caps, true
	}
	return git.GitCapabilities{}, false
}

// GitCapabilitiesErr returns the detection failure of the current repository
// generation, or nil when the probe succeeded or has not finished yet.
func (s *repoSession) GitCapabilitiesErr() error { return s.capsErr }

// GitCapabilitiesRetrying reports whether an explicit probe retry is in flight.
func (s *repoSession) GitCapabilitiesRetrying() bool { return s.capsRetrying }

// SupportsRebaseUpdateRefs reports whether the repository's verified Git
// supports rebase --update-refs. Unverified or failed detection is never
// support: the answer is false until the probe succeeds.
func (s *repoSession) SupportsRebaseUpdateRefs() bool {
	caps, ok := s.GitCapabilities()
	return ok && caps.RebaseUpdateRefs
}

// SupportsStashStaged reports whether the repository's verified Git supports
// stash --staged. Unverified or failed detection is never support.
func (s *repoSession) SupportsStashStaged() bool {
	caps, ok := s.GitCapabilities()
	return ok && caps.StashStaged
}
