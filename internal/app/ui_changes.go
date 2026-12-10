package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

const (
	changesDiffScope  = "changes-diff"
	changesAmendScope = "changes-amend-msg"
)

// changesState holds the Local Changes page state on app.
// All fields are owned by the UI thread. Background workers capture only
// immutable values (paths, messages, expected HEAD hashes) before starting.
type changesState struct {
	split float32

	selectedPath   string
	selectedStaged bool
	selected       bool

	// statusRev increments every time the working-tree/index signature of the
	// current repository generation changes. It is folded into diff requests
	// so a mutation reloads the selected file's diff, while an unchanged
	// status does not retrigger reads.
	statusRev uint64
	statusSig string
	repoGen   uint64

	confirmDiscard bool
	discardTargets []git.FileChange

	message   string
	amend     bool
	amendHead string
	amendErr  string

	// messageTouched records an edit of the message box since the last
	// commit-template fill was triggered, so a user clearing the box by
	// hand does not read as "still empty" when the template arrives.
	// templateFilled is the processed template text the box was seeded
	// with, and templateErr the read failure of a template that is set
	// but unreadable, shown without ever blocking the commit.
	messageTouched  bool
	templateFilled  string
	templateErr     string
	signCommit      bool
	signTouched     bool
	signConfig      bool
	signKey         string
	signKeyOpen     bool
	signKeysLoading bool
	signKeys        []git.GPGKey
	signKeysNoGPG   bool
	signKeysErr     string

	// skipHooks is the one-shot Skip Hooks choice of the Options menu: it
	// applies --no-verify to the next commit only, clearing itself when
	// that commit succeeds and staying on when it fails so a retry keeps
	// it. pendingPush marks a successful commit whose Push After Commit
	// preference asks for the quick push behind it; the push must wait for
	// the post-commit reload, because the snapshot a pre-flight reads in
	// the completion callback still predates the commit.
	skipHooks   bool
	pendingPush bool

	diff diffPanel

	// filter is the raw text of the filter box above the file list. The
	// derivation keeps its normalized form, so the matching never depends
	// on case or surrounding space.
	filter string

	// treeMode groups the unstaged and staged files in folders; it is the
	// repository's saved choice, read when the repository opens. The
	// collapse state of the folder rows lives in collapsedUnstaged and
	// collapsedStaged keyed by the merged folder path, and collapseRev is
	// the version the row derivation rebuilds on. None of it persists.
	treeMode          bool
	collapsedUnstaged map[string]bool
	collapsedStaged   map[string]bool
	collapseRev       uint64

	// folderClipboard is the folder path a Copy Path menu choice recorded.
	// The menu build has no *ui.Context, so the text waits for the flush
	// mounted with the page, as the branch and commit menus do.
	folderClipboard    string
	hasFolderClipboard bool

	// list is the place of the virtual file list, and listCache the
	// derivation of the current snapshot's status the list and the
	// selection lookups share. Both are owned by the UI thread.
	list      ui.ListState
	listCache changesListCache
}

func (s *changesState) ensureDefaults() {
	if s.split <= 0 {
		s.split = 372
	}
}

// changesStatusSignature identifies the working tree and index contents that
// can change file rows or diffs. HEAD movement matters for amend prefill and
// staged diffs, so it is part of the signature too.
func changesStatusSignature(st git.Status) string {
	var b strings.Builder
	b.WriteString(st.Head)
	for _, f := range st.Unstaged {
		fmt.Fprintf(&b, "\x00U%c\x00%s\x00%s\x00%s", f.Status, f.Path, f.OrigPath, f.Conflict)
	}
	for _, f := range st.Staged {
		fmt.Fprintf(&b, "\x00S%c\x00%s\x00%s", f.Status, f.Path, f.OrigPath)
	}
	return b.String()
}

func changesRevision(rev uint64) string {
	return "status-" + strconv.FormatUint(rev, 10)
}

func findChange(files []git.FileChange, path string) (git.FileChange, bool) {
	for _, f := range files {
		if f.Path == path {
			return f, true
		}
	}
	for _, f := range files {
		if f.OrigPath != "" && f.OrigPath == path {
			return f, true
		}
	}
	return git.FileChange{}, false
}

func cloneFileChanges(files []git.FileChange) []git.FileChange {
	out := make([]git.FileChange, len(files))
	copy(out, files)
	return out
}

func discardValidationError(want, got git.FileChange) error {
	switch {
	case got.Status != want.Status:
		return fmt.Errorf("discard validation failed for %s: status changed from %q to %q", want.Path, want.Status, got.Status)
	case got.OrigPath != want.OrigPath:
		return fmt.Errorf("discard validation failed for %s: rename source changed", want.Path)
	default:
		return fmt.Errorf("discard validation failed for %s: working-tree entry changed", want.Path)
	}
}

// validateDiscardTargets rereads the live working tree in the write worker and
// proves every captured target still exists with the same tracked/untracked
// status before repo.Discard may run. Any read or comparison failure returns
// an error and never discards or overwrites a file.
func validateDiscardTargets(repo *git.Repo, targets []git.FileChange) error {
	live, err := repo.Status()
	if err != nil {
		return fmt.Errorf("discard validation failed to read status: %w", err)
	}
	for _, want := range targets {
		got, ok := findChange(live.Unstaged, want.Path)
		if !ok {
			return fmt.Errorf("discard validation failed: %s is no longer unstaged", want.Path)
		}
		if got.Status != want.Status || got.OrigPath != want.OrigPath {
			return discardValidationError(want, got)
		}
	}
	return nil
}

// discardWithGuard revalidates the captured unstaged targets against a fresh
// status read, then discards exactly those entries. It never falls back to a
// broader discard: stale, missing, or unreadable status aborts the operation.
func discardWithGuard(repo *git.Repo, targets []git.FileChange) error {
	if len(targets) == 0 {
		return fmt.Errorf("discard validation failed: no files selected")
	}
	if err := validateDiscardTargets(repo, targets); err != nil {
		return err
	}
	return repo.Discard(targets...)
}

// amendWithGuard verifies an amend is safe and still aimed at the commit the
// user saw before committing with --amend, then commits through
// amendWithGuardOptions with the sign-off as the only commit option.
func amendWithGuard(repo *git.Repo, message, expectedHead string, signedOff bool) error {
	return amendWithGuardOptions(repo, message, expectedHead, git.CommitOptions{SignedOff: signedOff})
}

