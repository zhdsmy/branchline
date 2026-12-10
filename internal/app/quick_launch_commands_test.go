package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

// menuBarShapeSpec pins every item of the application, File, View and
// Repository menus — type, role, ID, label and accelerator, in exact menu
// order — so the command-table refactor proves the menu bar's shape never
// moved. The application menu's role items name the running app; the lines
// build the name in exactly as the menu does. The Edit and Window menus
// hold no custom item, so they are out of this pin as they are out of the
// command table.
// This is the only shape pin of the application, File, View and Repository menus: adding an item there updates it here.
var menuBarShapeSpec = []struct {
	menu  string
	lines []string
}{
	{menu: "application", lines: []string{
		"0|normal|about||About " + mygo.App.Name() + "|",
		"1|normal||menu.check-for-updates|Check for Updates…|",
		"2|separator||||",
		"3|normal||menu.settings|Settings…|CmdOrCtrl+,",
		"4|separator||||",
		"5|normal|services||Services|",
		"6|separator||||",
		"7|normal|hide||Hide " + mygo.App.Name() + "|Cmd+H",
		"8|normal|hideOthers||Hide Others|Alt+Cmd+H",
		"9|normal|unhide||Show All|",
		"10|separator||||",
		"11|normal|quit||Quit " + mygo.App.Name() + "|Cmd+Q",
	}},
	{menu: "File", lines: []string{
		"0|normal||menu.file.new-tab|New Tab|CmdOrCtrl+T",
		"1|normal||menu.file.new-repository|New Repository…|",
		"2|normal||menu.file.clone|Clone…|Shift+CmdOrCtrl+N",
		"3|normal||menu.file.add-local-repository|Add Local Repository…|CmdOrCtrl+O",
		"4|normal||menu.file.add-ssh-repository|Add SSH Repository…|",
		"5|submenu||menu.file.open-recent|Open Recent|",
		"6|normal||menu.file.scan-repositories|Scan for Repositories…|",
		"7|normal||menu.file.quick-launch|Quick Launch…|CmdOrCtrl+P",
		"8|separator||||",
		"9|normal||menu.file.close-tab|Close Tab|CmdOrCtrl+W",
		"10|normal|close||Close Window|Shift+CmdOrCtrl+W",
	}},
	{menu: "View", lines: []string{
		"0|normal||menu.view.local-changes|Local Changes|CmdOrCtrl+1",
		"1|normal||menu.view.history|History|CmdOrCtrl+2",
		"2|separator||||",
		"3|normal||menu.view.refresh|Refresh|CmdOrCtrl+R",
		"4|normal||menu.view.activity|Activity|Alt+CmdOrCtrl+A",
		"5|separator||||",
		"6|normal|togglefullscreen||Toggle Full Screen|Ctrl+Cmd+F",
	}},
	{menu: "Repository", lines: []string{
		"0|normal||menu.repository.fetch|Fetch…|Shift+CmdOrCtrl+F",
		"1|normal||menu.repository.quick-fetch|Quick Fetch|Alt+Shift+CmdOrCtrl+F",
		"2|normal||menu.repository.pull|Pull…|Shift+CmdOrCtrl+L",
		"3|normal||menu.repository.quick-pull|Quick Pull|Alt+Shift+CmdOrCtrl+L",
		"4|normal||menu.repository.push|Push…|Shift+CmdOrCtrl+P",
		"5|normal||menu.repository.quick-push|Quick Push|Alt+Shift+CmdOrCtrl+P",
		"6|separator||||",
		"7|normal||menu.repository.save-stash|Save Stash…|Shift+CmdOrCtrl+H",
		"8|normal||menu.repository.quick-stash|Quick Stash|Alt+Shift+CmdOrCtrl+H",
		"9|separator||||",
		"10|normal||menu.repository.new-branch|New Branch…|Shift+CmdOrCtrl+B",
		"11|normal||menu.repository.new-tag|New Tag…|Shift+CmdOrCtrl+G",
		"12|normal||menu.repository.new-worktree|New Worktree…|",
		"13|separator||||",
		"14|normal||menu.repository.apply-patch|Apply Patch…|",
		"15|normal||menu.repository.apply-patch-clipboard|Apply Patch from Clipboard|",
		"16|normal||menu.repository.update-submodules|Update Submodules|",
		"17|normal||menu.repository.add-submodule|Add Submodule…|",
		"18|separator||||",
		"19|normal||menu.repository.show-in-finder|Show in Finder|Ctrl+CmdOrCtrl+O",
		"20|normal||menu.repository.open-in-terminal|Open in Terminal|Ctrl+CmdOrCtrl+T",
		"21|normal||menu.repository.open-in-editor|Open in Editor|",
		"22|separator||||",
		"23|submenu||menu.repository.custom-commands|Custom Commands|",
		"24|separator||||",
		"25|normal||menu.repository.reflog|Reflog…|",
		"26|normal||menu.repository.gitignore-template|Add .gitignore Template…|",
		"27|normal||menu.repository.lfs|Git LFS…|",
		"28|normal||menu.repository.statistics|Statistics…|",
		"29|normal||menu.repository.settings|Repository Settings…|",
	}},
}

