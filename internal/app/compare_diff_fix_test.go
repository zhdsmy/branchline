package app

// Regression tests of three compare and diff fixes: the file list renders a
// path git reports twice (deleted among the tracked changes, untracked on
// disk) without crashing, a type change shows both halves of its diff, and
// repositories keep working in either object format.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// fileRowsNamed returns the access entries of the file rows named, in
// reading order: the order the rows render in, which a duplicated label
// cannot otherwise tell apart.
func fileRowsNamed(h *testHarness, name string) []ui.AccessInfo {
	var rows []ui.AccessInfo
	for _, a := range h.ui.AccessAll() {
		if a.Role == ui.RoleListItem && a.Name == name {
			rows = append(rows, a)
		}
	}
	return rows
}

// clickAccessRow clicks the center of the row's visible box, as a click on
// the row itself would.
func clickAccessRow(t *testing.T, h *testHarness, row ui.AccessInfo) {
	t.Helper()
	if row.Bounds.W <= 0 || row.Bounds.H <= 0 {
		t.Fatalf("row %q has no visible bounds %+v", row.Name, row.Bounds)
	}
	h.ui.ClickAt(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
	h.ui.Frame()
}

// The commit-to-working-tree comparison lists a file removed from the index
// but present on disk twice — once deleted among the tracked changes, once
// untracked — as git status reports it twice. Both rows render and neither
// crashes the app, and choosing the second row opens that row's own diff:
// the untracked content on disk, not the deletion of the row above it.
func TestCompareDiffFixDuplicateRowsRenderBoth(t *testing.T) {
	// A regression here panics the frame; recovered so the panic fails this
	// test instead of crashing the whole test binary.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("rendering the comparison panicked: %v", r)
		}
	}()
	repo, f := newCompareRepo(t, "cdf-duprows")
	// alpha.txt is tracked in c3; remove it from the index and recreate it
	// with different content, untracked — git reports it as deleted and as
	// untracked at once.
	repo.Git("rm", "-q", "--cached", "alpha.txt")
	repo.WriteFile("alpha.txt", "alpha v1\nrecreated untracked\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historyCompareLocal {
		t.Fatalf("mode = %d, want historyCompareLocal", hv.mode)
	}
	var hasDeleted, hasUntracked bool
	for _, fl := range hv.compareLocal.files {
		if fl.Path != "alpha.txt" {
			continue
		}
		switch fl.Status {
		case 'D':
			hasDeleted = true
		case '?':
			hasUntracked = true
		}
	}
	if !hasDeleted || !hasUntracked {
		t.Fatalf("compare-local files = %q, want alpha.txt present as both D and ?", compareFileLines(hv.compareLocal.files))
	}

	// Both rows render under the same label, in the list's order.
	rows := fileRowsNamed(h, "File alpha.txt")
	if len(rows) != 2 {
		t.Fatalf("file rows labeled %q = %d, want 2 (the deleted and the untracked row)", "File alpha.txt", len(rows))
	}

	// The first row is the tracked side: the deletion of the file c3 had.
	// Auto-selected when the comparison opened, it shows the removal of
	// alpha.txt's content.
	hv = &h.app.historyView
	if hv.compareLocal.fileSel != 0 || hv.compareLocal.files[0].Status != 'D' {
		t.Fatalf("initial selection = row %d of %+v, want the deleted row first", hv.compareLocal.fileSel, hv.compareLocal.files[0])
	}
	if !rows[0].Selected {
		t.Fatalf("first alpha.txt row access = %+v, want Selected=true", rows[0])
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); !slices.Contains(del, "alpha v1") {
		t.Fatalf("first row's diff deletions = %q, want the content of alpha.txt in the commit", del)
	}

	// Clicking the second row opens its own diff: the untracked file on
	// disk read as new, with nothing deleted.
	clickAccessRow(t, h, rows[1])
	h.drain()
	hv = &h.app.historyView
	if hv.compareLocal.fileSel != 1 {
		t.Fatalf("fileSel after clicking the second row = %d, want 1", hv.compareLocal.fileSel)
	}
	if hv.diff.req.File.Status != '?' {
		t.Fatalf("second row's diff request status = %q, want the untracked row's '?'", string(hv.diff.req.File.Status))
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "recreated untracked") {
		t.Fatalf("second row's diff insertions = %q, want the untracked content on disk", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("second row's diff deletions = %q, want none: the untracked file is all new", del)
	}
}

