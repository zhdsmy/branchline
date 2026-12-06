package app

// UI tests of the Repository Settings dialog: the menu item, the background
// read of the repository's own commit identity, the overwrite-protected
// save, and the dialog's behavior across repository switches. Every test
// uses throwaway repositories and an isolated global git configuration;
// nothing touches the real user configuration.

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// openRepoSettingsThroughMenu installs the menu bar rig and opens the
// Repository Settings dialog through the real menu item, requiring it open.
func openRepoSettingsThroughMenu(t *testing.T, h *testHarness) *menuBarRig {
	t.Helper()
	rig := installMenuBar(h)
	clickMenuItem(t, rig, menuIDRepoSettings)
	h.ui.Frame()
	if !repoSettingsUI(h.app).open {
		t.Fatalf("Repository Settings… did not open the dialog; texts=%q", h.ui.Texts())
	}
	return rig
}

// focusRepoSettingsField clicks the text field named label inside the dialog,
// moving the keyboard focus into it as a user does.
func focusRepoSettingsField(t *testing.T, h *testHarness, label string) {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no text field labeled %q; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
	h.ui.Frame()
}

// typeInRepoSettingsField replaces the content of the dialog's text field
// named label with text, as a user selecting everything and typing over it.
func typeInRepoSettingsField(t *testing.T, h *testHarness, label, text string) {
	t.Helper()
	focusRepoSettingsField(t, h, label)
	h.ui.Command("selectAll")
	h.ui.Type(text)
	h.ui.Frame()
}

// repoSettingsField returns the dialog's text field named label.
func repoSettingsField(t *testing.T, h *testHarness, label string) ui.AccessInfo {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleTextField, label)
	if !ok {
		t.Fatalf("no text field labeled %q; texts=%q", label, h.ui.Texts())
	}
	return info
}

// repoSettingsSaveButton returns the state of the dialog's Save button.
func repoSettingsSaveButton(t *testing.T, h *testHarness) ui.AccessInfo {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleButton, "Save Repository Settings")
	if !ok {
		t.Fatalf("no Save Repository Settings button; texts=%q", h.ui.Texts())
	}
	return info
}

// countConfigWrites answers how many configuration-writing invocations of
// the repository the command log holds: git config writes name a scope and
// never a read-only --get or --list.
func countConfigWrites(l *git.CommandLog) int {
	records, _ := l.Snapshot()
	n := 0
	for _, r := range records {
		var isConfig, hasScope, isRead bool
		for _, a := range r.Args {
			switch a {
			case "config":
				isConfig = true
			case "--local", "--global":
				hasScope = true
			case "--get", "--list":
				isRead = true
			}
		}
		if isConfig && hasScope && !isRead {
			n++
		}
	}
	return n
}

// openLoggedRepoSettingsHarness opens the fixture with a command log bound
// to the repository, so a test counts exactly what the dialog wrote.
func openLoggedRepoSettingsHarness(t *testing.T, f *gitRepoFixture) (*testHarness, *git.CommandLog) {
	t.Helper()
	cmdLog := git.NewCommandLog()
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return defaultOpenGitRepo(meta).WithCommandLog(cmdLog)
	}
	h.openRepo(f.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	return h, cmdLog
}

