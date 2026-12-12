package app

// End-to-end UI tests of the sidebar Push to entries: choosing one opens the
// same Push dialog the toolbar uses, preselected for the menu item's branch,
// remote and remote branch name, and only the dialog's confirm runs git push.
// Covers the upstream, single-remote and multi-remote menu shapes, pushing
// while HEAD is detached or unborn, the worker guards against a repository
// that moved behind the open dialog, and the loopback sshd.

import (
	"context"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// chooseSidebarPush right-clicks the branch row and chooses the Push to menu
// item through the real context menu, then asserts the Push dialog opened.
func chooseSidebarPush(t *testing.T, h *testHarness, row string, path ...string) {
	t.Helper()
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click %s: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem(path...); err != nil {
		t.Fatalf("choose %s on %s: %v; menu=%q", strings.Join(path, " > "), row, err, h.ui.Menu())
	}
	h.ui.Frame()
	if !pushDialogUI(h.app).open {
		t.Fatalf("Push dialog did not open after %s; texts=%q", strings.Join(path, " > "), h.ui.Texts())
	}
}

// confirmOpenPushDialog clicks the dialog's confirm button. The caller drains.
func confirmOpenPushDialog(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("Confirm Push"); err != nil {
		t.Fatalf("click Confirm Push: %v\ntexts=%q", err, h.ui.Texts())
	}
}

// assertSidebarPushPreselection asserts the dialog captured the menu item's
// branch, remote and remote branch name, with force and tags never preselected.
func assertSidebarPushPreselection(t *testing.T, h *testHarness, branch, remote, dest string, setUpstream bool) {
	t.Helper()
	st := pushDialogUI(h.app)
	if st.branch != branch || st.remote != remote || st.dest != dest || st.setUpstream != setUpstream {
		t.Fatalf("preselection = (branch %q, remote %q, dest %q, upstream %v), want (%q, %q, %q, %v)",
			st.branch, st.remote, st.dest, st.setUpstream, branch, remote, dest, setUpstream)
	}
	if st.force || st.forceAgree || st.tags {
		t.Fatalf("options = (force %v, agree %v, tags %v), want all unticked", st.force, st.forceAgree, st.tags)
	}
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Set upstream tracking"); !ok || box.Checked != setUpstream {
		t.Fatalf("Set upstream tracking box = %+v (found %v), want checked %v", box, ok, setUpstream)
	}
}

// sidebarTrackedFixture builds a repository whose non-current feature branch
// tracks origin/feature and is one commit ahead of it, with main checked out.
func sidebarTrackedFixture(t *testing.T, name string) (repo *gitRepoFixture, bareDir, featureTip, mainHead string) {
	t.Helper()
	repo = newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir = repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("feature")
	repo.Git("push", "-u", "origin", "feature")
	featureTip = repo.CommitFile("f.txt", "feature\n", "feature commit")
	repo.Checkout("main")
	mainHead = strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return repo, bareDir, featureTip, mainHead
}

// Choosing Push to '<upstream>'… on a tracked branch that is not checked out
// opens the Push dialog preselected with the row's branch and the upstream's
// remote and remote branch name, without upstream tracking. Cancel pushes
// nothing; reopening and confirming pushes the branch without moving HEAD.
func TestSidebarPushDialogTrackedNonCurrentCancelThenPush(t *testing.T) {
	repo, bareDir, featureTip, mainHead := sidebarTrackedFixture(t, "sbpush-tracked")

	h, cmdLog := newLoggedApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	bareBefore := runGitCommand(t, bareDir, "for-each-ref")

	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	assertSidebarPushPreselection(t, h, "feature", "origin", "feature", false)

	// Cancel closes the dialog without pushing: no reference of the bare
	// remote moves and no git push ran at all.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if pushDialogUI(h.app).open {
		t.Fatal("Push dialog stayed open after Cancel")
	}
	h.drain()
	requireNoGitPush(t, cmdLog)
	if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
		t.Fatalf("bare remote changed by a cancelled push:\nbefore=%q\nafter=%q", bareBefore, got)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("cancelling the dialog produced an action error: %v", err)
	}

	// Reopening and confirming pushes the branch to its upstream: the remote
	// feature ref lands on the local tip while HEAD and the current branch
	// stay exactly where they were.
	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	assertSidebarPushPreselection(t, h, "feature", "origin", "feature", false)
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sidebar push of feature failed: %v", err)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature")); got != featureTip {
		t.Fatalf("bare refs/heads/feature = %q, want %q", got, featureTip)
	}
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("pushing non-current feature switched the current branch to %q, want main", got)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != mainHead {
		t.Fatalf("HEAD moved to %q, want %q", got, mainHead)
	}
}

