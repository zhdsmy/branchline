package app

// UI tests of the commit template seeding and the GPG signing controls of
// the commit box, driven through the real controls: typing in the message
// box, the Amend and Sign checkboxes, the Signing Key dialog and the
// Commit button. Every test uses a fake gpg written by the test itself;
// nothing touches a real gpg, a keyring or a keychain.

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

const commitSignKeyID = "AB12CD34EF567890"

// commitSignFakeGPGScript is the same POSIX sh fake the git-layer tests
// use: it logs every invocation's arguments, lists one usable and one
// expired key, signs with a fixed armored block reporting SIG_CREATED on
// stderr, and fails every signing while the failure marker exists.
func commitSignFakeGPGScript(logFile, failFile string) string {
	return `#!/bin/sh
printf 'invocation: %s\n' "$*" >> ` + git.ShellQuote(logFile) + `
if [ -e ` + git.ShellQuote(failFile) + ` ]; then
  cat >/dev/null 2>&1 || :
  printf '%s\n' 'fake gpg: forced failure' >&2
  exit 2
fi
case " $* " in
  *--list-secret-keys*)
    cat <<'KEYS'
sec:u:255:22:AB12CD34EF567890:1700000000:::u:::scESC:::+:::ed25519:::0:
fpr:::::::::0123456789ABCDEF0123AB12CD34EF567890:
uid:u::::1700000000::HASH::Ada Lovelace <ada@example.com>::::::::::0:
sec:e:255:22:9999888877776666:1500000000:1600000000::u:::sc:::+:::ed25519:::0:
uid:e::::1500000000::HASH2::Old Key \x3a expired::::::::::0:
KEYS
    ;;
  *)
    cat >/dev/null 2>&1 || :
    printf '%s\n' '-----BEGIN PGP SIGNATURE-----' '' 'fake-test-signature' '-----END PGP SIGNATURE-----'
    printf '\n[GNUPG:] SIG_CREATED D 1 8 00 1700000000 0123456789ABCDEF0123AB12CD34EF567890\n' >&2
    ;;
esac
exit 0
`
}

// commitSignInstallLocalFakeGPG writes the fake gpg for a local fixture
// repository, points the repository's gpg.program at it and returns the
// paths of the invocation log and the failure marker.
func commitSignInstallLocalFakeGPG(t *testing.T, f *gitRepoFixture) (logFile, failFile string) {
	t.Helper()
	dir := t.TempDir()
	program := filepath.Join(dir, "fake gpg")
	logFile = filepath.Join(dir, "gpg.log")
	failFile = filepath.Join(dir, "gpg.fail")
	if err := os.WriteFile(program, []byte(commitSignFakeGPGScript(logFile, failFile)), 0o755); err != nil {
		t.Fatalf("write fake gpg: %v", err)
	}
	f.Git("config", "gpg.program", program)
	return logFile, failFile
}

// commitSignLocalLog reads the fake gpg's invocation log, empty when no
// invocation was recorded yet.
func commitSignLocalLog(t *testing.T, logFile string) string {
	t.Helper()
	out, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read fake gpg log: %v", err)
	}
	return string(out)
}

// commitSignCheckbox reads the Sign checkbox's accessibility state.
func commitSignCheckbox(t *testing.T, h *testHarness) ui.AccessInfo {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Sign Commit")
	if !ok {
		t.Fatalf("no Sign Commit checkbox; texts=%q", h.ui.Texts())
	}
	return info
}

