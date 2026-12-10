package app

// UI tests of the Repository Settings dialog's Issue Tracker and Diff
// sections: rule rows validate and save, the overwrite protection refuses
// external edits, a partial save keeps the written part applied, the
// repository's own tab width overrides the global one, and the shared rules
// of .issuetracker show read-only.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// typeInRuleField types text into the field labeled label — one of the
// dialog's rule inputs — as a user selecting everything and typing over it.
func typeInRuleField(t *testing.T, h *testHarness, label, text string) {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no text field labeled %q; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	h.ui.Frame()
	h.ui.Command("selectAll")
	h.ui.Type(text)
	h.ui.Frame()
}

// cloneTrackerFile is the path of the fixture's clone-local issuetracker file.
func cloneTrackerFile(repo *gitRepoFixture) string {
	return filepath.Join(repo.Path(), ".git", "issuetracker")
}

// readCloneTrackerRules parses the fixture's clone-local issuetracker file
// through the git layer: what the file means, escapes included, rather than
// its raw bytes.
func readCloneTrackerRules(t *testing.T, repo *gitRepoFixture) []git.TrackerRule {
	t.Helper()
	r := git.New(&git.LocalExecutor{Dir: repo.Path()})
	rules, err := r.TrackerRules(false)
	if err != nil {
		t.Fatalf("read back clone tracker rules: %v", err)
	}
	return rules
}

// The Issue Tracker section of the dialog: a row added through Add Rule
// takes a pattern and a URL, an invalid pattern shows its error and disables
// Save even with a valid edit pending, and a fixed row saves into the
// clone-local file.
func TestRepoSettingsTrackerAddRowValidateAndSave(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-add")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("Issue Tracker") {
		t.Fatalf("the Issue Tracker section is missing; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add Rule")
	h.ui.Frame()

	typeInRuleField(t, h, "Rule 1 Pattern", "#(\\d+)")
	typeInRuleField(t, h, "Rule 1 URL", "https://tracker.example.com/issues/$1")
	if btn := repoSettingsSaveButton(t, h); btn.Disabled {
		t.Fatal("Save is disabled with a valid new rule")
	}

	// Break the pattern: the row shows its error and Save disables.
	typeInRuleField(t, h, "Rule 1 Pattern", "#(\\d+")
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled with an invalid pattern")
	}

	typeInRuleField(t, h, "Rule 1 Pattern", "#(\\d+)")
	if btn := repoSettingsSaveButton(t, h); btn.Disabled {
		t.Fatal("Save is disabled after fixing the pattern")
	}
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after a successful save; texts=%q", h.ui.Texts())
	}
	rules := readCloneTrackerRules(t, repo)
	if len(rules) != 1 || rules[0].Regex != `#(\d+)` || rules[0].URL != "https://tracker.example.com/issues/$1" {
		t.Fatalf("the clone tracker rules = %+v, want the saved rule", rules)
	}
}

// Removing one of two rows drops exactly that rule from the saved file.
func TestRepoSettingsTrackerRemoveRow(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-remove")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	typeInRuleField(t, h, "Rule 1 Pattern", "AAA")
	typeInRuleField(t, h, "Rule 1 URL", "https://a.example.com/$0")
	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	typeInRuleField(t, h, "Rule 2 Pattern", "BBB")
	typeInRuleField(t, h, "Rule 2 URL", "https://b.example.com/$0")

	// Remove the first row: the second survives the save.
	mustClick(t, h, "Remove Rule")
	h.ui.Frame()
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after a successful save; texts=%q", h.ui.Texts())
	}
	rules := readCloneTrackerRules(t, repo)
	if len(rules) != 1 || rules[0].Regex != "BBB" || rules[0].URL != "https://b.example.com/$0" {
		t.Fatalf("the clone tracker rules = %+v, want only the second row's rule", rules)
	}
}