// The Repository menu ends with Open in Editor, a separator, the Custom
// Commands submenu, a separator, Reflog…, Add .gitignore Template…, Git
// LFS…, Statistics… and Repository Settings… carrying no shortcut; the item
// is enabled with a repository open and disabled without one, and its
// click opens the dialog.
func TestRepoSettingsMenuItemPositionAndEnablement(t *testing.T) {
	repo := newGitRepo(t, "rps-menu")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	// Without a repository the item is disabled, and its click opens nothing.
	if state, applied := rig.states[menuIDRepoSettings]; !applied {
		t.Fatal("Repository Settings… was never synced to the menu; the test proves nothing")
	} else if state {
		t.Error("Repository Settings… is enabled without a repository")
	}
	clickMenuItem(t, rig, menuIDRepoSettings)
	h.ui.Frame()
	if repoSettingsUI(h.app).open {
		t.Fatal("the dialog opened without a repository")
	}

	it := menuItem(t, rig, menuIDRepoSettings)
	if it.Label != "Repository Settings…" {
		t.Errorf("item label = %q, want %q", it.Label, "Repository Settings…")
	}
	if it.Accelerator != "" {
		t.Errorf("item accelerator = %q, want none", it.Accelerator)
	}
	// The item is the last of the Repository menu: Statistics…, Git LFS…,
	// Add .gitignore Template… and Reflog… right before it in the same
	// group, then a separator, the Custom Commands submenu, another
	// separator and Open in Editor.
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
	if len(items) < 8 {
		t.Fatalf("Repository menu has %d items, want at least 8", len(items))
	}
	if items[len(items)-1].ID != menuIDRepoSettings {
		t.Errorf("last Repository item = %q, want Repository Settings…", items[len(items)-1].ID)
	}
	if items[len(items)-2].ID != menuIDStatistics {
		t.Errorf("the item before Repository Settings… = %q, want Statistics…", items[len(items)-2].ID)
	}
	if items[len(items)-3].ID != menuIDLFS {
		t.Errorf("the item before Statistics… = %q, want Git LFS…", items[len(items)-3].ID)
	}
	if items[len(items)-4].ID != menuIDGitignoreTemplate {
		t.Errorf("the item before Git LFS… = %q, want Add .gitignore Template…", items[len(items)-4].ID)
	}
	if items[len(items)-5].ID != menuIDReflog {
		t.Errorf("the item before Add .gitignore Template… = %q, want Reflog…", items[len(items)-5].ID)
	}
	if items[len(items)-6].Type != mygo.MenuItemSeparator {
		t.Errorf("the item before Reflog… is not a separator: %+v", items[len(items)-6])
	}
	if items[len(items)-7].ID != menuIDCustomCommands {
		t.Errorf("the item before the separator = %q, want Custom Commands", items[len(items)-7].ID)
	}
	if items[len(items)-8].Type != mygo.MenuItemSeparator {
		t.Errorf("the item before Custom Commands is not a separator: %+v", items[len(items)-8])
	}
	if items[len(items)-9].ID != menuIDOpenInEditor {
		t.Errorf("the item before that separator = %q, want Open in Editor", items[len(items)-9].ID)
	}

	// With a repository open the item is enabled and its click opens the dialog.
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	if !rig.states[menuIDRepoSettings] {
		t.Error("Repository Settings… is disabled with a repository open")
	}
	clickMenuItem(t, rig, menuIDRepoSettings)
	h.ui.Frame()
	if !repoSettingsUI(h.app).open {
		t.Fatalf("the menu click did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// Opening the dialog reads the repository's own identity in the background:
// the inputs fill with the local values, the placeholders name the global
// ones, and a repository or global configuration without the keys leaves the
// inputs empty and the placeholders reading "Not set".
func TestRepoSettingsOpenReadsLocalValuesAndGlobalPlaceholders(t *testing.T) {
	cfg := isolatedPrefsGitConfig(t)
	if err := os.WriteFile(cfg, []byte("[user]\n\tname = Global User\n\temail = global@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := newGitRepo(t, "rps-open")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	// The fixture's local identity is the well-known seed; clear the email
	// so the two fields show both a set and an unset key.
	repo.Git("config", "--unset", "user.email")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)

	// The read runs in the background: before it completes the dialog says
	// it is loading and nothing is editable.
	if !h.ui.HasText("Loading…") {
		t.Fatalf("the dialog never showed the loading state; texts=%q", h.ui.Texts())
	}
	if field := repoSettingsField(t, h, "Repository user name"); !field.Disabled {
		t.Fatal("the name input is editable while the identity is loading")
	}
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled while the identity is loading")
	}
	h.drain()

	if h.ui.HasText("Loading…") {
		t.Fatal("the loading state survived the completed read")
	}
	name := repoSettingsField(t, h, "Repository user name")
	if name.Value != "Branchline Test" {
		t.Fatalf("name input = %q, want the repository's Branchline Test", name.Value)
	}
	if name.Placeholder != "Global User" {
		t.Fatalf("name placeholder = %q, want the global Global User", name.Placeholder)
	}
	email := repoSettingsField(t, h, "Repository user email")
	if email.Value != "" {
		t.Fatalf("email input = %q, want empty for the unset key", email.Value)
	}
	if email.Placeholder != "global@example.com" {
		t.Fatalf("email placeholder = %q, want the global global@example.com", email.Placeholder)
	}

	// A global configuration without the keys reads "Not set" in the
	// placeholders, as it does for a failed global read.
	if err := os.WriteFile(cfg, []byte("[core]\n\tbare = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if repoSettingsUI(h.app).open {
		t.Fatal("Escape did not close the dialog")
	}
	clickMenuItem(t, installMenuBar(h), menuIDRepoSettings)
	h.ui.Frame()
	h.drain()
	if field := repoSettingsField(t, h, "Repository user name"); field.Placeholder != "Not set" {
		t.Fatalf("name placeholder without a global key = %q, want %q", field.Placeholder, "Not set")
	}
	if field := repoSettingsField(t, h, "Repository user email"); field.Placeholder != "Not set" {
		t.Fatalf("email placeholder without a global key = %q, want %q", field.Placeholder, "Not set")
	}
}

// A global identity read failure (for example git exiting 128 when neither
// HOME nor GIT_CONFIG_GLOBAL is set) only turns the placeholders into "Not
// set" and never blocks reading or saving the repository's own commit
// identity.
func TestRepoSettingsGlobalReadFailureAllowsSave(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-global-err")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "--unset", "user.name")
	repo.Git("config", "--unset", "user.email")

	h := openChangesHarness(t, repo)
	// Unset HOME, XDG_CONFIG_HOME and GIT_CONFIG_GLOBAL after loading the
	// repository so git config --global fails (exit 128: $HOME not set) while
	// git config --local still succeeds; isolatedPrefsGitConfig's t.Setenv
	// restores HOME and GIT_CONFIG_GLOBAL on cleanup.
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()

	st := repoSettingsUI(h.app)
	if st.globalErr == nil {
		t.Fatal("fixture did not produce a global identity read failure")
	}
	if st.readErr != "" {
		t.Fatalf("global read failure surfaced as a repository read error: %q", st.readErr)
	}
	if field := repoSettingsField(t, h, "Repository user name"); field.Disabled || field.Placeholder != "Not set" {
		t.Fatalf("name field = placeholder %q disabled=%v, want enabled with Not set", field.Placeholder, field.Disabled)
	}
	if field := repoSettingsField(t, h, "Repository user email"); field.Disabled || field.Placeholder != "Not set" {
		t.Fatalf("email field = placeholder %q disabled=%v, want enabled with Not set", field.Placeholder, field.Disabled)
	}

	typeInRepoSettingsField(t, h, "Repository user name", "Local Works")
	typeInRepoSettingsField(t, h, "Repository user email", "local.works@example.com")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("dialog stayed open after save with failed global read; texts=%q", h.ui.Texts())
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.name")); got != "Local Works" {
		t.Fatalf("local user.name = %q, want Local Works", got)
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.email")); got != "local.works@example.com" {
		t.Fatalf("local user.email = %q, want local.works@example.com", got)
	}
}

// Saving the dialog writes the repository's own configuration, the dialog
// closes without a toast, and a commit made through the app's own commit box
// carries exactly the new author. Pressing Enter inside a field saves like
// the button.
func TestRepoSettingsSaveWritesLocalIdentityAndCommitUsesIt(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-save")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.Git("config", "--unset", "user.name")
	repo.Git("config", "--unset", "user.email")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	typeInRepoSettingsField(t, h, "Repository user name", "Repo Author")
	typeInRepoSettingsField(t, h, "Repository user email", "repo.author@example.com")
	if btn := repoSettingsSaveButton(t, h); btn.Disabled {
		t.Fatal("Save is disabled with a changed draft")
	}

	// Pressing Enter inside the focused field confirms exactly like Save.
	h.ui.Key(0, ui.KeyEnter)
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after a successful save; texts=%q", h.ui.Texts())
	}
	if h.app.toast != "" {
		t.Fatalf("successful save unexpectedly showed toast %q", h.app.toast)
	}
	if got := len(activityEntries(h)); got != 0 {
		t.Fatalf("save recorded %d Activity entries, want 0", got)
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.name")); got != "Repo Author" {
		t.Fatalf("local user.name = %q, want Repo Author", got)
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.email")); got != "repo.author@example.com" {
		t.Fatalf("local user.email = %q, want repo.author@example.com", got)
	}

	// A commit through the real commit box carries the new identity.
	repo.WriteFile("authored.txt", "authored\n")
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage authored.txt")
	h.drain()
	typeCommitMessage(t, h, "authored through the box")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	out := runGitInheritEnv(t, repo.Path(), "log", "-1", "--format=%an%x00%ae")
	name, email, ok := strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "Repo Author" || email != "repo.author@example.com" {
		t.Fatalf("commit author = %q <%q>, want Repo Author <repo.author@example.com>", name, email)
	}
}

// Clearing both fields unsets the repository's keys, and the next commit
// through the box falls back to the global identity.
func TestRepoSettingsClearBothFallsBackToGlobal(t *testing.T) {
	cfg := isolatedPrefsGitConfig(t)
	if err := os.WriteFile(cfg, []byte("[user]\n\tname = Global User\n\temail = global@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := newGitRepo(t, "rps-clear")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	// The fixture's local identity fills both fields; clear them.
	typeInRepoSettingsField(t, h, "Repository user name", "")
	typeInRepoSettingsField(t, h, "Repository user email", "")
	if btn := repoSettingsSaveButton(t, h); btn.Disabled {
		t.Fatal("Save is disabled after clearing both fields")
	}
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatal("the dialog stayed open after a successful save")
	}
	for _, key := range []string{"user.name", "user.email"} {
		if out, err := tryGitCommand(repo.Path(), "config", "--local", "--get", key); err == nil {
			t.Fatalf("%s still set after clearing: %q", key, out)
		}
	}

	// The next commit uses the global identity again.
	repo.WriteFile("fallback.txt", "fallback\n")
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage fallback.txt")
	h.drain()
	typeCommitMessage(t, h, "falls back")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}
	out := runGitInheritEnv(t, repo.Path(), "log", "-1", "--format=%an%x00%ae")
	name, email, ok := strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "Global User" || email != "global@example.com" {
		t.Fatalf("commit author after clearing = %q <%q>, want the global Global User <global@example.com>", name, email)
	}
}

// With the draft identical to what was read, Save is disabled and nothing
// reaches git: the command log records no configuration write.
func TestRepoSettingsUnchangedSaveDisabledWritesNothing(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-unchanged")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h, cmdLog := openLoggedRepoSettingsHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()
	writesBefore := countConfigWrites(cmdLog)

	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled without any change to the draft")
	}
	// Neither the disabled button nor Enter in a field confirms.
	focusRepoSettingsField(t, h, "Repository user name")
	h.ui.Key(0, ui.KeyEnter)
	h.drain()
	if !repoSettingsUI(h.app).open {
		t.Fatal("Enter closed the dialog although Save was disabled")
	}
	// Whitespace-only edits trim back to the read values: still no change.
	typeInRepoSettingsField(t, h, "Repository user name", "  Branchline Test  ")
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled for a draft that trims back to the read value")
	}
	if got := countConfigWrites(cmdLog); got != writesBefore {
		t.Fatalf("an unchanged dialog wrote %d configuration command(s), want none beyond %d", got-writesBefore, writesBefore)
	}
}

