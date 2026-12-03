package app

// The New Worktree dialog and its three entries: the Repository menu's New
// Worktree…, which starts a new branch at the current branch or the detached
// HEAD's commit, and the New Worktree… of a branch row's context menu, which
// checks out that existing branch — or, on a remote-tracking branch, creates
// a local branch tracking it — in a new linked checkout of the repository.
//
// Everything the create needs is captured on the UI thread when the dialog
// opens: the mode, the branch names, the exact commit the source pointed at,
// and the reference the write worker re-reads it through. The worker verifies
// all of it against the repository itself before creating anything — a start
// point that moved, a branch that vanished, a same-named local branch that
// appeared, or a remote branch that moved while the dialog waited refuses
// the whole write, and git worktree add never runs. A folder git rejects —
// one that already exists with content — surfaces git's own error, redacted
// like every write error.
//
// The folder input follows the branch name as it is typed until the user
// edits the folder itself: the default is the main checkout's sibling named
// after the main directory and the branch, the branch's slashes flattened to
// dashes. On a server the paths are POSIX and absolute only — nothing
// expands a tilde there, so one is refused inline instead of becoming a
// directory literally named "~".

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// The three ways the dialog creates a worktree: a new branch starting at a
// captured commit, an existing branch checked out as it is, or a new local
// branch tracking a remote one.
const (
	worktreeNewBranch = iota
	worktreeNewExisting
	worktreeNewTracking
)

// worktreeNewUIState is the per-app state of the New Worktree dialog: the
// mode and the names captured when it opened, the source reference and the
// exact commit it pointed at then, the folder draft with the flag ending its
// following of the branch name, the open-after-create choice, and the
// repository generation and opening sequence everything belongs to.
type worktreeNewUIState struct {
	repoGen uint64

	open        bool
	mode        int
	sourceRef   string
	startLabel  string
	branch      string // the existing branch of worktreeNewExisting
	remote      string // the remote branch of worktreeNewTracking
	name        string
	expectedOID string

	folder        string
	folderTouched bool
	nameChanged   bool
	openAfter     bool

	openSeq int
}