// A row with both fields empty is ignored: it neither blocks nor writes.
func TestRepoSettingsTrackerEmptyRowsIgnored(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-empty")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	// Only the identity changes; the empty rule row must not count.
	typeInRepoSettingsField(t, h, "Repository user email", "empty.rows@example.com")
	if btn := repoSettingsSaveButton(t, h); btn.Disabled {
		t.Fatal("Save is disabled although a real change is pending")
	}
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after the save; texts=%q", h.ui.Texts())
	}
	if content, err := os.ReadFile(cloneTrackerFile(repo)); err == nil && strings.Contains(string(content), "issuetracker") {
		t.Fatalf("the empty row wrote rules:\n%s", content)
	}
}

// Rules saved through the dialog link commit messages immediately: no
// reopening the repository, no second read.
func TestRepoSettingsTrackerSaveShowsLinksImmediately(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-links")
	hash := repo.CommitFile("a.txt", "one\n", "fix #42 now")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	// The repository opened without rules: the commit detail shows no link.
	clickCommitRow(t, h, hash, "fix #42 now")
	h.ui.Frame()
	h.drain()
	if _, ok := h.ui.AccessByRole(ui.RoleLink, "#42"); ok {
		t.Fatal("a link showed before any rule existed")
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()
	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	typeInRuleField(t, h, "Rule 1 Pattern", "#(\\d+)")
	typeInRuleField(t, h, "Rule 1 URL", "https://tracker.example.com/issues/$1")
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after the save; texts=%q", h.ui.Texts())
	}

	// The already selected commit links its issue reference at once.
	h.ui.Frame()
	link := accessLink(t, h, "#42")
	clickAccess(t, h, link)
	urls := h.ui.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://tracker.example.com/issues/42" {
		t.Fatalf("opened URLs = %v, want the new rule's URL", urls)
	}
}

// When the rules file changes underneath the open dialog, saving refuses:
// the dialog stays open with the conflict message and nothing is written.
func TestRepoSettingsTrackerExternalChangeRefuses(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-external")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	// Someone else writes rules after the dialog read the file.
	outside := "[issuetracker \"outside\"]\n\tregex = zzz\n\turl = https://outside.example.com\n"
	if err := os.WriteFile(cloneTrackerFile(repo), []byte(outside), 0o644); err != nil {
		t.Fatal(err)
	}

	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	typeInRuleField(t, h, "Rule 1 Pattern", "AAA")
	typeInRuleField(t, h, "Rule 1 URL", "https://a.example.com/$0")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if !repoSettingsUI(h.app).open {
		t.Fatal("the dialog closed although the save was refused")
	}
	want := "issue tracker rules changed since they were read. Close and reopen this dialog to see them."
	if !h.ui.HasText(want) {
		t.Fatalf("conflict message missing; texts=%q", h.ui.Texts())
	}
	content, err := os.ReadFile(cloneTrackerFile(repo))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != outside {
		t.Fatalf("the external edit was overwritten:\nwant:\n%s\ngot:\n%s", outside, content)
	}
}