// Opening a repository seeds the message box from its commit template —
// comments and trailing blanks stripped — blocks Commit while the text is
// the unedited template, lets an edited template commit, and seeds the box
// again afterwards.
func TestCommitTemplateSeedsAndBlocksUnedited(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "ctpl-seed")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	template := filepath.Join(t.TempDir(), "template.txt")
	if err := os.WriteFile(template, []byte("# a comment\nSubject seed\n\nseed body\n# another\n\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.Git("config", "commit.template", template)
	repo.WriteFile("work.txt", "work\n")

	h := openChangesHarness(t, repo)

	// The seed arrived with comments stripped and trailing blank lines out.
	if want := "Subject seed\n\nseed body"; h.app.changesView.message != want {
		t.Fatalf("seeded message = %q, want %q", h.app.changesView.message, want)
	}

	// Unedited, with a file staged so only the template can block: Commit
	// stays disabled and the grey line explains.
	commitSignStageFileForTest(t, repo, h, "work.txt")
	if info := changesAccessButton(t, h, "Commit"); !info.Disabled {
		t.Fatalf("Commit enabled for the unedited template: %+v", info)
	}
	if !h.ui.HasText("Edit the commit template before committing.") {
		t.Fatalf("no unedited-template hint; texts=%q", h.ui.Texts())
	}

	// Typing over the box lifts the block, and the commit carries what the
	// user wrote.
	typeCommitMessage(t, h, "Subject seed\n\nseed body\n\nmy addition")
	if info := changesAccessButton(t, h, "Commit"); info.Disabled {
		t.Fatal("Commit still disabled after editing the template")
	}
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	body := repo.Git("log", "-1", "--format=%B")
	if !strings.Contains(body, "my addition") || !strings.Contains(body, "Subject seed") {
		t.Fatalf("committed message missing the edited template:\n%s", body)
	}

	// The cleared draft seeds again from the template.
	h.ui.Frame()
	if want := "Subject seed\n\nseed body"; h.app.changesView.message != want {
		t.Fatalf("message after the commit = %q, want the template seed %q", h.app.changesView.message, want)
	}
}

// commitSignStageFileForTest stages one file of the fixture through the
// real UI row button.
func commitSignStageFileForTest(t *testing.T, repo *gitRepoFixture, h *testHarness, path string) {
	t.Helper()
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage "+path)
	h.drain()
}

// A template that is set but unreadable leaves the box empty, shows the
// read failure in grey, and blocks nothing.
func TestCommitTemplateReadFailureDoesNotBlock(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "ctpl-broken")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.Git("config", "commit.template", filepath.Join(t.TempDir(), "no such template.txt"))
	repo.WriteFile("work.txt", "work\n")

	h := openChangesHarness(t, repo)

	if h.app.changesView.message != "" {
		t.Fatalf("the broken template seeded the box: %q", h.app.changesView.message)
	}
	if !h.ui.HasText("Commit template: ") {
		t.Fatalf("no template failure line; texts=%q", h.ui.Texts())
	}

	// The commit path is untouched: stage, write, commit.
	commitSignStageFileForTest(t, repo, h, "work.txt")
	typeCommitMessage(t, h, "plain commit")
	if info := changesAccessButton(t, h, "Commit"); info.Disabled {
		t.Fatal("a broken template blocked the commit")
	}
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "plain commit" {
		t.Fatalf("subject = %q, want plain commit", subject)
	}
}