// menuShapeLines writes the items of one menu exactly as menuBarShapeSpec
// spells them: one line per item, in order, holding the item index, type,
// role, ID, label and accelerator as NewMenu expanded them.
func menuShapeLines(items []*mygo.MenuItem) []string {
	lines := make([]string, 0, len(items))
	for i, it := range items {
		lines = append(lines, fmt.Sprintf("%d|%s|%s|%s|%s|%s", i, it.Type, it.Role, it.ID, it.Label, it.Accelerator))
	}
	return lines
}

// The application, File, View and Repository menus hold exactly the items
// of the specification, in order, including every separator and role item.
func TestMenuBarShapePinned(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)

	tops := rig.menu.Items()
	if len(tops) != 6 {
		t.Fatalf("top-level menus = %d, want 6", len(tops))
	}
	// application, File, (Edit), View, Repository, (Window): the pinned
	// menus sit at indexes 0, 1, 3 and 4.
	indexes := []int{0, 1, 3, 4}
	for i, group := range menuBarShapeSpec {
		top := tops[indexes[i]]
		got := menuShapeLines(top.Submenu)
		want := group.lines
		if len(got) != len(want) {
			t.Errorf("%s menu holds %d item(s), the shape wants %d:\ngot:\n%s\nwant:\n%s",
				group.menu, len(got), len(want), strings.Join(got, "\n"), strings.Join(want, "\n"))
			continue
		}
		for j, w := range want {
			if got[j] != w {
				t.Errorf("%s menu item %d:\n got %q\nwant %q", group.menu, j, got[j], w)
			}
		}
	}
}

// quickLaunchCommandRows is the palette rows carrying a command ID, in
// list order.
func quickLaunchCommandRows(items []command.Item) []command.Item {
	var out []command.Item
	for _, it := range items {
		if strings.HasPrefix(it.ID, "cmd:") {
			out = append(out, it)
		}
	}
	return out
}

// wantCommandRows is the menu commands the palette must list, in exact
// order: the application menu's Settings… first, then the File, View and
// Repository menus' commands in menu order, without Quick Launch… — the
// palette never lists itself. The triple is ID, title and detail.
// This is the only pin of the palette's command rows: adding a menu-bar
// command updates it here.
var wantCommandRows = [][3]string{
	{"cmd:menu.check-for-updates", "Check for Updates…", "App menu"},
	{"cmd:menu.settings", "Settings…", "App menu"},
	{"cmd:menu.file.new-tab", "New Tab", "File menu"},
	{"cmd:menu.file.new-repository", "New Repository…", "File menu"},
	{"cmd:menu.file.clone", "Clone…", "File menu"},
	{"cmd:menu.file.add-local-repository", "Add Local Repository…", "File menu"},
	{"cmd:menu.file.add-ssh-repository", "Add SSH Repository…", "File menu"},
	{"cmd:menu.file.scan-repositories", "Scan for Repositories…", "File menu"},
	{"cmd:menu.file.close-tab", "Close Tab", "File menu"},
	{"cmd:menu.view.local-changes", "Local Changes", "View menu"},
	{"cmd:menu.view.history", "History", "View menu"},
	{"cmd:menu.view.refresh", "Refresh", "View menu"},
	{"cmd:menu.view.activity", "Activity", "View menu"},
	{"cmd:menu.repository.fetch", "Fetch…", "Repository menu"},
	{"cmd:menu.repository.quick-fetch", "Quick Fetch", "Repository menu"},
	{"cmd:menu.repository.pull", "Pull…", "Repository menu"},
	{"cmd:menu.repository.quick-pull", "Quick Pull", "Repository menu"},
	{"cmd:menu.repository.push", "Push…", "Repository menu"},
	{"cmd:menu.repository.quick-push", "Quick Push", "Repository menu"},
	{"cmd:menu.repository.save-stash", "Save Stash…", "Repository menu"},
	{"cmd:menu.repository.quick-stash", "Quick Stash", "Repository menu"},
	{"cmd:menu.repository.new-branch", "New Branch…", "Repository menu"},
	{"cmd:menu.repository.new-tag", "New Tag…", "Repository menu"},
	{"cmd:menu.repository.new-worktree", "New Worktree…", "Repository menu"},
	{"cmd:menu.repository.apply-patch", "Apply Patch…", "Repository menu"},
	{"cmd:menu.repository.apply-patch-clipboard", "Apply Patch from Clipboard", "Repository menu"},
	{"cmd:menu.repository.update-submodules", "Update Submodules", "Repository menu"},
	{"cmd:menu.repository.add-submodule", "Add Submodule…", "Repository menu"},
	{"cmd:menu.repository.show-in-finder", "Show in Finder", "Repository menu"},
	{"cmd:menu.repository.open-in-terminal", "Open in Terminal", "Repository menu"},
	{"cmd:menu.repository.open-in-editor", "Open in Editor", "Repository menu"},
	{"cmd:menu.repository.reflog", "Reflog…", "Repository menu"},
	{"cmd:menu.repository.gitignore-template", "Add .gitignore Template…", "Repository menu"},
	{"cmd:menu.repository.lfs", "Git LFS…", "Repository menu"},
	{"cmd:menu.repository.statistics", "Statistics…", "Repository menu"},
	{"cmd:menu.repository.settings", "Repository Settings…", "Repository menu"},
}

