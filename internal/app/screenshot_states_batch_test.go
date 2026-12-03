package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The setup functions of the third batch of screenshot scenes: the New
// Repository dialog, the line-action bar of a hovered diff hunk, the
// filtered History, the commit search results, the File History and Blame
// modes of the file inspector, the non-interactive Rebase dialog, the batch
// branch deletion confirmation, and the Edit Remote dialog. Every input
// that could move a pixel between machines or runs is pinned: commits carry
// fixed authors and timestamps, and the paths and URLs that reach the
// capture are fixture strings rather than directories of the machine.

// screenshotBatchDetCommitAs commits relPath with content at commitTime
// under the given identity, so a fixture can show several authors without
// losing the frozen timestamps detCommitFile pins.
func screenshotBatchDetCommitAs(t *testing.T, r *gitRepoFixture, commitTime time.Time, authorName, authorEmail, relPath, content, message string) string {
	t.Helper()
	r.WriteFile(relPath, content)
	r.Git("add", "--", relPath)
	r.gitAt(commitTime, "-c", "user.name="+authorName, "-c", "user.email="+authorEmail, "commit", "-q", "-m", message)
	return strings.TrimSpace(r.Git("rev-parse", "HEAD"))
}

// setupScreenshotBatchNewRepoDialog captures the New Repository dialog of
// the repository switcher: the location segments, the parent folder and
// name filled with fixture directory names that exist on no machine, and
// the initial branch at its main default.
func setupScreenshotBatchNewRepoDialog(t *testing.T) *testHarness {
	t.Helper()
	h := newSnapshotApp(t)
	closeSync(t, h)
	openNewRepoDialog(t, h)
	replaceField(t, h, "Parent Folder", "/Users/ada/Projects")
	replaceField(t, h, "Name", "garden")
	if !h.ui.HasText("Initial Branch") {
		t.Fatalf("new-repo-dialog state missing the branch field; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotBatchDiffHunkBar captures the diff of a modified file on
// the Changes page with the pointer resting on one line of the second hunk:
// the change under it shows the floating action bar with its Stage Hunk
// button, the hunk's deletion and insertion on their tinted rows.
func setupScreenshotBatchDiffHunkBar(t *testing.T) *testHarness {
	t.Helper()
	repo := newDetGitRepo(t, "hunk-bar-fixture")
	base := linesText("one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen")
	edited := linesText("one", "two", "THREE", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "TWELVE", "thirteen", "fourteen")
	detCommitFile(t, repo, screenshotFixtureTime, "a.txt", base, "Add numbered lines")
	repo.WriteFile("a.txt", edited)

	h := newSnapshotApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "Unstaged a.txt")
	h.drain()
	hoverDiffLine(t, h, ui.RoleInsertion, "TWELVE", true)
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Stage Hunk"); !ok {
		t.Fatalf("diff-hunk-bar state missing the Stage Hunk action bar; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotBatchHistoryFilter captures the History page with the
// branch scope switched to Current Branch through the real select control:
// the toolbar shows the filter in effect above the filtered commit list,
// which keeps only the commits HEAD reaches.
func setupScreenshotBatchHistoryFilter(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "History")
	h.drain()
	// The fixture's experiment commit is unreachable from main's HEAD, so
	// the Current Branch scope visibly narrows the list.
	if !h.ui.HasText("Try experiment") {
		t.Fatalf("history-filter setup: the unfiltered list lost the experiment commit; texts=%q", h.ui.Texts())
	}
	driveHistoryBranchSelect(t, h, 1)
	if h.ui.HasText("Try experiment") {
		t.Fatalf("history-filter state still shows the filtered-out commit; texts=%q", h.ui.Texts())
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "Current Branch" {
		v := ""
		if ok {
			v = sel.Value
		}
		t.Fatalf("history-filter state branch select = %q (found=%v), want Current Branch", v, ok)
	}
	return h
}

// setupScreenshotBatchSearchResults captures the commit search over the
// rich repository: the query field holding the submitted word, the result
// count, and the result rows of the commits whose messages match — the
// first one selected with its detail beside the list.
func setupScreenshotBatchSearchResults(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	h := newSnapshotApp(t)
	h.openRepo(r.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "History")
	h.drain()
	openSearchView(t, h)
	submitSearchQuery(t, h, "greeting")
	st := searchState(h)
	if st.err != nil {
		t.Fatalf("search-results state search error: %v", st.err)
	}
	if len(st.results) != 3 {
		t.Fatalf("search-results state results = %q, want the three greeting commits", searchResultSubjects(st))
	}
	if !h.ui.HasText("3 results") {
		t.Fatalf("search-results state missing the result count; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotBatchFileHistory captures the File History mode of the
// file inspector for a renamed file: the list rows follow the file across
// its rename, so the pre-rename commits show under the newest row, the
// newest one selected with the rename's diff below.
func setupScreenshotBatchFileHistory(t *testing.T) *testHarness {
	t.Helper()
	repo := newDetGitRepo(t, "rename-fixture")
	base := screenshotFixtureTime
	first := detCommitFile(t, repo, base, "old.txt", "l1\nl2\n", "create old")
	detCommitFile(t, repo, base.Add(time.Hour), "old.txt", "l1\nl2\nl3\n", "extend old")
	repo.gitAt(base.Add(2*time.Hour), "mv", "old.txt", "new.txt")
	repo.gitAt(base.Add(2*time.Hour), "commit", "-q", "-m", "rename to new")
	rename := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.WriteFile("new.txt", "l1\nl2\nl3\nuncommitted\n")

	h := newSnapshotApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	mustSnapshotClick(t, h, "Unstaged new.txt")
	h.drain()
	chooseFileMenuItem(t, h, "Unstaged new.txt", "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || st.path != "new.txt" {
		t.Fatalf("file-history state inspector open=%v path=%q, want the history of new.txt", st.open, st.path)
	}
	var subjects []string
	for _, cm := range st.histCommits {
		subjects = append(subjects, cm.Subject)
	}
	if strings.Join(subjects, ",") != "rename to new,extend old,create old" {
		t.Fatalf("file-history state subjects = %q, want the walk across the rename", subjects)
	}
	if len(st.histCommits) == 0 || st.histCommits[0].Hash != rename || st.histCommits[len(st.histCommits)-1].Hash != first {
		t.Fatalf("file-history state endpoints = %+v, want the rename commit first and create old last", st.histCommits)
	}
	return h
}

// setupScreenshotBatchBlameView captures the Blame mode of the file
// inspector over a file three commits — two of them by a second author —
// shaped: the commit cells of the run-first lines carry subject, fixed date
// and author beside the line text, and the chosen line's commit fills the
// bottom bar.
func setupScreenshotBatchBlameView(t *testing.T) *testHarness {
	t.Helper()
	repo := newDetGitRepo(t, "blame-fixture")
	base := screenshotFixtureTime
	var b strings.Builder
	for _, l := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta"} {
		b.WriteString(l + "\n")
	}
	content := b.String()
	detCommitFile(t, repo, base, "code.txt", content, "create code")
	withDelta := strings.Replace(content, "delta\n", "delta refined\n", 1)
	screenshotBatchDetCommitAs(t, repo, base.Add(time.Hour), "Grace Hopper", "grace@branchline.test", "code.txt", withDelta, "refine delta")
	withAlpha := strings.Replace(withDelta, "alpha\n", "alpha rewritten\n", 1)
	screenshotBatchDetCommitAs(t, repo, base.Add(2*time.Hour), "Grace Hopper", "grace@branchline.test", "code.txt", withAlpha, "rewrite alpha")
	repo.WriteFile("code.txt", withAlpha+"uncommitted\n")

	h := newSnapshotApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	chooseFileMenuItem(t, h, "Unstaged code.txt", "Blame…")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || st.mode != inspectorModeBlame {
		t.Fatalf("blame-view state mode = %d (open=%v), want blame", st.mode, st.open)
	}
	if len(st.blameLines) != 8 {
		t.Fatalf("blame-view state lines = %d, want the 8 of HEAD", len(st.blameLines))
	}
	if err := h.ui.Click("Blame Line 4"); err != nil {
		t.Fatalf("click Blame Line 4: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if st.blameSel != 3 {
		t.Fatalf("blame-view state selection = %d, want line 4", st.blameSel)
	}
	if st.blameLines[3].Subject != "refine delta" {
		t.Fatalf("blame-view state line 4 belongs to %q, want refine delta", st.blameLines[3].Subject)
	}
	if !h.ui.HasText("Grace Hopper") {
		t.Fatalf("blame-view state missing the second author; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotBatchRebaseDialog captures the non-interactive Rebase
// dialog opened from the sidebar branch row: the branch to replay, its new
// base, the stash checkbox, and the clean-rebase prediction after the
// pre-flight inspection settled.
func setupScreenshotBatchRebaseDialog(t *testing.T) *testHarness {
	t.Helper()
	repo := newDetGitRepo(t, "rebase-fixture")
	base := screenshotFixtureTime
	detCommitFile(t, repo, base, "base.txt", "base\n", "base commit")
	repo.gitAt(base.Add(time.Hour), "branch", "feature")
	detCommitFile(t, repo, base.Add(2*time.Hour), "main.txt", "main work\n", "main work")
	repo.gitAt(base.Add(3*time.Hour), "checkout", "-q", "feature")
	detCommitFile(t, repo, base.Add(4*time.Hour), "feature.txt", "feature work\n", "feature work")

	h := newSnapshotApp(t)
	closeSync(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if got := h.app.session.Snapshot().Status.Branch; got != "feature" {
		t.Fatalf("rebase-dialog setup: checked-out branch = %q, want feature", got)
	}
	openRebaseDialogFromBranch(t, h, "main")
	drainRebaseInspection(t, h)
	if !h.ui.HasText("Rebase can be done without conflicts") {
		t.Fatalf("rebase-dialog state missing the clean prediction; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotBatchBatchDeleteBranches captures the Delete Branches
// confirmation of a two-branch sidebar selection: both rows checked with
// their names, the warning about commits leaving the log, and the
// destructive confirmation button.
func setupScreenshotBatchBatchDeleteBranches(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	h := newSnapshotApp(t)
	closeSync(t, h)
	h.openRepo(r.StoreRepo())
	h.drain()
	clickBranchRow(t, h, "feature")
	cmdClickBranchRow(t, h, "experiment")
	wantPicked(t, h, "experiment", "feature")

	if err := h.ui.RightClick("feature"); err != nil {
		t.Fatalf("right-click selected row feature: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Delete 2 Branches…"); err != nil {
		t.Fatalf("choose Delete 2 Branches: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !h.ui.HasText("Commits only these branches have are lost from the log.") {
		t.Fatalf("batch-delete-branches state missing its warning; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Delete Branches"); !ok {
		t.Fatalf("batch-delete-branches state missing the confirmation button; texts=%q", h.ui.Texts())
	}
	return h
}

// setupScreenshotBatchRemoteManageDialog captures the Edit Remote dialog of
// the fixture origin: the name and URL fields prefilled, the URL a fixture
// address that exists nowhere, so nothing of the machine enters the frame.
func setupScreenshotBatchRemoteManageDialog(t *testing.T) *testHarness {
	t.Helper()
	r, _ := buildRichRepo(t, "branchline")
	r.Git("remote", "set-url", "origin", "https://example.invalid/team/project.git")
	h := newSnapshotApp(t)
	closeSync(t, h)
	h.openRepo(r.StoreRepo())
	h.drain()
	if err := h.ui.RightClick("origin"); err != nil {
		t.Fatalf("right-click remote row origin: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Edit 'origin'…"); err != nil {
		t.Fatalf("choose Edit 'origin'…: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !h.ui.HasText("Edit Remote") {
		t.Fatalf("remote-manage-dialog state missing its title; texts=%q", h.ui.Texts())
	}
	if fld, ok := h.ui.AccessByRole(ui.RoleTextField, "URL"); !ok || fld.Value != "https://example.invalid/team/project.git" {
		v := ""
		if ok {
			v = fld.Value
		}
		t.Fatalf("remote-manage-dialog URL prefill = %q (found=%v), want the fixture URL", v, ok)
	}
	return h
}
