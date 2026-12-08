package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// commitBoxPrefsCache caches the settings fields commitBox and its Options
// menu read on every frame, keyed by store.SettingsRev so steady frames pay
// only one revision check instead of cloning the whole Settings struct.
type commitBoxPrefsCache struct {
	cached bool
	rev    uint64
	prefs  store.Settings
}

func (c *commitBoxPrefsCache) hit(rev uint64) bool {
	return c.cached && c.rev == rev
}

// commitBoxPrefs returns the commit box's cached settings, refreshing only
// when store.SettingsRev advances. Only the scalar fields the commit box
// reads are stored, so no cloned settings slices are retained across frames.
func (a *app) commitBoxPrefs() store.Settings {
	if a.store == nil {
		return store.Settings{}
	}
	c := appFeatureState(a, func() *commitBoxPrefsCache { return &commitBoxPrefsCache{} })
	rev := a.store.SettingsRev()
	if c.hit(rev) {
		return c.prefs
	}
	full := a.store.Settings()
	c.prefs = store.Settings{
		PushAfterCommit:  full.PushAfterCommit,
		SubjectLow:       full.SubjectLow,
		SubjectLowSaved:  full.SubjectLowSaved,
		SubjectHigh:      full.SubjectHigh,
		SubjectHighSaved: full.SubjectHighSaved,
		PageGuide:        full.PageGuide,
		NoPageGuide:      full.NoPageGuide,
	}
	c.rev = rev
	c.cached = true
	return c.prefs
}

// commitBoxRecentsState is the commit box's cache of the repository's recent
// commit messages, the pool the Options menu's Recent Messages submenu
// offers. git log never runs inside a frame: the messages ride the commit
// box defaults' one background read, re-armed whenever the snapshot's HEAD
// moves past the HEAD the cache answered for — the repository opening, a
// commit of the app's own, and an external commit the refresh picks up
// alike — and the menu replays the cache. reading suppresses a second read
// while one is in flight; a HEAD that moves during the read re-triggers
// after it lands, so the list never settles a commit behind.
type commitBoxRecentsState struct {
	repoGen  uint64
	head     string
	answered bool
	reading  bool
	messages []string
}

// resetCommitBoxRecents clears the recent-messages cache for a repository
// generation change, keeping onRepoFirstLoaded and syncCommitBoxRecents aligned
// even when a repository opens while another page is active.
func (a *app) resetCommitBoxRecents(gen uint64) {
	st := featureState(a, func() *commitBoxRecentsState { return &commitBoxRecentsState{} })
	st.repoGen = gen
	st.head = ""
	st.answered = false
	st.reading = false
	st.messages = nil
}

// syncCommitBoxRecents keeps the recent-messages cache aimed at the loaded
// snapshot's HEAD. The re-read is the commit box defaults' own worker: a
// HEAD keying the cache is immutable — the walk from it answers the same
// messages forever — so frames at a settled HEAD run no git at all, and a
// repository opening or a commit needs no worker beyond the one the box
// always spawned.
func (a *app) syncCommitBoxRecents() {
	st := featureState(a, func() *commitBoxRecentsState { return &commitBoxRecentsState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		a.resetCommitBoxRecents(gen)
	}
	if st.reading || !a.session.Loaded() || a.session.Loading() || a.session.Busy() {
		return
	}
	head := a.session.Snapshot().Status.Head
	if st.answered && st.head == head {
		return
	}
	a.readCommitBoxDefaults()
}

// recentMessageFirstLine is the menu row of one recent message: its first
// line, whitespace at the edges off. RecentMessages already trimmed the
// message, so a non-empty one always yields a non-empty row.
func recentMessageFirstLine(message string) string {
	line, _, _ := strings.Cut(message, "\n")
	return strings.TrimSpace(line)
}

// commitBoxOptionsMenu builds the commit box's Options menu: the Recent
// Messages submenu offering the cached messages, then the two toggles —
// Push After Commit, which persists, and Skip Hooks, which holds for one
// commit. Choosing a recent message replaces the draft with that message
// whole, no confirmation: the Amend choice and the signing choice are not
// the draft and stay as they are.
func (a *app) commitBoxOptionsMenu(m *ui.Menu) {
	st := featureState(a, func() *commitBoxRecentsState { return &commitBoxRecentsState{} })
	s := &a.changesView
	m.Submenu("Recent Messages", func(sub *ui.Menu) {
		if len(st.messages) == 0 {
			sub.Item("No Recent Messages").Disabled(true)
			return
		}
		for _, msg := range st.messages {
			it := sub.Item(recentMessageFirstLine(msg))
			if strings.Contains(msg, "\n") {
				it.Tooltip(msg)
			}
			if it.Chosen() {
				s.message = msg
				s.messageTouched = true
			}
		}
	})
	m.Separator()
	pushAfter := a.commitBoxPrefs().PushAfterCommit
	if m.Item("Push After Commit").Checked(pushAfter).Chosen() {
		a.togglePushAfterCommit()
	}
	if m.Item("Skip Hooks").Checked(s.skipHooks).Chosen() {
		s.skipHooks = !s.skipHooks
	}
}

// togglePushAfterCommit flips the persisted push-after-commit preference,
// leaving every other setting untouched; a failed write surfaces as the
// settings toast, as the other preferences' writes do.
func (a *app) togglePushAfterCommit() {
	if a.store == nil {
		return
	}
	settings := a.store.Settings()
	settings.PushAfterCommit = !settings.PushAfterCommit
	if err := a.store.SetSettings(settings); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}