// amendWithGuardOptions verifies an amend is safe and still aimed at the
// commit the user saw before committing with --amend. Any operation in
// progress forbids it: at a rebase conflict stop HEAD is the upstream base
// the replay already reached, not the commit being replayed, so an amend
// there rewrites the base commit and drops the replayed one from history,
// and a merge, cherry-pick, revert or am in progress couples the staged
// resolution into the wrong commit the same way. The one exception is a
// rebase stopped for editing, which Git marks by writing the commit it
// paused on into the amend file of the rebase state — only that stop may
// amend. The commit itself must still be where the dialog captured it: a
// failed read, missing HEAD, or moved HEAD aborts before Git can overwrite
// the original commit or the working tree.
func amendWithGuardOptions(repo *git.Repo, message, expectedHead string, o git.CommitOptions) error {
	head, err := repo.PathHash("HEAD")
	if err != nil {
		return fmt.Errorf("amend validation failed to read HEAD: %w", err)
	}
	if head == "" {
		return fmt.Errorf("amend validation failed: HEAD is empty")
	}
	if expectedHead == "" {
		return fmt.Errorf("amend validation failed: no expected HEAD was recorded")
	}
	if head != expectedHead {
		return fmt.Errorf("amend validation failed: HEAD moved from %s to %s", shortChangesHash(expectedHead), shortChangesHash(head))
	}
	st, err := repo.Status()
	if err != nil {
		return fmt.Errorf("amend validation failed to read the repository state: %w", err)
	}
	if st.State != "" {
		if st.State != "rebase" {
			return fmt.Errorf("amend validation failed: a %s is in progress; finish or abort it before amending", st.State)
		}
		amendable, err := rebaseAmendStopMatches(repo, head)
		if err != nil {
			return fmt.Errorf("amend validation failed to read the rebase state: %w", err)
		}
		if !amendable {
			return fmt.Errorf("amend validation failed: the rebase did not stop to edit this commit; amending would rewrite the wrong commit")
		}
	}
	return repo.CommitWith(message, true, o)
}

// rebaseAmendStopMatches reports whether the rebase in progress stopped to
// edit the commit HEAD is. When Git pauses on an edit command it records the
// commit it just checked out in the amend file of the rebase-merge state
// directory; every other stop — a conflict, a break, an exec failure — leaves
// no such file, before and after the user resolves and stages, so the file
// is the only stop that may ever amend. The commit hash recorded in it must
// also match the live HEAD: a commit made or an amend completed after the
// stop moves HEAD past the recorded one, and rewriting further than the one
// commit the user was shown is not theirs to make silently.
func rebaseAmendStopMatches(repo *git.Repo, head string) (bool, error) {
	recorded, exists, err := repo.ReadGitFileExists("rebase-merge/amend")
	if err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	return strings.TrimSpace(recorded) == head, nil
}

func shortChangesHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

func changeDisplayName(f git.FileChange) string {
	if f.OrigPath != "" && f.OrigPath != f.Path {
		return f.OrigPath + " → " + f.Path
	}
	return f.Path
}

func changeStatusColor(p palette, status byte) ui.Color {
	switch status {
	case 'A', '?':
		return p.success
	case 'D', 'U':
		return p.danger
	case 'R', 'C', 'T':
		return p.accent
	default:
		return p.muted
	}
}

// resetChangesForRepo clears all repository-scoped local state when the
// session generation changes, including the shared diff panel content.
func (a *app) resetChangesForRepo() {
	s := &a.changesView
	s.selectedPath = ""
	s.selectedStaged = false
	s.selected = false
	s.statusRev = 0
	s.statusSig = ""
	s.confirmDiscard = false
	s.discardTargets = nil
	s.message = ""
	s.amend = false
	s.amendHead = ""
	s.amendErr = ""
	s.messageTouched = false
	s.templateFilled = ""
	s.templateErr = ""
	s.signCommit = false
	s.signTouched = false
	s.signConfig = false
	s.signKey = ""
	s.signKeyOpen = false
	s.signKeysLoading = false
	s.signKeys = nil
	s.signKeysNoGPG = false
	s.signKeysErr = ""
	s.skipHooks = false
	s.pendingPush = false
	if a.store != nil {
		if meta, ok := a.store.Get(a.session.Meta().ID); ok {
			s.signKey = meta.Local.GPGKey
		}
	}
	s.diff.Clear(a.session, changesDiffScope)
	s.repoGen = a.session.Generation()
	a.resetCommitBoxRecents(s.repoGen)
	s.filter = ""
	s.treeMode = false
	if a.store != nil {
		if meta, ok := a.store.Get(a.session.Meta().ID); ok {
			s.treeMode = meta.Local.Diff.FileListTree
		}
	}
	s.collapsedUnstaged = nil
	s.collapsedStaged = nil
	s.collapseRev++
	s.folderClipboard = ""
	s.hasFolderClipboard = false
	s.list = ui.ListState{}
	s.listCache.invalidate()
}

// toggleChangesTree switches the file list between the flat list and the
// tree. The view changes either way; the choice is then written to the
// repository's settings, preserving every other setting, and a failed write
// surfaces as the settings toast while the view keeps the choice for this
// opening.
func (a *app) toggleChangesTree() {
	s := &a.changesView
	s.treeMode = !s.treeMode
	if a.store == nil {
		return
	}
	id := a.session.Meta().ID
	if id == "" {
		return
	}
	meta, ok := a.store.Get(id)
	if !ok {
		return
	}
	local := meta.Local
	local.Diff.FileListTree = s.treeMode
	if err := a.store.UpdateLocal(id, local); err != nil {
		a.toast = "Cannot save settings: " + err.Error()
	}
}

// setChangesFolderCollapsed records the collapse choice of one folder row of
// one section. The merged folder path keys the choice, which a filter never
// writes: rows clicked under a filter do nothing. A choice already in effect
// is a no-op, so Right on an open folder and Left on a collapsed one keep the
// derivation cached.
func (a *app) setChangesFolderCollapsed(staged bool, folderPath string, collapsed bool) {
	if staged && a.changesView.collapsedStaged == nil {
		a.changesView.collapsedStaged = map[string]bool{}
	}
	if !staged && a.changesView.collapsedUnstaged == nil {
		a.changesView.collapsedUnstaged = map[string]bool{}
	}
	set := a.changesView.collapsedUnstaged
	if staged {
		set = a.changesView.collapsedStaged
	}
	if set[folderPath] == collapsed {
		return
	}
	set[folderPath] = collapsed
	a.changesView.collapseRev++
}

// syncChangesRepoState advances repository-generation state and derives the
// status revision from the latest loaded snapshot. It also prunes a selection
// whose file disappeared so the diff panel cannot keep showing a stale file.
func (a *app) syncChangesRepoState() {
	s := &a.changesView
	gen := a.session.Generation()
	if s.repoGen != gen {
		a.resetChangesForRepo()
	}
	if !a.session.Loaded() || a.session.Loading() || a.session.Busy() {
		return
	}
	st := a.session.Snapshot().Status
	cache := s.listCache.lookup(st)
	sig := cache.signature
	if s.statusSig == sig {
		return
	}
	changed := s.statusSig != ""
	s.statusSig = sig
	if changed {
		s.statusRev++
	}
	if !s.selected {
		return
	}
	var ok bool
	if s.selectedStaged {
		_, ok = cache.lookupStaged(s.selectedPath)
	} else {
		_, ok = cache.lookupUnstaged(s.selectedPath)
	}
	if !ok {
		s.selectedPath = ""
		s.selectedStaged = false
		s.selected = false
		s.diff.Clear(a.session, changesDiffScope)
		return
	}
	// A revision change is picked up by the diff panel in the next frame. It
	// cannot be loaded from here: the shared panel renders through a per-frame
	// snapshot later in this same frame, and starting the read now would be
	// overwritten before its key could stick.
}