// The palette lists the menu commands after the repositories and branches:
// exactly the specification's rows in order, each with the command keyword
// and the ID unique across the whole list. Quick Launch… never lists
// itself, and no role item — Quit, Close, Hide, the Edit menu's items —
// shows up. The accelerated rows draw the menu's shortcut, Fetch… as ⇧⌘F
// and Settings… as ⌘,.
func TestQuickLaunchCommandRowsListed(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-rows")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t, repo.StoreRepo())
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	rows := quickLaunchCommandRows(st.items)
	if len(rows) != len(wantCommandRows) {
		t.Fatalf("command rows = %d, want %d; rows = %q", len(rows), len(wantCommandRows), quickLaunchTitles(rows))
	}
	for i, want := range wantCommandRows {
		it := rows[i]
		if it.ID != want[0] {
			t.Errorf("command row %d ID = %q, want %q", i, it.ID, want[0])
		}
		if it.Title != want[1] {
			t.Errorf("command row %q title = %q, want %q", it.ID, it.Title, want[1])
		}
		if it.Detail != want[2] {
			t.Errorf("command row %q detail = %q, want %q", it.ID, it.Detail, want[2])
		}
		if it.Keywords != "command" {
			t.Errorf("command row %q keywords = %q, want command", it.ID, it.Keywords)
		}
	}

	// Commands come after every repository and branch row.
	lastBranch, firstCommand := -1, -1
	for i, it := range st.items {
		switch {
		case strings.HasPrefix(it.ID, "branch:"), strings.HasPrefix(it.ID, "remote:"):
			lastBranch = i
		case strings.HasPrefix(it.ID, "cmd:"):
			if firstCommand < 0 {
				firstCommand = i
			}
		}
	}
	if lastBranch < 0 {
		t.Fatal("no branch rows in the fixture; the ordering assertion proves nothing")
	}
	if firstCommand <= lastBranch {
		t.Errorf("first command row at %d, before the last branch row at %d", firstCommand, lastBranch)
	}

	// The palette itself and the role items are never rows.
	for _, it := range st.items {
		if it.ID == "cmd:"+menuIDQuickLaunch || it.Title == "Quick Launch…" {
			t.Errorf("the palette lists Quick Launch… itself")
		}
		for _, role := range []string{"Quit ", "Close Window", "Hide ", "Undo", "Copy", "Minimize"} {
			if strings.HasPrefix(it.Title, role) {
				t.Errorf("role item %q is a palette row", it.Title)
			}
		}
	}

	// IDs are unique across the whole list, commands included.
	seen := map[string]string{}
	for _, it := range st.items {
		if prev, dup := seen[it.ID]; dup {
			t.Errorf("duplicate row ID %q (%q and %q)", it.ID, prev, it.Title)
		}
		seen[it.ID] = it.Title
	}

	// The accelerated commands carry the menu's shortcut as the row's.
	byID := map[string]command.Item{}
	for _, it := range rows {
		byID[it.ID] = it
	}
	if got := ui.ShortcutText(byID["cmd:"+menuIDFetch].Shortcut.Mods, byID["cmd:"+menuIDFetch].Shortcut.Key); got != "⇧⌘F" {
		t.Errorf("Fetch… row shortcut = %q, want ⇧⌘F", got)
	}
	if got := ui.ShortcutText(byID["cmd:"+menuIDSettings].Shortcut.Mods, byID["cmd:"+menuIDSettings].Shortcut.Key); got != "⌘," {
		t.Errorf("Settings… row shortcut = %q, want ⌘,", got)
	}
	if it := byID["cmd:"+menuIDNewWorktree]; it.Shortcut.Key != ui.KeyUnknown {
		t.Errorf("New Worktree… row draws shortcut %+v, want none", it.Shortcut)
	}

	// Every command row's shortcut matches the exact expected modifiers and
	// key of the menu specification, and every non-accelerated item draws
	// none. (Quick Launch… is no row, and neither the Custom Commands nor the
	// Open Recent submenu nor the Window menu's tab cycling items are
	// command-table entries — the palette lists the custom commands under
	// their own custom: IDs, and the recent repositories and the tab cycling
	// not at all.)
	specAccel := map[string]string{}
	for _, group := range menuBarSpec {
		for _, w := range group.items {
			if w.id == menuIDQuickLaunch || w.id == menuIDCustomCommands || w.id == menuIDOpenRecent ||
				w.id == menuIDPreviousTab || w.id == menuIDNextTab {
				continue
			}
			specAccel["cmd:"+w.id] = w.accel
		}
	}
	for id, accel := range specAccel {
		it, ok := byID[id]
		if !ok {
			t.Errorf("specification entry %q missing from the rows", id)
			continue
		}
		menuID := strings.TrimPrefix(id, "cmd:")
		want, pinned := wantCommandShortcuts[menuID]
		if !pinned {
			t.Errorf("command %q missing from wantCommandShortcuts", menuID)
			continue
		}
		if it.Shortcut != want {
			t.Errorf("row %q (accel %q) shortcut = %+v, want %+v", id, accel, it.Shortcut, want)
		}
		if accel == "" && it.Shortcut.Key != ui.KeyUnknown {
			t.Errorf("row %q draws a shortcut though the menu item has no accelerator", id)
		}
		if accel != "" && it.Shortcut.Key == ui.KeyUnknown {
			t.Errorf("row %q draws no shortcut though the menu item accelerates %q", id, accel)
		}
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// The command rows grey exactly as the menu items do without the dialog
// gate: with no repository open the File entries, Settings… and Activity
// are enabled and everything repository-bound is disabled; with a fully
// provisioned repository open — dirty tree, a submodule recorded — every
// row is enabled, row for row the states the menu applied in the quiet
// frame before the palette opened. The open palette counts as a dialog,
// so a state reading the gated menu table would grey every row: it must
// not, neither on the very first frame the palette opens nor in the steady
// state after it, and the transition between frame 1 and frame 2 rebuilds
// nothing (no first-frame flicker).
func TestQuickLaunchCommandDisabledStates(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-grey")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")
	repo.WriteFile("a.txt", "one\ntwo\n")
	repo.WriteFile(".gitmodules", "[submodule \"lib\"]\n\tpath = lib\n\turl = ../lib\n")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	assertRowsMatch := func(phase string, rows []command.Item, expected map[string]bool) int {
		t.Helper()
		if len(rows) != len(wantCommandRows) {
			t.Fatalf("%s: command rows = %d, want %d; the state assertions would prove nothing", phase, len(rows), len(wantCommandRows))
		}
		enabledCount := 0
		for _, it := range rows {
			id := strings.TrimPrefix(it.ID, "cmd:")
			want := true
			if state, managed := expected[id]; managed {
				want = state
			}
			if it.Disabled != !want {
				t.Errorf("%s: row %q disabled = %v, want %v (expected enabled %v)", phase, it.ID, it.Disabled, !want, want)
			}
			if !it.Disabled {
				enabledCount++
			}
		}
		return enabledCount
	}

	noRepoUngated := h.app.commandEnabledStates()
	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	// First frame with no repository: rows already hold the exact ungated states.
	assertRowsMatch("no-repo frame 1", quickLaunchCommandRows(st.items), noRepoUngated)
	noRepoBuilds := st.builds
	// One more frame to the palette's steady state: the frame that opens
	// the palette still reads the pre-palette dialog count, so only the
	// frame after it shows what a gated reading would do to the rows.
	h.ui.Frame()
	if st.builds != noRepoBuilds {
		t.Errorf("no-repo steady frame rebuilt the palette list %d time(s), want 0 (first frame flickered)", st.builds-noRepoBuilds)
	}
	rows := quickLaunchCommandRows(st.items)
	assertRowsMatch("no-repo steady", rows, noRepoUngated)
	enabled := map[string]bool{}
	for _, it := range rows {
		enabled[it.ID] = !it.Disabled
	}
	// No repository: the File menu's commands, Settings… and Activity are
	// enabled, History and Fetch… are not.
	for _, id := range []string{menuIDNewTab, menuIDNewRepository, menuIDClone, menuIDAddLocalRepository, menuIDAddSSHRepository, menuIDScanRepositories, menuIDSettings, menuIDActivity} {
		if !enabled["cmd:"+id] {
			t.Errorf("row cmd:%s disabled without a repository", id)
		}
	}
	for _, id := range []string{menuIDLocalChanges, menuIDHistory, menuIDRefresh, menuIDFetch, menuIDQuickPush, menuIDNewBranch, menuIDShowInFinder, menuIDRepoSettings} {
		if enabled["cmd:"+id] {
			t.Errorf("row cmd:%s enabled without a repository", id)
		}
	}

	// Open the provisioned repository: with the palette closed the menu
	// applies the ungated states, and the rows of the reopened palette
	// must mirror them on the exact first frame and in steady state — every
	// one enabled in this fixture, with zero rebuilds between frame 1 and
	// frame 2.
	escapeCloses(t, h, func() bool { return !st.palette.Open })
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	baseline := menuGateStates(rig)
	if h.app.dialogOpen {
		t.Fatal("fixture: a dialog is open before the palette reopens; the baseline would be the gated one")
	}
	// Use a frame-counting tester so the first-frame check pins literally
	// one frame after Quick Launch… is clicked.
	frames := 0
	view := instantView(h.app.view)
	measure := ui.NewTester(func(c *ui.Context) {
		frames++
		view(c)
	}, 1200, 800)

	clickMenuItem(t, rig, menuIDQuickLaunch)
	before := frames
	measure.Frame()
	if ran := frames - before; ran != 1 {
		t.Fatalf("the first palette frame ran as %d frames, want exactly 1", ran)
	}
	if !st.palette.Open {
		t.Fatal("Quick Launch… did not open the palette on its first frame")
	}
	if !h.app.dialogOpen {
		t.Fatal("fixture: the open palette is not counted as a dialog on its first frame")
	}
	assertRowsMatch("repo first frame", quickLaunchCommandRows(st.items), baseline)
	assertRowsMatch("repo first frame vs commandEnabledStates", quickLaunchCommandRows(st.items), h.app.commandEnabledStates())
	buildsAfterFirst := st.builds

	// Second frame (steady state, dialogOpen is now true before quickLaunchView
	// runs): must neither rebuild nor grey the rows.
	before = frames
	measure.Frame()
	if ran := frames - before; ran != 1 {
		t.Fatalf("the steady palette frame ran as %d frames, want exactly 1", ran)
	}
	if st.builds != buildsAfterFirst {
		t.Errorf("steady frame after opening rebuilt the list %d time(s), want 0 (first frame flickered)", st.builds-buildsAfterFirst)
	}
	rows = quickLaunchCommandRows(st.items)
	enabledCount := assertRowsMatch("repo steady frame", rows, baseline)
	// The regression core: the palette counts as a dialog of this window,
	// and still the rows do not all grey.
	if !h.app.dialogOpen {
		t.Fatal("fixture: the open palette is not counted as a dialog")
	}
	if enabledCount < len(rows)-2 {
		t.Errorf("only %d of %d command rows enabled with an idle repository open; the palette must not read the gated menu states", enabledCount, len(rows))
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Choosing History from the palette switches the page exactly as the View
// menu does, and choosing Refresh reloads the repository: a commit made
// behind the application's back lands in the snapshot.
func TestQuickLaunchCommandRunsHistoryAndRefresh(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-run")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if h.app.route.page != pageChanges {
		t.Fatalf("fixture: initial page = %v, want Local Changes", h.app.route.page)
	}

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "history")
	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing History, want the History page", h.app.route.page)
	}
	if quickLaunchStateOf(h).palette.Open {
		t.Fatal("the palette stayed open after choosing History")
	}

	second := repo.CommitFile("b.txt", "two\n", "second commit")
	if h.app.session.Snapshot().Status.Head == second {
		t.Fatal("the snapshot already saw the new commit — the test proves nothing")
	}
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "refresh")
	h.drain()
	if got := h.app.session.Snapshot().Status.Head; got != second {
		t.Fatalf("after Refresh the snapshot HEAD = %q, want %q", got, second)
	}
}

