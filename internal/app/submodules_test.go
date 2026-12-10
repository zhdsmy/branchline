package app

// Tests of the sidebar's Submodules section: the section appears only while
// the repository records submodules, its rows show the state of each
// submodule, and the rows open, copy and update submodules through their
// context menu. Updating re-reads .gitmodules and the risky submodules'
// states before running git submodule update, so a submodule removed or
// changed while its confirmation waited is never touched. The fixtures
// build their superprojects and submodule sources inside the tests' own
// temporary directories; nothing outside the temporary directories is
// touched.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
	"github.com/zhdsmy/branchline/internal/store"
)

// testMenuIDUpdateSubmodules is the menu ID the Repository menu's Update
// Submodules item must carry. It is a literal here, not the product
// constant, so the tests compile before the feature exists.
const testMenuIDUpdateSubmodules = "menu.repository.update-submodules"

// updateMoveExplanation is the sentence the update confirmation must show,
// verbatim: the update moves every listed submodule to the commit the
// repository records for it. Its presence proves the dialog opened, its
// absence that it did not — the dialog's title is also a menu item's text,
// so only a body line can tell.
const updateMoveExplanation = "Update moves each of them to the commit this repository records."

const updateReflogWarning = "Commits that are on no branch can then only be found in the reflog."

// allowFileProtocol permits git's file transport for the test process: the
// fixtures' submodule URLs are local paths, which git refuses without it
// since Git 2.38.1. The permission travels in the process environment of
// the one test, never in a configuration file.
func allowFileProtocol(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
}

// newSubmoduleFixture builds a superproject with one committed submodule at
// path lib cloned from a source repository with two commits, and returns
// the superproject and the source. The recorded commit is the source's
// main tip.
func newSubmoduleFixture(t *testing.T, name string) (super, sub *gitRepoFixture) {
	t.Helper()
	allowFileProtocol(t)
	sub = newGitRepo(t, name+"-src")
	sub.CommitFile("subfile.txt", "sub one\n", "sub one")
	sub.CommitFile("subfile.txt", "sub one\ntwo\n", "sub two")
	super = newGitRepo(t, name)
	super.CommitFile("main.txt", "main\n", "main commit")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "lib")
	super.Git("commit", "-q", "-m", "add lib")
	return super, sub
}

// addNestedSubmodule adds a second committed submodule of the superproject
// at deps/tool cloned from a fresh source.
func addNestedSubmodule(t *testing.T, super *gitRepoFixture, name string) *gitRepoFixture {
	t.Helper()
	src := newGitRepo(t, name)
	src.CommitFile("tool.txt", "tool\n", "tool commit")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src.Path(), "deps/tool")
	super.Git("commit", "-q", "-m", "add tool")
	return src
}

// openSubmoduleRepo opens the repository and drains until the snapshot load
// and the submodule state read it starts are both done, so the rows carry
// their states.
func openSubmoduleRepo(t *testing.T, h *testHarness, r store.Repo) {
	t.Helper()
	h.openRepo(r)
	h.drain()
	h.drain()
}

// submoduleRowKeys lists the keys of the row table's submodule rows in
// display order. Submodule rows key by "sm-" plus the submodule's path in
// the repository.
func submoduleRowKeys(h *testHarness) []string {
	var out []string
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if strings.HasPrefix(entry.key, "sm-") {
			out = append(out, strings.TrimPrefix(entry.key, "sm-"))
		}
	}
	return out
}

// openSubmoduleMenu right-clicks the submodule row of path and returns the
// menu it opened.
func openSubmoduleMenu(t *testing.T, h *testHarness, path string) []string {
	t.Helper()
	if err := h.ui.RightClick(path); err != nil {
		t.Fatalf("right-click submodule row %q: %v\ntexts=%q", path, err, h.ui.Texts())
	}
	return h.ui.Menu()
}

// submoduleGit runs git inside the superproject's submodule checkout.
func submoduleGit(t *testing.T, super *gitRepoFixture, subPath string, args ...string) string {
	t.Helper()
	return strings.TrimSpace(runGitCommand(t, filepath.Join(super.Path(), subPath), args...))
}

// repositoryMenuItems lists the labels of the Repository menu's items in
// order, separators as "-".
func repositoryMenuItems(t *testing.T, rig *menuBarRig) []string {
	t.Helper()
	var repoMenu *mygo.MenuItem
	for _, top := range rig.menu.Items() {
		if top.Label == "Repository" {
			repoMenu = top
		}
	}
	if repoMenu == nil {
		t.Fatal("no Repository menu in the menu bar")
	}
	var out []string
	for _, it := range repoMenu.Submenu {
		if it.Type == mygo.MenuItemSeparator {
			out = append(out, "-")
		} else {
			out = append(out, it.Label)
		}
	}
	return out
}

// confirmDialogOpen reports whether the update confirmation dialog is in
// the window, told by the explanation only its body carries.
func confirmDialogOpen(h *testHarness) bool {
	return h.ui.HasText(updateMoveExplanation)
}

// countExactText counts the text elements of the last frame reading exactly
// s. It lives in file_history_test.go; the state pieces of a submodule row
// are one element each, so the count tells how many rows carry the piece.