func (a *app) selectChange(f git.FileChange, staged bool) {
	s := &a.changesView
	if a.session.Busy() {
		return
	}
	s.selectedPath = f.Path
	s.selectedStaged = staged
	s.selected = true
	rev := changesRevision(s.statusRev)
	if staged {
		ff := f
		ff.Staged = true
		s.diff.Load(a.session, changesDiffScope, stagedDiffRequest(ff, rev))
		return
	}
	ff := f
	ff.Staged = false
	s.diff.Load(a.session, changesDiffScope, unstagedDiffRequest(ff, rev))
}

func (a *app) stageChanges(paths []string, all bool) {
	if len(paths) == 0 && !all {
		return
	}
	captured := append([]string(nil), paths...)
	a.session.Do("Stage", func(repo *git.Repo) error {
		if all {
			return repo.StageAll()
		}
		return repo.Stage(captured...)
	})
}

func (a *app) unstageChanges(paths []string, all bool) {
	if len(paths) == 0 && !all {
		return
	}
	captured := append([]string(nil), paths...)
	a.session.Do("Unstage", func(repo *git.Repo) error {
		if all {
			return repo.UnstageAll()
		}
		return repo.Unstage(captured...)
	})
}

func (a *app) askDiscardChanges(targets []git.FileChange) {
	s := &a.changesView
	if len(targets) == 0 || a.session.Busy() {
		return
	}
	s.discardTargets = cloneFileChanges(targets)
	s.confirmDiscard = true
}

func (a *app) confirmDiscardChanges() {
	s := &a.changesView
	targets := cloneFileChanges(s.discardTargets)
	s.confirmDiscard = false
	s.discardTargets = nil
	if len(targets) == 0 {
		return
	}
	a.session.Do("Discard", func(repo *git.Repo) error {
		return discardWithGuard(repo, targets)
	})
}

func (a *app) cancelDiscardChanges() {
	s := &a.changesView
	s.confirmDiscard = false
	s.discardTargets = nil
}

func (a *app) amendToggled() {
	s := &a.changesView
	if !s.amend {
		s.amendHead = ""
		s.amendErr = ""
		a.session.CancelRead(changesAmendScope)
		return
	}
	s.amendErr = ""
	head := ""
	if a.session.Loaded() {
		head = a.session.Snapshot().Status.Head
	}
	if head == "" {
		s.amendHead = ""
		s.amendErr = "Amend is unavailable before the first commit."
		return
	}
	s.amendHead = head
	// A draft the unedited commit template fills is empty for the prefill:
	// the user never wrote it, so the last message replaces it.
	draftEmpty := strings.TrimSpace(s.message) == "" || commitTemplateUnedited(s)
	session.Read(a.session, changesAmendScope, func(repo *git.Repo) (string, error) {
		return repo.LastMessage()
	}, func(msg string, err error) {
		if err != nil {
			s.amendErr = "Failed to read last commit message: " + err.Error()
			return
		}
		s.amendErr = ""
		if draftEmpty && (strings.TrimSpace(s.message) == "" || commitTemplateUnedited(s)) && s.amend && s.amendHead == head {
			s.message = msg
			s.templateFilled = ""
		}
	})
}

func (a *app) canCommitChanges() bool {
	if !a.session.HasRepo() || a.session.Busy() {
		return false
	}
	if a.session.Snapshot().Status.Conflicted() {
		return false
	}
	if strings.TrimSpace(a.changesView.message) == "" {
		return false
	}
	// The unedited template is no message of the user's, as git refuses one
	// seeded with -t and never edited.
	if commitTemplateUnedited(&a.changesView) {
		return false
	}
	if a.changesView.amend {
		return a.changesView.amendHead != ""
	}
	return len(a.session.Snapshot().Status.Staged) > 0
}

// commitPlan is everything one commit needs, captured on the UI thread at
// the moment the commit starts: the draft, the amend choice with the HEAD
// it targets, the signing and hook options, the Push After Commit
// preference, and whether an operation was in progress. Nothing of it is
// read again while git runs or afterwards, so editing the box or the
// settings mid-commit never leaks into the commit in flight — or into a
// commit the user retried from a warning dialog.
type commitPlan struct {
	message   string
	amend     bool
	amendHead string
	options   git.CommitOptions
	pushAfter bool
	// operation is the Status.State of the capture: a merge, rebase,
	// cherry-pick or revert in progress. The staged files of such a state
	// come from the operation's own commits, so the commit resolving it is
	// never scanned for large files.
	operation string
}

// captureCommitPlan reads the commit box and the commit-time settings once,
// on the UI thread: the commit honors what the button showed when clicked,
// even if settings change while git runs.
func (a *app) captureCommitPlan() commitPlan {
	s := &a.changesView
	plan := commitPlan{
		message:   s.message,
		amend:     s.amend,
		amendHead: s.amendHead,
	}
	if a.store != nil {
		settings := a.store.Settings()
		plan.options.SignedOff = settings.SignedOffBy
		plan.pushAfter = settings.PushAfterCommit
	}
	plan.options.NoVerify = s.skipHooks
	switch {
	case s.signCommit:
		plan.options.Sign = git.CommitSignYes
		plan.options.GPGKey = s.signKey
	case s.signConfig:
		plan.options.Sign = git.CommitSignNo
	}
	if a.session.Loaded() {
		plan.operation = a.session.Snapshot().Status.State
	}
	return plan
}

func (a *app) commitChanges() {
	if !a.canCommitChanges() {
		return
	}
	a.runCommitPlan(a.captureCommitPlan(), true)
}

