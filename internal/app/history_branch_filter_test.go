package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// installHistoryLogRecorder wraps the open repository's executor in a
// recorder and restores the real one when the test ends. The wrapper
// preserves the optional interfaces the underlying executor carries, so
// working-tree reads keep working.
func installHistoryLogRecorder(t *testing.T, h *testHarness) *commandRecorder {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("no open repository to wrap")
	}
	rec := &commandRecorder{}
	orig := repo.Exec
	repo.Exec = wrapRecordingExecutor(repo.Exec, rec)
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		repo.Exec = orig
	})
	return rec
}

// countHistoryLogs is how many git log invocations the recorder captured.
func countHistoryLogs(rec *commandRecorder) int {
	return rec.countInvocations(func(args []string) bool { return gitSubcommandIs(args, "log") })
}

// lastHistoryLogArgs returns the arguments of the most recent git log
// invocation the recorder captured.
func lastHistoryLogArgs(t *testing.T, rec *commandRecorder) []string {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for i := len(rec.args) - 1; i >= 0; i-- {
		if gitSubcommandIs(rec.args[i], "log") {
			return slices.Clone(rec.args[i])
		}
	}
	t.Fatal("no git log invocation recorded")
	return nil
}

// driveHistoryBranchSelectTo moves the history branch drop-down from its
// current option index to toIdx through the real select control, draining
// the reload the change starts.
func driveHistoryBranchSelectTo(t *testing.T, h *testHarness, fromIdx, toIdx int) {
	t.Helper()
	driveSelect(t, h, "History Branches", fromIdx, toIdx)
	h.drain()
}

// Setting a single-branch filter walks the log again exactly once, from the
// branch's full reference with --ignore-missing; setting the same reference
// again reloads nothing. The loaded snapshot then holds only the commits the
// branch reaches.
func TestHistoryBranchSessionReloadOnce(t *testing.T) {
	repo, featureHash := historyFilterRepo(t, "hb-reload")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	rec := installHistoryLogRecorder(t, h)
	before := countHistoryLogs(rec)

	h.app.session.SetHistoryScope(false, false, "refs/heads/feature")
	h.drain()

	after := countHistoryLogs(rec)
	if after-before != 1 {
		t.Fatalf("setting the branch filter ran %d git log commands, want exactly one reload", after-before)
	}
	args := lastHistoryLogArgs(t, rec)
	if !slices.Contains(args, "refs/heads/feature") {
		t.Fatalf("log args %q miss the branch reference", args)
	}
	if !slices.Contains(args, "--ignore-missing") {
		t.Fatalf("log args %q miss --ignore-missing", args)
	}

	// The snapshot holds exactly what refs/heads/feature reaches: the feature
	// commit and the base, never the main-only work.
	snap := h.app.session.Snapshot()
	if len(snap.Commits) != 2 {
		t.Fatalf("filtered snapshot = %d commits (%q), want exactly the two the branch reaches",
			len(snap.Commits), historySubjects(h))
	}
	if snap.Commits[0].Hash != featureHash {
		t.Fatalf("filtered snapshot tip = %q, want the feature commit %q", snap.Commits[0].Hash, featureHash)
	}
	for _, cm := range snap.Commits {
		if cm.Subject == "main work" {
			t.Fatal("main-only commit in the branch-filtered snapshot")
		}
	}

	// The same reference again is a no-op: no reload at all.
	before = countHistoryLogs(rec)
	h.app.session.SetHistoryScope(false, false, "refs/heads/feature")
	h.drain()
	if got := countHistoryLogs(rec); got != before {
		t.Fatalf("re-setting the same branch ran %d more git log commands, want 0", got-before)
	}
	if h.app.session.HistoryBranch() != "refs/heads/feature" {
		t.Fatalf("session branch filter = %q, want refs/heads/feature", h.app.session.HistoryBranch())
	}
}