// A repository recording no submodule has no Submodules section at all:
// neither the header nor a single row shows, and the other sections stand
// exactly as they always did.
func TestSubmoduleSidebarHiddenWithoutSubmodules(t *testing.T) {
	repo := newGitRepo(t, "sm-no-section")
	repo.CommitFile("base.txt", "base\n", "initial commit")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if _, ok := sidebarSectionEntry(h, "Submodules"); ok {
		t.Fatal("Submodules section present in a repository without submodules")
	}
	if got := submoduleRowKeys(h); len(got) != 0 {
		t.Fatalf("submodule rows present without submodules: %q", got)
	}
	if _, ok := h.ui.Find("Submodules"); ok {
		t.Fatalf("Submodules header visible without submodules; texts=%q", h.ui.Texts())
	}
	// The sections a plain repository always had are still exactly there.
	for _, title := range []string{"Branches", "Remotes", "Tags", "Stashes"} {
		if _, ok := sidebarSectionEntry(h, title); !ok {
			t.Fatalf("%s section missing in a plain repository", title)
		}
	}
}

// With submodules recorded the Submodules section shows as the sidebar's
// last section, its count is the number of submodules, and the rows list
// the last path segment with the full path as their accessible name.
func TestSubmoduleSidebarListsSubmodules(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-list")
	addNestedSubmodule(t, super, "sm-list-tool")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	section, ok := sidebarSectionEntry(h, "Submodules")
	if !ok {
		t.Fatal("Submodules section missing with two recorded submodules")
	}
	if section.count != 2 {
		t.Fatalf("Submodules count = %d, want 2", section.count)
	}

	// The section stands last, after Stashes.
	rows := h.app.refsView.sidebarRows.rows
	stashIdx, smIdx := -1, -1
	lastSection := ""
	for i, entry := range rows {
		if entry.kind != sidebarRowSection {
			continue
		}
		lastSection = entry.title
		if entry.title == "Stashes" {
			stashIdx = i
		}
		if entry.title == "Submodules" {
			smIdx = i
		}
	}
	if stashIdx < 0 || smIdx < 0 || smIdx <= stashIdx {
		t.Fatalf("section order wrong: Stashes at %d, Submodules at %d", stashIdx, smIdx)
	}
	if lastSection != "Submodules" {
		t.Fatalf("last sidebar section = %q, want Submodules", lastSection)
	}

	got := submoduleRowKeys(h)
	if len(got) != 2 || got[0] != "lib" || got[1] != "deps/tool" {
		t.Fatalf("submodule rows = %q, want [lib deps/tool]", got)
	}

	// The rows show the last segment of the path: tool stands in the window
	// although no element is labeled it — the rows' labels are the full
	// paths — so the visible text of the nested row is its last segment.
	scrollSidebarRowIntoView(t, h, "sm-lib")
	if _, ok := h.ui.Find("lib"); !ok {
		t.Fatalf("row text lib missing; texts=%q", h.ui.Texts())
	}
	scrollSidebarRowIntoView(t, h, "sm-deps/tool")
	if _, ok := h.ui.Find("tool"); !ok {
		t.Fatalf("row text tool missing; texts=%q", h.ui.Texts())
	}
}

// Collapsing the Submodules section remembers the choice in the
// repository's settings: the rows hide, and reopening the repository —
// after opening another one — reads the section back collapsed.
func TestSubmoduleSidebarCollapsePersists(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-collapse")
	other := newGitRepo(t, "sm-collapse-other")
	other.CommitFile("o.txt", "other\n", "other commit")

	h := newTestApp(t)
	saved := h.openRepo(super.StoreRepo())
	h.drain()

	scrollSidebarRowIntoView(t, h, "sec-Submodules")
	mustClick(t, h, "Submodules")
	h.ui.Frame()
	if got := submoduleRowKeys(h); len(got) != 0 {
		t.Fatalf("submodule rows still listed after collapsing: %q", got)
	}
	meta, ok := h.store.Get(saved.ID)
	if !ok {
		t.Fatalf("repository %q missing from the store", saved.ID)
	}
	if expanded := meta.Local.SidebarSections.Submodules; expanded == nil || *expanded {
		t.Fatalf("SidebarSections.Submodules = %v, want a saved collapsed state", expanded)
	}

	// Opening another repository and coming back reloads the section
	// collapsed: the rows stay hidden.
	h.openRepo(other.StoreRepo())
	h.drain()
	h.openRepo(meta)
	h.drain()
	if _, ok := sidebarSectionEntry(h, "Submodules"); !ok {
		t.Fatal("Submodules section missing after reopening the repository")
	}
	if got := submoduleRowKeys(h); len(got) != 0 {
		t.Fatalf("submodule rows visible after reopening although the section is collapsed: %q", got)
	}

	// Expanding again lists the rows and remembers the expanded state.
	scrollSidebarRowIntoView(t, h, "sec-Submodules")
	mustClick(t, h, "Submodules")
	h.ui.Frame()
	if got := submoduleRowKeys(h); len(got) != 1 {
		t.Fatalf("submodule rows after expanding = %q, want 1 row", got)
	}
	meta, ok = h.store.Get(saved.ID)
	if !ok {
		t.Fatalf("repository %q missing from the store", saved.ID)
	}
	if expanded := meta.Local.SidebarSections.Submodules; expanded == nil || !*expanded {
		t.Fatalf("SidebarSections.Submodules after expanding = %v, want saved expanded", expanded)
	}
}

