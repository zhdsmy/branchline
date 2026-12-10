package app

import (
	"os"
	"path/filepath"
	"testing"
)

// installCloseTabHooks substitutes the test's window-key answer and close
// recorder for the window seams of the Close Tab command, restoring the
// production functions afterwards. It returns the recorded closes.
func installCloseTabHooks(t *testing.T, key keyWindow) *[]keyWindow {
	t.Helper()
	closed := &[]keyWindow{}
	prevKey, prevClose := keyWindowOfFn, closeAppWindowFn
	keyWindowOfFn = func(a *app) keyWindow { return key }
	closeAppWindowFn = func(a *app, w keyWindow) { *closed = append(*closed, w) }
	t.Cleanup(func() { keyWindowOfFn, closeAppWindowFn = prevKey, prevClose })
	return closed
}

// threeTabHarness builds the fixture the close tests share: three tabs —
// alpha, beta and an empty one — with beta's tab active.
func threeTabHarness(t *testing.T) (*testHarness, *menuBarRig) {
	t.Helper()
	repoA := newGitRepo(t, "close-alpha")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "close-beta")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(repoB.StoreRepo())
	h.drain()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	// Tabs: [alpha, beta, empty]. Activate the middle one.
	h.app.switchTab(1)
	h.drain()
	if len(h.app.tabs) != 3 || h.app.activeTab != 1 {
		t.Fatalf("fixture: tabs = %d active = %d, want 3 tabs with the middle active", len(h.app.tabs), h.app.activeTab)
	}
	return h, rig
}

// TestRepoTabCloseTabCommandClosesActiveAndMovesRight runs Close Tab
// through the real File menu item on the middle of three tabs: it closes,
// its session is closed, and the tab on its right takes over.
func TestRepoTabCloseTabCommandClosesActiveAndMovesRight(t *testing.T) {
	h, rig := threeTabHarness(t)
	closed := installCloseTabHooks(t, keyWindowMain)
	sessBeta := h.app.session
	sessEmpty := h.app.tabs[2].session

	clickMenuItem(t, rig, menuIDCloseTab)
	h.drain()

	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after Close Tab = %d, want 2", len(h.app.tabs))
	}
	if sessBeta.HasRepo() || sessBeta.Meta().Name != "" {
		t.Fatal("the closed tab's session still holds its repository: Close never ran")
	}
	if h.app.activeTab != 1 {
		t.Fatalf("activeTab = %d after closing the middle tab, want 1 — the tab on its right moved onto its index", h.app.activeTab)
	}
	if h.app.session != sessEmpty {
		t.Fatal("the right-hand neighbor did not take over")
	}
	if len(*closed) != 0 {
		t.Fatalf("Close Tab closed a window %v, want no window close with several tabs", *closed)
	}
	if nodes := tabStripNodes(t, h); len(nodes) != 2 {
		t.Fatalf("strip shows %d tabs, want the surviving 2", len(nodes))
	}
}

// TestRepoTabCloseTabRightEdgeMovesLeft pins the edge case: closing the
// rightmost tab activates the neighbor on its left.
func TestRepoTabCloseTabRightEdgeMovesLeft(t *testing.T) {
	h, rig := threeTabHarness(t)
	installCloseTabHooks(t, keyWindowMain)
	// Activate the rightmost, empty tab.
	h.app.switchTab(2)
	h.drain()
	sessBeta := h.app.tabs[1].session

	clickMenuItem(t, rig, menuIDCloseTab)
	h.drain()

	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(h.app.tabs))
	}
	if h.app.activeTab != 1 || h.app.session != sessBeta {
		t.Fatalf("activeTab = %d, want 1 with beta's session — the left neighbor", h.app.activeTab)
	}
}