// When the identity write succeeds and the rules write fails, the next save
// does not fail the identity again as changed: the part already written
// counts as applied.
func TestRepoSettingsPartialSaveKeepsWrittenParts(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-partial")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "--unset", "user.email")

	h, cmdLog := openLoggedRepoSettingsHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	// Both parts change; the rules file changes underneath so only their
	// write can fail.
	typeInRepoSettingsField(t, h, "Repository user email", "partial@example.com")
	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	typeInRuleField(t, h, "Rule 1 Pattern", "AAA")
	typeInRuleField(t, h, "Rule 1 URL", "https://a.example.com/$0")
	outside := "[issuetracker \"outside\"]\n\tregex = zzz\n\turl = https://outside.example.com\n"
	if err := os.WriteFile(cloneTrackerFile(repo), []byte(outside), 0o644); err != nil {
		t.Fatal(err)
	}

	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if !repoSettingsUI(h.app).open {
		t.Fatal("the dialog closed although the rules write failed")
	}
	if !h.ui.HasText("Issue tracker") || !h.ui.HasText("changed since they were read") {
		t.Fatalf("the issue tracker error is missing; texts=%q", h.ui.Texts())
	}
	// The identity part succeeded and stays written — exactly once.
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.email")); got != "partial@example.com" {
		t.Fatalf("user.email = %q, want the written partial@example.com", got)
	}
	// The count includes the filter lookups the load miscounts as writes;
	// what matters is that it does not move on the second save.
	writesAfterFirst := countConfigWrites(t, cmdLog)

	// Saving again: the identity must not fail as changed — it counts as
	// applied since it was written — and it is not written a second time.
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if !repoSettingsUI(h.app).open {
		t.Fatal("the dialog closed although the rules write still fails")
	}
	texts := strings.Join(h.ui.Texts(), "\n")
	if strings.Contains(texts, "Commit identity") || strings.Contains(texts, "identity changed since it was read") {
		t.Fatalf("the second save reported the identity again; texts=%q", h.ui.Texts())
	}
	if !strings.Contains(texts, "Issue tracker") {
		t.Fatalf("the second save lost the issue tracker error; texts=%q", h.ui.Texts())
	}
	if got := countConfigWrites(t, cmdLog); got != writesAfterFirst {
		t.Fatalf("the second save rewrote the identity: %d writes, want the unchanged %d", got, writesAfterFirst)
	}
}

// A broken clone-local rules file fails the dialog's read: the error shows
// with a Retry button and Save is disabled, exactly as a broken identity
// read, and repairing the file lets the retry load everything.
func TestRepoSettingsTrackerReadFailureShowsErrorAndRetry(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-readerr")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	broken := []byte("[issuetracker \"a\"\nregex = x\n")
	if err := os.WriteFile(cloneTrackerFile(repo), broken, 0o644); err != nil {
		t.Fatal(err)
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("bad config") {
		t.Fatalf("no tracker read error shown; texts=%q", h.ui.Texts())
	}
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled although the rules read failed")
	}

	// Repair and retry: the dialog loads the rules for editing.
	good := "[issuetracker \"good\"]\n\tregex = fixed\n\turl = https://good.example.com\n"
	if err := os.WriteFile(cloneTrackerFile(repo), []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	mustClick(t, h, "Retry")
	h.drain()
	if h.ui.HasText("bad config") {
		t.Fatalf("the read error survived the successful retry; texts=%q", h.ui.Texts())
	}
	// The loaded rule fills a row.
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Rule 1 Pattern"); !ok || field.Value != "fixed" {
		fields := []string{}
		for _, a := range h.ui.AccessAll() {
			if a.Role == ui.RoleTextField {
				fields = append(fields, a.Name+"="+a.Value)
			}
		}
		t.Fatalf("rule row after retry = %+v (found=%v), want the loaded pattern; fields=%v", field, ok, fields)
	}
}