// The sidebar's filter box narrows the Submodules rows by their paths:
// non-matching rows drop out, the header count follows, and a filter
// matching nothing of the section shows the No matches placeholder where
// the section's rows stood.
func TestSubmoduleSidebarFilter(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-filter")
	addNestedSubmodule(t, super, "sm-filter-tool")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	// A segment deep in the path matches: the nested row stays, lib goes.
	typeSidebarFilter(t, h, "deps")
	if got := submoduleRowKeys(h); len(got) != 1 || got[0] != "deps/tool" {
		t.Fatalf("filtered by deps: rows = %q, want exactly [deps/tool]", got)
	}
	if count := sidebarSectionCount(t, h, "Submodules"); count != 1 {
		t.Fatalf("Submodules count under the deps filter = %d, want 1", count)
	}

	// The match is case-insensitive.
	typeSidebarFilter(t, h, "LIB")
	if got := submoduleRowKeys(h); len(got) != 1 || got[0] != "lib" {
		t.Fatalf("filtered by LIB: rows = %q, want exactly [lib]", got)
	}

	// Nothing of the section matches: No matches stands in it as the last
	// placeholder of the table.
	typeSidebarFilter(t, h, "zzz-no-such-submodule")
	if got := submoduleRowKeys(h); len(got) != 0 {
		t.Fatalf("rows under a filter matching nothing: %q", got)
	}
	placeholders := sidebarPlaceholderTexts(h)
	noMatches := 0
	for _, text := range placeholders {
		if text == "No matches" {
			noMatches++
		}
	}
	if noMatches != 2 {
		t.Fatalf("%d No matches placeholders, want 2 (Branches and Submodules); all placeholders %q", noMatches, placeholders)
	}
	if placeholders[len(placeholders)-1] != "No matches" {
		t.Fatalf("the last placeholder = %q, want the Submodules section's No matches; all placeholders %q",
			placeholders[len(placeholders)-1], placeholders)
	}

	// Clearing the box brings every row back.
	typeSidebarFilter(t, h, "")
	if got := submoduleRowKeys(h); len(got) != 2 {
		t.Fatalf("rows after clearing the filter = %q, want 2 rows", got)
	}
}

// A submodule in step with the recorded commit and without changes shows no
// state at all: no count, no marker, nothing beside its name.
func TestSubmoduleSidebarStateCleanShowsNothing(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-state-clean")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	scrollSidebarRowIntoView(t, h, "sm-lib")
	if _, ok := h.ui.Find("lib"); !ok {
		t.Fatalf("lib row missing; texts=%q", h.ui.Texts())
	}
	for _, marker := range []string{"↓", "↑", "changed", "Not checked out", "Different commit"} {
		if h.ui.HasText(marker) {
			t.Fatalf("the clean submodule row shows %q; texts=%q", marker, h.ui.Texts())
		}
	}
}

// The rows carry the state of their submodule: the ahead and behind counts
// against the recorded commit — each only when it is not zero — the count
// of uncommitted files, and Not checked out for one without a working tree.
func TestSubmoduleSidebarStates(t *testing.T) {
	allowFileProtocol(t)
	sub := newGitRepo(t, "sm-states-src")
	sub.CommitFile("subfile.txt", "sub one\n", "sub one")
	sub.CommitFile("subfile.txt", "sub one\ntwo\n", "sub two")
	sub.CommitFile("subfile.txt", "sub one\ntwo\nthree\n", "sub three")

	super := newGitRepo(t, "sm-states")
	super.CommitFile("main.txt", "main\n", "main commit")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "lib")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "behind")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "ahead")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "dirty")
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "gone")
	super.Git("commit", "-q", "-m", "add submodules")

	// behind: checked out one commit before the recorded one.
	submoduleGit(t, super, "behind", "checkout", "-q", "HEAD~1")
	// ahead: one commit on top of the recorded one, plus an uncommitted file.
	submoduleGit(t, super, "ahead", "commit", "-q", "--allow-empty", "-m", "ahead one")
	super.WriteFile("ahead/new.txt", "new\n")
	// dirty: one uncommitted file, the commit in step.
	super.WriteFile("dirty/new.txt", "new\n")
	// gone: deinitialized, no working tree of its own.
	super.Git("submodule", "deinit", "-q", "-f", "--", "gone")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	scrollSidebarRowIntoView(t, h, "sm-gone")

	// Every state piece is one text element: behind carries exactly the one
	// behind count and no ahead count anywhere, ahead the one ahead count,
	// and the uncommitted file count stands once for ahead and once for
	// dirty — the clean row carrying none of it.
	if n := countExactText(h.ui, "↓1"); n != 1 {
		t.Fatalf("%d rows show the behind count ↓1, want exactly 1; texts=%q", n, h.ui.Texts())
	}
	for _, text := range h.ui.Texts() {
		if strings.HasPrefix(text, "↑") {
			if text != "↑1" {
				t.Fatalf("unexpected ahead count %q; texts=%q", text, h.ui.Texts())
			}
		}
	}
	if n := countExactText(h.ui, "↑1"); n != 1 {
		t.Fatalf("%d rows show the ahead count ↑1, want exactly 1; texts=%q", n, h.ui.Texts())
	}
	if n := countExactText(h.ui, "1 changed"); n != 2 {
		t.Fatalf("%d rows show the uncommitted count 1 changed, want exactly 2 (ahead and dirty); texts=%q", n, h.ui.Texts())
	}
	if n := countExactText(h.ui, "Not checked out"); n != 1 {
		t.Fatalf("%d rows show Not checked out, want exactly 1; texts=%q", n, h.ui.Texts())
	}
}

