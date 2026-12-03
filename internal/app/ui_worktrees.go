package app

// The sidebar's Worktrees section: one row per checkout linked to the
// repository, in git's order with the main checkout first. The section
// shows only while linked checkouts exist — a repository of a single
// checkout has no use for it, so not even the header appears — and the
// rows open, copy and remove checkouts through their context menu.
//
// Opening resolves the row's path in the background and saves the resolved
// checkout into the repository list with the connection of the repository
// the row belonged to: a local checkout opens as a local repository, a
// server's as an SSH repository of the same server. Removing asks in a
// confirmation dialog whose force choice deletes uncommitted changes, and
// the write re-reads the worktree list before deleting: a checkout that
// vanished, became the current one or became the main one while the dialog
// waited is never touched.
//
// The section's dialogs and clipboard flush mount from the row drawing of
// the sidebar's virtual list — the one composition point inside the list
// files, the sidebar's own mount points being outside the files this
// feature may touch. mygo builds a modal in the window's overlay root
// keyed by the key it is invoked with, so the dialog keeps one identity no
// matter which row the frame happens to mount it from; the per-frame armed
// flag mounts it exactly once, on the first row the frame builds.

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// fallbackWorktree is the original geometric glyph of overlapping checkouts
// used on systems without SF Symbols, stroked like the other fallback icons.
var fallbackWorktree = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="1.5" y="5" width="9" height="9" rx="1.5"/><path d="M5.5 5V3.5a1.5 1.5 0 0 1 1.5-1.5h6A1.5 1.5 0 0 1 14.5 3.5v6a1.5 1.5 0 0 1-1.5 1.5H11"/></svg>`)

// worktreeUIState is the per-app state of the Worktrees section: the
// collapsed flag the section header toggles — a view preference surviving
// repository switches as the Stashes section's does — the removal
// confirmation dialog's captured target and force choice, the clipboard
// text a Copy Path menu item asked for, and the per-frame arming of the
// services mount.
type worktreeUIState struct {
	repoGen uint64

	collapsed bool

	remOpen   bool
	remPath   string
	remBranch string
	remForce  bool

	clipboard    string
	hasClipboard bool

	// dialogArmed mounts the section's services — the clipboard flush and
	// the removal dialog — on the first row the frame builds, consumed as
	// they mount. sidebarRows arms it ahead of the row table's cache check
	// every frame, so exactly one mount happens per frame whichever rows
	// are cached or visible.
	dialogArmed bool
}

// worktreeUI returns the app's state of the Worktrees section, creating it
// on first use and discarding the removal dialog's captured target when the
// repository generation moved past it: the path and branch were read of the
// previous repository, so the dialog closes exactly as the other sidebar
// dialogs do. The collapsed flag survives: it is a view preference, not
// repository data.
func worktreeUI(a *app) *worktreeUIState {
	st := featureState(a, func() *worktreeUIState { return &worktreeUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		collapsed := st.collapsed
		*st = worktreeUIState{repoGen: gen, collapsed: collapsed}
	}
	return st
}

// worktreeDirName is the text a worktree row shows first: the last segment
// of the checkout's path. A path ending in slashes — or being nothing but
// them — shows as it is rather than empty.
func worktreeDirName(p string) string {
	trimmed := strings.TrimRight(p, "/")
	if trimmed == "" {
		return p
	}
	return path.Base(trimmed)
}

// sidebarWorktreeMatches reports whether the row of wt survives the
// normalized filter: matched by its directory name or its branch name, both
// case-insensitive substrings.
func sidebarWorktreeMatches(wt git.Worktree, filter string) bool {
	return sidebarFilterMatch(strings.ToLower(worktreeDirName(wt.Path)), filter) ||
		sidebarFilterMatch(strings.ToLower(wt.Branch), filter)
}

// worktreeRow is one checkout of the Worktrees section: an icon, the
// directory name with the branch dimmed after it — detached when the
// checkout has no branch — emphasized when it is the current checkout,
// exactly as the current branch row is. The accessible name and the tooltip
// carry the full path, so rows of same-named directories never collide.
// Double-clicking opens the checkout as Open does, and the context menu
// offers Open, Copy Path and Remove Worktree… with the disabling the
// operations need.
func (a *app) worktreeRow(c *ui.Context, wt git.Worktree, main bool) {
	p := a.pal
	iconColor := p.faint
	weight := 400
	if wt.Current {
		iconColor = p.accent
		weight = 600
	}
	busy := a.session.Busy()
	noRepo := !a.session.HasRepo()
	row := ui.Row(c.Key("wt-"+wt.Path)).
		Height(26).
		Padding(0, 10, 0, 10).
		Gap(8).
		Radius(6).
		AlignItems(ui.Center).
		Focusable().
		Role(ui.RoleListItem).
		Label(wt.Path).
		Tooltip(wt.Path).
		AccessSelected(wt.Current)
	if row.Hovered() {
		row.Background(p.hover)
	}
	dirName := worktreeDirName(wt.Path)
	branch := wt.Branch
	if branch == "" {
		branch = "detached"
	}
	row.Children(func() {
		symbolIcon(c, "square.on.square", fallbackWorktree, 13, iconColor)
		ui.Text(c, dirName).FontSize(12.5).FontWeight(weight).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0).Ellipsis("…")
		ui.Text(c, branch).FontSize(12).FontWeight(weight).TextColor(p.faint).SingleLine().Shrink(0)
		ui.Spacer(c)
	})
	if row.DoubleClicked() && !wt.Current && !busy && !noRepo {
		a.openWorktree(wt)
	}
	row.ContextMenu(func(m *ui.Menu) {
		if m.Item("Open").Disabled(wt.Current || busy || noRepo).Chosen() {
			a.openWorktree(wt)
		}
		if m.Item("Copy Path").Chosen() {
			st := worktreeUI(a)
			st.clipboard = wt.Path
			st.hasClipboard = true
		}
		m.Separator()
		if m.Item("Remove Worktree…").Disabled(main || wt.Current || busy || noRepo).Chosen() {
			a.openRemoveWorktreeDialog(wt)
		}
	})
}

// openWorktree starts the background resolution of the row's checkout path.
// The connection of the repository the row belongs to is captured on the UI
// thread: the answer is meaningless against any other repository, so the
// completion of a session the user already switched away from is dropped
// entirely — nothing opens, nothing is saved, no toast shows.
func (a *app) openWorktree(wt git.Worktree) {
	meta := a.session.Meta()
	dirName := worktreeDirName(wt.Path)
	sessionRead(a.session, "worktree-open", func(repo *git.Repo) (string, error) {
		return repo.ResolveWorktreePath(wt.Path)
	}, func(resolved string, err error) {
		if err != nil {
			a.toast = fmt.Sprintf("Cannot open worktree %s: %s", dirName, git.RedactText(err.Error()))
			return
		}
		target := store.Repo{Kind: store.Local, Path: resolved, Name: store.DefaultName(resolved)}
		if meta.Kind == store.SSH {
			target.Kind = store.SSH
			target.Host = meta.Host
			target.User = meta.User
			target.Port = meta.Port
			target.Identity = meta.Identity
		}
		a.addAndOpenRepo(target)
	})
}

// openRemoveWorktreeDialog captures the row's path and branch on the UI
// thread and opens the removal confirmation. The write worker re-reads the
// worktree list before deleting: what the dialog shows can be stale by the
// time the answer comes.
func (a *app) openRemoveWorktreeDialog(wt git.Worktree) {
	st := worktreeUI(a)
	st.remOpen = true
	st.remPath = wt.Path
	st.remBranch = wt.Branch
	st.remForce = false
}

// worktreeSidebarServices mounts what the Worktrees section needs a frame's
// context for: the clipboard text a Copy Path menu item recorded — a menu
// build receives no context — and the removal confirmation dialog. It runs
// on the first row the frame builds: the modal draws in the window's
// overlay root keyed by its own key, so its identity never depends on which
// row carries the mount.
func (a *app) worktreeSidebarServices(c *ui.Context) {
	st := worktreeUI(a)
	if st.hasClipboard {
		c.WriteClipboard(st.clipboard)
		st.clipboard = ""
		st.hasClipboard = false
	}
	a.removeWorktreeDialog(c)
}

// removeWorktreeDialog is the confirmation of the only path deleting a
// checkout: it names the directory whose files go, says the branch
// survives, and asks for the force deleting uncommitted changes and
// untracked files. The confirm button is destructive — red, never armed by
// Enter — and stays disabled while a write runs.
func (a *app) removeWorktreeDialog(c *ui.Context) {
	st := worktreeUI(a)
	if !st.remOpen {
		return
	}
	p := a.pal
	dismissed, cancelled, confirmed := dialogFrame(c, p, "worktree-remove-modal", &st.remOpen, "Remove Worktree", 460, func() {
		ui.Text(c, "This worktree will be deleted:").FontSize(12.5).TextColor(p.muted)
		ui.Text(c, st.remPath).Font("monospace").FontSize(12).TextColor(p.text).MaxWidth(424)
		if st.remBranch != "" {
			ui.Text(c, fmt.Sprintf("The branch '%s' will not be deleted.", st.remBranch)).FontSize(12.5).TextColor(p.muted).MaxWidth(424)
		}
		ui.Checkbox(c.Key("worktree-remove-force"), &st.remForce, "Also delete uncommitted changes and untracked files")
	},
		dialogAction{key: "worktree-remove-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "worktree-remove-confirm", text: "Remove", label: "Confirm Remove Worktree", disabled: a.session.Busy(), destructive: true})
	if cancelled {
		a.closeRemoveWorktreeDialog()
	}
	if confirmed {
		a.submitRemoveWorktree()
	}
	if dismissed {
		a.closeRemoveWorktreeDialog()
	}
	if !st.remOpen {
		a.closeRemoveWorktreeDialog()
	}
}

// closeRemoveWorktreeDialog closes the removal confirmation and drops its
// captured target. Canceling or dismissing never deletes anything.
func (a *app) closeRemoveWorktreeDialog() {
	st := worktreeUI(a)
	st.remOpen = false
	st.remPath = ""
	st.remBranch = ""
	st.remForce = false
}

// submitRemoveWorktree captures the dialog's target and force choice on the
// UI thread, closes the dialog, and removes the checkout through the
// session's write path. The worker re-reads the live worktree list before
// deleting anything.
func (a *app) submitRemoveWorktree() {
	if a.session.Busy() {
		return
	}
	st := worktreeUI(a)
	path := st.remPath
	force := st.remForce
	a.closeRemoveWorktreeDialog()
	a.session.do("Remove worktree "+path, func(r *git.Repo) error {
		return removeWorktreeWithGuard(r, path, force)
	})
}

// removeWorktreeWithGuard re-reads the live worktree list before deleting:
// the removal runs only when the captured path still names a checkout that
// is neither the main one nor the current one. A checkout removed outside
// the app while the dialog waited is therefore never touched — git worktree
// remove does not even run — and neither is a checkout the user moved into
// or one that became the main one. The force choice is exactly the
// dialog's: uncommitted changes refuse the removal with git's own error
// unless the checkbox was ticked.
func removeWorktreeWithGuard(repo *git.Repo, path string, force bool) error {
	if path == "" {
		return fmt.Errorf("cannot remove worktree: no path")
	}
	list, err := repo.Worktrees()
	if err != nil {
		return fmt.Errorf("cannot remove worktree: read worktree list: %w", err)
	}
	for i, wt := range list {
		if wt.Path != path {
			continue
		}
		if i == 0 {
			return fmt.Errorf("cannot remove worktree %s: it is the main worktree", path)
		}
		if wt.Current {
			return fmt.Errorf("cannot remove worktree %s: it is the current worktree", path)
		}
		return repo.WorktreeRemove(path, force)
	}
	return fmt.Errorf("cannot remove worktree %s: it is no longer a worktree of this repository", path)
}