// A repository whose settings carry a single-branch filter opens filtered:
// the session reads the full reference back and the first snapshot already
// holds only the commits the branch reaches.
func TestHistoryBranchSessionOpenReads(t *testing.T) {
	repo, featureHash := historyFilterRepo(t, "hb-open")

	// Seed the settings as a previous opening wrote them.
	h := newTestApp(t)
	saved := h.openRepo(repo.StoreRepo())
	h.drain()
	meta, ok := h.store.Get(saved.ID)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	local := meta.Local
	local.HistoryBranch = "refs/heads/feature"
	if err := h.store.UpdateLocal(saved.ID, local); err != nil {
		t.Fatalf("seed the branch filter setting: %v", err)
	}

	// A new app instance over the same store file reopens the repository:
	// the filter applies again.
	h2 := newTestAppAtStore(t, h.store.Path())
	openHistoryPage(t, h2, repo.StoreRepo())
	if got := h2.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("reopened session branch filter = %q, want refs/heads/feature", got)
	}
	if err := h2.app.session.LoadErr(); err != nil {
		t.Fatalf("reopened filtered load failed: %v", err)
	}
	snap := h2.app.session.Snapshot()
	if len(snap.Commits) != 2 || snap.Commits[0].Hash != featureHash {
		t.Fatalf("reopened snapshot = %q, want exactly the two commits the branch reaches", historySubjects(h2))
	}
	if h2.ui.HasText("main work") {
		t.Fatalf("main-only commit visible in the reopened filtered history; texts=%q", h2.ui.Texts())
	}
}

// Choosing All Branches or Current Branch in the drop-down clears the
// single-branch filter, writes the cleared settings, and reloads the history
// exactly once either way — not once per changed setting.
func TestHistoryBranchPickBackReloadsOnce(t *testing.T) {
	repo, _ := historyFilterRepo(t, "hb-pickback")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	// Start with Current Branch on alongside the single-branch filter so
	// picking All Branches clears both fields together in one reload.
	h.app.session.SetHistoryScope(true, false, "refs/heads/feature")
	h.drain()
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "feature" {
		t.Fatalf("setup: branch select access = %+v (found=%v), want value feature", sel, ok)
	}
	rec := installHistoryLogRecorder(t, h)

	// All Branches (option 0, the branch's own entry at index 2): the filter
	// clears and exactly one reload walks every ref again.
	before := countHistoryLogs(rec)
	driveHistoryBranchSelectTo(t, h, 2, 0)
	if got := countHistoryLogs(rec) - before; got != 1 {
		t.Fatalf("picking All Branches ran %d git log commands, want exactly one reload", got)
	}
	if got := h.app.session.HistoryBranch(); got != "" {
		t.Fatalf("branch filter after All Branches = %q, want cleared", got)
	}
	if h.app.session.HistoryCurrentBranch() {
		t.Fatal("All Branches left the current-branch scope on")
	}
	if !h.ui.HasText("main work") {
		t.Fatalf("main commit missing after All Branches; texts=%q", h.ui.Texts())
	}
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != "" || meta.Local.HistoryCurrentBranch {
		t.Fatalf("stored filters after All Branches = %+v, want branch and current cleared", meta.Local)
	}

	// Filter again with Current Branch off, then pick Current Branch: one
	// reload, walking HEAD.
	h.app.session.SetHistoryScope(false, false, "refs/heads/feature")
	h.drain()
	before = countHistoryLogs(rec)
	driveHistoryBranchSelectTo(t, h, 2, 1)
	if got := countHistoryLogs(rec) - before; got != 1 {
		t.Fatalf("picking Current Branch ran %d git log commands, want exactly one reload", got)
	}
	if got := h.app.session.HistoryBranch(); got != "" {
		t.Fatalf("branch filter after Current Branch = %q, want cleared", got)
	}
	if !h.app.session.HistoryCurrentBranch() {
		t.Fatal("the current-branch scope did not turn on")
	}
	args := lastHistoryLogArgs(t, rec)
	if !slices.Contains(args, "HEAD") {
		t.Fatalf("log args %q miss HEAD after picking Current Branch", args)
	}
	if slices.Contains(args, "refs/heads/feature") {
		t.Fatalf("log args %q still walk the cleared branch", args)
	}
	if h.ui.HasText("feature only work") {
		t.Fatalf("feature commit visible under Current Branch; texts=%q", h.ui.Texts())
	}
	meta, ok = h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != "" || !meta.Local.HistoryCurrentBranch {
		t.Fatalf("stored filters after Current Branch = %+v, want branch cleared and current on", meta.Local)
	}
}

