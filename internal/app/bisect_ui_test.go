package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// --- fixtures and helpers ---

// bisectLinearFixture builds a linear main history of n commits modifying
// f.txt, returning the hashes oldest first: hashes[0] is the commit the
// tests mark good, hashes[n-1] the tip they start the bisect from as bad.
// The n commits go into one fast-import stream chaining onto the existing
// HEAD when the repository already has commits, one reset aligns the
// worktree and index with the new tip, and one log invocation reads every
// hash back, so the fixture costs four git processes instead of three per
// commit.
func bisectLinearFixture(t *testing.T, repo *gitRepoFixture, n int) []string {
	t.Helper()
	var base string
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "HEAD"); err == nil {
		base = strings.TrimSpace(out)
	}
	var stream strings.Builder
	for i := 1; i <= n; i++ {
		subject := fmt.Sprintf("revision %d", i)
		content := fmt.Sprintf("revision %d\n", i)
		fmt.Fprintf(&stream, "commit refs/heads/main\nmark :%d\n", i)
		fmt.Fprintf(&stream, "author Branchline Test <test@branchline.local> %d +0000\n", 1700000000+i)
		fmt.Fprintf(&stream, "committer Branchline Test <test@branchline.local> %d +0000\n", 1700000000+i)
		fmt.Fprintf(&stream, "data %d\n%s\n", len(subject), subject)
		if i > 1 {
			fmt.Fprintf(&stream, "from :%d\n", i-1)
		} else if base != "" {
			fmt.Fprintf(&stream, "from %s\n", base)
		}
		fmt.Fprintf(&stream, "M 100644 inline f.txt\ndata %d\n%s\n", len(content), content)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = repo.Path()
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Stdin = strings.NewReader(stream.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
	repo.Git("reset", "--hard", "-q")
	listed := strings.Fields(repo.Git("log", "--reverse", "--format=%H", "-n", fmt.Sprintf("%d", n), "main"))
	if len(listed) != n {
		t.Fatalf("git log -n %d main listed %d commits: %v, want the %d revisions just imported", n, len(listed), listed, n)
	}
	return listed
}

// chooseBisectMenu right-clicks the commit row of hash and chooses the item
// of the Bisect submenu through the real menu path.
func chooseBisectMenu(t *testing.T, h *testHarness, hash, subject, item string) {
	t.Helper()
	row := commitRowLabel(hash, subject)
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Bisect", item); err != nil {
		t.Fatalf("choose Bisect > %q: %v; menu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// chooseBisectMenuDisabled right-clicks the commit row of hash and verifies
// the item of the Bisect submenu is present but disabled.
func chooseBisectMenuDisabled(t *testing.T, h *testHarness, hash, subject, item string) {
	t.Helper()
	row := commitRowLabel(hash, subject)
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	err := h.ui.ChooseMenuItem("Bisect", item)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Bisect > %q = %v, want a disabled error", item, err)
	}
	h.ui.CloseMenu()
}

// bisectBannerButton returns the accessibility node of one button of the
// bisect banner.
func bisectBannerButton(t *testing.T, h *testHarness, label string) (ui.AccessInfo, bool) {
	t.Helper()
	return h.ui.AccessByRole(ui.RoleButton, label)
}

// assertBisectBanner verifies the bisect banner is rendered as a status
// landmark inside the window, with every button of want present inside it.
func assertBisectBanner(t *testing.T, h *testHarness, want ...string) {
	t.Helper()
	const tol = 0.5
	bar, ok := h.ui.AccessByRole(ui.RoleStatus, "Bisect in progress")
	if !ok {
		t.Fatalf("bisect banner missing; texts=%q", h.ui.Texts())
	}
	if bar.Bounds.W <= 0 || bar.Bounds.X < sidebarWidth-tol || bar.Bounds.X+bar.Bounds.W > harnessWidth-16+tol {
		t.Fatalf("bisect banner bounds %+v outside the content area of the window", bar.Bounds)
	}
	for _, label := range want {
		btn, ok := bisectBannerButton(t, h, label)
		if !ok {
			t.Fatalf("bisect banner button %q missing; texts=%q", label, h.ui.Texts())
		}
		assertInside(t, btn.Bounds, bar.Bounds, "bisect banner button "+label)
	}
}

// assertNoBisectBanner verifies nothing of the bisect banner survives in the
// frame.
func assertNoBisectBanner(t *testing.T, h *testHarness) {
	t.Helper()
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Bisect in progress"); ok {
		t.Fatalf("bisect banner still rendered; texts=%q", h.ui.Texts())
	}
}

// bisectRefs returns the output of for-each-ref over the bisect namespace:
// empty once the bisect state is gone.
func bisectRefs(t *testing.T, repo *gitRepoFixture) string {
	t.Helper()
	return strings.TrimSpace(repo.Git("for-each-ref", "refs/bisect/"))
}

// bisectTestCount composes the banner's left-to-test count exactly as the
// banner specification spells it: singular at one, plural otherwise.
func bisectTestCount(left, steps int) string {
	commits := "commits"
	if left == 1 {
		commits = "commit"
	}
	stepWord := "steps"
	if steps == 1 {
		stepWord = "step"
	}
	return fmt.Sprintf("about %d %s left (%d %s)", left, commits, steps, stepWord)
}

// bisectMarkCountingExecutor counts the git bisect good and bad invocations
// passing through it. Unlike a command log it has no capacity to fill, so a
// long test still counts the marks of its last writes exactly.
type bisectMarkCountingExecutor struct {
	real   git.Executor
	count  atomic.Int64
	resets atomic.Int64
}

func (e *bisectMarkCountingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) >= 2 && args[0] == "bisect" {
		switch args[1] {
		case "good", "bad":
			e.count.Add(1)
		case "reset":
			e.resets.Add(1)
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *bisectMarkCountingExecutor) Describe() string { return e.real.Describe() }

// installBisectMarkCounter wraps the open repository's executor with the
// bisect mark counter. Writes share the repository's executor through the
// shallow copies of the write path, so the wrapper sees every mark the UI
// runs, and the snapshot reads it counts too are filtered out by their
// arguments.
func installBisectMarkCounter(t *testing.T, h *testHarness) *bisectMarkCountingExecutor {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("no open repository to wrap")
	}
	counting := &bisectMarkCountingExecutor{real: repo.Exec}
	repo.Exec = counting
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		repo.Exec = counting.real
	})
	return counting
}

