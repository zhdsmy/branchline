package app

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/issuelink"
	"github.com/zhdsmy/branchline/internal/session"
)

// repoSettingsReadScope is the session.Read scope of the Repository Settings
// dialog's identity and rules read.
const repoSettingsReadScope = "repo-settings-identity"

// trackerRuleRow is one editable rule of the dialog's Issue Tracker
// section: the two field drafts and a stable id the row's element keys
// derive from, so removing a row never rekeys the rows after it.
type trackerRuleRow struct {
	id      int
	pattern string
	url     string
}

// repoSettingsUIState is the per-app state of the Repository Settings
// dialog: the identity drafts, the tracker rule rows, the repository's own
// tab width choice, what the read produced — the expected values the
// overwrite-protected writes compare the live ones against — and the
// bookkeeping of the background read and save. Every field is owned by the
// UI thread; background workers receive captured values only and publish
// through post.
type repoSettingsUIState struct {
	repoGen uint64

	open bool
	gen  int

	loading  bool
	loaded   bool
	readErr  string
	saving   bool
	saveErr  string
	name     string
	email    string
	expected git.Identity

	// trackerErr is the failure of reading the clone-local tracker rules;
	// like the identity read failure it blocks the save, since writing rules
	// read incompletely would risk overwriting what could not be read.
	trackerErr string
	// rules is the draft rows of the clone-local rules; loadedRules the
	// rules exactly as read, names included — the expected value the
	// protected write compares the live file against.
	rules       []trackerRuleRow
	nextRowID   int
	loadedRules []git.TrackerRule
	// sharedRules are the read-only rules of the working tree's
	// .issuetracker, and sharedErr the failure of reading them, which never
	// blocks a save.
	sharedRules []git.TrackerRule
	sharedErr   string

	// tabWidth is the repository's own diff tab width as read — 0 when it
	// uses the global one — and tabWidthDraft the popup's choice: one of the
	// rendered option strings, the Use Global one included.
	tabWidth      int
	tabWidthDraft string

	// global is the global identity the placeholders show; globalErr holds
	// its read failure, which never blocks a save — the placeholders merely
	// read "Not set" for it.
	global    git.Identity
	globalErr error
}