// The shared rules of the working tree's .issuetracker list read-only in
// the dialog; a rule that cannot link shows why.
func TestRepoSettingsSharedRulesListed(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-shared")
	repo.WriteFile(".issuetracker", "[issuetracker \"good\"]\n\tregex = \"#(\\\\d+)\"\n\turl = https://shared.example.com/$1\n[issuetracker \"bad\"]\n\tregex = broken\n\turl = javascript:alert(1)\n")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("Shared through .issuetracker in the repository:") {
		t.Fatalf("the shared rules header is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("#(\\d+)") {
		t.Fatalf("the shared rule's pattern is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("https://shared.example.com/$1") {
		t.Fatalf("the shared rule's URL is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("http") {
		t.Fatalf("no reason shown for the unusable rule; texts=%q", h.ui.Texts())
	}
	// Shared rules alone do not enable Save: nothing changed.
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled without any change")
	}
}

// The dialog's Tab Width popup writes the repository's own setting: the
// diffs of this repository expand tabs with it while other repositories
// keep the global width, and choosing Use Global again clears the override.
func TestRepoSettingsTabWidth(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-tab")
	repo.CommitFile("code.go", "package main\n\nfunc f() {\n\tvar indented = 1\n\tvar other = 1\n}\n", "base")
	repo.WriteFile("code.go", "package main\n\nfunc f() {\n\tvar indented = 2\n\tvar other = 2\n}\n")
	other := newGitRepo(t, "rst-tab-other")
	other.CommitFile("o.go", "package main\n\nfunc g() {\n\tvar x = 1\n}\n", "base")
	other.WriteFile("o.go", "package main\n\nfunc g() {\n\tvar x = 2\n}\n")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("Diff") {
		t.Fatalf("the Diff section is missing; texts=%q", h.ui.Texts())
	}
	// The popup offers Use Global with the global effective width.
	if !h.ui.HasText("Use Global (4)") {
		t.Fatalf("the Use Global choice is missing; texts=%q", h.ui.Texts())
	}
	driveSelect(t, h, "Repository Diff Tab Width", 0, 1)
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after the save; texts=%q", h.ui.Texts())
	}

	meta, ok := h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("the repository is missing from the store")
	}
	if meta.Local.TabWidth != 2 {
		t.Fatalf("stored TabWidth = %d, want 2", meta.Local.TabWidth)
	}
	if got := h.app.session.DiffTabWidth(); got != 2 {
		t.Fatalf("session DiffTabWidth = %d, want 2", got)
	}

	// The open diff of this repository expands tabs with 2.
	mustClick(t, h, "Unstaged code.go")
	h.drain()
	if h.app.changesView.diff.state == nil {
		t.Fatal("no diff state: the diff did not open")
	}
	if got := h.app.changesView.diff.state.TabSize; got != 2 {
		t.Fatalf("diff tab size = %d, want the repository's 2", got)
	}

	// Another repository without its own choice uses the global width.
	h.openRepo(other.StoreRepo())
	h.drain()
	if got := h.app.session.DiffTabWidth(); got != 0 {
		t.Fatalf("other repository's DiffTabWidth = %d, want the global 0", got)
	}
	mustClick(t, h, "Unstaged o.go")
	h.drain()
	if h.app.changesView.diff.state == nil {
		t.Fatal("no diff state in the other repository")
	}
	if got := h.app.changesView.diff.state.TabSize; got != 0 {
		t.Fatalf("other repository diff tab size = %d, want the global default", got)
	}

	// Back in the first repository, choosing Use Global clears the override.
	h.openRepo(repo.StoreRepo())
	h.drain()
	openRepoSettingsThroughMenu(t, h)
	h.drain()
	driveSelect(t, h, "Repository Diff Tab Width", 1, 0)
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after clearing; texts=%q", h.ui.Texts())
	}
	meta, ok = h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("the repository is missing from the store")
	}
	if meta.Local.TabWidth != 0 {
		t.Fatalf("stored TabWidth after Use Global = %d, want 0", meta.Local.TabWidth)
	}
	if got := h.app.session.DiffTabWidth(); got != 0 {
		t.Fatalf("session DiffTabWidth after Use Global = %d, want the global 0", got)
	}
}

