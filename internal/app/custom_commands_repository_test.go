package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// menuBarRecorder is the test's menu bar sink: it counts the rebuilds the
// per-frame sync installs and adopts every rebuilt menu as the app's own,
// so test assertions always read the menu bar production would show.
type menuBarRecorder struct {
	calls int
}

// installMenuBarRecorder points the app's menu bar sink at a recorder and
// renders the frame that builds the first menu bar through it.
func installMenuBarRecorder(h *testHarness) *menuBarRecorder {
	rec := &menuBarRecorder{}
	h.app.menubarSink = func(m *mygo.Menu) {
		rec.calls++
		h.app.menubar = m
	}
	h.ui.Frame()
	return rec
}

// customCommandsSubmenuItems returns the items of the Repository menu's
// Custom Commands submenu as the menu bar currently installed holds them.
func customCommandsSubmenuItems(t *testing.T, h *testHarness) []*mygo.MenuItem {
	t.Helper()
	if h.app.menubar == nil {
		t.Fatal("the app has no menu bar")
	}
	parent := h.app.menubar.ItemByID(menuIDCustomCommands)
	if parent == nil {
		t.Fatal("no Custom Commands submenu in the Repository menu")
	}
	return parent.Submenu
}

// clickCustomCommandsMenuItem chooses the custom command item of the label
// exactly as the native menu would: through its own Click handler.
func clickCustomCommandsMenuItem(t *testing.T, h *testHarness, label string) {
	t.Helper()
	for _, it := range customCommandsSubmenuItems(t, h) {
		if it.Label == label {
			if it.Click == nil {
				t.Fatalf("custom command item %q has no Click handler", label)
			}
			it.Click(it, nil)
			return
		}
	}
	labels := []string{}
	for _, it := range customCommandsSubmenuItems(t, h) {
		labels = append(labels, it.Label)
	}
	t.Fatalf("no custom command item %q in the submenu; labels=%q", label, labels)
}

// customCommandMenuItem returns the submenu item of the label, nil when the
// submenu does not carry it.
func customCommandMenuItem(t *testing.T, h *testHarness, label string) *mygo.MenuItem {
	t.Helper()
	for _, it := range customCommandsSubmenuItems(t, h) {
		if it.Label == label {
			return it
		}
	}
	return nil
}

// quickLaunchCustomRows is the palette rows carrying a custom command ID, in
// list order.
func quickLaunchCustomRows(h *testHarness) []string {
	var out []string
	for _, it := range quickLaunchStateOf(h).items {
		if strings.HasPrefix(it.ID, "custom:") {
			out = append(out, it.ID+"|"+it.Title+"|"+it.Detail)
		}
	}
	return out
}

// countConfigKeyWrites reports how many recorded git invocations wrote the
// config key: `git config <key> <value>` exactly, so the reads a reload runs
// — `git config --list` and its kin — never count.
func countConfigKeyWrites(rec *recordingRunExecutor, key string) int {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	n := 0
	for _, args := range rec.cmds {
		if len(args) == 3 && args[0] == "config" && args[1] == key {
			n++
		}
	}
	return n
}