// Choosing New Repository… from the palette opens its dialog exactly as
// the File menu does — no repository needed — and choosing New Branch…
// with a repository open opens the New Branch dialog: the frame after the
// choice counts it as a dialog of the window.
func TestQuickLaunchCommandOpensDialogs(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-dialog")
	first := repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.ui.Frame()

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "new repository")
	if !h.app.newRepoUI().open {
		t.Fatal("choosing New Repository… did not open its dialog")
	}
	h.ui.Frame()
	if !h.app.dialogOpen {
		t.Fatal("the frame after choosing New Repository… does not count the dialog")
	}
	h.app.closeNewRepoDialog(h.app.newRepoUI())
	h.ui.Frame()

	h.openRepo(repo.StoreRepo())
	h.drain()
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "new branch")
	st := h.app.branchCreateUI()
	if !st.open {
		t.Fatal("choosing New Branch… did not open the dialog")
	}
	if st.sourceRef != "refs/heads/main" {
		t.Fatalf("dialog sourceRef = %q, want refs/heads/main", st.sourceRef)
	}
	if st.expectedOID != first {
		t.Fatalf("dialog start commit = %q, want the main tip %q", st.expectedOID, first)
	}
	h.ui.Frame()
	if !h.app.dialogOpen {
		t.Fatal("the frame after choosing New Branch… does not count the dialog")
	}
	h.app.closeBranchCreateDialog()
	h.ui.Frame()
}

