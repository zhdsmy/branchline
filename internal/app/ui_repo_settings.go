package app

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// repoSettingsReadScope is the sessionRead scope of the Repository Settings
// dialog's identity read.
const repoSettingsReadScope = "repo-settings-identity"

// repoSettingsUIState is the per-app state of the Repository Settings
// dialog: the two drafts, the identity the read produced — the expected
// value the overwrite-protected write compares the live one against — and
// the bookkeeping of the background read and save. Every field is owned by
// the UI thread; background workers receive captured values only and publish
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

// openRepoSettingsDialog opens the Repository Settings dialog of the active
// repository and starts the background read of the identities. Without a
// repository there is nothing the dialog could edit, so the call does
// nothing, exactly as the menu item's disabled state says. Everything of an
// earlier dialog — drafts, errors, a save in flight — is discarded: the
// generation advancing drops its completions.
func (a *app) openRepoSettingsDialog() {
	if !a.session.HasRepo() {
		return
	}
	st := repoSettingsUI(a)
	gen := st.gen + 1
	*st = repoSettingsUIState{
		repoGen: a.session.Generation(),
		open:    true,
		gen:     gen,
		loading: true,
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
	a.session.cancelRead(repoSettingsReadScope)
}

// retryRepoSettings restarts the identity read after a failure, exactly as
// opening the dialog starts it.
func (a *app) retryRepoSettings() {
	st := repoSettingsUI(a)
	if !st.open {
		return
	}
	st.gen++
	a.startRepoSettingsRead(st)
}

// startRepoSettingsRead reads the repository's own commit identity and the
// global one in the background through the session's read machinery: the
// repository switch or close drops the completion, and a retry supersedes
// the read still in flight. The global read never blocks the save — its
// failure only turns the placeholders into "Not set".
func (a *app) startRepoSettingsRead(st *repoSettingsUIState) {
	st.loading = true
	st.loaded = false
	st.readErr = ""
	st.globalErr = nil
	gen := st.gen
	type identities struct {
		local     git.Identity
		global    git.Identity
		globalErr error
	}
	sessionRead(a.session, repoSettingsReadScope, func(repo *git.Repo) (identities, error) {
		local, err := repo.LocalIdentityStrict()
		if err != nil {
			return identities{}, err
		}
		global, globalErr := repo.GlobalIdentity()
		return identities{local: local, global: global, globalErr: globalErr}, nil
	}, func(res identities, err error) {
		cur := repoSettingsUI(a)
		if cur.gen != gen {
			return
		}
		cur.loading = false
		cur.loaded = true
		if err != nil {
			cur.readErr = redactSessionError(err).Error()
			return
		}
		cur.readErr = ""
		cur.name = res.local.Name
		cur.email = res.local.Email
		cur.expected = res.local
		cur.global = res.global
		cur.globalErr = res.globalErr
	})
}

// draft is the draft the save compares and writes: the input texts without
// surrounding whitespace, as the safe write trims them before anything else.
func (st *repoSettingsUIState) draft() git.Identity {
	return git.Identity{
		Name:  strings.TrimSpace(st.name),
		Email: strings.TrimSpace(st.email),
	}
}

// saveReady reports whether Save can confirm: the read finished without an
// error, no save is running, and the draft differs from what was read — a
// save that would write nothing has no button.
func (st *repoSettingsUIState) saveReady() bool {
	if st.loading || !st.loaded || st.readErr != "" || st.saving {
		return false
	}
	return st.draft() != st.expected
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

// submitRepoSettings writes the draft into the repository's own
// configuration in the background. Everything the write needs is captured on
// the UI thread — the repository of the click included — so a repository
// switch during the write neither redirects it nor lets its completion land
// in the new repository's state: the write finishes on the repository it
// started in, and its completion is dropped with the dialog. The write is no
// session operation: it opens no Activity entry and never makes the session
// busy, as the settings window's global identity save does not either.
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
	st.saving = true
	st.saveErr = ""
	st.gen++
	gen := st.gen

	a.spawn(func() {
		err := repo.SafeSetLocalIdentity(next, expected, nil)
		a.post(func() {
			cur := repoSettingsUI(a)
			if cur.gen != gen {
				return
			}
			cur.saving = false
			if err != nil {
				if errors.Is(err, git.ErrLocalIdentityChanged) {
					cur.saveErr = "The repository's identity changed since it was read. Close and reopen this dialog to see it."
				} else {
					cur.saveErr = redactSessionError(err).Error()
				}
				return
			}
			cur.open = false
			cur.gen++
		})
	})
}

// repoSettingsDialog is the Repository Settings dialog: the commit identity
// of exactly the open repository. The read and the save run in the
// background; a failed read shows its cause with a retry, a failed save
// keeps the dialog open with the draft intact, and while either runs the
// controls it would contradict are disabled. The dialog mounts at the frame
// root, so it shows on either page and counts into the menu gate with every
// other dialog.
func (a *app) repoSettingsDialog(c *ui.Context) {
	p := a.pal
	st := repoSettingsUI(a)
	if !st.open {
		return
	}
	inputsDisabled := st.loading || st.readErr != "" || st.saving
	namePlaceholder := repoSettingsPlaceholder(st.global.Name, st.globalErr)
	emailPlaceholder := repoSettingsPlaceholder(st.global.Email, st.globalErr)

	_, cancelled, confirmed := dialogFrame(c, p, "repo-settings-modal", &st.open, "Repository Settings", 460, func() {
		ui.Text(c, "Commit Identity").FontSize(13).FontWeight(600).TextColor(p.text)
		ui.Text(c, "Commits in this repository use this name and email. Leave a field empty to use the global value.").FontSize(11.5).TextColor(p.muted).MaxWidth(424)

		if st.loading {
			ui.Row(c.Key("repo-settings-loading")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Repository Identity Loading").Busy(true).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).AccessHidden(true)
				ui.Text(c, "Loading…").FontSize(12).TextColor(p.muted).SingleLine()
			})
		} else if st.readErr != "" {
			ui.Text(c, st.readErr).FontSize(11.5).TextColor(p.danger).MaxWidth(424)
			ui.Row(c.Key("repo-settings-retry-row")).FillWidth().Justify(ui.Start).Children(func() {
				if ui.Button(c.Key("repo-settings-retry"), "Retry").Label("Retry").FontSize(11).Padding(2, 6).Clicked() {
					a.retryRepoSettings()
				}
			})
		}

		// Enter inside either field confirms exactly like Save: a focused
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
		if submitted && st.saveReady() {
			a.submitRepoSettings(st)
		}

		if st.saveErr != "" {
			ui.Text(c, st.saveErr).FontSize(11.5).TextColor(p.danger).MaxWidth(424)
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
