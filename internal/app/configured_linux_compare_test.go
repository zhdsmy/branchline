package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clcpServerRangeNameStatus runs git diff --name-status of two revisions on
// the server and returns the entries in the shape the app renders them:
// the bare status letter, then the path — a rename as orig-tab-path.
func clcpServerRangeNameStatus(t *testing.T, srv *sshtest.Target, dir, base, target string) []string {
	t.Helper()
	return clcpNameStatusLines(srv.RunGit(t, dir, "diff", "--name-status", base, target))
}

// clcpServerWorktreeNameStatus is the oracle file list of a commit-to-
// working-tree comparison on the server: git diff --name-status <rev> plus
// every untracked file as '?', in the order WorktreeFiles produces.
func clcpServerWorktreeNameStatus(t *testing.T, srv *sshtest.Target, dir, rev string) []string {
	t.Helper()
	lines := clcpNameStatusLines(srv.RunGit(t, dir, "diff", "--name-status", rev))
	for _, l := range strings.Split(srv.RunGit(t, dir, "ls-files", "--others", "--exclude-standard"), "\n") {
		if l != "" {
			lines = append(lines, "?\t"+l)
		}
	}
	return lines
}

// clcpNameStatusLines normalizes raw git diff --name-status output: R100
// and friends lose their score digits so only the status letter remains.
func clcpNameStatusLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l == "" {
			continue
		}
		status, rest, _ := strings.Cut(l, "\t")
		letter := status
		if len(status) > 1 {
			letter = status[:1]
		}
		lines = append(lines, letter+"\t"+rest)
	}
	return lines
}

// clcpDiffContentLines extracts the added ('+') or removed ('-') content lines
// from a unified git diff patch, skipping patch headers.
func clcpDiffContentLines(out string, sign byte) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if len(l) < 2 || l[0] != sign {
			continue
		}
		if strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---") {
			continue
		}
		lines = append(lines, l[1:])
	}
	return lines
}

// clcpServerDiffContentLines extracts the content lines of one file's patch
// in a git diff run on the server.
func clcpServerDiffContentLines(t *testing.T, srv *sshtest.Target, dir string, sign byte, args ...string) []string {
	t.Helper()
	return clcpDiffContentLines(srv.RunGit(t, dir, args...), sign)
}

// clcpAssertServerDiff asserts the diff panel shows line-by-line the exact
// added and removed content lines of the server-side git diff invocation.
func clcpAssertServerDiff(t *testing.T, h *testHarness, srv *sshtest.Target, dir string, args ...string) {
	t.Helper()
	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	del := diffAccessLines(h.ui, ui.RoleDeletion)
	wantIns := clcpServerDiffContentLines(t, srv, dir, '+', args...)
	wantDel := clcpServerDiffContentLines(t, srv, dir, '-', args...)
	if !slices.Equal(ins, wantIns) {
		t.Fatalf("insertions %q do not match server diff added lines %q", ins, wantIns)
	}
	if !slices.Equal(del, wantDel) {
		t.Fatalf("deletions %q do not match server diff removed lines %q", del, wantDel)
	}
}