// The settings form offers the Repository target after Commit and Branch: it
// hints only the ${repo} placeholder, rejects a command using ${sha} with the
// same error the other targets give, and a saved repository command lists as
// "Repository · Git" or "Repository · Shell script". A hand-written command
// with an empty target — the repository default — edits like any other, while
// a repository-scoped one stays unsupported.
func TestCustomCommandRepositorySettingsForm(t *testing.T) {
	h := newTestApp(t)
	tt := openCustomCommandsPage(t, h)

	// The empty-list text names every place a command runs from.
	if !tt.HasText("No custom commands yet. Add one with Add Command… and run it from the Repository menu or Quick Launch, or from the context menu of a commit, a branch, a tag or a stash entry.") {
		t.Fatalf("empty-list text missing or stale; texts=%q", tt.Texts())
	}

	// The target pop-up offers Repository, and choosing it hints ${repo}
	// alone.
	if err := tt.Click("Add Command…"); err != nil {
		t.Fatalf("click Add Command…: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	chooseCommandFormSelect(t, tt, "Command target", "Repository")
	if !tt.HasText("Placeholders: ${repo}") {
		t.Fatalf("the repository target does not hint exactly ${{repo}}; texts=%q", tt.Texts())
	}
	if tt.HasText("${sha}") {
		t.Fatalf("the repository target hints ${{sha}}, which it does not offer; texts=%q", tt.Texts())
	}

	// A command using ${sha} cannot save: the error names the placeholder
	// and the target, and nothing reaches the store.
	setCommandField(t, tt, "Command name", "Mark repo")
	setCommandField(t, tt, "Command text", "config branchline.marker ${sha}")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm the sha draft: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("the Repository target has no ${sha} placeholder") {
		t.Fatalf("no repository-target placeholder error; texts=%q", tt.Texts())
	}
	if len(h.store.Settings().Commands) != 0 {
		t.Fatal("the ${sha} draft reached the store")
	}

	// Fixing the placeholder saves the command as a repository-targeted Git
	// one, and the list describes it so.
	setCommandField(t, tt, "Command text", "config branchline.marker ${repo}")
	if err := tt.Click("Add Command"); err != nil {
		t.Fatalf("confirm the fixed draft: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	prefs := h.store.Settings()
	if len(prefs.Commands) != 1 || prefs.Commands[0].Target != "repository" || prefs.Commands[0].Kind != "git" {
		t.Fatalf("store commands = %+v, want the one repository Git command", prefs.Commands)
	}
	if !tt.HasText("Repository · Git") {
		t.Fatalf("the row misses its Repository · Git description; texts=%q", tt.Texts())
	}

	// A shell command of the repository target lists as Repository · Shell
	// script.
	addCommandThroughForm(t, tt, "Stamp repo", "Repository", "Shell script", `printf '%s' "${repo}" > "${repo}/stamp.txt"`, false)
	prefs = h.store.Settings()
	if len(prefs.Commands) != 2 || prefs.Commands[1].Kind != "bash" || prefs.Commands[1].Target != "repository" {
		t.Fatalf("store commands = %+v, want the shell command second", prefs.Commands)
	}
	if !tt.HasText("Repository · Shell script") {
		t.Fatalf("the shell row misses its description; texts=%q", tt.Texts())
	}

	// A hand-written command with an empty target is the repository default:
	// it is supported and editable. One scoped to a single repository is not.
	seedCommands(t, h,
		store.CustomCommand{Name: "Handwritten", Command: "status", Kind: "git"},
		store.CustomCommand{Name: "Scoped", Command: "log", Kind: "git", Target: "repository", Scope: "repository"},
	)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit Handwritten"); !ok {
		t.Fatalf("the hand-written empty-target command offers no Edit button; texts=%q", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "Edit Scoped"); ok {
		t.Fatal("the repository-scoped command offers an Edit button")
	}

	// Editing the hand-written command opens the form primed with the
	// Repository target, and saving it unchanged keeps it valid.
	if err := tt.Click("Edit Handwritten"); err != nil {
		t.Fatalf("click Edit Handwritten: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if field, ok := tt.AccessByRole(ui.RolePopUpButton, "Command target"); !ok || field.Value != "Repository" {
		value := ""
		if ok {
			value = field.Value
		}
		t.Fatalf("edit form target = %q (found=%v), want Repository", value, ok)
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()

	// Duplicate names on the Repository target are rejected — whether the
	// existing command declared target "repository" or used the empty
	// repository default.
	for _, dupName := range []string{"Mark repo", "Handwritten"} {
		if err := tt.Click("Add Command…"); err != nil {
			t.Fatalf("click Add Command… for duplicate %q: %v; texts=%q", dupName, err, tt.Texts())
		}
		tt.Frame()
		chooseCommandFormSelect(t, tt, "Command target", "Repository")
		setCommandField(t, tt, "Command name", dupName)
		setCommandField(t, tt, "Command text", "status")
		if err := tt.Click("Add Command"); err != nil {
			t.Fatalf("confirm duplicate %q: %v; texts=%q", dupName, err, tt.Texts())
		}
		tt.Frame()
		wantErr := `another command of the Repository target is already named "` + dupName + `"`
		if !tt.HasText(wantErr) {
			t.Fatalf("duplicate %q error %q missing; texts=%q", dupName, wantErr, tt.Texts())
		}
		if err := tt.Click("Cancel"); err != nil {
			t.Fatalf("cancel duplicate %q: %v; texts=%q", dupName, err, tt.Texts())
		}
		tt.Frame()
	}
	if got := len(h.store.Settings().Commands); got != 4 {
		t.Fatalf("duplicate drafts altered store commands: count = %d, want 4", got)
	}
}

// The Repository menu carries a separator and the Custom Commands submenu
// after the Open in Editor group and before Repository Settings…: with no
// commands the submenu holds exactly one disabled "No Custom Commands" item,
// and with commands it lists them in the order the settings hold them.
func TestCustomCommandRepositoryMenuShapeAndOrder(t *testing.T) {
	h := newTestApp(t)
	installMenuBar(h)
	installMenuBarRecorder(h)

	if h.app.menubar == nil {
		t.Fatal("the app has no menu bar")
	}
	tops := h.app.menubar.Items()
	if len(tops) != 6 {
		t.Fatalf("top-level menus = %d, want 6", len(tops))
	}
	repoMenu := tops[4].Submenu
	editorIdx, parentIdx, settingsIdx := -1, -1, -1
	for i, it := range repoMenu {
		switch it.ID {
		case menuIDOpenInEditor:
			editorIdx = i
		case menuIDCustomCommands:
			parentIdx = i
		case menuIDRepoSettings:
			settingsIdx = i
		}
	}
	if editorIdx < 0 || parentIdx < 0 || settingsIdx < 0 {
		t.Fatalf("menu indexes editor=%d custom-commands=%d settings=%d; the group placement is missing", editorIdx, parentIdx, settingsIdx)
	}
	if !(editorIdx < parentIdx && parentIdx < settingsIdx) {
		t.Fatalf("Custom Commands at %d is not between Open in Editor (%d) and Repository Settings… (%d)", parentIdx, editorIdx, settingsIdx)
	}
	if repoMenu[parentIdx-1].Type != mygo.MenuItemSeparator {
		t.Errorf("the item before Custom Commands is %q, want a separator opening its group", repoMenu[parentIdx-1].Type)
	}
	// Reflog…, Add .gitignore Template…, Git LFS… and Statistics… share the
	// settings group right before Repository Settings…, so the separator
	// opening the group sits four items earlier.
	if repoMenu[settingsIdx-5].Type != mygo.MenuItemSeparator {
		t.Errorf("the item opening the settings group is %q, want a separator", repoMenu[settingsIdx-5].Type)
	}
	parent := repoMenu[parentIdx]
	if parent.Label != "Custom Commands" {
		t.Errorf("submenu label = %q, want Custom Commands", parent.Label)
	}
	if parent.Click != nil {
		t.Error("the Custom Commands submenu item has a Click handler; submenus open, they never act")
	}

	// No commands: exactly one disabled placeholder item, fixed shape.
	items := customCommandsSubmenuItems(t, h)
	if len(items) != 1 || items[0].Label != "No Custom Commands" {
		labels := []string{}
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		t.Fatalf("submenu without commands = %q, want exactly [No Custom Commands]", labels)
	}
	if !items[0].Disabled {
		t.Error("the No Custom Commands placeholder is enabled")
	}
	if items[0].Click != nil {
		t.Error("the No Custom Commands placeholder has a Click handler")
	}

	// Commands list in the settings' own order, not alphabetically.
	seedCommands(t, h,
		store.CustomCommand{Name: "Zulu sweep", Command: "config branchline.z ${repo}", Kind: "git", Target: "repository"},
		store.CustomCommand{Name: "Alpha sweep", Command: "config branchline.a ${repo}", Kind: "git", Target: "repository"},
		store.CustomCommand{Name: "Branch one", Command: "tag b-${branch}", Kind: "git", Target: "branch"},
		store.CustomCommand{Name: "Scoped one", Command: "log", Kind: "git", Target: "repository", Scope: "repository"},
	)
	h.ui.Frame()
	items = customCommandsSubmenuItems(t, h)
	labels := []string{}
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	if len(labels) != 2 || labels[0] != "Zulu sweep" || labels[1] != "Alpha sweep" {
		t.Fatalf("submenu labels = %q, want exactly [Zulu sweep Alpha sweep] in the settings order", labels)
	}
	// The item IDs are unique and carry the custom-command prefix.
	seen := map[string]bool{}
	for _, it := range items {
		if it.ID == "" {
			t.Errorf("item %q carries no ID", it.Label)
		}
		if seen[it.ID] {
			t.Errorf("duplicate item ID %q", it.ID)
		}
		seen[it.ID] = true
		if it.Click == nil {
			t.Errorf("item %q has no Click handler", it.Label)
		}
	}
}

// The Custom Commands submenu updates with the settings: adding, renaming and
// deleting a command through the store each rebuild the menu bar exactly once
// per frame with the new content, quiet frames never rebuild, and a store
// write outside the settings that leaves Open Recent unchanged — such as the
// appearance — leaves the menu bar alone. Opening the repository adds it to
// the Open Recent submenu and rebuilds the bar once, so the counts step over
// that rebuild as well. After a rebuild the enabled state of the menu items
// is applied again — the rebuilt items start enabled by template and must not
// stay so with no repository open.
func TestCustomCommandRepositoryMenuUpdatesOnSettingsChanges(t *testing.T) {
	repo := newGitRepo(t, "cc-menu-updates")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	rec := installMenuBarRecorder(h)
	if rec.calls != 1 {
		t.Fatalf("the first frame installed the menu bar %d time(s), want exactly 1", rec.calls)
	}

	// Quiet frames rebuild nothing.
	for i := 0; i < 5; i++ {
		h.ui.Frame()
	}
	if rec.calls != 1 {
		t.Fatalf("five quiet frames rebuilt the menu bar: sink calls = %d, want unchanged 1", rec.calls)
	}

	// With no repository open the placeholder is there and no command items
	// exist to mis-enable. Opening the repository advances the repository
	// list's revision, so the bar rebuilds once on the frame of the open.
	h.openRepo(repo.StoreRepo())
	h.drain()
	if rec.calls != 2 {
		t.Fatalf("opening the repository rebuilt the menu bar %d time(s), want exactly 2 in total", rec.calls)
	}

	// Adding a command rebuilds once and the item shows, enabled with the
	// idle repository.
	seedCommands(t, h,
		store.CustomCommand{Name: "Sweep one", Command: "config branchline.one ${repo}", Kind: "git", Target: "repository"},
	)
	h.ui.Frame()
	if rec.calls != 3 {
		t.Fatalf("adding a command rebuilt the menu bar %d time(s), want exactly 1 more than 2", rec.calls-2)
	}
	if it := customCommandMenuItem(t, h, "Sweep one"); it == nil {
		t.Fatal("Sweep one missing after its add")
	} else if !it.IsEnabled() {
		t.Error("Sweep one disabled with an idle repository open after the rebuild")
	}

	// Renaming rebuilds once and the new name replaces the old.
	prefs := h.store.Settings()
	prefs.Commands[0].Name = "Sweep renamed"
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if rec.calls != 4 {
		t.Fatalf("renaming a command rebuilt the menu bar %d time(s), want exactly 4", rec.calls)
	}
	if customCommandMenuItem(t, h, "Sweep renamed") == nil {
		t.Fatal("Sweep renamed missing after the rename")
	}
	if customCommandMenuItem(t, h, "Sweep one") != nil {
		t.Fatal("the old name survived the rename")
	}

	// Adding a second command rebuilds once; both list in order.
	seedCommands(t, h,
		store.CustomCommand{Name: "Sweep two", Command: "config branchline.two ${repo}", Kind: "git", Target: "repository"},
	)
	h.ui.Frame()
	if rec.calls != 5 {
		t.Fatalf("adding the second command rebuilt the menu bar %d time(s), want exactly 5", rec.calls)
	}
	items := customCommandsSubmenuItems(t, h)
	if len(items) != 2 || items[0].Label != "Sweep renamed" || items[1].Label != "Sweep two" {
		labels := []string{}
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		t.Fatalf("submenu after the second add = %q, want [Sweep renamed Sweep two]", labels)
	}

	// A store write outside the settings that leaves the Open Recent list
	// unchanged — the appearance — rebuilds nothing.
	if err := h.store.SetAppearance("dark"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if rec.calls != 5 {
		t.Fatalf("an appearance write rebuilt the menu bar: sink calls = %d, want unchanged 5", rec.calls)
	}

	// Deleting the commands rebuilds once and the placeholder returns.
	prefs = h.store.Settings()
	prefs.Commands = nil
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if rec.calls != 6 {
		t.Fatalf("deleting the commands rebuilt the menu bar %d time(s), want exactly 6", rec.calls)
	}
	items = customCommandsSubmenuItems(t, h)
	if len(items) != 1 || items[0].Label != "No Custom Commands" {
		t.Fatalf("submenu after the delete holds %d items, want the placeholder alone", len(items))
	}
	if items[0].IsEnabled() || items[0].Click != nil {
		t.Errorf("placeholder after delete with an idle repository open: enabled=%v click=%v, want disabled with no Click", items[0].IsEnabled(), items[0].Click != nil)
	}
	if allocs := testing.AllocsPerRun(50, h.app.syncMenuBarRebuild); allocs != 0 {
		t.Fatalf("syncMenuBarRebuild on a quiet frame allocates %.2f, want 0", allocs)
	}

	// The enabled state is re-applied after a rebuild: turning the session
	// busy, then rebuilding the menu bar through a settings change, leaves
	// the command items disabled — they start enabled by template, so only
	// the per-frame sync can grey them again.
	seedCommands(t, h,
		store.CustomCommand{Name: "Sweep three", Command: "config branchline.three ${repo}", Kind: "git", Target: "repository"},
	)
	h.ui.Frame()
	if rec.calls != 7 {
		t.Fatalf("seeding the third command rebuilt the menu bar %d time(s), want exactly 7", rec.calls)
	}
	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	h.ui.Frame()
	if it := customCommandMenuItem(t, h, "Sweep three"); it == nil || it.IsEnabled() {
		t.Fatal("Sweep three is not disabled while busy; the gate assertions below would prove nothing")
	}
	prefs = h.store.Settings()
	prefs.Commands[0].Name = "Sweep three renamed"
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if rec.calls != 8 {
		t.Fatalf("the busy-time rename rebuilt the menu bar %d time(s), want exactly 8", rec.calls)
	}
	if it := customCommandMenuItem(t, h, "Sweep three renamed"); it == nil {
		t.Fatal("Sweep three renamed missing after the busy-time rebuild")
	} else if it.IsEnabled() {
		t.Error("the rebuilt item is enabled while busy: the enabled state was not re-applied after the rebuild")
	}
	// The static items were re-applied too: Fetch… is disabled again in the
	// rig's record though the rebuilt item started enabled.
	if rig.states[menuIDFetch] != false {
		t.Error("Fetch… was not re-applied disabled after the rebuild while busy")
	}
	h.app.session.busy = false
	h.app.session.busyLabel = ""
	h.ui.Frame()
}

// A Git command of the repository target runs through the Repository menu
// with the repository's path substituted, and a shell command exports it as
// BRANCHLINE_REPO — byte for byte through a path carrying a space and a
// quote.
func TestCustomCommandRepositoryMenuRunsGitAndScript(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, `repo "with" space`)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := &gitRepoFixture{t: t, name: `repo "with" space`, dir: dir}
	repo.Git("init", "-b", "main")
	repo.Git("config", "user.name", "Branchline Test")
	repo.Git("config", "user.email", "test@branchline.local")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	installMenuBar(h)
	installMenuBarRecorder(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Mark repo", Command: "config branchline.marker ${repo}", Kind: "git", Target: "repository"},
		store.CustomCommand{Name: "Stamp repo", Command: `printf '%s' "${repo}" > "${repo}/cc-repo-stamp.txt"`, Kind: "bash", Target: "repository"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	wantPath := h.app.session.Meta().Path

	clickCustomCommandsMenuItem(t, h, "Mark repo")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Mark repo failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.marker"); got != wantPath {
		t.Fatalf("branchline.marker = %q, want the repository path %q byte for byte", got, wantPath)
	}

	clickCustomCommandsMenuItem(t, h, "Stamp repo")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Stamp repo failed: %v", err)
	}
	assertFileBytes(t, repo, "cc-repo-stamp.txt", wantPath)
	if !h.ui.HasText("Stamp repo finished") {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
}

// A repository command asking before running opens the confirmation first,
// with the rendered command naming the repository path; Cancel runs nothing —
// counted against a positive control — and Run alone runs it.
func TestCustomCommandRepositoryConfirmCancelAndRun(t *testing.T) {
	repo := newGitRepo(t, "cc-repo-confirm")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	installMenuBar(h)
	installMenuBarRecorder(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Ask mark", Command: "config branchline.askmark ${repo}", Kind: "git", Target: "repository", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()
	rec := installRecordingExecutor(t, h)
	wantPath := h.app.session.Meta().Path

	clickCustomCommandsMenuItem(t, h, "Ask mark")
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Ask mark"?`) {
		t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
	}
	wantDisplay := "git config branchline.askmark " + git.ShellQuote(wantPath)
	if !hasExactText(h.ui, wantDisplay) {
		t.Fatalf("dialog misses the rendered command %q; texts=%q", wantDisplay, h.ui.Texts())
	}
	if got := countConfigKeyWrites(rec, "branchline.askmark"); got != 0 {
		t.Fatalf("opening the confirmation ran %d config write(s), want 0", got)
	}

	// Cancel closes the dialog and runs nothing.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.drain()
	if hasExactText(h.ui, `Run "Ask mark"?`) {
		t.Fatal("the dialog survived its Cancel")
	}
	if got := countConfigKeyWrites(rec, "branchline.askmark"); got != 0 {
		t.Fatalf("the canceled command ran %d config write(s), want 0", got)
	}
	if out, err := tryGitCommand(repo.Path(), "config", "branchline.askmark"); err == nil {
		t.Fatalf("the canceled command still wrote branchline.askmark = %q", out)
	}

	// Choosing the item again and confirming with Run runs exactly the one
	// config write.
	clickCustomCommandsMenuItem(t, h, "Ask mark")
	h.ui.Frame()
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the confirmed command failed: %v", err)
	}
	if got := countConfigKeyWrites(rec, "branchline.askmark"); got != 1 {
		t.Fatalf("the confirmed command ran %d config write(s), want exactly 1", got)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.askmark"); got != wantPath {
		t.Fatalf("branchline.askmark = %q, want %q", got, wantPath)
	}
}

// While a dialog of the main window is open the command items are disabled
// and choosing one does nothing; the same holds with a write in flight, and
// with no repository open the items are disabled and silent. Once the gate
// lifts the same click runs.
func TestCustomCommandRepositoryMenuGates(t *testing.T) {
	repo := newGitRepo(t, "cc-menu-gates")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	installMenuBar(h)
	installMenuBarRecorder(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Sweep gated", Command: "config branchline.gated ${repo}", Kind: "git", Target: "repository"},
	)
	openSyncRepo(t, h, repo.StoreRepo())
	rec := installRecordingExecutor(t, h)
	h.ui.Frame()
	if it := customCommandMenuItem(t, h, "Sweep gated"); it == nil || !it.IsEnabled() {
		t.Fatal("Sweep gated is not enabled with an idle repository open; the gate assertions below would prove nothing")
	}

	// A dialog of the window gates the items.
	openPushDialogFromToolbar(t, h)
	if it := customCommandMenuItem(t, h, "Sweep gated"); it == nil {
		t.Fatal("Sweep gated missing with the Push dialog open")
	} else if it.IsEnabled() {
		t.Error("Sweep gated enabled with the Push dialog open")
	}
	clickCustomCommandsMenuItem(t, h, "Sweep gated")
	h.drain()
	if got := countConfigKeyWrites(rec, "branchline.gated"); got != 0 {
		t.Fatalf("the dialog-gated click ran %d config write(s), want 0", got)
	}
	for _, e := range activityEntries(h) {
		if e.label == "Sweep gated" {
			t.Fatal("the dialog-gated click recorded an activity entry")
		}
	}
	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })

	// A write in flight gates the items.
	repo.WriteFile("pending.txt", "pending\n")
	h.app.session.Reload()
	h.drain()
	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage pending.txt"); err != nil {
		t.Fatalf("click Stage pending.txt: %v", err)
	}
	stageWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the stage worker is held")
	}
	if it := customCommandMenuItem(t, h, "Sweep gated"); it.IsEnabled() {
		t.Error("Sweep gated enabled while a write is in flight")
	}
	clickCustomCommandsMenuItem(t, h, "Sweep gated")
	if got := gatedLen(h.queue); got != 0 {
		t.Fatalf("the busy-gated click spawned %d worker(s), want 0", got)
	}
	if got := countConfigKeyWrites(rec, "branchline.gated"); got != 0 {
		t.Fatalf("the busy-gated click ran %d config write(s), want 0", got)
	}
	if label := h.app.session.BusyLabel(); label == "Sweep gated" {
		t.Fatal("the busy-gated click started the command: the busy label took its name")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(stageWorker)
	h.drain()

	// The gate lifted: the same click runs.
	h.ui.Frame()
	if it := customCommandMenuItem(t, h, "Sweep gated"); !it.IsEnabled() {
		t.Fatal("Sweep gated still disabled after the gates lifted")
	}
	clickCustomCommandsMenuItem(t, h, "Sweep gated")
	h.drain()
	if got := countConfigKeyWrites(rec, "branchline.gated"); got != 1 {
		t.Fatalf("the ungated click ran %d config write(s), want exactly 1", got)
	}
}

// While the repository is still loading the items are disabled and choosing
// one does nothing, and with no repository open at all they are disabled and
// silent.
func TestCustomCommandRepositoryMenuLoadingAndNoRepo(t *testing.T) {
	repo := newGitRepo(t, "cc-menu-loading")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	installMenuBar(h)
	installMenuBarRecorder(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Sweep loading", Command: "config branchline.loading ${repo}", Kind: "git", Target: "repository"},
	)

	// No repository open: disabled and silent.
	h.ui.Frame()
	if it := customCommandMenuItem(t, h, "Sweep loading"); it == nil {
		t.Fatal("Sweep loading missing without a repository")
	} else if it.IsEnabled() {
		t.Error("Sweep loading enabled without a repository")
	}
	clickCustomCommandsMenuItem(t, h, "Sweep loading")
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("the no-repository click posted %d worker callback(s), want 0", ran)
	}

	// The repository open but never loaded: workers paused before the open
	// hold the first read, so the item stays disabled and the click silent.
	h.queue.PauseWorkers()
	h.openRepo(repo.StoreRepo())
	loadWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if h.app.session.Loaded() {
		t.Fatal("the repository loaded though its workers are held; the test proves nothing")
	}
	if it := customCommandMenuItem(t, h, "Sweep loading"); it.IsEnabled() {
		t.Error("Sweep loading enabled while the repository is still loading")
	}
	clickCustomCommandsMenuItem(t, h, "Sweep loading")
	if h.app.session.Busy() {
		t.Fatal("the loading-time click started an operation")
	}
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(loadWorker)
	h.drain()
	if !h.app.session.Loaded() {
		t.Fatal("the repository never loaded after the workers resumed")
	}
	if out, err := tryGitCommand(repo.Path(), "config", "branchline.loading"); err == nil {
		t.Fatalf("branchline.loading = %q: the loading-time or no-repository click wrote it", out)
	}

	// Loaded now: the item enables and the click runs.
	h.ui.Frame()
	if it := customCommandMenuItem(t, h, "Sweep loading"); !it.IsEnabled() {
		t.Fatal("Sweep loading still disabled after the repository loaded")
	}
	clickCustomCommandsMenuItem(t, h, "Sweep loading")
	h.drain()
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.loading"); got != h.app.session.Meta().Path {
		t.Fatalf("branchline.loading = %q, want the repository path %q", got, h.app.session.Meta().Path)
	}
}

// The repository path is taken when the item is clicked, not when the menu is
// built: an item built for one repository runs its command against the
// repository open at click time after a switch — even through the very item
// the rebuild the switch caused left behind.
func TestCustomCommandRepositoryClickTimeRepoPath(t *testing.T) {
	alpha := newGitRepo(t, "cc-click-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")
	beta := newGitRepo(t, "cc-click-beta")
	beta.CommitFile("b.txt", "two\n", "beta commit")

	h := newTestApp(t, alpha.StoreRepo(), beta.StoreRepo())
	installMenuBar(h)
	rec := installMenuBarRecorder(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Mark current", Command: "config branchline.current ${repo}", Kind: "git", Target: "repository"},
	)
	h.openRepo(alpha.StoreRepo())
	h.drain()
	h.ui.Frame()

	// Capture the menu item built while alpha was open, then switch to beta:
	// beta moves to the top of Open Recent, so the menu bar rebuilds and the
	// captured item leaves the menu — exactly the staleness of a menu the
	// user kept open across the rebuild. Its click must still read beta's
	// path, never the alpha it was built against.
	stale := customCommandMenuItem(t, h, "Mark current")
	if stale == nil {
		t.Fatal("Mark current missing before the switch; the fixture is broken")
	}
	callsBefore := rec.calls
	h.openRepo(beta.StoreRepo())
	h.drain()
	h.ui.Frame()
	if rec.calls == callsBefore {
		t.Fatal("switching the repository did not rebuild the menu bar; the captured item is not stale and the test proves nothing")
	}
	if customCommandMenuItem(t, h, "Mark current") == stale {
		t.Fatal("the rebuilt menu still holds the captured item; it is not stale and the test proves nothing")
	}

	if stale.Click == nil {
		t.Fatal("the captured item has no Click handler; the fixture is broken")
	}
	stale.Click(stale, nil)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Mark current failed: %v", err)
	}
	wantBeta := h.app.session.Meta().Path
	if got := gitOutTrim(t, beta.Path(), "config", "branchline.current"); got != wantBeta {
		t.Fatalf("beta branchline.current = %q, want beta's path %q", got, wantBeta)
	}
	if out, err := tryGitCommand(alpha.Path(), "config", "branchline.current"); err == nil {
		t.Fatalf("alpha branchline.current = %q: the click ran against the repository the menu was built for", out)
	}
}