// An invalid stored TabWidth reads as 0 (Use Global), an already-open diff
// updates on the next frame after saving Tab Width, and a shared
// .issuetracker read failure reports its error without blocking saves.
func TestRepoSettingsTabWidthLiveUpdateAndSharedErrNonBlocking(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-tab-live")
	repo.CommitFile("code.go", "package main\n\nfunc f() {\n\tvar x = 1\n}\n", "base")
	repo.WriteFile("code.go", "package main\n\nfunc f() {\n\tvar x = 2\n}\n")
	// Broken shared .issuetracker: must show an error in the shared section
	// without blocking Tab Width or clone-local saves.
	repo.WriteFile(".issuetracker", "[issuetracker \"broken\"\nregex = x\n")

	h := openChangesHarness(t, repo)
	// Seed an out-of-range TabWidth in the store and reload the repository.
	meta, ok := h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from store")
	}
	meta.Local.TabWidth = 7
	if err := h.store.UpdateLocal(meta.ID, meta.Local); err != nil {
		t.Fatalf("seed invalid TabWidth: %v", err)
	}
	h.openRepo(meta)
	h.drain()

	if got := h.app.session.DiffTabWidth(); got != 0 {
		t.Fatalf("DiffTabWidth with invalid stored 7 = %d, want 0 (global)", got)
	}

	// Open the diff BEFORE changing Tab Width so we verify next-frame update.
	mustClick(t, h, "Unstaged code.go")
	h.drain()
	if h.app.changesView.diff.state == nil {
		t.Fatal("no diff state opened")
	}
	if got := h.app.changesView.diff.state.TabSize; got != 0 {
		t.Fatalf("initial open diff TabSize = %d, want 0", got)
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()
	if !h.ui.HasText("Use Global (4)") {
		t.Fatalf("invalid stored TabWidth did not read as Use Global (4); texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Shared through .issuetracker in the repository:") || !h.ui.HasText("bad config") {
		t.Fatalf("shared .issuetracker error missing; texts=%q", h.ui.Texts())
	}

	// Select 8 (index 3 in ["Use Global (4)", "2", "4", "8"]) and save despite sharedErr.
	driveSelect(t, h, "Repository Diff Tab Width", 0, 3)
	if btn := repoSettingsSaveButton(t, h); btn.Disabled {
		t.Fatal("Save is disabled although only the shared .issuetracker failed")
	}
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if repoSettingsUI(h.app).open {
		t.Fatalf("dialog stayed open after Tab Width save; texts=%q", h.ui.Texts())
	}

	// Next frame updates the already-open diff without reopening it.
	h.ui.Frame()
	if got := h.app.changesView.diff.state.TabSize; got != 8 {
		t.Fatalf("already-open diff TabSize after save = %d, want 8", got)
	}
}

// commitBoxCommandCounter counts the git invocations of the
// commit-box-defaults read — the merged configuration read of the commit
// box keys, the leftover single-key reads the merged read replaced, and the
// clone-local and shared tracker rules scripts — directly at the executor,
// with no capacity bound. Counting through a shared CommandLog instead
// silently loses them: the log keeps at most 64 records, and the reload
// fan-out racing the post-commit defaults read fills the rest, so the last
// invocation of the read — the shared script — went missing whenever the
// race ran long. The merged read is recognized by its regexp argument, the
// one argument no other configuration call of the application carries.
type commitBoxCommandCounter struct {
	real git.Executor

	template atomic.Int64
	gpgSign  atomic.Int64
	merged   atomic.Int64
	clone    atomic.Int64
	shared   atomic.Int64
}

func (e *commitBoxCommandCounter) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if slices.Contains(args, "commit.template") {
		e.template.Add(1)
	}
	if slices.Contains(args, "commit.gpgsign") {
		e.gpgSign.Add(1)
	}
	if slices.Contains(args, `^(commit\.(template|gpgsign)|core\.commentchar)$`) {
		e.merged.Add(1)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "rev-parse --git-path issuetracker") {
		e.clone.Add(1)
	}
	if strings.Contains(joined, "f=.issuetracker;") {
		e.shared.Add(1)
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *commitBoxCommandCounter) Describe() string { return e.real.Describe() }

// counts returns the five counters in the commit-box-defaults read order.
func (e *commitBoxCommandCounter) counts() (template, gpgSign, merged, clone, shared int64) {
	return e.template.Load(), e.gpgSign.Load(), e.merged.Load(), e.clone.Load(), e.shared.Load()
}

// total returns every commit-box-defaults invocation counted so far.
func (e *commitBoxCommandCounter) total() int64 {
	template, gpgSign, merged, clone, shared := e.counts()
	return template + gpgSign + merged + clone + shared
}

// drainCommitBoxCommandsSettled drains the UI queue until a full drain —
// including its trailing UI frame — runs no further commit-box-defaults
// commands. Each h.drain already waits for every worker spawned by drained
// callbacks; the extra pass also settles any follow-up read scheduled during
// the rendered frame, and the pass cap ensures a runaway read fails fast
// instead of hanging until the test timeout.
func drainCommitBoxCommandsSettled(t *testing.T, h *testHarness, counter *commitBoxCommandCounter) {
	t.Helper()
	const maxPasses = 16
	for range maxPasses {
		before := counter.total()
		h.drain()
		if counter.total() == before {
			return
		}
	}
	t.Fatalf("commit-box-defaults commands did not settle after %d drains (total=%d)", maxPasses, counter.total())
}

// installCommitBoxCommandCounter wires counter into the harness as the
// repository's executor before the repository opens, so the initial load's
// commit-box-defaults read counts too. Writes share the repository's
// executor through the shallow copies of the read and write paths, so the
// wrapper sees every command the test drives. This flow reads no working
// tree file through git, which is the one path a wrapped executor cannot
// serve.
func installCommitBoxCommandCounter(t *testing.T, h *testHarness, counter *commitBoxCommandCounter) {
	t.Helper()
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		repo := session.DefaultOpenGitRepo(meta)
		counter.real = repo.Exec
		return repo.WithExecutor(counter)
	}
}

