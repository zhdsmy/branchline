package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// unsetLookupEnv returns a lookupEnv in which BRANCHLINE_DATA_DIR is unset.
func unsetLookupEnv(string) (string, bool) { return "", false }

// fixedLookupEnv returns a lookupEnv in which BRANCHLINE_DATA_DIR is set to value.
func fixedLookupEnv(value string) func(string) (string, bool) {
	return func(string) (string, bool) { return value, true }
}

// spyDefaultDir records whether it was called and returns dir.
func spyDefaultDir(dir string) (func() (string, error), *bool) {
	called := new(bool)
	return func() (string, error) {
		*called = true
		return dir, nil
	}, called
}

// assertEmptyDir fails the test if dir cannot be read or contains any entries.
func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("%s is not empty: %v", dir, names)
	}
}

// TestDataDirIsolatesStoreFromDefaultDir proves end to end that with
// BRANCHLINE_DATA_DIR set, repositories added through the app persist into
// repositories.json inside the override directory while the fake production
// directory stays completely empty and the default directory resolver is never
// called. It also covers the invalid-override and unset fallbacks.
func TestDataDirIsolatesStoreFromDefaultDir(t *testing.T) {
	repo := newGitRepo(t, "isolated-repo")
	repo.CommitFile("hello.txt", "hello\n", "initial commit")

	setup := func(t *testing.T) (fakeProdDir, overrideDir string) {
		t.Helper()
		root := t.TempDir()
		fakeProdDir = filepath.Join(root, "prod")
		if err := os.MkdirAll(fakeProdDir, 0o755); err != nil {
			t.Fatalf("mkdir fake prod dir: %v", err)
		}
		overrideDir = filepath.Join(root, "smoke", "appdata")
		return fakeProdDir, overrideDir
	}

	t.Run("override persists into isolated directory only", func(t *testing.T) {
		fakeProdDir, overrideDir := setup(t)
		t.Setenv(store.EnvDataDir, overrideDir)

		defaultDir, called := spyDefaultDir(fakeProdDir)
		s, err := store.OpenUser(os.LookupEnv, defaultDir)
		if err != nil {
			t.Fatalf("store.OpenUser: %v", err)
		}
		if *called {
			t.Fatal("default directory resolver must not be called when BRANCHLINE_DATA_DIR is set")
		}
		wantPath := filepath.Join(overrideDir, "repositories.json")
		if s.Path() != wantPath {
			t.Fatalf("store path = %q, want %q", s.Path(), wantPath)
		}

		a := newApp(s)
		a.spawnFn = func(fn func()) {} // avoid background git loads; persistence is synchronous
		saved, err := s.Add(repo.StoreRepo())
		if err != nil {
			t.Fatalf("add repo: %v", err)
		}
		a.openRepo(saved)

		if _, err := os.Stat(wantPath); err != nil {
			t.Fatalf("repositories.json missing in override dir: %v", err)
		}

		reopened, err := store.Open(wantPath)
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		meta, ok := reopened.Get(saved.ID)
		if !ok {
			t.Fatalf("repo %q not found in reopened store", saved.ID)
		}
		if meta.Name != "isolated-repo" {
			t.Fatalf("repo name = %q, want %q", meta.Name, "isolated-repo")
		}
		activeID, set := reopened.ActiveTab()
		if !set || activeID != saved.ID {
			t.Fatalf("active tab = (%q, %v), want (%q, true)", activeID, set, saved.ID)
		}

		assertEmptyDir(t, fakeProdDir)
	})

	t.Run("invalid override errors without touching default dir", func(t *testing.T) {
		fakeProdDir, _ := setup(t)
		t.Setenv(store.EnvDataDir, "relative/bad")

		defaultDir, called := spyDefaultDir(fakeProdDir)
		s, err := store.OpenUser(os.LookupEnv, defaultDir)
		if err == nil {
			t.Fatal("err = nil, want error for a relative override path")
		}
		if s != nil {
			t.Fatalf("store = %v, want nil on error", s)
		}
		if !strings.Contains(err.Error(), store.EnvDataDir) {
			t.Fatalf("error %q does not name %s", err, store.EnvDataDir)
		}
		if *called {
			t.Fatal("default directory resolver must not be called for invalid override")
		}
		assertEmptyDir(t, fakeProdDir)
	})

	t.Run("unset falls back to default directory", func(t *testing.T) {
		fakeProdDir, overrideDir := setup(t)
		defaultDir, called := spyDefaultDir(fakeProdDir)
		s, err := store.OpenUser(unsetLookupEnv, defaultDir)
		if err != nil {
			t.Fatalf("store.OpenUser: %v", err)
		}
		if !*called {
			t.Fatal("default directory resolver was not called for unset BRANCHLINE_DATA_DIR")
		}
		wantPath := filepath.Join(fakeProdDir, "repositories.json")
		if s.Path() != wantPath {
			t.Fatalf("store path = %q, want %q", s.Path(), wantPath)
		}
		if _, err := s.Add(repo.StoreRepo()); err != nil {
			t.Fatalf("add repo: %v", err)
		}
		if _, err := os.Stat(wantPath); err != nil {
			t.Fatalf("repositories.json missing in fake default dir: %v", err)
		}
		if _, err := os.Stat(overrideDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("override dir %s exists although BRANCHLINE_DATA_DIR was unset", overrideDir)
		}
	})
}

