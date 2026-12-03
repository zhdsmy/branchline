package app

// The Add Submodule dialog of the Repository menu: it clones a repository
// as a new submodule of the open one, staged but not committed.
//
// Everything the add needs is captured on the UI thread when the Add button
// is clicked: the URL, the folder as typed — empty for the repository name
// — and whether the new submodule's own submodules come along. The write
// runs through the session's sync path exactly as a fetch or the submodule
// update does: the password-answering repository copy, the Activity entry,
// the busy session. The worker re-reads .gitmodules before anything runs:
// a folder that became a submodule while the dialog waited is refused
// without git submodule add ever running. A folder git itself rejects — one
// already on disk, or one already in the index — surfaces git's own error
// in the dialog, redacted like every write error, and the dialog stays open
// with the draft; only a success closes it.
//
// On a server the URL and the folder read as the server reads them: a local
// path of a URL is one of the server, and the server's git runs the clone.

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// submoduleAddUIState is the per-app state of the Add Submodule dialog: the
// form draft, whether a submit from this dialog is running, the error of
// the last failed attempt shown under it, and the repository generation and
// opening sequence everything belongs to.
type submoduleAddUIState struct {
	repoGen uint64
	openSeq uint64

	open       bool
	submitting bool
	url        string
	folder     string
	recursive  bool
	errText    string
}

// submoduleAddUI returns the app's Add Submodule dialog state, creating it
// on first use and discarding an open draft when the repository generation
// moved past it: the folder the dialog writes into is one of that
// repository, so the dialog closes exactly as the other sidebar dialogs do.
func submoduleAddUI(a *app) *submoduleAddUIState {
	st := featureState(a, func() *submoduleAddUIState { return &submoduleAddUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		*st = submoduleAddUIState{repoGen: gen, openSeq: st.openSeq + 1}
	}
	return st
}

// closeSubmoduleAddDialog closes the dialog and drops its draft, so a
// reopened dialog starts empty.
func (st *submoduleAddUIState) closeSubmoduleAddDialog() {
	*st = submoduleAddUIState{repoGen: st.repoGen, openSeq: st.openSeq + 1}
}

// openSubmoduleAddDialog opens the dialog with a fresh draft: the checkbox
// unticked — the choice is never remembered — and no error.
func (a *app) openSubmoduleAddDialog() {
	st := submoduleAddUI(a)
	*st = submoduleAddUIState{repoGen: st.repoGen, openSeq: st.openSeq + 1, open: true}
}

// menuAddSubmoduleEnabled is the enabled condition of the Add Submodule…
// menu item: a repository open and no operation in flight. Adding never
// needs submodules of its own — the first one is an add like any other. The
// click mirrors the condition, so a click arriving before the per-frame
// update cannot open the dialog either; the worker re-reads .gitmodules
// before running either way.
func (a *app) menuAddSubmoduleEnabled() bool {
	return a.session.HasRepo() && !a.session.Busy()
}

// submoduleAddProblem says why the dialog's draft cannot be added, empty
// when it can. The validation runs on the UI thread without a git command:
// the URL needs something in it, and the folder — resolved against the URL
// as the add resolves it — must stay inside the repository: not empty, not
// the repository root itself, without a .. segment, and not starting with a
// .git segment. Whether the folder exists or is already staged is git's
// call, reported by the write.
func submoduleAddProblem(url, folder string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return "Enter a repository URL."
	}
	resolved := git.SubmoduleFolder(url, folder)
	for _, seg := range strings.Split(resolved, "/") {
		if seg == ".." {
			return "The folder must not contain '..'."
		}
	}
	clean := path.Clean(resolved)
	switch {
	case resolved == "" || clean == "" || clean == ".":
		return "The folder must be a path inside the repository."
	case clean == ".git" || strings.HasPrefix(clean, ".git/"):
		return "The folder must not start with '.git'."
	}
	return ""
}

// submoduleAddCanSubmit reports whether the dialog's Add button is enabled:
// a valid draft and no repository write running.
func (a *app) submoduleAddCanSubmit() bool {
	st := submoduleAddUI(a)
	if st.submitting || a.session.Busy() {
		return false
	}
	return submoduleAddProblem(st.url, st.folder) == ""
}

// submoduleAddFolderPlaceholder is what the empty Folder input shows: the
// folder the add would use for the URL as typed, which is the repository
// name. With nothing of a URL yet there is no name to propose.
func submoduleAddFolderPlaceholder(url string) string {
	if strings.TrimSpace(url) == "" {
		return ""
	}
	return git.SubmoduleFolder(url, "")
}

