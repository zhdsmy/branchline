package store

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// EnvDataDir names the environment variable that redirects the whole Branchline
// user data directory (repositories.json, window-state.json, and every other
// file mygo places under PathUserData) to an isolated location. Smoke and
// manual tests set it so they never touch the user's real data directory.
const EnvDataDir = "BRANCHLINE_DATA_DIR"

// PrepareDataDirOverride inspects BRANCHLINE_DATA_DIR via lookupEnv.
// When unset, it returns ("", false, nil).
// When set, it validates that the trimmed value is a non-empty absolute path,
// creates the directory if missing, verifies write access with a temporary
// probe file, and returns (cleanDir, true, nil).
func PrepareDataDirOverride(lookupEnv func(string) (string, bool)) (dir string, overridden bool, err error) {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	raw, set := lookupEnv(EnvDataDir)
	if !set {
		return "", false, nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, fmt.Errorf("%s is set but empty: an isolated data directory must be a non-empty absolute path", EnvDataDir)
	}
	if !filepath.IsAbs(trimmed) {
		return "", false, fmt.Errorf("%s must be an absolute path, got %q", EnvDataDir, trimmed)
	}
	clean := filepath.Clean(trimmed)
	if err := os.MkdirAll(clean, 0o755); err != nil {
		return "", false, fmt.Errorf("%s: cannot create data directory %s: %w", EnvDataDir, clean, err)
	}
	info, err := os.Stat(clean)
	if err != nil {
		return "", false, fmt.Errorf("%s: cannot stat data directory %s: %w", EnvDataDir, clean, err)
	}
	if !info.IsDir() {
		return "", false, fmt.Errorf("%s: %s is not a directory", EnvDataDir, clean)
	}
	// Permission bits alone do not prove writability (ACLs, read-only mounts,
	// root), so probe with a real file and make sure none of it is left behind.
	probe, err := os.CreateTemp(clean, ".branchline-probe-*")
	if err != nil {
		return "", false, fmt.Errorf("%s: data directory %s is not writable: %w", EnvDataDir, clean, err)
	}
	probePath := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(probePath)
	if closeErr != nil {
		return "", false, fmt.Errorf("%s: write probe in %s failed: %w", EnvDataDir, clean, closeErr)
	}
	if removeErr != nil {
		return "", false, fmt.Errorf("%s: cannot remove write probe in %s: %w", EnvDataDir, clean, removeErr)
	}
	return clean, true, nil
}

// ResolveUserDataDir returns the effective user data directory.
// When BRANCHLINE_DATA_DIR is set, defaultDir is never called.
// When unset, defaultDir is called and its result is returned unchanged.
func ResolveUserDataDir(lookupEnv func(string) (string, bool), defaultDir func() (string, error)) (dir string, overridden bool, err error) {
	dir, overridden, err = PrepareDataDirOverride(lookupEnv)
	if err != nil || overridden {
		return dir, overridden, err
	}
	dir, err = defaultDir()
	if err != nil {
		return "", false, err
	}
	return dir, false, nil
}

// OpenUser resolves the user data directory and opens
// repositories.json inside it.
func OpenUser(lookupEnv func(string) (string, bool), defaultDir func() (string, error)) (*Store, error) {
	dir, _, err := ResolveUserDataDir(lookupEnv, defaultDir)
	if err != nil {
		return nil, err
	}
	return Open(filepath.Join(dir, "repositories.json"))
}

// OpenUserNotice opens the user store as OpenUser does and
// turns a corrupt repositories.json into the one-time startup notice:
// a moved-aside file names its backup, a file that could not move aside
// warns that the changes of this run will not be saved. Any other open
// failure falls back to an in-memory store without a notice, as before.
func OpenUserNotice(lookupEnv func(string) (string, bool), defaultDir func() (string, error)) (s *Store, notice string, err error) {
	s, err = OpenUser(lookupEnv, defaultDir)
	if err == nil {
		return s, "", nil
	}
	var ce *CorruptError
	if errors.As(err, &ce) && s != nil {
		if ce.Backup != "" {
			return s, "The repository list was corrupt, so it was backed up to " + ce.Backup + " and starts empty.", nil
		}
		return s, "The repository list at " + ce.Path + " is corrupt and could not be backed up. It opens empty, and changes will not be saved.", nil
	}
	log.Printf("branchline: open store: %v", err)
	fallback, _ := Open("")
	return fallback, "", nil
}

// DataDirSingleInstanceError formats the startup error when BRANCHLINE_DATA_DIR
// is set while another Branchline instance already holds the single-instance lock.
func DataDirSingleInstanceError(dir string) error {
	return fmt.Errorf("%s is set to %s, but another Branchline instance is already running: quit the running Branchline instance first so the isolated data directory is actually used", EnvDataDir, dir)
}