// assertOnlyLogsDir proves the data directory holds nothing but the empty
// logs directory configureDataDir creates: no probe files, and no cache
// directory ahead of its first use.
func assertOnlyLogsDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	if len(entries) != 1 || entries[0].Name() != "logs" || !entries[0].IsDir() {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("%s entries = %v, want only the logs directory", dir, names)
	}
	assertEmptyDir(t, filepath.Join(dir, "logs"))
}

// TestDataDirConfigureMyGoPath proves that configureDataDir applies a valid
// BRANCHLINE_DATA_DIR through mygo.App.SetPath so mygo itself (including
// window-state.json) resolves into the isolated directory, with the logs
// and cache directories inside it, and that unset or invalid values never
// reach SetPath. The process-level overrides are restored in cleanup.
func TestDataDirConfigureMyGoPath(t *testing.T) {
	t.Run("unset does not call setPath", func(t *testing.T) {
		calls := 0
		dir, overridden, err := configureDataDir(unsetLookupEnv, func(mygo.PathName, string) { calls++ })
		if err != nil || overridden || dir != "" {
			t.Fatalf("got (%q, %v, %v), want (\"\", false, nil)", dir, overridden, err)
		}
		if calls != 0 {
			t.Fatalf("setPath called %d times, want 0", calls)
		}
	})

	t.Run("invalid does not call setPath and returns error", func(t *testing.T) {
		calls := 0
		_, overridden, err := configureDataDir(fixedLookupEnv("relative/bad"), func(mygo.PathName, string) { calls++ })
		if err == nil || overridden {
			t.Fatalf("got overridden %v err %v, want error and false", overridden, err)
		}
		if calls != 0 {
			t.Fatalf("setPath called %d times, want 0", calls)
		}
	})

	t.Run("logs path blocked by file returns error without calling setPath", func(t *testing.T) {
		overrideDir := filepath.Join(t.TempDir(), "blocked-logs")
		if err := os.MkdirAll(overrideDir, 0o755); err != nil {
			t.Fatalf("mkdir overrideDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(overrideDir, "logs"), []byte("file"), 0o644); err != nil {
			t.Fatalf("write blocking logs file: %v", err)
		}
		calls := 0
		_, overridden, err := configureDataDir(fixedLookupEnv(overrideDir), func(mygo.PathName, string) { calls++ })
		if err == nil || overridden {
			t.Fatalf("got overridden %v err %v, want error and false", overridden, err)
		}
		if calls != 0 {
			t.Fatalf("setPath called %d times, want 0", calls)
		}
	})

	t.Run("valid applies override through mygo.App.SetPath", func(t *testing.T) {
		overrideDir := filepath.Join(t.TempDir(), "smoke", "appdata")
		t.Setenv(store.EnvDataDir, overrideDir)
		// Pre-populate all three overrides with a temporary sentinel before
		// calling configureDataDir so a regression that fails to set one of
		// them fails the assertion below without falling back to mygo's real
		// ~/Library defaults (which mygo.App.Path creates on first use).
		sentinel := filepath.Join(t.TempDir(), "sentinel")
		mygo.App.SetPath(mygo.PathUserData, sentinel)
		mygo.App.SetPath(mygo.PathLogs, sentinel)
		mygo.App.SetPath(mygo.PathCache, sentinel)
		// Restore the process-level path overrides before any other test or
		// the real application path resolution can observe them.
		t.Cleanup(func() {
			mygo.App.SetPath(mygo.PathUserData, "")
			mygo.App.SetPath(mygo.PathLogs, "")
			mygo.App.SetPath(mygo.PathCache, "")
		})

		dir, overridden, err := configureDataDir(os.LookupEnv, mygo.App.SetPath)
		if err != nil || !overridden || dir != overrideDir {
			t.Fatalf("got (%q, %v, %v), want (%q, true, nil)", dir, overridden, err, overrideDir)
		}
		for name, want := range map[mygo.PathName]string{
			mygo.PathUserData: overrideDir,
			mygo.PathLogs:     filepath.Join(overrideDir, "logs"),
			mygo.PathCache:    filepath.Join(overrideDir, "cache"),
		} {
			got, err := mygo.App.Path(name)
			if err != nil {
				t.Fatalf("mygo.App.Path(%q): %v", name, err)
			}
			if got != want {
				t.Errorf("mygo.App.Path(%q) = %q, want %q", name, got, want)
			}
		}
		assertOnlyLogsDir(t, overrideDir)
	})

	t.Run("nil lookupEnv falls back to the process environment", func(t *testing.T) {
		overrideDir := filepath.Join(t.TempDir(), "appdata")
		t.Setenv(store.EnvDataDir, overrideDir)
		type call struct {
			name mygo.PathName
			path string
		}
		var calls []call
		dir, overridden, err := configureDataDir(nil, func(name mygo.PathName, p string) {
			calls = append(calls, call{name, p})
		})
		if err != nil || !overridden || dir != overrideDir {
			t.Fatalf("got (%q, %v, %v), want (%q, true, nil)", dir, overridden, err, overrideDir)
		}
		want := []call{
			{mygo.PathUserData, overrideDir},
			{mygo.PathLogs, filepath.Join(overrideDir, "logs")},
			{mygo.PathCache, filepath.Join(overrideDir, "cache")},
		}
		if len(calls) != len(want) {
			t.Fatalf("setPath called %d times (%v), want %d (%v)", len(calls), calls, len(want), want)
		}
		for i := range want {
			if calls[i] != want[i] {
				t.Errorf("setPath call %d = %v, want %v", i, calls[i], want[i])
			}
		}
	})
}
