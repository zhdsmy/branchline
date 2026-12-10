package app

// Tests of where the window-level completions of repository flows land when
// the user switched tabs while the flow ran: an opened repository goes to the
// tab the flow started in, a remote-edit download settles its window entry
// even after its tab closed, and the window-wide patch clipboard, patch export
// and merge tool states no longer follow one tab.

import (
	"errors"
	"fmt"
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

// TestRepoTabAddSSHLandsInOriginTabLoopbackSSH adds a loopback SSH
// repository from tab A's Add SSH form and switches to tab B while the
// connection check is held: the SSH repository opens in tab A, tab B keeps
// its own and stays on screen, and a toast says where it went.
func TestRepoTabAddSSHLandsInOriginTabLoopbackSSH(t *testing.T) {
	sshRepo, srv := loopbackSSHRepo(t)
	wantHead := srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD")
	repoA, _ := landingRepo(t, "land-a")
	repoB, headB := landingRepo(t, "land-b")

	h := newTestApp(t)
	tabs := landingTabs(t, h, repoA, repoB)
	openSSHForm(t, h)
	typeSSHForm(t, h, fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, sshRepo.Path), srv.Identity, "")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Add"); err != nil {
		t.Fatalf("click Add: %v", err)
	}
	w := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.drain()

	if st := sshFormState(h); st.sshOpen || st.sshFailed {
		t.Fatalf("the Add SSH form stayed open (%v) or failed: %q", st.sshOpen, st.sshResult)
	}
	requireTabRepo(t, "tab B", tabs[1], repoB.Path, headB)
	requireActiveTab(t, h, tabs[1])
	if len(h.app.tabs) != 2 {
		t.Fatalf("%d tabs after the add, want the 2 there were", len(h.app.tabs))
	}
	meta := tabs[0].session.Meta()
	if !tabs[0].session.HasRepo() || meta.Kind != store.SSH || meta.Host != srv.Host || meta.Port != srv.Port {
		t.Fatalf("tab A holds %+v (open %v), want the SSH repository on %s:%d", meta, tabs[0].session.HasRepo(), srv.Host, srv.Port)
	}
	if got := tabs[0].session.Snapshot().Status.Head; got != wantHead {
		t.Fatalf("tab A HEAD = %q, want %q: the SSH repository did not load there", got, wantHead)
	}
	requireShown(t, h, "Opened "+meta.Name+" in its tab")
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

// TestRepoTabRemoteEditDownloadSettlesAfterTabClose starts Open for Editing
// in an SSH tab and closes that tab while the download worker is held. The
// window's entry still settles when the download finishes — no longer
// downloading, the copy kept — but no editor opens for a tab that is gone. A
// failed download of a file without a copy drops the entry instead.
func TestRepoTabRemoteEditDownloadSettlesAfterTabClose(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail bool
	}{{"downloaded", false}, {"failed", true}} {
		t.Run(tc.name, func(t *testing.T) {
			sshRepo, srv := loopbackSSHRepo(t)
			local, _ := landingRepo(t, "land-local")
			h, capture, _ := openRemoteEditHarness(t, sshRepo, srv)
			saved, err := h.store.Add(sshRepo)
			if err != nil {
				t.Fatalf("add ssh repo: %v", err)
			}
			h.openRepo(saved)
			h.drain()
			key := remoteEditKeyFor(h.app.session.Meta(), "a.txt")
			h.app.addTab()
			h.app.switchTab(1)
			h.openRepo(local)
			h.drain()
			localTab := h.app.tabs[1]
			h.app.switchTab(0)
			// The first use of remote editing starts the cache sweep: let it
			// run before the download is the one worker held.
			remoteEditUI(h.app)
			h.drain()

			h.queue.PauseWorkers()
			chooseRemoteEditItem(t, h, "a.txt", "Open for Editing")
			w := h.queue.WaitWorker(t)
			// Only the download stays held: switching and closing start
			// work of their own.
			h.queue.ResumeWorkers()
			if entry := remoteEditUI(h.app).entries[key]; entry == nil || !entry.downloading {
				t.Fatalf("fixture: entry %+v is not downloading", entry)
			}
			h.app.switchTab(1)
			h.app.closeTabAt(0)
			h.ui.Frame()
			if tc.fail {
				if err := os.Remove(filepath.Join(sshRepo.Path, "a.txt")); err != nil {
					t.Fatalf("remove the server file: %v", err)
				}
			}
			h.queue.ReleaseWorker(w)
			h.drain()

			entry := remoteEditUI(h.app).entries[key]
			if tc.fail {
				if entry != nil {
					t.Fatalf("the failed download left entry %+v, want it dropped", entry)
				}
			} else {
				if entry == nil || entry.downloading || !entry.hasCopy || entry.downloadHash == "" {
					t.Fatalf("entry after the download = %+v, want settled with its copy", entry)
				}
				if _, err := os.Stat(entry.copy.Local); err != nil {
					t.Fatalf("the kept copy is missing: %v", err)
				}
			}
			if got := capture.openedPaths(); len(got) != 0 {
				t.Fatalf("opened %q for a closed tab, want no editor", got)
			}
			requireActiveTab(t, h, localTab)
			if err := localTab.session.ActionErr(); err != nil {
				t.Fatalf("the local tab's action error = %v, want none", err)
			}
		})
	}
}

