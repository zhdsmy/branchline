package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

// makeReadOnlyDir chmods dir to 0o500 for the duration of the test and restores
// 0o700 in cleanup. It skips only when running as root (euid 0), because root
// bypasses POSIX directory permission bits.
func makeReadOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses 0o500 directory permissions")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod %s read-only: %v", dir, err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Errorf("restore %s permissions: %v", dir, err)
		}
	})
}

// TestDataDirResolve checks ResolveUserDataDir and PrepareDataDirOverride for
// the full input matrix: unset, valid existing, valid auto-created, empty or
// whitespace, relative paths, paths that cannot be created, and directories
// that exist but are not writable. Invalid inputs must return a descriptive
// error without ever calling the default directory resolver, and valid inputs
// must leave no probe files behind.
func TestDataDirResolve(t *testing.T) {
	fakeProd := filepath.Join(t.TempDir(), "prod")

	t.Run("unset uses default directory unchanged", func(t *testing.T) {
		defaultDir, called := spyDefaultDir(fakeProd)
		dir, overridden, err := ResolveUserDataDir(unsetLookupEnv, defaultDir)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if overridden {
			t.Fatal("overridden = true, want false")
		}
		if !*called {
			t.Fatal("defaultDir was not called for unset BRANCHLINE_DATA_DIR")
		}
		if dir != fakeProd {
			t.Fatalf("dir = %q, want %q", dir, fakeProd)
		}
	})

	t.Run("default error is propagated when unset", func(t *testing.T) {
		want := errors.New("no default directory")
		_, overridden, err := ResolveUserDataDir(unsetLookupEnv, func() (string, error) {
			return "", want
		})
		if !errors.Is(err, want) {
			t.Fatalf("err = %v, want %v", err, want)
		}
		if overridden {
			t.Fatal("overridden = true, want false")
		}
	})

	validCases := []struct {
		name  string
		setup func(t *testing.T) (raw, wantDir string)
	}{
		{
			name: "existing directory",
			setup: func(t *testing.T) (string, string) {
				dir := filepath.Join(t.TempDir(), "appdata")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return dir, dir
			},
		},
		{
			name: "nested path is auto created",
			setup: func(t *testing.T) (string, string) {
				dir := filepath.Join(t.TempDir(), "nested", "a", "b")
				return dir, dir
			},
		},
		{
			name: "surrounding whitespace and unclean segments are normalized",
			setup: func(t *testing.T) (string, string) {
				dir := filepath.Join(t.TempDir(), "trimmed")
				return "  " + dir + string(filepath.Separator) + "." + string(filepath.Separator) + "  ", dir
			},
		},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			raw, wantDir := tc.setup(t)
			defaultDir, called := spyDefaultDir(fakeProd)
			dir, overridden, err := ResolveUserDataDir(fixedLookupEnv(raw), defaultDir)
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if !overridden {
				t.Fatal("overridden = false, want true")
			}
			if dir != wantDir {
				t.Fatalf("dir = %q, want %q", dir, wantDir)
			}
			if *called {
				t.Fatal("defaultDir must not be called when BRANCHLINE_DATA_DIR is valid")
			}
			info, statErr := os.Stat(wantDir)
			if statErr != nil || !info.IsDir() {
				t.Fatalf("target directory missing or not a dir: stat err = %v", statErr)
			}
			// No temporary write-probe file may remain behind.
			assertEmptyDir(t, wantDir)
		})
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	invalidCases := []struct {
		name    string
		setup   func(t *testing.T) string
		wantErr string
		stray   string
	}{
		{
			name:    "empty string",
			setup:   func(*testing.T) string { return "" },
			wantErr: "empty",
		},
		{
			name:    "whitespace only",
			setup:   func(*testing.T) string { return "   \t\n" },
			wantErr: "empty",
		},
		{
			name:    "relative bare path",
			setup:   func(*testing.T) string { return "fp154rel/data" },
			wantErr: "absolute",
			stray:   filepath.Join(cwd, "fp154rel"),
		},
		{
			name:    "relative dot path",
			setup:   func(*testing.T) string { return "./fp154smoke" },
			wantErr: "absolute",
			stray:   filepath.Join(cwd, "fp154smoke"),
		},
		{
			name:    "relative parent path",
			setup:   func(*testing.T) string { return "../fp154smoke" },
			wantErr: "absolute",
			stray:   filepath.Join(filepath.Dir(cwd), "fp154smoke"),
		},
		{
			name:    "tilde path",
			setup:   func(*testing.T) string { return "~/fp154smoke" },
			wantErr: "absolute",
		},
		{
			name: "parent segment is a regular file",
			setup: func(t *testing.T) string {
				blocker := filepath.Join(t.TempDir(), "file-blocker")
				if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
					t.Fatalf("write blocker: %v", err)
				}
				return filepath.Join(blocker, "sub")
			},
			wantErr: "cannot create",
		},
		{
			name: "target itself is a regular file",
			setup: func(t *testing.T) string {
				target := filepath.Join(t.TempDir(), "regular-file")
				if err := os.WriteFile(target, []byte("not a directory"), 0o644); err != nil {
					t.Fatalf("write target: %v", err)
				}
				return target
			},
			wantErr: "cannot create",
		},
		{
			name: "cannot create below read-only parent",
			setup: func(t *testing.T) string {
				parent := filepath.Join(t.TempDir(), "readonly-parent")
				if err := os.MkdirAll(parent, 0o755); err != nil {
					t.Fatalf("mkdir parent: %v", err)
				}
				makeReadOnlyDir(t, parent)
				return filepath.Join(parent, "child")
			},
			wantErr: "cannot create",
		},
		{
			name: "existing directory is not writable",
			setup: func(t *testing.T) string {
				dir := filepath.Join(t.TempDir(), "sealed")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				makeReadOnlyDir(t, dir)
				return dir
			},
			wantErr: "not writable",
		},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			value := tc.setup(t)
			defaultDir, called := spyDefaultDir(fakeProd)
			dir, overridden, err := ResolveUserDataDir(fixedLookupEnv(value), defaultDir)
			if err == nil {
				t.Fatalf("value %q: err = nil, want error", value)
			}
			if !strings.Contains(err.Error(), EnvDataDir) {
				t.Fatalf("value %q: error %q does not name %s", value, err, EnvDataDir)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("value %q: error %q does not mention %q", value, err, tc.wantErr)
			}
			if dir != "" || overridden {
				t.Fatalf("value %q: got (%q, %v), want (\"\", false)", value, dir, overridden)
			}
			if *called {
				t.Fatalf("value %q: defaultDir must not be called for invalid input", value)
			}
			if tc.stray != "" {
				if _, statErr := os.Stat(tc.stray); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("relative input %q created stray path %s", value, tc.stray)
				}
			}
		})
	}

	// PrepareDataDirOverride shares the validation core; spot-check its contract
	// directly for unset, valid, and invalid values.
	t.Run("PrepareDataDirOverride contract", func(t *testing.T) {
		if dir, overridden, err := PrepareDataDirOverride(unsetLookupEnv); dir != "" || overridden || err != nil {
			t.Fatalf("unset: got (%q, %v, %v), want (\"\", false, nil)", dir, overridden, err)
		}
		valid := t.TempDir()
		dir, overridden, err := PrepareDataDirOverride(fixedLookupEnv(valid))
		if err != nil || !overridden || dir != valid {
			t.Fatalf("valid: got (%q, %v, %v), want (%q, true, nil)", dir, overridden, err, valid)
		}
		if _, overridden, err := PrepareDataDirOverride(fixedLookupEnv("")); err == nil || overridden {
			t.Fatalf("empty: got overridden %v err %v, want error and false", overridden, err)
		}
	})
}