// Only the first fifty submodules of the section read their state: with
// fifty-one recorded, the fifty-first's path never reaches any batch, and
// the whole read is the fixed three invocations of one batch — the ls-files
// of every measured path at once and the two scripts — whatever the number
// of submodules.
func TestSubmoduleSidebarStateLimit(t *testing.T) {
	allowFileProtocol(t)
	sub := newGitRepo(t, "sm-limit-src")
	sub.CommitFile("subfile.txt", "sub one\n", "sub one")

	super := newGitRepo(t, "sm-limit")
	super.CommitFile("main.txt", "main\n", "main commit")
	// 51 submodules, only the first checked out: the rest are registered in
	// .gitmodules and the index directly, which no command of this test
	// ever clones.
	super.Git("-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub.Path(), "m00")
	subHead := strings.TrimSpace(sub.Git("rev-parse", "HEAD"))
	var gitmodules strings.Builder
	gitmodules.WriteString("[submodule \"m00\"]\n\tpath = m00\n\turl = " + sub.Path() + "\n")
	for i := 1; i <= 50; i++ {
		name := fmt.Sprintf("m%02d", i)
		gitmodules.WriteString("[submodule \"" + name + "\"]\n\tpath = " + name + "\n\turl = " + sub.Path() + "\n")
		super.Git("update-index", "--add", "--cacheinfo", "160000,"+subHead+","+name)
	}
	super.WriteFile(".gitmodules", gitmodules.String())
	super.Git("add", ".gitmodules")
	super.Git("commit", "-q", "-m", "add 51 submodules")

	cmdLog := git.NewCommandLog()
	h := newTestApp(t)
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return session.DefaultOpenGitRepo(meta).WithCommandLog(cmdLog)
	}
	h.openRepo(super.StoreRepo())
	h.drain()
	h.drain()

	if got := submoduleRowKeys(h); len(got) != 51 {
		t.Fatalf("submodule rows = %d, want 51", len(got))
	}
	records, dropped := cmdLog.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records", dropped)
	}
	batchLsFiles, scripts := 0, 0
	for _, rec := range records {
		args := rec.Args
		if len(args) >= 4 && args[0] == "ls-files" && args[1] == "-s" && args[2] == "-z" && args[3] == "--" {
			batchLsFiles++
		}
		for _, arg := range args {
			// Other features script through the same alias — the tracker
			// rules read it too — so only the state read's own scripts
			// count, told by the temporary directory their texts share.
			if strings.HasPrefix(arg, "alias.branchlinescript=") && strings.Contains(arg, "branchline-substate") {
				scripts++
			}
			// The fifty-first submodule's path must never reach the state
			// read: not as an argument of the batch ls-files, not inside a
			// script's text. A plain "m50" substring cannot false-positive
			// here — no command of the reload names it for another reason.
			if strings.Contains(arg, "m50") {
				t.Fatalf("the fifty-first submodule's path reached the state read in %q", args)
			}
		}
	}
	if batchLsFiles != 1 {
		t.Fatalf("the state read ran %d batch ls-files invocations, want exactly 1", batchLsFiles)
	}
	if scripts != 2 {
		t.Fatalf("the state read ran %d batch scripts, want exactly 2", scripts)
	}
}

