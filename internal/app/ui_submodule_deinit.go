package app

// The writes behind the submodule row menu's Init, Sync and Deinit items.
//
// Init and Sync never touch the working tree — one registers the submodule
// in this clone, the other copies the .gitmodules URL into the clone's
// configuration and the submodule's own remote — so they run without a
// confirmation, through the same write path as an update: the sync worker,
// the Activity entry and the busy session. The worker re-reads .gitmodules
// before running and a submodule no longer recorded is never touched,
// because the menu item's answer can be stale by the time the write runs.
//
// Deinit empties the submodule's working tree, so it asks first. The
// confirmation dialog reads the submodule's state when it opens and says
// what deinit means and what would be lost: commits ahead of the recorded
// one, and uncommitted files — which need an explicit discard checkbox
// before the destructive button enables. Whatever the user answered is
// re-verified in the write worker against the repository itself, the path
// still in .gitmodules and the state still as shown, exactly like the
// update confirmation does.

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// submitSubmoduleInitSync registers one submodule — or copies its
// .gitmodules URL into the configuration when sync is set — through the
// session's write path. Neither operation touches the working tree or the
// network, so no confirmation dialog stands in front; the worker's re-read
// of .gitmodules is the only guard the write needs.
func (a *app) submitSubmoduleInitSync(subPath string, sync bool) {
	if a.session.Busy() {
		return
	}
	st := syncStateFor(a)
	repo, _ := a.syncRepo()
	if repo == nil {
		return
	}
	label := "Init submodule " + subPath
	if sync {
		label = "Sync submodule URL " + subPath
	}
	st.syncErr = ""
	st.syncWorkerStarted()
	if !a.session.DoThen(label, func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		return submoduleInitSyncGuarded(repo, subPath, sync)
	}, nil) {
		st.syncWorkerDone()
	}
}

// submoduleInitSyncGuarded re-reads the live submodule list before running:
// the write runs only while the path is still a submodule of the
// repository. Only then does git submodule init — or init plus sync — run.
func submoduleInitSyncGuarded(repo *git.Repo, subPath string, sync bool) error {
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot read .gitmodules: %w", err)
	}
	recorded := false
	for _, p := range live {
		if p == subPath {
			recorded = true
			break
		}
	}
	if !recorded {
		verb := "init"
		if sync {
			verb = "sync"
		}
		return fmt.Errorf("cannot %s submodule %s: it is no longer recorded in .gitmodules, so nothing ran; review the repository and open the menu again", verb, subPath)
	}
	if sync {
		return repo.SubmoduleSync(subPath)
	}
	return repo.SubmoduleInit(subPath)
}

// startSubmoduleDeinit runs the pre-dialog read of Deinit Submodule…: the
// state of the submodule as it is right now, which the dialog shows and the
// write worker later re-verifies. A state that does not read explains
// itself in a toast and opens nothing. If another dialog opened or a write
// started while the read was in flight, the stale answer is dropped instead
// of stacking on top of it.
func (a *app) startSubmoduleDeinit(subPath string) {
	if a.session.Busy() || a.dialogOpen || !a.session.HasRepo() {
		return
	}
	session.Read(a.session, "submodule-deinit-check", func(repo *git.Repo) (git.SubmoduleState, error) {
		return repo.SubmoduleStateOf(subPath)
	}, func(state git.SubmoduleState, err error) {
		cur := submoduleUI(a)
		if a.dialogOpen || cur.updOpen || cur.deinitOpen || a.session.Busy() {
			return
		}
		if err != nil {
			a.toast = fmt.Sprintf("Cannot read the state of submodule %s: %s", subPath, git.RedactText(err.Error()))
			return
		}
		cur.deinitPath = subPath
		cur.deinitState = state
		cur.deinitDiscard = false
		cur.deinitOpen = true
	})
}

// closeSubmoduleDeinitDialog closes the deinit confirmation and drops its
// captured state. Canceling or dismissing never deinitializes anything.
func (a *app) closeSubmoduleDeinitDialog() {
	st := submoduleUI(a)
	st.deinitOpen = false
	st.deinitPath = ""
	st.deinitState = git.SubmoduleState{}
	st.deinitDiscard = false
}

