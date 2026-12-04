package app

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// customCommandsFixture builds a repository with two commits on main and the
// branch feature/x one commit ahead, returns it with the two hashes.
func customCommandsFixture(t *testing.T, name string) (*gitRepoFixture, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	first := repo.CommitFile("a.txt", "one\n", "first commit")
	repo.CheckoutNewBranch("feature/x")
	tip := repo.CommitFile("b.txt", "two\n", "feature work")
	repo.Checkout("main")
	second := repo.CommitFile("c.txt", "three\n", "second commit")
	_ = second
	return repo, first, tip
}

// The Custom Commands submenu of the commit and branch context menus lists
// exactly the supported commands of that target in the order the settings
// hold them: a target without commands shows no submenu, unsupported
// commands never appear, and the batch menu of several branches has none.
func TestCustomCommandMenuPresenceOrderAndUnsupported(t *testing.T) {
	// The target filter preserves the settings order and drops everything
	// unsupported.
	cmds := []store.CustomCommand{
		{Name: "Zulu", Command: "tag z-${sha}", Kind: "git", Target: "commit"},
		{Name: "Alpha", Command: "tag a-${sha}", Kind: "git", Target: "commit"},
		{Name: "Repo scoped", Command: "log", Kind: "git", Target: "repository"},
		{Name: "Process", Command: "open .", Kind: "process", Target: "commit"},
		{Name: "Dialog one", Command: "log", Kind: "git", Target: "commit", UI: &store.CommandUI{Title: "Ask"}},
		{Name: "Branch one", Command: "tag b-${branch}", Kind: "git", Target: "branch"},
	}
	got := customCommandsForTarget(cmds, "commit")
	if len(got) != 2 || got[0].Name != "Zulu" || got[1].Name != "Alpha" {
		names := []string{}
		for _, cmd := range got {
			names = append(names, cmd.Name)
		}
		t.Fatalf("customCommandsForTarget(commit) = %v, want [Zulu Alpha]", names)
	}
	got = customCommandsForTarget(cmds, "branch")
	if len(got) != 1 || got[0].Name != "Branch one" {
		t.Fatalf("customCommandsForTarget(branch) = %+v, want only Branch one", got)
	}

	repo, first, _ := customCommandsFixture(t, "cc-menu")
	repo.CheckoutNewBranch("feature/y")
	repo.Checkout("main")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag commit", Command: "tag cc-${sha} ${sha}", Kind: "git", Target: "commit"},
		store.CustomCommand{Name: "Second commit cmd", Command: "log -1 ${sha}", Kind: "git", Target: "commit"},
		store.CustomCommand{Name: "Web one", Command: "https://example.com/${sha}", Kind: "url", Target: "commit"},
		store.CustomCommand{Name: "Tag branch", Command: "tag cb-${branch} ${sha}", Kind: "git", Target: "branch"},
	)
	openHistoryPage(t, h, repo.StoreRepo())

	// The commit row carries the submenu with exactly the two commit
	// commands; the unsupported url one is absent.
	row := commitRowLabel(first, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	if !slices.Contains(menu, "Custom Commands") {
		t.Fatalf("commit menu %q missing Custom Commands", menu)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Web one"); err == nil || !strings.Contains(err.Error(), "no item") {
		t.Fatalf("the unsupported url command is offered: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err == nil || !strings.Contains(err.Error(), "no item") {
		t.Fatalf("the branch command is offered on a commit: %v", err)
	}
	h.ui.CloseMenu()

	// Both commit commands are there and enabled — choosing one proves it;
	// the run is undone right after.
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row again: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err != nil {
		t.Fatalf("choose Tag commit: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/tags/cc-"+first); got != first {
		t.Fatalf("tag cc-%s = %q, want %q", first[:7], got, first)
	}
	repo.Git("tag", "-d", "cc-"+first)
	h.app.session.Reload()
	h.drain()

	// A branch row carries the branch commands alone.
	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu = h.ui.Menu()
	if !slices.Contains(menu, "Custom Commands") {
		t.Fatalf("branch menu %q missing Custom Commands", menu)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err == nil || !strings.Contains(err.Error(), "no item") {
		t.Fatalf("the commit command is offered on a branch: %v", err)
	}
	h.ui.CloseMenu()

	// The batch menu of several branches has no Custom Commands submenu.
	selectBranchesForBatch(t, h, "feature/x", "feature/y")
	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click selected feature/x: %v", err)
	}
	menu = h.ui.Menu()
	if slices.Contains(menu, "Custom Commands") {
		t.Fatalf("the batch menu %q must not offer Custom Commands", menu)
	}
	h.ui.CloseMenu()

	// Without any branch commands the branch menu loses the submenu.
	prefs := h.store.Settings()
	kept := prefs.Commands[:0]
	for _, cmd := range prefs.Commands {
		if cmd.Target != "branch" {
			kept = append(kept, cmd)
		}
	}
	prefs.Commands = kept
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}
	if err := h.ui.RightClick("main"); err != nil {
		t.Fatalf("right-click main: %v", err)
	}
	menu = h.ui.Menu()
	if slices.Contains(menu, "Custom Commands") {
		t.Fatalf("the branch menu %q still offers Custom Commands without branch commands", menu)
	}
	h.ui.CloseMenu()
}

// While a write is in flight the items of the Custom Commands submenu
// disable, exactly like the other write operations of the same menu.
func TestCustomCommandMenuDisabledWhileBusy(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-menu-busy")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag branch", Command: "tag cb-${branch}", Kind: "git", Target: "branch"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	repo.WriteFile("pending.txt", "pending\n")
	h.app.session.Reload()
	h.drain()
	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage pending.txt"); err != nil {
		t.Fatalf("click Stage pending.txt: %v", err)
	}
	stageWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the stage worker is held")
	}

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x while busy: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Tag branch while busy = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(stageWorker)
	h.drain()
}

