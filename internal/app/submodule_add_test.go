package app

// Tests of the Repository menu's Add Submodule… dialog: the menu item's
// position and enabled condition, the dialog's validation, and the write
// that clones the submodule into the repository. The write worker re-reads
// .gitmodules before running git submodule add, so a folder that became a
// submodule while the dialog waited is never added twice. A failed add
// keeps the dialog open with git's error and leaves .gitmodules, the index
// and the working tree exactly as they were. The fixtures build their
// superprojects and submodule sources inside the tests' own temporary
// directories; nothing outside them is touched.

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/ops"
)

// testMenuIDAddSubmodule is the menu ID the Repository menu's Add
// Submodule… item must carry. It is a literal here, not the product
// constant, so the tests compile before the feature exists.
const testMenuIDAddSubmodule = "menu.repository.add-submodule"

// addSubmoduleStagedNote is the sentence the Add Submodule dialog must
// show, verbatim: the addition is staged, and recording it is a commit.
// Its presence proves the dialog opened, its absence that it did not.
const addSubmoduleStagedNote = "The new submodule is staged. Commit to record it."

const addSubmoduleFolderHint = "Relative to the repository root. Leave empty to use the repository name."

// addSubmoduleDialogOpen reports whether the Add Submodule dialog is in the
// window, told by the note only its body carries.
func addSubmoduleDialogOpen(h *testHarness) bool {
	return h.ui.HasText(addSubmoduleStagedNote)
}

// openAddSubmoduleFromMenu clicks the Repository menu's Add Submodule…
// item and verifies the dialog opened.
func openAddSubmoduleFromMenu(t *testing.T, h *testHarness, rig *menuBarRig) {
	t.Helper()
	clickMenuItem(t, rig, testMenuIDAddSubmodule)
	h.ui.Frame()
	if !addSubmoduleDialogOpen(h) {
		t.Fatalf("Add Submodule… did not open the dialog; texts=%q", h.ui.Texts())
	}
}

// addSubmoduleConfirmButton returns the state of the dialog's Add button.
func addSubmoduleConfirmButton(t *testing.T, h *testHarness) (ui.AccessInfo, bool) {
	t.Helper()
	return h.ui.AccessByRole(ui.RoleButton, "Confirm Add Submodule")
}

// addSubmoduleActivityLog collects the git invocations of the write the
// dialog ran, identified by the Add submodule activity entry.
func addSubmoduleActivityLog(t *testing.T, h *testHarness) []git.CommandRecord {
	t.Helper()
	var entry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Add submodule") {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Add submodule entry among %d activity entries", len(activityEntries(h)))
	}
	commands := entryCommands(t, entry)
	return commands
}

// ranSubmoduleAdd reports whether the commands hold a git submodule add:
// the invocation carries -c options ahead of the verb, so the pair is
// scanned for anywhere in the arguments.
func ranSubmoduleAdd(commands []git.CommandRecord) bool {
	for _, cmd := range commands {
		for i := 0; i+1 < len(cmd.Args); i++ {
			if cmd.Args[i] == "submodule" && cmd.Args[i+1] == "add" {
				return true
			}
		}
	}
	return false
}

// newSubmoduleSource builds a repository with two commits of libfile.txt,
// for use as the clone source of an added submodule.
func newSubmoduleSource(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	src := newGitRepo(t, name)
	src.CommitFile("libfile.txt", "lib one\n", "lib one")
	src.CommitFile("libfile.txt", "lib one\ntwo\n", "lib two")
	return src
}

// addSubmoduleThroughDialog opens the dialog from the menu, types url into
// the Repository URL input and folder into the Folder input when folder is
// not the empty-string-as-typed sentinel, and clicks the Add button.
func addSubmoduleThroughDialog(t *testing.T, h *testHarness, rig *menuBarRig, url, folder string, recursive bool) {
	t.Helper()
	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(url)
	h.ui.Frame()
	if folder != "" {
		replaceField(t, h, "Folder", folder)
		h.ui.Frame()
	}
	if recursive {
		mustClick(t, h, "Also check out its submodules")
		h.ui.Frame()
	}
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Add before clicking = %+v, want enabled", btn)
	}
	mustClick(t, h, "Confirm Add Submodule")
}