// The single-branch filter composes with First Parent: the walk passes both
// --first-parent and the branch's reference with --ignore-missing.
func TestHistoryBranchFirstParentComposes(t *testing.T) {
	repo := newGitRepo(t, "hb-firstparent")
	repo.CommitFile("base.txt", "base\n", "base commit")
	repo.CreateBranch("feature")
	repo.Checkout("feature")
	repo.CommitFile("feat.txt", "feat\n", "feature only work")
	repo.Checkout("main")
	repo.CommitFile("main.txt", "main\n", "main work")
	repo.Git("merge", "--no-ff", "-m", "merge feature into main", "feature")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.app.session.SetHistoryScope(false, false, "refs/heads/feature")
	h.drain()
	rec := installHistoryLogRecorder(t, h)
	before := countHistoryLogs(rec)

	if err := h.ui.Click("First Parent Only"); err != nil {
		t.Fatalf("click First Parent Only: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if got := countHistoryLogs(rec) - before; got != 1 {
		t.Fatalf("ticking First Parent under the branch filter ran %d git log commands, want exactly one reload", got)
	}
	args := lastHistoryLogArgs(t, rec)
	if !slices.Contains(args, "--first-parent") {
		t.Fatalf("log args %q miss --first-parent", args)
	}
	if !slices.Contains(args, "refs/heads/feature") {
		t.Fatalf("log args %q miss the branch reference", args)
	}
	if !slices.Contains(args, "--ignore-missing") {
		t.Fatalf("log args %q miss --ignore-missing", args)
	}
	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("ticking First Parent moved the branch filter: %q", got)
	}
}