// When the repository's configuration changes underneath the open dialog,
// saving refuses to overwrite it: the dialog stays open with the conflict
// message, the draft survives, and the external edit is intact.
func TestRepoSettingsExternalChangeRefusesOverwrite(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-external")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	// Someone else edits the configuration after the dialog read it.
	repo.Git("config", "user.name", "External Editor")

	typeInRepoSettingsField(t, h, "Repository user email", "new.email@example.com")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if !repoSettingsUI(h.app).open {
		t.Fatal("the dialog closed although the save was refused")
	}
	want := "The repository's identity changed since it was read. Close and reopen this dialog to see it."
	if !h.ui.HasText(want) {
		t.Fatalf("conflict message missing; texts=%q", h.ui.Texts())
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.name")); got != "External Editor" {
		t.Fatalf("external edit overwritten: user.name = %q, want External Editor", got)
	}
	if out, err := tryGitCommand(repo.Path(), "config", "--local", "--get", "user.email"); err == nil && strings.TrimSpace(out) == "new.email@example.com" {
		t.Fatal("the refused write landed in the configuration")
	}
	if field := repoSettingsField(t, h, "Repository user email"); field.Value != "new.email@example.com" {
		t.Fatalf("the draft did not survive the refused save: %q", field.Value)
	}
}