// Choosing Settings… or Activity from the palette opens the window through
// the same hook the menu item uses, once per choice.
func TestQuickLaunchCommandOpensSettingsAndActivity(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)
	settingsRec := installSettingsHooks(h)
	activityRec := installActivityHooks(h)
	h.ui.Frame()

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "settings")
	if settingsRec.opened != 1 {
		t.Fatalf("choosing Settings… opened the window %d time(s), want 1", settingsRec.opened)
	}

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "activity")
	if activityRec.opened != 1 {
		t.Fatalf("choosing Activity opened the window %d time(s), want 1", activityRec.opened)
	}
}

// A command chosen straight from the list executes only while it is
// enabled at that moment: the positive control opens the Push dialog, and
// once the session turns busy — Fetch…, Push… grey in the rebuilt list —
// the same choice opens nothing, exactly as the disabled menu item. An
// unknown command ID never does anything either.
func TestQuickLaunchCommandRechecksEnabledState(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-recheck")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, repo.StoreRepo())

	// Seed the palette cache and close it again, so the direct choices run
	// against a built list.
	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	escapeCloses(t, h, func() bool { return !st.palette.Open })
	h.ui.Frame()

	// Positive control: quiet window, command enabled, the choice executes.
	h.app.chooseQuickLaunch("cmd:" + menuIDPush)
	if !pushDialogUI(h.app).open {
		t.Fatal("the positive-control choice of Push… did not open the dialog")
	}
	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })
	h.ui.Frame()
	if framedDialogs != 0 {
		t.Fatalf("fixture: framedDialogs = %d on a quiet frame, want 0; the busy half would prove nothing", framedDialogs)
	}

	// The session turns busy: the list rebuilds with the sync commands
	// grey, and the same choice does nothing.
	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	openQuickLaunchThroughMenu(t, h, rig)
	foundPushRow := false
	for _, it := range quickLaunchCommandRows(st.items) {
		if it.ID == "cmd:"+menuIDPush {
			foundPushRow = true
			if !it.Disabled {
				t.Fatal("the Push… row did not grey once the session turned busy; the test proves nothing")
			}
		}
	}
	if !foundPushRow {
		t.Fatal("no Push… row in the palette; the test proves nothing")
	}
	escapeCloses(t, h, func() bool { return !st.palette.Open })
	h.ui.Frame()
	if framedDialogs != 0 {
		t.Fatalf("fixture: framedDialogs = %d after the palette closed, want 0", framedDialogs)
	}
	h.app.chooseQuickLaunch("cmd:" + menuIDPush)
	if pushDialogUI(h.app).open {
		t.Fatal("choosing the busy-disabled Push… opened its dialog")
	}
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("the disabled choice posted %d worker callback(s), want 0", ran)
	}
	h.app.session.busy = false
	h.app.session.busyLabel = ""
	h.ui.Frame()

	h.app.chooseQuickLaunch("cmd:no-such-command")
	h.app.chooseQuickLaunch("cmd:")
	if pushDialogUI(h.app).open || h.app.branchCreateUI().open {
		t.Fatal("an unknown command choice changed the app")
	}
	if got := h.app.session.BusyLabel(); got != "" {
		t.Fatalf("busy label = %q after the test manipulation, want cleared", got)
	}
}

