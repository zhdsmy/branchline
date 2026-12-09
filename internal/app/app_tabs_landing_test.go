package app

// Tests of where the window-level completions of repository flows land when
// the user switched tabs while the flow ran: an opened repository goes to the
// tab the flow started in, a remote-edit download settles its window entry
// even after its tab closed, and the window-wide patch clipboard, patch export
// and merge tool states no longer follow one tab.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// landingRepo is a local repository fixture with one commit, its store form
// at the resolved root every flow adding a folder saves, and its HEAD.
func landingRepo(t *testing.T, name string) (store.Repo, string) {
	t.Helper()
	f := newGitRepo(t, name)
	head := f.CommitFile("a.txt", name+"\n", "commit of "+name)
	return store.Repo{Kind: store.Local, Path: resolvedRoot(t, f.Path()), Name: name}, head
}

// landingTabs opens each repository in a tab of its own, in order, and
// returns to the first tab: the flows under test start there while the other
// tabs hold repositories of their own.
func landingTabs(t *testing.T, h *testHarness, repos ...store.Repo) []*repoTab {
	t.Helper()
	for i, r := range repos {
		if i > 0 {
			h.app.addTab()
			h.app.switchTab(i)
		}
		h.openRepo(r)
		h.drain()
	}
	h.app.switchTab(0)
	h.drain()
	return append([]*repoTab(nil), h.app.tabs...)
}

// requireTabRepo fails unless tab holds the repository at path, loaded at
// head.
func requireTabRepo(t *testing.T, what string, tab *repoTab, path, head string) {
	t.Helper()
	if !tab.session.HasRepo() || tab.session.Meta().Path != path {
		t.Fatalf("%s holds %q (open %v), want %q", what, tab.session.Meta().Path, tab.session.HasRepo(), path)
	}
	if head != "" {
		if got := tab.session.Snapshot().Status.Head; got != head {
			t.Fatalf("%s HEAD = %q, want %q: the repository did not load there", what, got, head)
		}
	}
}

// requireActiveTab fails unless tab is the one on screen.
func requireActiveTab(t *testing.T, h *testHarness, tab *repoTab) {
	t.Helper()
	if h.app.tabs[h.app.activeTab] != tab || h.app.session != tab.session {
		t.Fatalf("active tab = %d (%q), want the tab holding %q", h.app.activeTab, h.app.session.Meta().Name, tab.session.Meta().Name)
	}
}

// requireShown fails unless the last frame showed text, the way a toast is
// read: it is consumed by the frame rendering it.
func requireShown(t *testing.T, h *testHarness, text string) {
	t.Helper()
	if !strings.Contains(strings.Join(h.ui.Texts(), "\n"), text) {
		t.Fatalf("the window does not show %q; texts=%q", text, h.ui.Texts())
	}
}

// dropHeld drops dir on the window with the workers paused, so the add-local
// worker is held until the returned release runs.
func dropHeld(t *testing.T, h *testHarness, dir string) func() {
	t.Helper()
	h.queue.PauseWorkers()
	if !h.ui.DropFiles(dropCenterX, dropCenterY, dir) {
		t.Fatal("the window did not take the dropped folder")
	}
	w := h.queue.WaitWorker(t)
	return func() {
		h.queue.ReleaseWorker(w)
		h.queue.ResumeWorkers()
		h.drain()
	}
}

// TestRepoTabAddLocalLandsInOriginTab drops a folder on tab A and switches
// to tab B while the add worker is held: the repository opens in tab A, tab
// B keeps its own and stays on screen, and a toast says where it went.
func TestRepoTabAddLocalLandsInOriginTab(t *testing.T) {
	repoA, _ := landingRepo(t, "land-a")
	repoB, headB := landingRepo(t, "land-b")
	target, headX := landingRepo(t, "land-x")

	h := newTestApp(t)
	tabs := landingTabs(t, h, repoA, repoB)
	release := dropHeld(t, h, target.Path)
	h.app.switchTab(1)
	h.ui.Frame()
	release()

	requireTabRepo(t, "tab B", tabs[1], repoB.Path, headB)
	requireActiveTab(t, h, tabs[1])
	requireTabRepo(t, "tab A", tabs[0], target.Path, headX)
	if len(h.app.tabs) != 2 {
		t.Fatalf("%d tabs after the drop, want the 2 there were", len(h.app.tabs))
	}
	requireShown(t, h, "Opened land-x in its tab")
}

// TestRepoTabAddLocalOriginClosedOpensNewTab chooses Add Local Repository in
// tab A and closes tab A while the picker worker is held: the repository
// opens in a new tab added behind the strip, the tab on screen stays.
func TestRepoTabAddLocalOriginClosedOpensNewTab(t *testing.T) {
	repoA, _ := landingRepo(t, "land-a")
	repoB, headB := landingRepo(t, "land-b")
	target, headX := landingRepo(t, "land-x")
	stubPickLocalFolder(t, func() (string, error) { return target.Path, nil })

	h := newTestApp(t)
	tabs := landingTabs(t, h, repoA, repoB)
	h.queue.PauseWorkers()
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Add Local Repository…"); err != nil {
		t.Fatalf("click Add Local Repository: %v", err)
	}
	w := h.queue.WaitWorker(t)
	h.app.switchTab(1)
	h.app.closeTabAt(0)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if len(h.app.tabs) != 2 || h.app.tabs[0] != tabs[1] {
		t.Fatalf("tabs after the add = %d, want tab B and one new tab", len(h.app.tabs))
	}
	requireTabRepo(t, "tab B", tabs[1], repoB.Path, headB)
	requireActiveTab(t, h, tabs[1])
	requireTabRepo(t, "the new tab", h.app.tabs[1], target.Path, headX)
	requireShown(t, h, "Opened land-x in its tab")
}