// A file row keeps its selection when the file's status letter changes
// under it: the working tree re-read lists the same file deleted where it
// was modified, the list refreshes, and the selection still rests on the
// file's row, its diff now the deletion.
func TestCompareDiffFixSelectionSurvivesStatusChange(t *testing.T) {
	repo, f := newCompareRepo(t, "cdf-selkeep")
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historyCompareLocal {
		t.Fatalf("setup: mode = %d, want historyCompareLocal", hv.mode)
	}
	if len(hv.compareLocal.files) == 0 || hv.compareLocal.files[0].Path != "alpha.txt" || hv.compareLocal.files[0].Status != 'M' {
		t.Fatalf("setup files = %q, want alpha.txt modified first", compareFileLines(hv.compareLocal.files))
	}
	if hv.compareLocal.fileSel != 0 {
		t.Fatalf("setup fileSel = %d, want alpha.txt selected", hv.compareLocal.fileSel)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("setup diff insertions = %q, want the worktree line", ins)
	}

	// The file is deleted on disk: its letter changes M to D. A snapshot
	// reload refreshes the comparison, as the automatic refresh does.
	if err := os.Remove(filepath.Join(repo.Path(), "alpha.txt")); err != nil {
		t.Fatal(err)
	}
	h.app.session.Reload()
	h.drain()
	h.drain()

	hv = &h.app.historyView
	if len(hv.compareLocal.files) == 0 || hv.compareLocal.files[0].Path != "alpha.txt" || hv.compareLocal.files[0].Status != 'D' {
		t.Fatalf("files after refresh = %q, want alpha.txt deleted first", compareFileLines(hv.compareLocal.files))
	}
	if hv.compareLocal.fileSel != 0 {
		t.Fatalf("fileSel after the status change = %d, want the selection still on alpha.txt's row", hv.compareLocal.fileSel)
	}
	rows := fileRowsNamed(h, "File alpha.txt")
	if len(rows) != 1 || !rows[0].Selected {
		t.Fatalf("alpha.txt rows after refresh = %+v, want one row, selected", rows)
	}
	if hv.diff.err != nil {
		t.Fatalf("diff error after refresh: %v", hv.diff.err)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); !slices.Contains(del, "alpha v1") {
		t.Fatalf("diff deletions after the status change = %q, want the deletion of alpha.txt's content", del)
	}
}

// typechangeFixture builds the two commits of one direction of a type
// change: c1 has alpha.txt as a plain file (toLink false) or a symlink
// (toLink true), c2 turns it into the other kind. It returns the deleted
// line and the added line of the change.
func typechangeFixture(t *testing.T, name string, toLink bool) (*gitRepoFixture, compareFixtureLite) {
	t.Helper()
	repo := newGitRepo(t, name)
	var f compareFixtureLite
	f.deleted, f.added = "plain text", "target.txt"
	if !toLink {
		f.deleted, f.added = "target.txt", "plain text"
	}
	if toLink {
		repo.WriteFile("alpha.txt", "plain text\n")
	} else {
		if err := os.Symlink("target.txt", filepath.Join(repo.Path(), "alpha.txt")); err != nil {
			t.Fatal(err)
		}
	}
	repo.Git("add", "alpha.txt")
	repo.Git("commit", "-m", "seed file")
	f.c1 = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Git("rm", "-q", "alpha.txt")
	if toLink {
		if err := os.Symlink("target.txt", filepath.Join(repo.Path(), "alpha.txt")); err != nil {
			t.Fatal(err)
		}
	} else {
		repo.WriteFile("alpha.txt", "plain text\n")
	}
	repo.Git("add", "alpha.txt")
	repo.Git("commit", "-m", "type change")
	f.c2 = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	// The fixture is one type-change row whose own patch carries both the
	// deletion and the creation half.
	if got := strings.TrimSpace(repo.Git("diff", "-M", "--name-status", f.c1, f.c2)); got != "T\talpha.txt" {
		t.Fatalf("fixture name-status = %q, want a single T row for alpha.txt", got)
	}
	raw := repo.Git("diff", "-M", f.c1, f.c2, "--", "alpha.txt")
	if !strings.Contains(raw, "+"+f.added) || !strings.Contains(raw, "-"+f.deleted) {
		t.Fatalf("fixture patch misses a half (added %q, deleted %q): %q", f.added, f.deleted, raw)
	}
	return repo, f
}

type compareFixtureLite struct {
	c1, c2         string
	deleted, added string
}

// assertTypechangeDiff verifies the diff panel shows both halves of the
// type change: the content the file had, deleted, and what it became,
// added.
func assertTypechangeDiff(t *testing.T, h *testHarness, f compareFixtureLite) {
	t.Helper()
	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	del := diffAccessLines(h.ui, ui.RoleDeletion)
	if !slices.Contains(ins, f.added) {
		t.Fatalf("typechange diff insertions = %q, want %q: what the file became must show, not only its deletion", ins, f.added)
	}
	if !slices.Contains(del, f.deleted) {
		t.Fatalf("typechange diff deletions = %q, want %q: the content the file had must show", del, f.deleted)
	}
}

