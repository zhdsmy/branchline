package app

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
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
	st.renTarget = ops.CaptureStashTarget(a.session.Snapshot().Stashes, s)
	st.renMessage = strings.TrimSpace(s.Message)
	st.renSelAll = true
	st.renOpen = true
}

// closeRenameStashDialog closes the Rename Stash dialog and drops its
// captured target and draft, so a reopened dialog captures a fresh one.
func (a *app) closeRenameStashDialog() {
	st := a.stashUI()
	st.renOpen = false
	st.renTarget = ops.StashTarget{}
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
	return draft != "" && draft != strings.TrimSpace(st.renTarget.Message)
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
	a.session.Do("Rename "+target.Name, func(r *git.Repo) error {
		return r.StashRenameEntry(target.Selection, message, target.GroupCount)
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
	post := a.postInTab()
	a.spawn(func() {
		path, err := pick(opts)
		if err != nil || path == "" {
			return
		}
		post(func() {
			if a.session.Generation() != repoGen {
				return
			}
			a.exportPatchReader(path, func(repo *git.Repo) (string, error) {
				return repo.StashPatch(hash)
			})
		})
	})
}

// openDropStashesDialog captures every stash entry of the loaded snapshot
// on the UI thread — its identity is what the deletion is verified against
// — and opens the Drop Stashes dialog with the right-clicked entry checked
// and the rest unchecked.
func (a *app) openDropStashesDialog(s git.Stash) {
	st := a.stashUI()
	stashes := a.session.Snapshot().Stashes
	targetKey := stashRowKey(s)
	rows := make([]stashDropBatchRow, 0, len(stashes))
	for _, entry := range stashes {
		rows = append(rows, stashDropBatchRow{
			target:  ops.CaptureStashTarget(stashes, entry),
			checked: stashRowKey(entry) == targetKey,
		})
	}
	st.dropBatchRows = rows
	st.dropBatchOpen = true
}

// closeDropStashesDialog closes the Drop Stashes dialog and drops every
// captured row, so canceling, dismissing or switching repositories can
// never delete and a reopened dialog starts from the repository as it is
// then.
func (a *app) closeDropStashesDialog() {
	st := a.stashUI()
	st.dropBatchOpen = false
	st.dropBatchRows = nil
}

// dropBatchCheckedCount is how many rows of the dialog are still checked.
func dropBatchCheckedCount(rows []stashDropBatchRow) int {
	n := 0
	for _, row := range rows {
		if row.checked {
			n++
		}
	}
	return n
}

// dropBatchButtonText is the confirmation's counted label: singular for
// exactly one checked entry.
func dropBatchButtonText(count int) string {
	if count == 1 {
		return "Drop 1 Stash"
	}
	return fmt.Sprintf("Drop %d Stashes", count)
}

// dropStashesDialog is the confirmation modal deleting several stash
// entries at once: every entry of the stash with its checkbox, the
// right-clicked one pre-checked, the warning that the deletion is
// permanent, and a destructive confirmation counting its checked rows.
func (a *app) dropStashesDialog(c *ui.Context) {
	p := a.pal
	st := a.stashUI()
	if !st.dropBatchOpen {
		return
	}
	count := dropBatchCheckedCount(st.dropBatchRows)
	dismissed, cancelled, confirmed := dialogFrame(c, p, "stash-drop-batch-modal", &st.dropBatchOpen, "Drop Stashes", 440, func() {
		ui.Scroll(c.Key("stash-drop-batch-scroll")).FillWidth().MaxHeight(240).Shrink(0).Children(func() {
			ui.Column(c.Key("stash-drop-batch-rows")).FillWidth().Gap(6).Children(func() {
				for i := range st.dropBatchRows {
					a.dropStashBatchRow(c, p, &st.dropBatchRows[i])
				}
			})
		})
		ui.Text(c, "Dropping permanently deletes the checked stashes. This cannot be undone.").FontSize(12).TextColor(p.danger)
	},
		dialogAction{key: "stash-drop-batch-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "stash-drop-batch-confirm", text: dropBatchButtonText(count), label: "Confirm Drop Stashes", disabled: count == 0 || a.session.Busy(), destructive: true})
	if cancelled {
		a.closeDropStashesDialog()
	}
	if confirmed {
		a.submitDropStashes()
	}
	if dismissed {
		a.closeDropStashesDialog()
	}
	if !st.dropBatchOpen {
		a.closeDropStashesDialog()
	}
}

// dropStashBatchRow renders one entry of the Drop Stashes dialog as a single
// checkable row: clicking the box, the monospace reflog name or the message
// toggles the entry, while its accessible label stays unique per reflog name.
func (a *app) dropStashBatchRow(c *ui.Context, p palette, row *stashDropBatchRow) {
	ui.Checkbox(c.Key("stash-drop-batch-check-"+row.target.Name), &row.checked, "").
		FillWidth().Gap(8).AlignItems(ui.Center).PaddingX(2).
		Label("Drop " + row.target.Name).
		Children(func() {
			ui.Text(c, row.target.Name).Font("monospace").FontSize(12).TextColor(p.text).SingleLine().Shrink(0)
			ui.Text(c, stashDisplayMessage(row.target.Message, row.target.Name)).FontSize(12).TextColor(p.muted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
}

// submitDropStashes collects the checked targets on the UI thread, closes
// the dialog, and deletes exactly them through the session's write path.
func (a *app) submitDropStashes() {
	st := a.stashUI()
	var targets []ops.StashTarget
	for _, row := range st.dropBatchRows {
		if row.checked {
			targets = append(targets, row.target)
		}
	}
	a.closeDropStashesDialog()
	if len(targets) == 0 {
		return
	}
	a.session.Do(fmt.Sprintf("Drop %d stashes", len(targets)), func(r *git.Repo) error {
		return ops.StashDropBatchWithGuard(r, targets)
	})
}