// runCommitPlan runs one commit through the session's write path from the
// values of plan alone. checkLarge asks for the scan of the staged files
// for large payloads before the commit: a scan that finds any refuses the
// commit and opens the warning dialog instead, and the dialog's own retry
// is the one caller passing false. A merge, rebase, cherry-pick or revert
// in progress skips the scan either way: those staged files came from the
// operation's commits, not from the user.
func (a *app) runCommitPlan(plan commitPlan, checkLarge bool) {
	a.session.DoThen("Commit", func(repo *git.Repo) error {
		if checkLarge && plan.operation == "" {
			// The scan reads, and the write entry's command record is the
			// write's own: a Commit entry that opened with git diff would
			// read as the reload's reads leaking into the write, so the scan
			// runs on a copy its commands are not logged into.
			scan := repo.WithCommandLog(nil)
			large, err := scan.StagedLargeFiles(largeFileWarnBytes)
			if err != nil {
				return err
			}
			if len(large) > 0 {
				return newLargeFilesError(scan, large)
			}
		}
		if plan.amend {
			return amendWithGuardOptions(repo, plan.message, plan.amendHead, plan.options)
		}
		return repo.CommitWith(plan.message, false, plan.options)
	}, func(err error) {
		var largeErr *largeFilesError
		if errors.As(err, &largeErr) {
			// The refusal is no failure of the write: nothing of it shows in
			// the commit box or the toolbar, and the draft, the amend choice
			// and the signing options stay exactly as captured. The dialog
			// decides what happens next.
			a.session.ClearActionErr()
			a.openLargeFilesDialog(plan, largeErr.files, largeErr.canTrack)
			return
		}
		if err != nil {
			return
		}
		s := &a.changesView
		// Only a draft unchanged since capture belongs to this commit. Text or
		// the amend choice edited while Git was running belongs to the next one.
		if s.message == plan.message && s.amend == plan.amend {
			s.message = ""
			s.amend = false
			s.amendHead = ""
			s.amendErr = ""
			s.messageTouched = false
			s.templateFilled = ""
		}
		// The commit is made: the signing choice returns to the repository's
		// configuration, the one-shot hook skip is spent, and the box seeds
		// from the template again.
		s.signTouched = false
		s.signCommit = s.signConfig
		s.skipHooks = false
		if plan.pushAfter {
			// The push cannot start here: syncPush's pre-flight reads the
			// snapshot, which still predates this commit — on the first
			// commit it would misread the branch as unborn and never push.
			// The pending flag fires it from the first frame whose reload
			// has settled.
			s.pendingPush = true
		}
		a.readCommitBoxDefaults()
	})
}

// syncCommitBoxPush fires the quick push a successful Push After Commit
// commit asked for, from the frame whose session has settled: no write in
// flight and no snapshot load, so syncPush's pre-flight reads the state the
// commit left behind rather than the one it replaced. Nothing here defers
// past that: the push a completion dropped for a repository switch never
// reaches the flag, and a frame arriving while the session is busy again
// simply waits for the next one.
func (a *app) syncCommitBoxPush() {
	s := &a.changesView
	if s.repoGen != a.session.Generation() {
		s.pendingPush = false
		return
	}
	if !s.pendingPush || a.session.Busy() || a.session.Loading() {
		return
	}
	s.pendingPush = false
	a.syncPush()
}

func (a *app) changesPage(c *ui.Context) {
	p := a.pal
	s := &a.changesView
	s.ensureDefaults()
	a.syncChangesRepoState()
	a.syncCommitBoxRecents()
	if s.selected {
		if st := a.session.Snapshot().Status; a.session.Loaded() && !a.session.Busy() {
			cache := s.listCache.lookup(st)
			var f git.FileChange
			var ok bool
			if s.selectedStaged {
				f, ok = cache.lookupStaged(s.selectedPath)
			} else {
				f, ok = cache.lookupUnstaged(s.selectedPath)
			}
			if ok {
				if !s.selectedStaged && f.Status == 'U' {
					// A conflicted file has no readable diff: its combined diff
					// is not a patch the panel can show, so the right pane shows
					// the conflict summary instead.
					s.diff.Clear(a.session, changesDiffScope)
				} else {
					rev := changesRevision(s.statusRev)
					if s.selectedStaged {
						f.Staged = true
						s.diff.Load(a.session, changesDiffScope, stagedDiffRequest(f, rev))
					} else {
						f.Staged = false
						s.diff.Load(a.session, changesDiffScope, unstagedDiffRequest(f, rev))
					}
				}
			}
		}
	}

	c.OnShortcut(ui.Cmd, ui.KeyEnter, a.commitChanges)

	top := a.pageTopInset(c) + pageTopGap
	meta := a.session.Meta()

	ui.Column(c.Key("changes-page")).Fill().Padding(top, 0, 0, 0).Children(func() {
		a.startMark(c)
		ui.Row(c.Key("changes-heading")).Padding(0, 24, 10, 24).AlignItems(ui.Baseline).Gap(10).Children(func() {
			ui.Text(c, "Local Changes").FontSize(22).FontWeight(700).TextColor(p.text)
			ui.Text(c, meta.Name).FontSize(13).TextColor(p.muted).SingleLine()
		})
		a.commitOperationBanner(c, p)

		// The flush precedes the page body so a Copy Path choice lands on the
		// clipboard in the frame after the choice whichever state the page is
		// in; the menu build recording it never receives a *ui.Context.
		if s.hasFolderClipboard {
			c.WriteClipboard(s.folderClipboard)
			s.folderClipboard = ""
			s.hasFolderClipboard = false
		}

		switch {
		case a.session.LoadErr() != nil:
			placeholderCard(c, "Failed to load repository status", a.session.LoadErr().Error(), "", p)
			return
		case a.session.Loading() && !a.session.Loaded():
			placeholderCard(c, "Loading working tree status…", meta.Location(), "", p)
			return
		}

		if a.fileInspectorActive(pageChanges) {
			a.fileInspectorView(c, p)
		} else {
			ui.Split(c.Key("changes-split"), &s.split, func() {
				a.changesFilesPane(c)
			}, func() {
				if f, ok := a.selectedUnstagedConflict(); ok {
					a.conflictDetailPane(c, f, p)
				} else {
					s.diff.View(c, a.session, changesDiffScope, p)
				}
			}).Grow(1).FillWidth().MinHeight(0)
		}

		a.changesDiscardModal(c)
		a.remoteEditDialogs(c)
		a.commitReplayModals(c)
		a.conflictResolveModal(c)
		a.signingKeyDialog(c)
		a.largeFilesDialog(c)
	})
}

func (a *app) changesFilesPane(c *ui.Context) {
	p := a.pal
	st := a.session.Snapshot().Status
	s := &a.changesView

	ui.Column(c.Key("changes-files")).Fill().MinWidth(0).FillHeight().Background(p.bg).Children(func() {
		a.changesFilterRow(c)
		ui.Box(c).Height(1).FillWidth().Background(p.hairline)
		// The input above has already committed this frame's typing into
		// s.filter, so the derivation the list draws matches what the box
		// shows.
		cache := s.listCache.lookupFiltered(st, s.filter, s.treeMode, s.collapseRev, s.collapsedUnstaged, s.collapsedStaged)
		a.pruneFilteredSelection(cache)
		a.changesFilesList(c, cache)
		ui.Box(c).Height(1).FillWidth().Background(p.hairline)
		a.commitBox(c, st)
	})
}

