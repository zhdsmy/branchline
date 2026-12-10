package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// A shell command of a tag runs with the tag's placeholders exported: the
// tag's name, its full ref, the commit it points at and the repository path.
// A lightweight tag's commit is simply the commit it names.
func TestCustomCommandTagTargetLightweight(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-tag-lw")
	repo.Git("tag", "lw-tag", first)

	h := newTestApp(t)
	script := `printf '%s' "${tag}" > out-tag.txt
printf '%s' "${ref}" > out-ref.txt
printf '%s' "${sha}" > out-sha.txt
printf '%s' "${repo}" > out-repo.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write tag vars", Command: script, Kind: "bash", Target: "tag"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("lw-tag"); err != nil {
		t.Fatalf("right-click lw-tag: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	found := false
	for _, item := range menu {
		if item == "Custom Commands" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tag menu %q missing Custom Commands", menu)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write tag vars"); err != nil {
		t.Fatalf("choose Write tag vars: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	for file, want := range map[string]string{
		"out-tag.txt":  "lw-tag",
		"out-ref.txt":  "refs/tags/lw-tag",
		"out-sha.txt":  first,
		"out-repo.txt": repo.Path(),
	} {
		assertFileBytes(t, repo, file, want)
	}
}

// For an annotated tag the ${sha} placeholder is the commit the tag peels
// to, never the tag object itself: a git log of ${sha} reads the tagged
// commit's subject, and a rev-parse of the placeholder equals the commit.
func TestCustomCommandTagTargetAnnotated(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-tag-ann")
	repo.Git("tag", "-a", "ann-tag", "-m", "annotated release", first)

	h := newTestApp(t)
	script := `printf '%s' "${sha}" > out-ann-sha.txt
git log -1 --format=%s "${sha}" > out-ann-subject.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write annotated", Command: script, Kind: "bash", Target: "tag"},
		store.CustomCommand{Name: "Tag commit from tag", Command: "tag cc-from-tag ${sha}", Kind: "git", Target: "tag"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("ann-tag"); err != nil {
		t.Fatalf("right-click ann-tag: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write annotated"); err != nil {
		t.Fatalf("choose Write annotated: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	assertFileBytes(t, repo, "out-ann-sha.txt", first)
	assertFileBytes(t, repo, "out-ann-subject.txt", "first commit\n")

	// The Git command path agrees: tagging ${sha} tags the commit, so
	// peeling the new tag lands on the first commit.
	if err := h.ui.RightClick("ann-tag"); err != nil {
		t.Fatalf("right-click ann-tag again: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit from tag"); err != nil {
		t.Fatalf("choose Tag commit from tag: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Tag commit from tag failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "rev-parse", "refs/tags/cc-from-tag^{commit}"); got != first {
		t.Fatalf("cc-from-tag peeled = %q, want the annotated tag's commit %q", got, first)
	}
}

// A tag name carrying a dollar sign and both quote characters reaches the
// shell script byte for byte as data: no expansion, no re-parse, no part of
// it executed, exactly as the branch safety the earlier steps proved.
func TestCustomCommandTagTargetShellSafety(t *testing.T) {
	repo, first, _ := customCommandsFixture(t, "cc-tag-safety")
	tagName := `cc$tag'with"quote`
	repo.Git("tag", tagName, first)

	h := newTestApp(t)
	script := `printf '%s' "${tag}" > out-safety-tag.txt
printf '%s' "${ref}" > out-safety-ref.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write safety", Command: script, Kind: "bash", Target: "tag"},
		store.CustomCommand{Name: "Config safety", Command: "config branchline.safetytag ${tag}", Kind: "git", Target: "tag"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick(tagName); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", tagName, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write safety"); err != nil {
		t.Fatalf("choose Write safety: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Write safety failed: %v", err)
	}
	assertFileBytes(t, repo, "out-safety-tag.txt", tagName)
	assertFileBytes(t, repo, "out-safety-ref.txt", "refs/tags/"+tagName)

	if err := h.ui.RightClick(tagName); err != nil {
		t.Fatalf("right-click %q again: %v", tagName, err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Config safety"); err != nil {
		t.Fatalf("choose Config safety: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Config safety failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.safetytag"); got != tagName {
		t.Fatalf("branchline.safetytag = %q, want the tag name %q byte for byte", got, tagName)
	}
}

// A shell command of a stash entry runs with its placeholders exported:
// stash@{N} as it stood when the menu opened, the entry's commit and the
// repository path.
func TestCustomCommandStashTargetValues(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-values")
	stashHash := strings.TrimSpace(repo.Git("rev-parse", "stash@{0}"))

	h := newTestApp(t)
	script := `printf '%s' "${stash}" > out-stash.txt
printf '%s' "${sha}" > out-stash-sha.txt
printf '%s' "${repo}" > out-stash-repo.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash vars", Command: script, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	menu := h.ui.Menu()
	found := false
	for _, item := range menu {
		if item == "Custom Commands" {
			found = true
		}
	}
	if !found {
		t.Fatalf("stash menu %q missing Custom Commands", menu)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write stash vars"); err != nil {
		t.Fatalf("choose Write stash vars: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	for file, want := range map[string]string{
		"out-stash.txt":      "stash@{0}",
		"out-stash-sha.txt":  stashHash,
		"out-stash-repo.txt": repo.Path(),
	} {
		assertFileBytes(t, repo, file, want)
	}
}

// The reflog position of a stash entry moves when a newer stash lands: a
// command chosen for the entry that was stash@{0} must not run against
// whatever sits at stash@{0} now. The run verifies the position still
// resolves to the entry the menu captured, refuses with an explanation when
// it does not, and nothing of the command executes.
func TestCustomCommandStashMovedRefuses(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-moved")

	h := newTestApp(t)
	// The file carries the sha placeholder: the one value that differs
	// between the captured entry and the one shifted into its place, so the
	// file's content tells the right entry's run from the wrong one's.
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${sha}" > out-stash-moved.txt`, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Open the menu on the entry, then push a second stash outside the app:
	// the entry the menu captured slips to stash@{1} and stash@{0} is the new
	// one, while the open menu still speaks for the old.
	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	repo.WriteFile("newer.txt", "newer change\n")
	pushStashCLI(t, repo, "newer stash")

	if err := h.ui.ChooseMenuItem("Custom Commands", "Write stash file"); err != nil {
		t.Fatalf("choose Write stash file: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if !h.ui.HasText("The stash list changed after the menu opened. Choose the command again.") {
		t.Fatalf("the stash-changed explanation is missing; texts=%q", h.ui.Texts())
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-moved.txt")); err == nil {
		t.Fatal("the refused command still wrote its file")
	}
}

// Without a shift the same command runs: the positive control of the refusal
// test — the refusal above is the reflog check, not a broken command.
func TestCustomCommandStashUnmovedRuns(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-unmoved")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${stash}" > out-stash-ok.txt`, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write stash file"); err != nil {
		t.Fatalf("choose Write stash file: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	assertFileBytes(t, repo, "out-stash-ok.txt", "stash@{0}")
	if h.ui.HasText("The stash list changed") {
		t.Fatal("an unmoved stash was refused")
	}
}

// Editing the command's text while the confirmation dialog waits means what
// the user read is not what would run: Run closes the dialog with the
// explanation and runs nothing.
func TestCustomCommandConfirmTextChangeRefuses(t *testing.T) {
	repo, _, tip := customCommandsFixture(t, "cc-confirm-text")
	_ = tip

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag branch", Command: "tag old-${branch} ${sha}", Kind: "git", Target: "branch", Confirm: true},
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
	if hasExactText(h.ui, `Run "Tag branch"?`) {
		t.Fatal("the confirmation dialog stayed open after the refusal")
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/new-feature/x"); err == nil {
		t.Fatalf("the edited command ran: %q", out)
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/old-feature/x"); err == nil {
		t.Fatalf("the displayed command ran: %q", out)
	}
}

// Editing only the Show output flag is no change of the command: Run runs
// the stored text and the fresh flag decides whether the output dialog
// opens.
func TestCustomCommandConfirmShowOutputOnlyStillRuns(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-confirm-showout")
	script := `printf '%s' "${branch}" > out-showout.txt
printf 'show-output-line\n'
`

	open := func(t *testing.T, h *testHarness) {
		t.Helper()
		if err := h.ui.RightClick("feature/x"); err != nil {
			t.Fatalf("right-click feature/x: %v", err)
		}
		if err := h.ui.ChooseMenuItem("Custom Commands", "Write showout"); err != nil {
			t.Fatalf("choose Write showout: %v", err)
		}
		h.ui.Frame()
		if !hasExactText(h.ui, `Run "Write showout"?`) {
			t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
		}
	}

	t.Run("off to on shows the output", func(t *testing.T) {
		h := newTestApp(t)
		seedCommands(t, h,
			store.CustomCommand{Name: "Write showout", Command: script, Kind: "bash", Target: "branch", Confirm: true},
		)
		h.openRepo(repo.StoreRepo())
		h.drain()

		open(t, h)
		prefs := h.store.Settings()
		prefs.Commands[0].ShowOutput = true
		if err := h.store.SetSettings(prefs); err != nil {
			t.Fatal(err)
		}
		if err := h.ui.Click("Run"); err != nil {
			t.Fatalf("click Run: %v", err)
		}
		h.drain()

		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("the command failed: %v", err)
		}
		assertFileBytes(t, repo, "out-showout.txt", "feature/x")
		if !h.ui.HasText("show-output-line") {
			t.Fatalf("the output dialog did not open with the fresh Show output; texts=%q", h.ui.Texts())
		}
		if h.ui.HasText("changed after this dialog opened") {
			t.Fatal("a Show-output-only edit was refused as a change")
		}
	})

	t.Run("on to off keeps the toast", func(t *testing.T) {
		h := newTestApp(t)
		seedCommands(t, h,
			store.CustomCommand{Name: "Write showout", Command: script, Kind: "bash", Target: "branch", Confirm: true, ShowOutput: true},
		)
		h.openRepo(repo.StoreRepo())
		h.drain()

		open(t, h)
		prefs := h.store.Settings()
		prefs.Commands[0].ShowOutput = false
		if err := h.store.SetSettings(prefs); err != nil {
			t.Fatal(err)
		}
		if err := h.ui.Click("Run"); err != nil {
			t.Fatalf("click Run: %v", err)
		}
		h.drain()

		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("the command failed: %v", err)
		}
		assertFileBytes(t, repo, "out-showout.txt", "feature/x")
		if h.ui.HasText("show-output-line") {
			t.Fatalf("the output dialog opened though Show output was turned off; texts=%q", h.ui.Texts())
		}
		if !h.ui.HasText("Write showout finished") {
			t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
		}
	})
}

// An unchanged confirmation runs exactly what the dialog displayed: the
// script writes the branch it was opened for, and the toast reports the
// success.
func TestCustomCommandConfirmUnchangedRunsDisplayed(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-confirm-same")
	script := `printf '%s' "${branch}" > out-displayed.txt`

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Write displayed", Command: script, Kind: "bash", Target: "branch", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("feature/x"); err != nil {
		t.Fatalf("right-click feature/x: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write displayed"); err != nil {
		t.Fatalf("choose Write displayed: %v", err)
	}
	h.ui.Frame()
	wantDisplay := `printf '%s' "feature/x" > out-displayed.txt`
	if !hasExactText(h.ui, wantDisplay) {
		t.Fatalf("confirm dialog misses the rendered script %q; texts=%q", wantDisplay, h.ui.Texts())
	}
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	assertFileBytes(t, repo, "out-displayed.txt", "feature/x")
}

// On a loopback SSH repository a tag command with Show output runs its git
// on the server and the dialog shows what the remote git printed.
func TestCustomCommandOutputGitOnLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.RunGit(t, repo.Path, "tag", "ssh-tag", head)

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Remote subject", Command: "log -1 --format=ccout-ssh-%s ${sha}", Kind: "git", Target: "tag", ShowOutput: true},
	)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}

	if err := h.ui.RightClick("ssh-tag"); err != nil {
		t.Fatalf("right-click ssh-tag: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Remote subject"); err != nil {
		t.Fatalf("choose Remote subject: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if !h.ui.HasText("Finished.") {
		t.Fatalf("output dialog misses the success status; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("ccout-ssh-initial commit") {
		t.Fatalf("output dialog misses the remote git output; texts=%q", h.ui.Texts())
	}
	// ${sha} is the commit the tag names: the log of it answers the initial
	// commit, and nothing else could print it.
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "refs/tags/ssh-tag")); got != head {
		t.Fatalf("ssh-tag = %q, want %q: the fixture moved", got, head)
	}
}

// On a loopback SSH repository a stash command runs its script on the server
// with the stash placeholders of the remote repository.
func TestCustomCommandStashScriptOnLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	srv.WriteFile(t, repo.Path, "stashed.txt", []byte("stashed work\n"))
	srv.RunGit(t, repo.Path, "stash", "push", "--include-untracked", "-m", "remote stash")
	stashHash := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "stash@{0}"))

	h := newTestApp(t)
	script := `printf '%s' "${stash}" > out-ssh-stash.txt
printf '%s' "${sha}" > out-ssh-stash-sha.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write remote stash", Command: script, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}

	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write remote stash"); err != nil {
		t.Fatalf("choose Write remote stash: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	for file, want := range map[string]string{
		"out-ssh-stash.txt":     "stash@{0}",
		"out-ssh-stash-sha.txt": stashHash,
	} {
		if got := string(srv.ReadFile(t, repo.Path, file)); got != want {
			t.Fatalf("remote %s = %q, want %q byte for byte", file, got, want)
		}
	}
}

// When the stash entry is dropped outside the app after the menu opened,
// rev-parse fails to resolve the reflog position and the command refuses
// without running.
func TestCustomCommandStashDroppedRefuses(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-dropped")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${sha}" > out-stash-dropped.txt`, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	repo.Git("stash", "drop", "stash@{0}")

	if err := h.ui.ChooseMenuItem("Custom Commands", "Write stash file"); err != nil {
		t.Fatalf("choose Write stash file: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if !h.ui.HasText("The stash list changed after the menu opened. Choose the command again.") {
		t.Fatalf("the stash-changed explanation is missing; texts=%q", h.ui.Texts())
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-dropped.txt")); err == nil {
		t.Fatal("the refused command still ran after the stash was dropped")
	}
}

// Changing only the command's kind (git to bash) while the confirmation dialog
// waits refuses the run with the changed-command explanation.
func TestCustomCommandConfirmKindChangeRefuses(t *testing.T) {
	repo, _, _ := customCommandsFixture(t, "cc-confirm-kind")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag branch", Command: "tag kind-${branch} ${sha}", Kind: "git", Target: "branch", Confirm: true},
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

	prefs := h.store.Settings()
	prefs.Commands[0].Kind = "bash"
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
	if hasExactText(h.ui, `Run "Tag branch"?`) {
		t.Fatal("the confirmation dialog stayed open after kind change refusal")
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/kind-feature/x"); err == nil {
		t.Fatalf("the command still tagged after kind change: %q", out)
	}
	for _, e := range activityEntries(h) {
		if e.Label == "Tag branch" {
			t.Fatal("the refused command recorded an activity entry")
		}
	}
}
