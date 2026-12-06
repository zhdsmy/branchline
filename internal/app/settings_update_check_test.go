package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// The Check for updates automatically checkbox of the General page starts
// checked — the default is on — and unchecking it persists
// DisableUpdateCheck through the store, read back after reopening; checking
// it again turns automatic checking back on.
func TestSettingsDiffGeneralUpdateCheckTogglePersists(t *testing.T) {
	h := newTestApp(t)
	tt := openSettingsTester(t, h)

	box, ok := tt.AccessByRole(ui.RoleCheckBox, "Check for updates automatically")
	if !ok {
		t.Fatalf("no Check for updates automatically checkbox; texts=%q", tt.Texts())
	}
	if !box.Checked {
		t.Fatal("the checkbox does not start checked though automatic checking defaults on")
	}

	if err := tt.Click("Check for updates automatically"); err != nil {
		t.Fatalf("click Check for updates automatically: %v", err)
	}
	tt.Frame()
	if !h.store.Settings().DisableUpdateCheck {
		t.Fatal("unchecking did not persist DisableUpdateCheck")
	}
	reopened, err := store.Open(h.store.Path())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if !reopened.Settings().DisableUpdateCheck {
		t.Fatal("the reopened store reads automatic checking on though it was switched off")
	}
	box, ok = tt.AccessByRole(ui.RoleCheckBox, "Check for updates automatically")
	if !ok {
		t.Fatalf("checkbox missing after unchecking; texts=%q", tt.Texts())
	}
	if box.Checked {
		t.Fatal("the checkbox still reads checked after being unchecked")
	}

	if err := tt.Click("Check for updates automatically"); err != nil {
		t.Fatalf("click Check for updates automatically again: %v", err)
	}
	tt.Frame()
	if h.store.Settings().DisableUpdateCheck {
		t.Fatal("re-checking did not turn automatic checking back on")
	}
	box, ok = tt.AccessByRole(ui.RoleCheckBox, "Check for updates automatically")
	if !ok || !box.Checked {
		t.Fatalf("checkbox = %+v (found=%v) after re-checking, want checked", box, ok)
	}
}

// A store whose automatic checking was already switched off primes the
// checkbox unchecked, exactly as the reverse spelling of the setting means.
func TestSettingsDiffGeneralUpdateCheckPrimesFromStore(t *testing.T) {
	h := newTestApp(t)
	prefs := h.store.Settings()
	prefs.DisableUpdateCheck = true
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("seed DisableUpdateCheck: %v", err)
	}

	tt := openSettingsTester(t, h)
	box, ok := tt.AccessByRole(ui.RoleCheckBox, "Check for updates automatically")
	if !ok {
		t.Fatalf("no Check for updates automatically checkbox; texts=%q", tt.Texts())
	}
	if box.Checked {
		t.Fatal("the checkbox reads checked though the store has automatic checking off")
	}
}