// A box the user already wrote in never receives the template seed; a box
// under Amend never does either, and the seed already in it counts as empty
// when Amend prefills the last message.
func TestCommitTemplateNeverSeedsEditedBoxOrAmend(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "ctpl-guard")
	repo.CommitFile("base.txt", "base\n", "original subject")
	template := filepath.Join(t.TempDir(), "template.txt")
	if err := os.WriteFile(template, []byte("template subject\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.Git("config", "commit.template", template)

	// The user types while the template read is still in flight — here held
	// back by the paused workers after the initial snapshot load finishes —
	// so the box is theirs when the read lands.
	h := newTestApp(t)
	h.queue.PauseWorkers()
	h.openRepo(repo.StoreRepo())
	loadWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(loadWorker)
	h.queue.RunNext(t)
	templateWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	typeCommitMessage(t, h, "user draft")
	h.queue.ReleaseWorker(templateWorker)
	h.queue.ResumeWorkers()
	h.drain()
	if got := h.app.changesView.message; got != "user draft" {
		t.Fatalf("the template overwrote the user's draft: %q", got)
	}

	// With the seed in place, ticking Amend replaces the unedited template
	// with the last commit's message, as an empty draft would be.
	repo2 := newGitRepo(t, "ctpl-amend")
	repo2.CommitFile("base.txt", "base\n", "original subject")
	repo2.Git("config", "commit.template", template)
	h2 := openChangesHarness(t, repo2)
	if got := h2.app.changesView.message; got != "template subject" {
		t.Fatalf("second repository seeded %q, want template subject", got)
	}
	selectAmend(t, h2)
	h2.drain()
	if got := h2.app.changesView.message; got != "original subject" {
		t.Fatalf("amend prefill = %q, want the last message replacing the template", got)
	}

	// Amend ticked while the template read is in flight: the template never
	// fills, the prefill does. Holding the workers again, the prefill lands
	// first and the template read second: an implementation filling the box
	// regardless of Amend would overwrite the prefill here.
	h3 := newTestApp(t)
	h3.queue.PauseWorkers()
	h3.openRepo(repo2.StoreRepo())
	load3 := h3.queue.WaitWorker(t)
	h3.queue.ReleaseWorker(load3)
	h3.queue.RunNext(t)
	template3 := h3.queue.WaitWorker(t)
	h3.ui.Frame()
	selectAmend(t, h3)
	prefill3 := h3.queue.WaitWorker(t)
	h3.queue.ReleaseWorker(prefill3)
	h3.queue.RunNext(t)
	h3.queue.ReleaseWorker(template3)
	h3.queue.RunNext(t)
	h3.queue.ResumeWorkers()
	h3.drain()
	got := h3.app.changesView.message
	if !strings.Contains(got, "original subject") {
		t.Fatalf("with Amend ticked the message = %q, want the prefill, never the template", got)
	}
	if strings.Contains(got, "template subject") {
		t.Fatalf("the template seed landed under Amend: %q", got)
	}
}

// The Sign checkbox starts from the repository's commit.gpgsign: leaving it
// unticked when config does not require signing passes no signing flags at
// all; ticking it signs with gpg's default key; and unticking it over
// commit.gpgsign=true passes --no-gpg-sign so the commit stays unsigned.
func TestCommitSignCheckboxConfigAndCommits(t *testing.T) {
	isolatedPrefsGitConfig(t)

	// Unset commit.gpgsign: the checkbox starts unticked, and committing
	// without ticking it passes no signing arguments at all.
	repo := newGitRepo(t, "csign-ui-default")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	_, _ = commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("plain.txt", "plain\n")
	h := openChangesHarness(t, repo)
	if info := commitSignCheckbox(t, h); info.Checked {
		t.Fatal("Sign starts ticked although commit.gpgsign is unset")
	}
	commitSignStageFileForTest(t, repo, h, "plain.txt")
	typeCommitMessage(t, h, "unsigned with unset config")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("plain commit failed: %v", err)
	}
	if raw := repo.Git("cat-file", "commit", "HEAD"); strings.Contains(raw, "gpgsig") {
		t.Fatalf("plain commit with unset commit.gpgsign carried gpgsig:\n%s", raw)
	}
	if cmds := commitSignLastCommitCommands(t, h); !commitSignHasExactCmd(cmds, "$ git commit -F -") {
		t.Fatalf("plain commit with unset commit.gpgsign passed extra signing args; commands=%q", cmds)
	}

	// Ticking it shows the key button with Default, and the commit signs.
	repo.WriteFile("work.txt", "work\n")
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	if info := commitSignCheckbox(t, h); !info.Checked {
		t.Fatal("clicking Sign Commit did not tick it")
	}
	if !h.ui.HasText("Default") {
		t.Fatalf("no key button after ticking Sign; texts=%q", h.ui.Texts())
	}
	commitSignStageFileForTest(t, repo, h, "work.txt")
	typeCommitMessage(t, h, "signed with default key")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("signing commit failed: %v", err)
	}
	if raw := repo.Git("cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the commit carries no gpgsig header:\n%s", raw)
	}
	// The choice does not persist: after the commit the checkbox reads the
	// configuration again, unset here.
	if info := commitSignCheckbox(t, h); info.Checked {
		t.Fatal("Sign stayed ticked after the commit although commit.gpgsign is unset")
	}

	// commit.gpgsign=true: the checkbox starts ticked, and unticking it
	// passes --no-gpg-sign and keeps the commit unsigned.
	repo2 := newGitRepo(t, "csign-ui-configured")
	repo2.CommitFile("base.txt", "base\n", "initial commit")
	commitSignInstallLocalFakeGPG(t, repo2)
	repo2.Git("config", "commit.gpgsign", "true")
	repo2.WriteFile("work2.txt", "work\n")
	h2 := openChangesHarness(t, repo2)
	if info := commitSignCheckbox(t, h2); !info.Checked {
		t.Fatal("Sign does not start ticked with commit.gpgsign=true")
	}
	mustClick(t, h2, "Sign Commit")
	h2.ui.Frame()
	if info := commitSignCheckbox(t, h2); info.Checked {
		t.Fatal("clicking Sign Commit did not untick it")
	}
	commitSignStageFileForTest(t, repo2, h2, "work2.txt")
	typeCommitMessage(t, h2, "unsigned over the configuration")
	mustClick(t, h2, "Commit")
	h2.drain()
	if err := h2.app.session.ActionErr(); err != nil {
		t.Fatalf("unsigned commit failed: %v", err)
	}
	if raw := repo2.Git("cat-file", "commit", "HEAD"); strings.Contains(raw, "gpgsig") {
		t.Fatalf("an unticked Sign signed over commit.gpgsign=true:\n%s", raw)
	}
	if cmds := commitSignLastCommitCommands(t, h2); !commitSignHasExactCmd(cmds, "$ git commit -F - --no-gpg-sign") {
		t.Fatalf("unticked Sign over commit.gpgsign=true did not pass --no-gpg-sign; commands=%q", cmds)
	}
	// The commit is made, so the checkbox returns to commit.gpgsign=true
	// even though the user unticked it for this one commit.
	if info := commitSignCheckbox(t, h2); !info.Checked {
		t.Fatal("Sign did not return to commit.gpgsign=true after the commit")
	}
}