// Comparing the two commits of a file-turned-symlink change shows both
// halves of alpha.txt's diff: the deletion of its content and the creation
// of the symlink, target line included.
func TestCompareDiffFixTypechangeCompareFileToSymlink(t *testing.T) {
	repo, f := typechangeFixture(t, "cdf-tc-cmp-f2l", true)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c2, "type change", f.c1, "seed file")

	hv := &h.app.historyView
	if hv.mode != historyCompare {
		t.Fatalf("mode = %d, want historyCompare", hv.mode)
	}
	if len(hv.compare.files) != 1 || hv.compare.files[0].Path != "alpha.txt" || hv.compare.files[0].Status != 'T' {
		t.Fatalf("compare files = %q, want the single typechange row of alpha.txt", compareFileLines(hv.compare.files))
	}
	if hv.diff.err != nil {
		t.Fatalf("typechange diff error: %v", hv.diff.err)
	}
	assertTypechangeDiff(t, h, f)

	// The merged patch reads the deletion first and the creation second:
	// its hunks take the old file's content out and put the symlink's
	// target in, in the order git printed the sections.
	repo2 := session.DefaultOpenGitRepo(repo.StoreRepo())
	res, err := readDiffPatch(repo2, diffview.RangeFileRequest(git.Commit{Hash: f.c1}, git.Commit{Hash: f.c2}, git.FileChange{Path: "alpha.txt", Status: 'T'}), defaultMaxDiffBytes)
	if err != nil {
		t.Fatalf("readDiffPatch: %v", err)
	}
	if len(res.patch.Hunks) != 2 {
		t.Fatalf("merged patch hunks = %d, want the 2 of both sections: %+v", len(res.patch.Hunks), res.patch)
	}
	first, second := res.patch.Hunks[0], res.patch.Hunks[1]
	if len(first.Lines) != 1 || first.Lines[0] != "-"+f.deleted {
		t.Fatalf("first hunk lines = %q, want the deletion of %q first", first.Lines, f.deleted)
	}
	if len(second.Lines) != 2 || second.Lines[0] != "+"+f.added {
		t.Fatalf("second hunk lines = %q, want the addition of %q second", second.Lines, f.added)
	}
	t.Logf("merged typechange patch: old %q mode %s, new %q mode %s, hunks -%d,%d/+%d,%d then -%d,%d/+%d,%d",
		res.patch.OldName, res.patch.OldMode, res.patch.NewName, res.patch.NewMode,
		first.OldStart, first.OldLines, first.NewStart, first.NewLines,
		second.OldStart, second.OldLines, second.NewStart, second.NewLines)
}

// Comparing the two commits of a symlink-turned-file change shows both
// halves of alpha.txt's diff: the deletion of the symlink and the creation
// of the file's content.
func TestCompareDiffFixTypechangeCompareSymlinkToFile(t *testing.T) {
	repo, f := typechangeFixture(t, "cdf-tc-cmp-l2f", false)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c2, "type change", f.c1, "seed file")

	hv := &h.app.historyView
	if hv.mode != historyCompare {
		t.Fatalf("mode = %d, want historyCompare", hv.mode)
	}
	assertTypechangeDiff(t, h, f)
}

// The commit detail of the file-turned-symlink commit shows both halves of
// the type change, as the comparison does.
func TestCompareDiffFixTypechangeHistoryFileToSymlink(t *testing.T) {
	repo, f := typechangeFixture(t, "cdf-tc-hist-f2l", true)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, f.c2, "type change")
	h.drain()

	hv := &h.app.historyView
	if len(hv.files) != 1 || hv.files[0].Path != "alpha.txt" || hv.files[0].Status != 'T' {
		t.Fatalf("commit files = %q, want the single typechange row of alpha.txt", compareFileLines(hv.files))
	}
	if hv.diff.err != nil {
		t.Fatalf("typechange diff error: %v", hv.diff.err)
	}
	assertTypechangeDiff(t, h, f)
}

// The commit detail of the symlink-turned-file commit shows both halves of
// the type change, as the comparison does.
func TestCompareDiffFixTypechangeHistorySymlinkToFile(t *testing.T) {
	repo, f := typechangeFixture(t, "cdf-tc-hist-l2f", false)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, f.c2, "type change")
	h.drain()

	assertTypechangeDiff(t, h, f)
}

