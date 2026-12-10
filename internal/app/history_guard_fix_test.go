package app

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// --- shared helpers of the history guard tests ---

// hgfRecording installs the shared command recorder on the open session
// repository's executor, so the test can inspect exactly which arguments the
// writes handed to git.
func hgfRecording(t *testing.T, h *testHarness) *commandRecorder {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("cannot record commands without an open repository")
	}
	rec := &commandRecorder{}
	repo.Exec = &recordingExecutor{real: repo.Exec, shared: rec}
	return rec
}

// hgfRanCommand reports whether the recorder captured a git invocation whose
// first argument is subcommand and whose arguments contain want.
func hgfRanCommand(rec *commandRecorder, subcommand, want string) bool {
	return rec.countInvocations(func(args []string) bool {
		return len(args) > 0 && args[0] == subcommand && slices.Contains(args, want)
	}) > 0
}

// hgfLogCommands writes every recorded invocation of subcommand to the test
// log, verbatim, so the report can quote exactly what the write handed to
// git.
func hgfLogCommands(t *testing.T, rec *commandRecorder, subcommand string) {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, args := range rec.args {
		if len(args) > 0 && args[0] == subcommand {
			t.Logf("git %s", strings.Join(args, " "))
		}
	}
}

// hgfRanAmendCommit reports whether the recorder captured any commit
// invocation carrying --amend.
func hgfRanAmendCommit(rec *commandRecorder) bool {
	return rec.countInvocations(func(args []string) bool {
		return len(args) > 0 && args[0] == "commit" && slices.Contains(args, "--amend")
	}) > 0
}

// hgfAmendBox returns the Amend checkbox's accessibility info.
func hgfAmendBox(t *testing.T, h *testHarness) ui.AccessInfo {
	t.Helper()
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Amend")
	if !ok {
		t.Fatalf("Amend checkbox missing; texts=%q", h.ui.Texts())
	}
	return box
}

// hgfRightClickNamedRow right-clicks the nth visible sidebar row labeled name
// (0-based among the rows sorted by their vertical position). A branch and a
// tag can share one name, and the tester's name lookup picks the first match,
// so colliding rows are told apart by where their sections render them.
func hgfRightClickNamedRow(t *testing.T, h *testHarness, name string, n int) {
	t.Helper()
	var rows []ui.AccessInfo
	for _, info := range h.ui.AccessAll() {
		if info.Role == ui.RoleListItem && info.Name == name && info.Bounds.H > 0 {
			// The accessibility tree lists every row twice, so keep one
			// entry per position.
			dup := false
			for _, row := range rows {
				if row.Bounds == info.Bounds {
					dup = true
					break
				}
			}
			if !dup {
				rows = append(rows, info)
			}
		}
	}
	slices.SortFunc(rows, func(a, b ui.AccessInfo) int {
		switch {
		case a.Bounds.Y < b.Bounds.Y:
			return -1
		case a.Bounds.Y > b.Bounds.Y:
			return 1
		default:
			return 0
		}
	})
	if n >= len(rows) {
		t.Fatalf("sidebar shows %d rows named %q, want at least %d; texts=%q", len(rows), name, n+1, h.ui.Texts())
	}
	h.ui.RightClickAt(rows[n].Bounds.X+rows[n].Bounds.W/2, rows[n].Bounds.Y+rows[n].Bounds.H/2)
}

// hgfGitEnv runs a git command in dir with extra environment variables,
// failing the test on error.
func hgfGitEnv(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Env = append(cmd.Env, env...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, buf.String())
	}
	return buf.String()
}

// lastGitLine is the last non-empty line of a git command's output, for the
// answer of a rev-parse whose ambiguity warning shares the stream.
func lastGitLine(out string) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// hgfDupBranchFixture builds the collision history of the merge tests: base
// on main, the tag dup naming a commit ahead of main on its own line, and
// the branch dup holding different work, with main checked out. It returns
// the tag target and the branch tip, which must differ.
func hgfDupBranchFixture(t *testing.T, repo *gitRepoFixture) (tagCommit, branchCommit string) {
	t.Helper()
	repo.CommitFile("base.txt", "base\n", "base")
	tagCommit = repo.CommitFile("tag.txt", "tag target\n", "tag target commit")
	repo.CreateTag("dup")
	repo.CreateBranch("dup")
	repo.Checkout("dup")
	branchCommit = repo.CommitFile("branch.txt", "branch work\n", "branch commit")
	if branchCommit == tagCommit {
		t.Fatal("fixture: branch and tag must differ")
	}
	repo.Checkout("main")
	return tagCommit, branchCommit
}

