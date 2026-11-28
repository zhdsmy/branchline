package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// When both the plain backup name and its -2 suffix are taken, the corrupt
// file moves to the first free suffix -3 instead of overwriting either:
// the name the backup takes is never one a file already answers, whatever
// put it there. Both earlier backups keep their exact bytes.
func TestRepoListFixCorruptBackupChainedCollision(t *testing.T) {
	zone := time.FixedZone("test zone", 7*60*60)
	stamp := time.Date(2026, 1, 2, 15, 4, 5, 0, zone)
	prev := timeNow
	timeNow = func() time.Time { return stamp }
	t.Cleanup(func() { timeNow = prev })

	dir := t.TempDir()
	path := filepath.Join(dir, "repositories.json")
	corrupt := []byte("not json\n")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(dir, "repositories.json.corrupt-20260102-150405")
	if err := os.WriteFile(first, []byte("earlier backup\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := first + "-2"
	if err := os.WriteFile(second, []byte("even earlier backup\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err == nil {
		t.Fatal("opening a corrupt store reported no error")
	}
	var ce *CorruptError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a CorruptError", err)
	}
	want := first + "-3"
	if ce.Backup != want {
		t.Fatalf("backup = %q, want the first free suffix %q", ce.Backup, want)
	}
	if s == nil || s.Path() != path {
		t.Fatalf("store = %+v, want an empty list at the original path", s)
	}

	backed, err := os.ReadFile(want)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backed) != string(corrupt) {
		t.Fatalf("backup content = %q, want the corrupt bytes %q", backed, corrupt)
	}
	earlier, err := os.ReadFile(first)
	if err != nil {
		t.Fatalf("read earlier backup: %v", err)
	}
	if string(earlier) != "earlier backup\n" {
		t.Fatalf("earlier backup overwritten: %q", earlier)
	}
	evenEarlier, err := os.ReadFile(second)
	if err != nil {
		t.Fatalf("read even earlier backup: %v", err)
	}
	if string(evenEarlier) != "even earlier backup\n" {
		t.Fatalf("even earlier backup overwritten: %q", evenEarlier)
	}
}
