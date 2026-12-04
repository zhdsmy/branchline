package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// gitFlowFixture builds a repository with main checked out and develop at its
// own commit ahead of the shared base, initialized for Git Flow through the
// real config keys — never through the UI, so a test of the UI never depends
// on the path it verifies.
func gitFlowFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.CreateBranch("develop")
	repo.Git("checkout", "-q", "develop")
	repo.CommitFile("dev.txt", "dev\n", "develop work")
	repo.Checkout("main")
	gitFlowConfigure(repo)
	return repo
}

// gitFlowConfigure writes the standard git-flow configuration keys directly.
func gitFlowConfigure(repo *gitRepoFixture) {
	repo.Git("config", "gitflow.branch.master", "main")
	repo.Git("config", "gitflow.branch.develop", "develop")
	repo.Git("config", "gitflow.prefix.feature", "feature/")
	repo.Git("config", "gitflow.prefix.release", "release/")
	repo.Git("config", "gitflow.prefix.hotfix", "hotfix/")
	repo.Git("config", "gitflow.prefix.versiontag", "v")
}

// gitFlowDeconfigure removes every git-flow key.
func gitFlowDeconfigure(repo *gitRepoFixture) {
	for _, key := range []string{
		"gitflow.branch.master", "gitflow.branch.develop", "gitflow.prefix.feature",
		"gitflow.prefix.release", "gitflow.prefix.hotfix", "gitflow.prefix.versiontag",
	} {
		repo.Git("config", "--unset", key)
	}
}

// gitFlowFeatureCommit adds feature/pay with a real commit of its own and
// returns the branch's tip.
func gitFlowFeatureCommit(t *testing.T, repo *gitRepoFixture, branch, file string) string {
	t.Helper()
	repo.CheckoutNewBranch(branch)
	tip := repo.CommitFile(file, branch+"\n", branch+" work")
	repo.Checkout("main")
	return tip
}

// openGitFlowMenu right-clicks the Branches section header and returns the
// top-level menu items.
func openGitFlowMenu(t *testing.T, h *testHarness) []string {
	t.Helper()
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	return h.ui.Menu()
}

