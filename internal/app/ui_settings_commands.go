package app

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// settingsCommandsState is the per-app state of the Custom Commands settings
// page: the draft of the inline command form with its validation and save
// errors, the command an edit opened on, and the page-level error of a
// deletion. All fields are owned by the UI thread.
type settingsCommandsState struct {
	formOpen     bool
	editing      bool
	editOriginal store.CustomCommand

	name       string
	target     string // the display string of the target pop-up
	kind       string // the display string of the type pop-up
	command    string
	confirm    bool
	showOutput bool

	formErr string
	listErr string
}

// commandsStateOf returns the app's Custom Commands page state, creating it
// on first use. It runs on the UI thread.
func commandsStateOf(a *app) *settingsCommandsState {
	return featureState(a, func() *settingsCommandsState { return &settingsCommandsState{} })
}

func init() {
	registerSettingsPage(settingsPageDef{
		id:     "commands",
		title:  "Custom Commands",
		order:  40,
		onOpen: (*app).openCommandsSettings,
		view:   (*app).settingsCommandsPage,
	})
}

// commandTargetChoices are the targets this step edits, in the pop-up's
// order, with the stored value of each.
var commandTargetChoices = []struct {
	display string
	wire    string
}{
	{"Commit", "commit"},
	{"Branch", "branch"},
	{"Repository", "repository"},
	{"Tag", "tag"},
	{"Stash", "stash"},
}

// commandKindChoices are the kinds this step edits, in the pop-up's order,
// with the stored value of each.
var commandKindChoices = []struct {
	display string
	wire    string
}{
	{"Git", "git"},
	{"Shell script", "bash"},
}

func commandTargetDisplays() []string {
	out := make([]string, len(commandTargetChoices))
	for i, ch := range commandTargetChoices {
		out[i] = ch.display
	}
	return out
}

func commandKindDisplays() []string {
	out := make([]string, len(commandKindChoices))
	for i, ch := range commandKindChoices {
		out[i] = ch.display
	}
	return out
}

func wireCommandTarget(display string) string {
	for _, ch := range commandTargetChoices {
		if ch.display == display {
			return ch.wire
		}
	}
	return "commit"
}

func wireCommandKind(display string) string {
	for _, ch := range commandKindChoices {
		if ch.display == display {
			return ch.wire
		}
	}
	return "git"
}

func displayCommandTarget(wire string) string {
	for _, ch := range commandTargetChoices {
		if ch.wire == wire {
			return ch.display
		}
	}
	return "Commit"
}

func displayCommandKind(wire string) string {
	for _, ch := range commandKindChoices {
		if ch.wire == wire {
			return ch.display
		}
	}
	return "Git"
}

// commandSupported reports whether this step can edit and run the command:
// the Git and shell kinds against the repository, a commit or a branch,
// without a dialog of their own, a repository scope or a Windows
// restriction. Commands read from a hand-written settings file that fail any
// of these list as unsupported: they can be deleted but not edited, and no
// menu offers them.
func commandSupported(cmd store.CustomCommand) bool {
	if cmd.Shared {
		return false
	}
	switch commandKindOf(cmd.Kind) {
	case "git", "bash":
	default:
		return false
	}
	switch commandTargetOf(cmd.Target) {
	case "repository", "commit", "branch", "tag", "stash":
	default:
		return false
	}
	return cmd.UI == nil && cmd.Scope == "" && cmd.OS != "windows"
}

// commandDescription is the row's one-line explanation of a command: target
// and kind for the ones this step supports, the plain unsupported note for
// the rest.
func commandDescription(cmd store.CustomCommand) string {
	if !commandSupported(cmd) {
		return "Not supported yet"
	}
	return displayCommandTarget(commandTargetOf(cmd.Target)) + " · " + displayCommandKind(commandKindOf(cmd.Kind))
}

// openCommandsSettings primes the page when the window opens on it or a
// click selects its tab: whatever a previous visit left open or failing
// closes and clears.
func (a *app) openCommandsSettings() {
	st := commandsStateOf(a)
	st.formOpen = false
	st.formErr = ""
	st.listErr = ""
}

