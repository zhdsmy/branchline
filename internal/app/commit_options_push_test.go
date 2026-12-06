package app

// UI tests of Push After Commit: the toggled menu item persists in the
// store, renames the Commit button, and chains the quick push behind a
// successful commit — never behind a failed one, never with force, and
// with the validation errors of Quick Push itself when the push cannot run.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// popoverPresentation re-drives a harness's tester with the window drawing
// its own menus, as newCommitOptionsTestApp builds it. Testers created
// through other constructors — the shared-store one — swap theirs in the
// same way.
func popoverPresentation(t *testing.T, h *testHarness) {
	t.Helper()
	h.ui = ui.NewTester(func(c *ui.Context) {
		c.SetMenuPresentation(ui.PopoverMenus)
		instantView(h.app.view)(c)
	}, 1200, 800)
	h.ui.Frame()
}

// newRecordedCommitOptionsApp builds the popover-menus harness with an
// executor-level record of every git invocation: push counting reads the
// record, never the 64-entry command log these flows overflow.
func newRecordedCommitOptionsApp(t *testing.T) (*testHarness, *commandRecorder) {
	t.Helper()
	rec := &commandRecorder{}
	h := newCommitOptionsTestApp(t)
	closeSync(t, h)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	return h, rec
}

// openPushAfterHarness opens the fixture in the recorded harness and waits
// out the repository load and the commit box's reads.
func openPushAfterHarness(t *testing.T, f *gitRepoFixture) (*testHarness, *commandRecorder) {
	t.Helper()
	h, rec := newRecordedCommitOptionsApp(t)
	h.openRepo(f.StoreRepo())
	h.drain()
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	return h, rec
}

// togglePushAfterCommit opens the Options menu and chooses its Push After
// Commit item.
func togglePushAfterCommit(t *testing.T, h *testHarness) {
	t.Helper()
	openCommitOptionsMenu(t, h)
	if err := h.ui.ChooseMenuItem("Push After Commit"); err != nil {
		t.Fatalf("choose Push After Commit: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
}

// commitThroughBox stages work.txt, types the message and clicks the commit
// button — its label Commit or Commit and Push by the preference — and
// returns nothing before the click lands.
func commitThroughBox(t *testing.T, h *testHarness, message string) {
	t.Helper()
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, message)
	button := "Commit"
	if h.store.Settings().PushAfterCommit {
		button = "Commit and Push"
	}
	mustClick(t, h, button)
}

// drainCommitAndPush waits out the commit and the push the pending trigger
// starts in the first frame after the commit's reload settles. The first
// drain's trailing frame is what fires it, so the push worker exists only
// in the second drain.
func drainCommitAndPush(t *testing.T, h *testHarness) {
	t.Helper()
	h.drain()
	h.drain()
	if h.app.session.Busy() {
		t.Fatal("session still busy after two drains")
	}
}

// countPushInvocations counts the git push runs the recorder saw.
func countPushInvocations(rec *commandRecorder) int {
	return rec.countInvocations(func(args []string) bool {
		return gitSubcommandIs(args, "push")
	})
}

// pushInvocationArgs returns the argument lists of the pushes the recorder
// saw.
func pushInvocationArgs(rec *commandRecorder) [][]string {
	return quickPushRecordedPushes(rec)
}

// The toggle renames the Commit button, a commit through it lands on the
// remote tracking branch as the quick push puts it there, and nothing ever
// force-pushes.
func TestPushAfterCommitPushesUpstream(t *testing.T) {
	repo := newGitRepo(t, "cb-push-upstream")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "work\n")

	h, rec := openPushAfterHarness(t, repo)

	// Untoggled, the button reads Commit and a commit stays local.
	commitThroughBox(t, h, "local only work")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("plain commit failed: %v", err)
	}
	localOnly := headOf(t, repo)
	if countPushInvocations(rec) != 0 {
		t.Fatalf("an untoggled commit pushed: %v", pushInvocationArgs(rec))
	}

	// The toggle renames the button in both its text and its accessible
	// name; the plain name is gone.
	togglePushAfterCommit(t, h)
	changesAccessButton(t, h, "Commit and Push")
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Commit"); ok {
		t.Fatal("the plain Commit button still shows with Push After Commit on")
	}

	// The next commit lands on the remote as quick push puts it there. The
	// write happens behind the app's back, so the snapshot reloads first.
	repo.WriteFile("work.txt", "more work\n")
	h.app.session.Reload()
	h.drain()
	commitThroughBox(t, h, "pushed work")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit with push failed: %v", err)
	}
	head := headOf(t, repo)
	if head == localOnly {
		t.Fatal("fixture: the second commit never landed")
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("bare refs/heads/main = %q, want the commit %q — the push behind the commit never ran or never finished", got, head)
	}
	pushes := pushInvocationArgs(rec)
	if len(pushes) != 1 {
		t.Fatalf("recorded %d pushes, want exactly one: %v", len(pushes), pushes)
	}
	for _, arg := range pushes[0] {
		if strings.HasPrefix(arg, "--force") {
			t.Fatalf("the push behind a commit forced: %q", strings.Join(pushes[0], " "))
		}
	}

	// Untoggling restores the plain button, and the next commit stays local
	// again.
	togglePushAfterCommit(t, h)
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Commit and Push"); ok {
		t.Fatal("Commit and Push still shows after untoggling")
	}
	changesAccessButton(t, h, "Commit")
	repo.WriteFile("work.txt", "quiet work\n")
	h.app.session.Reload()
	h.drain()
	quietBefore := headOf(t, repo)
	commitThroughBox(t, h, "quiet work")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("quiet commit failed: %v", err)
	}
	if quiet := headOf(t, repo); quiet == quietBefore {
		t.Fatal("fixture: the quiet commit never landed")
	}
	if count := countPushInvocations(rec); count != 1 {
		t.Fatalf("the untoggled commit pushed: %d pushes total, want the one of the toggled commit", count)
	}
}

