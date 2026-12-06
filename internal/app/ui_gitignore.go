package app

import (
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// changesIgnoreSubmenu adds the Ignore submenu of an untracked file row:
// one item per rule the file's path offers — the exact file, the
// extension, and every parent folder nearest first — labeled with the rule
// itself. Only untracked files carry it: ignoring a tracked file changes
// nothing until it leaves the index, which the menu does not do, and an
// ignored file cannot list as a change in the first place. The submenu is
// disabled while a write is in flight, exactly as the write entries beside
// it. The rules act on the row's file alone, never on the selection.
func (a *app) changesIgnoreSubmenu(m *ui.Menu, f git.FileChange) {
	if f.Status != '?' {
		return
	}
	rules := git.IgnoreRules(f.Path)
	if len(rules) == 0 {
		return
	}
	busy := a.session.Busy()
	m.Submenu("Ignore", func(sub *ui.Menu) {
		for _, rule := range rules {
			if sub.Item(rule.Pattern).ID("ignore-" + rule.Pattern).Disabled(busy).Chosen() {
				a.addIgnoreRule(f.Path, rule.Pattern)
			}
		}
	}).Disabled(busy)
}

// addIgnoreRule appends one rule to the repository's .gitignore through the
// session's write path. The toast names the outcome: the rule as it went
// in, or that .gitignore already carries it — a duplicate writes nothing,
// so the file and its bytes stay exactly as they were. The write never
// stages .gitignore, so after the refresh the ignored file is gone from
// the change list and .gitignore shows as an ordinary worktree change.
func (a *app) addIgnoreRule(path, rule string) {
	if a.session.Busy() {
		return
	}
	var added int
	a.session.doThen("Update .gitignore", func(repo *git.Repo) error {
		n, err := repo.AddToGitignore(rule)
		added = n
		return err
	}, func(err error) {
		if err != nil {
			return
		}
		if added == 0 {
			a.toast = ".gitignore already has " + rule
		} else {
			a.toast = "Added " + rule + " to .gitignore"
		}
	})
}