// hgfRebaseConflictFixture builds the history whose rebase onto upstream
// stops on a conflict: upstream and main rewrite the same line of f.txt.
// It returns the upstream tip — which is what HEAD rests on at the stop —
// and the commit the rebase stops while replaying.
func hgfRebaseConflictFixture(t *testing.T, repo *gitRepoFixture) (upstreamTip, conflicting string) {
	t.Helper()
	base := repo.CommitFile("f.txt", "l1\nl2\nl3\n", "base")
	repo.CreateBranch("upstream")
	repo.Checkout("upstream")
	upstreamTip = repo.CommitFile("f.txt", "l1\nupstream\nl3\n", "upstream")
	repo.Checkout("main")
	repo.Git("reset", "-q", "--hard", base)
	conflicting = repo.CommitFile("f.txt", "l1\nmine\nl3\n", "mine")
	return upstreamTip, conflicting
}

// --- amend during operations in progress ---

// A rebase stopped on a conflict forbids Amend in Local Changes: the
// checkbox is disabled before and after the user resolves and stages the
// conflict, a direct guarded amend is refused without writing anything, and
// continuing the rebase still replays the commit it stopped on with its
// message. HEAD at the conflict stop is the upstream base, so an amend there
// would rewrite that base commit and drop the replayed one from history.
func TestHistoryGuardFixAmendRefusedAtRebaseConflictStop(t *testing.T) {
	repo := newGitRepo(t, "hgf-amend-rebase-conflict")
	upstreamTip, conflicting := hgfRebaseConflictFixture(t, repo)
	if _, err := tryGitCommand(repo.Path(), "rebase", "upstream"); err == nil {
		t.Fatal("fixture rebase unexpectedly clean")
	}

	h := openChangesHarness(t, repo)
	st := h.app.session.Snapshot().Status
	if st.State != "rebase" || !st.Conflicted() {
		t.Fatalf("fixture not stopped on a conflict: %+v", st)
	}
	if box := hgfAmendBox(t, h); !box.Disabled {
		t.Fatalf("Amend checkbox enabled at a rebase conflict stop: %+v", box)
	}

	// The user resolves the conflict and stages the resolution, exactly the
	// moment the checkbox must still refuse: the rebase state now reads like
	// an edit stop even though no edit stop happened.
	repo.WriteFile("f.txt", "l1\nuser resolution\nl3\n")
	repo.Git("add", "f.txt")
	h.app.session.Reload()
	h.drain()
	st = h.app.session.Snapshot().Status
	if st.State != "rebase" {
		t.Fatalf("state after staging the resolution = %q, want rebase", st.State)
	}
	if st.Stopped != "edit" {
		t.Fatalf("fixture check: the resolved conflict stop reads %q, want edit — the gate must not trust it", st.Stopped)
	}
	if box := hgfAmendBox(t, h); !box.Disabled {
		t.Fatalf("Amend checkbox enabled after resolving and staging: %+v", box)
	}
	if !hasExactText(h.ui, "Amend is available only when the rebase stopped to edit this commit.") {
		t.Fatalf("amend refusal reason missing; texts=%q", h.ui.Texts())
	}

	rec := hgfRecording(t, h)
	err := ops.AmendWithGuard(h.app.session.Repo(), "user amend message\n", st.Head, false)
	if err == nil {
		t.Fatal("amend during a rebase conflict stop must be refused; it rewrites the upstream base commit")
	}
	if hgfRanAmendCommit(rec) {
		t.Fatal("the refused amend still ran git commit --amend")
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != upstreamTip {
		t.Fatalf("the upstream base commit %q was rewritten into %q", upstreamTip, got)
	}
	if msg := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); msg != "upstream" {
		t.Fatalf("the upstream commit's message was replaced: %q", msg)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "main")); got != conflicting {
		t.Fatalf("the replayed commit %q vanished: main at %q", conflicting, got)
	}

	hgfGitEnv(t, repo.Path(), []string{"GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true"}, "rebase", "--continue")
	subjects := irLogSubjects(t, repo.Path(), "main")
	if !slices.Contains(subjects, "mine") {
		t.Fatalf("the replayed commit is missing after rebase --continue: %v", subjects)
	}
}