// The palette lists the repository-targeted commands after the menu commands:
// the row titles the command, details it Custom command, keywords it custom
// command, and greys it without an open repository. Commands of other targets
// and unsupported ones never appear.
func TestCustomCommandRepositoryQuickLaunchRows(t *testing.T) {
	repo := newGitRepo(t, "cc-ql-rows")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Sweep the repo", Command: "config branchline.ql ${repo}", Kind: "git", Target: "repository"},
		store.CustomCommand{Name: "Commit only", Command: "tag c-${sha}", Kind: "git", Target: "commit"},
		store.CustomCommand{Name: "Scoped out", Command: "log", Kind: "git", Target: "repository", Scope: "repository"},
	)

	// Without a repository the row is listed but grey.
	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	customRows := 0
	for _, it := range st.items {
		if strings.HasPrefix(it.ID, "custom:") {
			customRows++
			if it.Title != "Sweep the repo" {
				t.Errorf("custom row title = %q, want Sweep the repo", it.Title)
			}
			if it.Detail != "Custom command" {
				t.Errorf("custom row detail = %q, want Custom command", it.Detail)
			}
			if it.Keywords != "custom command" {
				t.Errorf("custom row keywords = %q, want custom command", it.Keywords)
			}
			if !it.Disabled {
				t.Error("custom row enabled without a repository")
			}
		}
		if it.Title == "Commit only" || it.Title == "Scoped out" {
			t.Errorf("the %q command must not be a palette row", it.Title)
		}
	}
	if customRows != 1 {
		t.Fatalf("custom rows without a repository = %d, want exactly 1", customRows)
	}

	// The custom rows follow the menu command rows.
	lastCmd, firstCustom := -1, -1
	for i, it := range st.items {
		if strings.HasPrefix(it.ID, "cmd:") {
			lastCmd = i
		}
		if strings.HasPrefix(it.ID, "custom:") && firstCustom < 0 {
			firstCustom = i
		}
	}
	if lastCmd < 0 {
		t.Fatal("no menu command rows in the palette; the ordering assertion proves nothing")
	}
	if firstCustom < 0 || firstCustom <= lastCmd {
		t.Errorf("first custom row at %d, want it after the last menu command row at %d", firstCustom, lastCmd)
	}
	escapeCloses(t, h, func() bool { return !quickLaunchStateOf(h).palette.Open })

	// With the repository open the row enables.
	h.openRepo(repo.StoreRepo())
	h.drain()
	openQuickLaunchThroughMenu(t, h, rig)
	for _, it := range quickLaunchStateOf(h).items {
		if strings.HasPrefix(it.ID, "custom:") && it.Disabled {
			t.Error("custom row disabled with an idle repository open")
		}
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// Choosing a repository command from the palette runs it exactly as the menu
// click does — the confirmation of an asking command included.
func TestCustomCommandRepositoryQuickLaunchRuns(t *testing.T) {
	repo := newGitRepo(t, "cc-ql-run")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Zzzql mark", Command: "config branchline.qlmark ${repo}", Kind: "git", Target: "repository"},
		store.CustomCommand{Name: "Zzzql ask", Command: `printf '%s' "${repo}" > "${repo}/cc-ql-stamp.txt"`, Kind: "bash", Target: "repository", Confirm: true},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()
	wantPath := h.app.session.Meta().Path

	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "zzzql mark")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Zzzql mark failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.qlmark"); got != wantPath {
		t.Fatalf("branchline.qlmark = %q, want %q", got, wantPath)
	}

	// The confirming command opens its dialog before anything runs.
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "zzzql ask")
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Zzzql ask"?`) {
		t.Fatalf("confirm dialog missing after the palette choice; texts=%q", h.ui.Texts())
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "cc-ql-stamp.txt")); err == nil {
		t.Fatal("the confirming command ran before its confirmation")
	}
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Zzzql ask failed: %v", err)
	}
	assertFileBytes(t, repo, "cc-ql-stamp.txt", wantPath)
}