// Over loopback SSH the same entry opens the same dialog: Cancel pushes
// nothing across the wire, and the confirmed push lands on the server's bare
// remote without touching the server repository's HEAD.
func TestSidebarPushDialogTrackedNonCurrentLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.RunGit(t, repoDir, "push", "-u", "origin", "feature")
	srv.WriteFile(t, repoDir, "f.txt", []byte("feature over ssh\n"))
	srv.RunGit(t, repoDir, "add", "--", "f.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature commit")
	featureTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "checkout", "-q", "main")

	h, cmdLog := newLoggedApp(t, repo)
	closeSync(t, h)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	bareBefore := srv.RunGit(t, bareDir, "for-each-ref")

	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	assertSidebarPushPreselection(t, h, "feature", "origin", "feature", false)

	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if pushDialogUI(h.app).open {
		t.Fatal("Push dialog stayed open after Cancel over SSH")
	}
	h.drain()
	requireNoGitPush(t, cmdLog)
	if got := srv.RunGit(t, bareDir, "for-each-ref"); got != bareBefore {
		t.Fatalf("server bare remote changed by a cancelled push:\nbefore=%q\nafter=%q", bareBefore, got)
	}

	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH sidebar push of feature failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, bareDir, "rev-parse", "refs/heads/feature")); got != featureTip {
		t.Fatalf("server bare refs/heads/feature = %q, want %q", got, featureTip)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "symbolic-ref", "--short", "HEAD")); got != "main" {
		t.Fatalf("server checked-out branch = %q, want main", got)
	}
}

// An untracked branch with a single remote opens the dialog preselected with
// the branch's own name as the remote branch and upstream tracking ticked;
// confirming publishes it and configures the tracking.
func TestSidebarPushDialogUntrackedSingleRemote(t *testing.T) {
	repo := newGitRepo(t, "sbpush-untracked-single")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("solo")
	soloTip := repo.CommitFile("solo.txt", "solo\n", "solo commit")
	repo.Checkout("main")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	chooseSidebarPush(t, h, "solo", "Push to 'origin'…")
	assertSidebarPushPreselection(t, h, "solo", "origin", "solo", true)
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sidebar push of solo failed: %v", err)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/solo")); got != soloTip {
		t.Fatalf("bare refs/heads/solo = %q, want %q", got, soloTip)
	}
	if got := strings.TrimSpace(repo.Git("config", "branch.solo.remote")); got != "origin" {
		t.Fatalf("branch.solo.remote = %q, want origin", got)
	}
	if got := strings.TrimSpace(repo.Git("config", "branch.solo.merge")); got != "refs/heads/solo" {
		t.Fatalf("branch.solo.merge = %q, want refs/heads/solo", got)
	}
}

// With several remotes the Push to submenu item preselects the chosen remote
// and nothing else: the push reaches only that remote.
func TestSidebarPushDialogUntrackedMultiRemote(t *testing.T) {
	repo := newGitRepo(t, "sbpush-untracked-multi")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareOrigin := repo.AddBareRemote("origin")
	bareUpstream := addSecondBareRemote(t, repo, "upstream")
	repo.CheckoutNewBranch("multi")
	multiTip := repo.CommitFile("multi.txt", "multi\n", "multi commit")
	repo.Checkout("main")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	chooseSidebarPush(t, h, "multi", "Push to", "upstream…")
	assertSidebarPushPreselection(t, h, "multi", "upstream", "multi", true)
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sidebar push of multi to upstream failed: %v", err)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareUpstream, "rev-parse", "refs/heads/multi")); got != multiTip {
		t.Fatalf("bare upstream refs/heads/multi = %q, want %q", got, multiTip)
	}
	if bareHasRef(t, bareOrigin, "refs/heads/multi") {
		t.Fatal("pushing multi to upstream unexpectedly wrote refs/heads/multi to origin")
	}
	if got := strings.TrimSpace(repo.Git("config", "branch.multi.remote")); got != "upstream" {
		t.Fatalf("branch.multi.remote = %q, want upstream", got)
	}
}