// TestRepoTabCloseTabConfirmOnCommitDraft types a commit message into the
// tab being closed: the destructive confirmation asks first, Cancel keeps
// everything, and the dialog's own Close Tab closes the tab.
func TestRepoTabCloseTabConfirmOnCommitDraft(t *testing.T) {
	h, rig := threeTabHarness(t)
	installCloseTabHooks(t, keyWindowMain)
	typeCommitMessage(t, h, "draft in beta")

	clickMenuItem(t, rig, menuIDCloseTab)
	h.ui.Frame()

	if len(h.app.tabs) != 3 {
		t.Fatalf("the tab closed without asking; tabs = %d, want 3 with the confirmation open", len(h.app.tabs))
	}
	if !h.ui.HasText("Close Tab?") {
		t.Fatalf("no confirmation title; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("The commit message you typed in 'close-beta' will be lost.") {
		t.Fatalf("the confirmation does not name the tab's draft; texts=%q", h.ui.Texts())
	}

	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if len(h.app.tabs) != 3 {
		t.Fatalf("Cancel closed the tab; tabs = %d, want 3", len(h.app.tabs))
	}
	if got := h.app.changesView.message; got != "draft in beta" {
		t.Fatalf("the draft = %q after Cancel, want it kept", got)
	}

	clickMenuItem(t, rig, menuIDCloseTab)
	h.ui.Frame()
	if err := h.ui.Click("Close Tab"); err != nil {
		t.Fatalf("click the destructive Close Tab: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if len(h.app.tabs) != 2 {
		t.Fatalf("the confirmation did not close the tab; tabs = %d, want 2", len(h.app.tabs))
	}
}

// TestRepoTabCloseTabBusyRefuses pins the write-in-flight rule: a tab whose
// session runs a write never closes, and the toast says to wait.
func TestRepoTabCloseTabBusyRefuses(t *testing.T) {
	repoA := newGitRepo(t, "close-busy")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoA.WriteFile("a.txt", "one\ntwo\n")
	repoA.Git("add", "--", "a.txt")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	// Activate the first tab again: it is the one that goes busy.
	h.app.switchTab(0)
	h.drain()
	installCloseTabHooks(t, keyWindowMain)

	typeCommitMessage(t, h, "wip commit")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Commit"); err != nil {
		t.Fatalf("click Commit: %v\ntexts=%q", err, h.ui.Texts())
	}
	w := h.queue.WaitWorker(t)
	if !h.app.session.Busy() {
		t.Fatal("fixture: the write never went busy")
	}

	clickMenuItem(t, rig, menuIDCloseTab)
	h.ui.Frame()
	if len(h.app.tabs) != 2 {
		t.Fatalf("the busy tab closed; tabs = %d, want 2", len(h.app.tabs))
	}
	if !h.ui.HasText("Wait for the running operation in 'close-busy' to finish before closing its tab.") {
		t.Fatalf("the busy toast is missing; texts=%q", h.ui.Texts())
	}
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()
}

// TestRepoTabCloseTabSingleTabClosesMainWindow pins the one-tab fallback:
// with the last remaining tab ⌘W closes the main window, exactly as it
// always did.
func TestRepoTabCloseTabSingleTabClosesMainWindow(t *testing.T) {
	repoA := newGitRepo(t, "close-single")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	closed := installCloseTabHooks(t, keyWindowMain)

	clickMenuItem(t, rig, menuIDCloseTab)
	h.drain()

	if len(h.app.tabs) != 1 {
		t.Fatalf("the only tab closed; tabs = %d, want 1 — the window closes instead", len(h.app.tabs))
	}
	if len(*closed) != 1 || (*closed)[0] != keyWindowMain {
		t.Fatalf("closed windows = %v, want exactly the main window", *closed)
	}
}

// TestRepoTabCloseTabSettingsKeyClosesSettings pins the window resolution:
// with the Settings window key, ⌘W closes it — never a tab.
func TestRepoTabCloseTabSettingsKeyClosesSettings(t *testing.T) {
	h, rig := threeTabHarness(t)
	h.app.settingsOpen = true
	closed := installCloseTabHooks(t, keyWindowSettings)

	clickMenuItem(t, rig, menuIDCloseTab)
	h.drain()

	if len(h.app.tabs) != 3 {
		t.Fatalf("a tab closed while Settings was key; tabs = %d, want 3", len(h.app.tabs))
	}
	if len(*closed) != 1 || (*closed)[0] != keyWindowSettings {
		t.Fatalf("closed windows = %v, want exactly the Settings window", *closed)
	}
	if h.app.settingsOpen {
		t.Log("note: the test close recorder does not run OnClosed; settingsOpen stays — the window close is the injected recording's subject")
	}
}

// TestRepoTabCloseTabActivityKeyClosesActivity pins the same resolution for
// the Activity window.
func TestRepoTabCloseTabActivityKeyClosesActivity(t *testing.T) {
	h, rig := threeTabHarness(t)
	closed := installCloseTabHooks(t, keyWindowActivity)

	clickMenuItem(t, rig, menuIDCloseTab)
	h.drain()

	if len(h.app.tabs) != 3 {
		t.Fatalf("a tab closed while Activity was key; tabs = %d, want 3", len(h.app.tabs))
	}
	if len(*closed) != 1 || (*closed)[0] != keyWindowActivity {
		t.Fatalf("closed windows = %v, want exactly the Activity window", *closed)
	}
}

// TestRepoTabCloseButtonDraftAsksToo pins the strip button sharing the
// command's guard: a drafted commit message asks before the close, whoever
// sends it.
func TestRepoTabCloseButtonDraftAsksToo(t *testing.T) {
	h, _ := threeTabHarness(t)
	installCloseTabHooks(t, keyWindowMain)
	typeCommitMessage(t, h, "beta draft")

	// Close the active tab through its own strip close button.
	if _, ok := findTabNode(t, h, "close-beta"); !ok {
		t.Fatal("fixture: no beta tab in the strip")
	}
	if err := h.ui.Click("Close Tab 'close-beta'"); err != nil {
		t.Fatalf("click the strip close button: %v", err)
	}
	h.ui.Frame()
	if len(h.app.tabs) != 3 {
		t.Fatalf("the strip close ignored the draft; tabs = %d, want the confirmation instead", len(h.app.tabs))
	}
	if !h.ui.HasText("Close Tab?") {
		t.Fatalf("no confirmation for the strip close; texts=%q", h.ui.Texts())
	}
}

// TestRepoTabCloseUneditedTemplateNeedsNoConfirm pins the close guard to the
// user's own text: a message box holding only the repository's unedited
// commit template closes at once, in the active tab or a background one,
// while an edited template still asks.
func TestRepoTabCloseUneditedTemplateNeedsNoConfirm(t *testing.T) {
	isolatedPrefsGitConfig(t)
	template := filepath.Join(t.TempDir(), "template.txt")
	if err := os.WriteFile(template, []byte("Subject seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var repos []*gitRepoFixture
	for _, name := range []string{"tpl-alpha", "tpl-beta", "tpl-gamma"} {
		r := newGitRepo(t, name)
		r.CommitFile("a.txt", "one\n", "commit one")
		r.Git("config", "commit.template", template)
		repos = append(repos, r)
	}
	h := newTestApp(t)
	h.openRepo(repos[0].StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()
	for _, r := range repos[1:] {
		clickMenuItem(t, rig, menuIDNewTab)
		h.drain()
		h.openRepo(r.StoreRepo())
		h.drain()
	}
	installCloseTabHooks(t, keyWindowMain)
	// Tabs: [alpha, beta, gamma], gamma active, each box seeded.
	if len(h.app.tabs) != 3 || h.app.activeTab != 2 {
		t.Fatalf("fixture: tabs = %d active = %d, want 3 tabs with gamma active", len(h.app.tabs), h.app.activeTab)
	}
	if got := h.app.changesView.message; got != "Subject seed" {
		t.Fatalf("fixture: gamma's box = %q, want the template seed", got)
	}
	if got := h.app.tabs[0].ui.changesView.message; got != "Subject seed" {
		t.Fatalf("fixture: alpha's box = %q, want the template seed", got)
	}

	// The active tab's unedited template closes without asking.
	clickMenuItem(t, rig, menuIDCloseTab)
	h.drain()
	if h.ui.HasText("Close Tab?") || len(h.app.tabs) != 2 {
		t.Fatalf("the unedited template asked to close; tabs = %d, texts=%q", len(h.app.tabs), h.ui.Texts())
	}

	// An edited template is the user's text: Close Tab asks.
	typeCommitMessage(t, h, "Subject seed\n\nmy addition")
	clickMenuItem(t, rig, menuIDCloseTab)
	h.ui.Frame()
	if !h.ui.HasText("Close Tab?") || len(h.app.tabs) != 2 {
		t.Fatalf("the edited template closed without asking; tabs = %d", len(h.app.tabs))
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()

	// A background tab's unedited template closes from its strip button.
	node, ok := findTabNode(t, h, "tpl-alpha")
	if !ok {
		t.Fatal("fixture: no tpl-alpha tab in the strip")
	}
	h.ui.Move(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()
	if err := h.ui.Click("Close Tab 'tpl-alpha'"); err != nil {
		t.Fatalf("click background Close Tab 'tpl-alpha': %v", err)
	}
	h.drain()
	if h.ui.HasText("Close Tab?") || len(h.app.tabs) != 1 {
		t.Fatalf("the background unedited template asked to close; tabs = %d, texts=%q", len(h.app.tabs), h.ui.Texts())
	}
}

// TestRepoTabCloseButtonBackgroundDraftConfirms hovers an inactive tab that
// holds a drafted commit message and clicks its real strip close button: the
// confirmation opens without switching tabs, Cancel keeps both the tab and
// its draft, and Close Tab closes only that background tab and its session
// while leaving the user on the active tab.
func TestRepoTabCloseButtonBackgroundDraftConfirms(t *testing.T) {
	h, _ := threeTabHarness(t)
	installCloseTabHooks(t, keyWindowMain)

	// Draft a commit message in tab 0 (close-alpha), then return to tab 1
	// (close-beta) so close-alpha is a background tab.
	h.app.switchTab(0)
	h.drain()
	typeCommitMessage(t, h, "draft in alpha")
	sessAlpha := h.app.session

	h.app.switchTab(1)
	h.drain()
	sessBeta := h.app.session
	if h.app.activeTab != 1 {
		t.Fatalf("fixture: activeTab = %d, want 1", h.app.activeTab)
	}

	clickBackgroundClose := func() {
		t.Helper()
		node, ok := findTabNode(t, h, "close-alpha")
		if !ok {
			t.Fatal("fixture: no close-alpha tab in the strip")
		}
		h.ui.Move(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
		h.ui.Frame()
		if err := h.ui.Click("Close Tab 'close-alpha'"); err != nil {
			t.Fatalf("click background Close Tab 'close-alpha': %v", err)
		}
		h.ui.Frame()
	}

	// Clicking the background tab's close button must show the confirmation
	// while keeping close-beta active.
	clickBackgroundClose()
	if len(h.app.tabs) != 3 {
		t.Fatalf("tabs after clicking background close with draft = %d, want 3", len(h.app.tabs))
	}
	if h.app.activeTab != 1 || h.app.session != sessBeta {
		t.Fatalf("active tab moved on background close confirmation: activeTab=%d session=%p want beta=%p", h.app.activeTab, h.app.session, sessBeta)
	}
	if !h.ui.HasText("Close Tab?") {
		t.Fatalf("no confirmation dialog for background tab draft; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("The commit message you typed in 'close-alpha' will be lost.") {
		t.Fatalf("confirmation does not name background tab close-alpha; texts=%q", h.ui.Texts())
	}

	// Cancel dismisses the confirmation and leaves every tab and draft intact.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if len(h.app.tabs) != 3 {
		t.Fatalf("Cancel closed a tab; tabs = %d, want 3", len(h.app.tabs))
	}
	if h.app.activeTab != 1 || h.app.session != sessBeta {
		t.Fatalf("Cancel changed active tab: activeTab=%d", h.app.activeTab)
	}
	if got := h.app.tabs[0].ui.changesView.message; got != "draft in alpha" {
		t.Fatalf("background tab draft after Cancel = %q, want %q", got, "draft in alpha")
	}

	// Switching away from the origin tab while the confirmation is open
	// dismisses the dialog without closing anything.
	clickBackgroundClose()
	if !h.ui.HasText("Close Tab?") {
		t.Fatal("fixture: background confirmation did not reopen")
	}
	h.app.switchTab(2)
	h.drain()
	if h.ui.HasText("Close Tab?") {
		t.Fatal("confirmation stayed open after switching away from the origin tab")
	}
	if len(h.app.tabs) != 3 {
		t.Fatalf("switching away closed a tab; tabs = %d, want 3", len(h.app.tabs))
	}
	h.app.switchTab(1)
	h.drain()

	// Confirming closes only close-alpha and its session; the user stays on close-beta.
	clickBackgroundClose()
	if err := h.ui.Click("Close Tab"); err != nil {
		t.Fatalf("click destructive Close Tab: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after confirming background close = %d, want 2", len(h.app.tabs))
	}
	if h.app.session != sessBeta || h.app.activeTab != 0 {
		t.Fatalf("after closing background tab 0: activeTab=%d session=%p, want 0 with beta=%p", h.app.activeTab, h.app.session, sessBeta)
	}
	if sessAlpha.HasRepo() || sessAlpha.Meta().Name != "" {
		t.Fatal("closed background tab's session still holds its repository: Close never ran")
	}
}