// --- tests ---

// The full bisect cycle runs through the real UI: the context menu starts
// the bisect at the newest commit as bad, the waiting banner asks for the
// good boundary, the oldest commit marks it through the menu, the banner
// buttons mark every commit the search checks out, the completed banner
// names the preset first bad commit, Show Commit selects it in the History
// list, and End Bisect returns to main with no bisect refs left.
func TestBisectUIEndToEnd(t *testing.T) {
	repo := newGitRepo(t, "bisect-end-to-end")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]
	// The fixture's first bad commit is revision 5: the revisions before it
	// test good, revision 5 and everything after tests bad.
	firstBad := hashes[4]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Start: the newest commit is bad.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("starting the bisect failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("state after starting = %q, want bisect", got)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved during waiting: %q, want %q", head, tip)
	}

	// The waiting banner names the missing boundary and offers the marks of
	// the current HEAD, End Bisect included; Good is disabled because HEAD
	// is the bad boundary already.
	if !hasExactText(h.ui, "Bisect started from main. Mark a good commit to start testing.") {
		t.Fatalf("waiting banner copy missing; texts=%q", h.ui.Texts())
	}
	assertBisectBanner(t, h, "Bisect Mark Good", "Bisect Mark Bad", "End Bisect")
	if btn, ok := bisectBannerButton(t, h, "Bisect Mark Good"); !ok || !btn.Disabled {
		t.Fatalf("Bisect Mark Good = %+v found=%v, want present and disabled while HEAD is the bad boundary", btn, ok)
	}
	if btn, ok := bisectBannerButton(t, h, "Bisect Mark Bad"); !ok || btn.Disabled {
		t.Fatalf("Bisect Mark Bad = %+v found=%v, want enabled", btn, ok)
	}

	// The good boundary comes from the menu: the oldest commit is good.
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("marking the good boundary failed: %v", err)
	}
	if p := h.app.session.Snapshot().Bisect; p.Phase != git.BisectSearching {
		t.Fatalf("phase after both boundaries = %q, want searching", p.Phase)
	}

	// Drive the search through the banner buttons: the commit at HEAD tests
	// bad from the preset first bad commit on, good before it.
	singularSeen := false
	for step := 0; step < 16; step++ {
		log := repo.Git("bisect", "log")
		if strings.Contains(log, "first bad commit") {
			break
		}
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		idx := slices.Index(hashes, head)
		if idx < 0 {
			t.Fatalf("bisect checked out %q, no fixture commit", head)
		}
		snap := h.app.session.Snapshot().Bisect
		if snap.Phase != git.BisectSearching {
			t.Fatalf("phase mid-search = %q, want searching", snap.Phase)
		}
		wantText := "Testing " + short7(head) + ": " + bisectTestCount(snap.Left, snap.Steps) + "."
		if !hasExactText(h.ui, wantText) {
			t.Fatalf("searching banner copy missing %q; texts=%q", wantText, h.ui.Texts())
		}
		if snap.Left == 1 {
			singularSeen = true
		}
		assertBisectBanner(t, h, "Bisect Mark Good", "Bisect Mark Bad", "Bisect Skip", "End Bisect")
		label := "Bisect Mark Bad"
		if idx <= 3 {
			label = "Bisect Mark Good"
		}
		if err := h.ui.Click(label); err != nil {
			t.Fatalf("click %s at %q: %v\ntexts=%q", label, head, err, h.ui.Texts())
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("marking %q failed: %v", head, err)
		}
	}
	if !singularSeen {
		t.Fatal("the search never reached exactly one commit left: the singular copy was never exercised")
	}
	if got := strings.TrimSpace(repo.Git("bisect", "log")); !strings.Contains(got, "first bad commit: ["+firstBad+"]") {
		t.Fatalf("bisect log missing the first bad commit %q; log=%q", firstBad, got)
	}

	// The completed banner names the first bad commit with its subject and
	// offers Show Commit and End Bisect instead of the marks.
	wantDone := "First bad commit: " + short7(firstBad) + " revision 5"
	if !hasExactText(h.ui, wantDone) {
		t.Fatalf("completed banner copy missing %q; texts=%q", wantDone, h.ui.Texts())
	}
	assertBisectBanner(t, h, "Bisect Show Commit", "End Bisect")
	for _, gone := range []string{"Bisect Mark Good", "Bisect Mark Bad", "Bisect Skip"} {
		if _, ok := bisectBannerButton(t, h, gone); ok {
			t.Fatalf("completed banner still offers %q; texts=%q", gone, h.ui.Texts())
		}
	}

	// The search has its answer, so the menu's marks of any commit are
	// disabled: git would refuse them the same way.
	chooseBisectMenuDisabled(t, h, firstBad, "revision 5", "Mark as Good")
	chooseBisectMenuDisabled(t, h, firstBad, "revision 5", "Mark as Bad")
	chooseBisectMenuDisabled(t, h, firstBad, "revision 5", "Skip")

	// Show Commit selects the first bad commit in the History list.
	if err := h.ui.Click("Bisect Show Commit"); err != nil {
		t.Fatalf("click Bisect Show Commit: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if hv := &h.app.historyView; hv.sel != firstBad {
		t.Fatalf("history selection after Show Commit = %q, want %q", hv.sel, firstBad)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(firstBad, "revision 5")); !ok || !row.Selected {
		t.Fatalf("first bad commit row access = %+v (found=%v), want Selected=true", row, ok)
	}

	// End Bisect of a completed search asks nothing: HEAD returns to main's
	// tip, the branch is checked out again, and the bisect refs are gone.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the bisect failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after End Bisect = %q, want the branch tip %q", head, tip)
	}
	if branch := gitOutTrim(t, repo.Path(), "symbolic-ref", "--short", "HEAD"); branch != "main" {
		t.Fatalf("HEAD after End Bisect on %q, want main", branch)
	}
	if refs := bisectRefs(t, repo); refs != "" {
		t.Fatalf("bisect refs survived End Bisect: %q", refs)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after End Bisect = %q, want empty", got)
	}
	assertNoBisectBanner(t, h)
}