// landingHistoryTabs opens repoA's History page in a first tab and repoB's in
// a second, and returns to the first.
func landingHistoryTabs(t *testing.T, h *testHarness, repoA, repoB store.Repo) []*repoTab {
	t.Helper()
	openHistoryPage(t, h, repoA)
	h.app.addTab()
	h.app.switchTab(1)
	openHistoryPage(t, h, repoB)
	h.app.switchTab(0)
	h.drain()
	return append([]*repoTab(nil), h.app.tabs...)
}

// TestRepoTabCopyPatchBackgroundWritesClipboard chooses Copy as Patch in tab
// A and switches to tab B while the read is held: the patch reaches the
// clipboard on the next frame, with tab B still on screen.
func TestRepoTabCopyPatchBackgroundWritesClipboard(t *testing.T) {
	fa := newGitRepo(t, "land-copy-a")
	hashA := fa.CommitFile("a.txt", "one\n", "commit of a")
	fb := newGitRepo(t, "land-copy-b")
	fb.CommitFile("b.txt", "one\n", "commit of b")

	h := newTestApp(t)
	tabs := landingHistoryTabs(t, h, fa.StoreRepo(), fb.StoreRepo())
	h.ui.SetClipboard("")
	h.queue.PauseWorkers()
	chooseCopyAsPatch(t, h, hashA, "commit of a")
	w := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.drain()

	requireActiveTab(t, h, tabs[1])
	want := gitShowEmail(t, fa.Path(), hashA)
	if got := h.ui.Clipboard(); got != want {
		t.Fatalf("clipboard after tab A's copy = %d bytes %q, want tab A's patch %q", len(got), firstLine(got), firstLine(want))
	}
	requireShown(t, h, "Patch copied")
}

// TestRepoTabPatchExportSamePathAcrossTabs saves a patch from tab A and then
// one from tab B to the same file, tab A's read started first and finishing
// last: only the export started last counts, so the file keeps tab B's patch
// and tab A reports no success.
func TestRepoTabPatchExportSamePathAcrossTabs(t *testing.T) {
	fa := newGitRepo(t, "land-export-a")
	hashA := fa.CommitFile("a.txt", "one\n", "commit of a")
	fb := newGitRepo(t, "land-export-b")
	hashB := fb.CommitFile("b.txt", "two\n", "commit of b")
	out := filepath.Join(t.TempDir(), "shared.patch")
	installPatchSavePicker(t, func() (string, error) { return out, nil })

	h := newTestApp(t)
	landingHistoryTabs(t, h, fa.StoreRepo(), fb.StoreRepo())
	h.queue.PauseWorkers()
	chooseSaveAsPatch(t, h, hashA, "commit of a")
	h.queue.ReleaseWorker(h.queue.WaitWorker(t)) // tab A's save panel
	h.queue.RunNext(t)
	readA := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	h.app.switchTab(1)
	h.ui.Frame()
	chooseSaveAsPatch(t, h, hashB, "commit of b")
	wantB := gitShowEmail(t, fb.Path(), hashB)
	runNext := func() { h.queue.RunNext(t) }
	stepUntil(t, h, 50, func() bool {
		got, err := os.ReadFile(out)
		return err == nil && string(got) == wantB
	}, runNext, "tab B's export writing its patch")
	stepUntil(t, h, 50, func() bool { return h.app.toast != "" }, runNext, "tab B's export reporting")
	h.ui.Frame()
	requireShown(t, h, "Saved shared.patch")
	h.ui.Frame()

	// The toast of tab B's export stays on screen for a while, so tab A's
	// outcome is read before any frame takes it: nothing must be pending.
	h.queue.ReleaseWorker(readA)
	h.queue.Drain(t)
	if h.app.toast != "" {
		t.Fatalf("tab A's superseded export reported %q, want nothing", h.app.toast)
	}
	h.ui.Frame()
	if got := readFileString(t, out); got != wantB {
		t.Fatalf("the file holds %q after tab A's older export finished, want tab B's patch %q", firstLine(got), firstLine(wantB))
	}
}