// worktreeNewUI returns the app's New Worktree dialog state, creating it on
// first use and discarding an open draft when the repository generation moved
// past it: a switch or close makes the captured branches and commit
// meaningless, so the dialog closes exactly as the other sidebar dialogs do.
func worktreeNewUI(a *app) *worktreeNewUIState {
	st := featureState(a, func() *worktreeNewUIState { return &worktreeNewUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		seq := st.openSeq
		*st = worktreeNewUIState{repoGen: gen, openSeq: seq}
		// A server folder browser the dialog opened never writes into a
		// draft of the next repository: close it like its own close does,
		// canceling the listing in flight.
		if browse := a.sshBrowseUI(); browse.open && browse.target == sshTargetWorktree {
			if browse.cancel != nil {
				browse.cancel()
				browse.cancel = nil
			}
			browse.open = false
			browse.gen++
		}
	}
	return st
}

// closeWorktreeNewDialog closes the dialog and drops every value captured
// for it, so a reopened dialog starts from the repository as it is then.
func (st *worktreeNewUIState) closeWorktreeNewDialog() {
	seq := st.openSeq
	repoGen := st.repoGen
	*st = worktreeNewUIState{repoGen: repoGen, openSeq: seq}
}

// worktreeNewMainPath is the path of the repository's main worktree as the
// snapshot lists it first — the anchor the default folder is derived from.
// A snapshot without the list yet falls back to the open repository's own
// path; the exact value only ever seeds an editable input.
func worktreeNewMainPath(a *app) string {
	if wts := a.session.Snapshot().Worktrees; len(wts) > 0 && wts[0].Path != "" {
		return wts[0].Path
	}
	return a.session.Meta().Path
}

// worktreeNewDefaultFolder is the folder the dialog proposes for branch:
// the main checkout's parent directory joined with the main directory's
// name, a dash, and the branch name with its slashes flattened to dashes.
// Paths of a server join POSIX; paths of this Mac join with filepath.
func worktreeNewDefaultFolder(a *app, branch string) string {
	main := worktreeNewMainPath(a)
	flat := strings.ReplaceAll(branch, "/", "-")
	if a.session.Meta().Kind == store.SSH {
		return path.Join(path.Dir(main), path.Base(main)+"-"+flat)
	}
	return filepath.Join(filepath.Dir(main), filepath.Base(main)+"-"+flat)
}

// beginWorktreeNewDraft resets the state for a freshly opened dialog: the
// checkbox back to ticked — the choice is never remembered — the folder
// following the branch name again, and the opening sequence advanced so a
// folder picker answering for the previous opening lands nowhere.
func (st *worktreeNewUIState) beginWorktreeNewDraft() {
	st.open = true
	st.name = ""
	st.expectedOID = ""
	st.sourceRef = ""
	st.startLabel = ""
	st.branch = ""
	st.remote = ""
	st.folderTouched = false
	st.nameChanged = false
	st.openAfter = true
	st.openSeq++
}

// openWorktreeNewBranchDialog opens the dialog in the new-branch mode for
// the source revision: sourceRef is the full reference the start point is
// re-read through in the write worker — the current branch's, or "HEAD" when
// detached — and hash is the exact commit it pointed at. The capture mirrors
// the New Branch dialog's: the branch is created at that commit even if the
// source moves afterwards, because the background guard refuses the write
// when the reference has moved since.
func (a *app) openWorktreeNewBranchDialog(sourceRef, hash string) {
	st := worktreeNewUI(a)
	st.beginWorktreeNewDraft()
	st.mode = worktreeNewBranch
	st.sourceRef = sourceRef
	// The start point names the branch when there is one, and the commit
	// itself when HEAD is detached — frozen here, so a refresh underneath
	// the open dialog never renames what the user read.
	st.startLabel = shortTagHash(hash)
	if name, ok := strings.CutPrefix(sourceRef, "refs/heads/"); ok {
		st.startLabel = name
	}
	st.expectedOID = hash
	st.folder = worktreeNewDefaultFolder(a, "")
}

// openWorktreeNewExistingDialog opens the dialog in the existing-branch mode
// for the local branch row: the branch and the exact commit it pointed at
// are captured now, on the UI thread, and the write worker re-reads both —
// and the worktree list — before checking the branch out anywhere.
func (a *app) openWorktreeNewExistingDialog(br git.Branch) {
	st := worktreeNewUI(a)
	st.beginWorktreeNewDraft()
	st.mode = worktreeNewExisting
	st.branch = br.Name
	st.name = br.Name
	st.expectedOID = br.Hash
	st.folder = worktreeNewDefaultFolder(a, br.Name)
}

// openWorktreeNewTrackingDialog opens the dialog in the tracking mode for
// the remote-tracking branch row: the local name starts as the branch part
// after the remote, as git checkout --track would name it, and the commit
// the remote branch pointed at is captured now, on the UI thread.
func (a *app) openWorktreeNewTrackingDialog(rb git.Branch) {
	st := worktreeNewUI(a)
	st.beginWorktreeNewDraft()
	st.mode = worktreeNewTracking
	st.remote = rb.Name
	st.name = strings.TrimPrefix(rb.Name, rb.Remote+"/")
	st.expectedOID = rb.Hash
	st.folder = worktreeNewDefaultFolder(a, st.name)
}

// menuOpenWorktreeNew opens the New Worktree dialog from the Repository
// menu: a new branch starting at the current branch's commit, or at the
// commit HEAD points at when HEAD is detached. The capture of the source
// reference is the New Branch item's: the branch's full reference for a
// branch, "HEAD" for a detached head. A click without a determinable start
// commit — no repository, an unborn branch, a write in flight — does
// nothing, mirroring the disabled item.
func (a *app) menuOpenWorktreeNew() {
	if !a.menuCreateEnabled() {
		return
	}
	snap := a.session.Snapshot()
	hash := snap.Status.Head
	sourceRef := "HEAD"
	if cur := currentBranchOf(snap.Refs); cur != nil && cur.Hash != "" {
		sourceRef, hash = cur.FullName, cur.Hash
	}
	a.openWorktreeNewBranchDialog(sourceRef, hash)
}

// worktreeBranchBusy is the disabled condition every New Worktree… menu item
// shares: a repository write in flight.
func (a *app) worktreeBranchBusy() bool {
	return a.session.Busy()
}

// branchCheckedOutInWorktree reports whether the branch is checked out in
// any worktree of the snapshot's list — the main one or a linked one. git
// refuses a second checkout of it anywhere, so the menu item and the write
// guard both ask.
func branchCheckedOutInWorktree(worktrees []git.Worktree, branch string) bool {
	for _, wt := range worktrees {
		if wt.Branch == branch {
			return true
		}
	}
	return false
}

// branchWorktreeMenuItems adds the New Worktree… item to the context menu of
// one local branch of the sidebar, directly behind the create items of the
// same group — no separator, exactly as in the Repository menu. The item is
// disabled on the current branch, on a branch already checked out in any
// worktree, and while a write is in flight.
func (a *app) branchWorktreeMenuItems(m *ui.Menu, br git.Branch) {
	snap := a.session.Snapshot()
	disabled := br.Current || br.Hash == "" || a.worktreeBranchBusy() || branchCheckedOutInWorktree(snap.Worktrees, br.Name)
	if m.Item("New Worktree…").Disabled(disabled).Chosen() {
		a.openWorktreeNewExistingDialog(br)
	}
}

// remoteBranchWorktreeMenuItems adds the New Worktree… item to the context
// menu of one remote-tracking branch of the sidebar, directly behind the
// create items of the same group. A branch literally named HEAD never
// carries it — no local branch may bear the name — and the item disables
// while a write is in flight.
func (a *app) remoteBranchWorktreeMenuItems(m *ui.Menu, rb git.Branch) {
	if remoteBranchNamedHEAD(rb) {
		return
	}
	disabled := a.worktreeBranchBusy() || rb.Hash == ""
	if m.Item("New Worktree…").Disabled(disabled).Chosen() {
		a.openWorktreeNewTrackingDialog(rb)
	}
}

// worktreeNewNameProblem is the branch name validation of the dialog's two
// editable-name modes, empty when the name can be created: the New Branch
// dialog's rules, including the collision check against the snapshot's local
// branches. The existing-branch mode has no name to validate.
func (a *app) worktreeNewNameProblem() string {
	st := worktreeNewUI(a)
	if st.mode == worktreeNewExisting {
		return ""
	}
	return a.newBranchProblem(st.name)
}

// worktreeFolderProblem says why the folder cannot receive a worktree,
// empty when it can. A server's folder must be absolute there: nothing
// expands a leading tilde on the server, so one is refused here instead of
// creating a directory literally named "~" inside the repository. A folder
// of this Mac may start with ~/ for the home directory, which the executor
// expands.
func (a *app) worktreeFolderProblem(folder string) string {
	folder = strings.TrimSpace(folder)
	if folder == "" {
		return "Enter a folder"
	}
	if a.session.Meta().Kind == store.SSH {
		if !strings.HasPrefix(folder, "/") {
			return "Use an absolute path on the server."
		}
		return ""
	}
	if !filepath.IsAbs(folder) && !strings.HasPrefix(folder, "~/") {
		return "Use an absolute path, or start with ~/"
	}
	return ""
}

// worktreeNewCanSubmit reports whether the dialog's Create button is
// enabled: a valid branch name where the mode edits one, a usable folder,
// and no repository write running.
func (a *app) worktreeNewCanSubmit() bool {
	st := worktreeNewUI(a)
	if a.session.Busy() {
		return false
	}
	if st.mode != worktreeNewExisting && strings.TrimSpace(st.name) == "" {
		return false
	}
	return a.worktreeNewNameProblem() == "" && a.worktreeFolderProblem(st.folder) == ""
}

// worktreeNewFolderBase is the last segment of the folder input as the
// target machine's paths read it — what Choose… and Browse… re-join onto
// the picked parent folder. A folder without a usable last segment falls
// back to the default's, so the answer never collapses to the parent
// itself.
func (a *app) worktreeNewFolderBase() string {
	st := worktreeNewUI(a)
	ssh := a.session.Meta().Kind == store.SSH
	base := ""
	if ssh {
		base = path.Base(st.folder)
	} else {
		base = filepath.Base(st.folder)
	}
	if base == "." || base == "/" || base == "" {
		if ssh {
			base = path.Base(worktreeNewDefaultFolder(a, st.name))
		} else {
			base = filepath.Base(worktreeNewDefaultFolder(a, st.name))
		}
	}
	return base
}

// worktreeNewJoinChosen joins the folder a picker chose with the folder
// input's last segment: the worktree lands inside the chosen parent named
// exactly as the user already read it. Choosing a folder is a folder edit:
// the input stops following the branch name.
func (a *app) worktreeNewJoinChosen(chosen string) {
	st := worktreeNewUI(a)
	base := a.worktreeNewFolderBase()
	if a.session.Meta().Kind == store.SSH {
		st.folder = path.Join(chosen, base)
	} else {
		st.folder = filepath.Join(chosen, base)
	}
	st.folderTouched = true
}

// pickWorktreeNewFolder runs the system folder picker in the background and
// re-joins the chosen parent into the folder input, as the Clone dialog's
// picker does. Canceling the picker leaves the input unchanged, and a picker
// finishing after the dialog closed or reopened is dropped.
func (a *app) pickWorktreeNewFolder() {
	st := worktreeNewUI(a)
	seq := st.openSeq
	a.pickParentFolder("New Worktree", func(dir string) {
		if !st.open || st.openSeq != seq {
			return
		}
		a.worktreeNewJoinChosen(dir)
	})
}

// worktreeServerBrowseDir is the server directory the folder browser opens
// at for the New Worktree dialog: the parent of the folder in the input, or
// — while the input is empty or relative — the parent of the main checkout,
// the directory the default folder is derived from.
func worktreeServerBrowseDir(folder, mainPath string) string {
	dir := path.Dir(strings.TrimSpace(folder))
	if !strings.HasPrefix(dir, "/") {
		dir = path.Dir(mainPath)
	}
	if !strings.HasPrefix(dir, "/") {
		return "/"
	}
	return dir
}

// worktreeNewDialog is the modal creating a linked checkout of the
// repository: a new branch starting at the captured commit, the existing
// branch the menu row named, or a new local branch tracking the remote one.
// The branch input of the two editable modes keeps the folder following it
// until the folder itself is edited; Enter in either input submits exactly
// like the Create button.
func (a *app) worktreeNewDialog(c *ui.Context) {
	p := a.pal
	st := worktreeNewUI(a)
	if !st.open {
		return
	}
	// While the server folder browser is open it is the window's only
	// modal: the browser mounts with the repository switcher, ahead of the
	// sidebar's dialogs, so a dialog built here would paint over it and
	// take its keys. Every value of the draft lives in the dialog's state
	// rather than its elements, so stepping aside loses nothing — the
	// dialog returns exactly as it was when the browser closes.
	if browse := a.sshBrowseUI(); browse.open && browse.target == sshTargetWorktree {
		return
	}
	ssh := a.session.Meta().Kind == store.SSH
	submit := func() {
		if a.worktreeNewCanSubmit() {
			a.submitWorktreeNew()
		}
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "worktree-new-modal", &st.open, "New Worktree", 460, func() {
		switch st.mode {
		case worktreeNewExisting:
			ui.Field(c, "Branch:", func() {
				ui.Text(c, st.branch).Font("monospace").FontSize(12).TextColor(p.text).SingleLine().Ellipsis("…")
			})
		case worktreeNewTracking:
			ui.Field(c, "Local branch name:", func() {
				in := ui.TextInput(c.Key("worktree-new-name"), &st.name).FillWidth().AutoFocus().Label("Local branch name")
				if in.Changed() {
					st.nameChanged = true
					if !st.folderTouched {
						st.folder = worktreeNewDefaultFolder(a, st.name)
					}
				}
				// Enter in the input submits here, never twice: a focused
				// single-line input takes the key before every window
				// shortcut, so the frame's Enter cannot fire for the same
				// press.
				if in.Submitted() {
					submit()
				}
			})
			ui.Text(c, "Tracking "+st.remote).FontSize(12).TextColor(p.faint)
		default:
			ui.Field(c, "Branch name:", func() {
				in := ui.TextInput(c.Key("worktree-new-name"), &st.name).FillWidth().AutoFocus().Label("Branch name")
				if in.Changed() {
					st.nameChanged = true
					if !st.folderTouched {
						st.folder = worktreeNewDefaultFolder(a, st.name)
					}
				}
				if in.Submitted() {
					submit()
				}
			})
			ui.Text(c, "Starting at "+st.startLabel).FontSize(12).TextColor(p.faint)
		}
		ui.Field(c, "Folder:", func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c.Key("worktree-new-folder"), &st.folder).FillWidth().Label("Folder")
				if browse := a.sshBrowseUI(); browse.returnFocus && !browse.open && browse.returnTarget == sshTargetWorktree {
					browse.returnFocus = false
					in.Focus()
				}
				if in.Changed() {
					st.folderTouched = true
				}
				if in.Submitted() {
					submit()
				}
				if ssh {
					a.sshBrowseButton(c, sshTargetWorktree, "worktree-new", false)
				} else {
					if ui.Button(c.Key("worktree-new-choose"), "Choose…").TabStop(false).Clicked() {
						a.pickWorktreeNewFolder()
					}
				}
			})
		})
		if problem := a.worktreeNewNameProblem(); problem != "" && (st.nameChanged || strings.TrimSpace(st.name) != "") {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(424)
		}
		if problem := a.worktreeFolderProblem(st.folder); problem != "" {
			ui.Text(c, problem).FontSize(12).TextColor(p.danger).MaxWidth(424)
		}
		ui.Checkbox(c.Key("worktree-new-open"), &st.openAfter, "Open the new worktree")
	},
		dialogAction{key: "worktree-new-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "worktree-new-create", text: "Create", label: "Confirm New Worktree", disabled: !a.worktreeNewCanSubmit()})
	if cancelled {
		st.closeWorktreeNewDialog()
	}
	if confirmed {
		a.submitWorktreeNew()
	}
	if dismissed {
		st.closeWorktreeNewDialog()
	}
	if !st.open {
		st.closeWorktreeNewDialog()
	}
}