// chooseGitFlowItem re-opens the header menu and chooses item of the Git
// Flow submenu.
func chooseGitFlowItem(t *testing.T, h *testHarness, item string) {
	t.Helper()
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", item); err != nil {
		t.Fatalf("choose Git Flow > %q: %v\nmenu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// clickBox clicks the checkbox labeled label through the accessibility tree,
// never by text, so a steps line quoting the same words cannot shadow it.
func clickBox(t *testing.T, h *testHarness, label string) {
	t.Helper()
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, label)
	if !ok {
		t.Fatalf("no checkbox %q; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(box.Bounds.X+box.Bounds.W/2, box.Bounds.Y+box.Bounds.H/2)
	h.ui.Frame()
}

// checkboxState reads the checkbox labeled label.
func checkboxState(t *testing.T, h *testHarness, label string) bool {
	t.Helper()
	box, ok := h.ui.AccessByRole(ui.RoleCheckBox, label)
	if !ok {
		t.Fatalf("no checkbox %q; texts=%q", label, h.ui.Texts())
	}
	return box.Checked
}

// rightClickSidebarBranch right-clicks the sidebar row of one local branch
// by its visible leaf name.
func rightClickSidebarBranch(t *testing.T, h *testHarness, leaf string) {
	t.Helper()
	if err := h.ui.RightClick(leaf); err != nil {
		t.Fatalf("right-click branch row %q: %v\ntexts=%q", leaf, err, h.ui.Texts())
	}
	h.ui.Frame()
}

// --- Menus ---

// Without git-flow configuration the Git Flow submenu of the Branches header
// offers exactly the initialization entry; with it, the three start entries
// and the deinitialization entry behind a separator.
func TestGitFlowMenuUninitializedThenInitialized(t *testing.T) {
	repo := gitFlowFixture(t, "gf-menu-states")
	gitFlowDeconfigure(repo)

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	menu := openGitFlowMenu(t, h)
	if !slices.Contains(menu, "Git Flow") {
		t.Fatalf("header menu %q missing the Git Flow submenu", menu)
	}
	h.ui.CloseMenu()

	// Uninitialized: the initialization entry is the only live one, and no
	// start entries exist.
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", "Start Feature…"); err == nil {
		t.Fatal("uninitialized menu offered Start Feature…")
	}
	// The failed probe closed the menu; the initialization entry chooses.
	chooseGitFlowItem(t, h, "Initialize Git Flow…")
	if !hasExactText(h.ui, "Initialize Git Flow") {
		t.Fatalf("Initialize Git Flow dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Initialize: %v", err)
	}
	h.ui.Frame()

	// Initialized externally, then reloaded: every start entry is offered and
	// deinitialize sits behind it; initialize is gone.
	gitFlowConfigure(repo)
	h.app.session.Reload()
	h.drain()
	chooseGitFlowItem(t, h, "Start Feature…")
	if !hasExactText(h.ui, "Start Feature") {
		t.Fatalf("Start Feature dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Start Feature: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", "Initialize Git Flow…"); err == nil {
		t.Fatal("initialized menu still offered Initialize Git Flow…")
	}
}

// The finish entry of the header submenu appears exactly while the current
// branch carries a flow prefix, named after the branch.
func TestGitFlowMenuFinishEntryFollowsCurrentBranch(t *testing.T) {
	repo := gitFlowFixture(t, "gf-menu-finish")
	gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// On main there is no finish entry.
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", "Finish Feature 'feature/pay'…"); err == nil {
		t.Fatal("menu on main offered a finish entry")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// On feature/pay the entry names the branch.
	repo.Checkout("feature/pay")
	h.app.session.Reload()
	h.drain()
	chooseGitFlowItem(t, h, "Finish Feature 'feature/pay'…")
	if !hasExactText(h.ui, "Finish Feature") {
		t.Fatalf("Finish Feature dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Finish Feature: %v", err)
	}
	h.ui.Frame()
}

// The context menu of a local branch row offers its finish entry only when
// the branch carries a flow prefix; an unprefixed branch has none.
func TestGitFlowBranchRowFinishItem(t *testing.T) {
	repo := gitFlowFixture(t, "gf-row-finish")
	gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	rightClickSidebarBranch(t, h, "pay")
	if !slices.Contains(h.ui.Menu(), "Finish Feature 'feature/pay'…") {
		t.Fatalf("feature row menu %q missing the finish entry", h.ui.Menu())
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	rightClickSidebarBranch(t, h, "develop")
	if slices.Contains(h.ui.Menu(), "Finish Feature 'develop'…") {
		t.Fatal("develop row offered a finish entry")
	}
	for _, item := range h.ui.Menu() {
		if strings.HasPrefix(item, "Finish ") {
			t.Fatalf("unprefixed branch menu %q carried a finish entry", h.ui.Menu())
		}
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// While a write is in flight every Git Flow menu item disables; during a
// merge conflict the same, and the finish entry additionally disables with
// uncommitted changes of tracked files — untracked files alone never disable
// it.
func TestGitFlowMenuDisabledStates(t *testing.T) {
	repo := gitFlowFixture(t, "gf-menu-disabled")
	gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	refuseHeader := func(item string) {
		t.Helper()
		if err := h.ui.RightClick("Branches"); err != nil {
			t.Fatalf("right-click Branches header: %v", err)
		}
		h.ui.Frame()
		err := h.ui.ChooseMenuItem("Git Flow", item)
		if err == nil || !strings.Contains(err.Error(), "disabled") {
			t.Fatalf("Git Flow > %q: err=%v, want a disabled refusal", item, err)
		}
		h.ui.CloseMenu()
		h.ui.Frame()
	}

	// Busy: a real checkout write held behind the worker gate.
	h.queue.PauseWorkers()
	doubleClick(t, h.ui, "pay")
	write := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the checkout worker is held")
	}
	refuseHeader("Start Feature…")
	refuseHeader("Initialize Git Flow…")
	h.queue.ReleaseWorker(write)
	h.queue.ResumeWorkers()
	h.drain()

	// A merge in progress: conflicted merge of feature/pay into main.
	repo.Git("checkout", "-q", "feature/pay")
	repo.WriteFile("conflict.txt", "feature version\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-q", "-m", "feature conflict version")
	repo.Checkout("main")
	repo.WriteFile("conflict.txt", "main version\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-q", "-m", "main conflict version")
	if out, err := tryGitCommand(repo.Path(), "merge", "--no-edit", "feature/pay"); err == nil {
		t.Fatalf("fixture merge unexpectedly clean: %s", out)
	}
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.State; got != "merge" {
		t.Fatalf("fixture: state = %q, want merge", got)
	}
	refuseHeader("Start Feature…")
	repo.Git("merge", "--abort")
	h.app.session.Reload()
	h.drain()

	// Tracked local changes disable the finish entry of the branch row:
	// feature/pay checked out, a tracked file edited.
	repo.Checkout("feature/pay")
	h.app.session.Reload()
	h.drain()
	repo.WriteFile("pay.txt", "edited tracked file\n")
	h.app.session.Reload()
	h.drain()
	rightClickSidebarBranch(t, h, "pay")
	err := h.ui.ChooseMenuItem("Finish Feature 'feature/pay'…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("finish with tracked changes: err=%v, want a disabled refusal", err)
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// An untracked file alone never disables it.
	repo.Git("checkout", "-q", "--", "pay.txt")
	repo.WriteFile("untracked.txt", "untracked\n")
	h.app.session.Reload()
	h.drain()
	rightClickSidebarBranch(t, h, "pay")
	if err := h.ui.ChooseMenuItem("Finish Feature 'feature/pay'…"); err != nil {
		t.Fatalf("finish with only untracked files disabled: %v", err)
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Finish Feature") {
		t.Fatalf("Finish Feature dialog did not open; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Finish Feature: %v", err)
	}
	h.ui.Frame()
}

// With no repository open the Git Flow items stay inert.
func TestGitFlowMenuDisabledWithoutRepo(t *testing.T) {
	h := newTestApp(t)
	h.ui.Frame()

	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatalf("right-click Branches header without repo: %v", err)
	}
	h.ui.Frame()
	err := h.ui.ChooseMenuItem("Git Flow", "Initialize Git Flow…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("Initialize Git Flow… without repo: err=%v, want a disabled refusal", err)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// --- Initialize ---

// The Initialize dialog defaults: main or master as the production branch,
// develop for development, the standard prefixes, an empty version tag
// prefix. Invalid input disables the button with the reason visible; a
// successful initialization writes the config keys, creates develop from
// main when missing, and the menu turns initialized.
func TestGitFlowInitDialogDefaultsAndValidation(t *testing.T) {
	repo := newGitRepo(t, "gf-init-validation")
	repo.CommitFile("base.txt", "base\n", "initial commit")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseGitFlowItem(t, h, "Initialize Git Flow…")
	if !hasExactText(h.ui, "Initialize Git Flow") {
		t.Fatalf("Initialize dialog did not open; texts=%q", h.ui.Texts())
	}
	// Defaults render in the fields.
	for label, want := range map[string]string{
		"Production branch":  "main",
		"Development branch": "develop",
		"Feature prefix":     "feature/",
		"Release prefix":     "release/",
		"Hotfix prefix":      "hotfix/",
	} {
		field, ok := h.ui.AccessByRole(ui.RoleTextField, label)
		if !ok {
			t.Fatalf("no text field %q; texts=%q", label, h.ui.Texts())
		}
		if field.Value != want {
			t.Fatalf("%s default = %q, want %q", label, field.Value, want)
		}
	}
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Version tag prefix"); !ok || field.Value != "" {
		t.Fatalf("Version tag prefix default = %q, want empty", field.Value)
	}
	// A missing develop is announced as created from the production branch.
	if !h.ui.HasText("created from main") {
		t.Fatalf("develop creation note missing; texts=%q", h.ui.Texts())
	}

	// A nonexistent production branch disables Initialize.
	typeField(t, h, "Production branch", "nosuchbranch", true)
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Initialize"); !ok || !btn.Disabled {
		t.Fatalf("Initialize with nonexistent production = %+v found=%v, want disabled", btn, ok)
	}
	if !h.ui.HasText("does not exist") {
		t.Fatalf("nonexistent production reason missing; texts=%q", h.ui.Texts())
	}

	// Same production and development branch disables.
	typeField(t, h, "Production branch", "main", true)
	typeField(t, h, "Development branch", "main", true)
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Initialize"); !ok || !btn.Disabled {
		t.Fatalf("Initialize with same branches = %+v, want disabled", btn)
	}
	if !h.ui.HasText("must differ") {
		t.Fatalf("same-branch reason missing; texts=%q", h.ui.Texts())
	}

	// An empty prefix disables.
	typeField(t, h, "Development branch", "develop", true)
	typeField(t, h, "Feature prefix", "", true)
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Initialize"); !ok || !btn.Disabled {
		t.Fatalf("Initialize with empty prefix = %+v, want disabled", btn)
	}

	// An illegal branch name disables.
	typeField(t, h, "Feature prefix", "feature/", true)
	typeField(t, h, "Development branch", "bad..name", true)
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Initialize"); !ok || !btn.Disabled {
		t.Fatalf("Initialize with illegal branch name = %+v, want disabled", btn)
	}

	// Cancel writes nothing.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Initialize: %v", err)
	}
	h.ui.Frame()
	out := repo.Git("config", "--get-regexp", "^gitflow\\.")
	_ = out
	if got, err := tryGitCommand(repo.Path(), "config", "--get-regexp", "^gitflow\\."); err == nil && strings.TrimSpace(got) != "" {
		t.Fatalf("canceled initialize wrote config: %q", got)
	}
	if branchExists(t, repo, "develop") {
		t.Fatal("canceled initialize created develop")
	}
}

// Initializing with valid input writes the standard keys, creates develop
// from main, and the next menu shows the initialized entries.
func TestGitFlowInitializeWritesConfigAndCreatesDevelop(t *testing.T) {
	repo := newGitRepo(t, "gf-init-write")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	mainTip := strings.TrimSpace(repo.Git("rev-parse", "main"))

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseGitFlowItem(t, h, "Initialize Git Flow…")
	typeField(t, h, "Version tag prefix", "v", true)
	if err := h.ui.Click("Initialize"); err != nil {
		t.Fatalf("click Initialize: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("initialize errored: %v", err)
	}
	for key, want := range map[string]string{
		"gitflow.branch.master":   "main",
		"gitflow.branch.develop":  "develop",
		"gitflow.prefix.feature":  "feature/",
		"gitflow.prefix.release":  "release/",
		"gitflow.prefix.hotfix":   "hotfix/",
		"gitflow.prefix.versiontag": "v",
	} {
		if got := strings.TrimSpace(repo.Git("config", "--get", key)); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	if !branchExists(t, repo, "develop") {
		t.Fatal("develop was not created")
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "develop")); got != mainTip {
		t.Fatalf("develop points at %q, want main's tip %q", got, mainTip)
	}
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("initialize moved the checkout to %q", got)
	}
	// The menu now shows the initialized entries.
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", "Initialize Git Flow…"); err == nil {
		t.Fatal("menu still offered initialization after initializing")
	}
}

