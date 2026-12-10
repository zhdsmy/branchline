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
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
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

	cmdLog := git.NewCommandLog()
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return session.DefaultOpenGitRepo(meta).WithCommandLog(cmdLog)
	}
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()
	h.drain()

	beforeRecs, droppedBefore := cmdLog.Snapshot()
	if droppedBefore != 0 {
		t.Fatalf("command log dropped %d records before update", droppedBefore)
	}
	beforeCount := len(beforeRecs)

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
	afterRecs, droppedAfter := cmdLog.Snapshot()
	if droppedAfter != 0 {
		t.Fatalf("command log dropped %d records during update plan", droppedAfter)
	}
	batchLsFiles, scripts := 0, 0
	for _, rec := range afterRecs[beforeCount:] {
		args := rec.Args
		if len(args) >= 4 && args[0] == "ls-files" && args[1] == "-s" && args[2] == "-z" && args[3] == "--" {
			batchLsFiles++
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "alias.branchlinescript=") && strings.Contains(arg, "branchline-substate") {
				scripts++
			}
		}
	}
	if batchLsFiles != 2 || scripts != 4 {
		t.Fatalf("the pre-write read ran %d batch ls-files and %d scripts, want 2 and 4 (two batches)", batchLsFiles, scripts)
	}

	mustClick(t, h, "Cancel")
	h.drain()
}

