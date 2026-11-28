package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Re-adding a repository the list already holds must not lose the display
// name the user chose in Rename: adding it again with the folder's name
// keeps the rename, and the entry's identity still updates.
func TestRepoListFixReaddingKeepsRenamedName(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(Repo{Kind: Local, Path: "/work/app"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Rename(r.ID, "My Project"); err != nil {
		t.Fatalf("rename: %v", err)
	}

	again, err := s.Add(Repo{Kind: Local, Path: "/work/app", Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != r.ID {
		t.Fatalf("re-add made a new entry: %+v", again)
	}
	if got := s.Repos(); len(got) != 1 {
		t.Fatalf("re-add duplicated the entry: %+v", got)
	}
	if again.Name != "My Project" {
		t.Fatalf("display name after re-adding = %q, want the rename %q kept", again.Name, "My Project")
	}
}

// An SSH repository added again with a different identity file keeps the
// renamed display name while the new identity replaces the old one.
func TestRepoListFixReaddingSSHKeepsNameUpdatesIdentity(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(Repo{Kind: SSH, Host: "box", User: "me", Path: "/srv/app", Identity: "/keys/old"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Rename(r.ID, "Server Box"); err != nil {
		t.Fatalf("rename: %v", err)
	}

	again, err := s.Add(Repo{Kind: SSH, Host: "box", User: "me", Path: "/srv/app", Identity: "/keys/new", Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != r.ID {
		t.Fatalf("re-add made a new entry: %+v", again)
	}
	if again.Identity != "/keys/new" {
		t.Fatalf("identity after re-adding = %q, want the new %q", again.Identity, "/keys/new")
	}
	if again.Name != "Server Box" {
		t.Fatalf("display name after re-adding = %q, want the rename %q kept", again.Name, "Server Box")
	}
}

// A renamed SSH entry keeps the rename even when the re-add carries a name
// the user typed into the dialog rather than the folder-derived default:
// the typed name describes the add, never the repository the user already
// named.
func TestRepoListFixReaddingRenamedSSHKeepsRenameOverTypedName(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(Repo{Kind: SSH, Host: "box", User: "me", Path: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Rename(r.ID, "Server Box"); err != nil {
		t.Fatalf("rename: %v", err)
	}

	again, err := s.Add(Repo{Kind: SSH, Host: "box", User: "me", Path: "/srv/app", Name: "Typed Name"})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != r.ID {
		t.Fatalf("re-add made a new entry: %+v", again)
	}
	if again.Name != "Server Box" {
		t.Fatalf("display name after re-adding with a typed name = %q, want the rename %q kept", again.Name, "Server Box")
	}
}

// An entry still showing the folder-derived default name takes the name the
// re-add carries: it was never the user's choice, so the typed name is the
// better one.
func TestRepoListFixReaddingDefaultNameTakesTypedName(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(Repo{Kind: SSH, Host: "box", User: "me", Path: "/srv/app"})
	if err != nil {
		t.Fatal(err)
	}

	again, err := s.Add(Repo{Kind: SSH, Host: "box", User: "me", Path: "/srv/app", Name: "Typed Name"})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != r.ID {
		t.Fatalf("re-add made a new entry: %+v", again)
	}
	if again.Name != "Typed Name" {
		t.Fatalf("display name after re-adding with a typed name = %q, want the typed %q", again.Name, "Typed Name")
	}
}

// A store file that is not valid JSON is moved aside into a timestamped
// backup instead of silently dropping the user's data: opening starts an
// empty list at the original path, the backup holds the corrupt bytes
// exactly, and saving writes the original path again. This holds for
// syntactically broken JSON, wrong-typed JSON and an empty file alike.
func TestRepoListFixCorruptFileBackedUp(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content []byte
	}{
		{"not json", []byte("this is not json at all\n")},
		{"wrong type", []byte(`{"repos": 5}`)},
		{"empty file", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "repositories.json")
			if err := os.WriteFile(path, tc.content, 0o600); err != nil {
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
			if ce.Backup == "" {
				t.Fatalf("corrupt file was not backed up: %v", err)
			}
			if s == nil {
				t.Fatal("no store returned for a backed-up corrupt file")
			}
			if s.Path() != path {
				t.Fatalf("store path = %q, want the original %q", s.Path(), path)
			}
			if got := s.Repos(); len(got) != 0 {
				t.Fatalf("corrupt store opened with %d entries, want empty", len(got))
			}

			// The backup holds the corrupt bytes exactly as they were.
			backed, err := os.ReadFile(ce.Backup)
			if err != nil {
				t.Fatalf("read backup: %v", err)
			}
			if string(backed) != string(tc.content) {
				t.Fatalf("backup content = %q, want the corrupt bytes %q", backed, tc.content)
			}
			if filepath.Dir(ce.Backup) != filepath.Dir(path) {
				t.Fatalf("backup %q is not next to the store file", ce.Backup)
			}
			if base := filepath.Base(ce.Backup); !strings.HasPrefix(base, "repositories.json.corrupt-") {
				t.Fatalf("backup name %q does not start with repositories.json.corrupt-", base)
			}
			// The original path is free again: the corrupt file moved away.
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("original path still holds the corrupt file: %v", err)
			}

			// Saving works at the original path: a repository added now is
			// read back by a fresh open.
			added, err := s.Add(Repo{Kind: Local, Path: "/work/app"})
			if err != nil {
				t.Fatalf("add after opening a corrupt store: %v", err)
			}
			again, err := Open(path)
			if err != nil {
				t.Fatalf("reopen after saving: %v", err)
			}
			if got, ok := again.Get(added.ID); !ok || got.Path != "/work/app" {
				t.Fatalf("saved repository missing after reopen: %+v found %v", got, ok)
			}
		})
	}
}

// When a backup of the same second already exists, the corrupt file moves
// to the first free suffix instead of overwriting it, and the earlier
// backup keeps its exact bytes. The name carries the local time — here a
// fixed zone away from UTC proves the digits are not UTC's.
func TestRepoListFixCorruptBackupNameCollision(t *testing.T) {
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

	s, err := Open(path)
	if err == nil {
		t.Fatal("opening a corrupt store reported no error")
	}
	var ce *CorruptError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a CorruptError", err)
	}
	want := first + "-2"
	if ce.Backup != want {
		t.Fatalf("backup = %q, want the free suffix %q", ce.Backup, want)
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
}

// When even looking at the backup name fails — here because the name it
// would carry is longer than a file name may be — the open must not keep
// trying further names forever: it falls back to the in-memory list as a
// failed move does, and the corrupt file stays untouched.
func TestRepoListFixCorruptBackupNameTooLongOpensInMemory(t *testing.T) {
	dir := t.TempDir()
	// The longest valid file name here is 255 bytes; the corrupt file's own
	// name fits, but appending the backup suffix overflows it, so looking up
	// the backup name fails with something other than "not there".
	name := strings.Repeat("x", 240)
	path := filepath.Join(dir, name)
	corrupt := []byte("not json\n")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatalf("seed corrupt file: %v — the name already overflows", err)
	}

	s, err := Open(path)
	if err == nil {
		t.Fatal("opening a corrupt store reported no error")
	}
	var ce *CorruptError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a CorruptError", err)
	}
	if ce.Backup != "" {
		t.Fatalf("backup path = %q, want empty when even the lookup fails", ce.Backup)
	}
	if s == nil {
		t.Fatal("no store returned")
	}
	if s.Path() != "" {
		t.Fatalf("store path = %q, want an in-memory store without a path", s.Path())
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read corrupt file: %v", err)
	}
	if string(after) != string(corrupt) {
		t.Fatalf("corrupt file changed: %q", after)
	}
}

// When the corrupt file cannot be moved aside — its folder is not writable —
// the store opens in memory without a path, so nothing it is told can
// overwrite the corrupt file, and the corrupt bytes stay exactly where they
// are for the user to rescue.
func TestRepoListFixCorruptRenameFailureOpensInMemory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses directory permission bits")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "repositories.json")
	corrupt := []byte("not json\n")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	s, err := Open(path)
	if err == nil {
		t.Fatal("opening a corrupt store reported no error")
	}
	var ce *CorruptError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a CorruptError", err)
	}
	if ce.Backup != "" {
		t.Fatalf("backup path = %q in a read-only folder, want empty", ce.Backup)
	}
	if s == nil {
		t.Fatal("no store returned")
	}
	if s.Path() != "" {
		t.Fatalf("store path = %q, want an in-memory store without a path", s.Path())
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read corrupt file: %v", err)
	}
	if string(after) != string(corrupt) {
		t.Fatalf("corrupt file changed: %q", after)
	}
}