// The choice persists in the store: a new app over the same store file
// opens with Push After Commit still on.
func TestPushAfterCommitPersistsAcrossRestart(t *testing.T) {
	repo := newGitRepo(t, "cb-push-persist")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("work.txt", "work\n")

	storePath := filepath.Join(t.TempDir(), "repositories.json")
	h := newTestAppAtStore(t, storePath)
	popoverPresentation(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.drain()

	if h.store.Settings().PushAfterCommit {
		t.Fatal("fixture: Push After Commit starts on")
	}
	togglePushAfterCommit(t, h)
	if !h.store.Settings().PushAfterCommit {
		t.Fatal("choosing Push After Commit did not persist in the store")
	}

	h2 := newTestAppAtStore(t, storePath)
	popoverPresentation(t, h2)
	if !h2.store.Settings().PushAfterCommit {
		t.Fatal("a new app over the same store lost the Push After Commit choice")
	}
	h2.openRepo(repo.StoreRepo())
	h2.drain()
	h2.drain()
	changesAccessButton(t, h2, "Commit and Push")
}

// A branch without an upstream publishes to the default remote under its
// own name with upstream tracking, exactly as the standalone quick push.
func TestPushAfterCommitNoUpstreamSetsUpstream(t *testing.T) {
	repo := newGitRepo(t, "cb-push-publish")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	// Drop the upstream AddBareRemote set up: the branch must publish.
	repo.Git("config", "--unset", "branch.main.remote")
	repo.Git("config", "--unset", "branch.main.merge")
	repo.WriteFile("work.txt", "work\n")

	h, rec := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	commitThroughBox(t, h, "published work")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit with push failed: %v", err)
	}
	head := headOf(t, repo)
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("bare refs/heads/main = %q, want the published %q", got, head)
	}
	if up := strings.TrimSpace(repo.Git("rev-parse", "--abbrev-ref", "main@{upstream}")); up != "origin/main" {
		t.Fatalf("the publish set upstream %q, want origin/main", up)
	}
	pushes := pushInvocationArgs(rec)
	if len(pushes) != 1 {
		t.Fatalf("recorded %d pushes, want exactly one: %v", len(pushes), pushes)
	}
	want := []string{"push", "--set-upstream", "origin", "refs/heads/main:refs/heads/main", "--porcelain"}
	if !slices.Equal(pushes[0], want) {
		t.Fatalf("the publish ran %q, want %q", strings.Join(pushes[0], " "), strings.Join(want, " "))
	}
}