// Skipping every commit the search checks out ends the bisect without a
// single answer: the banner says so, offers only End Bisect, and the log
// records the ambiguous outcome.
func TestBisectUISkipToAmbiguous(t *testing.T) {
	repo := newGitRepo(t, "bisect-ambiguous")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()

	for step := 0; step < 16; step++ {
		log := repo.Git("bisect", "log")
		if strings.Contains(log, "only skipped commits left to test") {
			break
		}
		if err := h.ui.Click("Bisect Skip"); err != nil {
			t.Fatalf("click Bisect Skip: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("skipping failed: %v", err)
		}
	}

	if !hasExactText(h.ui, "No single first bad commit: only skipped commits are left.") {
		t.Fatalf("ambiguous banner copy missing; texts=%q", h.ui.Texts())
	}
	assertBisectBanner(t, h, "End Bisect")
	for _, gone := range []string{"Bisect Mark Good", "Bisect Mark Bad", "Bisect Skip", "Bisect Show Commit"} {
		if _, ok := bisectBannerButton(t, h, gone); ok {
			t.Fatalf("ambiguous banner still offers %q; texts=%q", gone, h.ui.Texts())
		}
	}
	if got := repo.Git("bisect", "log"); !strings.Contains(got, "only skipped commits left to test") {
		t.Fatalf("bisect log missing the ambiguous outcome: %q", got)
	}

	// Cleanup: the ambiguous banner ends the bisect without a confirmation.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the ambiguous bisect failed: %v", err)
	}
	assertNoBisectBanner(t, h)
}

// The menu and the banner follow the busy state and other operations: the
// Start items disable while another operation is in progress, every banner
// button disables while a write runs, and the marks of a finished search
// disable in the menu.
func TestBisectUIDisabledStates(t *testing.T) {
	repo := newGitRepo(t, "bisect-disabled")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// While another operation — a merge — is in progress, both Start items
	// are disabled.
	repo.Git("branch", "side", oldest)
	repo.WriteFile("other.txt", "other\n")
	repo.Git("add", "--", "other.txt")
	repo.Git("commit", "-m", "tip extra")
	repo.Checkout("side")
	repo.WriteFile("conflict.txt", "side\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "side edits")
	repo.Checkout("main")
	repo.WriteFile("conflict.txt", "main\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "main edits")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "side"); err == nil {
		t.Fatalf("conflicting merge unexpectedly succeeded: %s", out)
	}
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.State; got != "merge" {
		t.Fatalf("fixture: state = %q, want merge", got)
	}
	chooseBisectMenuDisabled(t, h, head, "main edits", "Start Bisect: This Commit Is Bad")
	chooseBisectMenuDisabled(t, h, head, "main edits", "Start Bisect: This Commit Is Good")

	// End the merge and build a fresh linear tip history for the busy part:
	// the merge machinery is only the in-progress operation of the first part.
	repo.Git("merge", "--abort")
	repo.Git("reset", "--hard", "-q", tip)
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after aborting the merge = %q, want empty", got)
	}

	// Start the bisect and hold the mark of the good boundary: while the
	// write is busy every banner button is disabled.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("starting the bisect failed: %v", err)
	}
	h.queue.PauseWorkers()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the mark worker is held")
	}
	for _, label := range []string{"Bisect Mark Good", "Bisect Mark Bad", "End Bisect"} {
		if btn, ok := bisectBannerButton(t, h, label); !ok || !btn.Disabled {
			t.Fatalf("%s while busy = %+v found=%v, want present and disabled", label, btn, ok)
		}
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the held mark failed after release: %v", err)
	}

	// Cleanup: end the bisect through the CLI so the next test starts clean.
	repo.Git("bisect", "reset")
	h.app.session.Reload()
	h.drain()
}