// An existing develop is kept exactly where it is: initialization reuses it
// and creates nothing.
func TestGitFlowInitializeKeepsExistingDevelop(t *testing.T) {
	repo := newGitRepo(t, "gf-init-keep")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.CreateBranch("develop")
	repo.Git("checkout", "-q", "develop")
	devTip := repo.CommitFile("dev.txt", "dev\n", "develop work")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseGitFlowItem(t, h, "Initialize Git Flow…")
	if h.ui.HasText("created from main") {
		t.Fatalf("existing develop announced as created; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Initialize"); err != nil {
		t.Fatalf("click Initialize: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("initialize errored: %v", err)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "develop")); got != devTip {
		t.Fatalf("existing develop moved to %q, want untouched %q", got, devTip)
	}
}

// --- Start ---

// Start Feature creates the prefixed branch from the develop tip and checks
// it out; the dialog names its prefix and its start point.
func TestGitFlowStartFeatureDialogAndResult(t *testing.T) {
	repo := gitFlowFixture(t, "gf-start-feature")
	devTip := strings.TrimSpace(repo.Git("rev-parse", "develop"))

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseGitFlowItem(t, h, "Start Feature…")
	if !hasExactText(h.ui, "Start Feature") {
		t.Fatalf("Start Feature dialog did not open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("feature/") {
		t.Fatalf("prefix display missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Starts from develop.") {
		t.Fatalf("start point note missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Start Feature"); !ok || !btn.Disabled {
		t.Fatalf("Start Feature with empty name = %+v found=%v, want disabled", btn, ok)
	}

	// A colliding name disables: feature/pay exists.
	repo.Git("branch", "feature/pay", "develop")
	h.app.session.Reload()
	h.drain()
	typeField(t, h, "Feature name", "pay", false)
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Start Feature"); !ok || !btn.Disabled {
		t.Fatalf("Start Feature with colliding name = %+v, want disabled", btn)
	}
	if !h.ui.HasText("already exists") {
		t.Fatalf("collision reason missing; texts=%q", h.ui.Texts())
	}

	// A free name starts the branch.
	typeField(t, h, "Feature name", "login", true)
	if err := h.ui.Click("Start Feature"); err != nil {
		t.Fatalf("click Start Feature: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("start feature errored: %v", err)
	}
	if !branchExists(t, repo, "feature/login") {
		t.Fatal("feature/login was not created")
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "feature/login")); got != devTip {
		t.Fatalf("feature/login points at %q, want the develop tip %q", got, devTip)
	}
	if got := currentBranch(t, repo); got != "feature/login" {
		t.Fatalf("current branch after start = %q, want feature/login", got)
	}
	if got := h.app.session.Snapshot().Status.Branch; got != "feature/login" {
		t.Fatalf("snapshot branch after start = %q, want feature/login", got)
	}
}

// Start Release branches from develop and Start Hotfix from main, each
// through its own dialog.
func TestGitFlowStartReleaseAndHotfixBases(t *testing.T) {
	repo := gitFlowFixture(t, "gf-start-bases")
	devTip := strings.TrimSpace(repo.Git("rev-parse", "develop"))
	mainTip := strings.TrimSpace(repo.Git("rev-parse", "main"))
	if devTip == mainTip {
		t.Fatal("fixture: develop carries no commit of its own")
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseGitFlowItem(t, h, "Start Release…")
	if !h.ui.HasText("Starts from develop.") {
		t.Fatalf("release start note wrong; texts=%q", h.ui.Texts())
	}
	typeField(t, h, "Release name", "1.2.0", false)
	if err := h.ui.Click("Start Release"); err != nil {
		t.Fatalf("click Start Release: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("start release errored: %v", err)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "release/1.2.0")); got != devTip {
		t.Fatalf("release/1.2.0 points at %q, want the develop tip %q", got, devTip)
	}
	if got := currentBranch(t, repo); got != "release/1.2.0" {
		t.Fatalf("current branch after release start = %q", got)
	}

	// Back on main for the hotfix.
	repo.Checkout("main")
	h.app.session.Reload()
	h.drain()
	chooseGitFlowItem(t, h, "Start Hotfix…")
	if !h.ui.HasText("Starts from main.") {
		t.Fatalf("hotfix start note wrong; texts=%q", h.ui.Texts())
	}
	typeField(t, h, "Hotfix name", "crash", false)
	if err := h.ui.Click("Start Hotfix"); err != nil {
		t.Fatalf("click Start Hotfix: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("start hotfix errored: %v", err)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "hotfix/crash")); got != mainTip {
		t.Fatalf("hotfix/crash points at %q, want the main tip %q", got, mainTip)
	}
	if got := currentBranch(t, repo); got != "hotfix/crash" {
		t.Fatalf("current branch after hotfix start = %q", got)
	}
}

// A start refused by git — blocking local changes — shows git's refusal in
// the open dialog and creates nothing.
func TestGitFlowStartBlockedByLocalChanges(t *testing.T) {
	repo := newGitRepo(t, "gf-start-blocked")
	repo.WriteFile("conflict.txt", "main version\n")
	repo.Git("add", "conflict.txt")
	repo.Git("commit", "-q", "-m", "main version")
	repo.CreateBranch("develop")
	repo.Git("checkout", "-q", "develop")
	repo.WriteFile("conflict.txt", "develop version\n")
	repo.Git("add", "conflict.txt")
	repo.Git("commit", "-q", "-m", "develop version")
	repo.Checkout("main")
	gitFlowConfigure(repo)

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	chooseGitFlowItem(t, h, "Start Feature…")
	typeField(t, h, "Feature name", "pay", false)

	// The blocking edit arrives after the dialog is open.
	repo.WriteFile("conflict.txt", "uncommitted edits\n")
	h.app.session.Reload()
	h.drain()

	if err := h.ui.Click("Start Feature"); err != nil {
		t.Fatalf("click Start Feature: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("blocked start produced no error")
	} else if !strings.Contains(err.Error(), "conflict.txt") {
		t.Fatalf("start error = %q, want git's refusal naming the file", err)
	}
	if branchExists(t, repo, "feature/pay") {
		t.Fatal("feature/pay was created despite the refused checkout")
	}
	if got := currentBranch(t, repo); got != "main" {
		t.Fatalf("blocked start moved the checkout to %q", got)
	}
}

// --- Finish feature ---

// finishFeatureThroughUI opens the finish dialog of the branch from its row
// menu and clicks Finish, leaving the outcome to the caller.
func openFinishFeatureDialog(t *testing.T, h *testHarness, leaf, branch string) {
	t.Helper()
	rightClickSidebarBranch(t, h, leaf)
	if err := h.ui.ChooseMenuItem("Finish Feature '" + branch + "'…"); err != nil {
		t.Fatalf("choose Finish Feature: %v\nmenu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, "Finish Feature") {
		t.Fatalf("Finish Feature dialog did not open; texts=%q", h.ui.Texts())
	}
}

// A fast-forward finish without checkboxes fast-forwards develop, deletes
// nothing, and the steps the dialog listed match what happened.
func TestGitFlowFinishFeatureFastForward(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-ff")
	tip := gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openFinishFeatureDialog(t, h, "pay", "feature/pay")
	for _, want := range []string{"feature/pay", "merge feature/pay into develop"} {
		if !h.ui.HasText(want) {
			t.Fatalf("finish dialog missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	// Defaults: no rebase, merge commit on, delete on.
	if checkboxState(t, h, "Rebase onto develop first") {
		t.Fatal("rebase checkbox ticked by default")
	}
	if !checkboxState(t, h, "Create a merge commit even when a fast-forward is possible") {
		t.Fatal("merge commit checkbox unticked by default")
	}
	if !checkboxState(t, h, "Delete feature/pay after finishing") {
		t.Fatal("delete checkbox unticked by default")
	}
	// Untick everything but delete off: keep the branch, fast-forward merge.
	clickBox(t, h, "Create a merge commit even when a fast-forward is possible")
	clickBox(t, h, "Delete feature/pay after finishing")
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("finish errored: %v", err)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "develop")); got != tip {
		t.Fatalf("develop after fast-forward finish = %q, want the feature tip %q", got, tip)
	}
	if got := currentBranch(t, repo); got != "develop" {
		t.Fatalf("finish left the checkout on %q, want develop", got)
	}
	if !branchExists(t, repo, "feature/pay") {
		t.Fatal("feature/pay deleted although the delete box was unticked")
	}
	// A fast-forwarded develop is no merge commit: one parent.
	parents := strings.Fields(repo.Git("rev-list", "--parents", "-n", "1", "develop"))
	if len(parents) != 2 {
		t.Fatalf("develop tip parents = %v, want exactly one parent (fast-forward)", parents[1:])
	}
}

// The remembered checkboxes prefill the next finish: ticked once, they come
// back ticked; the write they shape is real — a merge commit even when the
// fast-forward was possible, and the feature branch deleted.
func TestGitFlowFinishFeatureNoFFDeleteAndRemembered(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-noff")
	gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openFinishFeatureDialog(t, h, "pay", "feature/pay")
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("finish errored: %v", err)
	}
	// The merge commit has two parents and develop reaches the feature work.
	parents := strings.Fields(repo.Git("rev-list", "--parents", "-n", "1", "develop"))
	if len(parents) != 3 {
		t.Fatalf("develop tip parents = %v, want a merge commit with two parents", parents[1:])
	}
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "develop:pay.txt"); err != nil {
		t.Fatalf("feature work missing from develop: %v\n%s", err, out)
	}
	if branchExists(t, repo, "feature/pay") {
		t.Fatal("feature/pay survived the finish with delete ticked")
	}

	// The choices were remembered.
	if !h.store.Sheet(store.FlowFinishFeatureNoFF, false) {
		t.Fatal("the no-ff choice was not remembered")
	}
	if !h.store.Sheet(store.FlowFinishFeatureDelete, false) {
		t.Fatal("the delete choice was not remembered")
	}
	if h.store.Sheet(store.FlowFinishFeatureRebase, true) {
		t.Fatal("the rebase choice was remembered ticked although it stayed unticked")
	}

	// Reopen on a second feature: the boxes come back the way they were left.
	gitFlowFeatureCommit(t, repo, "feature/second", "second.txt")
	repo.Checkout("main")
	h.app.session.Reload()
	h.drain()
	openFinishFeatureDialog(t, h, "second", "feature/second")
	if !checkboxState(t, h, "Create a merge commit even when a fast-forward is possible") {
		t.Fatal("merge commit checkbox not prefilled from the remembered choice")
	}
	if !checkboxState(t, h, "Delete feature/second after finishing") {
		t.Fatal("delete checkbox not prefilled from the remembered choice")
	}
	if checkboxState(t, h, "Rebase onto develop first") {
		t.Fatal("rebase checkbox prefilled ticked although never ticked")
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Finish Feature: %v", err)
	}
	h.ui.Frame()
}

// A rebase finish rebases the feature onto develop first: the feature's
// commit lands on top of the develop tip the branch never contained, then
// merges.
func TestGitFlowFinishFeatureRebase(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-rebase")
	// feature/pay starts at the base, behind the develop tip.
	repo.Git("checkout", "-q", "-b", "feature/pay", "main")
	payTip := repo.CommitFile("pay.txt", "pay\n", "pay work")
	devTip := strings.TrimSpace(repo.Git("rev-parse", "develop"))
	repo.Checkout("main")
	if out, err := tryGitCommand(repo.Path(), "merge-base", "--is-ancestor", "develop", "feature/pay"); err == nil {
		t.Fatalf("fixture: develop already inside feature/pay: %s", out)
	}

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openFinishFeatureDialog(t, h, "pay", "feature/pay")
	clickBox(t, h, "Rebase onto develop first")
	// Merge commit off and delete on: the rebased linear branch fast-forwards.
	clickBox(t, h, "Create a merge commit even when a fast-forward is possible")
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("rebase finish errored: %v", err)
	}
	// develop now descends from its pre-finish tip AND carries the rebased
	// pay work: the rebase really ran.
	if out, err := tryGitCommand(repo.Path(), "merge-base", "--is-ancestor", devTip, "develop"); err != nil {
		t.Fatalf("pre-finish develop tip %q not an ancestor of develop: %v\n%s", devTip, err, out)
	}
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "develop:pay.txt"); err != nil {
		t.Fatalf("rebased feature work missing from develop: %v\n%s", err, out)
	}
	if branchExists(t, repo, "feature/pay") {
		t.Fatal("feature/pay survived the rebase finish with delete ticked")
	}
	if strings.TrimSpace(repo.Git("rev-parse", "develop")) == payTip {
		t.Fatal("develop points at the unrebased feature commit: the rebase never ran")
	}
}

// --- Finish release and hotfix ---

// finishRelease opens the release finish dialog of branch through the header
// menu with branch checked out.
func openFinishReleaseDialog(t *testing.T, h *testHarness, kind, branch string) {
	t.Helper()
	item := "Finish Release '" + branch + "'…"
	if kind == "hotfix" {
		item = "Finish Hotfix '" + branch + "'…"
	}
	chooseGitFlowItem(t, h, item)
	title := "Finish Release"
	if kind == "hotfix" {
		title = "Finish Hotfix"
	}
	if !hasExactText(h.ui, title) {
		t.Fatalf("%s dialog did not open; texts=%q", title, h.ui.Texts())
	}
}

// A release finish merges into main, tags exactly the merge commit with the
// pre-filled default tag, merges main back into develop, and deletes the
// branch.
func TestGitFlowFinishReleaseTagBackmergeDelete(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-release")
	repo.Git("checkout", "-q", "-b", "release/1.2.0", "develop")
	repo.CommitFile("rel.txt", "release notes\n", "release work")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	repo.Checkout("release/1.2.0")
	h.app.session.Reload()
	h.drain()

	openFinishReleaseDialog(t, h, "release", "release/1.2.0")
	// The tag input pre-fills with the version tag prefix and the bare name.
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Tag"); !ok || field.Value != "v1.2.0" {
		t.Fatalf("tag prefill = %q found=%v, want v1.2.0", field.Value, ok)
	}
	if !checkboxState(t, h, "Merge main back into develop") {
		t.Fatal("back-merge checkbox unticked by default")
	}
	if !checkboxState(t, h, "Delete release/1.2.0 after finishing") {
		t.Fatal("delete checkbox unticked by default")
	}
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("release finish errored: %v", err)
	}
	// main is a merge commit carrying the release work.
	parents := strings.Fields(repo.Git("rev-list", "--parents", "-n", "1", "main"))
	if len(parents) != 3 {
		t.Fatalf("main tip parents = %v, want a merge commit with two parents", parents[1:])
	}
	mainTip := strings.TrimSpace(repo.Git("rev-parse", "main"))
	// The tag names exactly the merge commit.
	if got := tagPointsAt(t, repo, "v1.2.0"); got != mainTip {
		t.Fatalf("v1.2.0 points at %q, want the merge commit %q", got, mainTip)
	}
	// develop contains main after the back-merge.
	if out, err := tryGitCommand(repo.Path(), "merge-base", "--is-ancestor", "main", "develop"); err != nil {
		t.Fatalf("main not merged back into develop: %v\n%s", err, out)
	}
	if branchExists(t, repo, "release/1.2.0") {
		t.Fatal("release/1.2.0 survived the finish with delete ticked")
	}
	if got := currentBranch(t, repo); got != "develop" {
		t.Fatalf("back-merge finish left the checkout on %q, want develop", got)
	}
}

// A tag message makes the release tag annotated; clearing the tag input
// skips the tag entirely, and unticking the back-merge leaves develop
// untouched.
func TestGitFlowFinishReleaseAnnotatedNoTagNoBackmerge(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-release-opts")

	// Annotated first.
	repo.Git("checkout", "-q", "-b", "release/1.0", "develop")
	repo.CommitFile("rel1.txt", "one\n", "release one")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	repo.Checkout("release/1.0")
	h.app.session.Reload()
	h.drain()
	openFinishReleaseDialog(t, h, "release", "release/1.0")
	typeField(t, h, "Tag message", "release one notes", false)
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("annotated release finish errored: %v", err)
	}
	if got := tagTypeOf(t, repo, "v1.0"); got != "tag" {
		t.Fatalf("v1.0 type = %q, want tag (annotated)", got)
	}

	// Second release: tag cleared, back-merge unticked.
	devBefore := strings.TrimSpace(repo.Git("rev-parse", "develop"))
	repo.Git("checkout", "-q", "-b", "release/2.0", "develop")
	repo.CommitFile("rel2.txt", "two\n", "release two")
	repo.Checkout("release/2.0")
	h.app.session.Reload()
	h.drain()
	openFinishReleaseDialog(t, h, "release", "release/2.0")
	typeField(t, h, "Tag", "", true)
	clickBox(t, h, "Merge main back into develop")
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("tagless release finish errored: %v", err)
	}
	assertTagGone(t, repo, "v2.0")
	if got := strings.TrimSpace(repo.Git("rev-parse", "develop")); got != devBefore {
		t.Fatalf("develop moved to %q although the back-merge was unticked, want %q", got, devBefore)
	}
	// main still merged.
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "main:rel2.txt"); err != nil {
		t.Fatalf("release two missing from main: %v\n%s", err, out)
	}
}

// A colliding tag name disables Finish with the reason visible.
func TestGitFlowFinishReleaseTagCollisionDisables(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-tag-collision")
	repo.Git("checkout", "-q", "-b", "release/1.2.0", "develop")
	repo.CommitFile("rel.txt", "release notes\n", "release work")
	repo.Checkout("main")
	repo.CreateTag("v1.2.0")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	repo.Checkout("release/1.2.0")
	h.app.session.Reload()
	h.drain()
	openFinishReleaseDialog(t, h, "release", "release/1.2.0")
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Finish"); !ok || !btn.Disabled {
		t.Fatalf("Finish with colliding tag = %+v found=%v, want disabled", btn, ok)
	}
	if !h.ui.HasText("already exists") {
		t.Fatalf("tag collision reason missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Finish Release: %v", err)
	}
	h.ui.Frame()
	// Nothing ran.
	if branchExists(t, repo, "release/1.2.0") != true {
		t.Fatal("the release branch vanished although the finish never ran")
	}
}

