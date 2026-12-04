package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// The form's Show output checkbox persists: a command added with it ticked
// stores ShowOutput true, editing reads the checkbox back ticked, and
// unticking it saves false.
func TestCustomCommandFormShowOutputPersists(t *testing.T) {
	h := newTestApp(t)
	tt := openCustomCommandsPage(t, h)

	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("click Add Command…: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	setCommandField(t, tt, "Command name", "Show me")
	setCommandField(t, tt, "Command text", "log -1 --format=%s ${sha}")
	// The checkbox starts unticked.
	if box, ok := tt.AccessByRole(ui.RoleCheckBox, "Show output"); !ok {
		t.Fatalf("no Show output checkbox in the form; texts=%q", tt.Texts())
	} else if box.Checked {
		t.Fatal("the Show output checkbox starts ticked on a new command")
	}
	if err := tt.Click("Show output"); err != nil {
		t.Fatalf("tick Show output: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm Add Command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()

	prefs := h.store.Settings()
	if len(prefs.Commands) != 1 {
		t.Fatalf("store holds %d commands, want 1", len(prefs.Commands))
	}
	if !prefs.Commands[0].ShowOutput {
		t.Fatalf("stored command = %+v, want ShowOutput true", prefs.Commands[0])
	}

	// Editing reads the stored flag back into the checkbox.
	if err := tt.Click("Edit Show me"); err != nil {
		t.Fatalf("click Edit Show me: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if box, ok := tt.AccessByRole(ui.RoleCheckBox, "Show output"); !ok || !box.Checked {
		t.Fatalf("edit form Show output = %+v found=%v, want ticked", box, ok)
	}
	if err := tt.Click("Show output"); err != nil {
		t.Fatalf("untick Show output: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("confirm Save Command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()

	prefs = h.store.Settings()
	if len(prefs.Commands) != 1 || prefs.Commands[0].ShowOutput {
		t.Fatalf("stored command after the untick = %+v, want ShowOutput false", prefs.Commands)
	}

	// And the edit form reads the unticked state back.
	if err := tt.Click("Edit Show me"); err != nil {
		t.Fatalf("click Edit Show me again: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if box, ok := tt.AccessByRole(ui.RoleCheckBox, "Show output"); !ok || box.Checked {
		t.Fatalf("edit form Show output after the untick = %+v found=%v, want unticked", box, ok)
	}
}

// Choosing Tag or Stash in the target pop-up hints exactly the placeholders
// of that target, and a placeholder the target does not offer is rejected
// with the target named in the error.
func TestCustomCommandFormTagStashHintsAndValidation(t *testing.T) {
	h := newTestApp(t)
	tt := openCustomCommandsPage(t, h)

	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("click Add Command…: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()

	// Tag hints its four placeholders in the export order.
	chooseCommandFormSelect(t, tt, "Command target", "Tag")
	if !tt.HasText("Placeholders: ${tag} ${ref} ${sha} ${repo}") {
		t.Fatalf("the tag target does not hint its placeholders; texts=%q", tt.Texts())
	}

	// A branch placeholder on a tag command is rejected, naming the target.
	setCommandField(t, tt, "Command name", "Tag wrong")
	setCommandField(t, tt, "Command text", "tag bad-${branch}")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm the wrong-placeholder draft: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("the Tag target has no ${branch} placeholder") {
		t.Fatalf("no tag-target placeholder error; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the wrong-placeholder draft reached the store")
	}

	// Stash hints its three placeholders, and ${tag} is unknown there.
	chooseCommandFormSelect(t, tt, "Command target", "Stash")
	if !tt.HasText("Placeholders: ${stash} ${sha} ${repo}") {
		t.Fatalf("the stash target does not hint its placeholders; texts=%q", tt.Texts())
	}
	if tt.HasText("${tag}") {
		t.Fatalf("the stash target hints ${{tag}}, which it does not offer; texts=%q", tt.Texts())
	}
	setCommandField(t, tt, "Command name", "Stash wrong")
	setCommandField(t, tt, "Command text", "tag bad-${tag}")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm the stash wrong-placeholder draft: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("the Stash target has no ${tag} placeholder") {
		t.Fatalf("no stash-target placeholder error; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the stash wrong-placeholder draft reached the store")
	}

	// A valid stash draft saves as a stash command.
	setCommandField(t, tt, "Command name", "Stash fine")
	setCommandField(t, tt, "Command text", "stash show ${stash}")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm the valid stash draft: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	prefs := h.store.Settings()
	if len(prefs.Commands) != 1 || prefs.Commands[0].Target != "stash" {
		t.Fatalf("store commands = %+v, want the one stash command", prefs.Commands)
	}
}

// Commands of the tag and stash targets are supported now: they list with
// their target and kind and offer editing, where before they read as not
// supported.
func TestCustomCommandFormTagStashDescriptions(t *testing.T) {
	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag sweep", Command: "log -1 ${sha}", Kind: "git", Target: "tag"},
		store.CustomCommand{Name: "Stash sweep", Command: "echo ${stash}", Kind: "bash", Target: "stash"},
	)
	tt := openCustomCommandsPage(t, h)

	if !tt.HasText("Tag · Git") {
		t.Fatalf("the tag row misses its description; texts=%q", tt.Texts())
	}
	if !tt.HasText("Stash · Shell script") {
		t.Fatalf("the stash row misses its description; texts=%q", tt.Texts())
	}
	for _, name := range []string{"Tag sweep", "Stash sweep"} {
		if _, ok := tt.AccessByRole(ui.RoleButton, "Edit "+name); !ok {
			t.Fatalf("%q offers no Edit button; texts=%q", name, tt.Texts())
		}
	}

	// The edit form of a stash command opens primed with the Stash target.
	if err := tt.Click("Edit Stash sweep"); err != nil {
		t.Fatalf("click Edit Stash sweep: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if field, ok := tt.AccessByRole(ui.RolePopUpButton, "Command target"); !ok || field.Value != "Stash" {
		value := ""
		if ok {
			value = field.Value
		}
		t.Fatalf("edit form target = %q (found=%v), want Stash", value, ok)
	}
}