// A repository configuration git cannot parse fails the read: the dialog
// shows the error with a Retry button, the inputs stay disabled, and a Retry
// after the repair loads the identity for editing.
func TestRepoSettingsReadFailureShowsErrorAndRetry(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-readerr")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := openChangesHarness(t, repo)
	// Break the configuration after the repository loaded, so only the
	// dialog's read meets it.
	gitDir := strings.TrimSpace(repo.Git("rev-parse", "--git-dir"))
	cfgPath := repo.Path() + "/" + gitDir + "/config"
	original, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	broken := []byte("[user\n name = broken\n")
	if err := os.WriteFile(cfgPath, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(cfgPath, original, 0o644) })

	openRepoSettingsThroughMenu(t, h)
	h.drain()

	if !h.ui.HasText("bad config") {
		t.Fatalf("the dialog shows no read error for the broken config; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Retry"); !ok {
		t.Fatalf("no Retry button after the read failure; texts=%q", h.ui.Texts())
	}
	if field := repoSettingsField(t, h, "Repository user name"); !field.Disabled {
		t.Fatal("the name input is editable although the read failed")
	}
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled although the read failed")
	}

	// After the file is repaired, Retry loads the identity.
	if err := os.WriteFile(cfgPath, original, 0o644); err != nil {
		t.Fatal(err)
	}
	mustClick(t, h, "Retry")
	h.drain()
	if h.ui.HasText("bad config") {
		t.Fatalf("the read error survived the successful retry; texts=%q", h.ui.Texts())
	}
	if field := repoSettingsField(t, h, "Repository user name"); field.Disabled || field.Value != "Branchline Test" {
		t.Fatalf("name input after retry = %q disabled=%v, want the loaded Branchline Test", field.Value, field.Disabled)
	}
}

