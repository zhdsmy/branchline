package app

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/store"
)

// configureDataDir validates BRANCHLINE_DATA_DIR and applies it through setPath
// (in production: mygo.App.SetPath) when set: the user data directory becomes
// it, and the logs and cache directories move inside it, so a smoke or manual
// test run leaves nothing in the user's real ~/Library. When unset or
// invalid, no path is set at all.
//
// mygo's App.Path returns a set path as it is, without creating it, so the
// logs directory is created here: the crash log of a packaged build opens
// inside it. The cache directory is not created ahead of use: the remote
// edit cache creates its own directory when a download lands, and its sweep
// treats a missing directory as nothing to do.
func configureDataDir(lookupEnv func(string) (string, bool), setPath func(mygo.PathName, string)) (dir string, overridden bool, err error) {
	dir, overridden, err = store.PrepareDataDirOverride(lookupEnv)
	if err != nil || !overridden {
		return dir, overridden, err
	}
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return "", false, fmt.Errorf("%s: cannot create logs directory %s: %w", store.EnvDataDir, logs, err)
	}
	setPath(mygo.PathUserData, dir)
	setPath(mygo.PathLogs, logs)
	setPath(mygo.PathCache, filepath.Join(dir, "cache"))
	return dir, true, nil
}