// Renaming the filtered branch away outside the app leaves the reference
// dangling: the reload reads no commits instead of failing — never a load
// error — and the empty state names the branch, explains it, and carries
// the way back. The filter is never cleared on its own; Show All Branches
// clears it, keeps First Parent, and writes the cleared settings.
func TestHistoryBranchMissingEmptyState(t *testing.T) {
	repo, _ := historyFilterRepo(t, "hb-missing")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.app.session.SetHistoryScope(false, false, "refs/heads/feature")
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("setup: filtered load failed: %v", err)
	}
	if err := h.ui.Click("First Parent Only"); err != nil {
		t.Fatalf("click First Parent Only: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	// The branch is renamed away outside the app; the filter now dangles.
	repo.Git("branch", "-m", "feature", "renamed-feature")
	h.app.session.Reload()
	h.drain()

	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("load of the dangling branch filter failed: %v", err)
	}
	if h.ui.HasText("Failed to load repository snapshot") {
		t.Fatalf("load failure shown for the dangling filter; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("No commits on 'feature'") {
		t.Fatalf("missing the branch empty state title; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("The branch no longer exists or has no commits.") {
		t.Fatalf("missing the branch empty state explanation; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("No commits on the current branch") {
		t.Fatalf("the current-branch empty copy shows for a branch filter; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("0 commits") {
		t.Fatalf("the header is drawn without commits; texts=%q", h.ui.Texts())
	}
	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("the filter was cleared on its own: %q", got)
	}
	if !h.ui.HasText("Show All Branches") {
		t.Fatalf("the way back is missing; texts=%q", h.ui.Texts())
	}

	// Reopening the repository while the filtered branch is gone lands on
	// the same named empty state — never a load error, never falling back
	// to HEAD.
	h2 := newTestAppAtStore(t, h.store.Path())
	openHistoryPage(t, h2, repo.StoreRepo())
	if err := h2.app.session.LoadErr(); err != nil {
		t.Fatalf("reopened load of the missing branch filter failed: %v", err)
	}
	if len(h2.app.session.Snapshot().Commits) != 0 {
		t.Fatalf("reopened missing branch filter = %d commits (%q), want 0",
			len(h2.app.session.Snapshot().Commits), historySubjects(h2))
	}
	if h2.ui.HasText("main work") {
		t.Fatalf("reopened missing branch fell back to HEAD; texts=%q", h2.ui.Texts())
	}
	if !h2.ui.HasText("No commits on 'feature'") {
		t.Fatalf("reopened missing branch lacks the empty state title; texts=%q", h2.ui.Texts())
	}
	if !h2.ui.HasText("The branch no longer exists or has no commits.") {
		t.Fatalf("reopened missing branch lacks the empty state explanation; texts=%q", h2.ui.Texts())
	}

	// Show All Branches clears the filter in one reload and keeps First Parent.
	rec := installHistoryLogRecorder(t, h)
	before := countHistoryLogs(rec)
	if err := h.ui.Click("Show All Branches"); err != nil {
		t.Fatalf("click Show All Branches: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if got := countHistoryLogs(rec) - before; got != 1 {
		t.Fatalf("clicking Show All Branches ran %d git log commands, want exactly one reload", got)
	}
	if got := h.app.session.HistoryBranch(); got != "" {
		t.Fatalf("branch filter after Show All Branches = %q, want cleared", got)
	}
	if !h.app.session.HistoryFirstParent() {
		t.Fatal("First Parent did not survive clearing the branch filter")
	}
	if !h.ui.HasText("main work") {
		t.Fatalf("main commits missing after Show All Branches; texts=%q", h.ui.Texts())
	}
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if meta.Local.HistoryBranch != "" {
		t.Fatalf("stored branch filter after Show All Branches = %q, want cleared", meta.Local.HistoryBranch)
	}
}

// With the current-branch scope on, picking a branch still walks the branch:
// the single-branch filter takes precedence — the log walks its reference,
// never HEAD — and the drop-down shows the branch's short name.
func TestHistoryBranchTakesPrecedenceOverCurrentBranch(t *testing.T) {
	repo, _ := historyFilterRepo(t, "hb-precedence")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Current Branch first, then the branch filter through the sidebar row.
	driveHistoryBranchSelectTo(t, h, 0, 1)
	if !h.app.session.HistoryCurrentBranch() {
		t.Fatal("setup: the current-branch scope never turned on")
	}
	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Show Only 'feature' in History"); err != nil {
		t.Fatalf("choose Show Only in History: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if got := h.app.session.HistoryBranch(); got != "refs/heads/feature" {
		t.Fatalf("session branch filter = %q, want refs/heads/feature", got)
	}
	if len(h.app.session.Snapshot().Commits) != 2 {
		t.Fatalf("filtered snapshot = %d commits (%q), want exactly the two the branch reaches",
			len(h.app.session.Snapshot().Commits), historySubjects(h))
	}
	if h.ui.HasText("main work") {
		t.Fatalf("main-only commit visible although the branch filter must win over Current Branch; texts=%q", h.ui.Texts())
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "feature" {
		t.Fatalf("branch select access = %+v (found=%v), want value feature", sel, ok)
	}

	rec := installHistoryLogRecorder(t, h)
	h.app.session.Reload()
	h.drain()
	args := lastHistoryLogArgs(t, rec)
	if !slices.Contains(args, "refs/heads/feature") {
		t.Fatalf("log args %q miss the branch reference while Current Branch is on", args)
	}
	if slices.Contains(args, "HEAD") {
		t.Fatalf("log args %q walk HEAD although the branch filter must win", args)
	}
}