// Initial repository load and each post-commit defaults read invoke the
// clone-local and shared tracker rule scripts once each inside the single
// commit-box-defaults worker.
func TestCommitBoxDefaultsTrackerCommandCount(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rst-cmdcount")
	repo.CommitFile("a.txt", "one\n", "initial")

	counter := &commitBoxCommandCounter{}
	h := newTestApp(t)
	installCommitBoxCommandCounter(t, h, counter)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}

	t0, g0, m0, c0, s0 := counter.counts()
	if c0 != 1 || s0 != 1 {
		t.Fatalf("initial load tracker reads = (clone=%d, shared=%d), want (1, 1)", c0, s0)
	}
	// The initial load runs the commit box keys in the single merged read
	// once — never the per-key single reads of before, this repository sets
	// neither a template nor a signing override the fallback would reach for.
	if m0 != 1 {
		t.Fatalf("initial merged commit-box-defaults read = %d, want 1", m0)
	}
	if t0 != 0 || g0 != 0 {
		t.Fatalf("initial single-key commit-box-defaults reads = (template=%d, gpgsign=%d), want (0, 0)", t0, g0)
	}

	// Make a commit through the real Changes UI and verify the post-commit
	// defaults read runs each tracker read once more.
	repo.WriteFile("a.txt", "two\n")
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage All")
	h.drain()
	typeCommitMessage(t, h, "second commit")
	mustClick(t, h, "Commit")
	drainCommitBoxCommandsSettled(t, h, counter)

	t1, g1, m1, c1, s1 := counter.counts()
	if c1-c0 != 1 || s1-s0 != 1 {
		t.Fatalf("post-commit tracker reads delta = (clone=%d, shared=%d), want (1, 1)", c1-c0, s1-s0)
	}
	if m1-m0 != 1 {
		t.Fatalf("post-commit merged commit-box-defaults read delta = %d, want 1", m1-m0)
	}
	if t1-t0 != 0 || g1-g0 != 0 {
		t.Fatalf("post-commit single-key commit-box-defaults reads delta = (template=%d, gpgsign=%d), want (0, 0)", t1-t0, g1-g0)
	}
}
