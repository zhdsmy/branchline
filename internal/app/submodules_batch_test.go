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
	"os"
	"path/filepath"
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