// changesFilterRow renders the filter box above the file list: a full-width
// input whose text the three sections filter by, a button clearing it while
// it holds any text, and the icon button switching the file list between the
// flat list and the tree, its label the view a click turns on.
func (a *app) changesFilterRow(c *ui.Context) {
	p := a.pal
	s := &a.changesView
	ui.Row(c.Key("changes-filter")).FillWidth().Padding(8, 12, 6, 12).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c.Key("changes-filter-input"), &s.filter).
			Grow(1).
			Placeholder("Filter").
			Label("Filter Changes")
		if s.filter != "" {
			if ui.Button(c.Key("changes-filter-clear"), "Clear").Label("Clear Filter").FontSize(11).Padding(2, 6).Clicked() {
				s.filter = ""
			}
		}
		label := "Show as Tree"
		icon, fb := "list.bullet.indent", fallbackTreeList
		if s.treeMode {
			label = "Show as List"
			icon, fb = "list.bullet", fallbackFlatList
		}
		if iconBtn(c.Key("changes-view-toggle"), icon, fb, 13, p.muted, label, p).Clicked() {
			a.toggleChangesTree()
		}
	})
}

// fallbackFlatList and fallbackTreeList are the geometric icons of the file
// list view toggle used on systems without SF Symbols: three plain lines for
// the flat list, the same lines indented under a short one for the tree.
var (
	fallbackFlatList = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 4.5h11M2.5 8h11M2.5 11.5h11"/></svg>`)
	fallbackTreeList = mustSVG(`<svg viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M2.5 4h6M5.5 8h8M5.5 12h8M2.5 4v8"/></svg>`)
)

// pruneFilteredSelection drops the selection when the filter hides the
// selected file, so the diff panel returns to its unselected placeholder
// rather than showing a file the list no longer offers. The lookup is two
// map probes a frame: the per-file work happened once, when the snapshot
// or the filter changed.
func (a *app) pruneFilteredSelection(cache *changesListCache) {
	s := &a.changesView
	if !s.selected || cache.filter == "" {
		return
	}
	var f git.FileChange
	var ok bool
	if s.selectedStaged {
		f, ok = cache.lookupStaged(s.selectedPath)
	} else {
		f, ok = cache.lookupUnstaged(s.selectedPath)
	}
	if !ok {
		return
	}
	if changeMatchesFilter(f, cache.filter) {
		return
	}
	s.selectedPath = ""
	s.selectedStaged = false
	s.selected = false
	s.diff.Clear(a.session, changesDiffScope)
}

// changesFileSectionHeader renders the title row of the Unstaged or Staged
// section: its file count and the bulk action buttons of the section.
// files is what the section shows, total the files it holds without the
// filter. While the filter is active the count reads "(shown of total)"
// and the bulk buttons act on, and speak of, the shown files alone; a
// section the unfiltered status leaves empty keeps its plain "(0)".
func (a *app) changesFileSectionHeader(c *ui.Context, staged bool, files []git.FileChange, total int, filtered bool) {
	p := a.pal
	title := "Unstaged"
	if staged {
		title = "Staged"
	}
	count := fmt.Sprintf("%s (%d)", title, len(files))
	if filtered && total > 0 {
		count = fmt.Sprintf("%s (%d of %d)", title, len(files), total)
	}

	ui.Row(c.Key("changes-section-header-"+title)).Height(30).FillWidth().Padding(0, 2).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, count).FontSize(12).FontWeight(650).TextColor(p.muted).SingleLine()
		ui.Spacer(c)
		if staged {
			verb := "Unstage All"
			if filtered {
				verb = "Unstage Shown"
			}
			if ui.Button(c.Key("unstage-all"), verb).Label(verb).FontSize(11).Padding(2, 6).Disabled(a.session.Busy() || len(files) == 0).Clicked() {
				if filtered {
					a.unstageChanges(unstageBulkPaths(files), false)
				} else {
					a.unstageChanges(nil, true)
				}
			}
		} else {
			discardLabel := "Discard All"
			discardText := "Discard All…"
			if filtered {
				discardLabel = "Discard Shown"
				discardText = "Discard Shown…"
			}
			if ui.Button(c.Key("discard-all"), discardText).Label(discardLabel).FontSize(11).Padding(2, 6).Disabled(a.session.Busy() || len(files) == 0).Clicked() {
				a.askDiscardChanges(files)
			}
			stageLabel := "Stage All"
			if filtered {
				stageLabel = "Stage Shown"
			}
			if ui.Button(c.Key("stage-all"), stageLabel).Label(stageLabel).FontSize(11).Padding(2, 6).Disabled(a.session.Busy() || len(files) == 0).Clicked() {
				if filtered || a.session.Snapshot().Status.Conflicted() {
					// Conflicted files must never be swept into the index by
					// a bulk stage: stage only the paths of this section,
					// which holds the non-conflicted files. A filter hides
					// the rest of the section too, so a shown-files stage
					// takes the same explicit path list.
					paths := make([]string, 0, len(files))
					for _, f := range files {
						if f.Status != 'U' {
							paths = append(paths, f.Path)
						}
					}
					a.stageChanges(paths, false)
				} else {
					a.stageChanges(nil, true)
				}
			}
		}
	})
}

// unstageBulkPaths lists the paths a bulk unstage of files passes to Git.
// A staged rename moves back only when its source path is unstaged with
// it, as the per-row Unstage button already does.
func unstageBulkPaths(files []git.FileChange) []string {
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
		if f.Status == 'R' && f.OrigPath != "" && f.OrigPath != f.Path {
			paths = append(paths, f.OrigPath)
		}
	}
	return paths
}

// changesFileEmptyHint renders the rounded placeholder of an empty Unstaged
// or Staged section. filteredOut is set when the section holds files the
// filter hides: saying the working tree is clean would be wrong, so the
// hint speaks of the filter instead.
func (a *app) changesFileEmptyHint(c *ui.Context, staged bool, filteredOut bool) {
	p := a.pal
	title := "Unstaged"
	if staged {
		title = "Staged"
	}
	empty := "Working tree is clean"
	if filteredOut {
		empty = "No matching files"
	} else if staged {
		empty = "No staged changes"
	} else if len(a.session.Snapshot().Status.Staged) > 0 || a.session.Snapshot().Status.Conflicted() {
		empty = "No unstaged changes"
	}
	ui.Box(c.Key("changes-empty-"+title)).FillWidth().Padding(8, 8).Radius(8).Background(p.hover).Children(func() {
		ui.Text(c, empty).FontSize(12).TextColor(p.faint).SingleLine()
	})
}

// changesTreeIndent is the indentation step of one tree level in points.
const changesTreeIndent = 14

