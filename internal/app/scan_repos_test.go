package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// The tests of this file drive the Scan for Repositories dialog from its
// real entries: the File menu, the switcher popup, the keys and the mouse.
// State fields are read for assertions but never written.

// scanReposStateOf reads the dialog's published state for assertions.
func scanReposStateOf(h *testHarness) *scanReposUIState {
	return h.app.scanReposUI()
}

// scanReposOpenDialog opens the Scan for Repositories dialog through the
// switcher popup.
func scanReposOpenDialog(t *testing.T, h *testHarness) {
	t.Helper()
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Scan for Repositories…"); err != nil {
		t.Fatalf("click Scan for Repositories…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if _, ok := h.ui.AccessByRole(ui.RoleDialog, "Scan for Repositories"); !ok {
		t.Fatalf("Scan for Repositories dialog did not open; texts=%q", h.ui.Texts())
	}
}

// scanReposStubScan substitutes the scan the dialog runs, restoring the real
// one afterwards.
func scanReposStubScan(t *testing.T, fn func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error)) {
	t.Helper()
	prev := scanReposFn
	scanReposFn = fn
	t.Cleanup(func() { scanReposFn = prev })
}

// scanReposStubTopLevel substitutes the per-repository TopLevel check of
// Add, restoring the real one afterwards.
func scanReposStubTopLevel(t *testing.T, fn func(ctx context.Context, r *git.Repo) (string, error)) {
	t.Helper()
	prev := scanReposTopLevelFn
	scanReposTopLevelFn = fn
	t.Cleanup(func() { scanReposTopLevelFn = prev })
}

// scanReposStubScanResolve substitutes the resolution of the list's paths
// after a scan, restoring the real one afterwards.
func scanReposStubScanResolve(t *testing.T, fn func(ctx context.Context, ex git.Executor, paths []string) (map[string]string, error)) {
	t.Helper()
	prev := scanReposResolvePathsFn
	scanReposResolvePathsFn = fn
	t.Cleanup(func() { scanReposResolvePathsFn = prev })
}

// scanReposLocalTree lists every path below dir on this machine so tests can
// verify that scanning and checking write nothing into any folder.
func scanReposLocalTree(t *testing.T, dir string) string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		entries = append(entries, rel+":"+d.Type().String())
		return nil
	})
	if err != nil {
		t.Fatalf("walk local tree %s: %v", dir, err)
	}
	return strings.Join(entries, "\n")
}

// scanReposStubTimeout shortens the scan deadline, restoring it afterwards.
func scanReposStubTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	prev := scanReposTimeout
	scanReposTimeout = d
	t.Cleanup(func() { scanReposTimeout = prev })
}

// scanReposMkRepo turns dir into a Git repository on branch main without
// touching anything outside it.
func scanReposMkRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	runGitCommand(t, dir, "init", "-q", "-b", "main")
}

