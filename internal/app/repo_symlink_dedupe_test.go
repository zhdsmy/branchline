package app

// End-to-end tests of the repository list recognizing one folder in more
// than one spelling from the real entries: a repository the list holds
// through a symbolic link is not duplicated when the same folder arrives at
// its physical path — the drop only switches to the entry, which keeps its
// own spelling — and a scan row that differs from the listed path only in
// case marks In list wherever the file system reads both spellings as one
// folder.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/zhdsmy/branchline/internal/git"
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
// such a repository marks In list, stays unchecked, and is excluded from the
// primary Add N Repositories count.
func TestScanReposCaseSpellingMarksInList(t *testing.T) {
	if !scanDedupeCaseInsensitiveFS(t) {
		t.Skip("the file system distinguishes case, so differently cased paths are different folders")
	}
	parent := t.TempDir()
	scanReposMkRepo(t, filepath.Join(parent, "MixedCase"))
	scanReposMkRepo(t, filepath.Join(parent, "fresh"))
	stored := filepath.Join(parent, "mixedcase")
	h := newTestApp(t, store.Repo{Kind: store.Local, Path: stored, Name: "mixedcase"})

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, parent)

	if len(scanReposStateOf(h).rows) != 2 {
		t.Fatalf("the scan found %d repositories, want 2: %+v", len(scanReposStateOf(h).rows), scanReposStateOf(h).rows)
	}
	box := scanReposCheck(t, h, "MixedCase")
	if box.Checked || !box.Disabled {
		t.Fatalf("row MixedCase = checked %v disabled %v, want In list", box.Checked, box.Disabled)
	}
	freshBox := scanReposCheck(t, h, "fresh")
	if !freshBox.Checked || freshBox.Disabled {
		t.Fatalf("row fresh = checked %v disabled %v, want checked addable row", freshBox.Checked, freshBox.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 1 Repository"); !ok || info.Disabled {
		t.Fatalf("primary Add button = %+v (ok=%v), want enabled Add 1 Repository excluding MixedCase", info, ok)
	}
	closeDialog(t, h)
}

// Adding a folder through the open panel (Add Local Repository) or through
// BRANCHLINE_OPEN hits an existing list entry written through a symbolic
// link: the list stays one entry, custom name and workspace survive, and the
// active session opens with the listed entry's ID and original link spelling.
func TestRepoAddPanelAndStartupSymlinkKeepsListedPath(t *testing.T) {
	real, link := symlinkDedupeTree(t)
	listed := filepath.Join(link, "work")
	physical := filepath.Join(real, "work")
	other := newGitRepo(t, "other")
	other.CommitFile("o.txt", "other\n", "other commit")

	t.Setenv("BRANCHLINE_OPEN", "")
	h := newTestApp(t,
		store.Repo{Kind: store.Local, Path: listed, Name: "Pinned Work", Workspace: "Team"},
		other.StoreRepo(),
	)
	var listedID string
	for _, r := range h.store.Repos() {
		if r.Path == listed {
			listedID = r.ID
		}
	}
	if listedID == "" {
		t.Fatalf("seeded repos %+v missing %q", h.store.Repos(), listed)
	}
	// Start from the other repository so adding via the panel must switch.
	for _, r := range h.store.Repos() {
		if r.ID != listedID {
			h.app.openRepo(r)
			h.drain()
			break
		}
	}

	addLocalRepoThroughSwitcher(t, h, physical)
	meta := h.app.session.Meta()
	if meta.ID != listedID || meta.Path != listed || meta.Name != "Pinned Work" || meta.Workspace != "Team" {
		t.Fatalf("opened via panel = %+v, want ID=%q Path=%q Name=%q Workspace=%q", meta, listedID, listed, "Pinned Work", "Team")
	}
	if got := len(h.store.Repos()); got != 2 {
		t.Fatalf("store holds %d entries after open-panel re-add, want 2: %+v", got, h.store.Repos())
	}

	// Startup via BRANCHLINE_OPEN using the physical path also hits the
	// listed symlink entry and opens with its own spelling.
	t.Setenv("BRANCHLINE_OPEN", physical)
	h2 := newTestApp(t,
		store.Repo{Kind: store.Local, Path: listed, Name: "Pinned Work", Workspace: "Team"},
	)
	listedID2 := h2.store.Repos()[0].ID
	h2.app.openStartupRepo()
	h2.drain()
	meta2 := h2.app.session.Meta()
	if meta2.ID != listedID2 || meta2.Path != listed || meta2.Name != "Pinned Work" || meta2.Workspace != "Team" {
		t.Fatalf("opened via BRANCHLINE_OPEN = %+v, want ID=%q Path=%q Name=%q Workspace=%q", meta2, listedID2, listed, "Pinned Work", "Team")
	}
	if got := len(h2.store.Repos()); got != 1 {
		t.Fatalf("store holds %d entries after BRANCHLINE_OPEN, want 1: %+v", got, h2.store.Repos())
	}
}

// When path resolution fails on an SSH scan, the server's scan results still
// appear with no error text, and a row whose listed spelling only differed by
// a remote symbolic link remains checked and addable because server entries
// compare verbatim without local filesystem statting.
func TestScanReposResolveFailureKeepsResultsLoopbackSSH(t *testing.T) {
	srv := scanReposStartLoopback(t)
	real := srv.TempDir(t, "scanresolvefail")
	scanReposServerRepo(t, srv, real+"/alpha")
	link := real + "-link"
	srv.RunShell(t, "ln -s "+git.ShellQuote(real)+" "+git.ShellQuote(link))
	t.Cleanup(func() {
		srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
	})

	scanReposStubScanResolve(t, func(ctx context.Context, ex git.Executor, paths []string) (map[string]string, error) {
		return nil, errors.New("the resolution is unavailable")
	})

	stored, err := store.ParseAddress(srv.Address(link + "/alpha"))
	if err != nil {
		t.Fatalf("parse the stored address: %v", err)
	}
	stored.Name = "alpha"
	h := newTestApp(t, stored)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return srv.Repo(t, meta.Path)
	}
	rig := installMenuBar(h)
	h.ui.Frame()

	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposFillSSHForm(t, h, srv.Address(real), srv.Identity)
	st := scanReposClickScanAndWait(t, h)
	if len(st.rows) != 1 {
		t.Fatalf("the scan found %d repositories, want 1: %+v", len(st.rows), st.rows)
	}
	if st.err != "" {
		t.Fatalf("the resolution's failure surfaced as a scan error %q", st.err)
	}
	box := scanReposCheck(t, h, "alpha")
	if !box.Checked || box.Disabled {
		t.Fatalf("row alpha = checked %v disabled %v, want a checked addable row", box.Checked, box.Disabled)
	}
	if h.ui.HasText("In list") {
		t.Fatalf("an unresolved SSH row is marked In list; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 1 Repository"); !ok || info.Disabled {
		t.Fatalf("primary Add button = %+v (ok=%v), want enabled Add 1 Repository", info, ok)
	}
	closeDialog(t, h)
}
