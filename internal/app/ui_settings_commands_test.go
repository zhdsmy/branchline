package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// openCustomCommandsPage drives the Settings window from its real entry — ⌘,
// in the main window — and selects the Custom Commands tab, as a user would.
func openCustomCommandsPage(t *testing.T, h *testHarness) *ui.Tester {
	t.Helper()
	tt := openSettingsTester(t, h)
	clickSettingsTab(t, tt, "Custom Commands")
	return tt
}

// chooseCommandFormSelect picks an option of one pop-up of the command form
// through its real popup: a click on the trigger opens the options and a
// click on the option chooses it.
func chooseCommandFormSelect(t *testing.T, tt *ui.Tester, trigger, option string) {
	t.Helper()
	if err := tt.Click(trigger); err != nil {
		t.Fatalf("open %q pop-up: %v; texts=%q", trigger, err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click(option); err != nil {
		t.Fatalf("choose %q in %q pop-up: %v; texts=%q", option, trigger, err, tt.Texts())
	}
	tt.Frame()
}

// setCommandField replaces the whole content of the command form's field
// named label with text — including empty text, which clearing takes.
func setCommandField(t *testing.T, tt *ui.Tester, label, text string) {
	t.Helper()
	focusSettingsField(t, tt, label)
	clearInput(t, tt)
	if text != "" {
		tt.Type(text)
	}
	tt.Frame()
}

// addCommandThroughForm drives the whole New Command dialog of the settings
// page: open, fill every field as given, and confirm.
func addCommandThroughForm(t *testing.T, tt *ui.Tester, name, target, kind, command string, confirm bool) {
	t.Helper()
	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("click Add Command…: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	fillCommandForm(t, tt, name, target, kind, command, confirm)
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm Add Command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
}

// fillCommandForm edits the open command dialog: only the fields whose
// values are non-empty change, so a caller tests exactly the draft it means
// to. The name and command fields replace their content, so clearing them
// takes a non-empty sentinel the caller retypes over — use setCommandField
// directly where an empty draft is the point.
func fillCommandForm(t *testing.T, tt *ui.Tester, name, target, kind, command string, confirm bool) {
	t.Helper()
	if name != "" {
		setCommandField(t, tt, "Command name", name)
	}
	if target != "" {
		chooseCommandFormSelect(t, tt, "Command target", target)
	}
	if kind != "" {
		chooseCommandFormSelect(t, tt, "Command type", kind)
	}
	if command != "" {
		setCommandField(t, tt, "Command text", command)
	}
	if confirm {
		if err := tt.Click("Ask before running"); err != nil {
			t.Fatalf("check Ask before running: %v; texts=%q", err, tt.Texts())
		}
		tt.Frame()
	}
}

// seedCommands stores custom commands in the test store directly, as a
// previous run of the app or a hand-edited settings file would have.
func seedCommands(t *testing.T, h *testHarness, cmds ...store.CustomCommand) {
	t.Helper()
	prefs := h.store.Settings()
	prefs.Commands = append(prefs.Commands, cmds...)
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("seed commands: %v", err)
	}
}

// Adding, editing and deleting a command through the settings page writes
// exactly the fields the form describes into the store, in the order the
// commands were made.
func TestSettingsCustomCommandsAddEditDelete(t *testing.T) {
	h := newTestApp(t)
	tt := openCustomCommandsPage(t, h)

	if tt.HasText("Tag commit") {
		t.Fatal("the list shows a command before any exists")
	}

	// Add a commit Git command, then a branch shell command.
	addCommandThroughForm(t, tt, "Tag commit", "Commit", "Git", "tag cc-${sha}", false)
	addCommandThroughForm(t, tt, "Log branch", "Branch", "Shell script", "printf '%s' \"${branch}\" > log.txt\n", true)

	prefs := h.store.Settings()
	if len(prefs.Commands) != 2 {
		t.Fatalf("store holds %d commands, want 2: %+v", len(prefs.Commands), prefs.Commands)
	}
	first := prefs.Commands[0]
	if first.Name != "Tag commit" || first.Command != "tag cc-${sha}" || first.Target != "commit" || first.Kind != "git" || first.Confirm {
		t.Fatalf("first command = %+v, want the commit Git command as filled", first)
	}
	second := prefs.Commands[1]
	if second.Name != "Log branch" || second.Command != "printf '%s' \"${branch}\" > log.txt\n" || second.Target != "branch" || second.Kind != "bash" || !second.Confirm {
		t.Fatalf("second command = %+v, want the branch shell command as filled", second)
	}

	// The list describes each command by target and kind.
	if !tt.HasText("Commit · Git") {
		t.Fatalf("first row misses its description; texts=%q", tt.Texts())
	}
	if !tt.HasText("Branch · Shell script") {
		t.Fatalf("second row misses its description; texts=%q", tt.Texts())
	}

	// Edit the first command: rename it, retarget it to branches and turn
	// the confirmation on.
	if err := tt.Click("Edit Tag commit"); err != nil {
		t.Fatalf("click Edit of the first row: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	fillCommandForm(t, tt, "Tag branch", "Branch", "", "tag cb-${branch} ${sha}", true)
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("confirm Save Command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()

	prefs = h.store.Settings()
	if len(prefs.Commands) != 2 {
		t.Fatalf("store holds %d commands after the edit, want 2", len(prefs.Commands))
	}
	edited := prefs.Commands[0]
	if edited.Name != "Tag branch" || edited.Command != "tag cb-${branch} ${sha}" || edited.Target != "branch" || edited.Kind != "git" || !edited.Confirm {
		t.Fatalf("edited command = %+v, want the renamed branch command", edited)
	}
	if prefs.Commands[1].Name != "Log branch" {
		t.Fatalf("the edit disturbed the second command: %+v", prefs.Commands[1])
	}

	// Delete it: only the shell command remains.
	if err := tt.Click("Delete Tag branch"); err != nil {
		t.Fatalf("click Delete of the first row: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	prefs = h.store.Settings()
	if len(prefs.Commands) != 1 || prefs.Commands[0].Name != "Log branch" {
		t.Fatalf("commands after the delete = %+v, want only Log branch", prefs.Commands)
	}
	if tt.HasText("Tag branch") {
		t.Fatalf("the deleted row is still listed; texts=%q", tt.Texts())
	}
}

// The save rejects the four invalid drafts the form checks — an empty name,
// an empty command, a placeholder the target does not have, unpaired quotes
// of Git arguments — and a name another command of the same target carries,
// each with the error shown in the dialog and nothing written.
func TestSettingsCustomCommandsValidation(t *testing.T) {
	h := newTestApp(t)
	tt := openCustomCommandsPage(t, h)

	// An empty name is rejected.
	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("open New Command: %v", err)
	}
	tt.Frame()
	fillCommandForm(t, tt, "", "", "", "tag cc-${sha}", false)
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm with empty name: %v", err)
	}
	tt.Frame()
	if !tt.HasText("enter a name for the command") {
		t.Fatalf("no empty-name error; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the empty-name draft reached the store")
	}

	// An empty command is rejected.
	fillCommandForm(t, tt, "Empty one", "", "", "", false)
	setCommandField(t, tt, "Command text", "")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm with empty command: %v", err)
	}
	tt.Frame()
	if !tt.HasText("enter the command to run") {
		t.Fatalf("no empty-command error; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the empty-command draft reached the store")
	}

	// A placeholder the commit target does not have is rejected, naming the
	// placeholder.
	fillCommandForm(t, tt, "", "", "", "tag cc-${branch}", false)
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm with wrong placeholder: %v", err)
	}
	tt.Frame()
	if !tt.HasText("${branch}") {
		t.Fatalf("the error does not name the placeholder; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the wrong-placeholder draft reached the store")
	}

	// Unpaired quotes of a Git command are rejected.
	fillCommandForm(t, tt, "", "", "", "tag 'cc-${sha}", false)
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm with unpaired quotes: %v", err)
	}
	tt.Frame()
	if !tt.HasText("quotes") {
		t.Fatalf("no unpaired-quotes error; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the unpaired-quotes draft reached the store")
	}

	// A valid draft finally saves and closes the dialog.
	fillCommandForm(t, tt, "", "", "", "tag cc-${sha}", false)
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm valid draft: %v", err)
	}
	tt.Frame()
	if len(h.store.Settings().Commands) != 1 {
		t.Fatalf("the valid draft did not save: %+v", h.store.Settings().Commands)
	}

	// The same name on the same target is a duplicate and never saves; the
	// error stays in the still-open dialog.
	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("reopen New Command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	fillCommandForm(t, tt, "Empty one", "", "", "tag again-${sha}", false)
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm duplicate name: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if len(h.store.Settings().Commands) != 1 {
		t.Fatal("the duplicate of the same target saved")
	}
	if !tt.HasText("already named") {
		t.Fatalf("no duplicate-name error; texts=%q", tt.Texts())
	}

	// On another target the same name is a different menu and saves.
	chooseCommandFormSelect(t, tt, "Command target", "Branch")
	setCommandField(t, tt, "Command text", "tag bb-${branch}")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm retargeted draft: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if len(h.store.Settings().Commands) != 2 {
		t.Fatalf("the retargeted same-name draft did not save: %+v", h.store.Settings().Commands)
	}
}

// When the store cannot persist, the failure shows in the dialog, the memory
// copy rolls back, and the draft survives in the form for a retry that saves
// once the store writes again.
func TestSettingsCustomCommandsSaveFailureKeepsDraft(t *testing.T) {
	h := newTestApp(t)
	tt := openCustomCommandsPage(t, h)

	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("open New Command: %v", err)
	}
	tt.Frame()
	fillCommandForm(t, tt, "Keep me", "", "", "tag cc-${sha}", false)

	storeDir := filepath.Dir(h.store.Path())
	if err := os.Chmod(storeDir, 0o500); err != nil {
		t.Fatalf("chmod store dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(storeDir, 0o700) })
	probe := h.store.Settings()
	probeErr := h.store.SetSettings(probe)
	if probeErr == nil {
		t.Fatal("SetSettings succeeded into a read-only directory; the failure assertions below would be vacuous")
	}

	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm into read-only store: %v", err)
	}
	tt.Frame()
	if !tt.HasText(probeErr.Error()) {
		t.Fatalf("the dialog does not show the raw save error %q; texts=%q", probeErr, tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatalf("the failed save changed the in-memory settings: %+v", h.store.Settings().Commands)
	}
	// The draft survived: the dialog is still open and the name field keeps
	// what was typed.
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Command name"); !ok || field.Value != "Keep me" {
		value := ""
		if ok {
			value = field.Value
		}
		t.Fatalf("the name field reads %q after the failed save, want the surviving draft", value)
	}

	if err := os.Chmod(storeDir, 0o700); err != nil {
		t.Fatalf("restore store dir: %v", err)
	}
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("retry the save: %v", err)
	}
	tt.Frame()
	prefs := h.store.Settings()
	if len(prefs.Commands) != 1 || prefs.Commands[0].Name != "Keep me" {
		t.Fatalf("the retried save = %+v, want the one Keep me command", prefs.Commands)
	}
	if tt.HasText(probeErr.Error()) {
		t.Fatal("the save error survived the successful retry")
	}
}

// Commands of a hand-written settings file this step does not support — a
// process or url kind, another target, a dialog of their own, a repository
// scope, a Windows-only one — list as not supported: they cannot be edited,
// they can be deleted, and saving another command preserves them field for
// field.
func TestSettingsCustomCommandsUnsupportedPreserved(t *testing.T) {
	h := newTestApp(t)
	unsupported := []store.CustomCommand{
		{Name: "Process one", Command: "open .", Kind: "process", Target: "commit"},
		{Name: "Web one", Command: "https://example.com/${sha}", Kind: "url", Target: "commit"},
		{Name: "Repo one", Command: "status", Kind: "git", Target: "repository"},
		{Name: "Dialog one", Command: "log", Kind: "git", Target: "commit", UI: &store.CommandUI{Title: "Ask"}},
		{Name: "Scoped one", Command: "log", Kind: "git", Target: "commit", Scope: "repository", Repo: "/tmp/x"},
		{Name: "Windows one", Command: "log", Kind: "git", Target: "commit", OS: "windows"},
	}
	seedCommands(t, h, unsupported...)

	tt := openCustomCommandsPage(t, h)
	for _, cmd := range unsupported {
		if !tt.HasText(cmd.Name) {
			t.Fatalf("%q missing from the list; texts=%q", cmd.Name, tt.Texts())
		}
	}
	if !tt.HasText("Not supported yet") {
		t.Fatalf("no unsupported description; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit Process one"); ok {
		t.Fatal("an unsupported command offers an Edit button")
	}

	// Adding a supported command keeps every unsupported one untouched.
	addCommandThroughForm(t, tt, "Mine", "Commit", "Git", "tag cc-${sha}", false)
	prefs := h.store.Settings()
	if len(prefs.Commands) != len(unsupported)+1 {
		t.Fatalf("store holds %d commands, want %d", len(prefs.Commands), len(unsupported)+1)
	}
	if !store.SameCommands(prefs.Commands[:len(unsupported)], unsupported) {
		t.Fatalf("the unsupported commands changed:\nbefore %+v\nafter  %+v", unsupported, prefs.Commands[:len(unsupported)])
	}

	// Deleting the process command removes exactly it.
	if err := tt.Click("Delete Process one"); err != nil {
		t.Fatalf("delete the process command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	prefs = h.store.Settings()
	for _, cmd := range prefs.Commands {
		if cmd.Name == "Process one" {
			t.Fatalf("the process command survived its delete: %+v", prefs.Commands)
		}
	}
	if len(prefs.Commands) != len(unsupported) {
		t.Fatalf("store holds %d commands after the delete, want %d", len(prefs.Commands), len(unsupported))
	}
	if !store.SameCommands(prefs.Commands[:len(unsupported)-1], unsupported[1:]) {
		t.Fatalf("the remaining unsupported commands changed: %+v", prefs.Commands)
	}
}