// End Bisect of a bisect still searching asks first: the confirmation names
// the branch the reset returns to and warns about the lost marks, Cancel
// leaves everything untouched, Enter confirms because the operation loses
// no user data, and a completed search ends without asking at all.
func TestBisectUIEndConfirmation(t *testing.T) {
	repo := newGitRepo(t, "bisect-end-confirm")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectSearching {
		t.Fatalf("fixture: phase = %q, want searching", got)
	}

	// The confirmation opens, names the return target, and warns about the
	// marks; Cancel keeps the bisect exactly as it is.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if framedDialogs != 1 {
		t.Fatalf("framedDialogs on History with End confirmation open = %d, want 1", framedDialogs)
	}
	if !hasExactText(h.ui, "End bisect?") {
		t.Fatalf("end confirmation missing its title; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Return to main") {
		t.Fatalf("end confirmation missing the return target; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("marks") {
		t.Fatalf("end confirmation missing the marks warning; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("state after Cancel = %q, want bisect", got)
	}
	if refs := bisectRefs(t, repo); !strings.Contains(refs, "refs/bisect/bad") {
		t.Fatalf("bisect refs gone after Cancel: %q", refs)
	}

	// Enter confirms: the primary button is not destructive, so the key is
	// its shortcut.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect again: %v", err)
	}
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the bisect failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after the confirmed end = %q, want %q", head, tip)
	}
	if refs := bisectRefs(t, repo); refs != "" {
		t.Fatalf("bisect refs survived the confirmed end: %q", refs)
	}
	assertNoBisectBanner(t, h)

	// A completed search ends without asking: driving one to completion in
	// the terminal and refreshing, the click resets immediately — no dialog
	// title ever renders.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	for step := 0; step < 16; step++ {
		log := repo.Git("bisect", "log")
		if strings.Contains(log, "first bad commit") {
			break
		}
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		idx := slices.Index(hashes, head)
		if idx < 0 {
			t.Fatalf("bisect checked out %q, no fixture commit", head)
		}
		if idx <= 3 {
			repo.Git("bisect", "good")
		} else {
			repo.Git("bisect", "bad")
		}
	}
	if got := repo.Git("bisect", "log"); !strings.Contains(got, "first bad commit") {
		t.Fatalf("fixture: the terminal-driven bisect never completed: %q", got)
	}
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectCompleted {
		t.Fatalf("fixture: phase = %q, want completed", got)
	}
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect of the completed search: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the completed search failed: %v", err)
	}
	if hasExactText(h.ui, "End bisect?") {
		t.Fatal("the completed search asked for a confirmation it must not ask")
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after the completed end = %q, want %q", head, tip)
	}
	if refs := bisectRefs(t, repo); refs != "" {
		t.Fatalf("bisect refs survived the completed end: %q", refs)
	}
	assertNoBisectBanner(t, h)
}

// A bisect started in the terminal with custom terms is driven in its own
// words: the banner buttons and the menu items show the pair, and the
// commands they run are the words git accepts — never good or bad, which
// the custom-terms bisect refuses.
func TestBisectUICustomTerms(t *testing.T) {
	repo := newGitRepo(t, "bisect-custom-terms")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	repo.Git("bisect", "start", "--term-old=fast", "--term-new=slow")
	repo.Git("bisect", "slow", tip)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("state with the terminal-started bisect = %q, want bisect", got)
	}

	// The banner offers the custom words capitalized; the good boundary
	// marks through the menu item of the custom word.
	assertBisectBanner(t, h, "Bisect Mark Fast", "Bisect Mark Slow", "End Bisect")
	if !h.ui.HasText("Mark a fast commit to start testing.") {
		t.Fatalf("waiting copy does not use the custom good term; texts=%q", h.ui.Texts())
	}
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Fast")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("marking the good boundary with the custom term failed: %v", err)
	}
	if got := repo.Git("bisect", "log"); !strings.Contains(got, "git bisect fast "+oldest) {
		t.Fatalf("bisect log missing the custom-term mark: %q", got)
	}

	// The banner buttons of the searching phase speak the custom words too,
	// and driving the search all the way through reaches the completed banner
	// with the custom bad term and Show Commit.
	if p := h.app.session.Snapshot().Bisect; p.Phase != git.BisectSearching {
		t.Fatalf("phase after both boundaries = %q, want searching", p.Phase)
	}
	firstSlow := hashes[4]
	for step := 0; step < 16; step++ {
		if h.app.session.Snapshot().Bisect.Phase == git.BisectCompleted {
			break
		}
		assertBisectBanner(t, h, "Bisect Mark Fast", "Bisect Mark Slow", "Bisect Skip", "End Bisect")
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		idx := slices.Index(hashes, head)
		if idx < 0 {
			t.Fatalf("bisect checked out %q, no fixture commit", head)
		}
		label := "Bisect Mark Slow"
		word := "slow"
		if idx <= 3 {
			label = "Bisect Mark Fast"
			word = "fast"
		}
		if err := h.ui.Click(label); err != nil {
			t.Fatalf("click %s: %v\ntexts=%q", label, err, h.ui.Texts())
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("marking through the custom-word button failed: %v", err)
		}
		if got := repo.Git("bisect", "log"); !strings.Contains(got, "git bisect "+word) {
			t.Fatalf("bisect log missing a mark in the custom word %q: %q", word, got)
		}
	}
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectCompleted {
		t.Fatalf("custom-terms phase after search = %q, want completed", got)
	}
	wantDone := "First slow commit: " + short7(firstSlow) + " revision 5"
	if !hasExactText(h.ui, wantDone) {
		t.Fatalf("custom-terms completed copy missing %q; texts=%q", wantDone, h.ui.Texts())
	}
	assertBisectBanner(t, h, "Bisect Show Commit", "End Bisect")

	// End Bisect of the completed custom-terms search resets without asking.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect after custom-terms completion: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending custom-terms bisect failed: %v", err)
	}
	assertNoBisectBanner(t, h)
}