// A branch tracking a differently named remote branch preselects the
// upstream's remote branch name, so the push lands on the tracked name.
func TestSidebarPushDialogRenamedUpstream(t *testing.T) {
	repo := newGitRepo(t, "sbpush-renamed")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("work")
	repo.Git("push", "-u", "origin", "refs/heads/work:refs/heads/release")
	if up := strings.TrimSpace(repo.Git("for-each-ref", "--format=%(upstream:short)", "refs/heads/work")); up != "origin/release" {
		t.Fatalf("work upstream = %q, want origin/release", up)
	}
	workTip := repo.CommitFile("w.txt", "work\n", "work for release")
	repo.Checkout("main")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())

	chooseSidebarPush(t, h, "work", "Push to 'origin/release'…")
	assertSidebarPushPreselection(t, h, "work", "origin", "release", false)
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sidebar push of work to release failed: %v", err)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/release")); got != workTip {
		t.Fatalf("bare refs/heads/release = %q, want %q", got, workTip)
	}
	if bareHasRef(t, bareDir, "refs/heads/work") {
		t.Fatal("pushing work to origin/release unexpectedly created refs/heads/work on the remote")
	}
}

// A detached HEAD is no obstacle to a sidebar push of another branch: the
// dialog opens and the push runs while HEAD stays on the same detached commit.
func TestSidebarPushDialogDetachedHead(t *testing.T) {
	repo, bareDir, featureTip, mainHead := sidebarTrackedFixture(t, "sbpush-detached")
	repo.Git("checkout", "-q", mainHead)

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())
	if got := h.app.session.Snapshot().Status.Branch; got != "" {
		t.Fatalf("snapshot branch with detached HEAD = %q, want empty", got)
	}

	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	st := pushDialogUI(h.app)
	if st.expectHeadBranch != "" || st.expectHead != mainHead {
		t.Fatalf("captured HEAD = (branch %q, head %q), want (empty, %q)", st.expectHeadBranch, st.expectHead, mainHead)
	}
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sidebar push with detached HEAD failed: %v", err)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature")); got != featureTip {
		t.Fatalf("bare refs/heads/feature = %q, want %q", got, featureTip)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != mainHead {
		t.Fatalf("HEAD moved to %q, want detached at %q", got, mainHead)
	}
	if out, err := tryGitCommand(repo.Path(), "symbolic-ref", "--short", "HEAD"); err == nil {
		t.Fatalf("HEAD is no longer detached: symbolic-ref = %q", out)
	}
}

// An unborn HEAD — a checkout of an orphan branch without commits — is no
// obstacle either: the dialog opens, the push runs, and HEAD stays unborn.
func TestSidebarPushDialogUnbornHead(t *testing.T) {
	repo := newGitRepo(t, "sbpush-unborn")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("side")
	sideTip := repo.CommitFile("side.txt", "side\n", "side commit")
	repo.Checkout("main")
	repo.Git("checkout", "-q", "--orphan", "fresh-start")

	h := newTestApp(t)
	openSyncRepo(t, h, repo.StoreRepo())
	snap := h.app.session.Snapshot()
	if snap.Status.Head != "" || snap.Status.Branch != "fresh-start" {
		t.Fatalf("snapshot = (head %q, branch %q), want unborn on fresh-start", snap.Status.Head, snap.Status.Branch)
	}

	chooseSidebarPush(t, h, "side", "Push to 'origin'…")
	st := pushDialogUI(h.app)
	if st.expectHeadBranch != "fresh-start" || st.expectHead != "" {
		t.Fatalf("captured HEAD = (branch %q, head %q), want (fresh-start, empty)", st.expectHeadBranch, st.expectHead)
	}
	assertSidebarPushPreselection(t, h, "side", "origin", "side", true)
	confirmOpenPushDialog(t, h)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("sidebar push with unborn HEAD failed: %v", err)
	}
	if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/side")); got != sideTip {
		t.Fatalf("bare refs/heads/side = %q, want %q", got, sideTip)
	}
	if got := strings.TrimSpace(repo.Git("symbolic-ref", "--short", "HEAD")); got != "fresh-start" {
		t.Fatalf("HEAD branch = %q, want still unborn fresh-start", got)
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		t.Fatalf("HEAD is no longer unborn: rev-parse = %q", out)
	}
}