// Adding a submodule from the menu with the Folder left empty clones the
// source into a folder named after its repository: .gitmodules records it,
// the gitlink is staged at mode 160000 without a commit, the source's HEAD
// is checked out in the folder, the sidebar's Submodules section lists the
// row, and the write records one Activity entry.
func TestSubmoduleAddFromMenu(t *testing.T) {
	allowFileProtocol(t)
	super := newGitRepo(t, "smadd-menu")
	headBefore := super.CommitFile("main.txt", "main\n", "main commit")
	src := newSubmoduleSource(t, "smadd-menu-src")
	srcHead := strings.TrimSpace(src.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	addSubmoduleThroughDialog(t, h, rig, src.Path(), "", false)
	h.drain()
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the submodule failed: %v", err)
	}
	if addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog is still open after a successful add; texts=%q", h.ui.Texts())
	}
	folder := "smadd-menu-src"

	// Nothing committed: HEAD is exactly where it was, and the addition is
	// staged instead.
	if got := strings.TrimSpace(super.Git("rev-parse", "HEAD")); got != headBefore {
		t.Fatalf("HEAD moved to %q although the add must not commit, want %q", got, headBefore)
	}
	gitmodules, err := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if err != nil {
		t.Fatalf("read .gitmodules: %v", err)
	}
	if !strings.Contains(string(gitmodules), "path = "+folder) {
		t.Fatalf(".gitmodules = %q, want a section with path = %s", gitmodules, folder)
	}
	if !strings.Contains(string(gitmodules), "url = "+src.Path()) {
		t.Fatalf(".gitmodules = %q, want the source url recorded", gitmodules)
	}
	if got := super.Git("ls-files", "-s", "--", folder); !strings.HasPrefix(got, "160000 ") {
		t.Fatalf("staged entry of %s = %q, want a 160000 gitlink", folder, got)
	}
	if got := super.Git("ls-files", "-s", "--", ".gitmodules"); !strings.HasPrefix(got, "100644 ") {
		t.Fatalf("staged entry of .gitmodules = %q, want a staged 100644 file", got)
	}
	data, err := os.ReadFile(filepath.Join(super.Path(), folder, "libfile.txt"))
	if err != nil || !strings.Contains(string(data), "lib one") {
		t.Fatalf("checked-out libfile.txt = %q err=%v, want the source content", data, err)
	}
	if got := strings.TrimSpace(runGitCommand(t, filepath.Join(super.Path(), folder), "rev-parse", "HEAD")); got != srcHead {
		t.Fatalf("submodule HEAD = %q, want the source's %q", got, srcHead)
	}

	// The snapshot's staged list carries both files, and the sidebar's
	// Submodules section lists the new row.
	staged := h.app.session.Snapshot().Status.Staged
	if _, ok := ops.FindChange(staged, ".gitmodules"); !ok {
		t.Fatalf(".gitmodules missing from the staged snapshot: %+v", staged)
	}
	if _, ok := ops.FindChange(staged, folder); !ok {
		t.Fatalf("%s missing from the staged snapshot: %+v", folder, staged)
	}
	found := false
	for _, key := range submoduleRowKeys(h) {
		if key == folder {
			found = true
		}
	}
	if !found {
		t.Fatalf("submodule rows = %q, want the new row %q among them", submoduleRowKeys(h), folder)
	}

	// The write ran through the sync path: one Activity entry labeled after
	// the folder holds the git submodule add invocation.
	entry := ""
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Add submodule") {
			entry = e.Label
		}
	}
	if entry != "Add submodule "+folder {
		t.Fatalf("activity entry label = %q, want %q", entry, "Add submodule "+folder)
	}
	if !ranSubmoduleAdd(addSubmoduleActivityLog(t, h)) {
		t.Fatalf("the activity entry holds no git submodule add command; commands %v", addSubmoduleActivityLog(t, h))
	}
}

