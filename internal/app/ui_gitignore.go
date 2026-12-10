package app

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// gitignoreTemplateCountScope is the session.Read scope of the template
// dialog's untracked-file count: a new choice supersedes the read in
// flight, and closing the dialog cancels it.
const gitignoreTemplateCountScope = "gitignore-template-count"

// gitignoreTemplateUIState is the per-app state of the Add .gitignore
// Template dialog: the built-in templates, the row chosen in the list, and
// the bookkeeping of the untracked-file count the choice's rules would
// cover. Every field is owned by the UI thread; background workers receive
// captured values only and publish through post.
type gitignoreTemplateUIState struct {
	repoGen uint64

	open bool
	gen  int

	// templates is the built-in template list in the template file's own
	// order; selected is the row the user chose, -1 for none yet.
	templates     []git.GitignoreTemplate
	selected      int
	list          ui.ListState
	previewScroll ui.ScrollState

	// counting is a count read in flight; countFor names the template the
	// last finished count belongs to, count its untracked files, and
	// countErr the read's failure, empty when there is none.
	counting bool
	countFor string
	count    int
	countErr string
}

// gitignoreTemplateUI returns the app's dialog state, discarding everything
// of a repository the session moved past: the choice and the counts belong
// to the repository the dialog was opened for, so a repository switch
// closes the dialog and a completion arriving afterwards is dropped by the
// generation that survived the reset.
func gitignoreTemplateUI(a *app) *gitignoreTemplateUIState {
	st := featureState(a, func() *gitignoreTemplateUIState { return &gitignoreTemplateUIState{selected: -1} })
	if gen := a.session.Generation(); st.repoGen != gen {
		monotonic := st.gen + 1
		*st = gitignoreTemplateUIState{repoGen: gen, gen: monotonic, selected: -1}
	}
	return st
}

// openGitignoreTemplateDialog opens the Add .gitignore Template dialog of
// the active repository. Without a repository there is nothing the rules
// could apply to, so the call does nothing, exactly as the menu item's
// disabled state says. Everything of an earlier opening is discarded: the
// generation advancing drops its completions.
func (a *app) openGitignoreTemplateDialog() {
	if !a.session.HasRepo() {
		return
	}
	st := gitignoreTemplateUI(a)
	gen := st.gen + 1
	*st = gitignoreTemplateUIState{
		repoGen:   a.session.Generation(),
		open:      true,
		gen:       gen,
		templates: git.GitignoreTemplates(),
		selected:  -1,
	}
}

// closeGitignoreTemplateDialog closes the dialog: the generation advancing
// drops the completion of a count read still in flight, and canceling the
// read stops its git instead of letting it finish unseen.
func (a *app) closeGitignoreTemplateDialog() {
	st := gitignoreTemplateUI(a)
	st.open = false
	st.gen++
	a.session.CancelRead(gitignoreTemplateCountScope)
}

// startGitignoreTemplateCount reads how many untracked files the chosen
// template's rules would ignore, through the session's read machinery in
// the dialog's own scope: a new choice supersedes the read in flight, and
// the completion applies only while the same template is still the choice,
// so a stale answer of the choice before never replaces a newer one.
func (a *app) startGitignoreTemplateCount() {
	st := gitignoreTemplateUI(a)
	if !st.open || st.selected < 0 || st.selected >= len(st.templates) {
		return
	}
	tpl := st.templates[st.selected]
	st.counting = true
	st.countErr = ""
	gen := st.gen
	started := session.Read(a.session, gitignoreTemplateCountScope, func(repo *git.Repo) ([]string, error) {
		return repo.CheckIgnore(tpl.Patterns)
	}, func(matched []string, err error) {
		cur := gitignoreTemplateUI(a)
		if cur.gen != gen || !cur.open || cur.selected < 0 || cur.selected >= len(cur.templates) || cur.templates[cur.selected].Name != tpl.Name {
			return
		}
		cur.counting = false
		cur.countFor = tpl.Name
		cur.count = len(matched)
		if err != nil {
			cur.countErr = session.RedactError(err).Error()
		}
	})
	if !started {
		st.counting = false
	}
}

// gitignoreTemplateSelectionChanged follows the list's choice: the stale
// count of the template before leaves the screen, and the new choice's
// count starts reading.
func (a *app) gitignoreTemplateSelectionChanged() {
	st := gitignoreTemplateUI(a)
	st.previewScroll.Y = 0
	st.countFor = ""
	st.countErr = ""
	a.startGitignoreTemplateCount()
}

// submitGitignoreTemplate appends the chosen template's rules to the
// repository's .gitignore through the session's write path and closes the
// dialog. The toast names the outcome: how many patterns went in, or that
// .gitignore already carries every one of them — a duplicate writes
// nothing. The write never stages .gitignore, so after the refresh the
// files the rules cover leave the change list and .gitignore shows as an
// ordinary worktree change.
func (a *app) submitGitignoreTemplate() {
	st := gitignoreTemplateUI(a)
	if !st.open || st.selected < 0 || st.selected >= len(st.templates) || a.session.Busy() {
		return
	}
	tpl := st.templates[st.selected]
	st.open = false
	st.gen++
	a.session.CancelRead(gitignoreTemplateCountScope)
	name, patterns := tpl.Name, tpl.Patterns
	var added int
	a.session.DoThen("Update .gitignore", func(repo *git.Repo) error {
		n, err := repo.AddToGitignore(patterns)
		added = n
		return err
	}, func(err error) {
		if err != nil {
			return
		}
		if added == 0 {
			a.toast = ".gitignore already has every pattern of " + name
		} else {
			a.toast = "Added " + strconv.Itoa(added) + " patterns to .gitignore"
		}
	})
}