// worktreeNewParams is everything the write worker needs, captured on the
// UI thread when the dialog is submitted: the mode with its branch names,
// the source reference and the exact commit it pointed at when the dialog
// opened, the target folder, and whether the new checkout opens afterwards.
type worktreeNewParams struct {
	mode        int
	sourceRef   string
	branch      string
	remote      string
	name        string
	expectedOID string
	folder      string
	openAfter   bool
}

// submitWorktreeNew captures the dialog values on the UI thread, closes the
// dialog, and creates the worktree through the session's write path. The
// worker re-validates everything the dialog assumed — the commits, the
// branches, the worktree list — because any of it can change between the
// click and the write. When the checkbox stayed ticked and the create
// succeeded, the completion opens the new checkout exactly as the sidebar
// row's Open does, with the connection of the repository it was created
// from; a failed create opens nothing, and a completion of a repository the
// user has since switched away from never reaches the UI at all.
func (a *app) submitWorktreeNew() {
	st := worktreeNewUI(a)
	if a.session.Busy() {
		return
	}
	params := worktreeNewParams{
		mode:        st.mode,
		sourceRef:   st.sourceRef,
		branch:      st.branch,
		remote:      st.remote,
		name:        strings.TrimSpace(st.name),
		expectedOID: st.expectedOID,
		folder:      strings.TrimSpace(st.folder),
		openAfter:   st.openAfter,
	}
	if params.mode == worktreeNewExisting {
		params.name = params.branch
	}
	st.closeWorktreeNewDialog()
	if params.folder == "" {
		return
	}
	a.session.doThen("Create worktree "+params.folder, func(r *git.Repo) error {
		return createWorktreeWithGuard(r, params)
	}, func(err error) {
		if err != nil || !params.openAfter {
			return
		}
		a.openWorktree(git.Worktree{Path: params.folder})
	})
}