// A Folder ending in a slash holds the clone inside it: vendor/ lands the
// submodule at vendor/<repository name>.
func TestSubmoduleAddFolderPrefix(t *testing.T) {
	allowFileProtocol(t)
	super := newGitRepo(t, "smadd-pre")
	super.CommitFile("main.txt", "main\n", "main commit")
	src := newSubmoduleSource(t, "smadd-pre-src")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	addSubmoduleThroughDialog(t, h, rig, src.Path(), "vendor/", false)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the submodule failed: %v", err)
	}
	folder := filepath.Join("vendor", "smadd-pre-src")
	if got := super.Git("ls-files", "-s", "--", folder); !strings.HasPrefix(got, "160000 ") {
		t.Fatalf("staged entry of %s = %q, want a 160000 gitlink", folder, got)
	}
	if _, err := os.Stat(filepath.Join(super.Path(), folder, "libfile.txt")); err != nil {
		t.Fatalf("libfile.txt missing in %s: %v", folder, err)
	}
	found := false
	for _, key := range submoduleRowKeys(h) {
		if key == "vendor/smadd-pre-src" {
			found = true
		}
	}
	if !found {
		t.Fatalf("submodule rows = %q, want vendor/smadd-pre-src among them", submoduleRowKeys(h))
	}
}

// With Also check out its submodules ticked, the submodules the new one
// records are cloned too; unticked they are not. The nested URL is a local
// path, which the test process permits the file transport for — the
// recursive step itself never carries the override.
func TestSubmoduleAddRecursiveChecksOutNested(t *testing.T) {
	allowFileProtocol(t)
	inner := newGitRepo(t, "smadd-inner-src")
	inner.CommitFile("inner.txt", "inner\n", "inner commit")
	middle := newGitRepo(t, "smadd-middle-src")
	middle.CommitFile("middle.txt", "middle\n", "middle commit")
	middle.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", inner.Path(), "deep")
	middle.Git("commit", "-q", "-m", "add inner")

	// Unticked: the nested submodule stays uncloned.
	superPlain := newGitRepo(t, "smadd-rec-plain")
	superPlain.CommitFile("main.txt", "main\n", "main commit")
	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, superPlain.StoreRepo())
	h.drain()
	addSubmoduleThroughDialog(t, h, rig, middle.Path(), "", false)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the middle submodule failed: %v", err)
	}
	nested := filepath.Join(superPlain.Path(), "smadd-middle-src", "deep", "inner.txt")
	if _, err := os.Stat(nested); !os.IsNotExist(err) {
		t.Fatalf("the nested submodule was cloned although the checkbox stayed unticked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(superPlain.Path(), "smadd-middle-src", "middle.txt")); err != nil {
		t.Fatalf("the middle submodule itself was not cloned: %v", err)
	}

	// Ticked: the nested submodule is checked out too.
	superRec := newGitRepo(t, "smadd-rec-deep")
	superRec.CommitFile("main.txt", "main\n", "main commit")
	h2 := newTestApp(t)
	rig2 := installMenuBar(h2)
	openSyncRepo(t, h2, superRec.StoreRepo())
	h2.drain()
	addSubmoduleThroughDialog(t, h2, rig2, middle.Path(), "", true)
	h2.drain()
	if err := h2.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the middle submodule recursively failed: %v", err)
	}
	nested = filepath.Join(superRec.Path(), "smadd-middle-src", "deep", "inner.txt")
	if data, err := os.ReadFile(nested); err != nil || !strings.Contains(string(data), "inner") {
		t.Fatalf("nested inner.txt = %q err=%v, want the inner repository checked out", data, err)
	}

	// The file-transport override belongs only to git submodule add (the URL
	// the user typed); the recursive update command must not carry it.
	var sawAdd, sawUpdate bool
	for _, cmd := range addSubmoduleActivityLog(t, h2) {
		for i := 0; i+1 < len(cmd.Args); i++ {
			if cmd.Args[i] == "submodule" && cmd.Args[i+1] == "add" {
				sawAdd = true
				if !slices.Contains(cmd.Args, "protocol.file.allow=always") {
					t.Fatalf("submodule add command %v missing protocol.file.allow=always", cmd.Args)
				}
			}
			if cmd.Args[i] == "submodule" && cmd.Args[i+1] == "update" {
				sawUpdate = true
				if slices.Contains(cmd.Args, "protocol.file.allow=always") {
					t.Fatalf("recursive submodule update command %v must not carry protocol.file.allow=always", cmd.Args)
				}
			}
		}
	}
	if !sawAdd || !sawUpdate {
		t.Fatalf("expected both submodule add (%v) and recursive submodule update (%v) in activity log", sawAdd, sawUpdate)
	}
}