func commitSignLastCommitCommands(t *testing.T, h *testHarness) []string {
	t.Helper()
	entries := activityEntries(h)
	if len(entries) == 0 {
		t.Fatal("no activity entries recorded for commit")
	}
	cmds := entryCommands(t, entries[len(entries)-1])
	return commandLines(cmds)
}

func commitSignHasExactCmd(cmds []string, want string) bool {
	for _, c := range cmds {
		if c == want {
			return true
		}
	}
	return false
}

// The Signing Key dialog lists the keys of the repository's gpg, keeps the
// expired one unselectable, signs with the chosen key, and remembers the
// choice across reopening the repository.
func TestCommitSignKeyPickerChoosesAndPersists(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-picker")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	logFile, _ := commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("work.txt", "work\n")
	repoB := newGitRepo(t, "csign-picker-other")
	repoB.CommitFile("b.txt", "b\n", "other initial")

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.ui.Frame()
	h.drain()

	if h.ui.HasText("Loading keys…") {
		t.Fatal("the key list never finished loading")
	}
	// The expired key is listed with its reason and cannot be chosen.
	expired, ok := h.ui.AccessByRole(ui.RoleListItem, "Signing key Old Key : expired (9999888877776666), expired or revoked")
	if !ok {
		t.Fatalf("the expired key row is missing; texts=%q", h.ui.Texts())
	}
	if !expired.Disabled {
		t.Fatalf("the expired key row is selectable: %+v", expired)
	}
	if !h.ui.HasText("(expired or revoked)") {
		t.Fatalf("the expired key carries no reason; texts=%q", h.ui.Texts())
	}

	// Choosing the usable key closes the dialog and the button names it.
	mustClick(t, h, "Signing key Ada Lovelace <ada@example.com> (AB12CD34EF567890)")
	h.ui.Frame()
	if h.app.changesView.signKeyOpen {
		t.Fatal("choosing a key did not close the dialog")
	}
	if !h.ui.HasText(commitSignKeyID[len(commitSignKeyID)-6:]) {
		t.Fatalf("the key button does not name the chosen key; texts=%q", h.ui.Texts())
	}

	// The commit signs with it.
	commitSignStageFileForTest(t, repo, h, "work.txt")
	typeCommitMessage(t, h, "signed with the chosen key")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("signing commit failed: %v", err)
	}
	if raw := repo.Git("cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the commit carries no gpgsig header:\n%s", raw)
	}
	if log := commitSignLocalLog(t, logFile); !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("the fake gpg invocations never name the chosen key:\n%s", log)
	}

	// Reopening the repository, the button still names the key: the choice
	// persisted in the repository's settings.
	if _, err := h.store.Add(repoB.StoreRepo()); err != nil {
		t.Fatalf("add second repository: %v", err)
	}
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "csign-picker-other")
	h.drain()
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "csign-picker")
	h.drain()
	if !h.ui.HasText(commitSignKeyID[len(commitSignKeyID)-6:]) {
		// The button shows only while Sign is ticked; the persisted key is
		// independent of it.
		mustClick(t, h, "Sign Commit")
		h.ui.Frame()
		if !h.ui.HasText(commitSignKeyID[len(commitSignKeyID)-6:]) {
			t.Fatalf("the chosen key did not survive reopening the repository; texts=%q", h.ui.Texts())
		}
	}
}