// A hotfix finish merges into main and back into develop through its own
// dialog.
func TestGitFlowFinishHotfix(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-hotfix")
	repo.Git("checkout", "-q", "-b", "hotfix/crash", "main")
	repo.CommitFile("fix.txt", "fix\n", "crash fix")
	repo.Checkout("main")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	repo.Checkout("hotfix/crash")
	h.app.session.Reload()
	h.drain()
	openFinishReleaseDialog(t, h, "hotfix", "hotfix/crash")
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Tag"); !ok || field.Value != "vcrash" {
		t.Fatalf("hotfix tag prefill = %q found=%v, want vcrash", field.Value, ok)
	}
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("hotfix finish errored: %v", err)
	}
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "main:fix.txt"); err != nil {
		t.Fatalf("hotfix missing from main: %v\n%s", err, out)
	}
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "develop:fix.txt"); err != nil {
		t.Fatalf("hotfix not back-merged into develop: %v\n%s", err, out)
	}
	if branchExists(t, repo, "hotfix/crash") {
		t.Fatal("hotfix/crash survived the finish with delete ticked")
	}
	assertTagPresent(t, repo, "vcrash")
}

// --- Conflict stop ---

// A release merge hitting a conflict stops the finish: the open dialog
// explains where it stopped and lists the steps that never ran — the tag is
// not created, develop is untouched, the release branch survives — and the
// merge in progress is the user's to finish.
func TestGitFlowFinishConflictStopsAndListsSteps(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-conflict")
	repo.Git("checkout", "-q", "-b", "release/1.2.0", "develop")
	repo.WriteFile("conflict.txt", "release version\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-q", "-m", "release version")
	repo.Checkout("main")
	repo.WriteFile("conflict.txt", "main version\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-q", "-m", "main version")
	devBefore := strings.TrimSpace(repo.Git("rev-parse", "develop"))

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	repo.Checkout("release/1.2.0")
	h.app.session.Reload()
	h.drain()
	openFinishReleaseDialog(t, h, "release", "release/1.2.0")
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()

	// The dialog stays open and explains the stop: which step, and every
	// remaining step in order.
	if !hasExactText(h.ui, "Finish Release") {
		t.Fatalf("the finish dialog closed on conflict; texts=%q", h.ui.Texts())
	}
	for _, want := range []string{
		"merge release/1.2.0 into main",
		"create tag v1.2.0",
		"merge main into develop",
		"delete release/1.2.0",
	} {
		if !h.ui.HasText(want) {
			t.Fatalf("conflict explanation missing %q; texts=%q", want, h.ui.Texts())
		}
	}
	// Nothing past the merge ran.
	assertTagGone(t, repo, "v1.2.0")
	if got := strings.TrimSpace(repo.Git("rev-parse", "develop")); got != devBefore {
		t.Fatalf("develop moved to %q despite the stop, want untouched %q", got, devBefore)
	}
	if !branchExists(t, repo, "release/1.2.0") {
		t.Fatal("release/1.2.0 was deleted despite the stopped merge")
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err != nil {
		t.Fatalf("no merge in progress after the conflict stop: %v\n%s", err, out)
	}
	// The in-progress merge shows in the reloaded snapshot.
	if got := h.app.session.Snapshot().Status.State; got != "merge" {
		t.Fatalf("snapshot state after the conflict = %q, want merge", got)
	}
	repo.Git("merge", "--abort")
}

// --- Identity guards ---

// mergeCommands counts the git merge invocations in the log.
func mergeCommands(records []git.CommandRecord) int {
	n := 0
	for _, rec := range records {
		if len(rec.Args) > 0 && rec.Args[0] == "merge" {
			n++
		}
	}
	return n
}

// finishWriteCommands returns the command records of the newest activity
// entry, the write the last click started.
func finishWriteCommands(t *testing.T, h *testHarness) []git.CommandRecord {
	t.Helper()
	entries := h.app.session.activity.entries
	if len(entries) == 0 {
		t.Fatal("no activity entries recorded")
	}
	records, _ := entries[len(entries)-1].commands()
	return records
}

// Moving the branch to finish after the dialog opened refuses the write: no
// merge command ever runs, the error explains, and the branch keeps its
// external position — while a finish the user confirms against unmoved state
// really merges, proving the merge-count assertion can see both outcomes.
func TestGitFlowFinishGuardBranchMoved(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-guard")
	tip := gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openFinishFeatureDialog(t, h, "pay", "feature/pay")

	// The branch gains a commit externally after the dialog opened.
	repo.Git("checkout", "-q", "feature/pay")
	movedTip := repo.CommitFile("late.txt", "late\n", "late feature work")
	repo.Checkout("main")
	if movedTip == tip {
		t.Fatal("fixture: the external move did not move feature/pay")
	}

	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("finish of a moved branch produced no error")
	}
	if !strings.Contains(err.Error(), "moved") && !strings.Contains(err.Error(), "changed") {
		t.Fatalf("guard error = %q, want it to say the branch moved or changed", err)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", "feature/pay")); got != movedTip {
		t.Fatalf("feature/pay = %q after the refusal, want its external tip %q", got, movedTip)
	}
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "develop:pay.txt"); err == nil {
		t.Fatalf("the moved branch merged into develop anyway: %s", out)
	}
	if !branchExists(t, repo, "feature/pay") {
		t.Fatal("the moved branch was deleted despite the refusal")
	}
	// The write's own command record proves it: no merge ever ran.
	if got := mergeCommands(finishWriteCommands(t, h)); got != 0 {
		t.Fatalf("the refused finish ran %d merge commands, want none", got)
	}

	// Positive control: a finish the user opens and confirms against unmoved
	// state merges — one real merge command in the write's record.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel the refused finish dialog: %v", err)
	}
	h.ui.Frame()
	repo.Checkout("main")
	h.app.session.Reload()
	h.drain()
	openFinishFeatureDialog(t, h, "pay", "feature/pay")
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("control finish errored: %v", err)
	}
	if got := mergeCommands(finishWriteCommands(t, h)); got == 0 {
		t.Fatal("control: the accepted finish ran no merge command")
	}
}

