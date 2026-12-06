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