// A long user name gives way in the Signing Key dialog, the key ID never
// does: it is what tells two keys of one user apart.
func TestCommitSignKeyDialogShowsWholeKeyID(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-long-name")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	commitSignInstallLocalFakeGPG(t, repo)

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.drain()

	const user = "Augusta Ada King, Countess of Lovelace <augusta.ada.king@analytical-engine.example.com>"
	keys := []git.GPGKey{
		{User: user, ID: "AB12CD34EF567890"},
		{User: user, ID: "9999888877776666", Unusable: true},
		{User: "Ada", ID: "0123456789ABCDEF"},
		{ID: "FEDCBA9876543210"},
	}
	h.app.changesView.signKeys = keys
	h.ui.Frame()

	for _, key := range keys {
		label, text := "Signing key "+key.Label(), "("+key.ID+")"
		if key.Unusable {
			label += ", expired or revoked"
		}
		if key.User == "" {
			text = key.ID
		}
		row, ok := h.ui.AccessByRole(ui.RoleListItem, label)
		if !ok {
			t.Fatalf("no row %q; texts=%q", label, h.ui.Texts())
		}
		id, ok := accessRectInRow(h.ui.AccessAll(), row.Bounds, text)
		if !ok {
			t.Errorf("row %q does not show %q as a text of its own; texts=%q", label, text, h.ui.Texts())
			continue
		}
		var whole float32
		ui.NewTester(func(c *ui.Context) {
			whole, _ = c.MeasureText(0, ui.Span{Text: text, Size: 12.5})
		}, 100, 100).Frame()
		if whole <= 0 || id.W < whole-0.5 {
			t.Errorf("%q is %.1f wide in its row, want its whole width %.1f", text, id.W, whole)
		}
		if id.X < row.Bounds.X || id.X+id.W > row.Bounds.X+row.Bounds.W {
			t.Errorf("%q at %+v leaves its row %+v", text, id, row.Bounds)
		}
	}
}

// Without a gpg where the repository's git runs, the dialog says so and
// only Default can be chosen.
func TestCommitSignKeyDialogNoGPG(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-nogpg")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.Git("config", "gpg.program", filepath.Join(t.TempDir(), "there is no gpg here"))

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.ui.Frame()
	h.drain()

	if !h.ui.HasText("GPG is not installed where this repository's git runs.") {
		t.Fatalf("no not-installed message; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Ada Lovelace") {
		t.Fatalf("keys listed without a gpg; texts=%q", h.ui.Texts())
	}
	// Default is still there, and choosing it closes the dialog.
	mustClick(t, h, "Signing key Default")
	h.ui.Frame()
	if h.app.changesView.signKeyOpen {
		t.Fatal("choosing Default did not close the dialog")
	}
}

// A failing gpg fails the commit with git's own error text, creates no
// commit, and keeps the draft in the box.
func TestCommitSignFailureKeepsDraftAndShowsError(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-fail")
	head := repo.CommitFile("base.txt", "base\n", "initial commit")
	_, failFile := commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("work.txt", "work\n")

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	commitSignStageFileForTest(t, repo, h, "work.txt")
	typeCommitMessage(t, h, "the draft survives")

	if err := os.WriteFile(failFile, []byte("fail\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustClick(t, h, "Commit")
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("a failing gpg produced no error")
	}
	if !strings.Contains(err.Error(), "gpg failed to sign the data") {
		t.Fatalf("the error is not git's signing failure text: %q", err.Error())
	}
	if !h.ui.HasText("gpg failed to sign the data") {
		t.Fatalf("the signing failure is not shown in the page; texts=%q", h.ui.Texts())
	}
	if got := h.app.changesView.message; got != "the draft survives" {
		t.Fatalf("the failed commit lost the draft: %q", got)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "HEAD")); got != head {
		t.Fatalf("the failed signing still committed: HEAD %s, want %s", got, head)
	}
}

// Amending with Sign ticked signs the replacement commit too.
func TestCommitSignAmendSignsReplacement(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-amend")
	repo.CommitFile("base.txt", "base\n", "original subject")
	commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("base.txt", "base\namended\n")

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	commitSignStageFileForTest(t, repo, h, "base.txt")
	selectAmend(t, h)
	h.drain()
	mustClick(t, h, "Commit message")
	h.ui.Type("\n\namend note")
	h.ui.Frame()
	mustClick(t, h, "Commit")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("signed amend failed: %v", err)
	}
	raw := repo.Git("cat-file", "commit", "HEAD")
	if !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the amended commit carries no gpgsig header:\n%s", raw)
	}
	if body := repo.Git("log", "-1", "--format=%B"); !strings.Contains(body, "amend note") {
		t.Fatalf("the amended message lost the note:\n%s", body)
	}
}

