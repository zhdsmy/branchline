package app

// The sidebar's Submodules section: one row per submodule the repository
// records in .gitmodules, in the order the file lists them. The section
// shows only while submodules exist — a repository without them draws
// neither the header nor a row, so the screenshots of a plain repository
// never change — and the rows open, copy and update submodules through
// their context menu.
//
// The state of every submodule — behind or ahead of the commit the
// repository records, uncommitted files, not checked out — reads in the
// background after every snapshot reload while the section is expanded,
// never for more than the first fifty. Opening resolves the submodule's
// top level in the background and saves it into the repository list with
// the connection of the repository the row belonged to, exactly as opening
// a worktree does.
//
// Updating checks the submodule out at the commit the repository records,
// which can strand commits that are on no branch: a submodule ahead of the
// recorded commit or holding uncommitted files asks in a confirmation
// dialog first. Whatever the user answered is re-verified in the write
// worker against the repository itself — the path still in .gitmodules,
// the states still as confirmed — because the answer can be stale by the
// time the write runs.

import (
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// submoduleStateReadLimit is how many of the section's submodules read
// their state: the rows beyond it carry none.
const submoduleStateReadLimit = 50

// fallbackSubmodule is the geometric cube glyph of a submodule used on
// systems without SF Symbols, stroked like the other fallback icons.
var fallbackSubmodule = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 1.5 14 4.8v6.4L8 14.5 2 11.2V4.8L8 1.5z"/><path d="M2 4.8 8 8l6-3.2M8 8v6.5"/></svg>`)

// submoduleUpdateTarget is one submodule an update would move: its path and
// the state the confirmation dialog showed for it, which the write worker
// re-verifies before running.
type submoduleUpdateTarget struct {
	path  string
	state git.SubmoduleState
}

// submoduleUpdatePlan is what one click of Update Submodule or Update
// Submodules established on the UI thread: the submodules the update covers
// — all of them when all is set — their states as read just then, and the
// risky subset the confirmation dialog lists.
type submoduleUpdatePlan struct {
	targets []submoduleUpdateTarget
	all     bool
	risky   []submoduleUpdateTarget
}

// submoduleUIState is the per-app state of the Submodules section: the
// collapsed flag the section header toggles — a view preference surviving
// repository switches as the other sections' do — the states the
// background read reported, the update confirmation's captured plan, the
// deinit confirmation's captured answer, and the clipboard text a Copy
// Path menu item asked for.
type submoduleUIState struct {
	repoGen uint64

	collapsed bool

	// input is the submodule slice of the snapshot the state read last
	// started for, states its answers keyed by path, and stateRev the
	// revision of states: it steps when a read publishes, so the cached
	// sidebar row table rebuilds exactly when the states changed.
	input    []string
	states   map[string]git.SubmoduleState
	stateRev uint64

	updOpen bool
	updPlan submoduleUpdatePlan

	// deinit is the deinit confirmation's captured answer: the submodule it
	// asks about, the state read when the dialog opened — which the body
	// shows and the write worker re-verifies — and the discard checkbox.
	deinitOpen    bool
	deinitPath    string
	deinitState   git.SubmoduleState
	deinitDiscard bool

	clipboard    string
	hasClipboard bool
}

// submoduleUI returns the app's state of the Submodules section, creating
// it on first use and discarding everything of a previous repository when
// the generation moved past it: the read states and the confirmation's
// plan were read of that repository. The collapsed flag survives: it is a
// view preference, not repository data.
func submoduleUI(a *app) *submoduleUIState {
	st := featureState(a, func() *submoduleUIState { return &submoduleUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		collapsed := st.collapsed
		*st = submoduleUIState{repoGen: gen, collapsed: collapsed}
	}
	return st
}

// sidebarSubmoduleMatches reports whether the row of a submodule at path
// survives the normalized filter: the path matches case-insensitively.
func sidebarSubmoduleMatches(subPath, filter string) bool {
	return sidebarFilterMatch(strings.ToLower(subPath), filter)
}

// submoduleDirName is the text a submodule row shows first: the last
// segment of its path in the repository.
func submoduleDirName(p string) string {
	return worktreeDirName(p)
}

// submoduleStatePieces is the state text a submodule row shows beside the
// name, one piece per string: the behind and ahead counts against the
// recorded commit — each only when it is not zero — Different commit when
// the counts cannot tell, the count of uncommitted files, or Not checked
// out alone when the submodule has no working tree of its own. A submodule
// in step with the recorded commit and without changes shows nothing.
func submoduleStatePieces(s git.SubmoduleState) []string {
	if !s.CheckedOut() {
		return []string{"Not checked out"}
	}
	var out []string
	if s.Recorded != "" && s.Recorded != s.Head {
		switch {
		case s.Behind > 0 || s.Ahead > 0:
			arrows := ""
			if s.Behind > 0 {
				arrows += fmt.Sprintf("↓%d", s.Behind)
			}
			if s.Ahead > 0 {
				if arrows != "" {
					arrows += " "
				}
				arrows += fmt.Sprintf("↑%d", s.Ahead)
			}
			out = append(out, arrows)
		default:
			out = append(out, "Different commit")
		}
	}
	if s.Uncommitted > 0 {
		out = append(out, fmt.Sprintf("%d changed", s.Uncommitted))
	}
	return out
}

// joinSubmodulePath joins the repository's directory and the submodule's
// path inside it. Both sides are slash paths — a server path is one always,
// and the app runs where the local separator is the slash — so joining
// never depends on where the repository is.
func joinSubmodulePath(base, rel string) string {
	return path.Join(base, rel)
}

// submoduleFullPath is the path a Copy Path menu item copies: the full path
// of the submodule, on this machine or on the server the repository lives.
func (a *app) submoduleFullPath(subPath string) string {
	return joinSubmodulePath(a.session.Meta().Path, subPath)
}

// submoduleRow is one submodule of the Submodules section: an icon, the
// last path segment with the state pieces dimmed after it, the full path as
// the accessible name and the tooltip, so rows of same-named directories
// never collide. Double-clicking opens the submodule as Open does —
// disabled while it is not checked out — and the context menu offers Open,
// Update Submodule and Copy Path with the disabling the operations need.
func (a *app) submoduleRow(c *ui.Context, entry sidebarRowEntry) {
	p := a.pal
	subPath := entry.submodule
	busy := a.session.Busy()
	dialogOpen := a.dialogOpen
	noRepo := !a.session.HasRepo()
	row := ui.Row(c.Key("sm-"+subPath)).
		Height(26).
		Padding(0, 10, 0, 10).
		Gap(8).
		Radius(6).
		AlignItems(ui.Center).
		Focusable().
		Role(ui.RoleListItem).
		Label(subPath).
		Tooltip(subPath)
	if row.Hovered() {
		row.Background(p.hover)
	}
	row.Children(func() {
		symbolIcon(c, "shippingbox", fallbackSubmodule, 13, p.faint)
		ui.Text(c, submoduleDirName(subPath)).FontSize(12.5).FontWeight(400).TextColor(p.text).SingleLine().Shrink(1).MinWidth(0).Ellipsis("…")
		ui.Spacer(c)
		for _, piece := range entry.subPieces {
			ui.Text(c, piece).FontSize(11.5).TextColor(p.faint).SingleLine().Shrink(0)
		}
	})
	if row.DoubleClicked() && entry.subCheckedOut && !busy && !noRepo {
		a.openSubmodule(subPath)
	}
	row.ContextMenu(func(m *ui.Menu) {
		// Open is exempt from the dialog disabling of the write items but
		// not from the busy one: it switches the repository, which a write
		// in flight must never race — exactly as opening a worktree.
		if m.Item("Open").Disabled(!entry.subCheckedOut || busy || noRepo).Chosen() {
			a.openSubmodule(subPath)
		}
		if m.Item("Update Submodule").Disabled(busy || dialogOpen || noRepo).Chosen() {
			a.startSubmoduleUpdate([]string{subPath}, false)
		}
		// Init registers the submodule without touching its working tree:
		// harmless on one already registered, useless on one checked out.
		// When the state read has not answered yet the row carries no state,
		// so the item enables — exactly as Deinit disables with Open — and
		// git answers for a submodule already initialized.
		if m.Item("Init Submodule").Disabled(entry.subCheckedOut || busy || dialogOpen || noRepo).Chosen() {
			a.submitSubmoduleInitSync(subPath, false)
		}
		if m.Item("Sync Submodule URL").Disabled(busy || dialogOpen || noRepo).Chosen() {
			a.submitSubmoduleInitSync(subPath, true)
		}
		if m.Item("Copy Path").Disabled(busy || dialogOpen || noRepo).Chosen() {
			st := submoduleUI(a)
			st.clipboard = a.submoduleFullPath(subPath)
			st.hasClipboard = true
		}
		m.Separator()
		if m.Item("Deinit Submodule…").Disabled(!entry.subCheckedOut || busy || dialogOpen || noRepo).Chosen() {
			a.startSubmoduleDeinit(subPath)
		}
	})
}

// submoduleStatesTick starts the background read of the submodules' states
// when the snapshot the section shows is newer than the one the last read
// started for: the repository opening and every reload of its snapshot read
// the states once, while the section is expanded. The read covers at most
// the first fifty submodules; its completion supersedes — and cancels — one
// still running of an older snapshot, and a repository switch discards the
// whole state with the generation. Previous states for paths still in the
// read window remain visible until the new read lands, while paths removed
// from the window drop at once. Rows beyond the limit, and rows whose read
// failed, carry no state.
func (a *app) submoduleStatesTick() {
	st := submoduleUI(a)
	snap := a.session.Snapshot()
	if len(snap.Submodules) == 0 {
		if len(st.states) > 0 || len(st.input) > 0 {
			st.input = nil
			st.states = nil
			st.stateRev++
			a.session.cancelRead("submodule-row-status")
		}
		return
	}
	if st.collapsed || !a.session.Loaded() {
		return
	}
	if sameBackingSlice(st.input, snap.Submodules) {
		return
	}
	input := snap.Submodules
	st.input = input
	readPaths := input
	if len(readPaths) > submoduleStateReadLimit {
		readPaths = readPaths[:submoduleStateReadLimit]
	}
	if len(st.states) > 0 {
		keep := make(map[string]struct{}, len(readPaths))
		for _, p := range readPaths {
			keep[p] = struct{}{}
		}
		pruned := false
		for p := range st.states {
			if _, ok := keep[p]; !ok {
				delete(st.states, p)
				pruned = true
			}
		}
		if pruned {
			st.stateRev++
		}
	}
	paths := append([]string(nil), readPaths...)
	sessionRead(a.session, "submodule-row-status", func(repo *git.Repo) (map[string]git.SubmoduleState, error) {
		// The batch read answers every path in one fixed set of git
		// invocations — over SSH a few round trips instead of four to five
		// per submodule. A submodule whose state does not read shows
		// nothing: no toast, no error — the next reload reads it again.
		out := make(map[string]git.SubmoduleState, len(paths))
		results, err := repo.SubmoduleStates(paths)
		if err != nil {
			return out, nil
		}
		for _, res := range results {
			if res.Err != nil {
				continue
			}
			out[res.State.Path] = res.State
		}
		return out, nil
	}, func(states map[string]git.SubmoduleState, err error) {
		st.states = states
		st.stateRev++
	})
}

// openSubmodule starts the background resolution of the row's submodule
// path. The worker first re-reads the submodule's state: one that is not
// checked out — or whose directory vanished — never opens. The connection
// of the repository the row belongs to is captured on the UI thread, and
// the completion of a session the user already switched away from is
// dropped entirely, exactly as opening a worktree is.
func (a *app) openSubmodule(subPath string) {
	meta := a.session.Meta()
	dirName := submoduleDirName(subPath)
	sessionRead(a.session, "submodule-open", func(repo *git.Repo) (string, error) {
		state, err := repo.SubmoduleStateOf(subPath)
		if err != nil {
			return "", err
		}
		if !state.CheckedOut() {
			return "", fmt.Errorf("the submodule is not checked out")
		}
		return resolveSubmoduleTopLevel(repo, subPath)
	}, func(resolved string, err error) {
		if err != nil {
			a.toast = fmt.Sprintf("Cannot open submodule %s: %s", dirName, git.RedactText(err.Error()))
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

// resolveSubmoduleTopLevel resolves the top level of the checked-out
// submodule at subPath, through the executor the worktree resolution uses:
// a copy rooted in the submodule's directory, so the answer is the real
// path of the working tree on this machine or the server's.
func resolveSubmoduleTopLevel(repo *git.Repo, subPath string) (string, error) {
	switch ex := repo.Exec.(type) {
	case *git.LocalExecutor:
		copy := *ex
		copy.Dir = joinSubmodulePath(ex.Dir, subPath)
		return repo.WithExecutor(&copy).TopLevel()
	case *git.SSHExecutor:
		copy := *ex
		copy.Dir = joinSubmodulePath(ex.Dir, subPath)
		return repo.WithExecutor(&copy).TopLevel()
	default:
		return "", fmt.Errorf("cannot resolve the submodule path for this connection")
	}
}

// startSubmoduleUpdate runs the pre-write read of Update Submodule or
// Update Submodules: which submodules .gitmodules records right now, and
// the state of every target. A target the user clicked that is no longer a
// submodule is refused before anything runs; one still recorded but ahead
// of the recorded commit or holding uncommitted files opens the
// confirmation dialog; with nothing to lose the update starts at once.
// The read runs on the UI thread's behalf in the background — exactly as
// every read — and its result lands only while the repository is still the
// one the click belonged to.
func (a *app) startSubmoduleUpdate(paths []string, all bool) {
	if a.session.Busy() || !a.session.HasRepo() {
		return
	}
	st := submoduleUI(a)
	sessionRead(a.session, "submodule-update-check", func(repo *git.Repo) (submoduleUpdatePlan, error) {
		live, err := repo.Submodules()
		if err != nil {
			return submoduleUpdatePlan{}, err
		}
		liveSet := make(map[string]bool, len(live))
		for _, p := range live {
			liveSet[p] = true
		}
		plan := submoduleUpdatePlan{all: all}
		targetPaths := paths
		if all {
			targetPaths = live
		}
		if len(targetPaths) == 0 {
			return submoduleUpdatePlan{}, fmt.Errorf("the repository records no submodules anymore, so nothing was updated; review the repository and open the menu again")
		}
		// The states read batched, at most fifty paths per batch: over SSH
		// each batch is a few round trips instead of four to five per
		// submodule. The first path whose state does not read fails the
		// plan exactly as the single-path reads did.
		states := make(map[string]git.SubmoduleState, len(targetPaths))
		for start := 0; start < len(targetPaths); start += submoduleStateReadLimit {
			batch := targetPaths[start:min(start+submoduleStateReadLimit, len(targetPaths))]
			results, err := repo.SubmoduleStates(batch)
			if err != nil {
				return submoduleUpdatePlan{}, fmt.Errorf("cannot read the state of submodule %s, so nothing was updated: %w", batch[0], err)
			}
			for _, res := range results {
				if res.Err != nil {
					return submoduleUpdatePlan{}, fmt.Errorf("cannot read the state of submodule %s, so nothing was updated: %w", res.State.Path, res.Err)
				}
				states[res.State.Path] = res.State
			}
		}
		for _, p := range targetPaths {
			if !liveSet[p] {
				return submoduleUpdatePlan{}, fmt.Errorf("the submodule %s is no longer recorded in .gitmodules; review the repository and open the menu again", p)
			}
			target := submoduleUpdateTarget{path: p, state: states[p]}
			plan.targets = append(plan.targets, target)
			if target.state.Ahead > 0 || target.state.Uncommitted > 0 {
				plan.risky = append(plan.risky, target)
			}
		}
		return plan, nil
	}, func(plan submoduleUpdatePlan, err error) {
		if err != nil {
			a.toast = git.RedactText(err.Error())
			return
		}
		if len(plan.risky) > 0 {
			st.updPlan = plan
			st.updOpen = true
			return
		}
		a.submitSubmoduleUpdate(plan, false)
	})
}

// submoduleRiskText is the line the confirmation dialog shows for one risky
// submodule: which of its commits are ahead of the recorded one and how
// many of its files are uncommitted.
func submoduleRiskText(t submoduleUpdateTarget) string {
	var parts []string
	if t.state.Ahead == 1 {
		parts = append(parts, "1 commit ahead")
	} else if t.state.Ahead > 1 {
		parts = append(parts, fmt.Sprintf("%d commits ahead", t.state.Ahead))
	}
	if t.state.Uncommitted == 1 {
		parts = append(parts, "1 uncommitted file")
	} else if t.state.Uncommitted > 1 {
		parts = append(parts, fmt.Sprintf("%d uncommitted files", t.state.Uncommitted))
	}
	return strings.Join(parts, ", ")
}

// submoduleSidebarServices mounts what the Submodules section needs a
// frame's context for: the clipboard text a Copy Path menu item recorded —
// a menu build receives no context — and the update confirmation dialog.
// Mounted from refsSidebar outside the virtual list so scrolling the
// sidebar or collapsing the section never unmounts an open dialog or drops
// a copy.
func (a *app) submoduleSidebarServices(c *ui.Context) {
	st := submoduleUI(a)
	if st.hasClipboard {
		c.WriteClipboard(st.clipboard)
		st.clipboard = ""
		st.hasClipboard = false
	}
	a.submoduleUpdateDialog(c)
	a.submoduleDeinitDialog(c)
}

// submoduleUpdateDialog is the confirmation of an update that would move a
// submodule holding commits ahead of the recorded one or uncommitted
// files: it names every such submodule with its counts and says what the
// move means. Confirming sends the plan to the write worker, which
// re-verifies it against the repository before running; canceling updates
// nothing. The confirm button is destructive — the move can strand commits
// — red, never armed by Enter, and disabled while a write runs.
func (a *app) submoduleUpdateDialog(c *ui.Context) {
	st := submoduleUI(a)
	if !st.updOpen {
		return
	}
	p := a.pal
	title := "Update Submodule"
	if st.updPlan.all {
		title = "Update Submodules"
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "submodule-update-modal", &st.updOpen, title, 460, func() {
		ui.Text(c, "These submodules have commits the update would move away from, or uncommitted files:").FontSize(12.5).TextColor(p.muted).MaxWidth(424)
		for _, t := range st.updPlan.risky {
			ui.Text(c, t.path).Font("monospace").FontSize(12).TextColor(p.text).MaxWidth(424)
			ui.Text(c, submoduleRiskText(t)).FontSize(12).TextColor(p.muted).MaxWidth(424)
		}
		ui.Text(c, "Update moves each of them to the commit this repository records. Commits that are on no branch can then only be found in the reflog.").FontSize(12.5).TextColor(p.muted).MaxWidth(424)
	},
		dialogAction{key: "submodule-update-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "submodule-update-confirm", text: "Update", label: "Confirm Update Submodules", disabled: a.session.Busy(), destructive: true})
	if cancelled {
		a.closeSubmoduleUpdateDialog()
	}
	if confirmed {
		a.submitSubmoduleUpdate(st.updPlan, true)
	}
	if dismissed {
		a.closeSubmoduleUpdateDialog()
	}
	if !st.updOpen {
		a.closeSubmoduleUpdateDialog()
	}
}

// closeSubmoduleUpdateDialog closes the update confirmation and drops its
// captured plan. Canceling or dismissing never updates anything.
func (a *app) closeSubmoduleUpdateDialog() {
	st := submoduleUI(a)
	st.updOpen = false
	st.updPlan = submoduleUpdatePlan{}
}

// submitSubmoduleUpdate captures the plan on the UI thread, closes the
// dialog when one was open, and updates the submodules through the sync
// worker: the password-answering repository copy, the Activity entry and
// the busy session, exactly as a fetch runs. The worker re-reads
// .gitmodules before anything runs — a target no longer recorded is never
// touched — and, when the user confirmed a dialog, re-reads the states of
// every target and refuses when one differs from what the dialog showed.
func (a *app) submitSubmoduleUpdate(plan submoduleUpdatePlan, confirmed bool) {
	if a.session.Busy() || len(plan.targets) == 0 {
		return
	}
	a.closeSubmoduleUpdateDialog()
	st := syncStateFor(a)
	repo, _ := a.syncRepo()
	if repo == nil {
		return
	}
	label := "Update submodules"
	if !plan.all {
		label = "Update submodule " + plan.targets[0].path
	}
	st.syncErr = ""
	st.syncWorkerStarted()
	if !a.session.doThen(label, func(taskRepo *git.Repo) error {
		defer st.syncWorkerDone()
		repo := repo.WithCommandLog(taskRepo.CommandLog())
		return updateSubmodulesGuarded(repo, plan, confirmed)
	}, nil) {
		st.syncWorkerDone()
	}
}

// updateSubmodulesGuarded re-reads the live submodule list before running:
// the update runs only while every target is still a submodule of the
// repository. When the user confirmed a dialog, the states of the targets
// read again as well and must match what the dialog showed exactly — a
// submodule that moved, gained commits or changed files since the
// confirmation is never updated by it. Only then does git submodule update
// run: once for every submodule when the menu item asked for all of them.
func updateSubmodulesGuarded(repo *git.Repo, plan submoduleUpdatePlan, confirmed bool) error {
	live, err := repo.Submodules()
	if err != nil {
		return fmt.Errorf("cannot update submodules: read .gitmodules: %w", err)
	}
	liveSet := make(map[string]bool, len(live))
	for _, p := range live {
		liveSet[p] = true
	}
	for _, target := range plan.targets {
		if !liveSet[target.path] {
			return fmt.Errorf("cannot update submodule %s: it is no longer recorded in .gitmodules, so nothing was updated; review the repository and open the menu again", target.path)
		}
	}
	if plan.all {
		planned := make(map[string]bool, len(plan.targets))
		for _, target := range plan.targets {
			planned[target.path] = true
		}
		for _, p := range live {
			if !planned[p] {
				return fmt.Errorf("cannot update submodules: %s was added to .gitmodules after the update started, so nothing was updated; review the repository and open the menu again", p)
			}
		}
	}
	if confirmed {
		for _, target := range plan.targets {
			s, err := repo.SubmoduleStateOf(target.path)
			if err != nil {
				return fmt.Errorf("cannot update submodule %s: reading its state failed, so nothing was updated; review the repository and open the menu again: %w", target.path, err)
			}
			if s != target.state {
				return fmt.Errorf("cannot update submodule %s: its state changed after the update was confirmed, so nothing was updated; review the submodule and open the menu again", target.path)
			}
		}
	}
	if plan.all {
		return repo.SubmoduleUpdatePath("")
	}
	for _, target := range plan.targets {
		if err := repo.SubmoduleUpdatePath(target.path); err != nil {
			return err
		}
	}
	return nil
}