// TestRepoTabMergeToolResultSurvivesTabClose opens tab A's conflicted file in
// the merge tool and closes tab A while the tool is open: the resolution the
// tool leaves is kept by the window, so reopening the repository offers it
// for saving, and saving lands it.
func TestRepoTabMergeToolResultSurvivesTabClose(t *testing.T) {
	repoA := newGitRepo(t, "land-merge-a")
	uuMergeFixture(t, repoA)
	local, _ := landingRepo(t, "land-merge-b")

	h := openConflictedMerge(t, repoA)
	metaA := h.app.session.Meta()
	gate := filepath.Join(t.TempDir(), "tool-gate")
	setupMergeTool(t, h, fakeMergeToolOpts{gate: gate, writeResult: true, resultFile: mergeToolResultFile(t, "resolved-after-close\n")})
	h.app.addTab()
	h.app.switchTab(1)
	h.openRepo(local)
	h.drain()
	localTab := h.app.tabs[1]
	h.app.switchTab(0)
	h.drain()
	conflictBytes, err := os.ReadFile(filepath.Join(repoA.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("read conflicted f.txt: %v", err)
	}

	h.queue.PauseWorkers()
	openMergeToolFor(t, h, "f.txt")
	w := h.queue.WaitWorker(t) // the whole detached merge tool pipeline
	h.queue.ResumeWorkers()
	h.app.switchTab(1)
	h.app.closeTabAt(0)
	h.ui.Frame()
	if err := os.WriteFile(gate, []byte("go\n"), 0o644); err != nil {
		t.Fatalf("write tool gate: %v", err)
	}
	h.queue.ReleaseWorker(w)
	h.drain()

	requireActiveTab(t, h, localTab)
	requireShown(t, h, "The merge result of f.txt was kept")
	assertStillConflicted(t, repoA, "f.txt", string(conflictBytes))

	h.app.newTab()
	h.app.openRepo(metaA)
	h.drain()
	chooseConflictMenuItem(t, h, "f.txt", "Save Merge Result")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("saving the kept result failed: %v", err)
	}
	assertFileBytes(t, repoA, "f.txt", "resolved-after-close\n")
}

// TestRepoTabRemoteWebErrorLandsInOriginTab hands a page of tab A to the
// browser, which fails, while the user clicks over to tab B — or closes tab
// A — in the same frame: the failure belongs to tab A, so tab B's own error
// stays, and with tab A closed nothing is reported at all.
func TestRepoTabRemoteWebErrorLandsInOriginTab(t *testing.T) {
	const page = "https://github.com/example/demo/commit/0123456"
	errA := errors.New("tab A's earlier failure")
	errB := errors.New("tab B's earlier failure")
	for _, tc := range []struct {
		name, click string
	}{{"switched", "Tab 'land-web-b'"}, {"closed", "Close Tab 'land-web-a'"}} {
		t.Run(tc.name, func(t *testing.T) {
			repoA, _ := landingRepo(t, "land-web-a")
			repoB, _ := landingRepo(t, "land-web-b")
			h := newTestApp(t)
			closeSync(t, h)
			tabs := landingTabs(t, h, repoA, repoB)
			tabs[0].session.SetActionErrForTest(errA)
			tabs[1].session.SetActionErrForTest(errB)
			h.ui.FailOpenURL(errors.New("no browser here"))

			// A click is a press and a release, each with its frame. The
			// page is handed to the browser between them, so the frame of
			// the release opens it in tab A — the sidebar builds before the
			// strip — and the strip then takes the click: the browser's
			// answer arrives after the tab changed.
			at, ok := h.ui.Find(tc.click)
			if !ok {
				t.Fatalf("no %q in the strip", tc.click)
			}
			x, y := at.X+at.W/2, at.Y+at.H/2
			h.ui.Press(x, y)
			h.app.openRemoteWebURL(page)
			h.ui.Release(x, y)
			h.drain()

			if got := h.ui.OpenedURLs(); len(got) != 1 || got[0] != page {
				t.Fatalf("OpenedURLs = %q, want the page of tab A", got)
			}
			requireActiveTab(t, h, tabs[1])
			if err := tabs[1].session.ActionErr(); err != errB {
				t.Fatalf("tab B's action error = %v, want its own %v untouched", err, errB)
			}
			if tc.name == "closed" {
				if got := syncStateFor(h.app).syncErr; got != "" {
					t.Fatalf("a closed tab's browser failure shows %q in tab B", got)
				}
				return
			}
			if err := tabs[0].session.ActionErr(); err != nil {
				t.Fatalf("tab A's action error = %v, want it replaced by the browser failure", err)
			}
		})
	}
}
