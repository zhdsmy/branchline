package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The pinned and hidden references of one repository live in its settings
// by their full reference names: writing them through UpdateLocal and
// reopening the store reads the same lists back.
func TestRepoSettingsPinnedHiddenRefsRoundTrip(t *testing.T) {
	file := filepath.Join(t.TempDir(), "repos.json")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := s.Add(Repo{Kind: Local, Path: "/work/roundtrip"})
	if err != nil {
		t.Fatal(err)
	}
	local := repo.Local
	local.PinnedRefs = []string{"refs/heads/release/x", "refs/tags/v1"}
	local.HiddenRefs = []string{"refs/heads/old"}
	if err := s.UpdateLocal(repo.ID, local); err != nil {
		t.Fatalf("update local settings: %v", err)
	}

	again, err := Open(file)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	got, ok := again.Get(repo.ID)
	if !ok {
		t.Fatal("repository missing after reopening the store")
	}
	if !slices.Equal(got.Local.PinnedRefs, []string{"refs/heads/release/x", "refs/tags/v1"}) {
		t.Fatalf("PinnedRefs after reopening = %q, want refs/heads/release/x, refs/tags/v1", got.Local.PinnedRefs)
	}
	if !slices.Equal(got.Local.HiddenRefs, []string{"refs/heads/old"}) {
		t.Fatalf("HiddenRefs after reopening = %q, want refs/heads/old", got.Local.HiddenRefs)
	}
}

// A repository without pinned or hidden references writes exactly the
// settings file it always did: neither key appears in the JSON.
func TestRepoSettingsPinnedHiddenOmittedWhenEmpty(t *testing.T) {
	file := filepath.Join(t.TempDir(), "repos.json")
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := s.Add(Repo{Kind: Local, Path: "/work/plain"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateLocal(repo.ID, repo.Local); err != nil {
		t.Fatalf("update local settings: %v", err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read store file: %v", err)
	}
	for _, key := range []string{"pinnedRefs", "hiddenRefs"} {
		if strings.Contains(string(b), key) {
			t.Fatalf("store file holds %q for an empty list:\n%s", key, b)
		}
	}
}

// A settings file written before the fields existed — or one holding them —
// reads into the struct exactly as written, and a store that never saved
// them answers nil slices.
func TestRepoSettingsPinnedHiddenJSONShape(t *testing.T) {
	var legacy RepoSettings
	if err := json.Unmarshal([]byte(`{"sidebarClosed":["branches:feature"]}`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy settings: %v", err)
	}
	if legacy.PinnedRefs != nil || legacy.HiddenRefs != nil {
		t.Fatalf("legacy settings read pinned %q hidden %q, want both nil", legacy.PinnedRefs, legacy.HiddenRefs)
	}

	var filled RepoSettings
	if err := json.Unmarshal([]byte(`{"pinnedRefs":["refs/heads/a"],"hiddenRefs":["refs/tags/t1"]}`), &filled); err != nil {
		t.Fatalf("unmarshal filled settings: %v", err)
	}
	if !slices.Equal(filled.PinnedRefs, []string{"refs/heads/a"}) {
		t.Fatalf("PinnedRefs = %q, want refs/heads/a", filled.PinnedRefs)
	}
	if !slices.Equal(filled.HiddenRefs, []string{"refs/tags/t1"}) {
		t.Fatalf("HiddenRefs = %q, want refs/tags/t1", filled.HiddenRefs)
	}
	out, err := json.Marshal(RepoSettings{})
	if err != nil {
		t.Fatalf("marshal empty settings: %v", err)
	}
	if strings.Contains(string(out), "pinnedRefs") || strings.Contains(string(out), "hiddenRefs") {
		t.Fatalf("empty settings marshal to %s, want neither key", out)
	}
}