// repoSettingsUI returns the app's dialog state, discarding everything of a
// repository the session moved past: the drafts and the in-flight read and
// save belong to the repository the dialog was opened for, so a repository
// switch closes the dialog and a completion arriving afterwards is dropped
// by the generation that survived the reset.
func repoSettingsUI(a *app) *repoSettingsUIState {
	st := featureState(a, func() *repoSettingsUIState { return &repoSettingsUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		monotonic := st.gen + 1
		*st = repoSettingsUIState{repoGen: gen, gen: monotonic}
	}
	return st
}

// normalizedRepoTabWidth reads the repository's own tab width as the dialog
// shows it: the stored value when it is one of the choices, 0 — Use
// Global — for anything else.
func normalizedRepoTabWidth(width int) int {
	if width == 2 || width == 4 || width == 8 {
		return width
	}
	return 0
}

// globalDiffTabWidth is the global tab width in its display form: a stored
// 0 is the framework default of 4.
func globalDiffTabWidth(a *app) int {
	if w := a.session.Settings().DiffTabWidth; w != 0 {
		return w
	}
	return 4
}

// tabWidthChoice is the popup option of one width: Use Global for 0 with
// the global effective width in parentheses, the plain number otherwise.
func tabWidthChoice(width, global int) string {
	if width == 0 {
		return fmt.Sprintf("Use Global (%d)", global)
	}
	return strconv.Itoa(width)
}

// tabWidthOfChoice reads back a popup option: the Use Global one is 0.
func tabWidthOfChoice(choice string) int {
	if n, err := strconv.Atoi(choice); err == nil {
		return normalizedRepoTabWidth(n)
	}
	return 0
}

// openRepoSettingsDialog opens the Repository Settings dialog of the active
// repository and starts the background read of the identities and tracker
// rules. Without a repository there is nothing the dialog could edit, so
// the call does nothing, exactly as the menu item's disabled state says.
// Everything of an earlier dialog — drafts, errors, a save in flight — is
// discarded: the generation advancing drops its completions. The tab width
// reads from the session's meta copy synchronously: it is the repository's
// own setting, already in memory, so no read is owed for it.
func (a *app) openRepoSettingsDialog() {
	if !a.session.HasRepo() {
		return
	}
	st := repoSettingsUI(a)
	gen := st.gen + 1
	width := normalizedRepoTabWidth(a.session.Meta().Local.TabWidth)
	*st = repoSettingsUIState{
		repoGen:       a.session.Generation(),
		open:          true,
		gen:           gen,
		loading:       true,
		tabWidth:      width,
		tabWidthDraft: tabWidthChoice(width, globalDiffTabWidth(a)),
	}
	a.startRepoSettingsRead(st)
}

// closeRepoSettingsDialog closes the dialog: the generation advancing drops
// the completion of a read or save still in flight, and the read's git
// commands stop.
func (a *app) closeRepoSettingsDialog() {
	st := repoSettingsUI(a)
	st.open = false
	st.gen++
	a.session.CancelRead(repoSettingsReadScope)
}

// retryRepoSettings restarts the read after a failure, exactly as opening
// the dialog starts it.
func (a *app) retryRepoSettings() {
	st := repoSettingsUI(a)
	if !st.open {
		return
	}
	st.gen++
	a.startRepoSettingsRead(st)
}

// startRepoSettingsRead reads the repository's own commit identity, its
// clone-local and shared tracker rules, and the global identity in the
// background through the session's read machinery: the repository switch or
// close drops the completion, and a retry supersedes the read still in
// flight. The global read never blocks the save — its failure only turns
// the placeholders into "Not set" — and neither does the shared rules read:
// a shared file that cannot be read only shows its own error line.
func (a *app) startRepoSettingsRead(st *repoSettingsUIState) {
	st.loading = true
	st.loaded = false
	st.readErr = ""
	st.trackerErr = ""
	st.sharedErr = ""
	st.globalErr = nil
	gen := st.gen
	type settingsRead struct {
		local     git.Identity
		global    git.Identity
		globalErr error
		rules     []git.TrackerRule
		rulesErr  error
		shared    []git.TrackerRule
		sharedErr error
	}
	session.Read(a.session, repoSettingsReadScope, func(repo *git.Repo) (settingsRead, error) {
		var out settingsRead
		local, err := repo.LocalIdentityStrict()
		if err != nil {
			return settingsRead{}, err
		}
		out.local = local
		out.rules, out.rulesErr = repo.TrackerRulesStrict()
		out.shared, out.sharedErr = repo.SharedTrackerRules()
		out.global, out.globalErr = repo.GlobalIdentity()
		return out, nil
	}, func(res settingsRead, err error) {
		cur := repoSettingsUI(a)
		if cur.gen != gen {
			return
		}
		cur.loading = false
		cur.loaded = true
		if err != nil {
			cur.readErr = session.RedactError(err).Error()
			return
		}
		cur.readErr = ""
		cur.name = res.local.Name
		cur.email = res.local.Email
		cur.expected = res.local
		cur.global = res.global
		cur.globalErr = res.globalErr
		if res.rulesErr != nil {
			cur.trackerErr = session.RedactError(res.rulesErr).Error()
		}
		if res.sharedErr != nil {
			cur.sharedErr = session.RedactError(res.sharedErr).Error()
		}
		cur.loadedRules = slices.Clone(res.rules)
		cur.rules = nil
		for _, rule := range res.rules {
			cur.nextRowID++
			cur.rules = append(cur.rules, trackerRuleRow{id: cur.nextRowID, pattern: rule.Regex, url: rule.URL})
		}
		cur.sharedRules = slices.Clone(res.shared)
	})
}

// draft is the identity draft the save compares and writes: the input texts
// without surrounding whitespace, as the safe write trims them before
// anything else.
func (st *repoSettingsUIState) draft() git.Identity {
	return git.Identity{
		Name:  strings.TrimSpace(st.name),
		Email: strings.TrimSpace(st.email),
	}
}

// draftRules is the rules draft the save compares and writes: rows with
// both fields empty are ignored, the rest carry their text trimmed of
// surrounding whitespace. The rows know no names; the write names the new
// rules and keeps the names of the ones unchanged since the read.
func (st *repoSettingsUIState) draftRules() []git.TrackerRule {
	var out []git.TrackerRule
	for _, row := range st.rules {
		pattern := strings.TrimSpace(row.pattern)
		url := strings.TrimSpace(row.url)
		if pattern == "" && url == "" {
			continue
		}
		out = append(out, git.TrackerRule{Regex: pattern, URL: url})
	}
	return out
}

// ruleRowError is the validation error of one row, empty when the row is
// fine or both its fields are empty — an empty row is ignored rather than
// wrong. Exactly one empty field is an error, as is a pattern that does not
// compile or a URL that cannot link.
func ruleRowError(row trackerRuleRow) string {
	pattern := strings.TrimSpace(row.pattern)
	url := strings.TrimSpace(row.url)
	if pattern == "" && url == "" {
		return ""
	}
	if err := issuelink.Validate(pattern, url); err != nil {
		return err.Error()
	}
	return ""
}

// hasRowErrors reports whether any row blocks the save.
func (st *repoSettingsUIState) hasRowErrors() bool {
	for _, row := range st.rules {
		if ruleRowError(row) != "" {
			return true
		}
	}
	return false
}

// rulesContentEqual compares two rule lists by what linking uses: pattern
// and URL of every rule in order. Names are a file detail the comparison
// ignores.
func rulesContentEqual(a, b []git.TrackerRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Regex != b[i].Regex || a[i].URL != b[i].URL {
			return false
		}
	}
	return true
}