// createWorktreeWithGuard re-validates the repository against what the New
// Worktree dialog captured before it creates anything:
//
//   - a new branch requires its start point — the reference the dialog was
//     opened from — to still resolve to exactly the captured commit, and the
//     new name still free;
//   - an existing branch must still exist at exactly the captured commit and
//     must not be checked out in any worktree, re-read live: a branch
//     deleted while the dialog waited must never silently become a new
//     branch starting at HEAD;
//   - a remote branch must still point at the captured commit and no local
//     branch of the typed name may exist: one created while the dialog
//     waited must never be checked out as it is.
//
// Only then does the create run. Any check failing returns the error
// without touching a ref or a directory — git worktree add never runs. The
// folder itself is never inspected here: git rejects an existing non-empty
// directory with its own error, which the write path shows redacted like
// every write error.
func createWorktreeWithGuard(repo *git.Repo, params worktreeNewParams) error {
	if strings.TrimSpace(params.folder) == "" {
		return fmt.Errorf("cannot create worktree: no folder")
	}
	if params.expectedOID == "" {
		return fmt.Errorf("cannot create worktree: missing expected commit")
	}
	switch params.mode {
	case worktreeNewExisting:
		if params.branch == "" {
			return fmt.Errorf("cannot create worktree: no branch")
		}
		gotOID, err := repo.PathHash("refs/heads/" + params.branch)
		if err != nil {
			return fmt.Errorf("cannot create worktree: the branch %s no longer exists; review the repository and try again", params.branch)
		}
		if gotOID != params.expectedOID {
			return fmt.Errorf("cannot create worktree: the branch %s moved after the dialog opened; review the repository and try again", params.branch)
		}
		worktrees, err := repo.Worktrees()
		if err != nil {
			return fmt.Errorf("cannot create worktree: read worktree list: %w", err)
		}
		if branchCheckedOutInWorktree(worktrees, params.branch) {
			return fmt.Errorf("cannot create worktree: the branch %s is already checked out in another worktree", params.branch)
		}
		return repo.WorktreeAddAt(params.folder, params.branch, "")
	case worktreeNewTracking:
		if problem := validateBranchName(params.name); problem != "" || params.name == "" {
			return fmt.Errorf("cannot create worktree: invalid branch name %q", params.name)
		}
		if params.remote == "" || !strings.Contains(params.remote, "/") {
			return fmt.Errorf("cannot create worktree: invalid remote branch")
		}
		gotOID, err := repo.PathHash("refs/remotes/" + params.remote + "^{commit}")
		if err != nil {
			return fmt.Errorf("cannot create worktree: the remote branch %s no longer resolves to a commit; review the repository and try again", params.remote)
		}
		if gotOID != params.expectedOID {
			return fmt.Errorf("cannot create worktree: the remote branch %s moved after the dialog opened; review the repository and try again", params.remote)
		}
		if _, err := repo.PathHash("refs/heads/" + params.name); err == nil {
			return fmt.Errorf("cannot create worktree: a branch named %s already exists", params.name)
		}
		return repo.WorktreeAddRemote(params.folder, params.remote, params.name)
	default:
		if problem := validateBranchName(params.name); problem != "" || params.name == "" {
			return fmt.Errorf("cannot create worktree: invalid branch name %q", params.name)
		}
		if params.sourceRef == "" {
			return fmt.Errorf("cannot create worktree: no start point")
		}
		sourceOID, err := repo.PathHash(params.sourceRef + "^{commit}")
		if err != nil {
			return fmt.Errorf("cannot create worktree: the start point no longer exists; review the repository and try again")
		}
		if sourceOID != params.expectedOID {
			return fmt.Errorf("cannot create worktree: the start point moved after the dialog opened; review the repository and try again")
		}
		if _, err := repo.PathHash("refs/heads/" + params.name); err == nil {
			return fmt.Errorf("cannot create worktree: a branch named %s already exists", params.name)
		}
		return repo.WorktreeCreateAt(params.folder, params.name, params.expectedOID)
	}
}