// Nothing the app does on its own — opening the repository, refreshing it,
// drawing the commit box — ever executes the repository's gpg.program.
// Only the user asking for the keys, or committing, does.
func TestCommitSignGPGRunsOnlyWhenAsked(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-on-demand")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	logFile, _ := commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("work.txt", "work\n")

	h := openChangesHarness(t, repo)

	// Opening is done; sixty frames of the commit box and a refresh follow.
	for range 60 {
		h.ui.Frame()
	}
	h.app.session.Reload()
	h.drain()
	for range 60 {
		h.ui.Frame()
	}
	if log := commitSignLocalLog(t, logFile); log != "" {
		t.Fatalf("gpg ran while opening, refreshing or drawing the repository:\n%s", log)
	}

	// Asking for the keys is the user's doing: exactly the listing runs.
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.ui.Frame()
	h.drain()
	log := commitSignLocalLog(t, logFile)
	if n := strings.Count(log, "invocation:"); n != 1 {
		t.Fatalf("opening the key dialog ran gpg %d times, want 1:\n%s", n, log)
	}
	if !strings.Contains(log, "--list-secret-keys") {
		t.Fatalf("the one invocation is not the key listing:\n%s", log)
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()

	// Committing signs through gpg — the second invocation — and nothing
	// else runs it.
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "signed once")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	log = commitSignLocalLog(t, logFile)
	if n := strings.Count(log, "invocation:"); n != 2 {
		t.Fatalf("after the commit gpg ran %d times in total, want 2:\n%s", n, log)
	}
	for range 60 {
		h.ui.Frame()
	}
	if log = commitSignLocalLog(t, logFile); strings.Count(log, "invocation:") != 2 {
		t.Fatalf("drawing after the commit ran gpg again:\n%s", log)
	}
}

// On a loopback SSH repository the template seeds the box and a signed
// commit with the chosen key carries gpgsig — the template file, the fake
// gpg and its log all on the server.
func TestCommitSignTemplateAndKeyLoopbackSSH(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo, srv := loopbackSSHRepo(t)

	srv.WriteFile(t, repo.Path, "template.txt", []byte("# server comment\nssh template subject\n\n"))
	srv.RunGit(t, repo.Path, "config", "commit.template", "template.txt")
	bin := srv.TempDir(t, "csign-app-bin")
	program := bin + "/fake gpg"
	logFile := bin + "/gpg.log"
	srv.WriteFile(t, bin, "fake gpg", []byte(commitSignFakeGPGScript(logFile, bin+"/gpg.fail")))
	srv.RunShell(t, "chmod 755 "+git.ShellQuote(program))
	srv.RunGit(t, repo.Path, "config", "gpg.program", program)

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}
	if got := h.app.changesView.message; got != "ssh template subject" {
		t.Fatalf("SSH template seed = %q, want ssh template subject", got)
	}

	// Sign with the usable key and commit the template, edited.
	srv.WriteFile(t, repo.Path, "work.txt", []byte("work\n"))
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.ui.Frame()
	h.drain()
	mustClick(t, h, "Signing key Ada Lovelace <ada@example.com> (AB12CD34EF567890)")
	h.ui.Frame()
	mustClick(t, h, "Stage work.txt")
	h.drain()
	typeCommitMessage(t, h, "ssh template subject\n\nssh addition")
	mustClick(t, h, "Commit")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH signing commit failed: %v", err)
	}
	if raw := srv.RunGit(t, repo.Path, "cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the SSH commit carries no gpgsig header:\n%s", raw)
	}
	if body := srv.RunGit(t, repo.Path, "log", "-1", "--format=%B"); !strings.Contains(body, "ssh addition") {
		t.Fatalf("the SSH commit lost the edited template:\n%s", body)
	}
	log := srv.RunShell(t, "cat "+git.ShellQuote(logFile)+" 2>/dev/null || true")
	if !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("the server's fake gpg never saw the chosen key:\n%s", log)
	}
}