// scanReposTree builds the scan fixture in a temporary directory and
// returns its root, resolved of symbolic links: git answers the
// repositories' working tree roots resolved, and the rows the scan
// reports are logical paths, so the test must scan the tree at the
// spelling git will answer with or the two never compare equal on a
// machine whose temporary directory is itself reached through a link.
//
//	one                      a repository at depth 1
//	one/inner                nested inside one, never found
//	two                      a plain folder
//	two/nested               a repository at depth 2, with a space
//	three/deeper/repo deep   a repository at depth 3
//	four/x/y/deep4           a repository at depth 4
//	five/x/y/z/w/deep5       a repository deeper than 4, never found
//	.hidden/hiddenrepo       inside a hidden folder, never found
//	linked                   a symbolic link, never followed
//	filegit                  a repository whose .git is a file
func scanReposTree(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve scan root: %v", err)
	}
	scanReposMkRepo(t, filepath.Join(root, "one"))
	scanReposMkRepo(t, filepath.Join(root, "one", "inner"))
	scanReposMkRepo(t, filepath.Join(root, "two", "nested repo"))
	scanReposMkRepo(t, filepath.Join(root, "three", "deeper", "repo deep"))
	scanReposMkRepo(t, filepath.Join(root, "four", "x", "y", "deep4"))
	scanReposMkRepo(t, filepath.Join(root, "five", "x", "y", "z", "w", "deep5"))
	scanReposMkRepo(t, filepath.Join(root, ".hidden", "hiddenrepo"))
	if err := os.MkdirAll(filepath.Join(root, "filegit"), 0o755); err != nil {
		t.Fatalf("mkdir filegit: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "filegit", ".git"), []byte("gitdir: ../elsewhere\n"), 0o644); err != nil {
		t.Fatalf("write filegit/.git: %v", err)
	}
	target := filepath.Join(root, "two")
	if err := os.Symlink(target, filepath.Join(root, "linked")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	return root
}

// scanReposScan types the folder into the open dialog and clicks Scan.
func scanReposScan(t *testing.T, h *testHarness, folder string) {
	t.Helper()
	h.ui.Type(folder)
	h.ui.Frame()
	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
}

// scanReposScanAndWait scans and waits for the results page.
func scanReposScanAndWait(t *testing.T, h *testHarness, folder string) {
	t.Helper()
	scanReposScan(t, h, folder)
	h.drain()
	if scanReposStateOf(h).step != scanStepResults {
		st := scanReposStateOf(h)
		t.Fatalf("scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
	}
}

// scanReposCheck reads the check box of one result row.
func scanReposCheck(t *testing.T, h *testHarness, rel string) ui.AccessInfo {
	t.Helper()
	info, ok := h.ui.AccessByRole(ui.RoleCheckBox, rel)
	if !ok {
		t.Fatalf("no check box named %q; texts=%q", rel, h.ui.Texts())
	}
	return info
}

// scanReposOpenDialogThroughMenu opens the dialog from the File menu.
func scanReposOpenDialogThroughMenu(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, menuIDScanRepositories)
	h.ui.Frame()
	if _, ok := h.ui.AccessByRole(ui.RoleDialog, "Scan for Repositories"); !ok {
		t.Fatalf("the menu item did not open the Scan for Repositories dialog; texts=%q", h.ui.Texts())
	}
}

// The File menu item and the switcher footer button both open the Scan for
// Repositories dialog, the open dialog disables the managed menu items, and
// closing it enables them again.
func TestScanReposEntriesMenuBarAndSwitcher(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	scanReposOpenDialogThroughMenu(t, h, rig)
	if !h.ui.HasText("Scan Location") {
		t.Fatalf("the dialog is missing its location choice; texts=%q", h.ui.Texts())
	}
	if folder, ok := h.ui.AccessByRole(ui.RoleTextField, "Folder"); !ok || !folder.Focused {
		t.Fatalf("the folder input is not focused when the dialog opens: %+v", folder)
	}
	assertMenuGateDisabled(t, rig)

	escapeCloses(t, h, func() bool { return !scanReposStateOf(h).open })
	for _, id := range []string{menuIDNewRepository, menuIDClone, menuIDAddLocalRepository, menuIDAddSSHRepository, menuIDScanRepositories, menuIDQuickLaunch} {
		if !rig.states[id] {
			t.Errorf("File item %q not enabled again after the scan dialog closed", id)
		}
	}

	scanReposOpenDialog(t, h)
	assertMenuGateDisabled(t, rig)
	closeDialog(t, h)
	if scanReposStateOf(h).open {
		t.Fatal("Cancel did not close the dialog")
	}
}

// Scanning a local tree finds the repositories exactly as the git layer
// reports them — down four levels, not into nested repositories, hidden
// folders or symbolic links — every one checked by default, and the row of
// the repository the list already holds disabled and marked In list.
func TestScanReposLocalScanResultsAndInList(t *testing.T) {
	root := scanReposTree(t)
	// The list already holds one repository the scan will find.
	existing := store.Repo{Kind: store.Local, Path: filepath.Join(root, "one"), Name: "one"}
	h := newTestApp(t, existing)

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)

	st := scanReposStateOf(h)
	var want []string
	for _, rel := range []string{"filegit", "four/x/y/deep4", "one", "three/deeper/repo deep", "two/nested repo"} {
		want = append(want, filepath.Join(root, filepath.FromSlash(rel)))
	}
	var got []string
	for _, row := range st.rows {
		got = append(got, row.path)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("scan rows = %q, want %q", got, want)
	}
	if !h.ui.HasText("Found 5 repositories in ") {
		t.Fatalf("results title missing; texts=%q", h.ui.Texts())
	}
	for _, rel := range []string{"filegit", "three/deeper/repo deep", "two/nested repo"} {
		box := scanReposCheck(t, h, rel)
		if !box.Checked || box.Disabled {
			t.Fatalf("row %q = checked %v disabled %v, want checked and enabled", rel, box.Checked, box.Disabled)
		}
	}
	one := scanReposCheck(t, h, "one")
	if one.Checked || !one.Disabled {
		t.Fatalf("the In list row = checked %v disabled %v, want unchecked and disabled", one.Checked, one.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("inner") || h.ui.HasText("hiddenrepo") || h.ui.HasText("deep5") {
		t.Fatalf("the scan listed repositories it must skip; texts=%q", h.ui.Texts())
	}
	if scanReposCheck(t, h, "Select All").Checked == false {
		t.Fatal("Select All is not checked with every addable row checked")
	}
	closeDialog(t, h)
}

// Select All unchecks every addable row when all are checked and checks
// them all when they are not, the primary button's count follows, and with
// nothing checked it is disabled.
func TestScanReposSelectAll(t *testing.T) {
	root := scanReposTree(t)
	existing := store.Repo{Kind: store.Local, Path: filepath.Join(root, "one"), Name: "one"}
	h := newTestApp(t, existing)

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)

	mustClick(t, h, "Select All")
	h.ui.Frame()
	for _, rel := range []string{"filegit", "three/deeper/repo deep", "two/nested repo"} {
		if scanReposCheck(t, h, rel).Checked {
			t.Fatalf("row %q still checked after Select All", rel)
		}
	}
	if scanReposCheck(t, h, "Select All").Checked {
		t.Fatal("Select All still checked with nothing checked")
	}
	if !h.ui.HasText("Add 0 Repositories") {
		t.Fatalf("the primary button does not count zero; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
		t.Fatalf("the zero-count Add button = %+v, want disabled", info)
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()

	// Scan again, uncheck one row, then Select All checks them all.
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)
	mustClick(t, h, "filegit")
	h.ui.Frame()
	if scanReposCheck(t, h, "filegit").Checked {
		t.Fatal("clicking the row's check box did not uncheck it")
	}
	if !h.ui.HasText("Add 3 Repositories") {
		t.Fatalf("the primary button does not count three; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Select All")
	h.ui.Frame()
	for _, rel := range []string{"filegit", "three/deeper/repo deep", "two/nested repo"} {
		if !scanReposCheck(t, h, rel).Checked {
			t.Fatalf("row %q not checked after Select All", rel)
		}
	}
	if scanReposCheck(t, h, "one").Checked {
		t.Fatal("Select All checked an In list row")
	}
	if !h.ui.HasText("Add 4 Repositories") {
		t.Fatalf("the primary button does not count the four addable rows; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}

// Adding a selection saves exactly the checked rows — with the working tree
// root TopLevel answered as their path and the folder name as their name —
// marks nothing opened, keeps the current repository open, writes nothing
// into the scanned folders, and a rescan shows the added rows as In list.
func TestScanReposAddAndRescanInList(t *testing.T) {
	root := scanReposTree(t)
	before := scanReposLocalTree(t, root)
	other := newGitRepo(t, "scan-current")
	other.CommitFile("a.txt", "one\n", "initial commit")
	h := newTestApp(t)
	h.openRepo(other.StoreRepo())
	h.drain()
	currentID := h.app.session.Meta().ID

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)

	// Uncheck everything but two rows, then add them.
	mustClick(t, h, "Select All")
	h.ui.Frame()
	mustClick(t, h, "one")
	h.ui.Frame()
	mustClick(t, h, "two/nested repo")
	h.ui.Frame()
	if !h.ui.HasText("Add 2 Repositories") {
		t.Fatalf("the primary button does not count two; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()

	if scanReposStateOf(h).open {
		t.Fatalf("the dialog stayed open after a clean add; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Added 2 repositories.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	type addedRepo struct {
		path, name string
	}
	var added []addedRepo
	for _, r := range h.store.Repos() {
		if r.Kind == store.Local && strings.HasPrefix(r.Path, root) {
			added = append(added, addedRepo{r.Path, r.Name})
		}
	}
	if len(added) != 2 {
		t.Fatalf("the store holds %v scan-added repositories, want exactly the two checked: %+v", len(added), h.store.Repos())
	}
	for _, wantRepo := range []addedRepo{
		{filepath.Join(root, "one"), "one"},
		{filepath.Join(root, "two", "nested repo"), "nested repo"},
	} {
		found := false
		for _, got := range added {
			if got == wantRepo {
				found = true
			}
		}
		if !found {
			t.Fatalf("%+v missing among the added %+v", wantRepo, added)
		}
	}
	for _, r := range h.store.Repos() {
		if strings.HasPrefix(r.Path, root) && !r.Opened.IsZero() {
			t.Fatalf("scan-added repository %+v is marked opened", r)
		}
	}
	if !h.app.session.HasRepo() || h.app.session.Meta().ID != currentID {
		t.Fatal("adding scanned repositories moved the open repository")
	}
	if after := scanReposLocalTree(t, root); after != before {
		t.Fatalf("local scanned folders changed\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// A rescan shows the added rows as In list.
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)
	for _, rel := range []string{"one", "two/nested repo"} {
		box := scanReposCheck(t, h, rel)
		if !box.Disabled {
			t.Fatalf("row %q not disabled after the add", rel)
		}
	}
	if box := scanReposCheck(t, h, "filegit"); box.Disabled || !box.Checked {
		t.Fatalf("row filegit = checked %v disabled %v, want a checked addable row", box.Checked, box.Disabled)
	}
	closeDialog(t, h)
}

// The repositories are saved at the working tree root TopLevel answers,
// not at the path the scan reported: scanning through a symbolic link
// stores the resolved paths, as opening the same folders directly would.
func TestScanReposAddUsesTopLevelResolution(t *testing.T) {
	real := scanReposTree(t)
	link := real + "-scan-link"
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink the scan root: %v", err)
	}
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, link)

	// The rows show the logical paths the scan walked.
	for _, row := range scanReposStateOf(h).rows {
		if !strings.HasPrefix(row.path, link) {
			t.Fatalf("row %q is not under the logical scan root %q", row.path, link)
		}
	}
	mustClick(t, h, "Select All")
	h.ui.Frame()
	mustClick(t, h, "one")
	h.ui.Frame()
	mustClick(t, h, "Add 1 Repository")
	h.ui.Frame()
	h.drain()

	if !h.ui.HasText("Added 1 repository.") {
		t.Fatalf("the singular added toast is missing; texts=%q", h.ui.Texts())
	}
	want := filepath.Join(real, "one")
	found := false
	for _, r := range h.store.Repos() {
		if strings.Contains(r.Path, "scan-link") {
			t.Fatalf("the repository was saved at the scan path instead of TopLevel's: %+v", r)
		}
		if r.Path == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("%q missing among %+v, want the path TopLevel answered", want, h.store.Repos())
	}
}

// Scanning through a symbolic link, adding the selection and scanning the
// same way again marks every added row In list: the list holds the physical
// paths TopLevel answered, while the rows come back along the link, and the
// comparison must still recognize them — with nothing left to check, the
// primary button is a disabled Add 0 Repositories. A repository created
// since the first scan stays checked and addable.
func TestScanReposRescanThroughSymlinkMarksInList(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the fixture parent: %v", err)
	}
	real := filepath.Join(parent, "scanreal")
	scanReposMkRepo(t, filepath.Join(real, "alpha"))
	scanReposMkRepo(t, filepath.Join(real, "beta"))
	link := filepath.Join(parent, "scanlink")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink the scan root: %v", err)
	}
	h := newTestApp(t)

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, link)
	for _, row := range scanReposStateOf(h).rows {
		if !strings.HasPrefix(row.path, link) {
			t.Fatalf("row %q is not under the logical scan root %q", row.path, link)
		}
	}
	if !h.ui.HasText("Add 2 Repositories") {
		t.Fatalf("the primary button does not count two; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Added 2 repositories.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	for _, r := range h.store.Repos() {
		if strings.Contains(r.Path, "scanlink") {
			t.Fatalf("the repository was saved at the scan path instead of TopLevel's: %+v", r)
		}
	}

	// Rescan the same folder the same way: both rows are the list's own
	// repositories under another spelling of their path.
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, link)
	for _, rel := range []string{"alpha", "beta"} {
		box := scanReposCheck(t, h, rel)
		if box.Checked || !box.Disabled {
			t.Fatalf("row %q = checked %v disabled %v after the rescan, want In list", rel, box.Checked, box.Disabled)
		}
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
		t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()

	// A repository created since the first scan is not in the list: it
	// stays checked and addable next to the two In list rows.
	scanReposMkRepo(t, filepath.Join(real, "gamma"))
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, link)
	if box := scanReposCheck(t, h, "gamma"); !box.Checked || box.Disabled {
		t.Fatalf("row gamma = checked %v disabled %v, want a checked addable row", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("Add 1 Repository") {
		t.Fatalf("the primary button does not count the one addable row; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}

// The scan marks In list however the list came to hold the repository: a
// stored physical path matches the rows of a scan through a symbolic link
// just as a stored logical path does.
func TestScanReposSymlinkScanMatchesStoredPaths(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the fixture parent: %v", err)
	}
	real := filepath.Join(parent, "scanreal")
	scanReposMkRepo(t, filepath.Join(real, "alpha"))
	scanReposMkRepo(t, filepath.Join(real, "beta"))
	link := filepath.Join(parent, "scanlink")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink the scan root: %v", err)
	}
	h := newTestApp(t,
		store.Repo{Kind: store.Local, Path: filepath.Join(real, "alpha"), Name: "alpha"},
		store.Repo{Kind: store.Local, Path: filepath.Join(link, "beta"), Name: "beta"},
	)

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, link)
	for _, rel := range []string{"alpha", "beta"} {
		box := scanReposCheck(t, h, rel)
		if box.Checked || !box.Disabled {
			t.Fatalf("row %q = checked %v disabled %v, want In list", rel, box.Checked, box.Disabled)
		}
	}
	closeDialog(t, h)
}

// scanReposRealRowPath re-roots a logical scan row at RealRoot without
// introducing double slashes at "/", losing spaces or newlines, or
// matching sibling folders that only share a string prefix with root.
func TestScanReposRealRowPath(t *testing.T) {
	cases := []struct {
		name     string
		realRoot string
		root     string
		rowPath  string
		want     string
	}{
		{"empty real root", "", "/tmp/link", "/tmp/link/alpha", ""},
		{"same root", "/tmp/real", "/tmp/real", "/tmp/real/alpha", ""},
		{"row is root", "/private/tmp/real", "/tmp/link", "/tmp/link", "/private/tmp/real"},
		{"normal subfolder", "/private/tmp/real", "/tmp/link", "/tmp/link/sub/alpha", "/private/tmp/real/sub/alpha"},
		{"root is slash", "/real", "/", "/alpha", "/real/alpha"},
		{"real root is slash", "/", "/link", "/link/alpha", "/alpha"},
		{"spaces and newline in row", "/private/tmp/real", "/tmp/link", "/tmp/link/sub dir/new\nline", "/private/tmp/real/sub dir/new\nline"},
		{"trailing newline in root", "/private/tmp/real\n", "/tmp/link\n", "/tmp/link\n/alpha", "/private/tmp/real\n/alpha"},
		{"sibling prefix outside root", "/private/tmp/real", "/tmp/link", "/tmp/link2/alpha", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scanReposRealRowPath(tc.realRoot, tc.root, tc.rowPath); got != tc.want {
				t.Fatalf("scanReposRealRowPath(%q, %q, %q) = %q, want %q", tc.realRoot, tc.root, tc.rowPath, got, tc.want)
			}
		})
	}
}

// Scanning a symbolic link that points directly to a repository (so the
// single row equals the scan root), adding it, and scanning the same link
// again from the File menu marks it In list and disables Add 0 Repositories.
func TestScanReposSymlinkRootIsRepoMarksInList(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the fixture parent: %v", err)
	}
	real := filepath.Join(parent, "realrepo")
	scanReposMkRepo(t, real)
	link := filepath.Join(parent, "linkrepo")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink the repo root: %v", err)
	}
	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, link)
	mustClick(t, h, "Add 1 Repository")
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Added 1 repository.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	repos := h.store.Repos()
	if len(repos) != 1 || repos[0].Path != real {
		t.Fatalf("stored repos = %+v, want single physical path %q", repos, real)
	}

	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, link)
	box := scanReposCheck(t, h, "linkrepo")
	if box.Checked || !box.Disabled {
		t.Fatalf("row linkrepo = checked %v disabled %v after rescan, want In list", box.Checked, box.Disabled)
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
		t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
	}
	closeDialog(t, h)
}

// A scanned folder whose .git pointer is broken is found by the scan like
// any other, but its check fails at Add time: it is listed with the reason,
// unchecked, while the rest of the selection joins the list.
func TestScanReposAddBrokenDotGitPointer(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve scan root: %v", err)
	}
	scanReposMkRepo(t, filepath.Join(root, "good"))
	if err := os.MkdirAll(filepath.Join(root, "broken"), 0o755); err != nil {
		t.Fatalf("mkdir broken: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "broken", ".git"), []byte("gitdir: ../missing\n"), 0o644); err != nil {
		t.Fatalf("write broken/.git: %v", err)
	}
	h := newTestApp(t)

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()

	st := scanReposStateOf(h)
	if !st.open {
		t.Fatal("the dialog closed with a failed check pending")
	}
	if !h.ui.HasText("Added 1 repository. 1 folder could not be added:") {
		t.Fatalf("the failure report is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("broken:") {
		t.Fatalf("the broken row's reason line is missing; texts=%q", h.ui.Texts())
	}
	if scanReposCheck(t, h, "broken").Checked {
		t.Fatal("the failed row is still checked")
	}
	if box := scanReposCheck(t, h, "good"); !box.Disabled {
		t.Fatal("the added row did not turn into In list")
	}
	var goodPaths int
	for _, r := range h.store.Repos() {
		if r.Path == filepath.Join(root, "good") {
			goodPaths++
		}
		if strings.Contains(r.Path, "broken") {
			t.Fatalf("the broken repository joined the list: %+v", r)
		}
	}
	if goodPaths != 1 {
		t.Fatalf("the good repository is in the list %d time(s), want 1", goodPaths)
	}
	closeDialog(t, h)
}

// A scan the limits cut short says so below the list, inside the dialog's
// visible area.
func TestScanReposTruncationNoticeVisible(t *testing.T) {
	root := scanReposTree(t)
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		scan, err := git.FindRepositories(ctx, ex, opts)
		scan.Truncated = true
		return scan, err
	})
	h := newTestApp(t)

	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)

	notice := "The scan stopped at 500 repositories or 20,000 folders."
	if !h.ui.HasText(notice) {
		t.Fatalf("the truncation notice is missing; texts=%q", h.ui.Texts())
	}
	info, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Scan Truncation")
	if !ok {
		t.Fatalf("no live region for the truncation notice; texts=%q", h.ui.Texts())
	}
	if info.Bounds.W <= 0 || info.Bounds.H <= 0 {
		t.Fatalf("the truncation notice is not visible: bounds %+v", info.Bounds)
	}
	if info.Bounds.Y+info.Bounds.H > 800 {
		t.Fatalf("the truncation notice ends at %v, outside the window", info.Bounds.Y+info.Bounds.H)
	}
	closeDialog(t, h)
}