// A dialog drawn in the very frame of the choice vetoes the custom command,
// exactly as it vetoes a menu command: the Enter choosing it lands in the
// frame the Push dialog draws, nothing runs, and once the dialog is gone the
// same kind of choice runs.
func TestCustomCommandRepositoryQuickLaunchBlockedByFrameDialog(t *testing.T) {
	repo := newGitRepo(t, "cc-ql-framedlg")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.AddBareRemote("origin")

	h := newTestApp(t)
	rig := installMenuBar(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Zzzql gated", Command: "config branchline.qlgated ${repo}", Kind: "git", Target: "repository"},
	)
	openSyncRepo(t, h, repo.StoreRepo())

	openQuickLaunchThroughMenu(t, h, rig)
	h.ui.Type("zzzql gated")
	// The Push dialog opens before the frame the Enter lands in, as a
	// worker's question or completion can in production: the frame draws
	// both, and the command must not run on top of it.
	h.app.openPushDialog()
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	st := quickLaunchStateOf(h)
	if st.palette.Open {
		t.Fatal("the palette stayed open after Enter; the choice never happened and the test proves nothing")
	}
	if out, err := tryGitCommand(repo.Path(), "config", "branchline.qlgated"); err == nil {
		t.Fatalf("the command wrote branchline.qlgated = %q though the frame drew the Push dialog", out)
	}
	if !pushDialogUI(h.app).open {
		t.Fatal("the Push dialog did not survive the refused choice")
	}

	escapeCloses(t, h, func() bool { return !pushDialogUI(h.app).open })
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "zzzql gated")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the ungated choice failed: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.qlgated"); got != h.app.session.Meta().Path {
		t.Fatalf("branchline.qlgated = %q, want %q", got, h.app.session.Meta().Path)
	}
}