// A commit.template pointing to a directory, a FIFO or an oversized file
// reports a grey failure line without prefilling, stalling frames or blocking
// ordinary commits.
func TestCommitTemplateUnsafeTargetsFailFastInUI(t *testing.T) {
	isolatedPrefsGitConfig(t)
	tmp := t.TempDir()
	subDir := filepath.Join(tmp, "tpl-dir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(tmp, "tpl.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	oversized := filepath.Join(tmp, "tpl-huge.txt")
	if err := os.WriteFile(oversized, []byte(strings.Repeat("x", (64<<10)+512)), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		target string
	}{
		{"dir", subDir},
		{"fifo", fifo},
		{"oversized", oversized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newGitRepo(t, "ctpl-unsafe-"+tc.name)
			repo.CommitFile("base.txt", "base\n", "initial commit")
			repo.Git("config", "commit.template", tc.target)
			repo.WriteFile("work.txt", "work\n")

			h := openChangesHarness(t, repo)
			for range 10 {
				h.ui.Frame()
			}
			if h.app.changesView.message != "" {
				t.Fatalf("%s template prefilled the box (len=%d)", tc.name, len(h.app.changesView.message))
			}
			if !h.ui.HasText("Commit template: ") {
				t.Fatalf("%s template showed no grey error; texts=%q", tc.name, h.ui.Texts())
			}
			commitSignStageFileForTest(t, repo, h, "work.txt")
			typeCommitMessage(t, h, "commit despite unsafe template")
			if info := changesAccessButton(t, h, "Commit"); info.Disabled {
				t.Fatalf("%s template blocked Commit", tc.name)
			}
			mustClick(t, h, "Commit")
			h.drain()
			if err := h.app.session.ActionErr(); err != nil {
				t.Fatalf("commit after %s template failed: %v", tc.name, err)
			}
		})
	}
}

// A non-missing gpg failure in the Signing Key dialog shows the error and a
// Retry button that reloads the keys once gpg recovers; a stored key ID not
// in the list still appears on the button and passes through to git.
func TestCommitSignKeyDialogRetryAndMissingStoredKey(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "csign-retry")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	logFile, failFile := commitSignInstallLocalFakeGPG(t, repo)
	repo.WriteFile("work.txt", "work\n")

	if err := os.WriteFile(failFile, []byte("fail\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := openChangesHarness(t, repo)
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	mustClick(t, h, "Signing Key")
	h.ui.Frame()
	h.drain()

	if !h.ui.HasText("fake gpg: forced failure") {
		t.Fatalf("dialog did not show gpg failure text; texts=%q", h.ui.Texts())
	}
	if err := os.Remove(failFile); err != nil {
		t.Fatal(err)
	}
	mustClick(t, h, "Retry")
	h.ui.Frame()
	h.drain()
	mustClick(t, h, "Signing key Ada Lovelace <ada@example.com> (AB12CD34EF567890)")
	h.ui.Frame()
	if !h.ui.HasText(commitSignKeyID[len(commitSignKeyID)-6:]) {
		t.Fatalf("Retry did not allow choosing key; texts=%q", h.ui.Texts())
	}

	// Simulate a persisted key ID that is no longer in the gpg keyring: the
	// button keeps displaying it and the commit passes it through to git.
	repoID := h.app.session.Meta().ID
	meta, ok := h.store.Get(repoID)
	if !ok {
		t.Fatal("open repository missing from store")
	}
	local := meta.Local
	local.GPGKey = "DEAD0000BEEF1111"
	if err := h.store.UpdateLocal(repoID, local); err != nil {
		t.Fatalf("UpdateLocal: %v", err)
	}
	repoOther := newGitRepo(t, "csign-retry-other")
	repoOther.CommitFile("o.txt", "o\n", "other")
	repoOther.Git("config", "commit.gpgsign", "true")
	if _, err := h.store.Add(repoOther.StoreRepo()); err != nil {
		t.Fatal(err)
	}
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "csign-retry-other")
	h.drain()
	if info := commitSignCheckbox(t, h); !info.Checked {
		t.Fatal("switching to a commit.gpgsign=true repo did not tick Sign")
	}
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "csign-retry")
	h.drain()
	if info := commitSignCheckbox(t, h); info.Checked {
		t.Fatal("switching back to an unset commit.gpgsign repo kept Sign ticked")
	}
	mustClick(t, h, "Sign Commit")
	h.ui.Frame()
	if !h.ui.HasText("EF1111") {
		t.Fatalf("button did not display persisted unknown key ID; texts=%q", h.ui.Texts())
	}
	commitSignStageFileForTest(t, repo, h, "work.txt")
	typeCommitMessage(t, h, "commit with missing key id")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit with unknown key ID failed: %v", err)
	}
	if log := commitSignLocalLog(t, logFile); !strings.Contains(log, "DEAD0000BEEF1111") {
		t.Fatalf("fake gpg log did not receive persisted key ID:\n%s", log)
	}
}

