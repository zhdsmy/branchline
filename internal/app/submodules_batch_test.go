package app

// The sidebar's automatic submodule state reads — on opening and on every
// refresh — must never execute the filter programs a submodule defines in
// its own configuration: the reads run without the user asking for anything,
// so a copied checkout must not get to run code through them. The fixtures
// point one of the submodule's files at such a filter through its
// .gitattributes, age the file's modification time away from the index
// entry, and check the marker the filter would write inside the test's own
// temporary directory; nothing outside the temporary directories is
// touched, and the real global configuration is never used.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
)

// newSidebarFilterFixture builds a superproject with one committed submodule
// at lib whose own configuration defines filter x for every file: the
// filter command appends to the marker log inside the test's temporary
// directory. The file's modification time is aged away from its index
// entry, so a status hashing it runs the filter.
func newSidebarFilterFixture(t *testing.T, name string) (super *gitRepoFixture, lib, marker string) {
	t.Helper()
	allowFileProtocol(t)

	sub := newGitRepo(t, name+"-src")
	sub.WriteFile(".gitattributes", "* filter=x\n")
	sub.WriteFile("s.txt", "sub\n")
	sub.Git("add", ".gitattributes", "s.txt")
	sub.Git("commit", "-q", "-m", "sub initial")

	super = newGitRepo(t, name)
	super.CommitFile("main.txt", "main\n", "main commit")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "lib")
	super.Git("commit", "-q", "-m", "add lib")

	lib = filepath.Join(super.Path(), "lib")
	marker = filepath.Join(t.TempDir(), "filter-ran.log")
	script := filepath.Join(t.TempDir(), "filter-clean.sh")
	body := "#!/bin/sh\necho ran >> " + git.ShellQuote(marker) + "\nexec cat\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	// The submodule's own configuration defines the filter, exactly as a
	// copied checkout carrying its .git/config would.
	runGitCommand(t, lib, "config", "filter.x.clean", "sh "+script)
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(lib, "s.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	return super, lib, marker
}

func filterMarkerPresent(t *testing.T, marker string) bool {
	t.Helper()
	_, err := os.Stat(marker)
	return err == nil
}

// The automatic state reads of the sidebar's Submodules section — the one
// after opening and the one a refresh starts — must never execute the
// submodule's own filter, while plain git status inside the submodule does.
func TestSubmoduleSidebarFilterNeverRuns(t *testing.T) {
	super, lib, marker := newSidebarFilterFixture(t, "sm-filter-never")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSubmoduleRepo(t, h, super.StoreRepo())
	if filterMarkerPresent(t, marker) {
		t.Fatal("the submodule's own filter ran while the sidebar read the submodule states on opening")
	}

	// Refreshing the repository starts the state read again; the marker
	// must still not appear.
	clickMenuItem(t, rig, menuIDRefresh)
	h.drain()
	h.drain()
	if filterMarkerPresent(t, marker) {
		t.Fatal("the submodule's own filter ran while the sidebar re-read the submodule states on refresh")
	}

	// The control proves the fixture: plain git status inside the submodule
	// runs the filter, so its absence above is the guard, not a fixture
	// that never triggers.
	runGitCommand(t, lib, "status", "--porcelain")
	if !filterMarkerPresent(t, marker) {
		t.Fatal("control: plain git status in the submodule did not run the filter, the fixture is broken")
	}
}

// Update Submodules reads the states of more than fifty targets in batches
// of fifty: the pre-write read is two batches for fifty-one submodules, and
// the plan it builds is still exact — the one risky submodule, last in the
// order and so read in the second batch, reaches the confirmation with its
// counts.
func TestSubmoduleUpdateBatchesBeyondFifty(t *testing.T) {
	allowFileProtocol(t)
	sub := newGitRepo(t, "sm-ubatch-src")
	sub.CommitFile("subfile.txt", "sub one\n", "sub one")

	super := newGitRepo(t, "sm-ubatch")
	super.CommitFile("main.txt", "main\n", "main commit")
	// Fifty registered-but-never-cloned submodules first, then one real
	// clone last: the order .gitmodules records decides which batch reads
	// it, and the risky one belongs in the second batch.
	subHead := strings.TrimSpace(sub.Git("rev-parse", "HEAD"))
	var gitmodules strings.Builder
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("m%02d", i)
		gitmodules.WriteString("[submodule \"" + name + "\"]\n\tpath = " + name + "\n\turl = " + sub.Path() + "\n")
		super.Git("update-index", "--add", "--cacheinfo", "160000,"+subHead+","+name)
	}
	gitmodules.WriteString("[submodule \"m50\"]\n\tpath = m50\n\turl = " + sub.Path() + "\n")
	super.Git("clone", "-q", "--", sub.Path(), "m50")
	super.Git("update-index", "--add", "--cacheinfo", "160000,"+subHead+",m50")
	super.WriteFile(".gitmodules", gitmodules.String())
	super.Git("add", ".gitmodules")
	super.Git("commit", "-q", "-m", "add 51 submodules")

	// m50 moves one commit ahead of the recorded one: it is the plan's only
	// risky target.
	submoduleGit(t, super, "m50", "commit", "-q", "--allow-empty", "-m", "ahead one")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	rec := installRecordingExecutor(t, h)
	clickMenuItem(t, rig, testMenuIDUpdateSubmodules)
	h.drain()
	h.ui.Frame()

	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("m50") || !h.ui.HasText("1 commit ahead") {
		t.Fatalf("the dialog does not name the risky submodule of the second batch with its count; texts=%q", h.ui.Texts())
	}
	for _, text := range h.ui.Texts() {
		if strings.Contains(text, "commit ahead") && text != "1 commit ahead" {
			t.Fatalf("unexpected ahead count %q in the dialog; texts=%q", text, h.ui.Texts())
		}
	}

	// The pre-write read of fifty-one targets is exactly two batches: two
	// batch ls-files invocations and two pairs of scripts.
	rec.mu.Lock()
	batchLsFiles, scripts := 0, 0
	for _, args := range rec.cmds {
		if len(args) >= 4 && args[0] == "ls-files" && args[1] == "-s" && args[2] == "-z" && args[3] == "--" {
			batchLsFiles++
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "alias.branchlinescript=") && strings.Contains(arg, "branchline-substate") {
				scripts++
			}
		}
	}
	rec.mu.Unlock()
	if batchLsFiles != 2 || scripts != 4 {
		t.Fatalf("the pre-write read ran %d batch ls-files and %d scripts, want 2 and 4 (two batches)", batchLsFiles, scripts)
	}

	mustClick(t, h, "Cancel")
	h.drain()
}