// A rebase stopped to edit a commit — the Quick Rebase Edit flow — keeps
// Amend fully usable: the checkbox enables, and the amended commit replaces
// the one the rebase paused on, with the rest of the rebase untouched.
func TestHistoryGuardFixAmendWorksAtRebaseEditStop(t *testing.T) {
	repo := newGitRepo(t, "hgf-amend-rebase-edit")
	repo.CommitFile("base.txt", "base\n", "base commit")
	hashes := quickLinearFixture(t, repo, "q one", "q two", "q three")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openQuickRebaseItem(t, h, hashes[1], "q two", "Edit…")
	if err := h.ui.Click("Edit"); err != nil {
		t.Fatalf("click Edit: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("rebase to the edit stop failed: %v", err)
	}
	st := h.app.session.Snapshot().Status
	if st.State != "rebase" || st.Stopped != "edit" {
		t.Fatalf("fixture not stopped for editing: %+v", st)
	}

	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes nav row: %v", err)
	}
	h.drain()
	if box := hgfAmendBox(t, h); box.Disabled {
		t.Fatalf("Amend checkbox disabled at the edit stop: %+v texts=%q", box, h.ui.Texts())
	}
	selectAmend(t, h)
	typeCommitMessage(t, h, "q two amended\n")
	if err := h.ui.Click("Commit"); err != nil {
		t.Fatalf("click Commit: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("amending the edit stop commit failed: %v", err)
	}

	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s", "HEAD")); subject != "q two amended" {
		t.Fatalf("HEAD subject after the amend = %q, want q two amended", subject)
	}
	if parent := strings.TrimSpace(repo.Git("rev-parse", "HEAD^")); parent != hashes[0] {
		t.Fatalf("the amended commit's parent = %q, want the replayed q one %q", parent, hashes[0])
	}
	if got := h.app.session.Snapshot().Status.State; got != "rebase" {
		t.Fatalf("state after the amend = %q, want the rebase still in progress", got)
	}

	if err := h.ui.Click("Continue Operation"); err != nil {
		t.Fatalf("click Continue Operation: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("continuing the rebase after the amend failed: %v", err)
	}
	subjects := irLogSubjects(t, repo.Path(), "main")
	want := []string{"q three", "q two amended", "q one", "base commit"}
	if !slices.Equal(subjects, want) {
		t.Fatalf("log after the edit-stop amend flow = %v, want %v", subjects, want)
	}
}

// A merge stopped on a conflict forbids Amend: the checkbox is disabled and
// the guarded amend is refused before git is ever asked, so no commit
// --amend invocation reaches the command log. Git itself would reject the
// amend here; the app refuses it first instead of surfacing git's error.
func TestHistoryGuardFixAmendRefusedDuringMergeConflict(t *testing.T) {
	repo := newGitRepo(t, "hgf-amend-merge-conflict")
	mergeConflictFixture(t, repo)
	if _, err := tryGitCommand(repo.Path(), "merge", "feature"); err == nil {
		t.Fatal("fixture merge unexpectedly clean")
	}

	h := openChangesHarness(t, repo)
	st := h.app.session.Snapshot().Status
	if st.State != "merge" {
		t.Fatalf("fixture not merging: %+v", st)
	}
	if box := hgfAmendBox(t, h); !box.Disabled {
		t.Fatalf("Amend checkbox enabled during a merge: %+v", box)
	}
	if !hasExactText(h.ui, "Amend is unavailable while a merge is in progress.") {
		t.Fatalf("merge refusal reason missing; texts=%q", h.ui.Texts())
	}

	rec := hgfRecording(t, h)
	if err := ops.AmendWithGuard(h.app.session.Repo(), "merged resolution\n", st.Head, false); err == nil {
		t.Fatal("amend during a merge in progress must be refused")
	}
	if hgfRanAmendCommit(rec) {
		t.Fatal("the refused amend still ran git commit --amend")
	}
	if head := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); head != st.Head {
		t.Fatalf("HEAD moved by the refused amend: %q -> %q", st.Head, head)
	}
}

