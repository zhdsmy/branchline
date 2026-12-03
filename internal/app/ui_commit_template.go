package app

import (
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// commitBoxDefaults is what one background read learns about the open
// repository's commit box seeds: the processed commit template — empty
// when none is set, or when the file holds only comments — the failure of
// reading a template that is set, and commit.gpgsign. The read runs the
// two git config lookups and the file read where the repository's git
// runs, never an executable of the repository's configuration.
type commitBoxDefaults struct {
	template    string
	templateErr error
	gpgSign     bool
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
	a.readIssueLinkRules()
}

// readCommitBoxDefaults loads the commit template and the repository's
// commit.gpgsign in one background read, at the two moments the box seeds
// itself: the repository opening, and a successful commit clearing the
// draft. The template fills the message box only when it is still empty
// then — no edit since the seeding started, no Amend ticked — because the
// box that holds anything already belongs to its user. The signing
// checkbox follows the configuration unless the user moved it since.
//
// The session's generation checks drop the read of a repository already
// switched away from before it reaches here.
func (a *app) readCommitBoxDefaults() {
	s := &a.changesView
	sessionRead(a.session, "commit-box-defaults", func(repo *git.Repo) (commitBoxDefaults, error) {
		var out commitBoxDefaults
		out.template, out.templateErr = repo.CommitTemplateText()
		out.gpgSign = repo.CommitGPGSign()
		return out, nil
	}, func(d commitBoxDefaults, err error) {
		if err != nil {
			// config --get of a repository that cannot be read at all: the
			// box seeds nothing and stays silent, exactly as a repository
			// without a template does.
			return
		}
		if d.templateErr != nil {
			s.templateErr = redactSessionError(d.templateErr).Error()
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
	})
}

// commitTemplateUnedited reports whether the message box holds exactly the
// commit template it was seeded with, whitespace at the edges excepted.
// Only a seeding counts: the comparison is against the text the fill wrote,
// so a template never filling this box never blocks or prefaces anything.
func commitTemplateUnedited(s *changesState) bool {
	return s.templateFilled != "" && strings.TrimSpace(s.message) == strings.TrimSpace(s.templateFilled)
}