// A draft carrying control characters git cannot store is rejected: the
// dialog shows the error and nothing is written. A pasted newline becomes a
// space in the single-line field, as every single-line input sanitizes it,
// so the newline under test arrives the way it does in practice — written
// into the configuration by another tool and read back by the dialog.
func TestRepoSettingsControlCharactersRejected(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-control")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	// A newline lands in the repository's user.name: git config writes it
	// escaped and reads it back verbatim.
	repo.Git("config", "user.name", "line\nbreak")

	h := openChangesHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()
	before, err := os.ReadFile(repo.Path() + "/.git/config")
	if err != nil {
		t.Fatal(err)
	}

	// An edit makes the draft differ, and the newline the read put in it
	// rejects the save.
	typeInRepoSettingsField(t, h, "Repository user email", "valid@example.com")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if !repoSettingsUI(h.app).open {
		t.Fatal("the dialog closed although the draft held control characters")
	}
	if !h.ui.HasText("control characters") {
		t.Fatalf("no control-character error; texts=%q", h.ui.Texts())
	}
	after, err := os.ReadFile(repo.Path() + "/.git/config")
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("the configuration changed despite the invalid input:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// A pasted newline never reaches the draft as a line break: the
	// single-line input holds a space instead.
	typeInRepoSettingsField(t, h, "Repository user name", "pasted\nname")
	if field := repoSettingsField(t, h, "Repository user name"); strings.Contains(field.Value, "\n") {
		t.Fatalf("the pasted newline survived in the draft: %q", field.Value)
	}
}

// Escape and the Cancel button close the dialog without writing anything.
func TestRepoSettingsCancelWritesNothing(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repo := newGitRepo(t, "rps-cancel")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h, cmdLog := openLoggedRepoSettingsHarness(t, repo)
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	typeInRepoSettingsField(t, h, "Repository user name", "Discarded Draft")
	writesBefore := countConfigWrites(cmdLog)

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if repoSettingsUI(h.app).open {
		t.Fatalf("Escape did not close the dialog; texts=%q", h.ui.Texts())
	}
	if got := countConfigWrites(cmdLog); got != writesBefore {
		t.Fatalf("Escape wrote %d configuration command(s), want none", got-writesBefore)
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.name")); got != "Branchline Test" {
		t.Fatalf("user.name after Escape = %q, want the unchanged Branchline Test", got)
	}

	// The Cancel button is the same cancel.
	clickMenuItem(t, installMenuBar(h), menuIDRepoSettings)
	h.ui.Frame()
	h.drain()
	typeInRepoSettingsField(t, h, "Repository user name", "Discarded Again")
	mustClick(t, h, "Cancel")
	h.ui.Frame()
	if repoSettingsUI(h.app).open {
		t.Fatal("Cancel did not close the dialog")
	}
	if got := countConfigWrites(cmdLog); got != writesBefore {
		t.Fatalf("Cancel wrote %d configuration command(s), want none", got-writesBefore)
	}
	if got := strings.TrimSpace(repo.Git("config", "--local", "--get", "user.name")); got != "Branchline Test" {
		t.Fatalf("user.name after Cancel = %q, want the unchanged Branchline Test", got)
	}
}

// Switching the repository while the identity read is still in flight closes
// the dialog: the read's late result never lands in the new repository's
// dialog, and the new repository is unaffected.
func TestRepoSettingsSwitchDuringReadClosesDialog(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repoA := newGitRepo(t, "rps-switch-read-a")
	repoA.CommitFile("a.txt", "one\n", "initial commit")
	repoA.Git("config", "user.name", "Repo A Name")
	repoB := newGitRepo(t, "rps-switch-read-b")
	repoB.CommitFile("b.txt", "two\n", "initial commit")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()

	rig := installMenuBar(h)
	h.queue.PauseWorkers()
	clickMenuItem(t, rig, menuIDRepoSettings)
	h.ui.Frame()
	if !repoSettingsUI(h.app).open {
		t.Fatalf("Repository Settings… did not open the dialog; texts=%q", h.ui.Texts())
	}
	readWorker := h.queue.WaitWorker(t)

	// Switch repositories before the read finishes.
	h.queue.ResumeWorkers()
	h.openRepo(repoB.StoreRepo())
	h.queue.ReleaseWorker(readWorker)
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatal("the dialog survived the repository switch")
	}
	if name := repoSettingsUI(h.app).name; name == "Repo A Name" {
		t.Fatal("the old repository's read landed in the state after the switch")
	}
	// The new repository's configuration is untouched.
	if got := strings.TrimSpace(repoB.Git("config", "--local", "--get", "user.name")); got != "Branchline Test" {
		t.Fatalf("repository B user.name = %q, want the untouched Branchline Test", got)
	}
}