// The push never follows a repository that moved behind the open dialog:
// advancing the pushed branch or switching the checked-out branch after the
// dialog opened refuses the push without touching the remote.
func TestSidebarPushDialogGuardsExternalStateChanges(t *testing.T) {
	t.Run("branch moved", func(t *testing.T) {
		repo, bareDir, _, _ := sidebarTrackedFixture(t, "sbpush-guard-moved")
		bareBefore := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature"))
		frozenTip := strings.TrimSpace(repo.Git("rev-parse", "feature"))
		if bareBefore == frozenTip {
			t.Fatal("fixture: bare feature already carries the local tip, nothing to push")
		}

		h := newTestApp(t)
		openSyncRepo(t, h, repo.StoreRepo())

		chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
		// Externally advance feature behind the dialog's back, without
		// touching HEAD or the current branch.
		repo.Checkout("feature")
		moved := repo.CommitFile("f2.txt", "moved\n", "external feature commit")
		repo.Checkout("main")
		if moved == frozenTip {
			t.Fatal("external commit did not move feature")
		}

		confirmOpenPushDialog(t, h)
		h.drain()

		assertRepoErrorShown(t, h, "the branch moved after the dialog opened")
		if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature")); got != bareBefore {
			t.Fatalf("bare refs/heads/feature = %q, want unchanged %q", got, bareBefore)
		}
	})

	t.Run("current branch switched", func(t *testing.T) {
		repo, bareDir, _, _ := sidebarTrackedFixture(t, "sbpush-guard-switched")
		bareBefore := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature"))

		h := newTestApp(t)
		openSyncRepo(t, h, repo.StoreRepo())

		chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
		// Externally check feature out behind the dialog's back.
		repo.Checkout("feature")

		confirmOpenPushDialog(t, h)
		h.drain()

		assertRepoErrorShown(t, h, "HEAD or the current branch changed after the dialog opened")
		if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature")); got != bareBefore {
			t.Fatalf("bare refs/heads/feature = %q, want unchanged %q", got, bareBefore)
		}
	})
}

// beforeRefsMutateExecutor runs mutate once right before the first
// for-each-ref invocation, so a test can move HEAD between the guard's
// Status read and its Refs read.
type beforeRefsMutateExecutor struct {
	real   git.Executor
	mutate func()
	fired  bool
}

