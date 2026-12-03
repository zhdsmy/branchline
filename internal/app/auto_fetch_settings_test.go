package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// The General page's automatic fetch controls write the store as the
// automatic refresh ones beside them do: the checkbox saves the master
// switch, the interval input saves whole minutes from 1 to 1440, keeps an
// out-of-range draft editable without saving it, and greys out while the
// master switch is off.
func TestAutoFetchSettingsPersistAndValidate(t *testing.T) {
	h := newTestApp(t)
	installSettingsHooks(h)
	tt := openSettingsTester(t, h)

	// The checkbox starts checked — a fresh store fetches automatically —
	// and the interval input starts enabled at the effective default.
	box, ok := tt.AccessByRole(ui.RoleCheckBox, "Fetch remotes automatically")
	if !ok {
		t.Fatalf("no automatic fetch checkbox; texts=%q", tt.Texts())
	}
	if !box.Checked {
		t.Fatal("the automatic fetch checkbox starts unchecked on a fresh store, want checked")
	}
	input, ok := tt.AccessByRole(ui.RoleTextField, "Fetch interval (minutes)")
	if !ok {
		t.Fatalf("no fetch interval input; texts=%q", tt.Texts())
	}
	if input.Disabled {
		t.Fatal("the fetch interval input starts disabled with automatic fetching on")
	}

	// Unchecking writes the master switch and greys the interval input.
	if err := tt.Click("Fetch remotes automatically"); err != nil {
		t.Fatalf("uncheck automatic fetching: %v", err)
	}
	tt.Frame()
	if h.store.Settings().AutoFetch {
		t.Fatal("unchecking the checkbox did not clear AutoFetch in the store")
	}
	if input2, ok := tt.AccessByRole(ui.RoleTextField, "Fetch interval (minutes)"); !ok || !input2.Disabled {
		t.Fatalf("interval input = %+v found=%v with automatic fetching off, want disabled", input2, ok)
	}

	// Re-checking turns it back on and re-enables the input.
	if err := tt.Click("Fetch remotes automatically"); err != nil {
		t.Fatalf("re-check automatic fetching: %v", err)
	}
	tt.Frame()
	if !h.store.Settings().AutoFetch {
		t.Fatal("re-checking the checkbox did not set AutoFetch in the store")
	}

	// A valid interval saves; the boundaries 1 and 1440 are inside.
	typeInSettingsField(t, tt, "Fetch interval (minutes)", "30")
	if got := h.store.Settings().FetchMinutes; got != 30 {
		t.Fatalf("fetch interval after typing 30 = %d, want 30", got)
	}
	typeInSettingsField(t, tt, "Fetch interval (minutes)", "1")
	if got := h.store.Settings().FetchMinutes; got != 1 {
		t.Fatalf("fetch interval after typing 1 = %d, want 1", got)
	}
	typeInSettingsField(t, tt, "Fetch interval (minutes)", "1440")
	if got := h.store.Settings().FetchMinutes; got != 1440 {
		t.Fatalf("fetch interval after typing 1440 = %d, want 1440", got)
	}

	// Out-of-range drafts never reach the store: 0 and 1441 leave the last
	// valid value in place and report the range on the page.
	for _, bad := range []string{"0", "1441"} {
		typeInSettingsField(t, tt, "Fetch interval (minutes)", bad)
		if got := h.store.Settings().FetchMinutes; got != 1440 {
			t.Fatalf("fetch interval after typing %q = %d, want the unchanged 1440", bad, got)
		}
		if !tt.HasText("enter a number from 1 to 1440 minutes") {
			t.Fatalf("range error missing after typing %q; texts=%q", bad, tt.Texts())
		}
	}

	// A draft that is not a number at all never saves either.
	typeInSettingsField(t, tt, "Fetch interval (minutes)", "abc")
	if got := h.store.Settings().FetchMinutes; got != 1440 {
		t.Fatalf("fetch interval after typing abc = %d, want the unchanged 1440", got)
	}
}

// Typing a fetch interval one character at a time keeps an intermediate
// out-of-range draft editable, exactly as the refresh interval beside it
// does: the invalid draft shows the validation error without saving or
// reverting, completing a valid value saves and clears the error, and
// reopening Settings discards an unsaved draft for the persisted value.
func TestAutoFetchSettingsIntervalKeystrokeEditing(t *testing.T) {
	h := newTestApp(t)
	installSettingsHooks(h)
	tt := openSettingsTester(t, h)

	focusSettingsField(t, tt, "Fetch interval (minutes)")
	tt.Command("selectAll")

	// "0" is out of range: the draft stays editable with the error shown
	// and the saved interval untouched at its default.
	tt.Type("0")
	tt.Frame()
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Fetch interval (minutes)"); !ok || field.Value != "0" {
		t.Fatalf("draft after typing 0 = %+v found=%v, want the unreverted %q", field, ok, "0")
	}
	if !tt.HasText("enter a number from 1 to 1440 minutes") {
		t.Fatalf("range error missing after typing 0; texts=%q", tt.Texts())
	}
	if got := h.store.Settings().FetchMinutes; got != 10 {
		t.Fatalf("saved fetch interval after typing 0 = %d, want the default 10", got)
	}

	// Appending 1 completes "01" — one minute — which saves at once and
	// clears the error.
	tt.Type("1")
	tt.Frame()
	if got := h.store.Settings().FetchMinutes; got != 1 {
		t.Fatalf("saved fetch interval after typing 01 = %d, want 1", got)
	}
	if tt.HasText("enter a number from 1 to 1440 minutes") {
		t.Fatalf("range error lingered after valid 01; texts=%q", tt.Texts())
	}

	// A fresh invalid draft keeps editing without reverting or saving.
	typeInSettingsField(t, tt, "Fetch interval (minutes)", "0")
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Fetch interval (minutes)"); !ok || field.Value != "0" {
		t.Fatalf("invalid draft = %+v found=%v, want the unreverted %q", field, ok, "0")
	}
	if got := h.store.Settings().FetchMinutes; got != 1 {
		t.Fatalf("saved fetch interval with the invalid draft = %d, want 1", got)
	}

	// Reopening Settings discards the unsaved draft for the persisted value.
	h.app.closeSettingsWindow()
	tt2 := openSettingsTester(t, h)
	if field, ok := tt2.AccessByRole(ui.RoleTextField, "Fetch interval (minutes)"); !ok || field.Value != "1" {
		t.Fatalf("fetch interval after reopening Settings = %+v found=%v, want the persisted %q", field, ok, "1")
	}
	if tt2.HasText("enter a number from 1 to 1440 minutes") {
		t.Fatalf("range error lingered after reopening Settings; texts=%q", tt2.Texts())
	}
}