// Switching the repository while a save is in flight closes the dialog and
// drops the save's completion, while the write itself still finishes on the
// repository the click happened in — never in the new one.
func TestRepoSettingsSwitchDuringSaveKeepsWriteOnOriginal(t *testing.T) {
	isolatedPrefsGitConfig(t)
	repoA := newGitRepo(t, "rps-switch-save-a")
	repoA.CommitFile("a.txt", "one\n", "initial commit")
	repoA.Git("config", "--unset", "user.name")
	repoB := newGitRepo(t, "rps-switch-save-b")
	repoB.CommitFile("b.txt", "two\n", "initial commit")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	openRepoSettingsThroughMenu(t, h)
	h.drain()

	typeInRepoSettingsField(t, h, "Repository user name", "In Flight Author")
	h.queue.PauseWorkers()
	mustClick(t, h, "Save Repository Settings")
	saveWorker := h.queue.WaitWorker(t)

	// While the save runs, the controls are disabled, the session is not busy,
	// and no Activity entry is opened.
	h.ui.Frame()
	if h.app.session.Busy() {
		t.Fatal("saving repository identity made the session busy")
	}
	if got := len(activityEntries(h)); got != 0 {
		t.Fatalf("saving repository identity opened %d Activity entries, want 0", got)
	}
	if field := repoSettingsField(t, h, "Repository user name"); !field.Disabled {
		t.Fatal("name input is editable while saving")
	}
	if btn := repoSettingsSaveButton(t, h); !btn.Disabled {
		t.Fatal("Save is enabled while saving")
	}
	if cancelBtn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok || !cancelBtn.Disabled {
		t.Fatalf("Cancel button while saving = ok:%v disabled:%v, want disabled", ok, cancelBtn.Disabled)
	}

	// Switch repositories while the write is parked, then let it go.
	h.queue.ResumeWorkers()
	h.openRepo(repoB.StoreRepo())
	h.queue.ReleaseWorker(saveWorker)
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatal("the dialog survived the repository switch")
	}
	if repoSettingsUI(h.app).saving {
		t.Fatal("the save completion landed in the state after the switch")
	}
	// The write finished on the original repository.
	if got := strings.TrimSpace(repoA.Git("config", "--local", "--get", "user.name")); got != "In Flight Author" {
		t.Fatalf("repository A user.name = %q, want the completed In Flight Author", got)
	}
	// The new repository is untouched.
	if out, err := tryGitCommand(repoB.Path(), "config", "--local", "--get", "user.name"); err == nil && strings.TrimSpace(out) == "In Flight Author" {
		t.Fatal("the save wrote into the repository switched to")
	}
	if got := strings.TrimSpace(repoB.Git("config", "--local", "--get", "user.name")); got != "Branchline Test" {
		t.Fatalf("repository B user.name = %q, want the untouched Branchline Test", got)
	}
}