// tabWidthChanged reports whether the popup's choice differs from the width
// the dialog read.
func (st *repoSettingsUIState) tabWidthChanged() bool {
	return tabWidthOfChoice(st.tabWidthDraft) != st.tabWidth
}

// saveReady reports whether Save can confirm: the read finished without an
// error, no save is running, no rule row is invalid, and at least one of
// the three parts — the identity, the rules, the tab width — differs from
// what was read. A save that would write nothing has no button.
func (st *repoSettingsUIState) saveReady() bool {
	if st.loading || !st.loaded || st.readErr != "" || st.trackerErr != "" || st.saving || st.hasRowErrors() {
		return false
	}
	return st.draft() != st.expected ||
		!rulesContentEqual(st.draftRules(), st.loadedRules) ||
		st.tabWidthChanged()
}

// repoSettingsPlaceholder is what an empty field offers: the global value
// the key falls back to, or "Not set" when the global configuration does not
// hold one — its read failure included.
func repoSettingsPlaceholder(globalValue string, globalErr error) string {
	if globalErr != nil || globalValue == "" {
		return "Not set"
	}
	return globalValue
}

// submitRepoSettings writes the draft in three parts, ordered so the part
// needing no git never waits on the parts that do:
//
//  1. The tab width, when changed, writes into the repository's store entry
//     on the UI thread — the freshest Local, only its TabWidth replaced —
//     and the session's meta copy follows. A failure stops the whole save:
//     nothing else is written either.
//  2. In the background the identity writes first when changed, then the
//     rules when they changed and the identity succeeded.
//
// A full success closes the dialog and the display rules update at once, so
// the commit details link with the new rules from the next frame. A partial
// failure keeps the dialog open with the drafts intact and names the part
// that failed; the parts already written count as applied — their expected
// values advance — so saving again neither rewrites them nor fails them as
// changed underneath. Everything the write needs is captured on the UI
// thread, so a repository switch during the write neither redirects it nor
// lets its completion land in the new repository's state. The write is no
// session operation: it opens no Activity entry and never makes the session
// busy.
func (a *app) submitRepoSettings(st *repoSettingsUIState) {
	if st.saving || !st.saveReady() {
		return
	}
	repo := a.session.Repo()
	if repo == nil {
		return
	}
	next := st.draft()
	expected := st.expected
	nextRules := st.draftRules()
	expectedRules := slices.Clone(st.loadedRules)
	sharedForDisplay := slices.Clone(st.sharedRules)
	identityChanged := next != expected
	rulesChanged := !rulesContentEqual(nextRules, expectedRules)
	tabChanged := st.tabWidthChanged()
	tabWidth := tabWidthOfChoice(st.tabWidthDraft)

	st.saving = true
	st.saveErr = ""
	st.gen++
	gen := st.gen

	if tabChanged {
		repoID := a.session.Meta().ID
		cur, ok := a.store.Get(repoID)
		if !ok {
			st.saving = false
			st.saveErr = "Diff tab width: the repository is no longer in the store."
			return
		}
		cur.Local.TabWidth = tabWidth
		if err := a.store.UpdateLocal(repoID, cur.Local); err != nil {
			st.saving = false
			st.saveErr = "Diff tab width: " + err.Error()
			return
		}
		a.session.SetMetaTabWidth(tabWidth)
		st.tabWidth = tabWidth
	}

	if !identityChanged && !rulesChanged {
		st.saving = false
		st.open = false
		st.gen++
		return
	}

	post := a.postInTab()
	a.spawn(func() {
		var identityErr, rulesErr error
		if identityChanged {
			identityErr = repo.SafeSetLocalIdentity(next, expected, nil)
		}
		if identityErr == nil && rulesChanged {
			rulesErr = repo.SafeSetTrackerRules(nextRules, expectedRules, nil)
		}
		post(func() {
			cur := repoSettingsUI(a)
			if cur.gen != gen {
				return
			}
			cur.saving = false
			switch {
			case identityErr != nil:
				if errors.Is(identityErr, git.ErrLocalIdentityChanged) {
					cur.saveErr = "The repository's identity changed since it was read. Close and reopen this dialog to see it."
				} else {
					cur.saveErr = "Commit identity: " + session.RedactError(identityErr).Error()
				}
			case rulesErr != nil:
				if identityChanged {
					// The identity write succeeded before the rules failed:
					// it counts as applied, so the next save neither rewrites
					// it nor reads it as changed underneath.
					cur.expected = next
				}
				if errors.Is(rulesErr, git.ErrTrackerRulesChanged) {
					cur.saveErr = "Issue tracker: The issue tracker rules changed since they were read. Close and reopen this dialog to see them."
				} else {
					cur.saveErr = "Issue tracker: " + session.RedactError(rulesErr).Error()
				}
			default:
				if rulesChanged {
					issueLinksUI(a).setRules(nextRules, sharedForDisplay)
				}
				cur.open = false
				cur.gen++
			}
		})
	})
}