// A repository without any remote commits and then shows the quick push's
// own validation error; the commit is not rolled back.
func TestPushAfterCommitNoRemoteShowsQuickPushError(t *testing.T) {
	repo := newGitRepo(t, "cb-push-noremote")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("work.txt", "work\n")

	h, rec := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	commitThroughBox(t, h, "unpushable work")
	drainCommitAndPush(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the commit itself failed: %v", err)
	}
	if !h.ui.HasText("The repository has no remote to push to.") {
		t.Fatalf("the quick push's no-remote error is missing; texts=%q", h.ui.Texts())
	}
	if count := countPushInvocations(rec); count != 0 {
		t.Fatalf("the push behind the commit ran without a remote: %v", pushInvocationArgs(rec))
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "unpushable work" {
		t.Fatalf("the commit is not there: HEAD %q", subject)
	}
	if got := h.app.changesView.message; got != "" {
		t.Fatalf("the draft did not clear after the successful commit: %q", got)
	}
}

// The first commit of an empty repository publishes the branch: the stale
// pre-commit snapshot must not talk the push out of running.
func TestPushAfterCommitFirstCommitPublishes(t *testing.T) {
	repo := newGitRepo(t, "cb-push-first")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "work\n")

	h, _ := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	commitThroughBox(t, h, "the very first commit")
	drainCommitAndPush(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the first commit failed: %v", err)
	}
	head := headOf(t, repo)
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("bare refs/heads/main = %q, want the first commit %q — the push behind it never ran", got, head)
	}
}

// A commit the pre-commit hook refuses never pushes at all.
func TestPushAfterCommitHookBlockNeverPushes(t *testing.T) {
	repo := newGitRepo(t, "cb-push-hookblock")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	bareBefore := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main"))
	repo.WriteFile("work.txt", "work\n")
	writeTestAppHook(t, repo, "pre-commit", "#!/bin/sh\nprintf '%s\\n' 'pre-commit refusing' >&2\nexit 1\n")

	h, rec := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	commitThroughBox(t, h, "blocked work")
	drainCommitAndPush(t, h)

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the hook-blocked commit reported success")
	}
	if count := countPushInvocations(rec); count != 0 {
		t.Fatalf("a push ran behind a commit that never landed: %v", pushInvocationArgs(rec))
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != bareBefore {
		t.Fatalf("the remote moved to %q behind a blocked commit, want unchanged %q", got, bareBefore)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "initial commit" {
		t.Fatalf("the blocked commit landed after all: HEAD %q", subject)
	}
}

// An amend followed by the push the remote rejects shows the rejection and
// never forces: the rewritten commit stays local, the remote stays at the
// peer's commit.
func TestPushAfterCommitAmendRejectionNeverForces(t *testing.T) {
	repo := newGitRepo(t, "cb-push-amendreject")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "work\n")

	// The peer moves the remote ahead, so the amended tip is no fast-forward.
	peerDir := filepath.Join(t.TempDir(), "peer")
	runGitCommand(t, "", "clone", bareDir, peerDir)
	runGitCommand(t, peerDir, "config", "user.name", "Peer")
	runGitCommand(t, peerDir, "config", "user.email", "peer@branchline.invalid")
	if err := os.WriteFile(filepath.Join(peerDir, "peer.txt"), []byte("peer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, peerDir, "add", "--", "peer.txt")
	runGitCommand(t, peerDir, "commit", "-m", "peer ahead")
	runGitCommand(t, peerDir, "push", "origin", "main")
	peerHead := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main"))

	h, rec := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)

	// The peer's move is invisible to the loaded snapshot, as a real
	// concurrent move would be until the next fetch: irrelevant either way,
	// because the push resolves its target from live refs in the worker.
	selectAmend(t, h)
	h.drain()
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "rewritten initial commit")
	mustClick(t, h, "Commit and Push")
	drainCommitAndPush(t, h)

	// The amend itself landed; the push behind it was rejected.
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "rewritten initial commit" {
		t.Fatalf("the amend did not land: HEAD %q", subject)
	}
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("the rejected push reported success")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("no Repository Error for the rejected push; texts=%q", h.ui.Texts())
	}
	for _, args := range pushInvocationArgs(rec) {
		for _, arg := range args {
			if strings.HasPrefix(arg, "--force") {
				t.Fatalf("the push behind the amend forced: %q", strings.Join(args, " "))
			}
		}
	}
	if count := countPushInvocations(rec); count == 0 {
		t.Fatal("no push ran behind the amend at all")
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != peerHead {
		t.Fatalf("the rejected push moved the remote to %q, want the peer's %q", got, peerHead)
	}
	if got := h.app.changesView.message; got != "" {
		t.Fatalf("the draft did not clear after the successful amend: %q", got)
	}
}