// The dialog's validation disables Add with a short reason under the Folder
// input: an empty URL, a folder that is .. or contains a .. segment, and a
// folder starting with a .git segment. The empty Folder's placeholder
// follows the repository name of the typed URL.
func TestSubmoduleAddValidation(t *testing.T) {
	super := newGitRepo(t, "smadd-valid")
	super.CommitFile("main.txt", "main\n", "main commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	openAddSubmoduleFromMenu(t, h, rig)

	// The empty URL the dialog opens with disables Add with its reason.
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Add with the initial empty URL = %+v, want disabled", btn)
	}
	if !h.ui.HasText("Enter a repository URL") {
		t.Fatalf("empty URL reason missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText(addSubmoduleFolderHint) {
		t.Fatalf("the folder hint line missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("The server clones the URL.") {
		t.Fatalf("local repository dialog showed the SSH server-clone note; texts=%q", h.ui.Texts())
	}

	// A valid URL enables Add; the empty Folder's placeholder is the URL's
	// repository name, following the URL as typed.
	h.ui.Type("https://example.com/team/lib.git")
	h.ui.Frame()
	info, ok := h.ui.AccessByRole(ui.RoleTextField, "Folder")
	if !ok {
		t.Fatalf("no Folder text field; texts=%q", h.ui.Texts())
	}
	if info.Placeholder != "lib" {
		t.Fatalf("Folder placeholder = %q, want lib", info.Placeholder)
	}
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Add with a valid URL and empty folder = %+v, want enabled", btn)
	}

	// Changing the URL updates the empty Folder's placeholder live.
	replaceField(t, h, "Repository URL", "https://example.com/team/other.git")
	h.ui.Frame()
	info, ok = h.ui.AccessByRole(ui.RoleTextField, "Folder")
	if !ok || info.Placeholder != "other" {
		t.Fatalf("Folder placeholder after URL change = %+v ok=%v, want other", info, ok)
	}

	// The repository root itself (., ./., or a URL whose name resolves to .)
	// is refused with its reason.
	for _, rootFolder := range []string{".", "./."} {
		replaceField(t, h, "Folder", rootFolder)
		h.ui.Frame()
		if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
			t.Fatalf("Add with folder %q = %+v, want disabled", rootFolder, btn)
		}
		if !h.ui.HasText("path inside the repository") {
			t.Fatalf("the root-folder reason missing for %q; texts=%q", rootFolder, h.ui.Texts())
		}
	}
	replaceField(t, h, "Folder", "")
	replaceField(t, h, "Repository URL", "/")
	h.ui.Frame()
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Add with root-resolving URL / = %+v, want disabled", btn)
	}
	if !h.ui.HasText("path inside the repository") {
		t.Fatalf("the root-folder reason missing for URL /; texts=%q", h.ui.Texts())
	}
	replaceField(t, h, "Repository URL", "https://example.com/team/lib.git")
	h.ui.Frame()

	// .. and paths with any .. segment are refused with their reason.
	for _, parentFolder := range []string{"..", "../x", "a/../b"} {
		replaceField(t, h, "Folder", parentFolder)
		h.ui.Frame()
		if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
			t.Fatalf("Add with folder %q = %+v, want disabled", parentFolder, btn)
		}
		if !h.ui.HasText("must not contain '..'") {
			t.Fatalf("the .. reason missing for %q; texts=%q", parentFolder, h.ui.Texts())
		}
	}

	// A folder starting with a .git segment is refused, even behind ./ prefixes.
	for _, gitFolder := range []string{".git", ".git/x", "././.git/x"} {
		replaceField(t, h, "Folder", gitFolder)
		h.ui.Frame()
		if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
			t.Fatalf("Add with folder %q = %+v, want disabled", gitFolder, btn)
		}
		if !h.ui.HasText("must not start with '.git'") {
			t.Fatalf("the .git reason missing for %q; texts=%q", gitFolder, h.ui.Texts())
		}
	}

	// Back to empty the folder is the repository name again: enabled.
	replaceField(t, h, "Folder", "")
	h.ui.Frame()
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Add with the folder emptied again = %+v, want enabled", btn)
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// The write worker re-reads .gitmodules before running: a folder that
// became a submodule behind the application's back while the dialog waited
// refuses the add, and git submodule add never runs.
func TestSubmoduleAddRefusesExistingFolder(t *testing.T) {
	allowFileProtocol(t)
	super := newGitRepo(t, "smadd-guard")
	super.CommitFile("main.txt", "main\n", "main commit")
	src := newSubmoduleSource(t, "smadd-guard-src")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(src.Path())
	h.ui.Frame()

	// Behind the application's back the target folder — the source's
	// repository name — becomes a submodule of the superproject.
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src.Path(), "smadd-guard-src")

	mustClick(t, h, "Confirm Add Submodule")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("adding over an existing submodule succeeded, want the worker's refusal")
	}
	if !addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog closed although the add was refused; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("already a submodule") {
		t.Fatalf("the refusal is not shown in the dialog; texts=%q", h.ui.Texts())
	}
	if ranSubmoduleAdd(addSubmoduleActivityLog(t, h)) {
		t.Fatalf("git submodule add ran although the guard must refuse; commands %v", addSubmoduleActivityLog(t, h))
	}
}