// Reloading the repository keeps the previous submodule states on screen
// until the new background state read publishes, so rows do not flash empty
// on every snapshot reload; a submodule removed from .gitmodules before the
// reload drops out immediately, and once the new read finishes the fresh
// states replace the old ones.
func TestSubmoduleSidebarReloadKeepsStatesUntilReadFinishes(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-reload-keep")
	addNestedSubmodule(t, super, "sm-reload-keep-tool")
	submoduleGit(t, super, "lib", "checkout", "-q", "HEAD~1")
	super.WriteFile("deps/tool/dirty.txt", "dirty\n")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	scrollSidebarRowIntoView(t, h, "sm-deps/tool")
	if !h.ui.HasText("↓1") {
		t.Fatalf("initial behind state ↓1 missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("1 changed") {
		t.Fatalf("initial dirty state 1 changed missing; texts=%q", h.ui.Texts())
	}

	// Remove deps/tool from .gitmodules and restore lib to the recorded
	// commit behind the app's back, then reload while holding the new
	// background state read so we can inspect the intermediate frame.
	super.Git("config", "--file", ".gitmodules", "--remove-section", "submodule.deps/tool")
	recorded := strings.TrimSpace(sub.Git("rev-parse", "HEAD"))
	submoduleGit(t, super, "lib", "checkout", "-q", recorded)

	h.queue.PauseWorkers()
	h.app.session.Reload()
	loadWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(loadWorker)
	h.queue.RunNext(t)

	// One frame processes the new snapshot and starts the state read, which
	// stays paused on the worker queue.
	h.ui.Frame()
	stateWorker := h.queue.WaitWorker(t)
	h.ui.Frame()

	if got := submoduleRowKeys(h); len(got) != 1 || got[0] != "lib" {
		t.Fatalf("submodule rows after reload = %q, want [lib]", got)
	}
	scrollSidebarRowIntoView(t, h, "sm-lib")
	if !h.ui.HasText("↓1") {
		t.Fatalf("previous state ↓1 flashed away before the reload's state read finished; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("1 changed") {
		t.Fatalf("removed submodule's state still visible after reload; texts=%q", h.ui.Texts())
	}

	// Releasing the state read replaces the old state with the fresh one.
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(stateWorker)
	h.drain()
	scrollSidebarRowIntoView(t, h, "sm-lib")
	if h.ui.HasText("↓1") {
		t.Fatalf("stale state ↓1 survived after the reload's state read finished; texts=%q", h.ui.Texts())
	}
}

// Open on a checked-out submodule resolves its top level, saves it into the
// repository list as a local repository, and opens it; opening the same
// submodule again reuses the entry.
func TestSubmoduleOpenCheckedOut(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-open")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	menu := openSubmoduleMenu(t, h, "lib")
	want := []string{"Open", "Update Submodule", "Init Submodule", "Sync Submodule URL", "Copy Path", "-", "Deinit Submodule…"}
	if len(menu) != len(want) {
		t.Fatalf("submodule menu %q, want exactly %q", menu, want)
	}
	for i, w := range want {
		if menu[i] != w {
			t.Fatalf("submodule menu item %d = %q, want %q; menu %q", i, menu[i], w, menu)
		}
	}
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()

	wantPath := realPath(t, filepath.Join(super.Path(), "lib"))
	if got := h.app.session.Meta().Path; got != wantPath {
		t.Fatalf("active repository path = %q, want the resolved submodule %q", got, wantPath)
	}
	if got := h.app.session.Meta().Kind; got != store.Local {
		t.Fatalf("active repository kind = %q, want local", got)
	}
	if storeRepoCount(h, wantPath) != 1 {
		t.Fatalf("store entries at %q = %d, want exactly 1", wantPath, storeRepoCount(h, wantPath))
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened submodule failed: %v", err)
	}
	if got := h.app.session.Snapshot().Status.Head; got != strings.TrimSpace(sub.Git("rev-parse", "HEAD")) {
		t.Fatalf("opened repository HEAD = %q, want the submodule's %q", got, strings.TrimSpace(sub.Git("rev-parse", "HEAD")))
	}

	// Opening the superproject back and the submodule again reuses the
	// entry: no second store entry appears.
	entries := len(h.store.Repos())
	h.openRepo(super.StoreRepo())
	h.drain()
	h.drain()
	menu = openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open again: %v; menu=%q", err, menu)
	}
	h.drain()
	if len(h.store.Repos()) != entries {
		t.Fatalf("store entries changed from %d to %d although the entry must be reused", entries, len(h.store.Repos()))
	}
	if storeRepoCount(h, wantPath) != 1 {
		t.Fatalf("store entries at %q = %d, want exactly 1 after reopening", wantPath, storeRepoCount(h, wantPath))
	}
}

// Double-clicking a submodule row opens it exactly as choosing Open in its
// menu does.
func TestSubmoduleOpenOnDoubleClick(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-open-double")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	doubleClick(t, h.ui, "lib")
	h.drain()
	wantPath := realPath(t, filepath.Join(super.Path(), "lib"))
	if got := h.app.session.Meta().Path; got != wantPath {
		t.Fatalf("active repository after double-clicking the row = %q, want %q", got, wantPath)
	}
}

// Open on a submodule without a working tree of its own is disabled in the
// menu, and double-clicking its row does nothing.
func TestSubmoduleOpenDisabledWhenNotCheckedOut(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-open-disabled")
	super.Git("submodule", "deinit", "-q", "-f", "--", "lib")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())
	before := len(h.store.Repos())
	originalPath := h.app.session.Meta().Path

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Open"); err == nil {
		t.Fatalf("Open is enabled on a submodule that is not checked out; menu=%q", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	doubleClick(t, h.ui, "lib")
	h.drain()
	if len(h.store.Repos()) != before {
		t.Fatalf("store entries changed from %d to %d although nothing may open", before, len(h.store.Repos()))
	}
	if got := h.app.session.Meta().Path; got != originalPath {
		t.Fatalf("active repository = %q, want the session untouched at %q", got, originalPath)
	}
}

// Open whose resolution fails — the submodule's directory vanished behind
// the application's back — explains itself in a toast, and the repository
// list gains nothing.
func TestSubmoduleOpenMissingDirectoryShowsToast(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-open-missing")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())
	before := len(h.store.Repos())
	originalPath := h.app.session.Meta().Path

	if err := os.RemoveAll(filepath.Join(super.Path(), "lib")); err != nil {
		t.Fatalf("delete the submodule directory: %v", err)
	}
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on the missing submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	if !h.ui.HasText("Cannot open submodule lib") {
		t.Fatalf("toast explaining the failed resolution missing; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != before {
		t.Fatalf("the repository list changed from %d to %d entries although the open failed", before, len(h.store.Repos()))
	}
	if got := h.app.session.Meta().Path; got != originalPath {
		t.Fatalf("active repository = %q, want the session untouched at %q", got, originalPath)
	}
}

// Open on a submodule deinitialized behind the application's back — leaving
// an empty directory whose git top level is now the superproject — refuses
// in the worker and explains itself in a toast instead of opening the
// superproject.
func TestSubmoduleOpenDeinitializedDirectoryShowsToast(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-open-deinit")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())
	before := len(h.store.Repos())
	originalPath := h.app.session.Meta().Path

	super.Git("submodule", "deinit", "-q", "-f", "--", "lib")
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open on the deinitialized submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	if !h.ui.HasText("Cannot open submodule lib") {
		t.Fatalf("toast explaining the deinitialized submodule missing; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != before {
		t.Fatalf("the repository list changed from %d to %d entries although the open failed", before, len(h.store.Repos()))
	}
	if got := h.app.session.Meta().Path; got != originalPath {
		t.Fatalf("active repository = %q, want the session untouched at %q", got, originalPath)
	}
}

// Copy Path puts the submodule's full path on the clipboard: the
// repository's path plus the submodule's path inside it.
func TestSubmoduleCopyPath(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-copy")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	h.ui.SetClipboard("")
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path: %v; menu=%q", err, menu)
	}
	got := h.ui.Clipboard()
	want := filepath.Join(h.app.session.Meta().Path, "lib")
	if got != want {
		t.Fatalf("clipboard = %q, want exactly %q", got, want)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("clipboard = %q, want an absolute path", got)
	}
}

// While a repository write runs, every item of the submodule row's menu
// disables: Update Submodule and Copy Path while the session is busy, Open
// as opening a worktree does, because it switches the repository the write
// is mutating.
func TestSubmoduleMenuDisabledWhileBusy(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-busy")

	h := newTestApp(t)
	openSubmoduleRepo(t, h, super.StoreRepo())

	h.queue.PauseWorkers()
	h.app.session.Do("holding write", func(r *git.Repo) error { return nil })
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the write worker is held")
	}

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err == nil {
		t.Fatalf("Update Submodule is enabled while a write runs; menu=%q", menu)
	}
	if err := h.ui.ChooseMenuItem("Copy Path"); err == nil {
		t.Fatal("Copy Path is enabled while a write runs")
	}
	if err := h.ui.ChooseMenuItem("Open"); err == nil {
		t.Fatal("Open is enabled while a write runs")
	}
	h.ui.CloseMenu()

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	h.drain()
}

// Updating a submodule checked out behind the recorded commit moves it to
// the recorded commit without a confirmation dialog, exactly as updating a
// deinitialized submodule checks the recorded commit out.
func TestSubmoduleUpdateBehindAndNotCheckedOut(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-update-behind")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	// Behind: the submodule's HEAD moves to the recorded commit.
	submoduleGit(t, super, "lib", "checkout", "-q", "HEAD~1")
	h.app.session.Reload()
	h.drain()
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("updating the behind submodule failed: %v", err)
	}
	if confirmDialogOpen(h) {
		t.Fatalf("a confirmation dialog opened although the submodule had nothing to lose; texts=%q", h.ui.Texts())
	}
	recorded := strings.TrimSpace(sub.Git("rev-parse", "HEAD"))
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != recorded {
		t.Fatalf("submodule HEAD after update = %q, want the recorded %q", got, recorded)
	}

	// Not checked out: the update clones the working tree back at the
	// recorded commit.
	super.Git("submodule", "deinit", "-q", "-f", "--", "lib")
	h.app.session.Reload()
	h.drain()
	h.drain()

	menu = openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule on the deinitialized row: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("updating the not-checked-out submodule failed: %v", err)
	}
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != recorded {
		t.Fatalf("submodule HEAD after the clone-back update = %q, want the recorded %q", got, recorded)
	}
	if data, err := os.ReadFile(filepath.Join(super.Path(), "lib", "subfile.txt")); err != nil || !strings.Contains(string(data), "sub one") {
		t.Fatalf("submodule file after the update = %q err=%v, want the checked-out content", data, err)
	}
}

