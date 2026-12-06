package app

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/store"
)

// The Check for updates automatically checkbox of the General page sits
// between Refresh Interval and Terminal, starts checked — the default is on —
// and unchecking it persists DisableUpdateCheck through the store, read back
// after reopening; checking it again turns automatic checking back on.
func TestSettingsDiffGeneralUpdateCheckTogglePersists(t *testing.T) {
	h := newTestApp(t)
	tt := openSettingsTester(t, h)

	refreshInterval, ok := tt.AccessByRole(ui.RoleTextField, "Refresh interval (seconds)")
	if !ok {
		t.Fatalf("no Refresh interval input; texts=%q", tt.Texts())
	}
	box, ok := tt.AccessByRole(ui.RoleCheckBox, "Check for updates automatically")
	if !ok {
		t.Fatalf("no Check for updates automatically checkbox; texts=%q", tt.Texts())
	}
	terminal, ok := tt.AccessByRole(ui.RolePopUpButton, "Terminal")
	if !ok {
		t.Fatalf("no Terminal control; texts=%q", tt.Texts())
	}
	if !(refreshInterval.Bounds.Y < box.Bounds.Y && box.Bounds.Y < terminal.Bounds.Y) {
		t.Fatalf("Updates checkbox Y=%.1f must sit between Refresh Interval (Y=%.1f) and Terminal (Y=%.1f)",
			box.Bounds.Y, refreshInterval.Bounds.Y, terminal.Bounds.Y)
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

// Turning Check for updates automatically off through the General settings
// page stops the next automatic check tick from sending a request, and turning
// it back on lets the next tick run.
func TestSettingsDiffGeneralUpdateCheckToggleStopsAutoCheck(t *testing.T) {
	var hits atomic.Int32
	srv := releasesFixtureServer(t, http.StatusOK, alpha10ReleaseJSON, &hits)

	h := newTestApp(t)
	installUpdateFetch(h, srv.URL)
	pinUpdateClock(h, updateCheckT0)

	tt := openSettingsTester(t, h)
	h.drain()
	if err := tt.Click("Check for updates automatically"); err != nil {
		t.Fatalf("uncheck Check for updates automatically: %v", err)
	}
	tt.Frame()

	updateCheckTick(h.app)
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("tick after unchecking in Settings posted %d callback(s), want 0", ran)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("server saw %d request(s) after unchecking in Settings, want 0", got)
	}

	if err := tt.Click("Check for updates automatically"); err != nil {
		t.Fatalf("re-check Check for updates automatically: %v", err)
	}
	tt.Frame()

	updateCheckTick(h.app)
	h.drain()
	if got := hits.Load(); got != 1 {
		t.Fatalf("server saw %d request(s) after re-checking in Settings, want 1", got)
	}
}