// A Git command of a commit runs through its row's context menu with the
// commit's hash substituted: the tag lands exactly on the clicked commit,
// the activity records the command's name and its success, and the toast
// reports it.
func TestCustomCommandRunGitOnCommit(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-run-git")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag commit", Command: "tag cc-${sha} ${sha}", Kind: "git", Target: "commit"},
	)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(first, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err != nil {
		t.Fatalf("choose Tag commit: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/tags/cc-"+first); got != first {
		t.Fatalf("tag cc-%s… = %q, want the clicked commit %q", first[:7], got, first)
	}
	if !h.ui.HasText("Tag commit finished") {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
	var entry *activityEntry
	for _, e := range activityEntries(h) {
		if e.label == "Tag commit" {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Tag commit activity entry among %d entries", len(activityEntries(h)))
	}
	if entry.status() != activitySucceeded {
		t.Fatalf("entry status = %q, want Succeeded", entry.status())
	}
}

// A shell command of a branch runs in the top folder of the repository with
// every placeholder exported: the file it writes holds the branch's short
// name, its full ref, the commit it points at and the repository path, byte
// for byte, including the space and dollar of a path that carries them.
func TestCustomCommandRunScriptOnBranch(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "repo with $pace")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := &gitRepoFixture{t: t, name: "repo with $pace", dir: dir}
	repo.Git("init", "-b", "main")
	repo.Git("config", "user.name", "Branchline Test")
	repo.Git("config", "user.email", "test@branchline.local")
	repo.CommitFile("a.txt", "one\n", "first commit")
	repo.CheckoutNewBranch("feature/x")
	repo.CommitFile("b.txt", "two\n", "feature work")
	repo.Checkout("main")
	tip := branchHash(t, repo, "feature/x")

	h := newTestApp(t)
	script := `printf '%s' "${branch}" > out-branch.txt
printf '%s' "${ref}" > out-ref.txt
printf '%s' "${sha}" > out-sha.txt
printf '%s' "${repo}" > out-repo.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write vars", Command: script, Kind: "bash", Target: "branch"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write vars"); err != nil {
		t.Fatalf("choose Write vars: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	for file, want := range map[string]string{
		"out-branch.txt": "feature/x",
		"out-ref.txt":    "refs/heads/feature/x",
		"out-sha.txt":    tip,
		"out-repo.txt":   repo.Path(),
	} {
		assertFileBytes(t, repo, file, want)
	}
}

// A command with Ask before running shows the confirmation first: the dialog
// names the command and shows the rendered command in monospace, Cancel runs
// nothing, and Run alone runs it.
func TestCustomCommandConfirmDialogCancelAndRun(t *testing.T) {
	repo, _, tip := customCommandsFixture(t, "cc-confirm")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag branch", Command: "tag cb-${branch} ${sha}", Kind: "git", Target: "branch", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err != nil {
		t.Fatalf("choose Tag branch: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()

	if !hasExactText(h.ui, `Run "Tag branch"?`) {
		t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
	}
	wantDisplay := "git tag cb-feature/x " + tip
	if !hasExactText(h.ui, wantDisplay) {
		t.Fatalf("dialog misses the rendered command %q; texts=%q", wantDisplay, h.ui.Texts())
	}

	// Cancel closes the dialog and runs nothing.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.drain()
	if hasExactText(h.ui, `Run "Tag branch"?`) {
		t.Fatal("the dialog survived its Cancel")
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out.txt")); err == nil {
		t.Fatal("the canceled command still ran")
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/cb-feature/x"); err == nil {
		t.Fatalf("the canceled command still tagged: %q", out)
	}
	for _, e := range activityEntries(h) {
		if e.label == "Tag branch" {
			t.Fatal("the canceled command recorded an activity entry")
		}
	}

	// Choosing the item again and confirming with Run runs the command.
	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x again: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err != nil {
		t.Fatalf("choose Tag branch again: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the confirmed command failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/tags/cb-feature/x"); got != tip {
		t.Fatalf("tag cb-feature/x = %q, want %q", got, tip)
	}
	if !h.ui.HasText("Tag branch finished") {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
}

// A command that exits nonzero is an ordinary write failure: the session
// carries the error, the activity entry records it as failed, and no success
// toast shows.
func TestCustomCommandRunFailure(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-run-fail")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Always fails", Command: "exit 3", Kind: "bash", Target: "branch"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Always fails"); err != nil {
		t.Fatalf("choose Always fails: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("the failing command produced no action error")
	}
	if h.ui.HasText("Always fails finished") {
		t.Fatal("the failed command toasted a success")
	}
	var entry *activityEntry
	for _, e := range activityEntries(h) {
		if e.label == "Always fails" {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Always fails activity entry among %d entries", len(activityEntries(h)))
	}
	if entry.status() != activityFailed {
		t.Fatalf("entry status = %q, want Failed", entry.status())
	}
}

// When the command is deleted from the settings after the confirmation
// dialog opened, confirming runs nothing: the runner looks the command up
// again by name and target and a missing one never executes.
func TestCustomCommandRunDeletedBeforeRun(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-deleted")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag branch", Command: "tag cb-${branch}", Kind: "git", Target: "branch", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err != nil {
		t.Fatalf("choose Tag branch: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Tag branch"?`) {
		t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
	}

	// Delete the command behind the open dialog.
	prefs := h.store.Settings()
	prefs.Commands = nil
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}

	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v", err)
	}
	h.drain()

	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/cb-feature/x"); err == nil {
		t.Fatalf("the deleted command still tagged: %q", out)
	}
	for _, e := range activityEntries(h) {
		if e.label == "Tag branch" {
			t.Fatal("the deleted command recorded an activity entry")
		}
	}
	if h.ui.HasText("Tag branch finished") {
		t.Fatal("the deleted command toasted a success")
	}
	want := `"Tag branch" changed after this dialog opened. Choose it again to run the new version.`
	if !h.ui.HasText(want) {
		t.Fatalf("the changed-command explanation %q is missing; texts=%q", want, h.ui.Texts())
	}
}