// The update runs through the session's write path: one Activity entry
// records it with the git commands it ran.
func TestSubmoduleUpdateEntersActivity(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-update-activity")
	submoduleGit(t, super, "lib", "checkout", "-q", "HEAD~1")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	var updateEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Update submodule lib") {
			updateEntry = e
		}
	}
	if updateEntry == nil {
		labels := []string{}
		for _, e := range activityEntries(h) {
			labels = append(labels, e.Label)
		}
		t.Fatalf("no Update submodule entry among the activity entries %q", labels)
	}
	commands := entryCommands(t, updateEntry)
	ranUpdate := false
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "update" {
			ranUpdate = true
		}
	}
	if !ranUpdate {
		t.Fatalf("the activity entry holds no git submodule update command; commands %v", commands)
	}
}

// A submodule removed from .gitmodules after the click is never updated:
// the worker re-reads the submodule list, refuses, and git submodule update
// never runs.
func TestSubmoduleUpdateRefusesWhenPathRemoved(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-update-guard")
	submoduleGit(t, super, "lib", "checkout", "-q", "HEAD~1")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	// The pre-write read is gated; release it and run its completion, which
	// starts the write — that worker gates in turn. Then remove the
	// submodule from .gitmodules behind the application's back, before the
	// write runs.
	readWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(readWorker)
	h.queue.RunNext(t)
	writeWorker := h.queue.WaitWorker(t)

	headBefore := submoduleGit(t, super, "lib", "rev-parse", "HEAD")
	super.Git("config", "--file", ".gitmodules", "--remove-section", "submodule.lib")

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("the update of a removed submodule succeeded, want the guard's refusal")
	}
	var updateEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Update submodule") {
			updateEntry = e
		}
	}
	if updateEntry == nil {
		t.Fatalf("no Update submodule entry among %d activity entries", len(activityEntries(h)))
	}
	commands := entryCommands(t, updateEntry)
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "update" {
			t.Fatalf("git submodule update ran although the guard must refuse; commands %v", commands)
		}
	}
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("the submodule moved to %q although the update was refused, want still %q", got, headBefore)
	}
}