// changesFolderFiles returns the files of the section the derivation was
// built from — cache.unstaged or cache.staged — that sit under folderPath
// and that the cache's normalized filter keeps. The folder prefix carries
// its trailing slash so src/app never matches src/application. Entries the
// unmerged status marks 'U' stay out in every section: the unstaged scan
// starts from the whole unstaged list, which holds them, while the section
// the folder row belongs to never does, so a folder action must not stage
// or discard a conflicted file. The scan runs only on demand, when a
// folder button is clicked or a menu item chosen: computing it for every
// folder row of every frame would cost what the tree's derivation saves.
func changesFolderFiles(files []git.FileChange, filter, folderPath string) []git.FileChange {
	prefix := folderPath + "/"
	var out []git.FileChange
	for _, f := range files {
		if !strings.HasPrefix(f.Path, prefix) {
			continue
		}
		if f.Status == 'U' {
			continue
		}
		if changeMatchesFilter(f, filter) {
			out = append(out, f)
		}
	}
	return out
}

// stageChangesFolder stages every shown file of the unstaged section under
// the folder, as the section's bulk Stage does for the section: explicit
// paths only, conflicted entries already out of the scan.
func (a *app) stageChangesFolder(cache *changesListCache, folderPath string) {
	files := changesFolderFiles(cache.unstaged, cache.filter, folderPath)
	paths := make([]string, 0, len(files))
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	a.stageChanges(paths, false)
}

// unstageChangesFolder unstages every shown file of the staged section
// under the folder, renames carrying their original path so the working
// tree gets the old name back, exactly as the section's bulk Unstage does.
func (a *app) unstageChangesFolder(cache *changesListCache, folderPath string) {
	files := changesFolderFiles(cache.staged, cache.filter, folderPath)
	a.unstageChanges(unstageBulkPaths(files), false)
}

// discardChangesFolder asks to discard every shown file of the unstaged
// section under the folder, through the same confirmation the file rows
// and the section's bulk Discard share.
func (a *app) discardChangesFolder(cache *changesListCache, folderPath string) {
	a.askDiscardChanges(changesFolderFiles(cache.unstaged, cache.filter, folderPath))
}

// changesFolderContextMenu is the context menu of a folder row: the
// section's folder actions, disabled while a repository write runs, and
// Copy Path, which records the folder's repository-relative path for the
// clipboard flush mounted with the page — the menu build never receives
// the frame's *ui.Context.
func (a *app) changesFolderContextMenu(m *ui.Menu, cache *changesListCache, row changesRow, staged bool) {
	folderPath := row.folderPath
	busy := a.session.Busy()
	if staged {
		if m.Item("Unstage Folder").ID("folder-unstage").Disabled(busy).Chosen() {
			a.unstageChangesFolder(cache, folderPath)
		}
	} else {
		if m.Item("Stage Folder").ID("folder-stage").Disabled(busy).Chosen() {
			a.stageChangesFolder(cache, folderPath)
		}
		if m.Item("Discard Folder…").ID("folder-discard").Disabled(busy).Chosen() {
			a.discardChangesFolder(cache, folderPath)
		}
	}
	m.Separator()
	if m.Item("Copy Path").ID("folder-copy-path").Chosen() {
		a.changesView.folderClipboard = folderPath
		a.changesView.hasFolderClipboard = true
	}
}

// changesFolderRow renders one folder of the tree: its indentation, the
// collapse arrow, the merged name and the count of files under it at every
// level, then the action buttons of the folder — Discard and Stage in the
// unstaged section, Unstage in the staged one — as a file row carries its
// own. Clicking the row, or pressing space or enter on it, toggles the
// collapse; Right expands and Left collapses. The buttons and the context
// menu act on the files under the folder without touching the collapse
// state. Under a filter every folder is force-expanded: the arrow leaves
// and the click does nothing, because collapsing a filtered view would
// hide matches the filter asks for.
func (a *app) changesFolderRow(c *ui.Context, cache *changesListCache, row changesRow) {
	p := a.pal
	s := &a.changesView
	staged := row.kind == changesRowStagedFolder
	set := s.collapsedUnstaged
	title := "Unstaged"
	if staged {
		set = s.collapsedStaged
		title = "Staged"
	}
	filterActive := s.listCache.filter != ""
	collapsed := !filterActive && set[row.folderPath]
	noun := "files"
	if row.count == 1 {
		noun = "file"
	}
	rowLabel := fmt.Sprintf("%s Folder %s, %d %s", title, row.folderPath, row.count, noun)

	ui.Row(c.Key("change-folder-row-" + title + "-" + row.folderPath)).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("change-folder-" + title + "-" + row.folderPath)).
			Grow(1).
			MinWidth(0).
			Height(28).
			PaddingStart(6 + changesTreeIndent*float32(row.depth)).
			PaddingEnd(6).
			Gap(4).
			Radius(7).
			AlignItems(ui.Center).
			Justify(ui.Start).
			Label(rowLabel).
			Expanded(!collapsed).
			FocusRing(false)
		bg := ui.Transparent
		if b.Hovered() {
			bg = p.hover
		}
		b.Background(b.AnimateColor(colorAnimKey{"bg", p.gen}, bg, ui.Animation{Duration: 110 * time.Millisecond}))
		b.Children(func() {
			ui.Box(c).Width(14).Shrink(0).Center().Children(func() {
				if !filterActive {
					icon, fb := "chevron.down", fallbackDown
					if collapsed {
						icon, fb = "chevron.right", fallbackFwd
					}
					symbolIcon(c, icon, fb, 10, p.faint)
				}
			})
			ui.Text(c, row.display).FontSize(12.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Spacer(c)
			ui.Text(c, fmt.Sprintf("%d %s", row.count, noun)).FontSize(11).TextColor(p.faint).SingleLine().Shrink(0)
		})
		b.ContextMenu(func(m *ui.Menu) {
			a.changesFolderContextMenu(m, cache, row, staged)
		})
		if !filterActive {
			if b.Clicked() {
				a.setChangesFolderCollapsed(staged, row.folderPath, !collapsed)
			}
			if collapsed {
				if b.Shortcut(0, ui.KeyRight) {
					a.setChangesFolderCollapsed(staged, row.folderPath, false)
				}
			} else if b.Shortcut(0, ui.KeyLeft) {
				a.setChangesFolderCollapsed(staged, row.folderPath, true)
			}
		}

		if !staged {
			if ui.Button(c.Key("discard-folder-"+row.folderPath), "Discard").Label("Discard Folder "+row.folderPath).FontSize(11).Padding(2, 6).Disabled(a.session.Busy()).Clicked() {
				a.discardChangesFolder(cache, row.folderPath)
			}
		}
		verb := "Stage"
		if staged {
			verb = "Unstage"
		}
		if ui.Button(c.Key(verb+"-folder-"+row.folderPath), verb).Label(verb+" Folder "+row.folderPath).FontSize(11).Padding(2, 6).Disabled(a.session.Busy()).Clicked() {
			if staged {
				a.unstageChangesFolder(cache, row.folderPath)
			} else {
				a.stageChangesFolder(cache, row.folderPath)
			}
		}
	})
}