// The banner's marks are guarded against the repository moving underneath:
// after the terminal resets the bisect the banner still shows, clicking its
// Good button runs no git bisect good at all, and the refusal explains
// itself in the toolbar error.
func TestBisectUIGuardTerminalReset(t *testing.T) {
	repo := newGitRepo(t, "bisect-guard-reset")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	marks := installBisectMarkCounter(t, h)

	// Start and bound the bisect so the banner offers its marks.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectSearching {
		t.Fatalf("fixture: phase = %q, want searching", got)
	}

	// Positive control: one banner mark runs exactly one git bisect good or
	// bad command.
	countBisectMarks := func() int {
		return int(marks.count.Load())
	}
	before := countBisectMarks()
	head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
	idx := slices.Index(hashes, head)
	label := "Bisect Mark Bad"
	if idx <= 3 {
		label = "Bisect Mark Good"
	}
	if err := h.ui.Click(label); err != nil {
		t.Fatalf("click the control mark %s: %v\ntexts=%q", label, err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the control mark failed: %v", err)
	}
	if got := countBisectMarks(); got != before+1 {
		t.Fatalf("control: bisect marks after one banner click = %d, want %d", got, before+1)
	}

	// The terminal resets the bisect underneath the still-visible banner.
	// Clicking Good now must refuse before git ever runs: the marks count
	// stays, the refusal explains itself, and the repository is untouched.
	repo.Git("bisect", "reset")
	marksBefore := countBisectMarks()
	if err := h.ui.Click("Bisect Mark Good"); err != nil {
		t.Fatalf("click Bisect Mark Good on the stale banner: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if got := countBisectMarks(); got != marksBefore {
		t.Fatalf("bisect marks after the stale click = %d, want %d — a git bisect mark ran", got, marksBefore)
	}
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("no action error after the stale click: the guard ran the mark or failed silently")
	}
	if refs := bisectRefs(t, repo); refs != "" {
		t.Fatalf("bisect refs appeared after the refused click: %q", refs)
	}
}

// Local changes that would be overwritten stop the checkout the next mark
// needs: git refuses, the error shows verbatim, every byte of the working
// tree survives, and the bisect keeps both its state and the marks already
// made — nothing is forced or stashed away.
func TestBisectUILocalChangesBlockCheckout(t *testing.T) {
	repo := newGitRepo(t, "bisect-local-changes")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("starting the bisect failed: %v", err)
	}

	// f.txt differs across the history, so a local edit of it blocks the
	// checkout the good boundary would need.
	repo.WriteFile("f.txt", "local edit in the way\n")
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("no action error: the checkout was forced past the local changes")
	}
	if !strings.Contains(err.Error(), "local changes") && !strings.Contains(err.Error(), "overwritten") {
		t.Fatalf("action error missing git's own wording: %q", err)
	}
	assertFileBytes(t, repo, "f.txt", "local edit in the way\n")
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved by the refused mark: %q, want %q", head, tip)
	}
	// Git records the mark even when the checkout of the next step fails:
	// the bisect keeps it, the banner stays, and nothing is lost.
	if got := repo.Git("bisect", "log"); !strings.Contains(got, "git bisect good "+oldest) {
		t.Fatalf("bisect log lost the good mark: %q", got)
	}
	if refs := bisectRefs(t, repo); !strings.Contains(refs, "refs/bisect/bad") || !strings.Contains(refs, "refs/bisect/good-") {
		t.Fatalf("bisect refs incomplete after the refused checkout: %q", refs)
	}
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("state after the refused checkout = %q, want bisect", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Bisect in progress"); !ok {
		t.Fatalf("bisect banner gone after the refused checkout; texts=%q", h.ui.Texts())
	}

	// Cleanup: drop the edit, end the bisect.
	repo.Git("checkout", "--", "f.txt")
	repo.Git("bisect", "reset")
	h.app.session.Reload()
	h.drain()
}

// A bisect started or ended in the terminal is picked up by the next
// automatic refresh: the banner appears with the searching progress once
// the poll notices the state change, and disappears again after the reset.
func TestBisectUIAutoRefresh(t *testing.T) {
	repo := newGitRepo(t, "bisect-auto-refresh")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())
	openHistoryPageAfterLoad(t, h)

	// The terminal starts and bounds the bisect; the next refresh after the
	// interval picks the state change up and the banner appears.
	repo.Git("bisect", "start")
	repo.Git("bisect", "bad", tip)
	repo.Git("bisect", "good", oldest)
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("state after the refresh = %q, want bisect", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Bisect in progress"); !ok {
		t.Fatalf("bisect banner missing after the refresh; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Testing ") {
		t.Fatalf("searching copy missing after the refresh; texts=%q", h.ui.Texts())
	}

	// The terminal resets the bisect; the next refresh drops the banner.
	repo.Git("bisect", "reset")
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after the reset refresh = %q, want empty", got)
	}
	assertNoBisectBanner(t, h)
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after the reset = %q, want %q", head, tip)
	}
}