// sharedRuleNote is the reason a shared rule cannot link, empty when it
// can. The note shows beside the rule in the read-only list.
func sharedRuleNote(rule git.TrackerRule) string {
	if err := issuelink.Validate(rule.Regex, rule.URL); err != nil {
		return err.Error()
	}
	return ""
}

// repoSettingsTrackerSection renders the Issue Tracker section: the
// editable rows of the clone-local rules, the read-only shared rules, and
// the read error with its retry when the clone-local read failed. It
// reports whether Enter in one of the rule inputs was pressed.
func (a *app) repoSettingsTrackerSection(c *ui.Context, p palette, st *repoSettingsUIState, inputsDisabled bool) (submitted bool) {
	ui.Text(c, "Issue Tracker").FontSize(13).FontWeight(600).TextColor(p.text)
	ui.Text(c, "Text in commit messages that matches a pattern links to the URL. In the URL, $1, $2… stand for the pattern's groups.").FontSize(11.5).TextColor(p.muted).MaxWidth(524)

	if st.trackerErr != "" {
		ui.Text(c, st.trackerErr).FontSize(11.5).TextColor(p.danger).MaxWidth(524)
		if st.readErr == "" {
			ui.Row(c.Key("repo-tracker-retry-row")).FillWidth().Justify(ui.Start).Children(func() {
				if ui.Button(c.Key("repo-tracker-retry"), "Retry").Label("Retry").FontSize(11).Padding(2, 6).Clicked() {
					a.retryRepoSettings()
				}
			})
		}
		return false
	}

	// Clicks are collected and applied after the rows build: removing or
	// adding inside the loop would reindex the rows while they render.
	removeRule := -1
	addRule := false
	ui.Scroll(c.Key("repo-rules-scroll")).FillWidth().MaxHeight(150).Shrink(0).Children(func() {
		ui.Column(c).Gap(8).FillWidth().Children(func() {
			for i := range st.rules {
				row := &st.rules[i]
				key := fmt.Sprintf("repo-rule-%d", row.id)
				ui.Column(c.Key(key)).Gap(2).FillWidth().Children(func() {
					ui.Row(c.Key(key + "-row")).Gap(6).AlignItems(ui.Center).FillWidth().Children(func() {
						n := strconv.Itoa(i + 1)
						in := ui.TextInput(c.Key(key+"-pattern"), &row.pattern).Width(170).Shrink(0).Placeholder(`#(\d+)`).Label("Rule " + n + " Pattern").Disabled(inputsDisabled)
						submitted = submitted || in.Submitted()
						in = ui.TextInput(c.Key(key+"-url"), &row.url).Grow(1).MinWidth(0).Placeholder("https://example.com/issues/$1").Label("Rule " + n + " URL").Disabled(inputsDisabled)
						submitted = submitted || in.Submitted()
						if ui.Button(c.Key(key+"-remove"), "Remove").Label("Remove Rule").FontSize(11).Padding(2, 6).Disabled(inputsDisabled).Clicked() && !inputsDisabled {
							removeRule = i
						}
					})
					if errText := ruleRowError(*row); errText != "" {
						ui.Text(c, errText).FontSize(11).TextColor(p.danger).MaxWidth(524)
					}
				})
			}
		})
	})
	ui.Row(c.Key("repo-rule-add-row")).FillWidth().Justify(ui.Start).Children(func() {
		if ui.Button(c.Key("repo-rule-add"), "Add Rule").Label("Add Rule").FontSize(11).Padding(2, 6).Disabled(inputsDisabled).Clicked() && !inputsDisabled {
			addRule = true
		}
	})
	ui.Text(c, "Saved for this clone only.").FontSize(11).TextColor(p.faint)

	if removeRule >= 0 && removeRule < len(st.rules) {
		st.rules = slices.Delete(st.rules, removeRule, removeRule+1)
	}
	if addRule {
		st.nextRowID++
		st.rules = append(st.rules, trackerRuleRow{id: st.nextRowID})
	}

	if st.sharedErr != "" {
		ui.Text(c, "Shared through .issuetracker in the repository: "+st.sharedErr).FontSize(11).TextColor(p.danger).MaxWidth(524)
	} else if len(st.sharedRules) > 0 {
		ui.Text(c, "Shared through .issuetracker in the repository:").FontSize(11.5).TextColor(p.muted)
		shown := st.sharedRules
		capped := false
		if len(shown) > issuelink.MaxRules {
			shown = shown[:issuelink.MaxRules]
			capped = true
		}
		for _, rule := range shown {
			line := rule.Regex + " → " + rule.URL
			if note := sharedRuleNote(rule); note != "" {
				line += " — " + note
			}
			ui.Text(c, line).FontSize(11).Font("monospace").TextColor(p.muted).MaxWidth(524)
		}
		if capped {
			ui.Text(c, fmt.Sprintf("Only the first %d rules are used.", issuelink.MaxRules)).FontSize(11).TextColor(p.faint)
		}
	}
	return submitted
}