// A failed add keeps the dialog open with the draft and shows git's error
// in it; .gitmodules, the index and the working tree are byte-for-byte what
// they were before the click.
func TestSubmoduleAddFailureKeepsEverything(t *testing.T) {
	allowFileProtocol(t)
	super := newGitRepo(t, "smadd-fail")
	headBefore := super.CommitFile("main.txt", "main\n", "main commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	gitmodulesBefore, gitmodulesErr := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if !os.IsNotExist(gitmodulesErr) && gitmodulesErr != nil {
		t.Fatalf("read .gitmodules before: %v", gitmodulesErr)
	}
	lsFilesBefore := super.Git("ls-files", "-s")
	statusBefore := super.Git("status", "--porcelain")

	missing := filepath.Join(t.TempDir(), "no-such-repo")
	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(missing)
	h.ui.Frame()
	mustClick(t, h, "Confirm Add Submodule")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("adding a nonexistent repository succeeded")
	}
	if !addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog closed although the add failed; texts=%q", h.ui.Texts())
	}
	// git's own error stands in the dialog, redacted but otherwise verbatim:
	// a clone of a nonexistent path starts its report with fatal.
	showsFatal := false
	for _, text := range h.ui.Texts() {
		if strings.Contains(text, "fatal") {
			showsFatal = true
		}
	}
	if !showsFatal {
		t.Fatalf("git's error is not shown in the dialog; texts=%q", h.ui.Texts())
	}
	// The draft survived the failure.
	if info, ok := h.ui.AccessByRole(ui.RoleTextField, "Repository URL"); !ok || info.Value != missing {
		t.Fatalf("URL input after the failure = %+v ok=%v, want the typed %q kept", info, ok, missing)
	}

	gitmodulesAfter, err := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if gitmodulesErr == nil {
		if err != nil || string(gitmodulesAfter) != string(gitmodulesBefore) {
			t.Fatalf(".gitmodules changed through the failed add: before %q after %q err=%v", gitmodulesBefore, gitmodulesAfter, err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf(".gitmodules appeared through the failed add: %q err=%v", gitmodulesAfter, err)
	}
	if got := super.Git("ls-files", "-s"); got != lsFilesBefore {
		t.Fatalf("the index changed through the failed add:\nbefore %q\nafter  %q", lsFilesBefore, got)
	}
	if got := super.Git("status", "--porcelain"); got != statusBefore {
		t.Fatalf("the working tree changed through the failed add:\nbefore %q\nafter  %q", statusBefore, got)
	}
	if _, err := os.Stat(filepath.Join(super.Path(), "no-such-repo")); !os.IsNotExist(err) {
		t.Fatalf("the folder exists although the add failed: %v", err)
	}
	if got := strings.TrimSpace(super.Git("rev-parse", "HEAD")); got != headBefore {
		t.Fatalf("HEAD moved to %q, want %q", got, headBefore)
	}
}

// Adding into a repository whose .gitmodules carries uncommitted edits
// keeps those edits: git appends the new section and stages the whole file,
// the earlier edits included.
func TestSubmoduleAddKeepsGitmodulesEdits(t *testing.T) {
	allowFileProtocol(t)
	super := newGitRepo(t, "smadd-keep")
	super.CommitFile("main.txt", "main\n", "main commit")
	super.WriteFile(".gitmodules", "[submodule \"elsewhere\"]\n\tpath = elsewhere\n\turl = https://example.com/elsewhere.git\n")
	super.Git("add", ".gitmodules")
	super.Git("commit", "-q", "-m", "record elsewhere")
	data, err := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if err != nil {
		t.Fatalf("read .gitmodules: %v", err)
	}
	super.WriteFile(".gitmodules", string(data)+"# a local edit not yet committed\n")
	src := newSubmoduleSource(t, "smadd-keep-src")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	addSubmoduleThroughDialog(t, h, rig, src.Path(), "", false)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the submodule failed: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(super.Path(), ".gitmodules"))
	if err != nil {
		t.Fatalf("read .gitmodules after: %v", err)
	}
	if !strings.Contains(string(after), "# a local edit not yet committed") {
		t.Fatalf("the uncommitted edit is gone from .gitmodules: %q", after)
	}
	if !strings.Contains(string(after), "path = smadd-keep-src") {
		t.Fatalf("the new section missing from .gitmodules: %q", after)
	}
}