// changesFileRow renders one file of a section. depth is the indentation
// level the tree gives the row, 0 in the flat list, and display its text:
// the full path in the flat list, the bare name in the tree, where the
// folders are rows of their own. Everything else — the accessible name, the
// status letter, the buttons, the menu and the click selecting the file —
// is the same in both views.
func (a *app) changesFileRow(c *ui.Context, f git.FileChange, staged bool, depth int, display string) {
	p := a.pal
	s := &a.changesView
	title := "Unstaged"
	verb := "Stage"
	if staged {
		title = "Staged"
		verb = "Unstage"
	}
	rowLabel := title + " " + f.Path
	selected := s.selected && s.selectedStaged == staged && s.selectedPath == f.Path

	ui.Row(c.Key("change-row-" + title + "-" + f.Path)).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		b := ui.ButtonBase(c.Key("change-open-" + title + "-" + f.Path)).
			Grow(1).
			MinWidth(0).
			Height(28).
			PaddingStart(6 + changesTreeIndent*float32(depth)).
			PaddingEnd(6).
			Radius(7).
			AlignItems(ui.Center).
			Justify(ui.Start).
			Label(rowLabel).
			AccessSelected(selected).
			FocusRing(false)
		bg := ui.Transparent
		switch {
		case selected:
			bg = p.selected
		case b.Hovered():
			bg = p.hover
		}
		b.Background(b.AnimateColor(colorAnimKey{"bg", p.gen}, bg, ui.Animation{Duration: 110 * time.Millisecond}))
		b.Children(func() {
			ui.Box(c).Width(16).Shrink(0).Center().Children(func() {
				ui.Text(c, string([]byte{f.Status})).FontSize(11).FontWeight(700).TextColor(changeStatusColor(p, f.Status)).SingleLine()
			})
			ui.Text(c, display).FontSize(12.5).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
		b.ContextMenu(func(m *ui.Menu) {
			a.changesFileContextMenu(m, f)
		})
		if b.Clicked() {
			a.selectChange(f, staged)
		}
		// The row's button is what a click focuses, so Space arrives here:
		// it previews the file exactly as the row's Quick Look menu entry
		// does instead of pressing the button again. Folder rows register
		// nothing, so their Space keeps clicking — expanding or collapsing
		// — as it always did.
		if b.Shortcut(0, ui.KeySpace) {
			a.quickLookFileRow(changesFileOpenTarget(a, f))
		}
		a.remoteEditBadge(c, f)

		if !staged {
			if ui.Button(c.Key("discard-"+f.Path), "Discard").Label("Discard "+f.Path).FontSize(11).Padding(2, 6).Disabled(a.session.Busy()).Clicked() {
				a.askDiscardChanges([]git.FileChange{f})
			}
		}
		if ui.Button(c.Key(verb+"-"+f.Path), verb).Label(verb+" "+f.Path).FontSize(11).Padding(2, 6).Disabled(a.session.Busy()).Clicked() {
			if staged {
				paths := []string{f.Path}
				if f.Status == 'R' && f.OrigPath != "" && f.OrigPath != f.Path {
					paths = append(paths, f.OrigPath)
				}
				a.unstageChanges(paths, false)
			} else {
				a.stageChanges([]string{f.Path}, false)
			}
		}
	})
}

// amendGateState is the per-app cache of the Amend checkbox's availability
// during a rebase: the HEAD the availability was last asked and answered for,
// and the answer. Whether the rebase stopped to edit the commit is a file of
// the rebase state — never the stop reason of the status, which a resolved
// and staged conflict reads exactly like an edit stop — so it is read in the
// background, and the checkbox stays disabled until the answer lands. The
// state lives as long as the app; repository switches reset it.
type amendGateState struct {
	repoGen  uint64
	asked    string
	answered string
	allowed  bool
}

// amendCheckboxGate decides whether the Amend checkbox may be offered and,
// when it may not, the one-line reason shown under it. No operation in
// progress always allows; a merge, cherry-pick, revert or am in progress
// never does, because amending would couple the staged resolution into the
// wrong commit. During a rebase the answer comes from the amend file of the
// rebase state, read in the background keyed by HEAD: a conflict stop writes
// none and refuses even after the resolution is staged, an edit stop writes
// the commit it paused on and allows. A read that has not answered yet —
// including one that failed — refuses too: offering amend on a guess is how
// the wrong commit gets rewritten.
func (a *app) amendCheckboxGate(st git.Status) (bool, string) {
	if st.State == "" {
		return true, ""
	}
	if st.State != "rebase" {
		return false, "Amend is unavailable while a " + st.State + " is in progress."
	}
	if st.Head == "" {
		return false, "Amend is unavailable before the first commit."
	}
	gate := featureState(a, func() *amendGateState { return &amendGateState{} })
	if gen := a.session.Generation(); gate.repoGen != gen {
		gate.repoGen = gen
		gate.asked = ""
		gate.answered = ""
		gate.allowed = false
	}
	key := st.Head
	if gate.answered == key {
		if gate.allowed {
			return true, ""
		}
		return false, "Amend is available only when the rebase stopped to edit this commit."
	}
	if gate.asked != key {
		gate.asked = key
		session.Read(a.session, "changes-amend-gate", func(repo *git.Repo) (bool, error) {
			head, err := repo.PathHash("HEAD")
			if err != nil {
				return false, err
			}
			if head != key {
				return false, nil
			}
			return rebaseAmendStopMatches(repo, head)
		}, func(allowedNow bool, err error) {
			// A read of a superseded HEAD answers nothing for the current
			// one, and a failed read is cached as a refusal rather than
			// retried every frame: a repository whose git state cannot be
			// read is exactly where amend must not be offered.
			if err == nil && gate.asked == key {
				gate.answered = key
				gate.allowed = allowedNow
			}
		})
	}
	return false, ""
}

// signKeyButtonMaxWidth caps the signing key button of the commit box: a
// short key caption fits whole, and a longer one — such as a long key file
// name, a long SSH key type, or an unrecognized key string — shows cut in
// the middle rather than pushing the Commit button out of the row.
const signKeyButtonMaxWidth = 300

// signingKeyTooltip is the key button's tooltip: the complete key, which
// the button's caption shortens or cuts in the middle. The empty choice
// signs with the key the repository's git configuration or gpg picks.
func signingKeyTooltip(signKey string) string {
	if signKey == "" {
		return "Signing key: the default key of the git configuration or gpg"
	}
	return "Signing key: " + signKey
}

