package app

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// openSigningKeyDialog opens the Signing Key dialog of the commit box and
// starts the read of the key list.
func (a *app) openSigningKeyDialog() {
	a.changesView.signKeyOpen = true
	a.loadSigningKeys()
}

// retrySigningKeys restarts the key read after a failure, exactly as
// opening the dialog starts it.
func (a *app) retrySigningKeys() {
	if !a.changesView.signKeyOpen {
		return
	}
	a.loadSigningKeys()
}

// loadSigningKeys reads the key list of the gpg the repository's git signs
// with, in the background. GPGKeys executes the repository's gpg.program,
// so it runs only from here — the dialog open or its retry, both the
// user's doing — never while the repository opens, refreshes or draws.
func (a *app) loadSigningKeys() {
	s := &a.changesView
	s.signKeysLoading = true
	s.signKeys = nil
	s.signKeysErr = ""
	s.signKeysNoGPG = false
	session.Read(a.session, "commit-sign-keys", func(repo *git.Repo) ([]git.GPGKey, error) {
		return repo.GPGKeys()
	}, func(keys []git.GPGKey, err error) {
		s.signKeysLoading = false
		if err != nil {
			if errors.Is(err, git.ErrNoGPG) {
				s.signKeysNoGPG = true
			} else {
				s.signKeysErr = session.RedactError(err).Error()
			}
			return
		}
		s.signKeys = keys
	})
}

// chooseSigningKey records the picked key — empty for Default — in the
// repository's own settings, where it survives the app restarting, and
// closes the dialog. A write the store cannot finish leaves the choice in
// this session and reports as the settings toast.
func (a *app) chooseSigningKey(id string) {
	s := &a.changesView
	s.signKey = id
	s.signKeyOpen = false
	a.session.CancelRead("commit-sign-keys")
	if a.store == nil {
		return
	}
	repoID := a.session.Meta().ID
	if repoID == "" {
		return
	}
	meta, ok := a.store.Get(repoID)
	if !ok {
		return
	}
	local := meta.Local
	local.GPGKey = id
	if err := a.store.UpdateLocal(repoID, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// signingKeyDialog is the key picker of the commit box's Sign choice:
// Default — gpg's own key or the user.signingkey git knows — then every
// key of the gpg the repository's git signs with. Keys load in the
// background after the dialog opens, expired and revoked ones are listed
// but cannot be picked, and a read failure shows its cause with a retry.
// The dialog has no confirm button of its own: clicking a usable row is
// the choice.
func (a *app) signingKeyDialog(c *ui.Context) {
	p := a.pal
	s := &a.changesView
	if !s.signKeyOpen {
		return
	}
	dismissed, cancelled, _ := dialogFrame(c, p, "sign-key-modal", &s.signKeyOpen, "Signing Key", 430, func() {
		a.signingKeyRow(c, p, "Default", "", false)
		switch {
		case s.signKeysLoading:
			ui.Text(c, "Loading keys…").FontSize(12).TextColor(p.muted)
		case s.signKeysNoGPG:
			ui.Text(c, "GPG is not installed where this repository's git runs.").FontSize(12).TextColor(p.muted).MaxWidth(390)
		case s.signKeysErr != "":
			ui.Text(c, s.signKeysErr).FontSize(12).TextColor(p.muted).MaxWidth(390)
			if ui.Button(c.Key("sign-key-retry"), "Retry").Label("Retry").FontSize(11).Padding(2, 6).Clicked() {
				a.retrySigningKeys()
			}
		default:
			for _, key := range s.signKeys {
				a.signingKeyRow(c, p, key.Label(), key.ID, key.Unusable)
			}
		}
	},
		dialogAction{key: "sign-key-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{})
	// A dismissal already closed the modal through its open flag; the
	// cancel button closes it here, and either stops an in-flight read.
	if cancelled || dismissed {
		s.signKeyOpen = false
		a.session.CancelRead("commit-sign-keys")
	}
}

// signingKeyRow is one selectable row of the Signing Key dialog: the key's
// label, chosen when clicked. In a label too long for the row the user gives
// way and the ID stays whole. An unusable key — expired, revoked or
// disabled — is drawn faint with its reason and answers no click.
func (a *app) signingKeyRow(c *ui.Context, p palette, label, id string, unusable bool) {
	s := &a.changesView
	rowLabel := "Signing key " + label
	if unusable {
		rowLabel += ", expired or revoked"
	}
	row := ui.Row(c.Key("sign-key-row-" + id + "-" + label)).
		FillWidth().
		Height(28).
		PaddingX(8).
		Gap(6).
		Radius(6).
		AlignItems(ui.Center).
		Focusable().
		Role(ui.RoleListItem).
		Label(rowLabel).
		AccessSelected(s.signKey == id).
		Disabled(unusable)
	switch {
	case unusable:
	case s.signKey == id:
		row.Background(p.selected)
	case row.Hovered():
		row.Background(p.hover)
	}
	color := p.text
	if unusable {
		color = p.faint
	}
	row.Children(func() {
		name, hasID := strings.CutSuffix(label, " ("+id+")")
		ui.Text(c, name).FontSize(12.5).TextColor(color).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		if hasID {
			ui.Text(c, "("+id+")").FontSize(12.5).TextColor(color).SingleLine().Shrink(0)
		}
		ui.Spacer(c)
		if unusable {
			ui.Text(c, "(expired or revoked)").FontSize(11).TextColor(p.faint).SingleLine().Shrink(0)
		}
	})
	if !unusable && row.Clicked() {
		a.chooseSigningKey(id)
	}
}