// A folder that is not absolute, does not exist or is not a folder never
// starts a scan: the dialog shows the error on the location form instead.
func TestScanReposScanErrors(t *testing.T) {
	h := newTestApp(t)
	scanReposOpenDialog(t, h)

	retype := func(s string) {
		t.Helper()
		focusField(t, h, "Folder")
		h.ui.Key(ui.Cmd, ui.KeyA)
		h.ui.Type(s)
		h.ui.Frame()
	}

	scanReposScan(t, h, "relative/path")
	h.drain()
	if !h.ui.HasText("Enter an absolute folder path.") {
		t.Fatalf("relative input: texts=%q", h.ui.Texts())
	}
	if scanReposStateOf(h).step != scanStepChoose {
		t.Fatal("a relative input reached the results")
	}

	missing := filepath.Join(t.TempDir(), "no-such-folder")
	retype(missing)
	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText(missing + " does not exist.") {
		t.Fatalf("missing folder: texts=%q", h.ui.Texts())
	}
	if scanReposStateOf(h).step != scanStepChoose {
		t.Fatal("a missing folder reached the results")
	}

	file := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
		t.Fatalf("write plain file: %v", err)
	}
	retype(file)
	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("not a folder") {
		t.Fatalf("a plain file: texts=%q", h.ui.Texts())
	}
	if scanReposStateOf(h).step != scanStepChoose {
		t.Fatal("a plain file reached the results")
	}
	closeDialog(t, h)
}

// scanReposBlockingScan substitutes a scan that reports its start and then
// blocks until its context ends, answering the context's error. started is
// never closed twice: the dialog runs one scan at a time.
func scanReposBlockingScan(t *testing.T) (started chan struct{}, errs chan error) {
	t.Helper()
	started = make(chan struct{})
	errs = make(chan error, 1)
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		close(started)
		<-ctx.Done()
		err := ctx.Err()
		errs <- err
		return git.RepoScan{}, err
	})
	return started, errs
}

// scanReposWaitStarted waits for the substituted scan to start without
// sleeping: the queue drains the worker's start either way, so the scan
// either starts soon or the test times out in drain.
func scanReposWaitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(queueTimeout):
		t.Fatal("the scan did not start")
	}
}

