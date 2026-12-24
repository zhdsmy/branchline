package store

import (
	"os"
	"path/filepath"
	"testing"
)

// awaitsFetch reads the mark of the entry at path from the store and from
// the file the store wrote.
func awaitsFetch(t *testing.T, s *Store, path string) bool {
	t.Helper()
	disk, err := Open(s.path)
	if err != nil {
		t.Fatal(err)
	}
	var marks []bool
	for _, from := range []*Store{s, disk} {
		for _, r := range from.Repos() {
			if r.Path == path {
				marks = append(marks, r.Local.AwaitFetch)
			}
		}
	}
	if len(marks) != 2 || marks[0] != marks[1] {
		t.Fatalf("%s awaits a fetch in the store and in its file: %v, want one same answer from each", path, marks)
	}
	return marks[0]
}

// Every way into the list makes the repository wait for the user's first
// fetch, whatever the caller says about it. The wait ends for good with that
// fetch: adding the repository again does not start another one, forgetting
// it first does.
func TestNewRepositoriesAwaitTheUsersFetch(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "store.json"))
	if err != nil {
		t.Fatal(err)
	}
	added, err := s.Add(Repo{Kind: Local, Path: "/src/added"})
	if err != nil {
		t.Fatal(err)
	}
	if !added.Local.AwaitFetch {
		t.Error("Add answers an entry that does not wait")
	}
	if _, err := s.AddRepos([]Repo{{Kind: SSH, Host: "h", Path: "/srv/scanned"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMany([]string{"/src/scanned"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/src/added", "/srv/scanned", "/src/scanned"} {
		if !awaitsFetch(t, s, path) {
			t.Errorf("%s does not wait for the user's fetch", path)
		}
	}

	if err := s.MarkFetched(added.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Repo{Kind: Local, Path: "/src/added"}); err != nil {
		t.Fatal(err)
	}
	if awaitsFetch(t, s, "/src/added") {
		t.Error("the repository still waits after the user's fetch")
	}
	if !awaitsFetch(t, s, "/src/scanned") {
		t.Error("a fetch in one repository ended the wait of another")
	}

	if err := s.Remove(added.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(Repo{Kind: Local, Path: "/src/added"}); err != nil {
		t.Fatal(err)
	}
	if !awaitsFetch(t, s, "/src/added") {
		t.Error("a repository forgotten and added again does not wait")
	}
	if err := s.MarkFetched("no such id"); err != nil {
		t.Errorf("a repository not in the list: %v", err)
	}
}

// A list an earlier version wrote has no mark. The automatic fetch has run
// in its repositories already and goes on.
func TestRepositoriesOfEarlierVersionsDoNotAwaitAFetch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.json")
	if err := os.WriteFile(path, []byte(`{"repos": [{"id": "1", "name": "old", "kind": "local", "path": "/src/old", "opened": "2026-01-01T00:00:00Z"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if awaitsFetch(t, s, "/src/old") {
		t.Error("a repository of an earlier version waits for a fetch")
	}
}

// A mark that could not be saved is not taken either: the next start would
// read the old one.
func TestMarkFetchedFailedSaveRollsBack(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "store.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(Repo{Kind: Local, Path: "/src/added"})
	if err != nil {
		t.Fatal(err)
	}
	unblock := blockSnapshotSave(t, s)
	if err := s.MarkFetched(r.ID); err == nil {
		t.Fatal("expected a failed save")
	}
	if !awaitsFetch(t, s, "/src/added") {
		t.Error("the failed save ended the wait")
	}
	unblock()
	if err := s.MarkFetched(r.ID); err != nil {
		t.Fatal(err)
	}
	if awaitsFetch(t, s, "/src/added") {
		t.Error("the retry did not end the wait")
	}
}