// A cherry-pick stopped on a conflict forbids Amend the same way: the
// checkbox is disabled, and the guarded amend is refused without any commit
// --amend invocation reaching git.
func TestHistoryGuardFixAmendRefusedDuringCherryPick(t *testing.T) {
	repo := newGitRepo(t, "hgf-amend-cherry-pick")
	repo.CommitFile("f.txt", "line\n", "base")
	repo.CheckoutNewBranch("side")
	repo.CommitFile("f.txt", "side\n", "side edit")
	sideTip := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Checkout("main")
	repo.CommitFile("f.txt", "main\n", "main edit")
	if _, err := tryGitCommand(repo.Path(), "cherry-pick", sideTip); err == nil {
		t.Fatal("fixture cherry-pick unexpectedly clean")
	}

	h := openChangesHarness(t, repo)
	st := h.app.session.Snapshot().Status
	if st.State != "cherry-pick" {
		t.Fatalf("fixture not cherry-picking: %+v", st)
	}
	if box := hgfAmendBox(t, h); !box.Disabled {
		t.Fatalf("Amend checkbox enabled during a cherry-pick: %+v", box)
	}
	if !hasExactText(h.ui, "Amend is unavailable while a cherry-pick is in progress.") {
		t.Fatalf("cherry-pick refusal reason missing; texts=%q", h.ui.Texts())
	}

	rec := hgfRecording(t, h)
	if err := ops.AmendWithGuard(h.app.session.Repo(), "picked resolution\n", st.Head, false); err == nil {
		t.Fatal("amend during a cherry-pick in progress must be refused")
	}
	if hgfRanAmendCommit(rec) {
		t.Fatal("the refused amend still ran git commit --amend")
	}
}

// --- merging and rebasing references whose names collide ---

// A branch and a tag can share one name. Merging the branch through the
// sidebar menu merges the branch's commit: git resolves a bare name through
// the tag first, so the dialog hands git the full reference, the pinned
// check resolves the branch, and the fast-forward reaches the branch tip.
func TestHistoryGuardFixMergeBranchSharingTagName(t *testing.T) {
	repo := newGitRepo(t, "hgf-merge-dup-branch")
	_, branchCommit := hgfDupBranchFixture(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	rec := hgfRecording(t, h)

	// The branch row shares the tag row's name; the branch section renders
	// above the tags, so the branch is the first visible row of that name.
	hgfRightClickNamedRow(t, h, "dup", 0)
	chooseMergeItem(t, h)
	h.drain()
	confirmMerge(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("merging the branch sharing a tag's name failed: %v", err)
	}
	if head := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); head != branchCommit {
		t.Fatalf("HEAD after the merge = %q, want the branch tip %q — merging the tag would have changed nothing", head, branchCommit)
	}
	if !hgfRanCommand(rec, "merge", "refs/heads/dup") {
		t.Fatal("no merge invocation of refs/heads/dup in the command log")
	}
	hgfLogCommands(t, rec, "merge")
}