// A submodule with a commit ahead of the recorded one asks before updating:
// the dialog names it with its ahead count, explains the move, and Cancel
// runs nothing.
func TestSubmoduleUpdateAheadConfirmCancel(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-confirm-cancel")
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead one")
	headBefore := submoduleGit(t, super, "lib", "rev-parse", "HEAD")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()

	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open for an ahead submodule; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("lib") {
		t.Fatalf("the dialog does not name the submodule; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("1 commit ahead") {
		t.Fatalf("the dialog does not count the ahead commits; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText(updateReflogWarning) {
		t.Fatalf("the dialog does not warn about unreachable commits; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Cancel")
	h.drain()
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Update submodule") {
			t.Fatalf("Cancel still ran the update %q", e.Label)
		}
	}
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("the submodule moved to %q although the dialog was canceled, want still %q", got, headBefore)
	}
}

// Confirming the update of an ahead submodule moves it to the recorded
// commit exactly as a clean update does.
func TestSubmoduleUpdateAheadConfirmed(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-confirm-update")
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead one")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()
	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Update")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the confirmed update failed: %v", err)
	}
	recorded := strings.TrimSpace(sub.Git("rev-parse", "HEAD"))
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != recorded {
		t.Fatalf("submodule HEAD after the confirmed update = %q, want the recorded %q", got, recorded)
	}
}

// A submodule whose state changed after the confirmation was given is never
// updated: the worker re-reads the states, refuses, and git submodule
// update never runs.
func TestSubmoduleUpdateConfirmStateChangedRefuses(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-confirm-stale")
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead one")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	readWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(readWorker)
	h.drain()
	h.ui.Frame()
	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open; texts=%q", h.ui.Texts())
	}

	// The user confirms, and another commit lands in the submodule before
	// the write worker runs.
	h.queue.PauseWorkers()
	mustClick(t, h, "Update")
	writeWorker := h.queue.WaitWorker(t)
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead two")
	headBefore := submoduleGit(t, super, "lib", "rev-parse", "HEAD")
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("the update of a changed submodule succeeded, want the re-check's refusal")
	}
	var updateEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Update submodule") {
			updateEntry = e
		}
	}
	if updateEntry == nil {
		t.Fatalf("no Update submodule entry among %d activity entries", len(activityEntries(h)))
	}
	commands := entryCommands(t, updateEntry)
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "update" {
			t.Fatalf("git submodule update ran although the state changed; commands %v", commands)
		}
	}
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("the submodule moved to %q although the update was refused, want still %q", got, headBefore)
	}
}