func (e *beforeRefsMutateExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if !e.fired && isRefsCommand(args) {
		e.fired = true
		e.mutate()
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *beforeRefsMutateExecutor) Describe() string { return e.real.Describe() }

// ops.PushDialogWithGuard rejects requests missing both expected HEAD branch and
// hash, rejects transitions out of detached or unborn HEAD across both the
// status read and the refs read, and keeps the born-branch checks unchanged.
func TestPushDialogWithGuardHeadStates(t *testing.T) {
	t.Run("incomplete when head branch and hash both empty", func(t *testing.T) {
		repo, bareDir, featureTip, _ := sidebarTrackedFixture(t, "pushguard-incomplete")
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")
		g := git.New(&git.LocalExecutor{Dir: repo.Path()})

		_, err := ops.PushDialogWithGuard(g, ops.PushDialogRequest{
			Branch:             "feature",
			Dest:               "feature",
			Remote:             "origin",
			ExpectedBranchHash: featureTip,
		})
		if err == nil || !strings.Contains(err.Error(), "the push request is incomplete") {
			t.Fatalf("error = %v, want incomplete request refusal", err)
		}
		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("bare remote changed on incomplete request:\nbefore=%q\nafter=%q", bareBefore, got)
		}
	})

	t.Run("detached opened then checked out branch refused", func(t *testing.T) {
		repo, bareDir, featureTip, mainHead := sidebarTrackedFixture(t, "pushguard-detached-to-branch")
		repo.Git("checkout", "-q", mainHead)
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")
		g := git.New(&git.LocalExecutor{Dir: repo.Path()})

		st, err := g.Status()
		if err != nil {
			t.Fatalf("Status while detached: %v", err)
		}
		if st.Branch != "" || st.Head != mainHead {
			t.Fatalf("detached Status = (branch %q, head %q), want (empty, %q)", st.Branch, st.Head, mainHead)
		}

		// Checking out main keeps the commit hash identical while leaving
		// the detached state: the guard must refuse.
		repo.Checkout("main")
		_, err = ops.PushDialogWithGuard(g, ops.PushDialogRequest{
			Branch:             "feature",
			Dest:               "feature",
			Remote:             "origin",
			ExpectedBranchHash: featureTip,
			ExpectedHeadBranch: st.Branch,
			ExpectedHead:       st.Head,
		})
		if err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("error = %v, want HEAD/branch changed refusal", err)
		}
		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("bare remote changed:\nbefore=%q\nafter=%q", bareBefore, got)
		}
	})

	t.Run("detached opened then moved to another detached commit refused", func(t *testing.T) {
		repo, bareDir, featureTip, mainHead := sidebarTrackedFixture(t, "pushguard-detached-moved")
		repo.Git("checkout", "-q", mainHead)
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")
		g := git.New(&git.LocalExecutor{Dir: repo.Path()})

		repo.Git("checkout", "-q", featureTip)
		_, err := ops.PushDialogWithGuard(g, ops.PushDialogRequest{
			Branch:             "feature",
			Dest:               "feature",
			Remote:             "origin",
			ExpectedBranchHash: featureTip,
			ExpectedHeadBranch: "",
			ExpectedHead:       mainHead,
		})
		if err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("error = %v, want HEAD/branch changed refusal", err)
		}
		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("bare remote changed:\nbefore=%q\nafter=%q", bareBefore, got)
		}
	})

	t.Run("detached checked out between status and refs refused", func(t *testing.T) {
		repo, bareDir, featureTip, mainHead := sidebarTrackedFixture(t, "pushguard-detached-mid-refs")
		repo.Git("checkout", "-q", mainHead)
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")
		ex := &beforeRefsMutateExecutor{
			real:   &git.LocalExecutor{Dir: repo.Path()},
			mutate: func() { repo.Checkout("main") },
		}

		_, err := ops.PushDialogWithGuard(git.New(ex), ops.PushDialogRequest{
			Branch:             "feature",
			Dest:               "feature",
			Remote:             "origin",
			ExpectedBranchHash: featureTip,
			ExpectedHeadBranch: "",
			ExpectedHead:       mainHead,
		})
		if !ex.fired {
			t.Fatal("mutation hook before Refs did not run")
		}
		if err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("error = %v, want HEAD/branch changed refusal from refs check", err)
		}
		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("bare remote changed:\nbefore=%q\nafter=%q", bareBefore, got)
		}
	})

	t.Run("unborn opened then switched to born or other orphan branch refused", func(t *testing.T) {
		repo, bareDir, featureTip, _ := sidebarTrackedFixture(t, "pushguard-unborn-changed")
		repo.Git("checkout", "-q", "--orphan", "fresh-start")
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")
		g := git.New(&git.LocalExecutor{Dir: repo.Path()})

		st, err := g.Status()
		if err != nil {
			t.Fatalf("Status while unborn: %v", err)
		}
		if st.Branch != "fresh-start" || st.Head != "" {
			t.Fatalf("unborn Status = (branch %q, head %q), want (fresh-start, empty)", st.Branch, st.Head)
		}

		req := ops.PushDialogRequest{
			Branch:             "feature",
			Dest:               "feature",
			Remote:             "origin",
			ExpectedBranchHash: featureTip,
			ExpectedHeadBranch: st.Branch,
			ExpectedHead:       st.Head,
		}

		// Switching to another orphan keeps Head empty while changing Branch.
		repo.Git("checkout", "-q", "--orphan", "other-orphan")
		if _, err := ops.PushDialogWithGuard(g, req); err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("other-orphan error = %v, want HEAD/branch changed refusal", err)
		}

		// Checking out a born branch changes both Status and Refs.
		repo.Checkout("main")
		if _, err := ops.PushDialogWithGuard(g, req); err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("born branch error = %v, want HEAD/branch changed refusal", err)
		}

		// Checking out a born branch between Status and Refs hits the refs half.
		repo.Git("checkout", "-q", "--orphan", "fresh-start")
		ex := &beforeRefsMutateExecutor{
			real:   &git.LocalExecutor{Dir: repo.Path()},
			mutate: func() { repo.Checkout("main") },
		}
		if _, err := ops.PushDialogWithGuard(git.New(ex), req); err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("mid-guard checkout error = %v, want HEAD/branch changed refusal", err)
		}
		if !ex.fired {
			t.Fatal("mutation hook before Refs did not run for unborn HEAD")
		}

		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("bare remote changed:\nbefore=%q\nafter=%q", bareBefore, got)
		}
	})

	t.Run("born current branch preserves toolbar guard behavior", func(t *testing.T) {
		repo, bareDir, featureTip, mainHead := sidebarTrackedFixture(t, "pushguard-born")
		bareBefore := runGitCommand(t, bareDir, "for-each-ref")
		g := git.New(&git.LocalExecutor{Dir: repo.Path()})

		st, err := g.Status()
		if err != nil {
			t.Fatalf("Status on born branch: %v", err)
		}
		if st.Branch != "main" || st.Head != mainHead {
			t.Fatalf("born Status = (branch %q, head %q), want (main, %q)", st.Branch, st.Head, mainHead)
		}

		req := ops.PushDialogRequest{
			Branch:             "feature",
			Dest:               "feature",
			Remote:             "origin",
			ExpectedBranchHash: featureTip,
			ExpectedHeadBranch: st.Branch,
			ExpectedHead:       st.Head,
		}

		// Detaching HEAD between Status and Refs hits the born branch's cur == nil refusal.
		exDetach := &beforeRefsMutateExecutor{
			real:   &git.LocalExecutor{Dir: repo.Path()},
			mutate: func() { repo.Git("checkout", "-q", mainHead) },
		}
		if _, err := ops.PushDialogWithGuard(git.New(exDetach), req); err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("mid-guard detach error = %v, want HEAD/branch changed refusal", err)
		}
		if !exDetach.fired {
			t.Fatal("detach hook before Refs did not run")
		}
		repo.Checkout("main")

		// Switching to another branch between Status and Refs hits cur.Name != expectedHeadBranch.
		exSwitch := &beforeRefsMutateExecutor{
			real:   &git.LocalExecutor{Dir: repo.Path()},
			mutate: func() { repo.Checkout("feature") },
		}
		if _, err := ops.PushDialogWithGuard(git.New(exSwitch), req); err == nil || !strings.Contains(err.Error(), "HEAD or the current branch changed after the dialog opened") {
			t.Fatalf("mid-guard switch error = %v, want HEAD/branch changed refusal", err)
		}
		if !exSwitch.fired {
			t.Fatal("switch hook before Refs did not run")
		}
		repo.Checkout("main")

		if got := runGitCommand(t, bareDir, "for-each-ref"); got != bareBefore {
			t.Fatalf("bare remote changed after refused pushes:\nbefore=%q\nafter=%q", bareBefore, got)
		}

		// Unchanged born branch succeeds and leaves HEAD on main.
		req.ExpectedPushTarget, err = g.PushTargetID("origin")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ops.PushDialogWithGuard(g, req); err != nil {
			t.Fatalf("ops.PushDialogWithGuard on unchanged born branch failed: %v", err)
		}
		if got := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/feature")); got != featureTip {
			t.Fatalf("bare refs/heads/feature = %q, want %q", got, featureTip)
		}
		if got := currentBranch(t, repo); got != "main" {
			t.Fatalf("current branch = %q, want main", got)
		}
	})
}
