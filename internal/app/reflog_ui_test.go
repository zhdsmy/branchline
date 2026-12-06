package app

// UI tests of the Reflog dialog: the menu item, the background read of
// HEAD's reflog, the rows and their accessible labels, the empty and the
// failed reads, Load More pagination, and the cancellation of closing and
// switching repositories. Every test uses throwaway repositories; nothing
// touches the real user configuration.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// reflogStateOf returns the app's Reflog dialog state.
func reflogStateOf(h *testHarness) *reflogUIState {
	return reflogUI(h.app)
}

// openReflogThroughMenu opens the Reflog dialog through the real menu item,
// requiring it open. The read has not necessarily finished: the caller
// drains when it wants the result.
func openReflogThroughMenu(t *testing.T, h *testHarness) {
	t.Helper()
	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDReflog)
	h.ui.Frame()
	if !reflogStateOf(h).open {
		t.Fatalf("Reflog… did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// reflogAppFixture builds the scripted history the dialog tests share:
// an initial and a second commit, a third one dropped by a hard reset,
// and the second amended afterwards — exactly the entries a recovery goes
// looking for. It returns the fixture, the dropped commit's hash and the
// second commit's hash.
func reflogAppFixture(t *testing.T, name string) (f *gitRepoFixture, dropped, second string) {
	t.Helper()
	r := newGitRepo(t, name)
	r.CommitFile("a.txt", "one\n", "initial commit")
	second = r.CommitFile("b.txt", "two\n", "second commit")
	dropped = r.CommitFile("c.txt", "drop\n", "drop me")
	r.Git("reset", "-q", "--hard", "HEAD~1")
	r.WriteFile("b.txt", "two amended\n")
	r.Git("add", "-A")
	r.Git("commit", "-q", "--amend", "-m", "second amended")
	return r, dropped, second
}

// openReflogHarness opens the fixture in a harness with the Reflog dialog
// open through the menu, drained.
func openReflogHarness(t *testing.T, f *gitRepoFixture) *testHarness {
	t.Helper()
	h := newTestApp(t)
	h.openRepo(f.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	openReflogThroughMenu(t, h)
	h.drain()
	return h
}

// reflogRowLabel is the accessible label the dialog gives the row of one
// entry: the selector, the action and the commit's subject.
func reflogRowLabel(selector, action, subject string) string {
	return selector + ", " + action + ", " + subject
}

// The Reflog… menu item sits in the Repository menu right before Git LFS…
// in the group after Custom Commands, carries no shortcut, is disabled
// without a repository and enabled with one, and its click opens the dialog.
func TestReflogMenuItemPositionAndEnablement(t *testing.T) {
	repo := newGitRepo(t, "reflog-menu")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	if state, applied := rig.states[menuIDReflog]; !applied {
		t.Fatal("Reflog… was never synced to the menu; the test proves nothing")
	} else if state {
		t.Error("Reflog… is enabled without a repository")
	}
	clickMenuItem(t, rig, menuIDReflog)
	h.ui.Frame()
	if reflogStateOf(h).open {
		t.Fatal("the dialog opened without a repository")
	}

	it := menuItem(t, rig, menuIDReflog)
	if it.Label != "Reflog…" {
		t.Errorf("item label = %q, want %q", it.Label, "Reflog…")
	}
	if it.Accelerator != "" {
		t.Errorf("item accelerator = %q, want none", it.Accelerator)
	}

	var repoMenu *mygo.MenuItem
	for _, top := range rig.menu.Items() {
		if top.Label == "Repository" {
			repoMenu = top
		}
	}
	if repoMenu == nil {
		t.Fatal("no Repository menu in the menu bar")
	}
	items := repoMenu.Submenu
	for i, item := range items {
		if item.ID == menuIDLFS {
			if i == 0 || items[i-1].ID != menuIDReflog {
				t.Errorf("the item before Git LFS… = %q, want Reflog…", items[i-1].ID)
			}
		}
	}

	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	if !rig.states[menuIDReflog] {
		t.Error("Reflog… is disabled with a repository open")
	}
	clickMenuItem(t, rig, menuIDReflog)
	h.ui.Frame()
	if !reflogStateOf(h).open {
		t.Fatalf("the menu click did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// Opening the dialog reads HEAD's reflog in the background: first the
// loading line shows, then every entry of the fixture lists with its
// positional selector, its action, its short hash and its commit's subject,
// and the rows carry the accessible label naming all three.
func TestReflogOpenReadsEntries(t *testing.T) {
	repo, dropped, second := reflogAppFixture(t, "reflog-open")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	openReflogThroughMenu(t, h)
	if !h.ui.HasText("Loading reflog…") {
		t.Fatalf("the dialog never showed the loading state; texts=%q", h.ui.Texts())
	}
	h.drain()

	if h.ui.HasText("Loading reflog…") {
		t.Fatal("the loading state survived the completed read")
	}
	// The fixture's entries, newest first: the amend, the reset that
	// dropped the third commit, the dropped commit itself, the second and
	// the initial commit.
	for _, want := range []string{
		"HEAD@{0}", "HEAD@{1}", "HEAD@{2}", "HEAD@{3}", "HEAD@{4}",
		"commit (amend): second amended",
		"reset: moving to HEAD~1",
		"commit: drop me",
		"second amended",
		"drop me",
	} {
		if !h.ui.HasText(want) {
			t.Errorf("reflog row part %q missing; texts=%q", want, h.ui.Texts())
		}
	}
	for _, row := range [][3]string{
		{"HEAD@{0}", "commit (amend): second amended", "second amended"},
		{"HEAD@{2}", "commit: drop me", "drop me"},
		{"HEAD@{4}", "commit (initial): initial commit", "initial commit"},
	} {
		label := reflogRowLabel(row[0], row[1], row[2])
		if !reflogAccessHas(h, label) {
			t.Errorf("row label %q missing; texts=%q", label, h.ui.Texts())
		}
	}
	// The rows name the commit each entry moved HEAD to, in short form:
	// the dropped commit's hash shows on its own row.
	if !h.ui.HasText(short7(dropped)) {
		t.Errorf("the dropped commit's short hash %q is missing; texts=%q", short7(dropped), h.ui.Texts())
	}
	if !h.ui.HasText(short7(second)) {
		t.Errorf("the second commit's short hash %q is missing; texts=%q", short7(second), h.ui.Texts())
	}
	// The state agrees with what the rows show: five entries numbered
	// from zero.
	st := reflogStateOf(h)
	if len(st.entries) != 5 {
		t.Fatalf("the dialog holds %d entries, want 5", len(st.entries))
	}
	for i, e := range st.entries {
		if e.Index != i || e.Selector != fmt.Sprintf("HEAD@{%d}", i) {
			t.Errorf("entry %d carries Index %d Selector %q", i, e.Index, e.Selector)
		}
	}
	escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
}

// reflogAccessHas reports whether the accessibility tree carries a node
// named exactly s.
func reflogAccessHas(h *testHarness, s string) bool {
	for _, info := range h.ui.AccessAll() {
		if info.Name == s {
			return true
		}
	}
	return false
}

// An unborn repository — no commits at all — reads as no reflog entries,
// and so does a repository with reflogging turned off.
func TestReflogEmptyStates(t *testing.T) {
	t.Run("unborn", func(t *testing.T) {
		repo := newGitRepo(t, "reflog-unborn")
		h := openReflogHarness(t, repo)
		if !h.ui.HasText("No reflog entries.") {
			t.Errorf("the unborn repository does not read No reflog entries.; texts=%q", h.ui.Texts())
		}
		if h.ui.HasText("Loading reflog…") {
			t.Error("the loading state survived the empty read")
		}
		escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
	})

	t.Run("reflogging off", func(t *testing.T) {
		repo := newGitRepo(t, "reflog-off")
		repo.Git("config", "core.logAllRefUpdates", "false")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		h := openReflogHarness(t, repo)
		if !h.ui.HasText("No reflog entries.") {
			t.Errorf("the repository without reflogging does not read No reflog entries.; texts=%q", h.ui.Texts())
		}
		escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
	})
}

// A failed read shows the error in the dialog instead of the entries or
// the empty notice.
func TestReflogReadFailure(t *testing.T) {
	repo, _, _ := reflogAppFixture(t, "reflog-read-failure")
	h := openReflogHarness(t, repo)

	repoGit := h.app.session.Repo()
	repoGit.Exec = &reflogFailExecutor{real: repoGit.Exec}
	t.Cleanup(func() {
		if fail, ok := repoGit.Exec.(*reflogFailExecutor); ok {
			repoGit.Exec = fail.real
		}
	})

	// The read of this opening already finished; open the dialog again so
	// the failing executor answers it.
	escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
	openReflogThroughMenu(t, h)
	h.drain()

	if h.ui.HasText("Loading reflog…") {
		t.Fatal("the loading state survived the failed read")
	}
	found := false
	for _, txt := range h.ui.Texts() {
		if strings.Contains(txt, "fixture reflog failure") {
			found = true
		}
	}
	if !found {
		t.Errorf("the read failure is not on screen; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("No reflog entries.") {
		t.Error("an ordinary failure reads as empty")
	}
}

// reflogFailExecutor fails the reflog walk with an error the dialog must
// show.
type reflogFailExecutor struct {
	real git.Executor
}

func (e *reflogFailExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	for _, a := range args {
		if a == "--date=unix" {
			return nil, &git.Error{Args: args, ExitCode: 2, Stderr: "fixture reflog failure\n"}
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *reflogFailExecutor) Describe() string { return e.real.Describe() }

// reflogBigFixture builds a repository whose HEAD reflog holds exactly
// total entries: a handful of real ones, the rest synthesized in the
// reflog file itself so a hundred entries cost no hundred commits. Every
// entry points at a real commit, and the synthetic actions are distinct,
// so a duplicated or skipped page entry is visible.
func reflogBigFixture(t *testing.T, name string, total int) *gitRepoFixture {
	t.Helper()
	r := newGitRepo(t, name)
	first := r.CommitFile("a.txt", "one\n", "initial commit")
	second := r.CommitFile("b.txt", "two\n", "second commit")

	// The reflog file the two commits wrote holds two lines; the rest is
	// synthesized newest-last, alternating between the two real commits,
	// each with its own action text and a distinct increasing timestamp.
	logPath := filepath.Join(r.Path(), ".git", "logs", "HEAD")
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read the fixture's reflog: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("fixture reflog holds %d lines, want the 2 of the real commits", len(lines))
	}
	base := int64(1700000000)
	var b strings.Builder
	b.WriteString(string(raw))
	for i := len(lines); i < total; i++ {
		newHash := first
		oldHash := second
		if i%2 == 0 {
			newHash, oldHash = oldHash, newHash
		}
		fmt.Fprintf(&b, "%s %s Branchline Test <test@branchline.local> %d +0000\treset: synthetic %d\n", oldHash, newHash, base+int64(i), i)
	}
	if err := os.WriteFile(logPath, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write the fixture's reflog: %v", err)
	}
	return r
}

// A reflog longer than one page reads the first hundred entries and offers
// Load More; choosing it appends the rest without duplicating or skipping
// an entry, and the button leaves once the walk is fully read.
func TestReflogLoadMorePaginates(t *testing.T) {
	repo := reflogBigFixture(t, "reflog-pages", 150)
	h := openReflogHarness(t, repo)

	st := reflogStateOf(h)
	if len(st.entries) != 100 {
		t.Fatalf("the first page holds %d entries, want 100", len(st.entries))
	}
	btn, ok := h.ui.AccessByRole(ui.RoleButton, "Load More")
	if !ok {
		t.Fatalf("no Load More button after a full first page; texts=%q", h.ui.Texts())
	}
	if btn.Disabled {
		t.Fatal("Load More is disabled while idle")
	}

	h.ui.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	h.ui.Frame()
	h.drain()

	st = reflogStateOf(h)
	if len(st.entries) != 150 {
		t.Fatalf("after Load More the dialog holds %d entries, want 150", len(st.entries))
	}
	// The pages join exactly: numbered in order, no duplicates, no gaps.
	seen := map[int]bool{}
	for i, e := range st.entries {
		if e.Index != i {
			t.Fatalf("entry %d carries Index %d: a page overlaps or skips", i, e.Index)
		}
		if seen[e.Index] {
			t.Fatalf("entry %d is duplicated", e.Index)
		}
		seen[e.Index] = true
	}
	// The seam rows are the synthetic entries on either side of the page
	// boundary: entry n of the walk is the reflog file's line 149-n, so
	// entry 99 is the file's line 50 and entry 100 its line 49.
	if st.entries[99].Action != "reset: synthetic 50" {
		t.Errorf("entry 99 action = %q, want the first page's last synthetic entry", st.entries[99].Action)
	}
	if st.entries[100].Action != "reset: synthetic 49" {
		t.Errorf("entry 100 action = %q, want the second page's first entry", st.entries[100].Action)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Load More"); ok {
		t.Error("Load More survived the final page")
	}
	escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
}

// reflogBlockingExecutor blocks the reflog walk until released or
// canceled. entered reports the first block beginning, so the test waits
// for the read in flight instead of racing it.
type reflogBlockingExecutor struct {
	real     git.Executor
	release  chan struct{}
	canceled chan struct{}
	entered  chan struct{}
	once     sync.Once
}

func (e *reflogBlockingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	for _, a := range args {
		if a == "--date=unix" {
			e.once.Do(func() { close(e.entered) })
			select {
			case <-e.release:
				return nil, nil
			case <-ctx.Done():
				select {
				case e.canceled <- struct{}{}:
				default:
				}
				return nil, ctx.Err()
			}
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *reflogBlockingExecutor) Describe() string { return e.real.Describe() }

// installReflogBlockingExecutor wraps the open repository's executor so
// the reflog read blocks inside its walk.
func installReflogBlockingExecutor(t *testing.T, h *testHarness) *reflogBlockingExecutor {
	t.Helper()
	repoGit := h.app.session.Repo()
	blocking := &reflogBlockingExecutor{
		real:     repoGit.Exec,
		release:  make(chan struct{}),
		canceled: make(chan struct{}, 1),
		entered:  make(chan struct{}),
	}
	repoGit.Exec = blocking
	t.Cleanup(func() {
		close(blocking.release)
		if repoGit.Exec == blocking {
			repoGit.Exec = blocking.real
		}
	})
	return blocking
}

// Closing the dialog while the read is in flight cancels it: the
// cancellation reaches the git command, and the late completion never
// touches the state — reopening afterwards shows nothing of the old read.
func TestReflogCloseCancelsRead(t *testing.T) {
	repo, _, _ := reflogAppFixture(t, "reflog-cancel")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	blocking := installReflogBlockingExecutor(t, h)

	openReflogThroughMenu(t, h)
	if !h.ui.HasText("Loading reflog…") {
		t.Fatalf("the dialog is not reading; texts=%q", h.ui.Texts())
	}
	select {
	case <-blocking.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the read never reached the reflog walk")
	}

	escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
	select {
	case <-blocking.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("closing the dialog never canceled the read in flight")
	}
	h.drain()
	st := reflogStateOf(h)
	if st.open {
		t.Fatal("the dialog reopened itself after the late completion")
	}
	if len(st.entries) != 0 {
		t.Error("the late completion landed in the closed dialog's state")
	}
	if h.ui.HasText("HEAD@{0}") {
		t.Error("the late completion is on screen after the close")
	}
}

// Switching repositories while the read is in flight cancels it, closes
// the dialog, and drops the late completion.
func TestReflogRepoSwitchCancelsRead(t *testing.T) {
	repoA, _, _ := reflogAppFixture(t, "reflog-switch-a")
	repoB := newGitRepo(t, "reflog-switch-b")
	repoB.CommitFile("b.txt", "b\n", "repo b initial")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	blocking := installReflogBlockingExecutor(t, h)

	openReflogThroughMenu(t, h)
	select {
	case <-blocking.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the read never reached the reflog walk")
	}

	h.openRepo(repoB.StoreRepo())
	select {
	case <-blocking.canceled:
	case <-time.After(10 * time.Second):
		t.Fatal("switching repositories did not cancel the in-flight read")
	}
	h.drain()
	if reflogStateOf(h).open {
		t.Fatal("the dialog remained open after switching repositories")
	}
	if len(reflogStateOf(h).entries) != 0 {
		t.Error("the late completion of the old repository landed in the new one's state")
	}
}

// Enter and Escape both close the dialog: it has the single Close button
// and nothing else to answer the keys.
func TestReflogDialogEnterAndEscapeClose(t *testing.T) {
	repo, _, _ := reflogAppFixture(t, "reflog-keys")
	h := openReflogHarness(t, repo)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if reflogStateOf(h).open {
		t.Fatal("Enter did not close the dialog")
	}

	openReflogThroughMenu(t, h)
	h.drain()
	escapeCloses(t, h, func() bool { return !reflogStateOf(h).open })
}

// Quick Launch lists the Reflog… command of the Repository menu, and
// choosing it opens the dialog.
func TestReflogQuickLaunchFindsCommand(t *testing.T) {
	repo, _, _ := reflogAppFixture(t, "reflog-quicklaunch")
	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rig := installMenuBar(h)

	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("Reflog")
	rows := quickLaunchCommandRows(quickLaunchStateOf(h).items)
	found := false
	for _, it := range rows {
		if it.ID == "cmd:"+menuIDReflog {
			found = true
		}
	}
	if !found {
		t.Fatalf("Reflog… is not in the palette rows: %q", quickLaunchTitles(rows))
	}
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !reflogStateOf(h).open {
		t.Fatalf("choosing Reflog… in the palette did not open the dialog; texts=%q", h.ui.Texts())
	}
}