// Over a real SSH connection the whole cycle works: the context menu starts
// the bisect and marks the boundary, the banner buttons drive the search to
// its answer, and End Bisect returns the server's repository to main with
// no bisect state left.
func TestBisectUIEndToEndLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	hashes := remoteBisectFixture(t, srv, repo.Path, 8)
	tip, oldest := hashes[7], hashes[0]
	firstBad := hashes[4]

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("starting the bisect over SSH failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != tip {
		t.Fatalf("server HEAD during waiting = %q, want %q", got, tip)
	}
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("marking the good boundary over SSH failed: %v", err)
	}

	for step := 0; step < 16; step++ {
		log := srv.RunGit(t, repo.Path, "bisect", "log")
		if strings.Contains(log, "first bad commit") {
			break
		}
		head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
		idx := slices.Index(hashes, head)
		if idx < 0 {
			t.Fatalf("server bisect checked out %q, no fixture commit", head)
		}
		label := "Bisect Mark Bad"
		if idx <= 3 {
			label = "Bisect Mark Good"
		}
		if err := h.ui.Click(label); err != nil {
			t.Fatalf("click %s over SSH: %v\ntexts=%q", label, err, h.ui.Texts())
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("marking %q over SSH failed: %v", head, err)
		}
	}
	if got := srv.RunGit(t, repo.Path, "bisect", "log"); !strings.Contains(got, "first bad commit: ["+firstBad+"]") {
		t.Fatalf("server bisect log missing the first bad commit %q: %q", firstBad, got)
	}
	if !hasExactText(h.ui, "First bad commit: "+short7(firstBad)+" revision 5") {
		t.Fatalf("completed banner missing over SSH; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Bisect Show Commit"); err != nil {
		t.Fatalf("click Bisect Show Commit over SSH: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if hv := &h.app.historyView; hv.sel != firstBad {
		t.Fatalf("SSH history selection after Show Commit = %q, want %q", hv.sel, firstBad)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(firstBad, "revision 5")); !ok || !row.Selected {
		t.Fatalf("SSH first bad commit row access = %+v (found=%v), want Selected=true", row, ok)
	}

	// The completed search ends without a confirmation: the server returns
	// to main with no bisect refs and no leftover state.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect over SSH: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the bisect over SSH failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != tip {
		t.Fatalf("server HEAD after End Bisect = %q, want %q", got, tip)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "symbolic-ref", "--short", "HEAD")); got != "main" {
		t.Fatalf("server HEAD after End Bisect on %q, want main", got)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "for-each-ref", "refs/bisect/")); got != "" {
		t.Fatalf("server bisect refs survived End Bisect: %q", got)
	}
	if got := h.app.session.Snapshot().Status.State; got != "" {
		t.Fatalf("state after End Bisect = %q, want empty", got)
	}
	assertNoBisectBanner(t, h)
}

// Ending a bisect whose way back is blocked by local changes fails with
// git's own error: nothing is forced, the bisect and its marks survive, and
// the banner stays. Clearing the file ends it cleanly through the same
// confirmation.
func TestBisectUIEndFailureKeepsState(t *testing.T) {
	repo := newGitRepo(t, "bisect-end-failure")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectSearching {
		t.Fatalf("fixture: phase = %q, want searching", got)
	}
	midHead := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")

	// f.txt differs at every revision, so a local edit of it blocks the
	// checkout the reset needs back to the branch.
	repo.WriteFile("f.txt", "local edit blocking the way back\n")
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm End Bisect"); err != nil {
		t.Fatalf("click Confirm End Bisect: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("no action error: the reset was forced past the local changes")
	}
	if !strings.Contains(err.Error(), "local changes") && !strings.Contains(err.Error(), "overwritten") {
		t.Fatalf("action error missing git's own wording: %q", err)
	}
	assertFileBytes(t, repo, "f.txt", "local edit blocking the way back\n")
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != midHead {
		t.Fatalf("HEAD moved by the refused reset: %q, want %q", head, midHead)
	}
	if refs := bisectRefs(t, repo); !strings.Contains(refs, "refs/bisect/bad") {
		t.Fatalf("bisect refs gone after the refused reset: %q", refs)
	}
	if got := h.app.session.Snapshot().Status.State; got != "bisect" {
		t.Fatalf("state after the refused reset = %q, want bisect", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Bisect in progress"); !ok {
		t.Fatalf("bisect banner gone after the refused reset; texts=%q", h.ui.Texts())
	}

	// Clearing the file ends the bisect through the same confirmation.
	repo.Git("checkout", "--", "f.txt")
	h.app.session.Reload()
	h.drain()
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm End Bisect"); err != nil {
		t.Fatalf("click Confirm End Bisect again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("ending the cleared bisect failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after the cleared end = %q, want %q", head, tip)
	}
	assertNoBisectBanner(t, h)
}

// The banner is the bisect's home on both pages it tops: on the Local
// Changes page it shows the same progress, mounts the End Bisect confirmation
// once per frame (never colliding with History), lets Enter confirm it,
// drops the confirmation draft on repository switch, and jumps back to
// History when Show Commit is clicked from a completed bisect.
func TestBisectUIBannerOnChangesPage(t *testing.T) {
	repo := newGitRepo(t, "bisect-changes-page")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest, firstBad := hashes[7], hashes[0], hashes[4]
	otherRepo := newGitRepo(t, "bisect-changes-other")
	otherRepo.CommitFile("other.txt", "other\n", "other commit")

	h := newTestApp(t, otherRepo.StoreRepo())
	openHistoryPage(t, h, repo.StoreRepo())
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()

	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()
	if !h.ui.HasText("Testing ") {
		t.Fatalf("searching copy missing on the Changes page; texts=%q", h.ui.Texts())
	}
	assertBisectBanner(t, h, "Bisect Mark Good", "Bisect Mark Bad", "Bisect Skip", "End Bisect")
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect on the Changes page: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if framedDialogs != 1 {
		t.Fatalf("framedDialogs on Local Changes with End confirmation open = %d, want 1", framedDialogs)
	}
	if !hasExactText(h.ui, "End bisect?") {
		t.Fatalf("end confirmation missing on the Changes page; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if hasExactText(h.ui, "End bisect?") {
		t.Fatal("end confirmation survived its Cancel")
	}
	if refs := bisectRefs(t, repo); !strings.Contains(refs, "refs/bisect/bad") {
		t.Fatalf("bisect refs gone after Cancel: %q", refs)
	}

	// Switching repositories while the End Bisect confirmation is open drops
	// the draft so nothing carries over onto the next repository or back.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("reopen End Bisect on Changes page: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "End bisect?") || framedDialogs != 1 {
		t.Fatalf("reopened confirmation missing or duplicate (framedDialogs=%d); texts=%q", framedDialogs, h.ui.Texts())
	}
	savedOther, ok := h.store.Get(h.store.Repos()[0].ID)
	if !ok {
		t.Fatal("second repository missing from store")
	}
	h.app.openRepo(savedOther)
	h.ui.Frame()
	h.drain()
	st := bisectUI(h.app)
	if st.endOpen || st.endStarted != "" || st.endTarget != (bisectIdentity{}) {
		t.Fatalf("end confirmation draft survived repo switch: %+v", st)
	}
	if framedDialogs != 0 || hasExactText(h.ui, "End bisect?") {
		t.Fatalf("end confirmation still rendered after repo switch (framedDialogs=%d)", framedDialogs)
	}

	// Reopen the bisecting repo on Local Changes: Enter confirms the End
	// Bisect dialog and resets back to main.
	openHistoryPage(t, h, repo.StoreRepo())
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes after returning: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect for Enter confirm on Changes page: %v", err)
	}
	h.ui.Frame()
	if framedDialogs != 1 {
		t.Fatalf("framedDialogs before Enter on Changes page = %d, want 1", framedDialogs)
	}
	h.ui.Key(0, ui.KeyEnter)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("confirming End Bisect with Enter on Changes page failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after Enter confirm on Changes page = %q, want %q", head, tip)
	}
	if refs := bisectRefs(t, repo); refs != "" {
		t.Fatalf("bisect refs survived Enter confirm on Changes page: %q", refs)
	}
	assertNoBisectBanner(t, h)

	// Drive a completed bisect in the terminal while sitting on Local Changes:
	// clicking Show Commit must switch the page to History and select the
	// first bad commit.
	repo.Git("bisect", "start")
	repo.Git("bisect", "bad", tip)
	repo.Git("bisect", "good", oldest)
	for step := 0; step < 16; step++ {
		if strings.Contains(repo.Git("bisect", "log"), "first bad commit") {
			break
		}
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		if slices.Index(hashes, head) <= 3 {
			repo.Git("bisect", "good")
		} else {
			repo.Git("bisect", "bad")
		}
	}
	h.app.session.Reload()
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("fixture: expected pageChanges before Show Commit, got %v", h.app.route.page)
	}
	if err := h.ui.Click("Bisect Show Commit"); err != nil {
		t.Fatalf("click Bisect Show Commit on Changes page: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if h.app.route.page != pageHistory {
		t.Fatalf("route page after Show Commit from Changes = %v, want pageHistory", h.app.route.page)
	}
	if hv := &h.app.historyView; hv.sel != firstBad {
		t.Fatalf("history selection after Show Commit from Changes = %q, want %q", hv.sel, firstBad)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, commitRowLabel(firstBad, "revision 5")); !ok || !row.Selected {
		t.Fatalf("first bad commit row after Show Commit from Changes = %+v (found=%v), want Selected=true", row, ok)
	}

	// Cleanup: end the bisect cleanly.
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect cleanup: %v", err)
	}
	h.drain()
	assertNoBisectBanner(t, h)
}

