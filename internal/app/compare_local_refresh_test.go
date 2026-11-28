package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A snapshot reload triggered by an unrelated worktree edit must not rebuild
// the diff the comparison is showing when its content is unchanged: the
// re-read applies nothing, the same DiffState object survives, and with it
// the user's scroll position and line selection.
func TestCompareLocalRefreshUnchangedKeepsDiffState(t *testing.T) {
	repo, f := newCompareRepo(t, "clr-unchanged")
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	hv := &h.app.historyView
	before := hv.diff.state
	if before == nil {
		t.Fatal("no diff state before the refresh")
	}

	// Edit an unrelated file and reload the snapshot as the automatic refresh
	// does: alpha.txt's diff content is exactly what it was.
	repo.WriteFile("beta.txt", "beta v1\nbeta worktree\n")
	h.app.session.Reload()
	h.drain()
	h.drain()

	if hv.mode != historyCompareLocal {
		t.Fatalf("mode = %d after reload, want historyCompareLocal", hv.mode)
	}
	after := hv.diff.state
	if after == nil {
		t.Fatal("no diff state after the refresh")
	}
	if after != before {
		t.Fatal("the refresh of an unchanged diff replaced the diff state object, losing the scroll position and line selection; an identical re-read must leave the diff untouched")
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("diff insertions after refresh = %q, want the worktree line", ins)
	}
}

// A snapshot reload after the displayed file itself was edited replaces the
// diff with the new content: keeping the state object is only for identical
// re-reads, never for real changes.
func TestCompareLocalRefreshChangedContentReplacesDiff(t *testing.T) {
	repo, f := newCompareRepo(t, "clr-changed")
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\n")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	hv := &h.app.historyView
	before := hv.diff.state
	if before == nil {
		t.Fatal("no diff state before the refresh")
	}

	// Edit the displayed file, plus an unrelated file so the status change a
	// real refresh would report accompanies the reload.
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\nalpha again\n")
	repo.WriteFile("beta.txt", "beta v1\nbeta worktree\n")
	h.app.session.Reload()
	h.drain()
	h.drain()

	if hv.diff.state == nil {
		t.Fatal("no diff state after the refresh")
	}
	if hv.diff.state == before {
		t.Fatal("a changed diff kept the same state object, want a fresh one")
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "alpha again") {
		t.Fatalf("diff insertions after refresh = %q, want the freshly written line", ins)
	}
}

// When the passive refresh's diff re-read fails — here the displayed
// untracked file became unreadable — the diff the user was reading survives
// and no error shows; once the file is readable again the next refresh
// re-reads it successfully.
func TestCompareLocalRefreshFailureKeepsDiff(t *testing.T) {
	repo, f := newCompareRepo(t, "clr-fail")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	repo.WriteFile("fresh.txt", "fresh one\nfresh two\n")
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	hv := &h.app.historyView
	if len(hv.compareLocal.files) != 1 || hv.compareLocal.files[0].Path != "fresh.txt" {
		t.Fatalf("setup files = %q, want exactly fresh.txt", compareFileLines(hv.compareLocal.files))
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "fresh one") {
		t.Fatalf("setup diff insertions missing: %q", ins)
	}
	before := hv.diff.state
	if before == nil {
		t.Fatal("no diff state before the refresh")
	}

	// The untracked file becomes unreadable: the file list re-read still
	// lists it, but the diff re-read of /dev/null against it fails. The
	// unrelated edit is what a real refresh's status change would report.
	freshPath := filepath.Join(repo.Path(), "fresh.txt")
	if err := os.Chmod(freshPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(freshPath, 0o644); err != nil {
			t.Errorf("restore fresh.txt permissions: %v", err)
		}
	})
	repo.WriteFile("beta.txt", "beta v1\nbeta worktree\n")
	h.app.session.Reload()
	h.drain()
	h.drain()

	if hv.mode != historyCompareLocal {
		t.Fatalf("mode = %d after reload, want historyCompareLocal", hv.mode)
	}
	if hv.diff.err != nil {
		t.Fatalf("the failed passive refresh replaced the diff with its error %v; the previously shown diff must survive", hv.diff.err)
	}
	if hv.diff.state != before {
		t.Fatal("the failed passive refresh replaced the diff state object")
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "fresh one") {
		t.Fatalf("diff insertions after the failed refresh = %q, want the content the user was reading", ins)
	}
	if h.ui.HasText("Failed to load diff") {
		t.Fatalf("the passive refresh failure is visible; texts=%q", h.ui.Texts())
	}

	// The file is readable again: the next refresh re-reads it successfully.
	if err := os.Chmod(freshPath, 0o644); err != nil {
		t.Fatal(err)
	}
	repo.WriteFile("beta.txt", "beta v1\nbeta worktree\nbeta more\n")
	h.app.session.Reload()
	h.drain()
	h.drain()
	if hv.diff.err != nil {
		t.Fatalf("diff error after the file became readable again: %v", hv.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "fresh one") {
		t.Fatalf("diff insertions after recovery = %q, want fresh one", ins)
	}
}