// The display rendering of a shell or Git command substitutes every
// placeholder with its value in a single pass, so a value containing another
// placeholder's spelling (such as a branch named x${sha}) is never expanded
// a second time.
func TestCustomCommandDisplaySubstitution(t *testing.T) {
	values := [][2]string{
		{"branch", "x${sha}"},
		{"ref", "refs/heads/x${sha}"},
		{"sha", "abc123"},
		{"repo", "/tmp/r${branch}"},
	}
	got := substituteForDisplay(`printf '%s' "${branch}" ${sha} ${repo}`, values)
	want := `printf '%s' "x${sha}" abc123 /tmp/r${branch}`
	if got != want {
		t.Fatalf("substituteForDisplay = %q, want %q", got, want)
	}
	gitCmd := store.CustomCommand{Name: "Tag", Command: "tag cc-${branch} ${sha}", Kind: "git", Target: "branch"}
	if gotGit := customCommandDisplayText(gitCmd, values); gotGit != "git tag 'cc-x${sha}' abc123" {
		t.Fatalf("customCommandDisplayText(git) = %q, want %q", gotGit, "git tag 'cc-x${sha}' abc123")
	}
}

// A legal Git branch whose name contains another placeholder token (x${sha})
// reaches both the confirmation dialog and the real execution unchanged: the
// Git command tags cc-x${sha} and the shell command writes literal x${sha}.
func TestCustomCommandPlaceholderSinglePassInConfirmAndRun(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-single-pass")
	branchName := "x${sha}"
	repo.CheckoutNewBranch(branchName)
	tip := repo.CommitFile("tricky.txt", "tricky\n", "tricky branch commit")
	repo.Checkout("main")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag tricky", Command: "tag cc-${branch} ${sha}", Kind: "git", Target: "branch", Confirm: true},
		store.CustomCommand{Name: "Dump tricky", Command: `printf '%s' "${branch}" > tricky-out.txt`, Kind: "bash", Target: "branch", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Git command through confirm dialog.
	if err := h.ui.RightClick(branchName); err != nil {
		t.Fatalf("right-click %s: %v", branchName, err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag tricky"); err != nil {
		t.Fatalf("choose Tag tricky: %v", err)
	}
	h.ui.Frame()
	wantGitDisplay := "git tag 'cc-x${sha}' " + tip
	if !hasExactText(h.ui, wantGitDisplay) {
		t.Fatalf("git confirm dialog misses %q; texts=%q", wantGitDisplay, h.ui.Texts())
	}
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run for Tag tricky: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Tag tricky failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/tags/cc-"+branchName); got != tip {
		t.Fatalf("tag cc-%s = %q, want %q", branchName, got, tip)
	}

	// Shell script command through confirm dialog.
	if err := h.ui.RightClick(branchName); err != nil {
		t.Fatalf("right-click %s again: %v", branchName, err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Dump tricky"); err != nil {
		t.Fatalf("choose Dump tricky: %v", err)
	}
	h.ui.Frame()
	wantScriptDisplay := `printf '%s' "x${sha}" > tricky-out.txt`
	if !hasExactText(h.ui, wantScriptDisplay) {
		t.Fatalf("script confirm dialog misses %q; texts=%q", wantScriptDisplay, h.ui.Texts())
	}
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run for Dump tricky: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Dump tricky failed: %v", err)
	}
	assertFileBytes(t, repo, "tricky-out.txt", branchName)
}

// The confirmation dialog opens on the History page too (counted as a main
// window dialog), and switching repositories discards an open confirmation so
// nothing from the previous repository can execute against the new one.
func TestCustomCommandConfirmDialogOnHistoryAndRepoSwitch(t *testing.T) {
	repoA, firstA, _ := customCommandsFixture(t, "cc-hist-a")
	repoB, _, _ := customCommandsFixture(t, "cc-hist-b")

	h := newTestApp(t, repoA.StoreRepo(), repoB.StoreRepo())
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag commit", Command: "tag ch-${sha} ${sha}", Kind: "git", Target: "commit", Confirm: true},
	)
	openHistoryPage(t, h, repoA.StoreRepo())

	// Confirm dialog opens from a commit row on the History page and counts
	// toward the main window's open-dialog state.
	row := commitRowLabel(firstA, "first commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err != nil {
		t.Fatalf("choose Tag commit: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Tag commit"?`) {
		t.Fatalf("confirm dialog missing on History page; texts=%q", h.ui.Texts())
	}
	if !h.app.dialogOpen {
		t.Fatal("confirm dialog did not count into dialogOpen")
	}
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run on History page: %v", err)
	}
	h.drain()
	if got := gitOutTrim(t, repoA.Path(), "rev-parse", "refs/tags/ch-"+firstA); got != firstA {
		t.Fatalf("tag ch-%s = %q, want %q", firstA[:7], got, firstA)
	}

	// Open the confirm dialog again, then switch to repo B: the dialog closes
	// with the generation change and leaves both repositories untouched.
	repoA.Git("tag", "-d", "ch-"+firstA)
	h.app.session.Reload()
	h.drain()
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row again: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err != nil {
		t.Fatalf("choose Tag commit again: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Tag commit"?`) {
		t.Fatalf("confirm dialog missing before repo switch; texts=%q", h.ui.Texts())
	}

	h.openRepo(repoB.StoreRepo())
	h.drain()
	if hasExactText(h.ui, `Run "Tag commit"?`) {
		t.Fatalf("confirm dialog survived switching repositories; texts=%q", h.ui.Texts())
	}
	if h.app.dialogOpen {
		t.Fatal("dialogOpen stayed true after switching repositories")
	}
	if out, err := tryGitCommand(repoA.Path(), "rev-parse", "--verify", "refs/tags/ch-"+firstA); err == nil {
		t.Fatalf("repo A got tagged after switch: %q", out)
	}
	if out, err := tryGitCommand(repoB.Path(), "rev-parse", "--verify", "refs/tags/ch-"+firstA); err == nil {
		t.Fatalf("repo B got tagged after switch: %q", out)
	}
}

// Looking the command up again by name and target before running means a
// command renamed or retargeted while the confirmation dialog is open never
// executes, and neither does one whose text was edited in the meantime: the
// run verifies against the copy the dialog stored at its opening, refuses
// with an explanation, and nothing executes.
func TestCustomCommandChangedBeforeConfirm(t *testing.T) {
	openConfirm := func(t *testing.T, h *testHarness) {
		t.Helper()
		if err := h.ui.RightClick("feature/x"); err != nil {
			t.Fatalf("right-click feature/x: %v", err)
		}
		if err := h.ui.ChooseMenuItem("Custom Commands", "Tag branch"); err != nil {
			t.Fatalf("choose Tag branch: %v", err)
		}
		h.ui.Frame()
		if !hasExactText(h.ui, `Run "Tag branch"?`) {
			t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
		}
	}

	t.Run("renamed does not run", func(t *testing.T) {
		repo, _, _ := customCommandsFixture(t, "cc-renamed")
		h := newTestApp(t)
		seedCommands(t, h, store.CustomCommand{Name: "Tag branch", Command: "tag renamed-${branch}", Kind: "git", Target: "branch", Confirm: true})
		h.openRepo(repo.StoreRepo())
		h.drain()

		openConfirm(t, h)
		prefs := h.store.Settings()
		prefs.Commands[0].Name = "Other name"
		if err := h.store.SetSettings(prefs); err != nil {
			t.Fatal(err)
		}
		if err := h.ui.Click("Run"); err != nil {
			t.Fatalf("click Run: %v", err)
		}
		h.drain()
		want := `"Tag branch" changed after this dialog opened. Choose it again to run the new version.`
		if !h.ui.HasText(want) {
			t.Fatalf("the changed-command explanation %q is missing; texts=%q", want, h.ui.Texts())
		}
		if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/renamed-feature/x"); err == nil {
			t.Fatalf("renamed command still tagged: %q", out)
		}
	})

	t.Run("retargeted does not run", func(t *testing.T) {
		repo, _, _ := customCommandsFixture(t, "cc-retargeted")
		h := newTestApp(t)
		seedCommands(t, h, store.CustomCommand{Name: "Tag branch", Command: "tag retarget-${branch}", Kind: "git", Target: "branch", Confirm: true})
		h.openRepo(repo.StoreRepo())
		h.drain()

		openConfirm(t, h)
		prefs := h.store.Settings()
		prefs.Commands[0].Target = "commit"
		prefs.Commands[0].Command = "tag retarget-${sha}"
		if err := h.store.SetSettings(prefs); err != nil {
			t.Fatal(err)
		}
		if err := h.ui.Click("Run"); err != nil {
			t.Fatalf("click Run: %v", err)
		}
		h.drain()
		want := `"Tag branch" changed after this dialog opened. Choose it again to run the new version.`
		if !h.ui.HasText(want) {
			t.Fatalf("the changed-command explanation %q is missing; texts=%q", want, h.ui.Texts())
		}
		if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/retarget-feature/x"); err == nil {
			t.Fatalf("retargeted command still tagged: %q", out)
		}
	})

	t.Run("edited content does not run", func(t *testing.T) {
		repo, _, _ := customCommandsFixture(t, "cc-edited")
		h := newTestApp(t)
		seedCommands(t, h, store.CustomCommand{Name: "Tag branch", Command: "tag old-${branch} ${sha}", Kind: "git", Target: "branch", Confirm: true})
		h.openRepo(repo.StoreRepo())
		h.drain()

		openConfirm(t, h)
		prefs := h.store.Settings()
		prefs.Commands[0].Command = "tag new-${branch} ${sha}"
		if err := h.store.SetSettings(prefs); err != nil {
			t.Fatal(err)
		}
		if err := h.ui.Click("Run"); err != nil {
			t.Fatalf("click Run: %v", err)
		}
		h.drain()
		want := `"Tag branch" changed after this dialog opened. Choose it again to run the new version.`
		if !h.ui.HasText(want) {
			t.Fatalf("the changed-command explanation %q is missing; texts=%q", want, h.ui.Texts())
		}
		if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/old-feature/x"); err == nil {
			t.Fatalf("the displayed command ran: %q", out)
		}
		if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/new-feature/x"); err == nil {
			t.Fatalf("the edited command ran: %q", out)
		}
	})
}