// The palette's item cache keys on the command list: changing the commands in
// the settings rebuilds the open palette's rows, while quiet frames build
// nothing and compare without allocating beyond the two settings reads the
// branch ordering already pays.
func TestCustomCommandRepositoryQuickLaunchFollowsSettings(t *testing.T) {
	repo := newGitRepo(t, "cc-ql-cache")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Zzzql one", Command: "config branchline.one ${repo}", Kind: "git", Target: "repository"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	if len(quickLaunchCustomRows(h)) != 1 {
		t.Fatalf("custom rows = %q, want exactly the one seeded command", quickLaunchCustomRows(h))
	}
	builds := st.builds
	for i := 0; i < 4; i++ {
		h.ui.Frame()
	}
	if st.builds != builds {
		t.Fatalf("4 quiet frames rebuilt the palette list %d time(s), want 0", st.builds-builds)
	}

	// The cache key pins the settings revision on its own: identical inputs
	// hit, and the revision moving alone — every other input byte for byte
	// the same — misses. The repository list's revision advancing on every
	// store save would rebuild the rows either way, so this comparison is
	// the only honest proof the key covers the commands.
	if !st.quickLaunchCacheHit(st.keyRepoRev, st.keySettingsRev, st.keyActiveID, st.keyHasRepo, st.keyCustomEnabled, st.keyBranch, st.keyLocal, st.keyRemote, st.keyRemotes, st.keyCmdSnap) {
		t.Fatal("the cache misses its own exact inputs; the freshness comparison itself is broken")
	}
	if st.quickLaunchCacheHit(st.keyRepoRev, st.keySettingsRev+1, st.keyActiveID, st.keyHasRepo, st.keyCustomEnabled, st.keyBranch, st.keyLocal, st.keyRemote, st.keyRemotes, st.keyCmdSnap) {
		t.Fatal("the cache hits with the settings revision moved alone: the command list is not part of the key")
	}
	if st.quickLaunchCacheHit(st.keyRepoRev, st.keySettingsRev, st.keyActiveID, st.keyHasRepo, !st.keyCustomEnabled, st.keyBranch, st.keyLocal, st.keyRemote, st.keyRemotes, st.keyCmdSnap) {
		t.Fatal("the cache hits with customEnabled flipped alone: custom command enablement is not part of the key")
	}

	// Renaming the command in the settings rebuilds once with the new name.
	prefs := h.store.Settings()
	prefs.Commands[0].Name = "Zzzql renamed"
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if st.builds != builds+1 {
		t.Fatalf("renaming the command rebuilt the palette list %d time(s), want exactly 1", st.builds-builds)
	}
	rows := quickLaunchCustomRows(h)
	if len(rows) != 1 || !strings.Contains(rows[0], "Zzzql renamed") {
		t.Fatalf("custom rows after the rename = %q, want the renamed command", rows)
	}

	// Quiet frames cost nothing beyond the two settings clones the branch
	// ordering reads pay either way: the measurement compares the open
	// palette's per-frame cache check against the cost of one settings read,
	// so an implementation cloning the settings or rebuilding in the check
	// fails it.
	noise := testing.AllocsPerRun(50, func() {
		_ = h.store.Settings()
	})
	quiet := testing.AllocsPerRun(50, func() {
		_ = h.app.quickLaunchItems(st)
	})
	if noise == 0 {
		t.Logf("settings read allocates nothing on this fixture; the quiet check must allocate nothing")
		if quiet != 0 {
			t.Fatalf("quickLaunchItems quiet check allocates %.2f per call, want 0", quiet)
		}
	} else if quiet != 2*noise {
		t.Fatalf("quickLaunchItems quiet check allocates %.2f per call, want exactly the %0.2f of the two branch-sort settings reads — the command comparison itself must allocate nothing", quiet, 2*noise)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// On a loopback SSH repository a shell command of the repository target runs
// on the server, with BRANCHLINE_REPO exporting the server-side path — here
// one carrying a space and a dollar sign.
func TestCustomCommandRepositoryLoopbackSSH(t *testing.T) {
	base, srv := loopbackSSHRepo(t)
	moved := srv.RunShell(t, "dirname -- "+git.ShellQuote(base.Path))
	moved = strings.TrimSpace(moved) + "/repo with $pace"
	repo := moveSSHRepo(t, base, srv, moved)

	h := newTestApp(t)
	installMenuBar(h)
	installMenuBarRecorder(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Stamp remote", Command: `printf '%s' "${repo}" > "${repo}/cc-ssh-stamp.txt"`, Kind: "bash", Target: "repository"},
	)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}
	if !h.app.session.Loaded() {
		t.Fatal("the SSH repository never loaded")
	}
	h.ui.Frame()
	if it := customCommandMenuItem(t, h, "Stamp remote"); it == nil || !it.IsEnabled() {
		t.Fatal("Stamp remote is not enabled in the loaded SSH repository")
	}

	clickCustomCommandsMenuItem(t, h, "Stamp remote")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Stamp remote failed: %v", err)
	}
	if got := string(srv.ReadFile(t, repo.Path, "cc-ssh-stamp.txt")); got != moved {
		t.Fatalf("remote cc-ssh-stamp.txt = %q, want the server path %q byte for byte", got, moved)
	}
}