// Changing the git-flow configuration after the dialog opened refuses the
// write the same way: the user confirmed against another configuration.
func TestGitFlowFinishGuardConfigChanged(t *testing.T) {
	repo := gitFlowFixture(t, "gf-finish-guard-cfg")
	gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	openFinishFeatureDialog(t, h, "pay", "feature/pay")

	// The develop branch of the configuration changes externally.
	repo.Git("config", "gitflow.branch.develop", "trunk")

	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("finish against a changed configuration produced no error")
	}
	if !strings.Contains(err.Error(), "configuration") && !strings.Contains(err.Error(), "config") {
		t.Fatalf("guard error = %q, want it to say the configuration changed", err)
	}
	if out, err := tryGitCommand(repo.Path(), "cat-file", "-e", "develop:pay.txt"); err == nil {
		t.Fatalf("the branch merged despite the changed configuration: %s", out)
	}
	if !branchExists(t, repo, "feature/pay") {
		t.Fatal("feature/pay was deleted despite the refusal")
	}
	repo.Git("config", "gitflow.branch.develop", "develop")
}

// --- Deinitialize ---

// Deinitialize asks once: the confirmation explains the branches stay, and
// confirming removes every git-flow key and nothing else; canceling writes
// nothing.
func TestGitFlowDeinitConfirmAndCancel(t *testing.T) {
	repo := gitFlowFixture(t, "gf-deinit")
	gitFlowFeatureCommit(t, repo, "feature/pay", "pay.txt")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Cancel first: nothing changes.
	chooseGitFlowItem(t, h, "Deinitialize Git Flow…")
	if !hasExactText(h.ui, "Deinitialize Git Flow?") {
		t.Fatalf("deinitialize confirmation did not open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("No branches are deleted.") {
		t.Fatalf("deinitialize explanation missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Deinitialize: %v", err)
	}
	h.ui.Frame()
	if got := strings.TrimSpace(repo.Git("config", "--get", "gitflow.branch.develop")); got != "develop" {
		t.Fatalf("cancel wrote config: develop = %q", got)
	}

	// Confirm: the keys go, the branches stay.
	chooseGitFlowItem(t, h, "Deinitialize Git Flow…")
	if err := h.ui.Click("Deinitialize"); err != nil {
		t.Fatalf("click Deinitialize: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("deinitialize errored: %v", err)
	}
	if got, err := tryGitCommand(repo.Path(), "config", "--get-regexp", "^gitflow\\."); err == nil && strings.TrimSpace(got) != "" {
		t.Fatalf("git-flow keys survived the deinitialization: %q", got)
	}
	for _, branch := range []string{"main", "develop", "feature/pay"} {
		if !branchExists(t, repo, branch) {
			t.Fatalf("%s was deleted by the deinitialization", branch)
		}
	}
	// The menu is back to the uninitialized state.
	if err := h.ui.RightClick("Branches"); err != nil {
		t.Fatal(err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Git Flow", "Deinitialize Git Flow…"); err == nil {
		t.Fatal("menu still offered deinitialization after deinitializing")
	}
	h.ui.CloseMenu()
}

// --- Loopback SSH ---

// Over a real SSH connection the full feature cycle runs on the server:
// initialize, start, commit on the feature, finish with the branch deleted —
// verified through the Git CLI on the server itself.
func TestGitFlowFeatureCycleLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	repoDir := repo.Path
	srv.RunGit(t, repoDir, "branch", "develop")
	srv.RunGit(t, repoDir, "checkout", "-q", "develop")
	srv.WriteFile(t, repoDir, "dev.txt", []byte("dev\n"))
	srv.RunGit(t, repoDir, "add", "dev.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "develop work")
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	devTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "develop"))

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	// Initialize through the dialog's defaults.
	chooseGitFlowItem(t, h, "Initialize Git Flow…")
	if err := h.ui.Click("Initialize"); err != nil {
		t.Fatalf("click Initialize: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH initialize errored: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "config", "--get", "gitflow.branch.develop")); got != "develop" {
		t.Fatalf("server gitflow.branch.develop = %q, want develop", got)
	}

	// Start a feature.
	chooseGitFlowItem(t, h, "Start Feature…")
	typeField(t, h, "Feature name", "pay", false)
	if err := h.ui.Click("Start Feature"); err != nil {
		t.Fatalf("click Start Feature: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH start errored: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "refs/heads/feature/pay")); got != devTip {
		t.Fatalf("server feature/pay points at %q, want the develop tip %q", got, devTip)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "feature/pay" {
		t.Fatalf("server current branch after start = %q, want feature/pay", got)
	}

	// Commit on the feature, on the server.
	srv.WriteFile(t, repoDir, "pay.txt", []byte("pay\n"))
	srv.RunGit(t, repoDir, "add", "pay.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "pay work")
	payTip := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	h.app.session.Reload()
	h.drain()

	// Finish with the defaults: merge commit, delete the branch.
	rightClickSidebarBranch(t, h, "pay")
	if err := h.ui.ChooseMenuItem("Finish Feature 'feature/pay'…"); err != nil {
		t.Fatalf("choose Finish Feature: %v\nmenu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if err := h.ui.Click("Finish"); err != nil {
		t.Fatalf("click Finish: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH finish errored: %v", err)
	}
	if out := srv.RunGit(t, repoDir, "branch", "--list", "feature/pay"); strings.TrimSpace(out) != "" {
		t.Fatal("server feature/pay survived the finish with delete ticked")
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "develop" {
		t.Fatalf("server current branch after finish = %q, want develop", got)
	}
	parents := strings.Fields(srv.RunGit(t, repoDir, "rev-list", "--parents", "-n", "1", "develop"))
	if len(parents) != 3 {
		t.Fatalf("server develop tip parents = %v, want a merge commit with two parents", parents[1:])
	}
	if !slices.Contains(parents[1:], payTip) {
		t.Fatalf("server develop merge parents = %v, want the feature tip %q among them", parents[1:], payTip)
	}
}