// Non-ASCII branch names and repository paths with spaces round-trip byte for
// byte through both Git custom commands and shell scripts.
func TestCustomCommandNonASCIIBranchAndRepoPath(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "repo 空间 测试")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := &gitRepoFixture{t: t, name: "repo 空间 测试", dir: dir}
	repo.Git("init", "-b", "main")
	repo.Git("config", "user.name", "Branchline Test")
	repo.Git("config", "user.email", "test@branchline.local")
	repo.CommitFile("a.txt", "one\n", "first commit")
	repo.CheckoutNewBranch("发布/x")
	tip := repo.CommitFile("b.txt", "two\n", "unicode work")
	repo.Checkout("main")

	h := newTestApp(t)
	script := `printf '%s' "${branch}" > out-branch.txt
printf '%s' "${ref}" > out-ref.txt
printf '%s' "${sha}" > out-sha.txt
printf '%s' "${repo}" > out-repo.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag unicode", Command: "tag u-${branch} ${sha}", Kind: "git", Target: "branch"},
		store.CustomCommand{Name: "Write unicode", Command: script, Kind: "bash", Target: "branch"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("发布/x"); err != nil {
		t.Fatalf("right-click 发布/x: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag unicode"); err != nil {
		t.Fatalf("choose Tag unicode: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Tag unicode failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/tags/u-发布/x"); got != tip {
		t.Fatalf("unicode tag = %q, want %q", got, tip)
	}

	if err := h.ui.RightClick("发布/x"); err != nil {
		t.Fatalf("right-click 发布/x again: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write unicode"); err != nil {
		t.Fatalf("choose Write unicode: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Write unicode failed: %v", err)
	}
	for file, want := range map[string]string{
		"out-branch.txt": "发布/x",
		"out-ref.txt":    "refs/heads/发布/x",
		"out-sha.txt":    tip,
		"out-repo.txt":   repo.Path(),
	} {
		assertFileBytes(t, repo, file, want)
	}
}

// customCommandsForTarget keeps the order of the settings.
func TestCustomCommandsForTargetOrder(t *testing.T) {
	cmds := []store.CustomCommand{
		{Name: "one", Command: "a", Kind: "git", Target: "branch"},
		{Name: "two", Command: "b", Kind: "git", Target: "branch"},
		{Name: "three", Command: "c", Kind: "git", Target: "branch"},
	}
	got := customCommandsForTarget(cmds, "branch")
	names := []string{}
	for _, cmd := range got {
		names = append(names, cmd.Name)
	}
	if !reflect.DeepEqual(names, []string{"one", "two", "three"}) {
		t.Fatalf("order = %v, want the settings order", names)
	}
}