// Rebasing onto a branch whose name collides with a tag uses the branch's
// commit as the new base: the replayed feature commit lands on the branch
// tip, and the rebase invocation names the full reference of the branch.
func TestHistoryGuardFixRebaseOntoBranchSharingTagName(t *testing.T) {
	repo := newGitRepo(t, "hgf-rebase-dup-branch")
	_, branchCommit := hgfDupBranchFixture(t, repo)
	repo.CreateBranch("feature")
	repo.Checkout("feature")
	repo.CommitFile("feat.txt", "feature work\n", "feature commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	rec := hgfRecording(t, h)
	openRebaseDialogFromBranch(t, h, "dup")
	drainRebaseInspection(t, h)
	if err := h.ui.Click("Confirm Rebase"); err != nil {
		t.Fatalf("click Confirm Rebase: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("rebasing onto the branch sharing a tag's name failed: %v", err)
	}
	if parent := strings.TrimSpace(repo.Git("rev-parse", "feature^")); parent != branchCommit {
		t.Fatalf("the replayed commit's parent = %q, want the branch tip %q", parent, branchCommit)
	}
	if !hgfRanCommand(rec, "rebase", "refs/heads/dup") {
		t.Fatal("no rebase invocation of refs/heads/dup in the command log")
	}
	hgfLogCommands(t, rec, "rebase")
}

// Merging the tag of a colliding pair through the tag's own menu merges the
// tag's commit, never the branch's: the merge commit's second parent is the
// tag target and the invocation names the tag's full reference.
func TestHistoryGuardFixMergeTagSharingBranchName(t *testing.T) {
	repo := newGitRepo(t, "hgf-merge-dup-tag")
	repo.CommitFile("base.txt", "base\n", "base")
	repo.CheckoutNewBranch("dup")
	branchCommit := repo.CommitFile("branch.txt", "branch work\n", "branch commit")
	repo.Checkout("main")
	// The tag target must not be an ancestor of main, or merging it would be
	// a no-op: it lives on a short-lived line of its own, kept alive by the
	// tag after the line's branch is gone.
	repo.CheckoutNewBranch("tagline")
	tagCommit := repo.CommitFile("tag.txt", "tag target\n", "tag target commit")
	repo.CreateTag("dup")
	repo.Checkout("main")
	repo.Git("branch", "-qD", "tagline")
	mainTip := repo.CommitFile("mainwork.txt", "main\n", "main work")
	if tagCommit == branchCommit || tagCommit == mainTip {
		t.Fatal("fixture: the tag target must differ from the branch tip and main")
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	rec := hgfRecording(t, h)

	// The tag row shares the branch row's name and renders below it.
	hgfRightClickNamedRow(t, h, "dup", 1)
	chooseMergeItem(t, h)
	h.drain()
	confirmMerge(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("merging the tag sharing the branch's name failed: %v", err)
	}
	parents := parentsOf(t, repo.Path(), "HEAD")
	if len(parents) != 2 || parents[1] != tagCommit {
		t.Fatalf("merge commit parents = %v, want the tag target %q as the second parent", parents, tagCommit)
	}
	if slices.Contains(parents, branchCommit) {
		t.Fatalf("the merge joined the branch commit %q instead of the tag's", branchCommit)
	}
	// Git's resolution of a bare name prefers the tag, so for a tag the
	// short spelling already names exactly the object the user picked; the
	// merge runs on it or on the full reference, both spelling the tag.
	if !hgfRanCommand(rec, "merge", "refs/tags/dup") && !hgfRanCommand(rec, "merge", "dup") {
		t.Fatal("no merge invocation naming the tag in the command log")
	}
	if hgfRanCommand(rec, "merge", "refs/heads/dup") {
		t.Fatal("the merge ran on the branch's reference instead of the tag's")
	}
	hgfLogCommands(t, rec, "merge")
}

// A remote-tracking branch and a tag can share one whole slashed name, and
// git's resolution of the bare name prefers the tag. Merging the remote
// branch through the sidebar merges its commit: the fast-forward reaches the
// remote branch tip, not the unrelated tag target.
func TestHistoryGuardFixMergeRemoteBranchSharingTagName(t *testing.T) {
	repo := newGitRepo(t, "hgf-merge-dup-remote")
	repo.CommitFile("base.txt", "base\n", "base")
	mainTip := repo.CommitFile("mainwork.txt", "main\n", "main work")
	repo.AddBareRemote("origin")
	repo.CheckoutNewBranch("xloc")
	xTip := repo.CommitFile("x.txt", "remote branch work\n", "x work")
	repo.Git("push", "-q", "origin", "xloc:refs/heads/x")
	repo.Checkout("main")
	tagCommit := repo.CommitFile("tagtarget.txt", "tag target\n", "tag target commit")
	if tagCommit == xTip {
		t.Fatal("fixture: tag and remote branch must differ")
	}
	repo.Git("tag", "origin/x", tagCommit)
	repo.Git("reset", "-q", "--hard", mainTip)
	if got := lastGitLine(repo.Git("rev-parse", "origin/x")); got != tagCommit {
		t.Fatalf("fixture check: bare origin/x resolves to %q, want the tag %q shadowing the remote branch", got, tagCommit)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "refs/remotes/origin/x")); got != xTip {
		t.Fatalf("fixture check: refs/remotes/origin/x = %q, want %q", got, xTip)
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	rec := hgfRecording(t, h)

	// The remote branch row shares the tag row's name and renders above it.
	hgfRightClickNamedRow(t, h, "origin/x", 0)
	chooseMergeItem(t, h)
	h.drain()
	confirmMerge(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("merging the remote branch sharing a tag's name failed: %v", err)
	}
	if head := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); head != xTip {
		t.Fatalf("HEAD after the merge = %q, want the remote branch tip %q", head, xTip)
	}
	if !hgfRanCommand(rec, "merge", "refs/remotes/origin/x") {
		t.Fatal("no merge invocation of refs/remotes/origin/x in the command log")
	}
	hgfLogCommands(t, rec, "merge")
}

// The self-merge refusal compares full references, so a tag is never the
// current branch even when they share a name: merging the tag dup into the
// checked-out branch dup is an ordinary merge, while merging the branch dup
// into itself is still refused.
func TestHistoryGuardFixMergeTagOfCurrentBranchNameNotSelfMerge(t *testing.T) {
	repo := newGitRepo(t, "hgf-merge-self-vs-tag")
	repo.CommitFile("base.txt", "base\n", "base")
	repo.CheckoutNewBranch("dup")
	branchTip := repo.CommitFile("dupwork.txt", "branch work\n", "branch work")
	tagCommit := repo.CommitFile("tag.txt", "tag target\n", "tag target commit")
	repo.CreateTag("dup")
	repo.Git("reset", "-q", "--hard", branchTip)

	r := git.New(&git.LocalExecutor{Dir: repo.Path(), NoGlobalConfig: true})

	// From the tag's menu the full reference is refs/tags/dup; the current
	// branch is dup, yet this is not merging a branch into itself.
	if err := ops.MergeWithGuard(r, branchTip, "dup", "refs/tags/dup", tagCommit, git.MergeFastForward); err != nil {
		t.Fatalf("merging the tag dup into the branch dup was refused: %v", err)
	}
	if head := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); head != tagCommit {
		t.Fatalf("HEAD after merging the tag = %q, want the tag target %q", head, tagCommit)
	}
	repo.Git("reset", "-q", "--hard", branchTip)

	// The branch itself opened as refs/heads/dup while dup is checked out is
	// still the self-merge the guard refuses.
	err := ops.MergeWithGuard(r, branchTip, "dup", "refs/heads/dup", branchTip, git.MergeFastForward)
	if err == nil {
		t.Fatal("merging the current branch into itself must be refused")
	}
	if !strings.Contains(err.Error(), "into itself") {
		t.Fatalf("self-merge error = %q, want it to say into itself", err)
	}
	if strings.Contains(err.Error(), "refs/heads/") {
		t.Fatalf("self-merge error names the full reference %q, want the branch's short name", err)
	}
}

// Without colliding names nothing changes for the user: merging a local
// branch, a remote-tracking branch and a tag produces exactly the merge
// commit subjects git composes for the familiar short names.
func TestHistoryGuardFixMergeMessagesUnchangedWithoutCollision(t *testing.T) {
	repo := newGitRepo(t, "hgf-merge-messages")
	repo.CommitFile("base.txt", "base\n", "base")
	repo.CheckoutNewBranch("feature")
	repo.CommitFile("feat.txt", "feat\n", "feature work")
	repo.Checkout("main")
	repo.CommitFile("mainwork.txt", "main\n", "main work")
	repo.Git("tag", "v1", "feature")
	repo.AddBareRemote("origin")
	repo.Git("push", "-q", "origin", "feature:refs/heads/rfeature")
	repo.Git("fetch", "-q", "origin")

	r := git.New(&git.LocalExecutor{Dir: repo.Path(), NoGlobalConfig: true})
	mainTip := strings.TrimSpace(repo.Git("rev-parse", "main"))

	cases := []struct {
		name    string
		source  string
		wantMsg string
	}{
		{"local branch", "refs/heads/feature", "Merge branch 'feature'"},
		{"remote branch", "refs/remotes/origin/rfeature", "Merge remote-tracking branch 'origin/rfeature'"},
		{"tag", "refs/tags/v1", "Merge tag 'v1'"},
	}
	for _, tc := range cases {
		repo.Git("reset", "-q", "--hard", mainTip)
		expectedOID := strings.TrimSpace(repo.Git("rev-parse", tc.source+"^{commit}"))
		head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
		if err := ops.MergeWithGuard(r, head, "main", tc.source, expectedOID, git.MergeNoFastForward); err != nil {
			t.Fatalf("%s: merge failed: %v", tc.name, err)
		}
		if got := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); got != tc.wantMsg {
			t.Errorf("%s: merge commit subject = %q, want %q", tc.name, got, tc.wantMsg)
		}
	}
}