// gitignoreTemplateDialog is the Add .gitignore Template dialog: the
// built-in templates on the left, the chosen template's rules previewed
// beside them, the count of untracked files they would ignore underneath,
// and Cancel and Add in the footer. The dialog mounts at the frame root,
// so it shows on either page and counts into the menu gate with every
// other dialog.
func (a *app) gitignoreTemplateDialog(c *ui.Context) {
	p := a.pal
	st := gitignoreTemplateUI(a)
	if !st.open {
		return
	}
	busy := a.session.Busy()

	_, cancelled, confirmed := dialogFrame(c, p, "gitignore-template-modal", &st.open, "Add .gitignore Template", 600, func() {
		a.gitignoreTemplateBody(c, p, st)
	},
		dialogAction{key: "gitignore-template-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "gitignore-template-add", text: "Add", label: "Add", disabled: busy || st.selected < 0})
	if confirmed && st.selected >= 0 && !busy {
		a.submitGitignoreTemplate()
		return
	}
	if cancelled || !st.open {
		a.closeGitignoreTemplateDialog()
	}
}

// gitignoreTemplateBody renders the template list, the preview of the
// chosen template's rules, and the count line.
func (a *app) gitignoreTemplateBody(c *ui.Context, p palette, st *gitignoreTemplateUIState) {
	ui.Row(c.Key("gnt-main")).FillWidth().Gap(10).Children(func() {
		a.gitignoreTemplateList(c, p, st)
		ui.Column(c.Key("gnt-right")).Grow(1).MinWidth(0).Gap(8).Children(func() {
			a.gitignoreTemplatePreview(c, p, st)
			a.gitignoreTemplateCountLine(c, p, st)
		})
	})
}

// gitignoreTemplateList renders the template names: one row per template
// in the file's own order, choosing one by clicking. The list takes the
// height of a handful of rows and scrolls for the rest.
func (a *app) gitignoreTemplateList(c *ui.Context, p palette, st *gitignoreTemplateUIState) {
	st.list.Key = func(row int) any { return st.templates[row].Name }
	st.list.Selected = &st.selected
	st.list.Label = func(row int) string { return "Template " + st.templates[row].Name }
	listTheme := *c.Theme()
	listTheme.Accent = p.listSelected
	listTheme.AccentText = p.onAccent
	height := float32(len(st.templates)*21 + 5)
	if height > 132 {
		height = 132
	}
	ui.Themed(c.Key("gnt-list-theme"), &listTheme).
		Width(150).Height(height).Shrink(0).Background(ui.Transparent).
		Children(func() {
			list := ui.List(c.Key("gnt-list"), &st.list, len(st.templates)).
				FillWidth().FillHeight().Gap(1).Padding(2, 2).
				Rows(func(row ui.ListRow) {
					textColor := p.text
					if row.Emphasized() {
						textColor = p.onAccent
					}
					ui.Row(row.Context).
						Height(20).
						FillWidth().
						PaddingX(6).
						AlignItems(ui.Center).
						Children(func() {
							ui.Text(row.Context, st.templates[row.Index].Name).FontSize(12).TextColor(textColor).SingleLine().Ellipsis("…")
						})
				})
			if list.Changed() && st.selected >= 0 && st.selected < len(st.templates) {
				a.gitignoreTemplateSelectionChanged()
			}
		})
}

// gitignoreTemplatePreview renders the chosen template's rules in a
// read-only monospace block, scrolling when they run long. Nothing shows
// before the first choice.
func (a *app) gitignoreTemplatePreview(c *ui.Context, p palette, st *gitignoreTemplateUIState) {
	if st.selected < 0 || st.selected >= len(st.templates) {
		ui.Text(c, "Choose a template to preview its rules.").FontSize(12).TextColor(p.muted).MaxWidth(400)
		return
	}
	ui.Scroll(c.Key("gnt-preview-scroll")).FillWidth().MaxHeight(132).Shrink(0).TrackScroll(&st.previewScroll).Children(func() {
		ui.Text(c, st.templates[st.selected].Patterns).Font("monospace").FontSize(11).TextColor(p.text)
	})
}

// gitignoreTemplateCountLine renders how many untracked files the chosen
// template's rules would ignore: the counting line while the read runs,
// the failure it stopped with, or the finished count, singular and plural.
func (a *app) gitignoreTemplateCountLine(c *ui.Context, p palette, st *gitignoreTemplateUIState) {
	if st.selected < 0 || st.selected >= len(st.templates) {
		return
	}
	name := st.templates[st.selected].Name
	switch {
	case st.counting:
		ui.Text(c, "Counting…").FontSize(12).TextColor(p.muted).SingleLine()
	case st.countFor != name:
		// The choice just moved: nothing of it has landed yet.
	case st.countErr != "":
		ui.Text(c, st.countErr).FontSize(11.5).TextColor(p.danger).MaxWidth(400)
	case st.count == 0:
		ui.Text(c, "Ignores no untracked files.").FontSize(12).TextColor(p.text).SingleLine()
	case st.count == 1:
		ui.Text(c, "Ignores 1 untracked file.").FontSize(12).TextColor(p.text).SingleLine()
	default:
		ui.Text(c, "Ignores "+strconv.Itoa(st.count)+" untracked files.").FontSize(12).TextColor(p.text).SingleLine()
	}
}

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
				a.addIgnoreRule(rule.Pattern)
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
func (a *app) addIgnoreRule(rule string) {
	if a.session.Busy() {
		return
	}
	var added int
	a.session.DoThen("Update .gitignore", func(repo *git.Repo) error {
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
