package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// Snapshots crossing the store boundary own their PinnedRefs and HiddenRefs
// slices: mutating elements on a repo returned by Get, Repos, Add, or
// CloneRepo, or mutating the caller's slices after UpdateLocal, never changes
// the stored settings.
func TestRepoSettingsPinnedHiddenClonedAcrossBoundary(t *testing.T) {
	s, err := Open("")
	if err != nil {
		t.Fatal(err)
	}
	input := Repo{
		Kind: Local,
		Path: "/work/clone-boundary",
		Local: RepoSettings{
			PinnedRefs: []string{"refs/heads/release/x"},
			HiddenRefs: []string{"refs/heads/old"},
		},
	}
	added, err := s.Add(input)
	if err != nil {
		t.Fatal(err)
	}
	input.Local.PinnedRefs[0] = "mutated-input"
	input.Local.HiddenRefs[0] = "mutated-input"
	added.Local.PinnedRefs[0] = "mutated-added"
	added.Local.HiddenRefs[0] = "mutated-added"

	got, ok := s.Get(added.ID)
	if !ok {
		t.Fatal("repository missing from store")
	}
	if !slices.Equal(got.Local.PinnedRefs, []string{"refs/heads/release/x"}) {
		t.Fatalf("PinnedRefs mutated through Add: %q", got.Local.PinnedRefs)
	}
	if !slices.Equal(got.Local.HiddenRefs, []string{"refs/heads/old"}) {
		t.Fatalf("HiddenRefs mutated through Add: %q", got.Local.HiddenRefs)
	}

	got.Local.PinnedRefs[0] = "mutated-get"
	got.Local.HiddenRefs[0] = "mutated-get"
	listed := s.Repos()
	listed[0].Local.PinnedRefs[0] = "mutated-list"
	listed[0].Local.HiddenRefs[0] = "mutated-list"
	cloned := CloneRepo(got)
	cloned.Local.PinnedRefs[0] = "mutated-clone"
	cloned.Local.HiddenRefs[0] = "mutated-clone"

	again, ok := s.Get(added.ID)
	if !ok {
		t.Fatal("repository missing after reads")
	}
	if !slices.Equal(again.Local.PinnedRefs, []string{"refs/heads/release/x"}) {
		t.Fatalf("PinnedRefs mutated through Get/Repos: %q", again.Local.PinnedRefs)
	}
	if !slices.Equal(again.Local.HiddenRefs, []string{"refs/heads/old"}) {
		t.Fatalf("HiddenRefs mutated through Get/Repos: %q", again.Local.HiddenRefs)
	}

	updated := RepoSettings{
		PinnedRefs: []string{"refs/tags/v1"},
		HiddenRefs: []string{"refs/tags/v0"},
	}
	if err := s.UpdateLocal(added.ID, updated); err != nil {
		t.Fatalf("UpdateLocal: %v", err)
	}
	updated.PinnedRefs[0] = "mutated-after-update"
	updated.HiddenRefs[0] = "mutated-after-update"

	final, ok := s.Get(added.ID)
	if !ok {
		t.Fatal("repository missing after UpdateLocal")
	}
	if !slices.Equal(final.Local.PinnedRefs, []string{"refs/tags/v1"}) {
		t.Fatalf("PinnedRefs mutated after UpdateLocal: %q", final.Local.PinnedRefs)
	}
	if !slices.Equal(final.Local.HiddenRefs, []string{"refs/tags/v0"}) {
		t.Fatalf("HiddenRefs mutated after UpdateLocal: %q", final.Local.HiddenRefs)
	}
}

// cloneRepoSettings must clone every slice, map, and pointer field on
// RepoSettings (including inside nested structs) so no newly added collection
// or pointer field silently shares backing storage across store snapshots.
func TestRepoSettingsPinnedHiddenCloneCoversAllReferenceFields(t *testing.T) {
	var populate func(v reflect.Value)
	populate = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if v.Field(i).CanSet() {
					populate(v.Field(i))
				}
			}
		case reflect.Slice:
			s := reflect.MakeSlice(v.Type(), 1, 1)
			populate(s.Index(0))
			v.Set(s)
		case reflect.Map:
			m := reflect.MakeMapWithSize(v.Type(), 1)
			k := reflect.New(v.Type().Key()).Elem()
			populate(k)
			val := reflect.New(v.Type().Elem()).Elem()
			populate(val)
			m.SetMapIndex(k, val)
			v.Set(m)
		case reflect.Pointer:
			p := reflect.New(v.Type().Elem())
			populate(p.Elem())
			v.Set(p)
		case reflect.String:
			v.SetString("sample")
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Int:
			v.SetInt(7)
		case reflect.Float32:
			v.SetFloat(12.5)
		}
	}

	var src RepoSettings
	populate(reflect.ValueOf(&src).Elem())
	dst := cloneRepoSettings(src)

	if !reflect.DeepEqual(dst, src) {
		t.Fatalf("cloneRepoSettings altered values:\ngot:  %+v\nwant: %+v", dst, src)
	}

	var checkDisjoint func(path string, a, b reflect.Value)
	checkDisjoint = func(path string, a, b reflect.Value) {
		switch a.Kind() {
		case reflect.Struct:
			ty := a.Type()
			for i := 0; i < a.NumField(); i++ {
				f := ty.Field(i)
				if !f.IsExported() {
					continue
				}
				checkDisjoint(path+"."+f.Name, a.Field(i), b.Field(i))
			}
		case reflect.Slice:
			if a.Len() == 0 {
				t.Fatalf("%s was not populated", path)
			}
			if a.Pointer() == b.Pointer() {
				t.Errorf("%s shares backing array after cloneRepoSettings", path)
			}
			for i := 0; i < a.Len(); i++ {
				checkDisjoint(path+"[0]", a.Index(i), b.Index(i))
			}
		case reflect.Map:
			if a.Len() == 0 {
				t.Fatalf("%s was not populated", path)
			}
			if a.Pointer() == b.Pointer() {
				t.Errorf("%s shares map header after cloneRepoSettings", path)
			}
		case reflect.Pointer:
			if a.IsNil() {
				t.Fatalf("%s was not populated", path)
			}
			if a.Pointer() == b.Pointer() {
				t.Errorf("%s shares pointer target after cloneRepoSettings", path)
			}
			checkDisjoint("*"+path, a.Elem(), b.Elem())
		}
	}
	checkDisjoint("RepoSettings", reflect.ValueOf(src), reflect.ValueOf(dst))
}