// writeTestAppHook installs an executable hook in the fixture repository's
// own hooks directory, mirroring the git layer's writeTestHook.
func writeTestAppHook(t *testing.T, f *gitRepoFixture, name, script string) {
	t.Helper()
	path := filepath.Join(f.Path(), ".git", "hooks", name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write hook %s: %v", name, err)
	}
}

// Pressing ⌘↩ with Push After Commit enabled commits and advances the remote
// tracking branch through the same quick push path as clicking the button.
func TestPushAfterCommitCmdEnterShortcut(t *testing.T) {
	repo := newGitRepo(t, "cb-push-cmdenter")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "work\n")

	h, _ := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "shortcut pushed work")
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	drainCommitAndPush(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("⌘↩ commit with push failed: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "shortcut pushed work" {
		t.Fatalf("HEAD subject = %q, want shortcut pushed work", subject)
	}
	head := headOf(t, repo)
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("bare refs/heads/main = %q, want %q", got, head)
	}
}

// Navigating away from Local Changes to History while a Push After Commit
// commit is in flight still fires the quick push once the commit and its
// reload finish, without requiring a return to Changes.
func TestPushAfterCommitOnHistoryPageStillPushes(t *testing.T) {
	repo := newGitRepo(t, "cb-push-history")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "work\n")

	h, _ := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "pushed from history page")

	h.queue.PauseWorkers()
	mustClick(t, h, "Commit and Push")
	commitW := h.queue.WaitWorker(t)

	// Switch to History while the commit worker is still running.
	mustClick(t, h, "History")
	h.ui.Frame()
	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}

	h.queue.ReleaseWorker(commitW)
	h.queue.ResumeWorkers()
	drainCommitAndPush(t, h)

	if h.app.route.page != pageHistory {
		t.Fatalf("route page left History unexpectedly: %v", h.app.route.page)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit/push while on History failed: %v", err)
	}
	head := headOf(t, repo)
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head {
		t.Fatalf("bare refs/heads/main = %q, want %q — push stalled on History page", got, head)
	}
}