// --- the same scenarios over SSH ---

// The rebase conflict stop refuses Amend over SSH exactly as it does
// locally: the checkbox is disabled, the guarded amend is refused, the
// upstream base commit is untouched, and the replayed commit survives on the
// server.
func TestHistoryGuardFixSSHAmendRefusedAtRebaseConflictStop(t *testing.T) {
	srepo, srv := loopbackSSHRepo(t)
	dir := srepo.Path
	gitSSH := func(args ...string) string { return srv.RunGit(t, dir, args...) }
	writeSSH := func(content string) {
		srv.WriteFile(t, dir, "f.txt", []byte(content))
	}

	base := strings.TrimSpace(gitSSH("rev-parse", "HEAD"))
	writeSSH("l1\nl2\nl3\n")
	gitSSH("add", "f.txt")
	gitSSH("commit", "-q", "-m", "base")
	fbase := strings.TrimSpace(gitSSH("rev-parse", "HEAD"))
	gitSSH("branch", "upstream")
	gitSSH("checkout", "-q", "upstream")
	writeSSH("l1\nupstream\nl3\n")
	gitSSH("commit", "-q", "-am", "upstream")
	upstreamTip := strings.TrimSpace(gitSSH("rev-parse", "HEAD"))
	gitSSH("checkout", "-q", "main")
	gitSSH("reset", "-q", "--hard", fbase)
	writeSSH("l1\nmine\nl3\n")
	gitSSH("commit", "-q", "-am", "mine")
	conflicting := strings.TrimSpace(gitSSH("rev-parse", "HEAD"))
	if base == fbase {
		t.Fatal("fixture: the base commit did not move")
	}
	out := srv.RunShell(t, "git -C "+git.ShellQuote(dir)+" rebase upstream >/dev/null 2>&1; echo rc=$?")
	if !strings.Contains(out, "rc=1") {
		t.Fatalf("fixture rebase did not stop on a conflict: %q", out)
	}

	h := newTestApp(t)
	h.openRepo(srepo)
	h.drain()
	st := h.app.session.Snapshot().Status
	if st.State != "rebase" || !st.Conflicted() {
		t.Fatalf("fixture not stopped on a conflict: %+v", st)
	}
	if box := hgfAmendBox(t, h); !box.Disabled {
		t.Fatalf("Amend checkbox enabled at a rebase conflict stop over SSH: %+v", box)
	}
	err := ops.AmendWithGuard(h.app.session.Repo(), "user amend message\n", st.Head, false)
	if err == nil {
		t.Fatal("amend during a rebase conflict stop must be refused over SSH")
	}
	if got := strings.TrimSpace(gitSSH("rev-parse", "HEAD")); got != upstreamTip {
		t.Fatalf("the upstream base commit %q was rewritten into %q", upstreamTip, got)
	}
	if msg := strings.TrimSpace(gitSSH("log", "-1", "--format=%s")); msg != "upstream" {
		t.Fatalf("the upstream commit's message was replaced: %q", msg)
	}
	if got := strings.TrimSpace(gitSSH("rev-parse", "main")); got != conflicting {
		t.Fatalf("the replayed commit %q vanished: main at %q", conflicting, got)
	}
}