// submoduleAddDialog is the modal adding a submodule to the open
// repository: the URL the server or this Mac clones, the folder inside the
// repository — empty for the repository's name, previewed in the
// placeholder as the URL is typed — the checkbox asking for the new
// submodule's own submodules, and the note that the addition is staged and
// a commit records it. Enter in either input submits exactly like the Add
// button; a failure keeps the dialog open with git's error and the draft.
func (a *app) submoduleAddDialog(c *ui.Context) {
	st := submoduleAddUI(a)
	if !st.open {
		return
	}
	p := a.pal
	ssh := a.session.Meta().Kind == store.SSH
	submit := func() {
		if a.submoduleAddCanSubmit() {
			a.submitSubmoduleAdd()
		}
	}
	note := "The new submodule is staged. Commit to record it."
	if ssh {
		note += " The server clones the URL."
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "submodule-add-modal", &st.open, "Add Submodule", 460, func() {
		ui.Field(c, "Repository URL:", func() {
			in := ui.TextInput(c.Key("submodule-add-url"), &st.url).Placeholder("https://example.com/team/lib.git").FillWidth().AutoFocus().Disabled(st.submitting).Label("Repository URL")
			if in.Changed() {
				// The error of the last attempt does not describe the draft
				// the user is editing now.
				st.errText = ""
			}
			// Enter in the input submits here, never twice: a focused
			// single-line input takes the key before every window shortcut,
			// so the frame's Enter cannot fire for the same press.
			if in.Submitted() {
				submit()
			}
		})
		ui.Field(c, "Folder:", func() {
			in := ui.TextInput(c.Key("submodule-add-folder"), &st.folder).Placeholder(submoduleAddFolderPlaceholder(st.url)).FillWidth().Disabled(st.submitting).Label("Folder")
			if in.Changed() {
				st.errText = ""
			}
			if in.Submitted() {
				submit()
			}
		})
		ui.Text(c, "Relative to the repository root. Leave empty to use the repository name.").FontSize(12).TextColor(p.faint).MaxWidth(424)
		if problem := submoduleAddProblem(st.url, st.folder); problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(424)
		}
		ui.Checkbox(c.Key("submodule-add-recursive"), &st.recursive, "Also check out its submodules").Disabled(st.submitting)
		ui.Text(c, note).FontSize(12).TextColor(p.faint).MaxWidth(424)
		if st.errText != "" {
			ui.Text(c, st.errText).FontSize(12.5).TextColor(p.danger).MaxWidth(424)
		}
	},
		dialogAction{key: "submodule-add-cancel", text: "Cancel", label: "Cancel", disabled: st.submitting},
		dialogAction{key: "submodule-add-confirm", text: "Add", label: "Confirm Add Submodule", disabled: !a.submoduleAddCanSubmit()})
	if cancelled {
		st.closeSubmoduleAddDialog()
	}
	if confirmed {
		a.submitSubmoduleAdd()
	}
	if dismissed {
		st.closeSubmoduleAddDialog()
	}
	if !st.open {
		st.closeSubmoduleAddDialog()
	}
}

// submitSubmoduleAdd captures the draft on the UI thread and adds the
// submodule through the sync worker: the password-answering repository
// copy, the Activity entry and the busy session, exactly as the submodule
// update runs. The dialog stays open while the write runs: a failure shows
// git's error in it and keeps the draft, and only a success closes it. A
// completion of a repository the user has since switched away from never
// reaches the dialog at all — the session drops it with the generation.
func (a *app) submitSubmoduleAdd() {
	st := submoduleAddUI(a)
	if st.submitting || a.session.Busy() {
		return
	}
	url := strings.TrimSpace(st.url)
	folder := strings.TrimSpace(st.folder)
	recursive := st.recursive
	if problem := submoduleAddProblem(url, folder); problem != "" {
		st.errText = problem
		return
	}
	syncSt := syncStateFor(a)
	repo, _ := a.syncRepo()
	if repo == nil {
		return
	}
	label := "Add submodule " + git.SubmoduleFolder(url, folder)
	st.submitting = true
	st.errText = ""
	st.openSeq++
	seq := st.openSeq
	syncSt.syncErr = ""
	syncSt.syncWorkerStarted()
	if !a.session.doThen(label, func(taskRepo *git.Repo) error {
		defer syncSt.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		return addSubmoduleGuarded(repo, url, folder, recursive)
	}, func(err error) {
		cur := submoduleAddUI(a)
		if cur.openSeq != seq {
			return
		}
		cur.submitting = false
		if err != nil {
			cur.errText = git.RedactText(err.Error())
			return
		}
		cur.closeSubmoduleAddDialog()
	}) {
		st.submitting = false
		syncSt.syncWorkerDone()
	}
}

// addSubmoduleGuarded re-reads the live submodule list before running: the
// add runs only while the target folder is still free of .gitmodules. A
// folder that became a submodule after the dialog's submit is refused
// without git submodule add ever running; one already on disk or in the
// index without a .gitmodules entry is git's own error, which the dialog
// shows. Only then does the add run, with the recursion the checkbox asked
// for.
func addSubmoduleGuarded(repo *git.Repo, url, folder string, recursive bool) error {
	resolved := git.SubmoduleFolder(url, folder)
	resolvedClean := path.Clean(resolved)
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot add submodule %s: read .gitmodules: %w", resolved, err)
	}
	for _, p := range live {
		if path.Clean(p) == resolvedClean {
			return fmt.Errorf("cannot add submodule %s: the folder is already a submodule of this repository, so nothing was added; review the repository and open the menu again", resolved)
		}
	}
	return repo.SubmoduleAddAt(url, folder, recursive)
}