// settingsCommandsPage renders the Custom Commands page: while the form is
// open it replaces the list, so either the command list with its Add Command
// entry shows or the form does — inside the page's own scroll, which the
// form shares with the rest of the settings.
func (a *app) settingsCommandsPage(c *ui.Context, p palette) {
	st := commandsStateOf(a)
	prefs := a.store.Settings()

	ui.Scroll(c.Key("settings-commands-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		if st.formOpen {
			a.commandFormView(c, p, st)
			return
		}
		ui.Column(c.Key("settings-commands")).FillWidth().Gap(10).Padding(0, 0, 8, 0).Children(func() {
			if len(prefs.Commands) == 0 {
				ui.Text(c, "No custom commands yet. Add one with Add Command… and run it from the Repository menu or Quick Launch, or from the context menu of a commit, a branch, a tag or a stash entry.").FontSize(12).TextColor(p.muted).MaxWidth(400)
			}
			for i := range prefs.Commands {
				a.commandRowView(c, p, i, prefs.Commands[i])
			}
			ui.Row(c.Key("commands-actions")).FillWidth().Justify(ui.Start).Gap(8).Children(func() {
				if ui.Button(c.Key("command-add"), "Add Command…").Label("New Command").Clicked() {
					a.openNewCommandForm()
				}
			})
			if st.listErr != "" {
				ui.Text(c, st.listErr).FontSize(11.5).TextColor(p.danger).MaxWidth(400)
			}
		})
	})
}

// commandRowView renders one row of the command list: the name with the
// description of what the command is, and its Edit and Delete buttons. An
// unsupported command offers Delete alone.
func (a *app) commandRowView(c *ui.Context, p palette, i int, cmd store.CustomCommand) {
	ui.Row(c.Key("command-row-" + strconv.Itoa(i))).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, cmd.Name).FontSize(13).TextColor(p.text).SingleLine()
			ui.Text(c, commandDescription(cmd)).FontSize(11).TextColor(p.faint).SingleLine()
		})
		if commandSupported(cmd) {
			if ui.Button(c.Key("command-edit-"+strconv.Itoa(i)), "Edit…").Label("Edit " + cmd.Name).Clicked() {
				a.openEditCommandForm(cmd)
			}
		}
		if ui.Button(c.Key("command-delete-"+strconv.Itoa(i)), "Delete").Label("Delete " + cmd.Name).Clicked() {
			a.deleteCustomCommand(cmd)
		}
	})
}

// openNewCommandForm opens the inline form with a fresh draft: a commit Git
// command without a confirmation and without its output shown.
func (a *app) openNewCommandForm() {
	st := commandsStateOf(a)
	st.formOpen = true
	st.editing = false
	st.editOriginal = store.CustomCommand{}
	st.name = ""
	st.target = "Commit"
	st.kind = "Git"
	st.command = ""
	st.confirm = false
	st.showOutput = false
	st.formErr = ""
}

// openEditCommandForm opens the inline form primed with the command: every
// field as stored, and the original kept whole so the save replaces exactly
// the command the form opened on.
func (a *app) openEditCommandForm(cmd store.CustomCommand) {
	st := commandsStateOf(a)
	st.formOpen = true
	st.editing = true
	st.editOriginal = store.CloneCommand(cmd)
	st.name = cmd.Name
	st.target = displayCommandTarget(commandTargetOf(cmd.Target))
	st.kind = displayCommandKind(commandKindOf(cmd.Kind))
	st.command = cmd.Command
	st.confirm = cmd.Confirm
	st.showOutput = cmd.ShowOutput
	st.formErr = ""
}

// validateCommandDraft is the save-time check of the command form, in the
// order the user answers it: the name is required, the command is required,
// every placeholder must belong to the target, the argument line of a Git
// command must have its quotes paired, and no other command of the same
// target may carry the name. original is the command being edited — matched
// in full, so saving it under its unchanged name is no duplicate — or nil
// for a new command.
func validateCommandDraft(draft store.CustomCommand, cmds []store.CustomCommand, original *store.CustomCommand) error {
	if draft.Name == "" {
		return errors.New("enter a name for the command")
	}
	if strings.TrimSpace(draft.Command) == "" {
		return errors.New("enter the command to run")
	}
	if unknown := unknownPlaceholders(draft.Target, draft.Kind, draft.Command); len(unknown) > 0 {
		return fmt.Errorf("the %s target has no %s placeholder", displayCommandTarget(draft.Target), unknown[0])
	}
	if commandKindOf(draft.Kind) == "git" {
		if _, err := splitGitArgs(draft.Command); err != nil {
			return fmt.Errorf("the quotes of the Git arguments do not pair up: %s", err)
		}
	}
	for _, other := range cmds {
		if original != nil && store.SameCommand(other, *original) {
			continue
		}
		if commandTargetOf(other.Target) == draft.Target && other.Name == draft.Name {
			return fmt.Errorf("another command of the %s target is already named %q", displayCommandTarget(draft.Target), draft.Name)
		}
	}
	return nil
}