// Over a real loopback SSH connection the type change renders as it does
// locally: both the deletion of the file's content and the creation of the
// symlink show in the commit's diff on the server.
func TestCompareDiffFixTypechangeLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.RunShell(t, "set -eu; cd "+git.ShellQuote(repo.Path)+`
printf 'plain text\n' > alpha.txt
git add alpha.txt
git commit -q -m 'seed file'
git rm -q alpha.txt
ln -s target.txt alpha.txt
git add alpha.txt
git commit -q -m 'type change'
`)

	h := newTestApp(t, repo)
	openSSHRepoInApp(t, h, repo)
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()

	head := srv.RunGit(t, repo.Path, "rev-parse", "HEAD")
	clickCommitRow(t, h, head, "type change")
	h.drain()

	hv := &h.app.historyView
	if len(hv.files) != 1 || hv.files[0].Path != "alpha.txt" || hv.files[0].Status != 'T' {
		t.Fatalf("SSH commit files = %q, want the single typechange row of alpha.txt", compareFileLines(hv.files))
	}
	if hv.diff.err != nil {
		t.Fatalf("SSH typechange diff error: %v", hv.diff.err)
	}
	assertTypechangeDiff(t, h, compareFixtureLite{deleted: "plain text", added: "target.txt"})
}

// countLines counts the occurrences of exact in lines.
func countLines(lines []string, exact string) int {
	n := 0
	for _, l := range lines {
		if l == exact {
			n++
		}
	}
	return n
}

// assertTypechangeEachOnce verifies the merged typechange diff renders
// both halves exactly once in the display mode under test: the deletion
// of what the file was, the addition of what it became, and neither
// duplicated nor missing, however the merged patch's hunks number their
// lines — the creation's old side restarting at -0,0 behind the
// deletion's -1,1.
func assertTypechangeEachOnce(t *testing.T, h *testHarness, f compareFixtureLite, mode string) {
	t.Helper()
	if hv := &h.app.historyView; hv.diff.err != nil {
		t.Fatalf("typechange diff error in %s: %v", mode, hv.diff.err)
	}
	del := diffAccessLines(h.ui, ui.RoleDeletion)
	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	if n := countLines(del, f.deleted); n != 1 {
		t.Fatalf("deletions of %q in %s = %d of %q, want exactly 1: the deletion must show once", f.deleted, mode, n, del)
	}
	if n := countLines(ins, f.added); n != 1 {
		t.Fatalf("insertions of %q in %s = %d of %q, want exactly 1: the addition must show once", f.added, mode, n, ins)
	}
}

// The merged patch of a type change — the creation hunk's old lines
// restarting at -0,0 behind the deletion hunk's -1,1 — renders in every
// display mode without a panic and without a line twice or missing:
// unified and split, with the whole file shown and with the narrower
// context, and with wrapping on. (Context expanding never applies: the
// halves are whole files, one deletion run and one addition run, with no
// unchanged lines to collapse.)
func TestCompareDiffFixTypechangeRendersInDisplayModes(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("rendering the typechange diff panicked: %v", r)
		}
	}()
	repo, f := typechangeFixture(t, "cdf-tc-modes", true)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, f.c2, "type change", f.c1, "seed file")

	hv := &h.app.historyView
	if hv.mode != historyCompare {
		t.Fatalf("mode = %d, want historyCompare", hv.mode)
	}
	if len(hv.compare.files) != 1 || hv.compare.files[0].Status != 'T' {
		t.Fatalf("compare files = %q, want the single typechange row", compareFileLines(hv.compare.files))
	}

	// Split is the default layout, Show Entire File starts on for a
	// fresh install: the side-by-side view of the whole file.
	if btn := diffOptionsButton(t, h, "Show Entire File"); !btn.Checked {
		t.Fatalf("setup: Show Entire File starts %+v, want on", btn)
	}
	assertTypechangeEachOnce(t, h, f, "split entire-file")

	// The unified layout places the merged hunks under their headers
	// once each.
	mustClick(t, h, "Unified")
	h.ui.Frame()
	assertTypechangeEachOnce(t, h, f, "unified entire-file")

	// Narrowing to the context of the change keeps both halves once.
	mustClick(t, h, "Show Entire File")
	h.drain()
	assertTypechangeEachOnce(t, h, f, "unified context")

	// Back in the split layout, wrapping the lines changes nothing of
	// what renders.
	mustClick(t, h, "Split")
	h.ui.Frame()
	assertTypechangeEachOnce(t, h, f, "split context")
	mustClick(t, h, "Wrap Lines")
	h.ui.Frame()
	assertTypechangeEachOnce(t, h, f, "split context wrapped")
}