// A submodule with uncommitted files but no ahead commits asks exactly as
// an ahead one does, with the count of its uncommitted files.
func TestSubmoduleUpdateDirtyConfirm(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-confirm-dirty")
	super.WriteFile("lib/dirty.txt", "dirty\n")
	headBefore := submoduleGit(t, super, "lib", "rev-parse", "HEAD")

	h := newTestApp(t)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()
	h.ui.Frame()

	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open for a dirty submodule; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("1 uncommitted file") {
		t.Fatalf("the dialog does not count the uncommitted files; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Cancel")
	h.drain()
	if got := submoduleGit(t, super, "lib", "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("the submodule moved to %q although the dialog was canceled, want still %q", got, headBefore)
	}
}

// Update Submodules in the Repository menu stands in the group behind Apply
// Patch…, enabled exactly while the repository records submodules and no
// operation is in flight.
func TestMenuBarUpdateSubmodulesPositionAndEnabled(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-update")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())

	it := menuItem(t, rig, testMenuIDUpdateSubmodules)
	if it.Label != "Update Submodules" {
		t.Fatalf("item label = %q, want Update Submodules", it.Label)
	}
	if it.Accelerator != "" {
		t.Fatalf("item accelerator = %q, want none", it.Accelerator)
	}
	if !it.IsEnabled() {
		t.Fatal("Update Submodules disabled in a repository with submodules")
	}

	// The item stands inside the Apply Patch… group, behind Apply Patch…
	// and Apply Patch from Clipboard: Add Submodule…, then the separator
	// and Show in Finder follow it.
	items := repositoryMenuItems(t, rig)
	applyIdx, clipIdx, updateIdx, addIdx, finderIdx := -1, -1, -1, -1, -1
	for i, entry := range items {
		switch entry {
		case "Apply Patch…":
			applyIdx = i
		case "Apply Patch from Clipboard":
			clipIdx = i
		case "Update Submodules":
			updateIdx = i
		case "Add Submodule…":
			addIdx = i
		case "Show in Finder":
			finderIdx = i
		}
	}
	if applyIdx < 0 || clipIdx < 0 || updateIdx < 0 || addIdx < 0 || finderIdx < 0 {
		t.Fatalf("Repository menu items %q miss one of Apply Patch…, Apply Patch from Clipboard, Update Submodules, Add Submodule…, Show in Finder", items)
	}
	if clipIdx != applyIdx+1 || updateIdx != clipIdx+1 {
		t.Fatalf("Apply Patch from Clipboard at %d and Update Submodules at %d, want the two directly behind Apply Patch… at %d; items %q", clipIdx, updateIdx, applyIdx, items)
	}
	if addIdx != updateIdx+1 || items[addIdx+1] != "-" || finderIdx != addIdx+2 {
		t.Fatalf("Update Submodules is not inside the Apply Patch… group ahead of Add Submodule…; items %q", items)
	}

	// Without submodules the item is disabled.
	plain := newGitRepo(t, "sm-menu-plain")
	plain.CommitFile("p.txt", "p\n", "plain commit")
	h.openRepo(plain.StoreRepo())
	h.drain()
	if it.IsEnabled() {
		t.Fatal("Update Submodules enabled in a repository without submodules")
	}
}

// Choosing Update Submodules updates every submodule: both the behind one
// and the not-checked-out one end on their recorded commits, without a
// confirmation when nothing is ahead or dirty.
func TestMenuBarUpdateSubmodulesUpdatesAll(t *testing.T) {
	super, sub := newSubmoduleFixture(t, "sm-menu-update-all")
	tool := addNestedSubmodule(t, super, "sm-menu-update-all-tool")
	submoduleGit(t, super, "lib", "checkout", "-q", "HEAD~1")
	super.Git("submodule", "deinit", "-q", "-f", "--", "deps/tool")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	clickMenuItem(t, rig, testMenuIDUpdateSubmodules)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Update Submodules failed: %v", err)
	}
	if confirmDialogOpen(h) {
		t.Fatalf("a confirmation dialog opened although nothing was ahead or dirty; texts=%q", h.ui.Texts())
	}
	if got, want := submoduleGit(t, super, "lib", "rev-parse", "HEAD"), strings.TrimSpace(sub.Git("rev-parse", "HEAD")); got != want {
		t.Fatalf("lib HEAD after Update Submodules = %q, want the recorded %q", got, want)
	}
	if got, want := submoduleGit(t, super, "deps/tool", "rev-parse", "HEAD"), strings.TrimSpace(tool.Git("rev-parse", "HEAD")); got != want {
		t.Fatalf("deps/tool HEAD after Update Submodules = %q, want the recorded %q", got, want)
	}
}

// With several risky submodules the confirmation of Update Submodules lists
// every one of them.
func TestMenuBarUpdateSubmodulesConfirmListsAll(t *testing.T) {
	super, _ := newSubmoduleFixture(t, "sm-menu-confirm-all")
	addNestedSubmodule(t, super, "sm-menu-confirm-all-tool")
	submoduleGit(t, super, "lib", "commit", "-q", "--allow-empty", "-m", "ahead one")
	super.WriteFile("deps/tool/dirty.txt", "dirty\n")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, super.StoreRepo())
	h.drain()

	clickMenuItem(t, rig, testMenuIDUpdateSubmodules)
	h.drain()
	h.ui.Frame()

	if !confirmDialogOpen(h) {
		t.Fatalf("the confirmation dialog did not open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("lib") || !h.ui.HasText("deps/tool") {
		t.Fatalf("the dialog does not list both risky submodules; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("1 commit ahead") || !h.ui.HasText("1 uncommitted file") {
		t.Fatalf("the dialog does not count both risks; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Cancel")
	h.drain()
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Update submodules") {
			t.Fatalf("Cancel still ran the update %q", e.Label)
		}
	}
}