// A dialog drawn in the very frame of the choice vetoes the command:
// History chosen by Enter while the Push dialog also draws goes nowhere —
// the choice is real, the palette closes — and once the dialog is gone the
// same kind of choice navigates.
func TestQuickLaunchCommandBlockedByFrameDialog(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-framedlg")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("history")
	// The Push dialog opens before the frame the Enter lands in, as a
	// worker's question or completion can in production: the frame draws
	// both, and the choice must not execute on top of it.
	h.app.openPushDialog()
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	st := quickLaunchStateOf(h)
	if st.palette.Open {
		t.Fatal("the palette stayed open after Enter; the choice never happened and the test proves nothing")
	}
	if h.app.route.page == pageHistory {
		t.Fatal("choosing History navigated though the frame drew the Push dialog")
	}
	if !pushDialogUI(h.app).open {
		t.Fatal("the Push dialog did not survive the refused choice")
	}

	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "history")
	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing History on a quiet frame, want the History page", h.app.route.page)
	}
}

// The command enabled states are an input of the item cache: quiet frames
// build nothing, a session turning busy rebuilds the list once — the
// affected rows grey — and turning idle again rebuilds once more.
func TestQuickLaunchCommandCacheRebuildsOnEnabledChanges(t *testing.T) {
	repo := newGitRepo(t, "ql-cmd-cache")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSyncRepo(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	before := st.builds
	if before == 0 {
		t.Fatal("the palette never built its item list; the test proves nothing")
	}
	for i := 0; i < 4; i++ {
		h.ui.Frame()
	}
	if st.builds != before {
		t.Fatalf("4 quiet frames rebuilt the list %d time(s), want 0", st.builds-before)
	}

	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	h.ui.Frame()
	if st.builds != before+1 {
		t.Fatalf("the session turning busy rebuilt the list %d time(s), want exactly 1", st.builds-before)
	}
	rowDisabled := map[string]bool{}
	for _, it := range st.items {
		if strings.HasPrefix(it.ID, "cmd:") {
			rowDisabled[it.ID] = it.Disabled
		}
	}
	if !rowDisabled["cmd:"+menuIDFetch] || !rowDisabled["cmd:"+menuIDNewBranch] {
		t.Error("the rebuilt list did not grey the busy-governed commands")
	}
	h.ui.Frame()
	if st.builds != before+1 {
		t.Fatalf("a busy quiet frame rebuilt the list %d time(s), want 0 more", st.builds-before-1)
	}

	h.app.session.busy = false
	h.app.session.busyLabel = ""
	h.ui.Frame()
	if st.builds != before+2 {
		t.Fatalf("the session turning idle rebuilt the list %d time(s), want exactly 1 more", st.builds-before-1)
	}
	for _, it := range st.items {
		if it.ID == "cmd:"+menuIDFetch && it.Disabled {
			t.Error("the Fetch… row stayed grey after the session turned idle")
		}
	}
	h.ui.Frame()
	if st.builds != before+2 {
		t.Fatalf("an idle quiet frame rebuilt the list %d time(s), want 0 more", st.builds-before-2)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// In an SSH repository the palette runs the commands exactly as in a local
// one: Open in Editor is grey for a repository without a local folder,
// choosing Fetch… opens the Fetch dialog, and choosing History switches
// the page.
func TestQuickLaunchCommandsLoopbackSSH(t *testing.T) {
	sshRepo, srv := loopbackSSHRepo(t)
	sshRepo.Name = "ql-cmd-ssh-server"
	srv.WriteFile(t, sshRepo.Path, "seed.txt", []byte("seed\n"))
	srv.RunGit(t, sshRepo.Path, "add", "--", "seed.txt")
	srv.RunGit(t, sshRepo.Path, "commit", "-m", "seed commit")
	bare := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, sshRepo.Path, "remote", "add", "origin", bare)
	srv.RunGit(t, sshRepo.Path, "push", "-u", "origin", "main")

	h := newTestApp(t)
	rig := installMenuBar(h)
	h.openRepo(sshRepo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if !h.app.session.Loaded() {
		t.Fatal("the SSH repository never loaded")
	}

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	foundEditor := false
	for _, it := range quickLaunchCommandRows(st.items) {
		if it.ID == "cmd:"+menuIDOpenInEditor {
			foundEditor = true
			if !it.Disabled {
				t.Error("Open in Editor is not grey in an SSH repository")
			}
		}
		if it.ID == "cmd:"+menuIDFetch && it.Disabled {
			t.Error("Fetch… is grey in an idle SSH repository")
		}
		if it.ID == "cmd:"+menuIDHistory && it.Disabled {
			t.Error("History is grey in an SSH repository")
		}
	}
	if !foundEditor {
		t.Fatal("no Open in Editor row in the palette; the test proves nothing")
	}

	chooseQuickLaunchQuery(t, h, "fetch")
	if !syncStateFor(h.app).fetchDlg.open {
		t.Fatal("choosing Fetch… in the SSH repository did not open the Fetch dialog")
	}
	escapeCloses(t, h, func() bool { return !syncStateFor(h.app).fetchDlg.open })

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "history")
	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing History in the SSH repository, want the History page", h.app.route.page)
	}
}

// wantCommandShortcuts pins the exact parsed shortcut of every command in
// appCommands — both modifiers and key — so any drift in accelerator parsing
// or upstream Key constants is caught for every single command, not only a
// sample.
var wantCommandShortcuts = map[string]command.Shortcut{
	menuIDCheckForUpdates:     {},
	menuIDSettings:            {Mods: ui.Cmd, Key: ui.KeyComma},
	menuIDNewTab:              {Mods: ui.Cmd, Key: ui.KeyT},
	menuIDCloseTab:            {Mods: ui.Cmd, Key: ui.KeyW},
	menuIDNewRepository:       {},
	menuIDClone:               {Mods: ui.Shift | ui.Cmd, Key: ui.KeyN},
	menuIDAddLocalRepository:  {Mods: ui.Cmd, Key: ui.KeyO},
	menuIDAddSSHRepository:    {},
	menuIDScanRepositories:    {},
	menuIDQuickLaunch:         {Mods: ui.Cmd, Key: ui.KeyP},
	menuIDLocalChanges:        {Mods: ui.Cmd, Key: ui.Key1},
	menuIDHistory:             {Mods: ui.Cmd, Key: ui.Key2},
	menuIDRefresh:             {Mods: ui.Cmd, Key: ui.KeyR},
	menuIDActivity:            {Mods: ui.Alt | ui.Cmd, Key: ui.KeyA},
	menuIDFetch:               {Mods: ui.Shift | ui.Cmd, Key: ui.KeyF},
	menuIDQuickFetch:          {Mods: ui.Alt | ui.Shift | ui.Cmd, Key: ui.KeyF},
	menuIDPull:                {Mods: ui.Shift | ui.Cmd, Key: ui.KeyL},
	menuIDQuickPull:           {Mods: ui.Alt | ui.Shift | ui.Cmd, Key: ui.KeyL},
	menuIDPush:                {Mods: ui.Shift | ui.Cmd, Key: ui.KeyP},
	menuIDQuickPush:           {Mods: ui.Alt | ui.Shift | ui.Cmd, Key: ui.KeyP},
	menuIDSaveStash:           {Mods: ui.Shift | ui.Cmd, Key: ui.KeyH},
	menuIDQuickStash:          {Mods: ui.Alt | ui.Shift | ui.Cmd, Key: ui.KeyH},
	menuIDNewBranch:           {Mods: ui.Shift | ui.Cmd, Key: ui.KeyB},
	menuIDNewTag:              {Mods: ui.Shift | ui.Cmd, Key: ui.KeyG},
	menuIDNewWorktree:         {},
	menuIDApplyPatch:          {},
	menuIDApplyPatchClipboard: {},
	menuIDUpdateSubmodules:    {},
	menuIDAddSubmodule:        {},
	menuIDShowInFinder:        {Mods: ui.Ctrl | ui.Cmd, Key: ui.KeyO},
	menuIDOpenInTerminal:      {Mods: ui.Ctrl | ui.Cmd, Key: ui.KeyT},
	menuIDOpenInEditor:        {},
	menuIDReflog:              {},
	menuIDGitignoreTemplate:   {},
	menuIDLFS:                 {},
	menuIDStatistics:          {},
	menuIDRepoSettings:        {},
}

// parseMenuAccelerator converts every accelerator the command table holds,
// and the conversions land on the exact modifiers and keys for every table
// entry as well as every letter, digit and comma. Spellings the menu bar
// never uses — unknown modifiers, keys outside one letter, one digit or the
// comma — fail instead of guessing, and the empty accelerator converts to
// the shortcut that draws nothing.
func TestParseMenuAccelerator(t *testing.T) {
	if len(appCommands) != len(wantCommandShortcuts) {
		t.Fatalf("appCommands has %d entries, wantCommandShortcuts pins %d", len(appCommands), len(wantCommandShortcuts))
	}
	for _, cmd := range appCommands {
		want, pinned := wantCommandShortcuts[cmd.ID]
		if !pinned {
			t.Errorf("table entry %q missing from wantCommandShortcuts", cmd.ID)
			continue
		}
		got, ok := parseMenuAccelerator(cmd.Accelerator)
		if !ok {
			t.Errorf("table entry %q accelerator %q does not convert", cmd.ID, cmd.Accelerator)
			continue
		}
		if got != want {
			t.Errorf("table entry %q accelerator %q = %+v, want %+v", cmd.ID, cmd.Accelerator, got, want)
		}
	}

	letters := []struct {
		ch  byte
		key ui.Key
	}{
		{'A', ui.KeyA}, {'B', ui.KeyB}, {'C', ui.KeyC}, {'D', ui.KeyD}, {'E', ui.KeyE},
		{'F', ui.KeyF}, {'G', ui.KeyG}, {'H', ui.KeyH}, {'I', ui.KeyI}, {'J', ui.KeyJ},
		{'K', ui.KeyK}, {'L', ui.KeyL}, {'M', ui.KeyM}, {'N', ui.KeyN}, {'O', ui.KeyO},
		{'P', ui.KeyP}, {'Q', ui.KeyQ}, {'R', ui.KeyR}, {'S', ui.KeyS}, {'T', ui.KeyT},
		{'U', ui.KeyU}, {'V', ui.KeyV}, {'W', ui.KeyW}, {'X', ui.KeyX}, {'Y', ui.KeyY},
		{'Z', ui.KeyZ},
	}
	for _, tc := range letters {
		for _, ch := range []byte{tc.ch, tc.ch + ('a' - 'A')} {
			accel := "CmdOrCtrl+" + string(ch)
			got, ok := parseMenuAccelerator(accel)
			if !ok || got.Mods != ui.Cmd || got.Key != tc.key {
				t.Errorf("accelerator %q = (%+v, %v), want (mods=%v key=%v, true)", accel, got, ok, ui.Cmd, tc.key)
			}
		}
	}
	digits := []struct {
		ch  byte
		key ui.Key
	}{
		{'0', ui.Key0}, {'1', ui.Key1}, {'2', ui.Key2}, {'3', ui.Key3}, {'4', ui.Key4},
		{'5', ui.Key5}, {'6', ui.Key6}, {'7', ui.Key7}, {'8', ui.Key8}, {'9', ui.Key9},
	}
	for _, tc := range digits {
		accel := "CmdOrCtrl+" + string(tc.ch)
		got, ok := parseMenuAccelerator(accel)
		if !ok || got.Mods != ui.Cmd || got.Key != tc.key {
			t.Errorf("accelerator %q = (%+v, %v), want (mods=%v key=%v, true)", accel, got, ok, ui.Cmd, tc.key)
		}
	}
	if got, ok := parseMenuAccelerator(""); !ok || got != (command.Shortcut{}) {
		t.Errorf("empty accelerator = %+v, %v, want the zero shortcut and success", got, ok)
	}

	for _, bad := range []string{"Hyper+X", "CmdOrCtrl", "CmdOrCtrl+Space", "CmdOrCtrl+Enter", "Cmd+Z", "Shift+", "CmdOrCtrl+ab", "+"} {
		if got, ok := parseMenuAccelerator(bad); ok {
			t.Errorf("accelerator %q converted to %+v, want failure", bad, got)
		}
	}
}
