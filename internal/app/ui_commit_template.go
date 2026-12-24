package app

import (
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// commitBoxDefaults is what one background read learns about the open
// repository's per-repository seeds: the processed commit template — empty
// when none is set, or when the file holds only comments — the failure of
// reading a template that is set, commit.gpgsign, the two issue tracker
// rule sets the commit details link with, and the recent commit messages
// the Options menu offers with the HEAD they were read at. The read runs
// where the repository's git runs, never an executable of the repository's
// configuration. One read carries everything a repository opening needs so
// exactly one worker follows the initial snapshot load; a rule set that
// cannot be read is no error here — its rules simply never link, exactly as
// a repository without rules shows.
type commitBoxDefaults struct {
	template    string
	templateErr error
	gpgSign     bool
	cloneRules  []git.TrackerRule
	sharedRules []git.TrackerRule
	messages    []string
	messagesRev string
}

// onRepoFirstLoaded runs once per repository generation right after the
// initial snapshot load succeeds. If the repository opened while another
// page was active, resetChangesForRepo runs first so visiting Local Changes
// later keeps the loaded template and signing defaults.
func (a *app) onRepoFirstLoaded() {
	if a.changesView.repoGen != a.session.Generation() {
		a.resetChangesForRepo()
	}
	a.readCommitBoxDefaults()
}

// readCommitBoxDefaults loads the commit template, the repository's
// commit.gpgsign, its issue tracker rules and the recent commit messages
// in one background read, at the moments the box seeds itself: the
// repository opening, a successful commit clearing the draft, and the
// frame noticing HEAD moved past the messages' cache. The template fills
// the message box only when it is still empty then — no edit since the
// seeding started, no Amend ticked — because the box that holds anything
// already belongs to its user. The signing checkbox follows the
// configuration unless the user moved it since. The rule sets ride the
// same read because the repository opening spawns exactly one worker past
// the initial snapshot load; their failures never surface, an unreadable
// file reading as no rules. The messages ride it too — the walk from a
// commit answers the same messages forever — so neither the opening nor a
// commit of the app's own pays a second worker for them, and the HEAD they
// were read at goes back to the cache alongside, read live in the worker
// because the snapshot the caller saw predates the commit that triggered
// the read.
//
// The session's generation checks drop the read of a repository already
// switched away from before it reaches here.
func (a *app) readCommitBoxDefaults() {
	s := &a.changesView
	st := featureState(a, func() *commitBoxRecentsState { return &commitBoxRecentsState{} })
	st.reading = true
	fallbackHead := a.session.Snapshot().Status.Head
	if !session.Read(a.session, "commit-box-defaults", func(repo *git.Repo) (commitBoxDefaults, error) {
		var out commitBoxDefaults
		repo = repo.WithoutTransports()
		box := repo.CommitBoxConfig()
		out.template, out.templateErr = box.Template, box.TemplateErr
		out.gpgSign = box.GPGSign
		if rules, err := repo.TrackerRulesStrict(); err == nil {
			out.cloneRules = rules
		}
		if rules, err := repo.SharedTrackerRules(); err == nil {
			out.sharedRules = rules
		}
		// A read failure — an unborn repository above all — answers as the
		// empty list at whatever HEAD the repository has; the live HEAD read
		// afterwards keeps the cache key as close to the walk as git allows,
		// falling back to the snapshot HEAD if PathHash fails transiently so
		// frames never spin in a retry loop.
		out.messages, _ = repo.RecentMessages(10)
		if head, err := repo.PathHash("HEAD"); err == nil {
			out.messagesRev = head
		} else if fallbackHead != "" {
			out.messagesRev = fallbackHead
		}
		return out, nil
	}, func(d commitBoxDefaults, err error) {
		st.reading = false
		if err != nil {
			// config --get of a repository that cannot be read at all: the
			// box seeds nothing and stays silent, exactly as a repository
			// without a template does.
			return
		}
		st.messages = d.messages
		st.head = d.messagesRev
		st.answered = true
		issueLinksUI(a).setRules(d.cloneRules, d.sharedRules)
		if d.templateErr != nil {
			s.templateErr = session.RedactError(d.templateErr).Error()
		} else {
			s.templateErr = ""
		}
		s.signConfig = d.gpgSign
		if !s.signTouched {
			s.signCommit = d.gpgSign
		}
		if d.templateErr != nil || d.template == "" {
			return
		}
		if strings.TrimSpace(s.message) != "" || s.messageTouched || s.amend {
			return
		}
		s.message = d.template
		s.templateFilled = d.template
		s.messageTouched = false
	}) {
		st.reading = false
	}
}

// commitTemplateUnedited reports whether the message box holds exactly the
// commit template it was seeded with, whitespace at the edges excepted.
// Only a seeding counts: the comparison is against the text the fill wrote,
// so a template never filling this box never blocks or prefaces anything.
func commitTemplateUnedited(s *changesState) bool {
	return s.templateFilled != "" && strings.TrimSpace(s.message) == strings.TrimSpace(s.templateFilled)
}