// Merging a branch that shares a tag's name merges the branch's commit over
// SSH too: the fast-forward reaches the branch tip on the server.
func TestHistoryGuardFixSSHMergeBranchSharingTagName(t *testing.T) {
	srepo, srv := loopbackSSHRepo(t)
	dir := srepo.Path
	gitSSH := func(args ...string) string { return srv.RunGit(t, dir, args...) }

	srv.WriteFile(t, dir, "tag.txt", []byte("tag target\n"))
	gitSSH("add", "tag.txt")
	gitSSH("commit", "-q", "-m", "tag target commit")
	gitSSH("tag", "dup")
	gitSSH("branch", "dup")
	gitSSH("checkout", "-q", "dup")
	srv.WriteFile(t, dir, "branch.txt", []byte("branch work\n"))
	gitSSH("add", "branch.txt")
	gitSSH("commit", "-q", "-m", "branch commit")
	branchCommit := strings.TrimSpace(gitSSH("rev-parse", "HEAD"))
	gitSSH("checkout", "-q", "main")

	h := newTestApp(t)
	openHistoryPage(t, h, srepo)
	rec := hgfRecording(t, h)
	hgfRightClickNamedRow(t, h, "dup", 0)
	chooseMergeItem(t, h)
	h.drain()
	confirmMerge(t, h)

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("merging the branch sharing a tag's name over SSH failed: %v", err)
	}
	if head := strings.TrimSpace(gitSSH("rev-parse", "HEAD")); head != branchCommit {
		t.Fatalf("HEAD after the merge = %q, want the branch tip %q", head, branchCommit)
	}
	if !hgfRanCommand(rec, "merge", "refs/heads/dup") {
		t.Fatal("no merge invocation of refs/heads/dup in the command log")
	}
}