// Add Submodule… stands directly behind Update Submodules in its group of
// the Repository menu, without an accelerator, enabled with any repository
// open and no write in flight — with or without submodules — and disabled
// with the other managed items while a dialog is open.
func TestMenuBarAddSubmodulePositionAndEnabled(t *testing.T) {
	super := newGitRepo(t, "smadd-menu-pos")
	super.CommitFile("main.txt", "main\n", "main commit")

	h := newTestApp(t)
	rig := installMenuBar(h)

	// Without a repository the item is disabled and its click opens nothing.
	h.ui.Frame()
	if rig.states[testMenuIDAddSubmodule] {
		t.Fatal("Add Submodule… enabled without a repository")
	}
	clickMenuItem(t, rig, testMenuIDAddSubmodule)
	h.ui.Frame()
	if addSubmoduleDialogOpen(h) {
		t.Fatal("a click without a repository opened the dialog")
	}

	h.openRepo(super.StoreRepo())
	h.drain()

	it := menuItem(t, rig, testMenuIDAddSubmodule)
	if it.Label != "Add Submodule…" {
		t.Fatalf("item label = %q, want Add Submodule…", it.Label)
	}
	if it.Accelerator != "" {
		t.Fatalf("item accelerator = %q, want none", it.Accelerator)
	}
	if !it.IsEnabled() {
		t.Fatal("Add Submodule… disabled in a plain repository — it does not need submodules")
	}

	// The item stands directly behind Update Submodules, inside its group:
	// the separator and Show in Finder follow it.
	items := repositoryMenuItems(t, rig)
	updateIdx, addIdx, finderIdx := -1, -1, -1
	for i, entry := range items {
		switch entry {
		case "Update Submodules":
			updateIdx = i
		case "Add Submodule…":
			addIdx = i
		case "Show in Finder":
			finderIdx = i
		}
	}
	if updateIdx < 0 || addIdx < 0 || finderIdx < 0 {
		t.Fatalf("Repository menu items %q miss one of Update Submodules, Add Submodule…, Show in Finder", items)
	}
	if addIdx != updateIdx+1 {
		t.Fatalf("Add Submodule… at position %d, want right behind Update Submodules at %d; items %q", addIdx, updateIdx, items)
	}
	if items[addIdx+1] != "-" || finderIdx != addIdx+2 {
		t.Fatalf("Add Submodule… is not inside the Update Submodules group; items %q", items)
	}

	// While a write runs the item disables.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the write worker is held")
	}
	if rig.states[testMenuIDAddSubmodule] {
		t.Fatal("Add Submodule… enabled while a write runs")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	if !rig.states[testMenuIDAddSubmodule] {
		t.Fatal("Add Submodule… disabled after the write ended")
	}

	// With another dialog open (New Branch…), the gate disables Add
	// Submodule… and clicking it does not open a second dialog on top.
	clickMenuItem(t, rig, menuIDNewBranch)
	h.ui.Frame()
	if !h.app.branchCreateUI().open {
		t.Fatal("New Branch… did not open its dialog")
	}
	if rig.states[testMenuIDAddSubmodule] {
		t.Fatal("Add Submodule… enabled while another dialog is open")
	}
	clickMenuItem(t, rig, testMenuIDAddSubmodule)
	h.ui.Frame()
	if addSubmoduleDialogOpen(h) {
		t.Fatal("clicking Add Submodule… opened its dialog over New Branch…")
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()

	// With the dialog itself open the gate disables the item with the other
	// managed ones.
	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Frame()
	if rig.states[testMenuIDAddSubmodule] {
		t.Fatal("Add Submodule… enabled while its own dialog is open")
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if addSubmoduleDialogOpen(h) {
		t.Fatal("Escape did not close the dialog")
	}
}

// Switching the repository closes the dialog and drops its draft, exactly
// as the other sidebar dialogs close.
func TestSubmoduleAddDialogClosesOnRepoSwitch(t *testing.T) {
	super := newGitRepo(t, "smadd-switch")
	super.CommitFile("main.txt", "main\n", "main commit")
	other := newGitRepo(t, "smadd-switch-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type("https://example.com/team/lib.git")
	h.ui.Frame()

	h.openRepo(other.StoreRepo())
	h.drain()
	h.ui.Frame()
	if addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog survived the repository switch; texts=%q", h.ui.Texts())
	}

	// Reopening the dialog in the new repository starts with an empty draft.
	openAddSubmoduleFromMenu(t, h, rig)
	if info, ok := h.ui.AccessByRole(ui.RoleTextField, "Repository URL"); !ok || info.Value != "" {
		t.Fatalf("URL input after reopening = %+v ok=%v, want empty draft", info, ok)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// A failing add against a URL carrying userinfo scrubs the credentials
// through git.RedactText before showing git's error in the dialog, while
// keeping the scrubbed URL readable and the user's draft in the input.
func TestSubmoduleAddRedactsCredentialsInError(t *testing.T) {
	super := newGitRepo(t, "smadd-redact")
	super.CommitFile("main.txt", "main\n", "main commit")

	// Bind and immediately close a loopback listener so the connection is
	// refused locally without ever touching the network.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	const secret = "s3cr3t-submodule-pass"
	credURL := fmt.Sprintf("http://alice:%s@%s/team/lib.git", secret, addr)
	scrubbedURL := fmt.Sprintf("http://%s/team/lib.git", addr)

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(credURL)
	h.ui.Frame()
	mustClick(t, h, "Confirm Add Submodule")
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("adding from a closed local port succeeded")
	} else if strings.Contains(err.Error(), secret) {
		t.Fatalf("ActionErr leaks the credential: %q", err.Error())
	}
	if !addSubmoduleDialogOpen(h) {
		t.Fatalf("the dialog closed although the add failed; texts=%q", h.ui.Texts())
	}
	if got := submoduleAddUI(h.app).errText; got == "" {
		t.Fatal("the dialog recorded no error text after the failed add")
	} else if strings.Contains(got, secret) {
		t.Fatalf("dialog error text leaks the credential: %q", got)
	} else if !strings.Contains(got, scrubbedURL) {
		t.Fatalf("dialog error text = %q, want the scrubbed URL %q", got, scrubbedURL)
	}
	if h.ui.HasText(secret) {
		t.Fatalf("credential visible in the UI text nodes; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText(scrubbedURL) {
		t.Fatalf("scrubbed URL %q not shown in the dialog; texts=%q", scrubbedURL, h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleTextField, "Repository URL"); !ok || info.Value != credURL {
		t.Fatalf("URL input draft = %+v ok=%v, want the user's draft kept", info, ok)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// While the session is busy the dialog's Add button is disabled, and while
// the dialog's own add write runs Cancel and Escape are locked so the
// dialog cannot be dismissed before its result arrives.
func TestSubmoduleAddBusyDisablesAddAndLocksCancel(t *testing.T) {
	allowFileProtocol(t)
	super := newGitRepo(t, "smadd-busy")
	super.CommitFile("main.txt", "main\n", "main commit")
	src := newSubmoduleSource(t, "smadd-busy-src")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	openAddSubmoduleFromMenu(t, h, rig)
	h.ui.Type(src.Path())
	h.ui.Frame()
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Add while idle = %+v, want enabled", btn)
	}

	// An unrelated busy write disables Add while leaving Cancel enabled.
	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	holdWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Add while session is busy = %+v, want disabled", btn)
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok || btn.Disabled {
		t.Fatalf("Cancel during unrelated write = %+v, want enabled", btn)
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(holdWorker)
	h.drain()
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || btn.Disabled {
		t.Fatalf("Add after unrelated write ended = %+v, want enabled", btn)
	}

	// Submitting from the dialog disables both Add and Cancel and refuses
	// Escape until the write finishes.
	h.queue.PauseWorkers()
	mustClick(t, h, "Confirm Add Submodule")
	addWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if btn, ok := addSubmoduleConfirmButton(t, h); !ok || !btn.Disabled {
		t.Fatalf("Add while submitting = %+v, want disabled", btn)
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Cancel"); !ok || !btn.Disabled {
		t.Fatalf("Cancel while submitting = %+v, want disabled", btn)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if !addSubmoduleDialogOpen(h) {
		t.Fatal("Escape closed the dialog while its add write was running")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(addWorker)
	h.drain()
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("adding the submodule failed: %v", err)
	}
	if addSubmoduleDialogOpen(h) {
		t.Fatal("the dialog stayed open after the add finished")
	}
}