// Switching repositories clears both Skip Hooks and any pending post-commit
// push so neither state can leak onto the newly opened repository.
func TestPushAfterCommitRepoSwitchClearsPendingPushAndSkipHooks(t *testing.T) {
	repoA := newGitRepo(t, "cb-switch-a")
	repoA.CommitFile("a.txt", "one\n", "initial A")
	_ = repoA.AddBareRemote("origin")
	repoA.WriteFile("work.txt", "work\n")

	repoB := newGitRepo(t, "cb-switch-b")
	repoB.CommitFile("b.txt", "one\n", "initial B")
	bareB := repoB.AddBareRemote("origin")
	bareBBefore := strings.TrimSpace(runGitCommand(t, bareB, "rev-parse", "refs/heads/main"))
	// Give repoB an unpushed commit so an accidental push would visibly move bareB.
	repoB.CommitFile("ahead.txt", "ahead\n", "unpushed B")

	h, _ := openPushAfterHarness(t, repoA)
	if _, err := h.store.Add(repoB.StoreRepo()); err != nil {
		t.Fatalf("add repoB: %v", err)
	}

	// Tick Skip Hooks and Push After Commit, start a commit on repoA, let the
	// commit finish so pendingPush is armed while the reload is still gated,
	// then switch to History and open repoB.
	togglePushAfterCommit(t, h)
	toggleSkipHooks(t, h)
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "repo A commit")

	h.queue.PauseWorkers()
	mustClick(t, h, "Commit and Push")
	commitW := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(commitW)
	h.queue.RunNext(t)
	if !h.app.changesView.pendingPush {
		t.Fatal("fixture: pendingPush was not armed when commit completed")
	}
	// Hold the post-commit Reload and commit-box-defaults workers so repoA
	// stays Loading while we switch away.
	reloadA := h.queue.WaitWorker(t)
	defaultsA := h.queue.WaitWorker(t)

	// Switch to History, then open repoB while pendingPush is still armed.
	mustClick(t, h, "History")
	h.ui.Frame()
	h.queue.ResumeWorkers()
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "cb-switch-b")
	h.queue.ReleaseWorker(reloadA)
	h.queue.ReleaseWorker(defaultsA)
	h.drain()
	h.drain()

	if h.app.changesView.pendingPush {
		t.Fatal("pendingPush survived switching to repoB")
	}
	if got := strings.TrimSpace(runGitCommand(t, bareB, "rev-parse", "refs/heads/main")); got != bareBBefore {
		t.Fatalf("repoA's pendingPush leaked and pushed repoB: bareB=%q want %q", got, bareBBefore)
	}

	// Also verify Skip Hooks clears when switching away from Changes.
	mustClick(t, h, "Changes")
	h.ui.Frame()
	toggleSkipHooks(t, h)
	if !h.app.changesView.skipHooks {
		t.Fatal("fixture: skipHooks did not turn on")
	}
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "cb-switch-a")
	h.drain()
	h.drain()
	if h.app.changesView.skipHooks {
		t.Fatal("skipHooks survived switching repositories")
	}
	if h.ui.HasText("Hooks will not run for this commit.") {
		t.Fatal("skip-hooks hint survived switching repositories")
	}
}

// While a commit is busy the Options menu button is disabled, and changing the
// Push After Commit setting mid-commit never alters the in-flight commit's
// push decision (it honors the setting captured at click time).
func TestPushAfterCommitHonorsSettingAtClickTime(t *testing.T) {
	repo := newGitRepo(t, "cb-push-clicktime")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.WriteFile("work.txt", "one\n")

	h, rec := openPushAfterHarness(t, repo)
	togglePushAfterCommit(t, h)
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "captured while on")

	h.queue.PauseWorkers()
	mustClick(t, h, "Commit and Push")
	commitW := h.queue.WaitWorker(t)
	h.ui.Frame()

	// Options button must be disabled while busy.
	opts, ok := h.ui.AccessByRole(ui.RoleMenuButton, "Commit Options")
	if !ok {
		t.Fatalf("Commit Options button missing while busy; texts=%q", h.ui.Texts())
	}
	if !opts.Disabled {
		t.Fatalf("Commit Options button enabled while commit is busy: %+v", opts)
	}

	// Turn PushAfterCommit off in the store while git commit is still running.
	s := h.store.Settings()
	s.PushAfterCommit = false
	if err := h.store.SetSettings(s); err != nil {
		t.Fatalf("SetSettings off: %v", err)
	}
	h.ui.Frame()

	h.queue.ReleaseWorker(commitW)
	h.queue.ResumeWorkers()
	drainCommitAndPush(t, h)

	head1 := headOf(t, repo)
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head1 {
		t.Fatalf("turning PushAfterCommit off mid-commit cancelled the captured push: bare=%q want %q", got, head1)
	}
	if count := countPushInvocations(rec); count != 1 {
		t.Fatalf("recorded %d pushes after first commit, want 1", count)
	}

	// Now PushAfterCommit is off: start a commit, turn it on mid-commit, and
	// confirm the commit stays local.
	repo.WriteFile("work.txt", "two\n")
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "captured while off")

	h.queue.PauseWorkers()
	mustClick(t, h, "Commit")
	commitW2 := h.queue.WaitWorker(t)
	s = h.store.Settings()
	s.PushAfterCommit = true
	if err := h.store.SetSettings(s); err != nil {
		t.Fatalf("SetSettings on: %v", err)
	}
	h.ui.Frame()

	h.queue.ReleaseWorker(commitW2)
	h.queue.ResumeWorkers()
	drainCommitAndPush(t, h)

	if head2 := headOf(t, repo); head2 == head1 {
		t.Fatal("second commit did not land")
	}
	if count := countPushInvocations(rec); count != 1 {
		t.Fatalf("turning PushAfterCommit on mid-commit triggered a push: %d total pushes, want 1", count)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main")); got != head1 {
		t.Fatalf("bare moved to %q after captured-off commit, want %q", got, head1)
	}
}

