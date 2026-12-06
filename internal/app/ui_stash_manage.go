package app

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// This file owns the stash management actions beyond the single Apply, Pop
// and Drop of ui_stash.go: the Rename Stash dialog rewriting one entry's
// message, the Save as Patch export of an entry, and the Drop Stashes
// dialog deleting several checked entries at once. Every write re-verifies
// the identity the dialog captured on the UI thread before touching the
// reflog, as the single-entry operations do.

// openRenameStashDialog captures the identity of s from the stash list of
// the loaded snapshot and opens the Rename Stash dialog. The input starts
// from the entry's current message with every rune selected, so typing
// replaces the whole draft.
func (a *app) openRenameStashDialog(s git.Stash) {
	st := a.stashUI()
	st.renTarget = captureStashTarget(a.session.Snapshot().Stashes, s)
	st.renMessage = strings.TrimSpace(s.Message)
	st.renSelAll = true
	st.renOpen = true
}

// closeRenameStashDialog closes the Rename Stash dialog and drops its
// captured target and draft, so a reopened dialog captures a fresh one.
func (a *app) closeRenameStashDialog() {
	st := a.stashUI()
	st.renOpen = false
	st.renTarget = stashTarget{}
	st.renMessage = ""
	st.renSelAll = false
}

// renameStashCanSubmit reports whether the dialog's confirm can run: the
// trimmed draft is neither empty nor the message the entry already carries,
// and no write is in flight.
func (a *app) renameStashCanSubmit() bool {
	if a.session.Busy() {
		return false
	}
	st := a.stashUI()
	draft := strings.TrimSpace(st.renMessage)
	return draft != "" && draft != strings.TrimSpace(st.renTarget.message)
}

// renameStashDialog is the modal rewriting one stash entry's message: the
// entry's identity line, then the single-line draft of the new message. The
// body takes the focus itself for its text field, so the cancel button
// keeps it with keepBodyFocus.
func (a *app) renameStashDialog(c *ui.Context) {
	p := a.pal
	st := a.stashUI()
	if !st.renOpen {
		return
	}
	tgt := st.renTarget
	dismissed, cancelled, confirmed := dialogFrame(c, p, "stash-rename-modal", &st.renOpen, "Rename Stash", 440, func() {
		ui.Text(c, stashTargetTitle(tgt)).Font("monospace").FontSize(12).TextColor(p.text)
		in := ui.TextInput(c.Key("stash-rename-input"), &st.renMessage).FillWidth().AutoFocus().Label("Stash message")
		if st.renSelAll {
			st.renSelAll = false
			in.SetTextSelection(0, utf8.RuneCountInString(st.renMessage))
		}
		// Enter in the input submits here, never twice: a focused
		// single-line input takes the key before every window shortcut,
		// so the frame's Enter cannot fire for the same press.
		if in.Submitted() && a.renameStashCanSubmit() {
			a.submitRenameStash()
		}
	},
		dialogAction{key: "stash-rename-cancel", text: "Cancel", label: "Cancel", keepBodyFocus: true},
		dialogAction{key: "stash-rename-confirm", text: "Rename", label: "Confirm Rename Stash", disabled: !a.renameStashCanSubmit()})
	if cancelled {
		a.closeRenameStashDialog()
	}
	if confirmed {
		a.submitRenameStash()
	}
	if dismissed {
		a.closeRenameStashDialog()
	}
	if !st.renOpen {
		a.closeRenameStashDialog()
	}
}

// submitRenameStash captures the dialog values on the UI thread, closes the
// dialog, and rewrites the captured entry's message through the session's
// write path. The worker re-reads the live reflog: a group whose size
// changed since the dialog opened refuses the rewrite without touching any
// entry, exactly as the single-entry drop verifies its target.
func (a *app) submitRenameStash() {
	st := a.stashUI()
	target := st.renTarget
	message := strings.TrimSpace(st.renMessage)
	a.closeRenameStashDialog()
	a.session.do("Rename "+target.name, func(r *git.Repo) error {
		return r.StashRenameEntry(target.selection, message, target.groupCount)
	})
}

// startStashPatchExport runs the stash entry's Save as Patch flow: ask
// where to save with the system save panel, then read the entry's patch by
// its commit hash — a hash names content, never a position, so an entry
// pushed on top while the panel waits cannot redirect the export — and
// write it to the chosen path. Everything the workers need is captured here
// on the UI thread, as the commit's export does; a cancel or an error of
// the panel ends the flow silently.
func (a *app) startStashPatchExport(s git.Stash) {
	win := a.win
	pick := savePatchPathFn
	repoGen := a.session.Generation()
	hash := s.Hash
	opts := mygo.SaveDialogOptions{
		Parent:      win,
		Title:       "Save Stash as Patch",
		DefaultPath: git.StashPatchFileName(s.Message),
		Filters:     []mygo.FileFilter{{Name: "Patches", Extensions: []string{"patch"}}},
	}
	a.spawn(func() {
		path, err := pick(opts)
		if err != nil || path == "" {
			return
		}
		a.post(func() {
			if a.session.Generation() != repoGen {
				return
			}
			a.exportPatchReader(path, func(repo *git.Repo) (string, error) {
				return repo.StashPatch(hash)
			})
		})
	})
}