// saveCommandForm validates the form's draft and writes it into a copy of
// the live settings. A validation or write failure shows its error in the
// form, which keeps every field as typed; only a successful write closes it.
func (a *app) saveCommandForm() {
	st := commandsStateOf(a)
	draft := store.CustomCommand{
		Name:       strings.TrimSpace(st.name),
		Command:    st.command,
		Target:     wireCommandTarget(st.target),
		Kind:       wireCommandKind(st.kind),
		Confirm:    st.confirm,
		ShowOutput: st.showOutput,
	}
	prefs := a.store.Settings()
	var original *store.CustomCommand
	if st.editing {
		copy := store.CloneCommand(st.editOriginal)
		original = &copy
	}
	if err := validateCommandDraft(draft, prefs.Commands, original); err != nil {
		st.formErr = err.Error()
		return
	}
	if st.editing {
		replaced := false
		for i := range prefs.Commands {
			if store.SameCommand(prefs.Commands[i], st.editOriginal) {
				prefs.Commands[i] = draft
				replaced = true
				break
			}
		}
		if !replaced {
			st.formErr = "the command changed or was deleted since this form opened"
			return
		}
	} else {
		prefs.Commands = append(prefs.Commands, draft)
	}
	if err := a.store.SetSettings(prefs); err != nil {
		st.formErr = err.Error()
		return
	}
	st.formErr = ""
	st.formOpen = false
	// Settings lives in its own window, so a save does not paint a main-window
	// frame: sync the menu bar now and invalidate the main window so the
	// Repository menu and an open Quick Launch palette update immediately.
	a.syncCustomCommandsMenuBar()
	a.syncMenuBarEnabled()
	a.redraw()
}

// deleteCustomCommand takes a command off the list: out of the settings it
// goes, exactly matched, so commands sharing a name never confuse it. A
// failed write keeps the command and shows the raw error on the page.
func (a *app) deleteCustomCommand(cmd store.CustomCommand) {
	st := commandsStateOf(a)
	prefs := a.store.Settings()
	found := false
	for i := range prefs.Commands {
		if store.SameCommand(prefs.Commands[i], cmd) {
			prefs.Commands = append(prefs.Commands[:i:i], prefs.Commands[i+1:]...)
			found = true
			break
		}
	}
	if !found {
		return
	}
	if err := a.store.SetSettings(prefs); err != nil {
		st.listErr = err.Error()
		return
	}
	st.listErr = ""
	a.syncCustomCommandsMenuBar()
	a.syncMenuBarEnabled()
	a.redraw()
}

// commandFormView renders the inline form: the name, target, type and
// command fields, the confirmation checkbox, the save error, and the Cancel
// and save buttons. The command input is single-line for a Git command —
// its arguments — and a multi-line monospace area for a shell script, and
// the hint under it lists the placeholders of the chosen target.
func (a *app) commandFormView(c *ui.Context, p palette, st *settingsCommandsState) {
	saveText := "Add Command"
	heading := "New Command"
	if st.editing {
		saveText = "Save Command"
		heading = "Edit Command"
	}
	ui.Column(c.Key("settings-command-form")).FillWidth().Gap(10).Padding(0, 0, 8, 0).Children(func() {
		ui.Text(c, heading).FontSize(14).FontWeight(600).TextColor(p.text)
		ui.Form(c, func() {
			ui.Field(c, "Name", func() {
				ui.TextInput(c.Key("command-form-name"), &st.name).FillWidth().AutoFocus().Label("Command name")
			})
			ui.Field(c, "Target", func() {
				ui.Select(c.Key("command-form-target"), &st.target, commandTargetDisplays()).Label("Command target")
			})
			ui.Field(c, "Type", func() {
				ui.Select(c.Key("command-form-kind"), &st.kind, commandKindDisplays()).Label("Command type")
			})
			ui.Field(c, "Command", func() {
				if wireCommandKind(st.kind) == "bash" {
					ui.TextArea(c.Key("command-form-text-area"), &st.command).Height(110).FillWidth().Font("monospace").Label("Command text")
				} else {
					ui.TextInput(c.Key("command-form-text"), &st.command).FillWidth().Font("monospace").Label("Command text")
				}
			})
		})
		if help := placeholderHelp(wireCommandTarget(st.target)); help != "" {
			ui.Text(c, help).FontSize(11).TextColor(p.muted).Selectable()
		}
		ui.Checkbox(c.Key("command-form-confirm"), &st.confirm, "Ask before running").Label("Ask before running")
		ui.Checkbox(c.Key("command-form-show-output"), &st.showOutput, "Show output").Label("Show output")
		if st.formErr != "" {
			ui.Text(c, st.formErr).FontSize(12).TextColor(p.danger).MaxWidth(420)
		}
		ui.Row(c.Key("command-form-actions")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c.Key("command-form-cancel"), "Cancel").Label("Cancel").Clicked() {
				st.formOpen = false
				st.formErr = ""
			}
			if ui.PrimaryButton(c.Key("command-form-save"), saveText).Label(saveText).Clicked() {
				a.saveCommandForm()
			}
		})
	})
}
