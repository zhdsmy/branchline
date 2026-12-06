package app

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// commitBoxRecentsState is the commit box's cache of the repository's recent
// commit messages, the pool the Options menu's Recent Messages submenu
// offers. git log never runs inside a frame: the messages are read once in
// the background whenever the snapshot's HEAD moves past the HEAD the cache
// answered for — the repository opening, a commit of the app's own, and an
// external commit the refresh picks up alike — and the menu replays the
// cache. reading suppresses a second read while one is in flight; a HEAD
// that moves during the read re-triggers after it lands, so the list never
// settles a commit behind.
type commitBoxRecentsState struct {
	repoGen   uint64
	head      string
	answered  bool
	reading   bool
	readHead  string
	messages  []string
}

const commitBoxRecentsScope = "commit-box-recents"

// syncCommitBoxRecents keeps the recent-messages cache aimed at the loaded
// snapshot's HEAD. A read failure — an unborn repository above all — answers
// as an empty list at that HEAD, so the menu shows its empty row instead of
// re-reading every frame. The check itself is comparisons only; frames at a
// settled HEAD run no git at all.
func (a *app) syncCommitBoxRecents() {
	st := featureState(a, func() *commitBoxRecentsState { return &commitBoxRecentsState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		st.head = ""
		st.answered = false
		st.reading = false
		st.messages = nil
	}
	if st.reading || !a.session.Loaded() || a.session.Loading() || a.session.Busy() {
		return
	}
	head := a.session.Snapshot().Status.Head
	if st.answered && st.head == head {
		return
	}
	st.reading = true
	st.readHead = head
	sessionRead(a.session, commitBoxRecentsScope, func(repo *git.Repo) ([]string, error) {
		return repo.RecentMessages(10)
	}, func(messages []string, err error) {
		st.reading = false
		// Error or not, the read answered for the HEAD it started at: an
		// unborn repository's empty list settles exactly like a read one.
		st.head = st.readHead
		st.answered = true
		st.messages = messages
	})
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
			msg := msg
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
	pushAfter := a.store != nil && a.store.Settings().PushAfterCommit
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