// Starting a bisect from the good boundary leaves HEAD on main, tells the
// user to mark a bad commit, keeps both Good and Bad enabled because HEAD is
// not the bad boundary, and enters searching once Bad is clicked.
func TestBisectUIStartGoodBoundary(t *testing.T) {
	repo := newGitRepo(t, "bisect-start-good")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	chooseBisectMenu(t, h, oldest, "revision 1", "Start Bisect: This Commit Is Good")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("starting bisect with good boundary failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD moved during waiting after good boundary: %q, want %q", head, tip)
	}
	if !hasExactText(h.ui, "Bisect started from main. Mark a bad commit to start testing.") {
		t.Fatalf("waiting copy missing bad-boundary guidance; texts=%q", h.ui.Texts())
	}
	assertBisectBanner(t, h, "Bisect Mark Good", "Bisect Mark Bad", "End Bisect")
	if btn, ok := bisectBannerButton(t, h, "Bisect Mark Good"); !ok || btn.Disabled {
		t.Fatalf("Bisect Mark Good after good start = %+v found=%v, want enabled", btn, ok)
	}
	if btn, ok := bisectBannerButton(t, h, "Bisect Mark Bad"); !ok || btn.Disabled {
		t.Fatalf("Bisect Mark Bad after good start = %+v found=%v, want enabled", btn, ok)
	}

	// Marking current HEAD (tip) bad from the banner provides the second
	// boundary and starts searching.
	if err := h.ui.Click("Bisect Mark Bad"); err != nil {
		t.Fatalf("click Bisect Mark Bad: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("marking HEAD bad failed: %v", err)
	}
	if p := h.app.session.Snapshot().Bisect; p.Phase != git.BisectSearching {
		t.Fatalf("phase after both boundaries = %q, want searching", p.Phase)
	}

	repo.Git("bisect", "reset")
	h.app.session.Reload()
	h.drain()
}