// TestDataDirSingleInstanceError checks that the single-instance conflict
// error names the configured data directory and tells the user to quit the
// running Branchline instance first.
func TestDataDirSingleInstanceError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "appdata")
	err := DataDirSingleInstanceError(dir)
	if err == nil {
		t.Fatal("err = nil, want error")
	}
	msg := err.Error()
	for _, want := range []string{dir, "Branchline", "quit", EnvDataDir} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q does not contain %q", msg, want)
		}
	}
}

// Opening the user store when repositories.json is corrupt moves it aside
// and tells the user where the backup is: the notice names the backup's
// full path, and the opened list is empty but still saves.
func TestOpenUserNoticeNamesBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "repositories.json")
	if err := os.WriteFile(path, []byte("this is not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, notice, err := OpenUserNotice(fixedLookupEnv(dir), spyDefaultDirUnused(t))
	if err != nil {
		t.Fatalf("OpenUserNotice over a corrupt file: %v", err)
	}
	if s == nil {
		t.Fatal("no store returned")
	}
	if notice == "" {
		t.Fatal("no notice for the corrupt store file")
	}
	if !strings.Contains(notice, "repositories.json.corrupt-") {
		t.Fatalf("notice %q does not name the backup", notice)
	}
	// The notice carries the backup's full path, and the file it names is
	// the corrupt original byte for byte.
	var backup string
	for _, word := range strings.Fields(notice) {
		if strings.HasPrefix(word, dir+string(filepath.Separator)) {
			backup = word
		}
	}
	if backup == "" {
		t.Fatalf("notice %q carries no full backup path inside %q", notice, dir)
	}
	backed, err := os.ReadFile(backup)
	if err != nil {
		t.Fatalf("read the backup the notice names: %v", err)
	}
	if string(backed) != "this is not json\n" {
		t.Fatalf("backup content = %q, want the corrupt bytes", backed)
	}
	if s.Path() != path {
		t.Fatalf("store path = %q, want the original %q", s.Path(), path)
	}
}

// When the corrupt store file cannot be moved aside, the notice says the
// changes the user makes will not be saved, and the store it opens is
// in-memory.
func TestOpenUserNoticeWarnsUnsaved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses directory permission bits")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "repositories.json"), []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// The default directory is never validated for writability the way the
	// BRANCHLINE_DATA_DIR override is, so the corrupt file is what the open
	// meets.
	defaultDir, called := spyDefaultDir(dir)
	s, notice, err := OpenUserNotice(unsetLookupEnv, defaultDir)
	if err != nil {
		t.Fatalf("OpenUserNotice over an immovable corrupt file: %v", err)
	}
	if !*called {
		t.Fatal("default directory resolver was not called")
	}
	if s == nil || s.Path() != "" {
		t.Fatalf("store = %+v, want an in-memory store", s)
	}
	if notice == "" {
		t.Fatal("no notice for the corrupt store file")
	}
	if !strings.Contains(notice, "will not be saved") {
		t.Fatalf("notice %q does not say the changes will not be saved", notice)
	}
}

// spyDefaultDirUnused returns a resolver that fails the test when called:
// the tests using it set BRANCHLINE_DATA_DIR, which never consults the
// default.
func spyDefaultDirUnused(t *testing.T) func() (string, error) {
	t.Helper()
	return func() (string, error) {
		t.Helper()
		t.Fatal("the default directory resolver must not be called when BRANCHLINE_DATA_DIR is set")
		return "", nil
	}
}