// submoduleDeinitDialog is the confirmation of a deinit: it says what the
// operation does to this clone — the working tree empties, .gitmodules and
// the recorded commit stay, Update Submodule brings it back — and what it
// costs: commits ahead of the recorded one move where only the reflog finds
// them, and uncommitted files are lost. The files need the discard checkbox
// ticked before the destructive Deinit button enables; with nothing to lose
// there is no checkbox. Confirming sends the captured state to the write
// worker, which re-verifies it against the repository before running;
// canceling deinitializes nothing.
func (a *app) submoduleDeinitDialog(c *ui.Context) {
	st := submoduleUI(a)
	if !st.deinitOpen {
		return
	}
	p := a.pal
	needsDiscard := st.deinitState.Uncommitted > 0
	confirmDisabled := a.session.Busy() || (needsDiscard && !st.deinitDiscard)
	dismissed, cancelled, confirmed := dialogFrame(c, p, "submodule-deinit-modal", &st.deinitOpen, "Deinit Submodule", 460, func() {
		ui.Text(c, "Deinit removes the files of "+st.deinitPath+" from the working tree and unregisters it in this clone. .gitmodules and the commit this repository records stay as they are, and Update Submodule checks it out again.").FontSize(12.5).TextColor(p.muted).MaxWidth(424)
		if ahead := st.deinitState.Ahead; ahead > 0 {
			commits := "1 commit"
			verb := "stays"
			if ahead > 1 {
				commits = fmt.Sprintf("%d commits", ahead)
				verb = "stay"
			}
			ui.Text(c, commits+" ahead of the recorded commit "+verb+" in the repository's git directory; commits on no branch can then only be found in its reflog.").FontSize(12.5).TextColor(p.muted).MaxWidth(424)
		}
		if needsDiscard {
			files := "1 file"
			if st.deinitState.Uncommitted > 1 {
				files = fmt.Sprintf("%d files", st.deinitState.Uncommitted)
			}
			ui.Text(c, "The uncommitted changes and untracked files in "+st.deinitPath+" ("+files+") will be lost.").FontSize(12.5).TextColor(p.danger).MaxWidth(424)
			ui.Checkbox(c.Key("submodule-deinit-discard"), &st.deinitDiscard, "Also discard uncommitted changes and untracked files").Label("Also discard uncommitted changes and untracked files")
		}
	},
		dialogAction{key: "submodule-deinit-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "submodule-deinit-confirm", text: "Deinit", label: "Confirm Deinit Submodule", disabled: confirmDisabled, destructive: true})
	if cancelled {
		a.closeSubmoduleDeinitDialog()
	}
	if confirmed {
		a.submitSubmoduleDeinit()
	}
	if dismissed {
		a.closeSubmoduleDeinitDialog()
	}
	if !st.deinitOpen {
		a.closeSubmoduleDeinitDialog()
	}
}

// submitSubmoduleDeinit captures the dialog's answer on the UI thread,
// closes the dialog and deinitializes the submodule through the session's
// write path. A dialog whose discard checkbox the files required stayed
// unticked never reaches the worker — a disabled control must never be the
// only thing protecting the working tree, so the force flag is taken from
// the same checkbox here again.
func (a *app) submitSubmoduleDeinit() {
	if a.session.Busy() {
		return
	}
	st := submoduleUI(a)
	if st.deinitState.Uncommitted > 0 && !st.deinitDiscard {
		return
	}
	path := st.deinitPath
	state := st.deinitState
	force := st.deinitState.Uncommitted > 0 && st.deinitDiscard
	a.closeSubmoduleDeinitDialog()
	if path == "" {
		return
	}
	syncSt := syncStateFor(a)
	repo, _ := a.syncRepo()
	if repo == nil {
		return
	}
	syncSt.syncErr = ""
	syncSt.syncWorkerStarted()
	if !a.session.DoThen("Deinit submodule "+path, func(taskRepo *git.Repo) error {
		defer syncSt.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		return deinitSubmoduleGuarded(repo, path, state, force)
	}, nil) {
		syncSt.syncWorkerDone()
	}
}

// deinitSubmoduleGuarded re-reads the live submodule list and the
// submodule's state before running: the deinit runs only while the path is
// still recorded in .gitmodules and the state is exactly what the
// confirmation dialog showed — a submodule that gained or lost commits or
// files since the answer was given is never discarded by it. Only then does
// git submodule deinit run, with force exactly when the user ticked the
// discard checkbox; without it git's own refusal of a dirty submodule is
// the answer, and nothing is deleted.
func deinitSubmoduleGuarded(repo *git.Repo, subPath string, shown git.SubmoduleState, force bool) error {
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot deinit submodule %s: read .gitmodules: %w", subPath, err)
	}
	recorded := false
	for _, p := range live {
		if p == subPath {
			recorded = true
			break
		}
	}
	if !recorded {
		return fmt.Errorf("cannot deinit submodule %s: it is no longer recorded in .gitmodules, so nothing ran; review the repository and open the menu again", subPath)
	}
	state, err := repo.SubmoduleStateOf(subPath)
	if err != nil {
		return fmt.Errorf("cannot deinit submodule %s: reading its state failed, so nothing ran; review the repository and open the menu again: %w", subPath, err)
	}
	if state != shown {
		return fmt.Errorf("cannot deinit submodule %s: its state changed after the dialog was confirmed, so nothing ran; review the submodule and open the menu again", subPath)
	}
	return repo.SubmoduleDeinit(subPath, force)
}