// Commit comparison on a configured Linux SSH container (sshlab): selecting
// two commits in the History list through real clicks enters compare mode
// with the lower one as the base, the changed-file list equals the server's
// git diff --name-status of the pair — renames included — and each file's
// diff matches the server's range diff exactly; Compare to Local Changes
// from the commit's context menu lists the working-tree difference with the
// untracked file among it, and a content edit on the server reaches the
// comparison after the window activation's refresh.
func TestConfiguredLinuxCompare(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// c1 seeds alpha.txt, c2 grows it, c3 shrinks it back, adds beta.txt and
	// renames gamma.txt to delta.txt untouched, so the pair diff carries a
	// rename entry.
	srv.WriteFile(t, repo.Path, "alpha.txt", []byte("alpha v1\n"))
	srv.WriteFile(t, repo.Path, "gamma.txt", []byte("gamma line\n"))
	srv.RunGit(t, repo.Path, "add", "--", "alpha.txt", "gamma.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "first seed")
	srv.WriteFile(t, repo.Path, "alpha.txt", []byte("alpha v1\nalpha v2\n"))
	srv.RunGit(t, repo.Path, "add", "--", "alpha.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "second grow")
	c2 := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.WriteFile(t, repo.Path, "alpha.txt", []byte("alpha v1\n"))
	srv.WriteFile(t, repo.Path, "beta.txt", []byte("beta v1\n"))
	srv.RunGit(t, repo.Path, "mv", "--", "gamma.txt", "delta.txt")
	srv.RunGit(t, repo.Path, "add", "--", "alpha.txt", "beta.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "third shrink")
	c3 := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	wantPair := clcpServerRangeNameStatus(t, srv, repo.Path, c2, c3)
	if len(wantPair) != 3 {
		t.Fatalf("fixture: server pair diff = %q, want exactly 3 entries including the rename", wantPair)
	}
	if !slices.Contains(wantPair, "R\tgamma.txt\tdelta.txt") {
		t.Fatalf("fixture: server pair diff = %q, want the R entry gamma.txt -> delta.txt", wantPair)
	}

	h := newTestApp(t)
	installAutoRefresh(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()

	// Compare c2 with c3: the direction follows the list order, the file
	// list is the server's name-status byte for byte, and every file's diff
	// matches the server's range diff — the pure rename's included.
	selectComparePair(t, h, c3, "third shrink", c2, "second grow")
	hv := &h.app.historyView
	if hv.mode != historyCompare {
		t.Fatalf("SSH mode = %d, want historyCompare (%d)", hv.mode, historyCompare)
	}
	if hv.compare.base.Hash != c2 || hv.compare.target.Hash != c3 {
		t.Fatalf("SSH direction = %s…%s, want base %s target %s",
			short7(hv.compare.base.Hash), short7(hv.compare.target.Hash), short7(c2), short7(c3))
	}
	if hv.compare.err != nil {
		t.Fatalf("SSH compare file list error: %v", hv.compare.err)
	}
	if got := compareFileLines(hv.compare.files); !slices.Equal(got, wantPair) {
		t.Fatalf("SSH compare files = %q, want the server's git diff --name-status %q", got, wantPair)
	}

	// The modified file's diff matches the server's range diff exactly.
	if err := h.ui.Click("File alpha.txt"); err != nil {
		t.Fatalf("click File alpha.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if hv.diff.req.Kind != diffview.KindRangeFile {
		t.Fatalf("SSH diff kind = %v, want diffview.KindRangeFile", hv.diff.req.Kind)
	}
	if hv.diff.err != nil {
		t.Fatalf("SSH diff error: %v", hv.diff.err)
	}
	clcpAssertServerDiff(t, h, srv, repo.Path, "diff", c2, c3, "--", "alpha.txt")

	// The added file shows one addition and no deletion.
	if err := h.ui.Click("File beta.txt"); err != nil {
		t.Fatalf("click File beta.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	clcpAssertServerDiff(t, h, srv, repo.Path, "diff", c2, c3, "--", "beta.txt")
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "beta v1") {
		t.Fatalf("SSH beta.txt diff insertions = %q, want beta v1", ins)
	}

	// The pure rename's diff holds no line change at all.
	if err := h.ui.Click("File delta.txt"); err != nil {
		t.Fatalf("click File delta.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if hv.diff.req.Kind != diffview.KindRangeFile {
		t.Fatalf("SSH pure-rename diff kind = %v, want diffview.KindRangeFile", hv.diff.req.Kind)
	}
	if hv.diff.err != nil {
		t.Fatalf("SSH pure-rename diff error: %v", hv.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) != 0 {
		t.Fatalf("SSH pure-rename diff insertions = %q, want none", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("SSH pure-rename diff deletions = %q, want none", del)
	}

	// Swapping the direction flips the comparison into the server's inverted
	// range diff: the added file reads deleted.
	if err := h.ui.Click("Swap Comparison Direction"); err != nil {
		t.Fatalf("click Swap Comparison Direction: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if hv.compare.base.Hash != c3 || hv.compare.target.Hash != c2 {
		t.Fatalf("SSH direction after swap = %s…%s, want base %s target %s",
			short7(hv.compare.base.Hash), short7(hv.compare.target.Hash), short7(c3), short7(c2))
	}
	wantSwapped := clcpServerRangeNameStatus(t, srv, repo.Path, c3, c2)
	if got := compareFileLines(hv.compare.files); !slices.Equal(got, wantSwapped) {
		t.Fatalf("SSH swapped compare files = %q, want the server's inverted diff --name-status %q", got, wantSwapped)
	}
	if err := h.ui.Click("File beta.txt"); err != nil {
		t.Fatalf("click File beta.txt after swap: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if hv.diff.err != nil {
		t.Fatalf("SSH swapped beta.txt diff error: %v", hv.diff.err)
	}
	clcpAssertServerDiff(t, h, srv, repo.Path, "diff", c3, c2, "--", "beta.txt")
	if del := diffAccessLines(h.ui, ui.RoleDeletion); !slices.Contains(del, "beta v1") {
		t.Fatalf("SSH inverted beta.txt diff deletions = %q, want beta v1", del)
	}

	// Back to a single commit: the working tree then drifts from c1 — a.txt
	// (tracked there from the initial commit) gains a line, and an untracked
	// file appears.
	clickCommitRow(t, h, c3, "third shrink")
	h.ui.Frame()
	h.drain()
	root := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-list", "--max-parents=0", "HEAD"))
	if got := srv.RunGit(t, repo.Path, "show", root+":a.txt"); got != "one" {
		t.Fatalf("fixture: root a.txt = %q, want the initial one", got)
	}
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\nworktree line\n"))
	srv.WriteFile(t, repo.Path, "untracked.txt", []byte("untracked line\n"))
	h.app.session.Reload()
	h.drain()

	enterCompareLocal(t, h, root, "initial commit")
	h.drain()
	if hv.mode != historyCompareLocal {
		t.Fatalf("SSH mode = %d, want historyCompareLocal (%d)", hv.mode, historyCompareLocal)
	}
	if hv.compareLocal.err != nil {
		t.Fatalf("SSH compare-local file list error: %v", hv.compareLocal.err)
	}
	wantLocal := clcpServerWorktreeNameStatus(t, srv, repo.Path, root)
	if got := compareFileLines(hv.compareLocal.files); !slices.Equal(got, wantLocal) {
		t.Fatalf("SSH compare-local files = %q, want the server's worktree difference %q", got, wantLocal)
	}
	if !slices.Contains(wantLocal, "?\tuntracked.txt") {
		t.Fatalf("fixture: server worktree difference = %q, want the untracked file in it", wantLocal)
	}

	// The tracked file's diff matches the server's commit-to-worktree diff.
	if err := h.ui.Click("File a.txt"); err != nil {
		t.Fatalf("click File a.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if hv.diff.req.Kind != diffview.KindWorktreeFile {
		t.Fatalf("SSH compare-local diff kind = %v, want diffview.KindWorktreeFile", hv.diff.req.Kind)
	}
	clcpAssertServerDiff(t, h, srv, repo.Path, "diff", root, "--", "a.txt")
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("SSH a.txt compare-local insertions = %q, want worktree line", ins)
	}

	// The untracked file reads as one addition.
	if err := h.ui.Click("File untracked.txt"); err != nil {
		t.Fatalf("click File untracked.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "untracked line") {
		t.Fatalf("SSH untracked diff insertions = %q, want untracked line", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("SSH untracked diff deletions = %q, want none for an untracked file", del)
	}

	// The baseline reload learns the worktree edit; a content-only edit of
	// the already-modified file then changes no status letter, so only the
	// activation's refresh can carry it into the comparison.
	h.app.session.Reload()
	h.drain()
	h.drain()
	if err := h.ui.Click("File a.txt"); err != nil {
		t.Fatalf("click File a.txt for the baseline: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("baseline diff insertions = %q, want worktree line", ins)
	}
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\nworktree line\nedited again\n"))
	autoRefreshForeground(h.app, true)
	h.drain()
	h.drain()
	if hv.mode != historyCompareLocal {
		t.Fatalf("SSH mode after the activation = %d, want historyCompareLocal", hv.mode)
	}
	if hv.diff.err != nil {
		t.Fatalf("SSH compare-local diff error after activation: %v", hv.diff.err)
	}
	clcpAssertServerDiff(t, h, srv, repo.Path, "diff", root, "--", "a.txt")
	if got := compareFileLines(hv.compareLocal.files); !slices.Equal(got, wantLocal) {
		t.Fatalf("SSH compare-local files after the edit = %q, want the unchanged difference %q", got, wantLocal)
	}
}