// repoSettingsDialog is the Repository Settings dialog: the commit identity,
// the issue tracker rules and the diff tab width of exactly the open
// repository. The read and the save run in the background; a failed read
// shows its cause with a retry, a failed save keeps the dialog open with
// the drafts intact, and while either runs the controls it would contradict
// are disabled. The dialog mounts at the frame root, so it shows on either
// page and counts into the menu gate with every other dialog.
func (a *app) repoSettingsDialog(c *ui.Context) {
	p := a.pal
	st := repoSettingsUI(a)
	if !st.open {
		return
	}
	inputsDisabled := st.loading || st.readErr != "" || st.trackerErr != "" || st.saving
	namePlaceholder := repoSettingsPlaceholder(st.global.Name, st.globalErr)
	emailPlaceholder := repoSettingsPlaceholder(st.global.Email, st.globalErr)

	_, cancelled, confirmed := dialogFrame(c, p, "repo-settings-modal", &st.open, "Repository Settings", 560, func() {
		ui.Text(c, "Commit Identity").FontSize(13).FontWeight(600).TextColor(p.text)
		ui.Text(c, "Commits in this repository use this name and email. Leave a field empty to use the global value.").FontSize(11.5).TextColor(p.muted).MaxWidth(524)

		if st.loading {
			ui.Row(c.Key("repo-settings-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Repository Identity Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).AccessHidden(true)
				ui.Text(c, "Loading…").FontSize(12).TextColor(p.muted).SingleLine()
			})
		} else if st.readErr != "" {
			ui.Text(c, st.readErr).FontSize(11.5).TextColor(p.danger).MaxWidth(524)
			ui.Row(c.Key("repo-settings-retry-row")).FillWidth().Justify(ui.Start).Children(func() {
				if ui.Button(c.Key("repo-settings-retry"), "Retry").Label("Retry").FontSize(11).Padding(2, 6).Clicked() {
					a.retryRepoSettings()
				}
			})
		}

		// Enter inside any field confirms exactly like Save: a focused
		// single-line input takes the key before every window shortcut, so
		// the frame's Enter never fires for the same press and the input's
		// own submission is the only signal of it.
		submitted := false
		ui.Form(c, func() {
			ui.Field(c, "User Name", func() {
				in := ui.TextInput(c.Key("repo-user-name"), &st.name).FillWidth().Placeholder(namePlaceholder).Label("Repository user name").AutoFocus().Disabled(inputsDisabled)
				submitted = submitted || in.Submitted()
			})
			ui.Field(c, "User Email", func() {
				in := ui.TextInput(c.Key("repo-user-email"), &st.email).FillWidth().Placeholder(emailPlaceholder).Label("Repository user email").Disabled(inputsDisabled)
				submitted = submitted || in.Submitted()
			})
		})

		if !st.loading {
			submitted = a.repoSettingsTrackerSection(c, p, st, inputsDisabled) || submitted

			ui.Text(c, "Diff").FontSize(13).FontWeight(600).TextColor(p.text)
			ui.Form(c, func() {
				ui.Field(c, "Tab Width", func() {
					global := globalDiffTabWidth(a)
					options := []string{tabWidthChoice(0, global), "2", "4", "8"}
					// A stored choice outside the offered ones — a dialog
					// opened before the global width changed — still shows
					// its own value.
					if !slices.Contains(options, st.tabWidthDraft) {
						options = append(options, st.tabWidthDraft)
					}
					ui.Select(c.Key("repo-tab-width"), &st.tabWidthDraft, options).Label("Repository Diff Tab Width").Disabled(inputsDisabled)
				})
			})
		}

		if submitted && st.saveReady() {
			a.submitRepoSettings(st)
		}

		if st.saveErr != "" {
			ui.Text(c, st.saveErr).FontSize(11.5).TextColor(p.danger).MaxWidth(524)
		}
	},
		dialogAction{key: "repo-settings-cancel", text: "Cancel", label: "Cancel", disabled: st.saving},
		dialogAction{key: "repo-settings-save", text: "Save", label: "Save Repository Settings", disabled: !st.saveReady()})
	if cancelled {
		a.closeRepoSettingsDialog()
	} else if confirmed {
		a.submitRepoSettings(st)
	} else if !st.open {
		// Escape and the click outside close through the open flag; both are
		// the cancel that writes nothing.
		a.closeRepoSettingsDialog()
	}
}
