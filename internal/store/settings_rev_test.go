package store

import (
	"os"
	"path/filepath"
	"testing"
)

// Every write of the settings advances the revision a caching reader
// watches, and the reads it uses to fill its cache leave it alone. Writes of
// anything else — repositories, tabs, the appearance — do not touch it: the
// settings did not change, so a cache of them is still fresh.
func TestSettingsRevMutationsAndReads(t *testing.T) {
	s := openRevStore(t)

	rev := s.SettingsRev()
	// Reads do not advance the revision.
	s.Settings()
	if got := s.SettingsRev(); got != rev {
		t.Fatalf("Settings advanced the revision from %d to %d", rev, got)
	}

	prefs := s.Settings()
	prefs.Commands = append(prefs.Commands, CustomCommand{Name: "one", Command: "status", Target: "repository"})
	if err := s.SetSettings(prefs); err != nil {
		t.Fatalf("set settings: %v", err)
	}
	if next := s.SettingsRev(); next == rev {
		t.Fatal("SetSettings did not advance the revision")
	} else {
		rev = next
	}

	if err := s.SetDiffFont("Menlo", 12); err != nil {
		t.Fatalf("set diff font: %v", err)
	}
	if next := s.SettingsRev(); next == rev {
		t.Fatal("SetDiffFont did not advance the revision")
	} else {
		rev = next
	}

	if err := s.SetDiffTabWidth(4); err != nil {
		t.Fatalf("set diff tab width: %v", err)
	}
	if next := s.SettingsRev(); next == rev {
		t.Fatal("SetDiffTabWidth did not advance the revision")
	} else {
		rev = next
	}

	// The revision is strictly monotonic: it never falls back, so a cache
	// keyed on it cannot mistake older settings for newer ones.
	if rev <= 0 {
		t.Fatalf("revision after the mutations is %d, want it above zero", rev)
	}
}

// Writes outside the settings save through the same file but never advance
// the settings revision: a repository added, touched or removed, the tab
// session and the appearance are none of them a settings change.
func TestSettingsRevUnaffectedByOtherWrites(t *testing.T) {
	s := openRevStore(t)
	rev := s.SettingsRev()

	added, err := s.Add(Repo{Kind: Local, Path: "/nonexistent/alpha", Name: "alpha"})
	if err != nil {
		t.Fatalf("add alpha: %v", err)
	}
	if err := s.Touch(added.ID); err != nil {
		t.Fatalf("touch alpha: %v", err)
	}
	if err := s.SetTabSession([]string{added.ID}, added.ID, true); err != nil {
		t.Fatalf("set tab session: %v", err)
	}
	if err := s.SetAppearance("dark"); err != nil {
		t.Fatalf("set appearance: %v", err)
	}
	if err := s.Remove(added.ID); err != nil {
		t.Fatalf("remove alpha: %v", err)
	}

	if got := s.SettingsRev(); got != rev {
		t.Fatalf("writes outside the settings advanced the revision from %d to %d", rev, got)
	}
}

// A settings save that fails advances the revision all the same: the memory
// copy rolls back, but a caching reader must treat its copy as stale either
// way, exactly as the repository list's revision does.
func TestSettingsRevAdvancesOnFailedSave(t *testing.T) {
	s := openRevStore(t)

	// A file where the store's parent directory must be fails every write.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	s.path = filepath.Join(blocker, "repositories.json")

	rev := s.SettingsRev()
	prefs := s.Settings()
	prefs.Commands = append(prefs.Commands, CustomCommand{Name: "one", Command: "status", Target: "repository"})
	if err := s.SetSettings(prefs); err == nil {
		t.Fatal("SetSettings into an unwritable store succeeded, want an error")
	}
	if got := s.SettingsRev(); got == rev {
		t.Fatal("a failed settings save did not advance the revision")
	}
	if len(s.Settings().Commands) != 0 {
		t.Fatalf("the rolled-back save left %d command(s) in memory, want none", len(s.Settings().Commands))
	}
}

// The revision is runtime-only: a store read back from disk starts at zero
// again, whatever the settings the file holds.
func TestSettingsRevStartsAtZeroOnOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "repositories.json")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	prefs := s.Settings()
	prefs.Commands = append(prefs.Commands, CustomCommand{Name: "one", Command: "status", Target: "repository"})
	if err := s.SetSettings(prefs); err != nil {
		t.Fatalf("set settings: %v", err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if got := again.SettingsRev(); got != 0 {
		t.Fatalf("a freshly opened store starts at revision %d, want 0", got)
	}
	if len(again.Settings().Commands) != 1 {
		t.Fatalf("the reopened store lost its command: %+v", again.Settings().Commands)
	}
}