// End Bisect relaxes its guard to bisect identity (active, same Started,
// same terms): checking out another commit in the terminal still lets End
// Bisect reset back to the original branch, whereas resetting and starting a
// different bisect in the terminal causes End Bisect to refuse without
// running git bisect reset.
func TestBisectUIEndRelaxedGuard(t *testing.T) {
	repo := newGitRepo(t, "bisect-end-relaxed-guard")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]
	repo.Git("branch", "other", hashes[6])

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	counter := installBisectMarkCounter(t, h)

	// Part 1: drive to completed, then check out a different commit in the
	// terminal (HEAD changes underneath). End Bisect still succeeds and
	// returns to main.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	for step := 0; step < 16; step++ {
		if strings.Contains(repo.Git("bisect", "log"), "first bad commit") {
			break
		}
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		if slices.Index(hashes, head) <= 3 {
			repo.Git("bisect", "good")
		} else {
			repo.Git("bisect", "bad")
		}
	}
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectCompleted {
		t.Fatalf("fixture: phase = %q, want completed", got)
	}
	repo.Git("checkout", "-q", hashes[1])
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("click End Bisect after terminal checkout: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("End Bisect after terminal checkout failed: %v", err)
	}
	if head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD"); head != tip {
		t.Fatalf("HEAD after End Bisect = %q, want %q", head, tip)
	}
	if branch := gitOutTrim(t, repo.Path(), "symbolic-ref", "--short", "HEAD"); branch != "main" {
		t.Fatalf("branch after End Bisect = %q, want main", branch)
	}
	if refs := bisectRefs(t, repo); refs != "" {
		t.Fatalf("bisect refs survived End Bisect: %q", refs)
	}

	// Part 2a: start a bisect on main (searching), then in the terminal reset
	// and start a new bisect from branch "other" (Started differs). End Bisect
	// must refuse without running git bisect reset.
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("open End confirmation before terminal replacement: %v", err)
	}
	h.ui.Frame()

	repo.Git("bisect", "reset")
	repo.Git("checkout", "-q", "other")
	repo.Git("bisect", "start")
	repo.Git("bisect", "bad", hashes[6])

	resetsBefore := counter.resets.Load()
	if err := h.ui.Click("Confirm End Bisect"); err != nil {
		t.Fatalf("click Confirm End Bisect on stale confirmation: %v", err)
	}
	h.drain()
	if got := counter.resets.Load(); got != resetsBefore {
		t.Fatalf("git bisect reset count = %d, want %d (must not run on new bisect)", got, resetsBefore)
	}
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("expected error refusing End Bisect on a different bisect (Started changed)")
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "--verify", "refs/bisect/bad")); got != hashes[6] {
		t.Fatalf("new bisect bad ref changed: %q, want %q", got, hashes[6])
	}

	// Part 2b: reset back to main, start a bisect with default terms, then in
	// the terminal reset and start a new bisect on main with custom terms.
	// End Bisect must refuse without running git bisect reset.
	repo.Git("bisect", "reset")
	repo.Git("checkout", "-q", "main")
	h.app.session.Reload()
	h.drain()
	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if err := h.ui.Click("End Bisect"); err != nil {
		t.Fatalf("open End confirmation before custom-term replacement: %v", err)
	}
	h.ui.Frame()

	repo.Git("bisect", "reset")
	repo.Git("bisect", "start", "--term-old=fast", "--term-new=slow")
	repo.Git("bisect", "slow", tip)

	resetsBefore = counter.resets.Load()
	if err := h.ui.Click("Confirm End Bisect"); err != nil {
		t.Fatalf("click Confirm End Bisect on term-changed replacement: %v", err)
	}
	h.drain()
	if got := counter.resets.Load(); got != resetsBefore {
		t.Fatalf("git bisect reset count after term change = %d, want %d", got, resetsBefore)
	}
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("expected error refusing End Bisect when terms changed")
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "--verify", "refs/bisect/slow")); got != tip {
		t.Fatalf("custom-term bisect bad ref lost: %q, want %q", got, tip)
	}

	repo.Git("bisect", "reset")
	h.app.session.Reload()
	h.drain()
}

// Choosing a context-menu bisect mark after the bisect already finished in
// the terminal is refused by markBisectCommitWithGuard without executing
// git bisect good/bad.
func TestBisectUIMenuMarkGuardFinished(t *testing.T) {
	repo := newGitRepo(t, "bisect-menu-guard-finished")
	hashes := bisectLinearFixture(t, repo, 8)
	tip, oldest := hashes[7], hashes[0]

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	counter := installBisectMarkCounter(t, h)

	chooseBisectMenu(t, h, tip, "revision 8", "Start Bisect: This Commit Is Bad")
	h.drain()
	chooseBisectMenu(t, h, oldest, "revision 1", "Mark as Good")
	h.drain()
	if got := h.app.session.Snapshot().Bisect.Phase; got != git.BisectSearching {
		t.Fatalf("fixture: phase = %q, want searching", got)
	}

	// Finish the bisect in the terminal without refreshing the UI so the
	// context menu still shows enabled Mark as Good.
	for step := 0; step < 16; step++ {
		if strings.Contains(repo.Git("bisect", "log"), "first bad commit") {
			break
		}
		head := gitOutTrim(t, repo.Path(), "rev-parse", "HEAD")
		if slices.Index(hashes, head) <= 3 {
			repo.Git("bisect", "good")
		} else {
			repo.Git("bisect", "bad")
		}
	}

	marksBefore := counter.count.Load()
	chooseBisectMenu(t, h, hashes[2], "revision 3", "Mark as Good")
	h.drain()
	if got := counter.count.Load(); got != marksBefore {
		t.Fatalf("git bisect mark count = %d, want %d — menu mark ran on a finished bisect", got, marksBefore)
	}
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("expected guard error when marking a commit after bisect finished")
	}

	repo.Git("bisect", "reset")
	h.app.session.Reload()
	h.drain()
}

// remoteBisectFixture builds the linear revision history on the server,
// returning the commit hashes oldest first.
func remoteBisectFixture(t *testing.T, srv *sshtest.Target, dir string, n int) []string {
	t.Helper()
	hashes := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		body := fmt.Sprintf("revision %d\n", i)
		hashes = append(hashes, remoteCommitFile(t, srv, dir, "f.txt", body, fmt.Sprintf("revision %d", i)))
	}
	return hashes
}