// Stop cancels the running scan — the scan function's context ends — and
// the form returns to the location step saying the scan stopped, with the
// folder still in the input.
func TestScanReposStopCancelsScan(t *testing.T) {
	// Keep the deadline short so a regression that forgets to cancel ctx
	// fails promptly instead of holding cleanup open for 60 seconds.
	scanReposStubTimeout(t, 2*time.Second)
	started, errs := scanReposBlockingScan(t)
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScan(t, h, "/tmp")
	scanReposWaitStarted(t, started)

	st := scanReposStateOf(h)
	if st.step != scanStepScanning || !st.busy {
		t.Fatalf("the scan is not running: step %d busy %v", st.step, st.busy)
	}
	if info, ok := h.ui.AccessByRole(ui.RoleTextField, "Folder"); !ok || !info.Disabled {
		t.Fatalf("the folder input is not locked while scanning: %+v", info)
	}
	if !h.ui.HasText("Scanning…") {
		t.Fatalf("the scanning status is missing; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Stop")
	h.ui.Frame()
	select {
	case err := <-errs:
		if err != context.Canceled {
			t.Fatalf("the scan's context ended with %v, want canceled", err)
		}
	case <-time.After(queueTimeout):
		t.Fatal("Stop did not cancel the scan")
	}
	st = scanReposStateOf(h)
	if st.step != scanStepChoose || st.busy {
		t.Fatalf("after Stop: step %d busy %v, want the location form", st.step, st.busy)
	}
	if !h.ui.HasText("Scan stopped.") {
		t.Fatalf("the stopped note is missing; texts=%q", h.ui.Texts())
	}
	if st.folder != "/tmp" {
		t.Fatalf("the folder input = %q after Stop, want /tmp", st.folder)
	}
	closeDialog(t, h)
}

// scanReposCancelScanCase runs one canceling gesture — Escape or the
// Cancel button — over a running scan and checks the scan's context ends
// and the dialog closes.
func scanReposCancelScanCase(t *testing.T, name string, cancel func(t *testing.T, h *testHarness)) {
	t.Run(name, func(t *testing.T) {
		scanReposStubTimeout(t, 2*time.Second)
		started, errs := scanReposBlockingScan(t)
		h := newTestApp(t)
		scanReposOpenDialog(t, h)
		scanReposScan(t, h, "/tmp")
		scanReposWaitStarted(t, started)

		cancel(t, h)
		h.ui.Frame()
		select {
		case err := <-errs:
			if err != context.Canceled {
				t.Fatalf("the scan's context ended with %v, want canceled", err)
			}
		case <-time.After(queueTimeout):
			t.Fatalf("%s did not cancel the scan", name)
		}
		if scanReposStateOf(h).open {
			t.Fatalf("%s left the dialog open", name)
		}
		h.drain()
	})
}

// Escape and Cancel both close the dialog of a running scan, canceling it.
func TestScanReposEscapeAndCancelCancelScan(t *testing.T) {
	scanReposCancelScanCase(t, "escape", func(t *testing.T, h *testHarness) {
		h.ui.Key(0, ui.KeyEscape)
	})
	scanReposCancelScanCase(t, "cancel_button", func(t *testing.T, h *testHarness) {
		if err := h.ui.Click("Cancel"); err != nil {
			t.Fatalf("click Cancel: %v", err)
		}
	})
}

// The answer of a scan the user abandoned never overwrites the results of
// the scan that followed it.
func TestScanReposStaleResultsDiscarded(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		if calls.Add(1) == 1 {
			// The first scan blocks past its cancellation — an abandoned
			// scan answering late — and then reports as if it finished.
			<-release
			return git.RepoScan{Root: "/stale", Repos: []string{"/stale/repo"}}, nil
		}
		return git.RepoScan{Root: "/fresh"}, nil
	})
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScan(t, h, "/tmp")

	// The first scan is in flight. Stop abandons it; the scan that follows
	// answers with no repositories at all.
	mustClick(t, h, "Stop")
	h.ui.Frame()
	focusField(t, h, "Folder")
	h.ui.Key(ui.Cmd, ui.KeyA)
	h.ui.Type("/var")
	h.ui.Frame()
	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v", err)
	}
	h.ui.Frame()
	// The second scan's completion is the only callback the workers post:
	// the first scan still blocks, so draining would wait for it. Run
	// exactly the one answer that is due.
	h.queue.RunNext(t)
	h.ui.Frame()
	st := scanReposStateOf(h)
	if st.step != scanStepResults || len(st.rows) != 0 {
		t.Fatalf("the second scan = step %d rows %d, want empty results", st.step, len(st.rows))
	}
	if !h.ui.HasText("No repositories found in /fresh.") {
		t.Fatalf("the fresh results are missing; texts=%q", h.ui.Texts())
	}

	// The stale answer arrives late: the results stay the second scan's.
	close(release)
	h.drain()
	h.ui.Frame()
	st = scanReposStateOf(h)
	if st.step != scanStepResults || len(st.rows) != 0 {
		t.Fatalf("the stale scan overwrote the results: step %d rows %+v", st.step, st.rows)
	}
	if h.ui.HasText("/stale/repo") {
		t.Fatalf("the stale scan's rows showed up; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}

// A scan that outlasts its deadline ends with the timeout's guidance on the
// location form.
func TestScanReposScanTimeout(t *testing.T) {
	scanReposStubTimeout(t, 100*time.Millisecond)
	started, _ := scanReposBlockingScan(t)
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScan(t, h, "/tmp")
	scanReposWaitStarted(t, started)
	h.drain()

	st := scanReposStateOf(h)
	if st.step != scanStepChoose {
		t.Fatalf("a timed-out scan reached step %d", st.step)
	}
	if !h.ui.HasText("The scan took longer than 60 seconds. Choose a folder with fewer subfolders.") {
		t.Fatalf("the timeout guidance is missing; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}

// Canceling the dialog while the Add checks run adds nothing at all: the
// completion that would save the batch is dropped with the dialog.
func TestScanReposCancelDuringCheckAddsNothing(t *testing.T) {
	root := scanReposTree(t)
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)

	h.queue.PauseWorkers()
	mustClick(t, h, "Add 5 Repositories")
	h.ui.Frame()
	checkWorker := h.queue.WaitWorker(t)
	st := scanReposStateOf(h)
	if !st.checking {
		t.Fatal("the checks did not start")
	}
	if !h.ui.HasText("Checking 0 of 5…") {
		t.Fatalf("the checking progress is missing; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Cancel")
	h.ui.Frame()
	if scanReposStateOf(h).open {
		t.Fatal("Cancel during the checks left the dialog open")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(checkWorker)
	h.drain()
	for _, r := range h.store.Repos() {
		if strings.HasPrefix(r.Path, root) {
			t.Fatalf("a canceled check still added %+v", r)
		}
	}
	if h.ui.HasText("Added ") {
		t.Fatalf("a canceled check still toasted; texts=%q", h.ui.Texts())
	}
}

// ⌘↩ scans on the location form and adds on the results page, the results
// focus lands on the first row's check box, and Space toggles it. While the
// scan runs ⌘↩ does nothing, so it never stops the scan by accident.
func TestScanReposKeyboardScanAddAndSpaceToggle(t *testing.T) {
	root := scanReposTree(t)
	h := newTestApp(t)
	scanReposOpenDialog(t, h)

	h.ui.Type(root)
	h.ui.Frame()
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	st := scanReposStateOf(h)
	if st.step != scanStepScanning && st.step != scanStepResults {
		t.Fatalf("⌘↩ did not start the scan: step %d", st.step)
	}

	// While the scan runs ⌘↩ must not stop it. Hold the scan's worker and
	// press the key: the scan is provably in flight here, so the key either
	// stays silent or fails the test.
	if st.step == scanStepScanning {
		h.ui.Key(ui.Cmd, ui.KeyEnter)
		h.ui.Frame()
	}
	h.drain()
	st = scanReposStateOf(h)
	if st.step != scanStepResults {
		t.Fatalf("the scan did not finish after ⌘↩ during it: step %d note %q", st.step, st.note)
	}
	if h.ui.HasText("Scan stopped.") {
		t.Fatal("⌘↩ during the scan stopped it")
	}

	// Focus is on the first row's check box: Space unchecks it.
	first := scanReposCheck(t, h, "filegit")
	if !first.Focused {
		t.Fatalf("the first row's check box is not focused: %+v", first)
	}
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	if scanReposCheck(t, h, "filegit").Checked {
		t.Fatal("Space did not uncheck the focused row")
	}
	if !h.ui.HasText("Add 4 Repositories") {
		t.Fatalf("the count did not follow the toggle; texts=%q", h.ui.Texts())
	}

	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if scanReposStateOf(h).open {
		t.Fatalf("⌘↩ did not add; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Added 4 repositories.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	for _, r := range h.store.Repos() {
		if strings.HasSuffix(r.Path, "filegit") {
			t.Fatalf("the unchecked row was added: %+v", r)
		}
	}
}

// Choose… runs the folder picker of the form and writes the chosen folder
// into the input.
func TestScanReposChooseWritesFolderIntoInput(t *testing.T) {
	picked := filepath.Join(t.TempDir(), "picked folder")
	if err := os.MkdirAll(picked, 0o755); err != nil {
		t.Fatalf("mkdir picked: %v", err)
	}
	stubPickLocalFolder(t, func() (string, error) { return picked, nil })
	h := newTestApp(t)
	scanReposOpenDialog(t, h)

	mustClick(t, h, "Choose…")
	h.ui.Frame()
	h.drain()
	if got := scanReposStateOf(h).folder; got != picked {
		t.Fatalf("the folder input = %q after the picker, want %q", got, picked)
	}
	closeDialog(t, h)
}

// scanReposStartLoopback starts a loopback sshd with its ssh wrapper on
// PATH, as loopbackSSHRepo arranges, without creating a repository.
func scanReposStartLoopback(t *testing.T) *sshtest.Target {
	t.Helper()
	srv := sshtest.StartLoopback(t)
	if binDir := srv.BinDir(); binDir != "" {
		if pathEnv := os.Getenv("PATH"); pathEnv != "" {
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+pathEnv)
		} else {
			t.Setenv("PATH", binDir)
		}
	}
	return srv
}

// scanReposServerRepo creates a Git repository with one commit at the
// absolute path dir on the server, in one shell script.
func scanReposServerRepo(t *testing.T, srv *sshtest.Target, dir string) {
	t.Helper()
	script := `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
mkdir -p -- ` + git.ShellQuote(dir) + `
cd ` + git.ShellQuote(dir) + `
git init -q
git symbolic-ref HEAD refs/heads/main
git config user.name 'Branchline Test'
git config user.email test@branchline.invalid
printf 'one\n' > a.txt
git add a.txt
git commit -q -m 'initial commit'
`
	srv.RunShell(t, script)
}

// scanReposServerTree lists everything below dir on the server, as the
// before-and-after comparison of the scan's read-only promise.
func scanReposServerTree(t *testing.T, srv *sshtest.Target, dir string) string {
	t.Helper()
	return srv.RunShell(t, "cd "+git.ShellQuote(dir)+" && find . | sort")
}

// The Server Folder input of the scan dialog carries the same host menu and
// folder browser as the other SSH forms: Hosts opens the alias menu, and
// choosing a folder in the browser writes its address back into the input.
func TestScanReposSSHBrowseWritesAddressBackLoopbackSSH(t *testing.T) {
	srv := scanReposStartLoopback(t)
	base := srv.TempDir(t, "scanbrowse")
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return srv.Repo(t, meta.Path)
	}

	scanReposOpenDialog(t, h)
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type(srv.Address(base))
	h.ui.Frame()

	// The host menu opens from this input, too.
	if err := h.ui.Click("Hosts"); err != nil {
		t.Fatalf("click Hosts: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.ui.Frame()
	if menu := h.ui.Menu(); len(menu) != 1 || menu[0] != "No hosts in ~/.ssh/config" {
		t.Fatalf("host menu = %q, want the empty-configuration explanation", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Choose Folder on ") {
		t.Fatalf("the folder browser did not open; texts=%q", h.ui.Texts())
	}
	// ⌘↩ chooses the folder on display: the input becomes its address.
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	if got := scanReposStateOf(h).serverFolder; got != srv.Address(base) {
		t.Fatalf("server folder after the browser = %q, want %q", got, srv.Address(base))
	}

	// Tab from the server folder lands in the identity field: the Hosts
	// and Browse buttons are no tab stops.
	focusField(t, h, "Server Folder")
	h.ui.Key(0, ui.KeyTab)
	h.ui.Frame()
	if identity, ok := h.ui.AccessByRole(ui.RoleTextField, "Identity file (optional)"); !ok || !identity.Focused {
		t.Fatalf("Tab did not move into the identity field: %+v; texts=%q", identity, h.ui.Texts())
	}

	// Opening the browser again and pressing Escape closes only the browser,
	// leaving the scan dialog open; Escape a second time closes the dialog.
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("reopen Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Choose Folder on ") {
		t.Fatalf("the folder browser did not reopen; texts=%q", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if h.ui.HasText("Choose Folder on ") {
		t.Fatal("Escape did not close the folder browser")
	}
	if !scanReposStateOf(h).open {
		t.Fatal("Escape over the folder browser also closed the scan dialog")
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if scanReposStateOf(h).open {
		t.Fatal("Escape did not close the scan dialog")
	}
}

// Over a real loopback sshd the scan finds the server's repositories —
// names with spaces and non-ASCII letters among them — the checked ones
// join the list as SSH repositories with the form's connection fields, not
// a single file on the server changes, and one of them opens with its
// history loading.
func TestScanReposLoopbackSSH(t *testing.T) {
	srv := scanReposStartLoopback(t)
	root := srv.TempDir(t, "scan")
	for _, rel := range []string{"alpha one", "グループ/beta", "nested/deep/gamma"} {
		scanReposServerRepo(t, srv, root+"/"+rel)
	}
	before := scanReposServerTree(t, srv, root)

	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return srv.Repo(t, meta.Path)
	}

	scanReposOpenDialog(t, h)
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type(srv.Address(root))
	h.ui.Key(0, ui.KeyTab)
	h.ui.Frame()
	h.ui.Type(srv.Identity)
	h.ui.Frame()

	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	st := scanReposStateOf(h)
	if st.step != scanStepResults {
		t.Fatalf("the SSH scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
	}
	if len(st.rows) != 3 {
		t.Fatalf("the SSH scan found %d repositories, want 3: %+v", len(st.rows), st.rows)
	}
	if !h.ui.HasText("alpha one") || !h.ui.HasText("グループ/beta") || !h.ui.HasText("nested/deep/gamma") {
		t.Fatalf("repository rows missing; texts=%q", h.ui.Texts())
	}

	// Uncheck gamma, add the other two.
	mustClick(t, h, "nested/deep/gamma")
	h.ui.Frame()
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()

	if scanReposStateOf(h).open {
		t.Fatalf("the dialog stayed open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Added 2 repositories.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	type sshRepo struct {
		host, user, identity, path string
		port                       int
	}
	var added []sshRepo
	for _, r := range h.store.Repos() {
		if r.Kind != store.SSH {
			t.Fatalf("a scan-added repository is not SSH: %+v", r)
		}
		added = append(added, sshRepo{r.Host, r.User, r.Identity, r.Path, r.Port})
	}
	if len(added) != 2 {
		t.Fatalf("added %+v, want exactly two SSH repositories", added)
	}
	for _, got := range added {
		if got.host != srv.Host || got.user != srv.User || got.port != srv.Port || got.identity != srv.Identity {
			t.Fatalf("the connection fields did not survive: %+v, want host %q user %q port %d identity %q",
				got, srv.Host, srv.User, srv.Port, srv.Identity)
		}
	}
	var paths []string
	for _, got := range added {
		paths = append(paths, got.path)
	}
	alpha := root + "/alpha one"
	beta := root + "/グループ/beta"
	for _, want := range []string{alpha, beta} {
		found := false
		for _, p := range paths {
			if p == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q missing among the added paths %q", want, paths)
		}
	}

	// The scan and the checks only read: the server's tree is unchanged.
	if after := scanReposServerTree(t, srv, root); after != before {
		t.Fatalf("the server's files changed\nbefore:\n%s\nafter:\n%s", before, after)
	}

	// Opening one of them through the switcher loads its history.
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("alpha one"); err != nil {
		t.Fatalf("select alpha one in the switcher: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if !h.app.session.HasRepo() {
		t.Fatal("no repository open after selecting the scanned one")
	}
	meta := h.app.session.Meta()
	if meta.Kind != store.SSH || meta.Path != alpha {
		t.Fatalf("opened meta = %+v, want the SSH repository at %q", meta, alpha)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("the scanned repository's snapshot failed: %v", err)
	}
	snap := h.app.session.Snapshot()
	if len(snap.Commits) == 0 {
		t.Fatal("the scanned repository's history is empty")
	}
	wantHead := srv.RunGit(t, alpha, "rev-parse", "HEAD")
	if snap.Status.Head != wantHead {
		t.Fatalf("history HEAD = %q, want %q", snap.Status.Head, wantHead)
	}
	if fmt.Sprint(snap.Commits[0].Subject) != "initial commit" {
		t.Fatalf("first commit subject = %q, want initial commit", snap.Commits[0].Subject)
	}
}

// Over a real loopback sshd a scan whose root lies behind a symbolic link
// on the server adds its repositories at the physical paths TopLevel
// answers, and scanning the same link again marks them In list: nothing
// stays checked, and the primary button is a disabled Add 0 Repositories.
func TestScanReposRescanThroughSymlinkLoopbackSSH(t *testing.T) {
	srv := scanReposStartLoopback(t)
	real := srv.TempDir(t, "scanlink")
	for _, rel := range []string{"alpha", "beta"} {
		scanReposServerRepo(t, srv, real+"/"+rel)
	}
	link := real + "-link"
	srv.RunShell(t, "ln -s "+git.ShellQuote(real)+" "+git.ShellQuote(link))
	t.Cleanup(func() {
		srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
	})

	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return srv.Repo(t, meta.Path)
	}

	scanServer := func() {
		t.Helper()
		scanReposOpenDialog(t, h)
		if err := h.ui.Click("SSH Server"); err != nil {
			t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.ui.Type(srv.Address(link))
		h.ui.Key(0, ui.KeyTab)
		h.ui.Frame()
		h.ui.Type(srv.Identity)
		h.ui.Frame()
		if err := h.ui.Click("Scan"); err != nil {
			t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		st := scanReposStateOf(h)
		if st.step != scanStepResults {
			t.Fatalf("the SSH scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
		}
	}

	scanServer()
	st := scanReposStateOf(h)
	if len(st.rows) != 2 {
		t.Fatalf("the SSH scan found %d repositories, want 2: %+v", len(st.rows), st.rows)
	}
	for _, row := range st.rows {
		if !strings.HasPrefix(row.path, link) {
			t.Fatalf("row %q is not under the logical scan root %q", row.path, link)
		}
	}
	if !h.ui.HasText("Add 2 Repositories") {
		t.Fatalf("the primary button does not count two; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Added 2 repositories.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	for _, r := range h.store.Repos() {
		if strings.Contains(r.Path, "-link") {
			t.Fatalf("the repository was saved at the scan path instead of TopLevel's: %+v", r)
		}
	}

	scanServer()
	for _, rel := range []string{"alpha", "beta"} {
		box := scanReposCheck(t, h, rel)
		if box.Checked || !box.Disabled {
			t.Fatalf("row %q = checked %v disabled %v after the rescan, want In list", rel, box.Checked, box.Disabled)
		}
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
		t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
	}
	closeDialog(t, h)
}

// Canceling or pressing Escape while Add checks are running cancels the
// in-flight checks, prevents queued rows beyond the 4-worker limit from ever
// starting, adds nothing, and leaves dialog state untouched after close.
func TestScanReposCancelDuringCheckStopsQueuedChecks(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel func(t *testing.T, h *testHarness)
	}{
		{
			name: "cancel_button",
			cancel: func(t *testing.T, h *testHarness) {
				mustClick(t, h, "Cancel")
			},
		},
		{
			name: "escape",
			cancel: func(t *testing.T, h *testHarness) {
				h.ui.Key(0, ui.KeyEscape)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const totalRows = 12
			repos := make([]string, totalRows)
			for i := range totalRows {
				repos[i] = fmt.Sprintf("/fake/root/repo-%02d", i)
			}
			scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
				return git.RepoScan{Root: "/fake/root", Repos: repos}, nil
			})

			entered := make(chan struct{}, totalRows)
			release := make(chan struct{})
			var releaseOnce sync.Once
			t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

			var started, canceled, cur, maxConc atomic.Int32
			scanReposStubTopLevel(t, func(ctx context.Context, r *git.Repo) (string, error) {
				n := cur.Add(1)
				defer cur.Add(-1)
				for {
					prev := maxConc.Load()
					if n <= prev || maxConc.CompareAndSwap(prev, n) {
						break
					}
				}
				started.Add(1)
				entered <- struct{}{}
				select {
				case <-ctx.Done():
					canceled.Add(1)
					return "", ctx.Err()
				case <-release:
					return r.Exec.Describe(), nil
				}
			})

			h := newTestApp(t)
			scanReposOpenDialog(t, h)
			scanReposScanAndWait(t, h, "/fake/root")
			mustClick(t, h, fmt.Sprintf("Add %d Repositories", totalRows))
			h.ui.Frame()

			for range scanReposCheckWorkers {
				select {
				case <-entered:
				case <-time.After(queueTimeout):
					t.Fatalf("only %d checks started, want %d", started.Load(), scanReposCheckWorkers)
				}
			}

			// Plain Enter and ⌘↩ do nothing while checks are in flight.
			h.ui.Key(0, ui.KeyEnter)
			h.ui.Frame()
			h.ui.Key(ui.Cmd, ui.KeyEnter)
			h.ui.Frame()
			if st := scanReposStateOf(h); !st.open || !st.checking {
				t.Fatalf("Enter or ⌘↩ disrupted running checks: open=%v checking=%v", st.open, st.checking)
			}

			tc.cancel(t, h)
			h.ui.Frame()
			h.drain()

			if got := started.Load(); got != scanReposCheckWorkers {
				t.Fatalf("started %d checks after %s, want at most %d (queued checks must not start)", got, tc.name, scanReposCheckWorkers)
			}
			if got := maxConc.Load(); got > scanReposCheckWorkers {
				t.Fatalf("concurrent checks reached %d, want <= %d", got, scanReposCheckWorkers)
			}
			if got := canceled.Load(); got != scanReposCheckWorkers {
				t.Fatalf("canceled %d in-flight checks, want %d", got, scanReposCheckWorkers)
			}
			st := scanReposStateOf(h)
			if st.open || st.checking || st.checkDone != 0 || st.addedNote != "" || len(st.failures) != 0 {
				t.Fatalf("closed dialog state was mutated: open=%v checking=%v done=%d addedNote=%q failures=%d",
					st.open, st.checking, st.checkDone, st.addedNote, len(st.failures))
			}
			if len(h.store.Repos()) != 0 {
				t.Fatalf("canceled add saved repositories: %+v", h.store.Repos())
			}
			if h.app.toast != "" {
				t.Fatalf("canceled add set toast %q", h.app.toast)
			}
		})
	}
}

// Hundreds of check failures keep the results dialog inside the window with
// a scrollable capped failure list, leaving the footer buttons visible and
// clickable.
func TestScanReposLongFailureListBounded(t *testing.T) {
	const totalRows = 200
	repos := make([]string, totalRows)
	for i := range totalRows {
		repos[i] = fmt.Sprintf("/fake/many/repo-%03d", i)
	}
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		return git.RepoScan{Root: "/fake/many", Repos: repos}, nil
	})
	scanReposStubTopLevel(t, func(ctx context.Context, r *git.Repo) (string, error) {
		return "", errors.New("fatal: not a git repository")
	})

	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, "/fake/many")
	mustClick(t, h, fmt.Sprintf("Add %d Repositories", totalRows))
	h.ui.Frame()
	h.drain()

	if !scanReposStateOf(h).open {
		t.Fatal("dialog closed despite failed checks")
	}
	if !h.ui.HasText("Added 0 repositories. 200 folders could not be added:") {
		t.Fatalf("failure header missing; texts=%q", h.ui.Texts())
	}
	wantMore := fmt.Sprintf("and %d more", totalRows-scanReposMaxFailureLines)
	if !h.ui.HasText(wantMore) {
		t.Fatalf("overflow summary %q missing; texts=%q", wantMore, h.ui.Texts())
	}
	if !h.ui.HasText("repo-000:") {
		t.Fatalf("first failure line missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("repo-199:") {
		t.Fatal("uncapped failure list rendered row 199")
	}

	dlg, ok := h.ui.AccessByRole(ui.RoleDialog, "Scan for Repositories")
	if !ok {
		t.Fatal("dialog accessibility node missing")
	}
	if dlg.Bounds.Y < 0 || dlg.Bounds.Y+dlg.Bounds.H > 800 {
		t.Fatalf("dialog overflowed the 800px window: bounds=%+v", dlg.Bounds)
	}
	for _, btn := range []string{"Cancel", "Back"} {
		info, ok := h.ui.AccessByRole(ui.RoleButton, btn)
		if !ok {
			t.Fatalf("button %q missing", btn)
		}
		if info.Bounds.Y < 0 || info.Bounds.Y+info.Bounds.H > 800 {
			t.Fatalf("button %q pushed outside window: bounds=%+v", btn, info.Bounds)
		}
	}
	mustClick(t, h, "Back")
	h.ui.Frame()
	if scanReposStateOf(h).step != scanStepChoose {
		t.Fatalf("Back from long failure list left step %d, want choose", scanReposStateOf(h).step)
	}
	closeDialog(t, h)
}

// Plain Enter submits inside the Folder input, plain Enter and ⌘↩ do nothing
// while a scan runs (including after clicking Scan with the mouse) while Tab
// and Escape still work, and Back returns from results with the local and SSH
// inputs preserved.
func TestScanReposBackPreservesInputsAndEnterBehavior(t *testing.T) {
	scanReposStubTimeout(t, 2*time.Second)

	// 1. Enter in the Folder input starts the scan; Enter and ⌘↩ during the
	// scan do not stop it; Escape cancels and closes.
	started, errs := scanReposBlockingScan(t)
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	h.ui.Type("/tmp")
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	scanReposWaitStarted(t, started)

	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	st := scanReposStateOf(h)
	if st.step != scanStepScanning || !st.busy {
		t.Fatalf("Enter or ⌘↩ stopped a scan started by Enter: step=%d busy=%v note=%q", st.step, st.busy, st.note)
	}
	h.ui.Key(0, ui.KeyTab)
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	select {
	case err := <-errs:
		if err != context.Canceled {
			t.Fatalf("Escape ended scan with %v, want canceled", err)
		}
	case <-time.After(queueTimeout):
		t.Fatal("Escape after Tab did not cancel the scan")
	}
	h.drain()

	// 2. Clicking Scan with the mouse must not leave focus on Stop so that a
	// plain Enter press immediately stops the scan.
	started2, errs2 := scanReposBlockingScan(t)
	scanReposOpenDialog(t, h)
	scanReposScan(t, h, "/tmp")
	scanReposWaitStarted(t, started2)
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	st = scanReposStateOf(h)
	if st.step != scanStepScanning || !st.busy {
		t.Fatalf("plain Enter after mouse-clicking Scan triggered Stop: step=%d busy=%v note=%q", st.step, st.busy, st.note)
	}
	mustClick(t, h, "Stop")
	h.ui.Frame()
	select {
	case err := <-errs2:
		if err != context.Canceled {
			t.Fatalf("Stop ended scan with %v, want canceled", err)
		}
	case <-time.After(queueTimeout):
		t.Fatal("Stop did not cancel the scan")
	}
	h.drain()

	// 3. Back from results preserves both local and SSH inputs.
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		return git.RepoScan{Root: "/tmp/projects", Repos: []string{"/tmp/projects/a"}}, nil
	})
	focusField(t, h, "Folder")
	h.ui.Key(ui.Cmd, ui.KeyA)
	h.ui.Type("/tmp/projects")
	h.ui.Frame()
	mustClick(t, h, "Scan")
	h.ui.Frame()
	h.drain()
	if scanReposStateOf(h).step != scanStepResults {
		t.Fatalf("local scan did not reach results: step=%d err=%q", scanReposStateOf(h).step, scanReposStateOf(h).err)
	}
	mustClick(t, h, "Back")
	h.ui.Frame()
	st = scanReposStateOf(h)
	if st.step != scanStepChoose || st.folder != "/tmp/projects" {
		t.Fatalf("after local Back: step=%d folder=%q, want choose and /tmp/projects", st.step, st.folder)
	}

	mustClick(t, h, "SSH Server")
	h.ui.Frame()
	h.ui.Type("alice@example.test:/srv/repos")
	h.ui.Key(0, ui.KeyTab)
	h.ui.Frame()
	h.ui.Type("~/.ssh/id_scan_test")
	h.ui.Frame()
	mustClick(t, h, "Scan")
	h.ui.Frame()
	h.drain()
	if scanReposStateOf(h).step != scanStepResults {
		t.Fatalf("SSH scan did not reach results: step=%d err=%q", scanReposStateOf(h).step, scanReposStateOf(h).err)
	}
	mustClick(t, h, "Back")
	h.ui.Frame()
	st = scanReposStateOf(h)
	if st.step != scanStepChoose || st.location != cloneSSHServer ||
		st.serverFolder != "alice@example.test:/srv/repos" || st.serverIdentity != "~/.ssh/id_scan_test" {
		t.Fatalf("after SSH Back: step=%d loc=%d folder=%q identity=%q",
			st.step, st.location, st.serverFolder, st.serverIdentity)
	}
	closeDialog(t, h)
}

// When saving the repository list fails during Add, the dialog stays open
// with the save error and nothing is added in memory or on disk.
func TestScanReposSaveFailureRollsBackInDialog(t *testing.T) {
	root := scanReposTree(t)
	h := newTestApp(t)
	scanReposOpenDialog(t, h)
	scanReposScanAndWait(t, h, root)

	// Block the atomic temp file the store writes on save.
	blocker := h.store.Path() + ".tmp"
	if err := os.Mkdir(blocker, 0o700); err != nil {
		t.Fatalf("block store save: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(blocker) })

	mustClick(t, h, "Select All")
	h.ui.Frame()
	mustClick(t, h, "one")
	h.ui.Frame()
	mustClick(t, h, "two/nested repo")
	h.ui.Frame()
	mustClick(t, h, "Add 2 Repositories")
	h.ui.Frame()
	h.drain()

	if !scanReposStateOf(h).open {
		t.Fatal("dialog closed after a failed store save")
	}
	if !h.ui.HasText("Cannot save the repository list:") {
		t.Fatalf("save failure message missing; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != 0 {
		t.Fatalf("failed save left repositories in memory: %+v", h.store.Repos())
	}
	disk, err := store.Open(h.store.Path())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if len(disk.Repos()) != 0 {
		t.Fatalf("failed save wrote repositories to disk: %+v", disk.Repos())
	}
	closeDialog(t, h)
}

// scanReposSymlinkFixture builds a local directory tree with a resolved
// physical root, a symbolic link pointing to it, and one repository per name.
func scanReposSymlinkFixture(t *testing.T, names ...string) (real, link string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the fixture parent: %v", err)
	}
	real = filepath.Join(parent, "real")
	for _, name := range names {
		scanReposMkRepo(t, filepath.Join(real, name))
	}
	link = filepath.Join(parent, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink the scan root: %v", err)
	}
	return real, link
}

// scanReposFillSSHForm switches the open scan dialog to SSH Server, enters the
// server folder address and optional identity file, leaving the form ready to
// click Scan.
func scanReposFillSSHForm(t *testing.T, h *testHarness, addr, identity string) {
	t.Helper()
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type(addr)
	if identity != "" {
		h.ui.Key(0, ui.KeyTab)
		h.ui.Frame()
		h.ui.Type(identity)
	}
	h.ui.Frame()
}

// scanReposClickScanAndWait clicks Scan, drains background work, and requires
// the dialog to land on the results step.
func scanReposClickScanAndWait(t *testing.T, h *testHarness) *scanReposUIState {
	t.Helper()
	if err := h.ui.Click("Scan"); err != nil {
		t.Fatalf("click Scan: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	st := scanReposStateOf(h)
	if st.step != scanStepResults {
		t.Fatalf("the scan did not reach the results: step %d err %q; texts=%q", st.step, st.err, h.ui.Texts())
	}
	return st
}

// The reverse direction of the symlink comparison: the repository list can
// hold a path in its symbolic-link spelling — older data, a moved folder
// with a link left behind — while the scan walks the physical tree. The row
// of such a repository must still be marked In list: the scan resolves the
// list's own paths on the machine it scanned and compares those spellings
// as well. A repository the list does not hold stays checked and addable,
// and the list's existing link spelling is never rewritten.
func TestScanReposReverseSymlinkMarksInList(t *testing.T) {
	real, link := scanReposSymlinkFixture(t, "alpha")
	storedAlpha := filepath.Join(link, "alpha")
	h := newTestApp(t,
		store.Repo{Kind: store.Local, Path: storedAlpha, Name: "alpha"},
	)
	rig := installMenuBar(h)
	h.ui.Frame()

	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, real)
	if len(scanReposStateOf(h).rows) != 1 {
		t.Fatalf("the scan found %d repositories, want 1: %+v", len(scanReposStateOf(h).rows), scanReposStateOf(h).rows)
	}
	box := scanReposCheck(t, h, "alpha")
	if box.Checked || !box.Disabled {
		t.Fatalf("row alpha = checked %v disabled %v, want In list", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
		t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
	}
	closeDialog(t, h)

	// A repository the list does not hold under any spelling stays checked
	// and joins the list when added.
	scanReposMkRepo(t, filepath.Join(real, "beta"))
	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, real)
	if box := scanReposCheck(t, h, "beta"); !box.Checked || box.Disabled {
		t.Fatalf("row beta = checked %v disabled %v, want a checked addable row", box.Checked, box.Disabled)
	}
	if box := scanReposCheck(t, h, "alpha"); box.Checked || !box.Disabled {
		t.Fatalf("row alpha = checked %v disabled %v, want In list", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("Add 1 Repository") {
		t.Fatalf("the primary button does not count the one addable row; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Add 1 Repository")
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("Added 1 repository.") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	var gotAlpha, gotBeta bool
	for _, r := range h.store.Repos() {
		if r.Path == storedAlpha {
			gotAlpha = true
		}
		if r.Path == filepath.Join(real, "beta") {
			gotBeta = true
		}
	}
	if !gotAlpha {
		t.Fatalf("alpha's stored link path %q was altered: %+v", storedAlpha, h.store.Repos())
	}
	if !gotBeta {
		t.Fatalf("beta did not join the list at its physical path: %+v", h.store.Repos())
	}
}

// The reverse direction over a real loopback sshd: the list holds the
// repository's path along the server's symbolic link, the scan walks the
// physical tree, and the row is marked In list because the scan resolved
// the list's own paths on that server.
func TestScanReposReverseSymlinkLoopbackSSH(t *testing.T) {
	srv := scanReposStartLoopback(t)
	real := srv.TempDir(t, "scanreverse")
	scanReposServerRepo(t, srv, real+"/alpha")
	link := real + "-link"
	srv.RunShell(t, "ln -s "+git.ShellQuote(real)+" "+git.ShellQuote(link))
	t.Cleanup(func() {
		srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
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
	box := scanReposCheck(t, h, "alpha")
	if box.Checked || !box.Disabled {
		t.Fatalf("row alpha = checked %v disabled %v, want In list", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleButton, "Add 0 Repositories"); !ok || !info.Disabled {
		t.Fatalf("the zero-count Add button = %+v, want present and disabled", info)
	}
	closeDialog(t, h)
}

// The resolution of the list's paths costs no extra remote command when the
// list holds nothing of the scanned server — including local repositories,
// another host, or the same host with a different user or port: scanning is
// exactly the one ssh invocation it always was.
func TestScanReposResolveSkipsServerNotInListLoopbackSSH(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "ssh-count.log")
	wrapper := "#!/bin/sh\n" +
		"printf x >> " + git.ShellQuote(logFile) + "\n"
	binDir := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir ssh wrapper bin: %v", err)
	}
	// The wrapper delegates to the loopback target's own ssh, which only
	// exists once the server is up: write the second half after starting it.
	srv := scanReposStartLoopback(t)
	wrapper += "exec " + git.ShellQuote(srv.SSHProgram()) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "ssh"), []byte(wrapper), 0o755); err != nil {
		t.Fatalf("write counting ssh wrapper: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := srv.TempDir(t, "scancount")
	scanReposServerRepo(t, srv, root+"/alpha")

	h := newTestApp(t,
		store.Repo{Kind: store.Local, Path: filepath.Join(t.TempDir(), "elsewhere"), Name: "elsewhere"},
		store.Repo{Kind: store.SSH, Host: "other.example.invalid", User: "ada", Port: 22, Path: "/srv/repos/theirs", Name: "theirs"},
		store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User + "-other", Port: srv.Port, Path: root + "/alpha", Name: "other-user"},
		store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User, Port: srv.Port + 1, Path: root + "/alpha", Name: "other-port"},
	)
	scanReposOpenDialog(t, h)
	scanReposFillSSHForm(t, h, srv.Address(root), srv.Identity)
	if err := os.WriteFile(logFile, nil, 0o600); err != nil {
		t.Fatalf("reset ssh count log: %v", err)
	}
	st := scanReposClickScanAndWait(t, h)
	if len(st.rows) != 1 {
		t.Fatalf("the scan found %d repositories, want 1: %+v", len(st.rows), st.rows)
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read ssh count log: %v", err)
	}
	if n := len(strings.TrimRight(string(data), "\n")); n != 1 {
		t.Fatalf("scanning with no repository of this server in the list ran %d ssh invocations, want exactly 1", n)
	}
	closeDialog(t, h)
}

// When the resolution of the list's paths fails, the scan's results show
// without an error, and the row of a local repository the list already
// holds is still marked In list: the comparison reads the folders
// themselves, so a resolution that never answered loses no recognition on
// this machine.
func TestScanReposResolveFailureKeepsResults(t *testing.T) {
	real, link := scanReposSymlinkFixture(t, "alpha")
	scanReposStubScanResolve(t, func(ctx context.Context, ex git.Executor, paths []string) (map[string]string, error) {
		return nil, errors.New("the resolution is unavailable")
	})
	h := newTestApp(t,
		store.Repo{Kind: store.Local, Path: filepath.Join(link, "alpha"), Name: "alpha"},
	)
	rig := installMenuBar(h)
	h.ui.Frame()

	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, real)
	st := scanReposStateOf(h)
	if len(st.rows) != 1 {
		t.Fatalf("the scan found %d repositories, want 1: %+v", len(st.rows), st.rows)
	}
	if st.err != "" {
		t.Fatalf("the resolution's failure surfaced as a scan error %q", st.err)
	}
	box := scanReposCheck(t, h, "alpha")
	if box.Checked || !box.Disabled {
		t.Fatalf("row alpha = checked %v disabled %v after a failed resolution, want In list: the folders themselves compare", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}

// The path resolution shares the scan's timeout context: when the scan
// succeeds and the shared deadline expires during resolution, the results
// still appear without any error or timeout message — and the row of the
// repository the list already holds is still marked In list, because the
// comparison of local folders never needed the resolution.
func TestScanReposResolveTimeoutKeepsResults(t *testing.T) {
	real, link := scanReposSymlinkFixture(t, "alpha")
	scanReposStubTimeout(t, 50*time.Millisecond)
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		return git.RepoScan{Root: real, RealRoot: real, Repos: []string{filepath.Join(real, "alpha")}}, nil
	})
	var resolveErr atomic.Pointer[error]
	scanReposStubScanResolve(t, func(ctx context.Context, ex git.Executor, paths []string) (map[string]string, error) {
		<-ctx.Done()
		err := ctx.Err()
		resolveErr.Store(&err)
		return nil, err
	})

	h := newTestApp(t,
		store.Repo{Kind: store.Local, Path: filepath.Join(link, "alpha"), Name: "alpha"},
	)
	rig := installMenuBar(h)
	h.ui.Frame()

	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, real)

	gotErrPtr := resolveErr.Load()
	if gotErrPtr == nil || !errors.Is(*gotErrPtr, context.DeadlineExceeded) {
		t.Fatalf("resolve ctx error = %v, want context.DeadlineExceeded", gotErrPtr)
	}
	st := scanReposStateOf(h)
	if len(st.rows) != 1 {
		t.Fatalf("the scan found %d repositories, want 1: %+v", len(st.rows), st.rows)
	}
	if st.err != "" {
		t.Fatalf("a timed-out resolution surfaced as scan error %q", st.err)
	}
	if h.ui.HasText("longer than 60 seconds") {
		t.Fatalf("timeout guidance shown after a successful scan; texts=%q", h.ui.Texts())
	}
	box := scanReposCheck(t, h, "alpha")
	if box.Checked || !box.Disabled {
		t.Fatalf("row alpha = checked %v disabled %v after a timed-out resolution, want In list: the folders themselves compare", box.Checked, box.Disabled)
	}
	if !h.ui.HasText("In list") {
		t.Fatalf("the In list mark is missing; texts=%q", h.ui.Texts())
	}
	closeDialog(t, h)
}

// Machine filtering for resolution: a local scan only passes local list paths
// (never SSH), an SSH scan only passes paths whose host, user and port all
// match (ignoring local repos and same-host entries with a different user or
// port), and a failed scan never invokes resolution at all.
func TestScanReposResolvePicksOnlySameMachine(t *testing.T) {
	var mu sync.Mutex
	var calls [][]string
	recordResolve := func(ctx context.Context, ex git.Executor, paths []string) (map[string]string, error) {
		cp := append([]string(nil), paths...)
		mu.Lock()
		calls = append(calls, cp)
		mu.Unlock()
		return map[string]string{}, nil
	}
	resetCalls := func() {
		mu.Lock()
		calls = nil
		mu.Unlock()
	}
	getCalls := func() [][]string {
		mu.Lock()
		defer mu.Unlock()
		return append([][]string(nil), calls...)
	}

	scanReposStubScanResolve(t, recordResolve)

	// 1. Local scan with only SSH repositories in the list: never calls resolve.
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		return git.RepoScan{Root: "/tmp/local", Repos: []string{"/tmp/local/alpha"}}, nil
	})
	h := newTestApp(t,
		store.Repo{Kind: store.SSH, Host: "srv.example.invalid", User: "alice", Port: 2222, Path: "/tmp/local/alpha", Name: "ssh-alpha"},
	)
	rig := installMenuBar(h)
	h.ui.Frame()
	scanReposOpenDialogThroughMenu(t, h, rig)
	scanReposScanAndWait(t, h, "/tmp/local")
	if got := getCalls(); len(got) != 0 {
		t.Fatalf("local scan with only SSH repos called resolve %d times: %q", len(got), got)
	}
	closeDialog(t, h)

	// 2. Local scan with both local and SSH repositories: passes only the local path.
	resetCalls()
	h2 := newTestApp(t,
		store.Repo{Kind: store.Local, Path: "/local/one", Name: "one"},
		store.Repo{Kind: store.SSH, Host: "srv.example.invalid", User: "alice", Port: 2222, Path: "/remote/one", Name: "remote-one"},
	)
	rig2 := installMenuBar(h2)
	h2.ui.Frame()
	scanReposOpenDialogThroughMenu(t, h2, rig2)
	scanReposScanAndWait(t, h2, "/tmp/local")
	if got := getCalls(); len(got) != 1 || strings.Join(got[0], "|") != "/local/one" {
		t.Fatalf("local scan resolved %q, want [[/local/one]]", got)
	}
	closeDialog(t, h2)

	// 3. SSH scan with mixed hosts, users, ports and local repos: passes only
	// the exact matching host+user+port path.
	resetCalls()
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		return git.RepoScan{Root: "/srv/repos", Repos: []string{"/srv/repos/alpha"}}, nil
	})
	h3 := newTestApp(t,
		store.Repo{Kind: store.Local, Path: "/srv/repos/alpha", Name: "local-alpha"},
		store.Repo{Kind: store.SSH, Host: "other.example.invalid", User: "alice", Port: 2222, Path: "/srv/other-host", Name: "other-host"},
		store.Repo{Kind: store.SSH, Host: "srv.example.invalid", User: "bob", Port: 2222, Path: "/srv/other-user", Name: "other-user"},
		store.Repo{Kind: store.SSH, Host: "srv.example.invalid", User: "alice", Port: 2200, Path: "/srv/other-port", Name: "other-port"},
		store.Repo{Kind: store.SSH, Host: "srv.example.invalid", User: "alice", Port: 2222, Path: "/srv/exact-match", Name: "exact-match"},
	)
	rig3 := installMenuBar(h3)
	h3.ui.Frame()
	scanReposOpenDialogThroughMenu(t, h3, rig3)
	scanReposFillSSHForm(t, h3, "ssh://alice@srv.example.invalid:2222/srv/repos", "")
	scanReposClickScanAndWait(t, h3)
	if got := getCalls(); len(got) != 1 || strings.Join(got[0], "|") != "/srv/exact-match" {
		t.Fatalf("SSH scan resolved %q, want [[/srv/exact-match]]", got)
	}
	closeDialog(t, h3)

	// 4. Failed scan never resolves even when the list holds same-machine repos.
	resetCalls()
	scanReposStubScan(t, func(ctx context.Context, ex git.Executor, opts git.RepoScanOptions) (git.RepoScan, error) {
		return git.RepoScan{}, fs.ErrNotExist
	})
	scanReposOpenDialogThroughMenu(t, h2, rig2)
	scanReposScan(t, h2, "/tmp/missing")
	h2.drain()
	if scanReposStateOf(h2).step != scanStepChoose {
		t.Fatalf("failed scan reached step %d, want choose", scanReposStateOf(h2).step)
	}
	if got := getCalls(); len(got) != 0 {
		t.Fatalf("failed scan called resolve %d times: %q", len(got), got)
	}
	closeDialog(t, h2)
}
