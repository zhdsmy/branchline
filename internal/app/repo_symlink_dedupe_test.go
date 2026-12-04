package app

// End-to-end tests of the repository list recognizing one folder in more
// than one spelling from the real entries: a repository the list holds
// through a symbolic link is not duplicated when the same folder arrives at
// its physical path — the drop only switches to the entry, which keeps its
// own spelling — and a scan row that differs from the listed path only in
// case marks In list wherever the file system reads both spellings as one
// folder.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// symlinkDedupeTree builds a Git repository at parent/real/work with one
// commit and a symbolic link parent/link pointing at real, so real/work and
// link/work are the one repository in two spellings with the same last
// element.
func symlinkDedupeTree(t *testing.T) (real, link string) {
	t.Helper()
	parent := t.TempDir()
	real = filepath.Join(parent, "real")
	work := filepath.Join(real, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatalf("mkdir the repository: %v", err)
	}
	runGitCommand(t, work, "init", "-q", "-b", "main")
	runGitCommand(t, work, "config", "user.name", "Branchline Test")
	runGitCommand(t, work, "config", "user.email", "test@branchline.invalid")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	runGitCommand(t, work, "add", "a.txt")
	runGitCommand(t, work, "commit", "-q", "-m", "initial commit")
	link = filepath.Join(parent, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("link the repository's parent: %v", err)
	}
	return real, link
}

// The list holds the repository through a symbolic link; the same folder
// dropped on the window — reduced to the physical spelling git answers —
// is not added a second time: the entry count does not change, the open
// repository is the listed entry under its own ID, and its path keeps the
// link spelling it always had.
func TestRepoDropSymlinkSpellingKeepsListedPath(t *testing.T) {
	real, link := symlinkDedupeTree(t)
	listed := filepath.Join(link, "work")
	h := newTestApp(t, store.Repo{Kind: store.Local, Path: listed, Name: "work"})
	before := h.store.Repos()
	if len(before) != 1 || before[0].Path != listed {
		t.Fatalf("seeded repos = %+v, want one entry at %q", before, listed)
	}
	listedID := before[0].ID

	if !h.ui.DropFiles(dropCenterX, dropCenterY, filepath.Join(real, "work")) {
		t.Fatal("the window did not take the dropped folder")
	}
	h.drain()

	if !h.app.session.HasRepo() {
		t.Fatalf("no repository open after the drop; texts=%q", h.ui.Texts())
	}
	meta := h.app.session.Meta()
	if meta.ID != listedID {
		t.Fatalf("opened ID = %q, want the listed entry %q", meta.ID, listedID)
	}
	if meta.Path != listed {
		t.Fatalf("opened path = %q, want the listed spelling %q", meta.Path, listed)
	}
	repos := h.store.Repos()
	if len(repos) != len(before) {
		t.Fatalf("store holds %d entries after dropping the same repository, want unchanged %d: %+v", len(repos), len(before), repos)
	}
	if repos[0].ID != listedID || repos[0].Path != listed {
		t.Fatalf("the listed entry = %+v, want ID %q at its own spelling %q", repos[0], listedID, listed)
	}
}

// scanDedupeCaseInsensitiveFS reports whether the file system of the
// temporary directory resolves a path whose case is wrong, as the scan's
// case-spelling recognition only applies where it does.
func scanDedupeCaseInsensitiveFS(t *testing.T) bool {
	t.Helper()
	parent := t.TempDir()
	if err := os.Mkdir(filepath.Join(parent, "CaseProbe"), 0o755); err != nil {
		t.Fatalf("mkdir the case probe: %v", err)
	}
	_, err := os.Stat(filepath.Join(parent, "caseprobe"))
	return err == nil
}

// The scan's rows carry the case the folders have on disk while the list
// may hold the same repository in a differently cased spelling — typed by
// hand once, or written by a version before this recognition. The row of
// such a repository marks In list: scanning reads the folders themselves,
// and no comparison of path strings can recognize them.
func TestScanReposCaseSpellingMarksInList(t *testing.T) {
	if !scanDedupeCaseInsensitiveFS(t) {
		t.Skip("the file system distinguishes case, so differently cased paths are different folders")
	}
	parent := t.TempDir()
	scanReposMkRepo(t, filepath.Join(parent, "MixedCase"))
	stored := filepath.Join(parent, "mixedcase")
	h := newTestApp(t, store.Repo{Kind: store.Local, Path: stored, Name: "mixedcase"})

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, parent)

	if len(scanReposStateOf(h).rows) != 1 {
		t.Fatalf("the scan found %d repositories, want 1: %+v", len(scanReposStateOf(h).rows), scanReposStateOf(h).rows)
	}
	box := scanReposCheck(t, h, "MixedCase")
	if box.Checked || !box.Disabled {
		t.Fatalf("row MixedCase = checked %v disabled %v, want In list", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}