// A read the user triggers — clicking a file, or clicking Retry after its
// failure — shows its error exactly as before; only passive refreshes keep a
// good diff instead of replacing it with their failure.
func TestCompareLocalRefreshUserReadsStillShowErrors(t *testing.T) {
	repo, f := newCompareRepo(t, "clr-usererr")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\n")
	repo.WriteFile("fresh.txt", "fresh one\nfresh two\n")
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	// alpha.txt is the auto-selected first file; fresh.txt is the target of
	// the user-triggered reads below.
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("setup diff insertions missing: %q", ins)
	}

	// Clicking the file is a user-triggered load: its failure shows.
	freshPath := filepath.Join(repo.Path(), "fresh.txt")
	if err := os.Chmod(freshPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(freshPath, 0o644); err != nil {
			t.Errorf("restore fresh.txt permissions: %v", err)
		}
	})
	if err := h.ui.Click("File fresh.txt"); err != nil {
		t.Fatalf("click File fresh.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if h.app.historyView.diff.err == nil {
		t.Fatal("no error after the user-clicked read of an unreadable file failed")
	}
	if !h.ui.HasText("Failed to load diff") {
		t.Fatalf("user-triggered read failure not visible; texts=%q", h.ui.Texts())
	}

	// Retry is a user-triggered read too: its failure shows again.
	if err := h.ui.Click("Retry Diff"); err != nil {
		t.Fatalf("click Retry Diff: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if h.app.historyView.diff.err == nil {
		t.Fatal("no error after the retried read of an unreadable file failed")
	}
	if !h.ui.HasText("Failed to load diff") {
		t.Fatalf("retried read failure not visible; texts=%q", h.ui.Texts())
	}
}

// Editing an already-modified file again — the status letter stays M — is
// invisible to the poll, so an interval-only tick re-reads nothing and the
// diff stays stale, while the file hint of the working-tree watch re-reads
// the comparison's diff and the new content appears.
func TestCompareLocalRefreshContentEditRefreshesOnHintNotInterval(t *testing.T) {
	repo, f := newCompareRepo(t, "clr-content")
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\n")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History: %v", err)
	}
	h.ui.Frame()
	enterCompareLocal(t, h, f.c3, "third shrink")
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historyCompareLocal {
		t.Fatalf("setup: mode = %d, want historyCompareLocal", hv.mode)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("setup diff insertions = %q, want the first worktree line", ins)
	}

	// Edit the already-modified file again: the status letter stays M, only
	// the content changes. An interval-only tick polls the repository as
	// unchanged and re-reads nothing, so the diff keeps the old content.
	repo.WriteFile("alpha.txt", "alpha v1\nworktree line\nedited again\n")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); slices.Contains(ins, "edited again") {
		t.Fatalf("the interval-only tick re-read the diff: %q; content churn must wait for a hint or an activation", ins)
	}

	// Report the file hint the working-tree watch raises and run the tick it
	// schedules: the hint's check re-reads the comparison's diff.
	rig.factory.watch(t, 0).hint()
	awaitHint(t, rig)
	tickAutoRefresh(t, h)
	h.drain()
	h.drain()

	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	if !slices.Contains(ins, "edited again") {
		t.Fatalf("diff insertions after the hint = %q, want the freshly written line", ins)
	}
}

// Over SSH there is no working-tree watch, so the window activation is the
// only signal for a content-only edit of an already-modified file: the
// activation's check re-reads the comparison's diff and the new content
// appears.
func TestCompareLocalRefreshContentEditLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)

	h := newTestApp(t, repo)
	installAutoRefresh(t, h)
	selectRepo(t, h, repo)
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History: %v", err)
	}
	h.ui.Frame()

	root := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\nworktree line\n"))
	enterCompareLocal(t, h, root, "initial commit")
	h.drain()
	// The first edit becomes the baseline: a reload reads the status with
	// a.txt already modified, so the second edit below changes no status
	// letter and only the activation's diff re-read can pick it up.
	h.app.session.Reload()
	h.drain()
	h.drain()

	hv := &h.app.historyView
	if hv.mode != historyCompareLocal {
		t.Fatalf("setup: mode = %d, want historyCompareLocal", hv.mode)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "worktree line") {
		t.Fatalf("setup diff insertions = %q, want the first worktree line", ins)
	}

	// Edit the already-modified file on the server; the status letter stays
	// M, so the activation's poll reads the repository as unchanged — only
	// the diff re-read the activation triggers can pick the edit up.
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\nworktree line\nedited again\n"))
	autoRefreshForeground(h.app, true)
	h.drain()
	h.drain()

	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	if !slices.Contains(ins, "edited again") {
		t.Fatalf("diff insertions after the activation = %q, want the freshly written line", ins)
	}
}

// The Local Changes page's hint-driven refresh behaves exactly as before:
// the content-only edit of an already-modified file appears, while an
// unchanged re-read keeps the same diff state object.
func TestCompareLocalRefreshChangesPageUnchanged(t *testing.T) {
	repo := newGitRepo(t, "clr-changes")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "one\nfirst edit\n")

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())

	mustClick(t, h, "Unstaged a.txt")
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "first edit") {
		t.Fatalf("initial diff missing the first edit; insertions=%q", ins)
	}

	// The edit appears through the hint, and the hint after it re-reads
	// identical content: the same diff state object must survive.
	repo.WriteFile("a.txt", "one\nfirst edit\nsecond edit\n")
	rig.factory.watch(t, 0).hint()
	awaitHint(t, rig)
	tickAutoRefresh(t, h)
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "second edit") {
		t.Fatalf("diff did not pick up the second edit after the hint; insertions=%q", ins)
	}
	keptState := h.app.changesView.diff.state
	if keptState == nil {
		t.Fatal("no diff state after the edit refresh")
	}
	rig.factory.watch(t, 0).hint()
	awaitHint(t, rig)
	tickAutoRefresh(t, h)
	h.drain()
	if h.app.changesView.diff.state != keptState {
		t.Fatal("an unchanged diff re-read on the Changes page replaced the state object")
	}
}