// TestRepoTabAddLocalAlreadyOpenStaysPut drops a folder whose repository tab
// C already holds. Started in tab A with the user gone to tab B, the window
// stays on tab B and says where the repository is; with the user still in
// tab A, the window switches to tab C as it always has.
func TestRepoTabAddLocalAlreadyOpenStaysPut(t *testing.T) {
	repoA, headA := landingRepo(t, "land-a")
	repoB, headB := landingRepo(t, "land-b")
	target, headX := landingRepo(t, "land-x")

	t.Run("switched away", func(t *testing.T) {
		h := newTestApp(t)
		tabs := landingTabs(t, h, repoA, repoB, target)
		release := dropHeld(t, h, target.Path)
		h.app.switchTab(1)
		h.ui.Frame()
		release()

		requireActiveTab(t, h, tabs[1])
		if len(h.app.tabs) != 3 {
			t.Fatalf("%d tabs after the drop, want the 3 there were", len(h.app.tabs))
		}
		requireTabRepo(t, "tab A", tabs[0], repoA.Path, headA)
		requireTabRepo(t, "tab B", tabs[1], repoB.Path, headB)
		requireTabRepo(t, "tab C", tabs[2], target.Path, headX)
		requireShown(t, h, "land-x is already open in its tab")
	})
	t.Run("stayed", func(t *testing.T) {
		h := newTestApp(t)
		tabs := landingTabs(t, h, repoA, repoB, target)
		dropHeld(t, h, target.Path)()

		requireActiveTab(t, h, tabs[2])
		requireTabRepo(t, "tab A", tabs[0], repoA.Path, headA)
	})
}

// TestRepoTabCloneLandsInOriginTab clones a local repository from tab A's
// Clone dialog and switches to tab B while the clone worker is held: the
// clone opens in tab A, tab B keeps its repository and stays on screen.
func TestRepoTabCloneLandsInOriginTab(t *testing.T) {
	repoA, _ := landingRepo(t, "land-a")
	repoB, headB := landingRepo(t, "land-b")
	root := t.TempDir()
	bare := filepath.Join(root, "up.git")
	wantHead := newBareCloneSource(t, "up", bare)
	parent := filepath.Join(root, "code")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}

	h := newTestApp(t)
	closeSync(t, h)
	tabs := landingTabs(t, h, repoA, repoB)
	openCloneDialog(t, h)
	h.ui.Type(bare)
	h.ui.Frame()
	replaceField(t, h, "Parent Folder", parent)
	h.queue.PauseWorkers()
	if err := h.ui.Click("Clone"); err != nil {
		t.Fatalf("click Clone: %v", err)
	}
	w := h.queue.WaitWorker(t)
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if h.app.cloneUI().open {
		t.Fatalf("the Clone dialog stayed open; err %q", h.app.cloneUI().err)
	}
	requireTabRepo(t, "tab B", tabs[1], repoB.Path, headB)
	requireActiveTab(t, h, tabs[1])
	requireTabRepo(t, "tab A", tabs[0], resolvedRoot(t, filepath.Join(parent, "up")), wantHead)
	requireShown(t, h, "Opened up in its tab")
}

// TestRepoTabNewRepoLandsInOriginTab creates a repository from tab A's New
// Repository dialog and switches to tab B while the create worker is held:
// the new repository opens in tab A, tab B stays as it was.
func TestRepoTabNewRepoLandsInOriginTab(t *testing.T) {
	repoA, _ := landingRepo(t, "land-a")
	repoB, headB := landingRepo(t, "land-b")
	parent := filepath.Join(t.TempDir(), "code")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}

	h := newTestApp(t)
	closeSync(t, h)
	tabs := landingTabs(t, h, repoA, repoB)
	openNewRepoDialog(t, h)
	replaceField(t, h, "Parent Folder", parent)
	replaceField(t, h, "Name", "fresh")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Create"); err != nil {
		t.Fatalf("click Create: %v", err)
	}
	w := h.queue.WaitWorker(t)
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if h.app.newRepoUI().open {
		t.Fatalf("the New Repository dialog stayed open; err %q", h.app.newRepoUI().err)
	}
	requireTabRepo(t, "tab B", tabs[1], repoB.Path, headB)
	requireActiveTab(t, h, tabs[1])
	requireTabRepo(t, "tab A", tabs[0], filepath.Join(resolvedPath(t, parent), "fresh"), "")
	if got := tabs[0].session.Snapshot().Status.Branch; got != "main" {
		t.Fatalf("tab A branch = %q, want the new repository's unborn main", got)
	}
	requireShown(t, h, "Opened fresh in its tab")
}