func (a *app) commitBox(c *ui.Context, st git.Status) {
	p := a.pal
	s := &a.changesView

	ui.Column(c.Key("commit-box")).FillWidth().Padding(10, 12, 12, 12).Gap(8).Background(p.bg).Children(func() {
		messageBox := ui.TextArea(c.Key("commit-message"), &s.message).
			Placeholder("Commit message").
			Label("Commit message").
			Height(86).
			FillWidth().
			Disabled(a.session.Busy())
		if messageBox.Changed() {
			s.messageTouched = true
		}

		prefs := a.commitBoxPrefs()
		amendAllowed, amendReason := a.amendCheckboxGate(st)
		ui.Row(c.Key("commit-actions")).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			// Checkboxes and buttons do not shrink in a row (ButtonBase is
			// Shrink(0)): the left toggle group keeps an 8pt gap between
			// Amend and Sign while growing to push Options and Commit to the
			// right edge, and shrinks when full so the key button and amend
			// HEAD hash yield room before the Commit button ever clips.
			ui.Row(c.Key("commit-toggles")).Grow(1).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				amendBox := ui.Checkbox(c.Key("amend-checkbox"), &s.amend, "Amend").Label("Amend").Disabled(a.session.Busy() || !amendAllowed)
				if amendBox.Changed() {
					a.amendToggled()
				}
				if s.amend && s.amendHead != "" {
					// The hash asks to shrink with the key button when the row
					// fills: the Commit button's width is never negotiable, so
					// the labels that can afford truncation are the ones that
					// give room up.
					ui.Text(c, "HEAD "+shortChangesHash(s.amendHead)).FontSize(11).TextColor(p.faint).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				}
				signBox := ui.Checkbox(c.Key("sign-checkbox"), &s.signCommit, "Sign").Label("Sign Commit").Disabled(a.session.Busy())
				if signBox.Changed() {
					s.signTouched = true
				}
				if s.signCommit {
					keyName := signKeyShortName(s.signKey)
					keyBtn := ui.Button(c.Key("sign-key-button"), "").
						Label("Signing Key").
						Tooltip(signingKeyTooltip(s.signKey)).
						FontSize(11).
						Padding(2, 6).
						Shrink(1).
						MaxWidth(signKeyButtonMaxWidth).
						Disabled(a.session.Busy())
					keyBtn.Children(func() {
						ui.Text(c, keyName).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
					})
					if keyBtn.Clicked() {
						a.openSigningKeyDialog()
					}
				}
			})
			ui.MenuButton(c, "Options", func(m *ui.Menu) {
				a.commitBoxOptionsMenu(m)
			}).Label("Commit Options").FontSize(11).Padding(2, 4).Shrink(0).Disabled(a.session.Busy())
			commitText := "Commit"
			if prefs.PushAfterCommit {
				commitText = "Commit and Push"
			}
			if ui.PrimaryButton(c.Key("commit-button"), commitText).Label(commitText).Tooltip("⌘↩").Shrink(0).Disabled(!a.canCommitChanges()).Clicked() {
				a.commitChanges()
			}
		})

		// The one-shot hook skip says what the next commit will do without
		// blocking anything; a plain commit keeps the row away entirely.
		if s.skipHooks {
			ui.Text(c, "Hooks will not run for this commit.").FontSize(11).TextColor(p.muted).MaxWidth(520)
		}

		// The commit message rules warn without blocking: an empty draft or one
		// inside every limit renders nothing at all, so the box keeps exactly
		// its default layout.
		if warning, severe := commitMessageWarning(s.message, prefs); warning != "" {
			color := p.muted
			if severe {
				color = p.danger
			}
			ui.Row(c.Key("commit-message-warning")).FillWidth().Justify(ui.Start).Role(ui.RoleStatus).Label("Commit Message Warning").Children(func() {
				ui.Text(c, warning).FontSize(11.5).TextColor(color).MaxWidth(520)
			})
		}

		if !amendAllowed && amendReason != "" {
			ui.Text(c, amendReason).FontSize(11).TextColor(p.muted).MaxWidth(520)
		}
		if commitTemplateUnedited(s) {
			ui.Text(c, "Edit the commit template before committing.").FontSize(11).TextColor(p.muted).MaxWidth(520)
		} else if s.templateErr != "" {
			ui.Text(c, "Commit template: "+s.templateErr).FontSize(11).TextColor(p.muted).MaxWidth(520)
		}
		if s.amendErr != "" {
			ui.Text(c, s.amendErr).FontSize(11.5).TextColor(p.danger).MaxWidth(520)
		}
		if err := a.session.ActionErr(); err != nil {
			ui.Text(c, err.Error()).FontSize(11.5).TextColor(p.danger).MaxWidth(520)
		}
		if st.Conflicted() {
			ui.Text(c, "Resolve all conflicts before committing.").FontSize(11.5).TextColor(p.danger).MaxWidth(520)
		}
		if len(st.Staged) == 0 && !s.amend {
			ui.Text(c, "Stage files to commit.").FontSize(11).TextColor(p.faint).SingleLine()
		}
	})
}

// discardConfirmMessage composes the body of the discard confirmation modal.
// Untracked files ('?' and ignored '!') are counted apart from tracked ones
// because discarding deletes them outright instead of reverting content, and
// every number gets correct English singular or plural.
func discardConfirmMessage(targets []git.FileChange) string {
	if len(targets) == 0 {
		return ""
	}
	untracked := 0
	for _, f := range targets {
		if f.Status == '?' || f.Status == '!' {
			untracked++
		}
	}
	tracked := len(targets) - untracked
	noun := func(n int) string {
		if n == 1 {
			return "file"
		}
		return "files"
	}
	switch {
	case tracked > 0 && untracked > 0:
		return fmt.Sprintf("Unstaged changes in %d %s will be lost, and %d untracked %s will be permanently deleted.",
			tracked, noun(tracked), untracked, noun(untracked))
	case untracked > 0:
		return fmt.Sprintf("%d untracked %s will be permanently deleted.", untracked, noun(untracked))
	default:
		return fmt.Sprintf("Unstaged changes in %d %s will be permanently lost.", tracked, noun(tracked))
	}
}

func (a *app) changesDiscardModal(c *ui.Context) {
	p := a.pal
	s := &a.changesView
	if !s.confirmDiscard {
		return
	}
	dismissed, cancelled, confirmed := dialogFrame(c, p, "discard-modal", &s.confirmDiscard, "Discard changes?", 430, func() {
		ui.Text(c, discardConfirmMessage(s.discardTargets)).FontSize(13).TextColor(p.muted).MaxWidth(390)
	},
		dialogAction{key: "discard-cancel", text: "Cancel", label: "Cancel"},
		dialogAction{key: "discard-confirm", text: "Discard", label: "Confirm Discard", destructive: true})
	if cancelled || dismissed {
		a.cancelDiscardChanges()
	}
	if confirmed {
		a.confirmDiscardChanges()
	}
}
