package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openUpdateCheckStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "repositories.json"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return s
}

// A store whose file predates the update check reads as though automatic
// checking is on and no check ever ran: the switch reads false, the check
// time is zero and no version was ever announced.
func TestStoreUpdateCheckDefaultsOnOldFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repositories.json")
	if err := os.WriteFile(path, []byte(`{"repos":[]}`), 0o600); err != nil {
		t.Fatalf("write old-format store: %v", err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open old-format store: %v", err)
	}
	if s.Settings().DisableUpdateCheck {
		t.Fatal("an old file reads DisableUpdateCheck on; automatic checking must default to on")
	}
	checkedAt, notified := s.UpdateCheck()
	if !checkedAt.IsZero() {
		t.Fatalf("an old file reads a check time %v, want zero (never checked)", checkedAt)
	}
	if notified != "" {
		t.Fatalf("an old file reads a notified version %q, want empty", notified)
	}
}

// The check time and the announced version survive the round trip through
// the file, read back exactly — the time in UTC, independently writable.
func TestStoreUpdateCheckRoundTrip(t *testing.T) {
	s := openUpdateCheckStore(t)
	at := time.Date(2026, 12, 6, 8, 30, 15, 123456789, time.UTC)
	if err := s.SetUpdateChecked(at); err != nil {
		t.Fatalf("SetUpdateChecked: %v", err)
	}
	if err := s.SetUpdateNotified("0.2.0-alpha.9"); err != nil {
		t.Fatalf("SetUpdateNotified: %v", err)
	}

	checkedAt, notified := s.UpdateCheck()
	if !checkedAt.Equal(at) {
		t.Fatalf("check time reads %v, want %v", checkedAt, at)
	}
	if notified != "0.2.0-alpha.9" {
		t.Fatalf("notified version reads %q, want 0.2.0-alpha.9", notified)
	}

	again, err := Open(s.Path())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	checkedAt, notified = again.UpdateCheck()
	if !checkedAt.Equal(at) {
		t.Fatalf("reopened check time reads %v, want %v", checkedAt, at)
	}
	if notified != "0.2.0-alpha.9" {
		t.Fatalf("reopened notified version reads %q, want 0.2.0-alpha.9", notified)
	}

	// The two write independently: moving one leaves the other as it was.
	later := at.Add(25 * time.Hour)
	if err := again.SetUpdateChecked(later); err != nil {
		t.Fatalf("second SetUpdateChecked: %v", err)
	}
	checkedAt, notified = again.UpdateCheck()
	if !checkedAt.Equal(later) {
		t.Fatalf("moved check time reads %v, want %v", checkedAt, later)
	}
	if notified != "0.2.0-alpha.9" {
		t.Fatalf("the moved check time rewrote the notified version to %q", notified)
	}
}

// Neither the check time nor the announced version is a setting: writing
// them never advances the settings revision, while a real settings write
// still does.
func TestStoreUpdateCheckWritesLeaveSettingsRevAlone(t *testing.T) {
	s := openUpdateCheckStore(t)
	rev := s.SettingsRev()
	if err := s.SetUpdateChecked(time.Now()); err != nil {
		t.Fatalf("SetUpdateChecked: %v", err)
	}
	if err := s.SetUpdateNotified("0.2.0-alpha.9"); err != nil {
		t.Fatalf("SetUpdateNotified: %v", err)
	}
	if got := s.SettingsRev(); got != rev {
		t.Fatalf("update check writes advanced the settings revision from %d to %d", rev, got)
	}

	prefs := s.Settings()
	prefs.DisableUpdateCheck = true
	if err := s.SetSettings(prefs); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	if got := s.SettingsRev(); got == rev {
		t.Fatal("a settings write did not advance the settings revision")
	}
}

// A write the file refuses rolls back the in-memory value and reports the
// error, exactly as the settings writes do.
func TestStoreUpdateCheckWriteFailureRollsBack(t *testing.T) {
	s := openUpdateCheckStore(t)
	if err := s.SetUpdateNotified("0.2.0-alpha.9"); err != nil {
		t.Fatalf("seed SetUpdateNotified: %v", err)
	}

	// A file where the store's parent directory must be fails every write.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	s.path = filepath.Join(blocker, "repositories.json")

	if err := s.SetUpdateChecked(time.Now()); err == nil {
		t.Fatal("SetUpdateChecked into an unwritable store succeeded, want an error")
	}
	if err := s.SetUpdateNotified("0.2.0-alpha.10"); err == nil {
		t.Fatal("SetUpdateNotified into an unwritable store succeeded, want an error")
	}
	checkedAt, notified := s.UpdateCheck()
	if !checkedAt.IsZero() {
		t.Fatalf("the failed write left check time %v in memory, want zero", checkedAt)
	}
	if notified != "0.2.0-alpha.9" {
		t.Fatalf("the failed write left notified version %q in memory, want 0.2.0-alpha.9", notified)
	}
}

// A check time the file cannot parse reads as never having checked rather
// than failing the whole store.
func TestStoreUpdateCheckCorruptTimeReadsAsNever(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repositories.json")
	if err := os.WriteFile(path, []byte(`{"repos":[],"updateCheckedAt":"not-a-time","updateNotified":"0.2.0-alpha.5"}`), 0o600); err != nil {
		t.Fatalf("write store with corrupt check time: %v", err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	checkedAt, notified := s.UpdateCheck()
	if !checkedAt.IsZero() {
		t.Fatalf("corrupt check time reads %v, want zero (never checked)", checkedAt)
	}
	if notified != "0.2.0-alpha.5" {
		t.Fatalf("notified version reads %q, want 0.2.0-alpha.5", notified)
	}
}

// The automatic check switch persists through the file: off chosen in the
// settings reads back off after reopening.
func TestStoreDisableUpdateCheckPersists(t *testing.T) {
	s := openUpdateCheckStore(t)
	prefs := s.Settings()
	prefs.DisableUpdateCheck = true
	if err := s.SetSettings(prefs); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	again, err := Open(s.Path())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if !again.Settings().DisableUpdateCheck {
		t.Fatal("the reopened store reads DisableUpdateCheck off though it was saved on")
	}
}
