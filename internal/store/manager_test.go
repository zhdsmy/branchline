package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWelcomedAndDeleted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repos.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Welcomed() {
		t.Fatal("a new store was welcomed")
	}
	if err := s.SetWelcomed(); err != nil {
		t.Fatal(err)
	}
	n, err := s.AddMany([]string{"/src/a", "/src/b/", "/src/a"})
	if err != nil || n != 2 {
		t.Fatalf("added %d %v", n, err)
	}
	if n, _ := s.AddMany([]string{"/src/b"}); n != 0 {
		t.Fatalf("added a known path again: %d", n)
	}
	var b Repo
	for _, r := range s.Repos() {
		if r.Path == "/src/b" {
			b = r
		}
	}
	if b.ID == "" || b.Name != "b" {
		t.Fatalf("repos %+v", s.Repos())
	}
	if err := s.RemoveDeleted(b.ID); err != nil {
		t.Fatal(err)
	}
	again, _ := Open(path)
	if !again.Welcomed() || len(again.Repos()) != 1 || len(again.Deleted()) != 1 || again.Deleted()[0] != "/src/b" {
		t.Fatalf("reopened: welcomed %v repos %+v deleted %q", again.Welcomed(), again.Repos(), again.Deleted())
	}
	if n, _ := again.AddMany([]string{"/src/b"}); n != 1 || len(again.Deleted()) != 0 {
		t.Fatalf("adding a deleted path back: %d, deleted %q", n, again.Deleted())
	}
	_ = again.RemoveDeleted(again.Repos()[0].ID)
	if err := again.ResetDeleted(); err != nil || len(again.Deleted()) != 0 {
		t.Fatalf("reset: %q %v", again.Deleted(), err)
	}
}

func TestRemoveDeletedRollbackAndRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repos.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Add(Repo{Kind: Local, Path: "/src/a", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Add(Repo{Kind: Local, Path: "/src/b", Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTabSession([]string{a.ID, b.ID}, a.ID, true); err != nil {
		t.Fatal(err)
	}

	// Block saving so RemoveDeleted fails atomically under one lock.
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDeleted(a.ID); err == nil {
		t.Fatal("RemoveDeleted succeeded while save was blocked")
	}
	if got := s.Deleted(); len(got) != 0 {
		t.Fatalf("failed RemoveDeleted left Deleted in memory: %v", got)
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		t.Fatal(err)
	}
	// An unrelated save after the failed RemoveDeleted must not persist "/src/a" in Deleted.
	if err := s.SetAppearance("light"); err != nil {
		t.Fatal(err)
	}
	disk, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(disk.Deleted()) != 0 || len(disk.Repos()) != 2 {
		t.Fatalf("disk after unrelated save: deleted=%v repos=%+v", disk.Deleted(), disk.Repos())
	}
	if active, set := disk.ActiveTab(); active != a.ID || !set || !reflect.DeepEqual(disk.OpenTabs(), []string{a.ID, b.ID}) {
		t.Fatalf("session after failed RemoveDeleted: active=%q set=%v open=%v", active, set, disk.OpenTabs())
	}

	// Retrying RemoveDeleted now removes the repo, updates session, and records Deleted in one save.
	if err := s.RemoveDeleted(a.ID); err != nil {
		t.Fatal(err)
	}
	disk, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(disk.Deleted(), []string{"/src/a"}) || len(disk.Repos()) != 1 || disk.Repos()[0].ID != b.ID {
		t.Fatalf("disk after retry: deleted=%v repos=%+v", disk.Deleted(), disk.Repos())
	}
	if active, set := disk.ActiveTab(); active != "" || !set || !reflect.DeepEqual(disk.OpenTabs(), []string{b.ID}) {
		t.Fatalf("session after retry: active=%q set=%v open=%v", active, set, disk.OpenTabs())
	}
}

func TestStoreAddReposKindsAndFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repos.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.AddRepos([]Repo{
		{Kind: SSH, Host: "git.example.com", User: "alice", Port: 2222, Identity: "~/.ssh/id_test", Path: "/srv/alpha", Name: "alpha"},
		{Kind: SSH, Host: "git.example.com", User: "alice", Port: 2222, Identity: "~/.ssh/id_test", Path: "/srv/beta", Name: ""},
		{Kind: Local, Path: "/src/local", Name: "mine"},
	})
	if err != nil || n != 3 {
		t.Fatalf("added %d %v, want 3", n, err)
	}
	repos := s.Repos()
	if len(repos) != 3 {
		t.Fatalf("repos %+v", repos)
	}
	var alpha, beta, local Repo
	for _, r := range repos {
		switch r.Path {
		case "/srv/alpha":
			alpha = r
		case "/srv/beta":
			beta = r
		default:
			local = r
		}
	}
	if alpha.Kind != SSH || alpha.Host != "git.example.com" || alpha.User != "alice" || alpha.Port != 2222 || alpha.Identity != "~/.ssh/id_test" {
		t.Fatalf("SSH fields did not survive: %+v", alpha)
	}
	if alpha.Name != "alpha" || local.Name != "mine" {
		t.Fatalf("given names did not survive: %+v %+v", alpha, local)
	}
	if beta.Name != "beta" {
		t.Fatalf("empty name did not default to the folder's: %+v", beta)
	}
	for _, r := range repos {
		if r.ID == "" {
			t.Fatalf("repository without an ID: %+v", r)
		}
		if !r.Opened.IsZero() {
			t.Fatalf("AddRepos marked %+v opened", r)
		}
	}
	// The batch survives the restart: everything was written in one save.
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(again.Repos()) != 3 {
		t.Fatalf("reopened store holds %+v", again.Repos())
	}
}

func TestStoreAddReposSkipsDuplicates(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "repos.json"))
	if err != nil {
		t.Fatal(err)
	}
	ssh := Repo{Kind: SSH, Host: "git.example.com", User: "alice", Port: 2222, Path: "/srv/alpha", Name: "alpha"}
	if _, err := s.Add(ssh); err != nil {
		t.Fatal(err)
	}
	n, err := s.AddRepos([]Repo{
		// The repository already in the list: same kind, host, user, port and path.
		{Kind: SSH, Host: "git.example.com", User: "alice", Port: 2222, Path: "/srv/alpha", Name: "alpha"},
		// A repeat inside the batch itself.
		{Kind: Local, Path: "/src/b", Name: "b"},
		{Kind: Local, Path: "/src/b", Name: "b"},
		// The same path on another port or for another user is not the same repository.
		{Kind: SSH, Host: "git.example.com", User: "alice", Port: 22, Path: "/srv/alpha", Name: "alpha"},
		{Kind: SSH, Host: "git.example.com", User: "bob", Port: 2222, Path: "/srv/alpha", Name: "alpha"},
	})
	if err != nil || n != 3 {
		t.Fatalf("added %d %v, want 3", n, err)
	}
	if got := len(s.Repos()); got != 4 {
		t.Fatalf("repos after the batch %+v", s.Repos())
	}
}

func TestStoreAddReposRescuesDeletedAndRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repos.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.Add(Repo{Kind: Local, Path: "/src/a", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveDeleted(r.ID); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.Deleted(), []string{"/src/a"}) {
		t.Fatalf("deleted %q", s.Deleted())
	}
	// Adding the path back through AddRepos takes it out of Deleted, as
	// AddMany always did.
	n, err := s.AddRepos([]Repo{{Kind: Local, Path: "/src/a", Name: "a"}})
	if err != nil || n != 1 {
		t.Fatalf("added %d %v, want 1", n, err)
	}
	if len(s.Deleted()) != 0 {
		t.Fatalf("AddRepos left Deleted %q", s.Deleted())
	}

	// A failed save rolls the whole batch back: nothing is in memory or on
	// disk, and the failed call adds nothing.
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	n, err = s.AddRepos([]Repo{{Kind: Local, Path: "/src/c", Name: "c"}, {Kind: SSH, Host: "h", Path: "/srv/c", Name: "c"}})
	if err == nil {
		t.Fatal("AddRepos succeeded while save was blocked")
	}
	if n != 0 {
		t.Fatalf("failed AddRepos reported %d added", n)
	}
	if got := len(s.Repos()); got != 1 {
		t.Fatalf("failed AddRepos left %+v in memory", s.Repos())
	}
	if err := os.Remove(path + ".tmp"); err != nil {
		t.Fatal(err)
	}
	disk, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(disk.Repos()); got != 1 {
		t.Fatalf("disk after the rolled-back batch holds %+v", disk.Repos())
	}
}

// AddRepos advances the repository revision exactly as every save does, so
// the switcher's cache notices the batch.
func TestStoreAddReposAdvancesRevision(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "repos.json"))
	if err != nil {
		t.Fatal(err)
	}
	rev := s.ReposRev()
	n, err := s.AddRepos(nil)
	if err != nil || n != 0 {
		t.Fatalf("empty batch added %d %v", n, err)
	}
	if got := s.ReposRev(); got != rev {
		t.Fatalf("an empty batch moved the revision from %d to %d", rev, got)
	}
	if _, err := s.AddRepos([]Repo{{Kind: Local, Path: "/src/a", Name: "a"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.ReposRev(); got == rev {
		t.Fatal("AddRepos did not advance the revision")
	}
}

// AddMany keeps its own contract on top of AddRepos: the paths are cleaned,
// named after their folder, skipped when known, and never marked opened.
func TestStoreAddReposAddManyUnchanged(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "repos.json"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.AddMany([]string{"/src/a", "/src/b/", "/src/a"})
	if err != nil || n != 2 {
		t.Fatalf("added %d %v, want 2", n, err)
	}
	for _, r := range s.Repos() {
		if r.Kind != Local || r.Path != filepath.Clean(r.Path) {
			t.Fatalf("AddMany kept an unclean path: %+v", r)
		}
		if r.Name == "" || !r.Opened.IsZero() {
			t.Fatalf("AddMany produced %+v", r)
		}
	}
	if n, _ := s.AddMany([]string{"/src/b"}); n != 0 {
		t.Fatalf("AddMany added a known path again: %d", n)
	}
}