// newNestedSubmoduleFilterFixture builds a three-level repository
// (super -> outer -> inner) where inner's local config defines filter.evil.clean
// writing to marker, inner's info/attributes activates it, and inner/c.txt is
// edited with the same byte length and backdated mtime to force git to re-hash
// through the filter.
func newNestedSubmoduleFilterFixture(t *testing.T, name string) (super *gitRepoFixture, innerDir, marker string) {
	t.Helper()
	allowFileProtocol(t)

	innerSrc := newGitRepo(t, name+"-inner-src")
	innerSrc.CommitFile("c.txt", "hello\n", "inner initial")

	outerSrc := newGitRepo(t, name+"-outer-src")
	outerSrc.CommitFile("b.txt", "outer\n", "outer initial")
	outerSrc.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", innerSrc.Path(), "inner")
	outerSrc.Git("commit", "-q", "-m", "add inner")

	super = newGitRepo(t, name+"-super")
	super.CommitFile("a.txt", "super\n", "super initial")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", outerSrc.Path(), "outer")
	super.Git("commit", "-q", "-m", "add outer")
	super.Git("-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive", "-q")

	innerDir = filepath.Join(super.Path(), "outer", "inner")
	marker = filepath.Join(t.TempDir(), "nested-filter.log")
	script := filepath.Join(t.TempDir(), "nested-filter.sh")
	body := "#!/bin/sh\necho ran >> " + git.ShellQuote(marker) + "\nexec cat\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, innerDir, "config", "filter.evil.clean", "sh "+script)
	attrPath := strings.TrimSpace(runGitCommand(t, innerDir, "rev-parse", "--git-path", "info/attributes"))
	if !filepath.IsAbs(attrPath) {
		attrPath = filepath.Join(innerDir, attrPath)
	}
	if err := os.MkdirAll(filepath.Dir(attrPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attrPath, []byte("* filter=evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(innerDir, "c.txt"), []byte("xello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(innerDir, "c.txt"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return super, innerDir, marker
}

// Opening a repository with a nested submodule whose local config defines a
// filter must never run that nested filter during the sidebar's automatic
// submodule state read, locally or over loopback SSH.
func TestSubmoduleSidebarNestedFilterNeverRuns(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		super, innerDir, marker := newNestedSubmoduleFilterFixture(t, "sm-nested-local")

		h := newTestApp(t)
		rig := installMenuBar(h)
		openSubmoduleRepo(t, h, super.StoreRepo())
		if filterMarkerPresent(t, marker) {
			t.Fatal("nested submodule's own filter ran while the sidebar read states on opening")
		}
		clickMenuItem(t, rig, menuIDRefresh)
		h.drain()
		h.drain()
		if filterMarkerPresent(t, marker) {
			t.Fatal("nested submodule's own filter ran while the sidebar re-read states on refresh")
		}

		// Control: plain git status directly in inner runs the filter.
		runGitCommand(t, innerDir, "status", "--porcelain")
		if !filterMarkerPresent(t, marker) {
			t.Fatal("control: plain git status in nested submodule did not run the filter, fixture broken")
		}
	})

	t.Run("ssh", func(t *testing.T) {
		repo, srv := loopbackSSHRepo(t)
		innerSrc := srv.InitRepo(t, "nested-inner-src")
		srv.WriteFile(t, innerSrc, "c.txt", []byte("hello\n"))
		srv.RunGit(t, innerSrc, "add", "c.txt")
		srv.RunGit(t, innerSrc, "commit", "-q", "-m", "inner initial")

		outerSrc := srv.InitRepo(t, "nested-outer-src")
		srv.WriteFile(t, outerSrc, "b.txt", []byte("outer\n"))
		srv.RunGit(t, outerSrc, "add", "b.txt")
		srv.RunGit(t, outerSrc, "commit", "-q", "-m", "outer initial")
		srv.RunGit(t, outerSrc, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", innerSrc, "inner")
		srv.RunGit(t, outerSrc, "commit", "-q", "-m", "add inner")

		srv.RunGit(t, repo.Path, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", outerSrc, "outer")
		srv.RunGit(t, repo.Path, "commit", "-q", "-m", "add outer")
		srv.RunGit(t, repo.Path, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive", "-q")

		innerDir := path.Join(repo.Path, "outer", "inner")
		scriptDir := srv.TempDir(t, "nested-filter")
		marker := path.Join(scriptDir, "nested-clean.log")
		script := path.Join(scriptDir, "nested-filter.sh")
		srv.RunShell(t, "cat > "+git.ShellQuote(script)+" <<'EOF'\n#!/bin/sh\necho ran >> "+git.ShellQuote(marker)+"\nexec cat\nEOF\nchmod +x "+git.ShellQuote(script))
		srv.RunGit(t, innerDir, "config", "filter.evil.clean", "sh "+script)
		attrPath := strings.TrimSpace(srv.RunGit(t, innerDir, "rev-parse", "--git-path", "info/attributes"))
		if !strings.HasPrefix(attrPath, "/") {
			attrPath = path.Join(innerDir, attrPath)
		}
		srv.RunShell(t, "mkdir -p "+git.ShellQuote(path.Dir(attrPath))+" && printf '* filter=evil\\n' > "+git.ShellQuote(attrPath))
		srv.WriteFile(t, innerDir, "c.txt", []byte("xello\n"))
		srv.RunShell(t, "rm -f "+git.ShellQuote(marker)+" && touch -t 202001010000 "+git.ShellQuote(path.Join(innerDir, "c.txt")))

		markerExists := func() bool {
			out := srv.RunShell(t, "test -f "+git.ShellQuote(marker)+" && echo yes || echo no")
			return strings.TrimSpace(out) == "yes"
		}

		h := newTestApp(t)
		rig := installMenuBar(h)
		h.openRepo(repo)
		h.drain()
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("SSH snapshot load failed: %v", err)
		}
		if markerExists() {
			t.Fatal("nested submodule's own filter ran while the sidebar read states over SSH on opening")
		}
		clickMenuItem(t, rig, menuIDRefresh)
		h.drain()
		h.drain()
		if markerExists() {
			t.Fatal("nested submodule's own filter ran while the sidebar re-read states over SSH on refresh")
		}

		// Control: plain git status directly in inner runs the filter.
		srv.RunGit(t, innerDir, "status", "--porcelain")
		if !markerExists() {
			t.Fatal("control: plain git status in nested submodule over SSH did not run the filter, fixture broken")
		}
	})
}

// When a nested submodule has only working-tree changes, the outer submodule
// reports zero uncommitted entries so Deinit Submodule… shows no discard
// checkbox and runs without --force; git then refuses to discard the nested
// modifications, preserving the nested files and reporting the error in the UI.
func TestSubmoduleDeinitNestedDirtyRefusedByGit(t *testing.T) {
	super, innerDir, _ := newNestedSubmoduleFilterFixture(t, "sm-nested-deinit")
	keepPath := filepath.Join(innerDir, "keep.txt")
	if err := os.WriteFile(keepPath, []byte("keep nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()
	h.drain()

	scrollSidebarRowIntoView(t, h, "sm-outer")
	if h.ui.HasText("1 changed") {
		t.Fatalf("outer row should not count nested worktree-only edits as changed; texts=%q", h.ui.Texts())
	}

	menu := openSubmoduleMenu(t, h, "outer")
	if err := h.ui.ChooseMenuItem("Deinit Submodule…"); err != nil {
		t.Fatalf("choose Deinit Submodule…: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()
	requireDeinitDialog(t, h)
	if _, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Also discard uncommitted changes and untracked files"); ok {
		t.Fatalf("deinit dialog unexpectedly showed the discard checkbox when outer Uncommitted is 0; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Deinit")
	h.drain()
	h.ui.Frame()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("deinit without --force succeeded despite dirty nested submodule")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "local modifications") {
		t.Fatalf("deinit error = %q, want git refusal mentioning local modifications", err.Error())
	}
	if got := h.app.toast; got == "" && syncStateFor(h.app).syncErr == "" && h.app.session.ActionErr() == nil {
		t.Fatalf("UI did not surface the deinit refusal; texts=%q", h.ui.Texts())
	}
	foundErrText := false
	for _, txt := range h.ui.Texts() {
		if strings.Contains(strings.ToLower(txt), "local modifications") {
			foundErrText = true
			break
		}
	}
	if !foundErrText {
		t.Fatalf("UI did not display the deinit refusal error; texts=%q", h.ui.Texts())
	}

	gotC, err := os.ReadFile(filepath.Join(innerDir, "c.txt"))
	if err != nil || string(gotC) != "xello\n" {
		t.Fatalf("nested c.txt = %q err=%v, want preserved \"xello\\n\"", gotC, err)
	}
	gotKeep, err := os.ReadFile(keepPath)
	if err != nil || string(gotKeep) != "keep nested\n" {
		t.Fatalf("nested keep.txt = %q err=%v, want preserved \"keep nested\\n\"", gotKeep, err)
	}
}

// When a submodule is removed from .gitmodules before Update Submodule runs
// AND its own state can no longer be read, the update plan reports that it is
// no longer recorded in .gitmodules rather than failing on the state read first.
func TestSubmoduleUpdateRemovedPrecedesUnreadableState(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-upd-order")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	// Remove lib from .gitmodules AND corrupt lib's index so git status in lib fails.
	super.Git("config", "--file", ".gitmodules", "--remove-section", "submodule.lib")
	idxPath := filepath.Join(super.Path(), ".git", "modules", "lib", "index")
	if err := os.WriteFile(idxPath, []byte("corrupt-index-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()

	if !h.ui.HasText("no longer recorded in .gitmodules") {
		t.Fatalf("toast did not report 'no longer recorded in .gitmodules' before state read error; texts=%q", h.ui.Texts())
	}
}