// Adding, renaming, retargeting and deleting commands in the Settings window
// updates the Repository menu bar right away — without waiting for the main
// window to paint another frame — and subsequent quiet frames of the main
// window do not rebuild the menu bar again.
func TestCustomCommandRepositorySettingsFormSyncsMenuBar(t *testing.T) {
	repo := newGitRepo(t, "cc-settings-menubar")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	installMenuBar(h)
	rec := installMenuBarRecorder(h)
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.ui.Frame()
	calls := rec.calls

	tt := openCustomCommandsPage(t, h)

	// Add a repository command through the Settings form: the Repository menu
	// updates immediately without a main-window frame, enabled for the open
	// idle repository.
	addCommandThroughForm(t, tt, "Form sweep", "Repository", "Git", "config branchline.form ${repo}", false)
	if rec.calls != calls+1 {
		t.Fatalf("adding through Settings rebuilt menu bar %d time(s) before a main-window frame, want 1", rec.calls-calls)
	}
	calls = rec.calls
	if it := customCommandMenuItem(t, h, "Form sweep"); it == nil || !it.IsEnabled() {
		t.Fatalf("Form sweep missing or disabled right after Settings save: item=%v", it)
	}

	// Quiet main-window frames after the Settings save must not rebuild again.
	for i := 0; i < 3; i++ {
		h.ui.Frame()
	}
	if rec.calls != calls {
		t.Fatalf("quiet main-window frames after Settings save rebuilt %d time(s), want 0", rec.calls-calls)
	}

	// Rename the command through the Settings form.
	if err := tt.Click("Edit Form sweep"); err != nil {
		t.Fatalf("click Edit Form sweep: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	setCommandField(t, tt, "Command name", "Form renamed")
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("save renamed command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if rec.calls != calls+1 {
		t.Fatalf("renaming through Settings rebuilt menu bar %d time(s), want 1", rec.calls-calls)
	}
	calls = rec.calls
	if customCommandMenuItem(t, h, "Form renamed") == nil || customCommandMenuItem(t, h, "Form sweep") != nil {
		t.Fatalf("submenu did not reflect Settings rename immediately")
	}

	// Retarget the command from Repository to Commit: it leaves the submenu
	// and the disabled placeholder returns while the idle repository is open.
	if err := tt.Click("Edit Form renamed"); err != nil {
		t.Fatalf("click Edit Form renamed: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	chooseCommandFormSelect(t, tt, "Command target", "Commit")
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("save retargeted command: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if rec.calls != calls+1 {
		t.Fatalf("retargeting to Commit rebuilt menu bar %d time(s), want 1", rec.calls-calls)
	}
	calls = rec.calls
	items := customCommandsSubmenuItems(t, h)
	if len(items) != 1 || items[0].Label != "No Custom Commands" || items[0].IsEnabled() {
		t.Fatalf("submenu after retargeting to Commit = %+v, want disabled placeholder", items)
	}

	// Retarget back to Repository: the item returns, enabled.
	if err := tt.Click("Edit Form renamed"); err != nil {
		t.Fatalf("click Edit Form renamed to retarget back: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	chooseCommandFormSelect(t, tt, "Command target", "Repository")
	if err := tt.Click("Save Command"); err != nil {
		t.Fatalf("save command back to Repository: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if rec.calls != calls+1 {
		t.Fatalf("retargeting back to Repository rebuilt menu bar %d time(s), want 1", rec.calls-calls)
	}
	calls = rec.calls
	if it := customCommandMenuItem(t, h, "Form renamed"); it == nil || !it.IsEnabled() {
		t.Fatalf("Form renamed missing or disabled after retargeting back to Repository: item=%v", it)
	}

	// Delete the command through the Settings list: placeholder returns right away.
	if err := tt.Click("Delete Form renamed"); err != nil {
		t.Fatalf("click Delete Form renamed: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if rec.calls != calls+1 {
		t.Fatalf("deleting through Settings rebuilt menu bar %d time(s), want 1", rec.calls-calls)
	}
	items = customCommandsSubmenuItems(t, h)
	if len(items) != 1 || items[0].Label != "No Custom Commands" || items[0].IsEnabled() {
		t.Fatalf("submenu after Settings delete = %+v, want disabled placeholder", items)
	}
}

// In an open, loaded repository, flipping the session busy greys the custom
// command row in Quick Launch and blocks choosing it, and clearing busy
// enables it again; while a repository is still loading the row stays grey
// and silent too.
func TestCustomCommandRepositoryQuickLaunchBusyAndLoading(t *testing.T) {
	repo := newGitRepo(t, "cc-ql-busy-load")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	rig := installMenuBar(h)
	seedCommands(t, h,
		store.CustomCommand{Name: "Zzzql busy", Command: "config branchline.qlbusy ${repo}", Kind: "git", Target: "repository"},
	)

	findCustomRow := func() (bool, bool) {
		for _, it := range quickLaunchStateOf(h).items {
			if strings.HasPrefix(it.ID, "custom:") && it.Title == "Zzzql busy" {
				return true, it.Disabled
			}
		}
		return false, false
	}

	// While loading (!Loaded()), the palette row is grey and choosing it does nothing.
	h.queue.PauseWorkers()
	h.openRepo(repo.StoreRepo())
	loadWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if h.app.session.Loaded() {
		t.Fatal("repository loaded while workers were paused")
	}
	openQuickLaunchThroughMenu(t, h, rig)
	if found, disabled := findCustomRow(); !found || !disabled {
		t.Fatalf("loading custom row: found=%v disabled=%v, want found=true disabled=true", found, disabled)
	}
	escapeCloses(t, h, func() bool { return !quickLaunchStateOf(h).palette.Open })
	h.ui.Frame()
	if framedDialogs != 0 {
		t.Fatalf("fixture: framedDialogs = %d after palette closed while loading, want 0", framedDialogs)
	}
	h.app.chooseQuickLaunch("custom:0:Zzzql busy")
	if h.app.session.Busy() {
		t.Fatal("choosing custom command while loading started an operation")
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(loadWorker)
	h.drain()
	if !h.app.session.Loaded() {
		t.Fatal("repository never finished loading")
	}

	// Open and loaded: row is enabled. Flipping busy alone while the palette
	// stays open must flip Disabled to true, and clearing busy must flip it
	// back to false.
	openQuickLaunchThroughMenu(t, h, rig)
	if found, disabled := findCustomRow(); !found || disabled {
		t.Fatalf("idle custom row: found=%v disabled=%v, want found=true disabled=false", found, disabled)
	}
	builds := quickLaunchStateOf(h).builds
	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	h.ui.Frame()
	if quickLaunchStateOf(h).builds != builds+1 {
		t.Fatalf("turning busy rebuilt palette %d time(s), want 1", quickLaunchStateOf(h).builds-builds)
	}
	if found, disabled := findCustomRow(); !found || !disabled {
		t.Fatalf("busy custom row: found=%v disabled=%v, want found=true disabled=true", found, disabled)
	}
	// Close the palette so framedDialogs == 0 and verify a stale choice is
	// still refused by customCommandsMenuEnabled() alone.
	escapeCloses(t, h, func() bool { return !quickLaunchStateOf(h).palette.Open })
	h.ui.Frame()
	if framedDialogs != 0 {
		t.Fatalf("fixture: framedDialogs = %d after palette closed while busy, want 0", framedDialogs)
	}
	h.app.chooseQuickLaunch("custom:0:Zzzql busy")
	if ran := h.queue.Drain(t); ran != 0 {
		t.Fatalf("choosing custom command while busy posted %d callback(s), want 0", ran)
	}

	openQuickLaunchThroughMenu(t, h, rig)
	h.app.session.busy = false
	h.app.session.busyLabel = ""
	h.ui.Frame()
	if found, disabled := findCustomRow(); !found || disabled {
		t.Fatalf("unbusy custom row: found=%v disabled=%v, want found=true disabled=false", found, disabled)
	}

	// Choosing after busy clears runs the command.
	chooseQuickLaunchQuery(t, h, "zzzql busy")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Zzzql busy failed after busy cleared: %v", err)
	}
	if got := gitOutTrim(t, repo.Path(), "config", "branchline.qlbusy"); got != h.app.session.Meta().Path {
		t.Fatalf("branchline.qlbusy = %q, want %q", got, h.app.session.Meta().Path)
	}
}
