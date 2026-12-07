package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// largeFileWarnBytes is the staged size over which a commit warns instead
// of committing: payloads a host would rather serve through Git LFS. It is
// a variable only so the package's tests can lower it; the product never
// changes it, and no setting exposes it.
var largeFileWarnBytes int64 = 50 << 20

// largeFilesError is the commit write's refusal for staged files larger
// than the warning threshold: the listing the scan produced and whether
// Git LFS could track them — installed and initialized — so the dialog
// knows which buttons it may offer. It is no failure: the commit simply
// did not run yet, and the completion clears the write error it would
// otherwise show before opening the dialog.
type largeFilesError struct {
	files    []git.StagedFileSize
	canTrack bool
}

func (e *largeFilesError) Error() string {
	return fmt.Sprintf("%d staged files are larger than the warning threshold and not tracked by Git LFS", len(e.files))
}

// newLargeFilesError builds the refusal for the files the scan found,
// probing whether Git LFS could track them — the one moment those two
// commands run, exactly because only here the answer decides a button.
func newLargeFilesError(repo *git.Repo, files []git.StagedFileSize) error {
	canTrack := false
	if _, err := repo.LFSVersion(); err == nil {
		if initialized, err := repo.LFSInitialized(); err == nil && initialized {
			canTrack = true
		}
	}
	return &largeFilesError{files: files, canTrack: canTrack}
}

// openLargeFilesDialog records the refusal's files and the captured plan
// and opens the dialog. Trivial shell: implemented with the dialog tests.
func (a *app) openLargeFilesDialog(plan commitPlan, files []git.StagedFileSize, canTrack bool) {
}

// largeFilesDialog renders the warning. Trivial shell: implemented with
// the dialog tests.
func (a *app) largeFilesDialog(c *ui.Context) {
}