// commitBoxPrefsCache keys on store.SettingsRev: a cold cache misses at rev 0,
// steady frames hit without re-cloning Settings, and any settings write
// advances the revision and updates both Commit button text and message rules
// on the next frame.
func TestCommitBoxPrefsCacheReusesAcrossFramesAndInvalidates(t *testing.T) {
	var cache commitBoxPrefsCache
	if cache.hit(0) {
		t.Fatal("cold cache hit at rev 0")
	}
	cache.cached = true
	cache.rev = 0
	if !cache.hit(0) {
		t.Fatal("warm cache missed at rev 0")
	}
	if cache.hit(1) {
		t.Fatal("warm cache hit after rev advanced to 1")
	}

	repo := newGitRepo(t, "cb-prefs-cache")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("work.txt", "work\n")

	h := openCommitOptionsHarness(t, repo)
	// Populate slice-bearing fields so uncached Settings() clones would work harder.
	s := h.store.Settings()
	s.Commands = []store.CustomCommand{{Name: "Echo", Command: "status", Kind: "git", Target: "repository"}}
	s.SubjectHigh = 50
	if err := h.store.SetSettings(s); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
	h.ui.Frame()

	c := featureState(h.app, func() *commitBoxPrefsCache { return &commitBoxPrefsCache{} })
	rev0 := h.store.SettingsRev()
	if !c.hit(rev0) || c.prefs.PushAfterCommit {
		t.Fatalf("cache after initial frame = %+v, want cached at rev %d with PushAfterCommit=false", c, rev0)
	}
	if len(c.prefs.Commands) != 0 {
		t.Fatalf("cache retained Commands slice (%d entries), want scalar fields only", len(c.prefs.Commands))
	}

	// Toggling Push After Commit advances SettingsRev and updates the cache & button.
	togglePushAfterCommit(t, h)
	rev1 := h.store.SettingsRev()
	if rev1 == rev0 {
		t.Fatal("togglePushAfterCommit did not advance SettingsRev")
	}
	if !c.hit(rev1) || !c.prefs.PushAfterCommit {
		t.Fatalf("cache after toggle = %+v, want cached at rev %d with PushAfterCommit=true", c, rev1)
	}
	changesAccessButton(t, h, "Commit and Push")

	// Updating commit message rules via SetSettings invalidates the cache on the next frame.
	typeCommitMessage(t, h, "this subject is definitely over ten")
	if h.ui.HasText("past the limit of 10.") {
		t.Fatal("fixture: unexpected 10-char warning before setting SubjectHigh=10")
	}
	s = h.store.Settings()
	s.SubjectHigh = 10
	if err := h.store.SetSettings(s); err != nil {
		t.Fatalf("SetSettings SubjectHigh: %v", err)
	}
	h.ui.Frame()
	if !h.ui.HasText("past the limit of 10.") {
		t.Fatalf("commit message warning did not pick up updated SubjectHigh; texts=%q", h.ui.Texts())
	}
}