// Opening a repository spawns only the initial snapshot load worker on the
// first frame; the commit template and commit.gpgsign read starts only once
// that first snapshot load succeeds, and runs only once per repository open.
func TestCommitTemplateReadStartsAfterInitialSnapshotLoad(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "ctpl-first-load")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	template := filepath.Join(t.TempDir(), "template.txt")
	if err := os.WriteFile(template, []byte("# header\ndeferred template\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.Git("config", "commit.template", template)
	repo.Git("config", "commit.gpgsign", "true")

	h := newTestApp(t)
	h.queue.PauseWorkers()
	h.openRepo(repo.StoreRepo())

	// Only the snapshot load worker may exist after the opening frame.
	h.queue.mu.Lock()
	activeAfterOpen := h.queue.active
	gatedAfterOpen := len(h.queue.gated)
	h.queue.mu.Unlock()
	if activeAfterOpen != 1 || gatedAfterOpen != 1 {
		t.Fatalf("opening frame spawned %d active / %d gated workers, want exactly 1 (snapshot load only)", activeAfterOpen, gatedAfterOpen)
	}

	// Completing the initial snapshot load triggers the single defaults read.
	loadWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(loadWorker)
	h.queue.RunNext(t)

	h.queue.mu.Lock()
	gatedAfterLoad := len(h.queue.gated)
	h.queue.mu.Unlock()
	if gatedAfterLoad != 1 {
		t.Fatalf("after initial load completed, %d gated workers waiting, want 1 (commit box defaults read)", gatedAfterLoad)
	}
	if h.app.changesView.message != "" || h.app.changesView.signCommit {
		t.Fatalf("defaults landed before defaults worker ran: message=%q sign=%v", h.app.changesView.message, h.app.changesView.signCommit)
	}

	defaultsWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(defaultsWorker)
	h.queue.ResumeWorkers()
	h.drain()

	if got := h.app.changesView.message; got != "deferred template" {
		t.Fatalf("seeded message = %q, want deferred template", got)
	}
	if info := commitSignCheckbox(t, h); !info.Checked {
		t.Fatal("Sign checkbox did not pick up commit.gpgsign=true after defaults read")
	}

	// A subsequent Reload of the same repository generation does not start
	// another defaults read.
	h.queue.PauseWorkers()
	h.app.session.Reload()
	reloadWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(reloadWorker)
	h.queue.RunNext(t)
	h.queue.mu.Lock()
	gatedAfterReload := len(h.queue.gated)
	h.queue.mu.Unlock()
	h.queue.ResumeWorkers()
	h.drain()
	if gatedAfterReload != 0 {
		t.Fatalf("Reload triggered %d extra worker(s), want 0 (defaults read runs once per repo generation)", gatedAfterReload)
	}
}
