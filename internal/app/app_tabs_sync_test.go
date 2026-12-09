package app

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// syncTabs opens a in the first tab and b in a second one, then returns to
// the first. With sameGen false the second tab opens one more repository
// before b, so the two sessions sit at different repository generations;
// with sameGen true both sit at the same one, which is how the two counters
// collide.
func syncTabs(t *testing.T, h *testHarness, sameGen bool, a, b store.Repo) []*repoTab {
	t.Helper()
	h.openRepo(a)
	h.drain()
	h.app.addTab()
	h.app.switchTab(1)
	h.drain()
	if !sameGen {
		extra, _ := landingRepo(t, "sync-tab-extra")
		h.openRepo(extra)
		h.drain()
	}
	h.openRepo(b)
	h.drain()
	h.app.switchTab(0)
	h.drain()
	tabs := append([]*repoTab(nil), h.app.tabs...)
	ga, gb := tabs[0].session.Generation(), tabs[1].session.Generation()
	if (ga == gb) != sameGen {
		t.Fatalf("fixture: generations %d and %d, want equal = %v", ga, gb, sameGen)
	}
	return tabs
}

// clickTab switches to tab through its strip tab and renders the next frame
// without draining, so a worker held behind the gate stays where it is.
func clickTab(t *testing.T, h *testHarness, tab *repoTab) {
	t.Helper()
	label := "Tab '" + tab.session.Meta().Name + "'"
	if err := h.ui.Click(label); err != nil {
		t.Fatalf("click %s: %v", label, err)
	}
	h.ui.Frame()
	requireActiveTab(t, h, tab)
}

// syncGenCases are the two ways two tabs' repository generations relate.
var syncGenCases = []struct {
	name    string
	sameGen bool
}{{"same generation", true}, {"different generation", false}}

// TestRepoTabSyncErrorStaysInOwningTab shows the Fetch validation error of
// tab A, switches to tab B through the strip and back: B never shows A's
// error, and A still shows it when the user comes back.
func TestRepoTabSyncErrorStaysInOwningTab(t *testing.T) {
	for _, tc := range syncGenCases {
		t.Run(tc.name, func(t *testing.T) {
			repoA, _ := landingRepo(t, "sync-err-a")
			repoB, _ := landingRepo(t, "sync-err-b")
			h := newTestApp(t)
			closeSync(t, h)
			tabs := syncTabs(t, h, tc.sameGen, repoA, repoB)

			if err := h.ui.Click("Fetch"); err != nil {
				t.Fatalf("click Fetch: %v", err)
			}
			h.drain()
			if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok || !h.ui.HasText(errMsgFetchNoRemote) {
				t.Fatalf("fixture: tab A shows no Fetch validation error; texts=%q", h.ui.Texts())
			}

			clickTab(t, h, tabs[1])
			h.drain()
			if h.ui.HasText(errMsgFetchNoRemote) {
				t.Fatalf("tab B shows tab A's Fetch error; texts=%q", h.ui.Texts())
			}
			clickTab(t, h, tabs[0])
			h.drain()
			if !h.ui.HasText(errMsgFetchNoRemote) {
				t.Fatalf("tab A lost its Fetch error across the switch; texts=%q", h.ui.Texts())
			}
		})
	}
}

// TestRepoTabSwapKeepsActiveSyncDialog opens the Fetch dialog in tab A and
// changes one of its options, then switches to tab B and back. The dialog
// is modal, so the switches go through switchTab, as the tab shortcuts do
// outside the Tester: B never shows A's dialog, and A gets its draft back.
func TestRepoTabSwapKeepsActiveSyncDialog(t *testing.T) {
	for _, tc := range syncGenCases {
		t.Run(tc.name, func(t *testing.T) {
			fa := newGitRepo(t, "sync-dlg-a")
			fa.CommitFile("a.txt", "a\n", "commit a")
			fa.AddBareRemote("origin")
			fb := newGitRepo(t, "sync-dlg-b")
			fb.CommitFile("b.txt", "b\n", "commit b")
			fb.AddBareRemote("origin")
			h := newTestApp(t)
			closeSync(t, h)
			syncTabs(t, h, tc.sameGen, fa.StoreRepo(), fb.StoreRepo())

			if err := h.ui.Click("Fetch"); err != nil {
				t.Fatalf("click Fetch: %v", err)
			}
			h.ui.Frame()
			before := syncStateFor(h.app).fetchDlg.prune
			if err := h.ui.Click("Prune remote-tracking branches"); err != nil {
				t.Fatalf("toggle prune: %v", err)
			}
			h.ui.Frame()
			draft := syncStateFor(h.app).fetchDlg
			if !draft.open || draft.prune == before {
				t.Fatalf("fixture: the Fetch dialog draft = (open %v, prune %v), want open with prune changed from %v", draft.open, draft.prune, before)
			}

			h.app.switchTab(1)
			h.drain()
			if _, ok := accessNamed(h.ui, "Confirm Fetch", ui.RoleButton); ok || syncStateFor(h.app).fetchDlg.open {
				t.Fatal("tab B shows tab A's Fetch dialog")
			}
			h.app.switchTab(0)
			h.drain()
			got := syncStateFor(h.app).fetchDlg
			if _, ok := accessNamed(h.ui, "Confirm Fetch", ui.RoleButton); !ok || !got.open {
				t.Fatal("tab A's Fetch dialog closed across the switch")
			}
			if got.prune != draft.prune || got.remote != draft.remote {
				t.Fatalf("tab A's Fetch draft = (prune %v, remote %q), want (%v, %q)", got.prune, got.remote, draft.prune, draft.remote)
			}
		})
	}
}

// TestRepoTabQuitClosesEveryTabSync gives two tabs a sync state each, with
// its askpass script directory created, and quits: both states close, both
// directories are gone, and every later lookup returns a closed state.
func TestRepoTabQuitClosesEveryTabSync(t *testing.T) {
	repoA, _ := landingRepo(t, "sync-quit-a")
	repoB, _ := landingRepo(t, "sync-quit-b")
	h := newTestApp(t)
	closeSync(t, h)
	syncTabs(t, h, true, repoA, repoB)
	stA := syncStateFor(h.app)
	h.app.switchTab(1)
	h.drain()
	stB := syncStateFor(h.app)
	if stA == stB {
		t.Fatal("the two tabs share one sync state")
	}
	var dirs []string
	for _, st := range []*syncUIState{stA, stB} {
		if _, err := st.ask.Env(); err != nil {
			t.Fatalf("create askpass script: %v", err)
		}
		dirs = append(dirs, st.askDirForTest())
	}
	if dirs[0] == "" || dirs[0] == dirs[1] {
		t.Fatalf("fixture: askpass directories %q, want two distinct ones", dirs)
	}

	h.app.closeSyncUI()

	for i, st := range []*syncUIState{stA, stB} {
		if _, err := os.Stat(dirs[i]); !os.IsNotExist(err) {
			t.Errorf("tab %d's askpass directory after quit: stat err = %v, want not-exist", i, err)
		}
		st.pass.mu.Lock()
		closed := st.pass.closed
		st.pass.mu.Unlock()
		if !closed {
			t.Errorf("tab %d's credential dialog is still open after quit", i)
		}
	}
	for i := range h.app.tabs {
		h.app.switchTab(i)
		if post := syncStateFor(h.app); post.ask != nil || slices.Contains([]*syncUIState{stA, stB}, post) {
			t.Errorf("tab %d's sync state after quit is live: ask = %p", i, post.ask)
		}
	}
}

// askPassTabs opens a loopback SSH repository one commit ahead of its bare
// remote in the first tab and a local repository in the second, back on
// the first, then gates every new SSH connection behind password. It
// returns the harness, the tabs, the server, the bare remote's path and the
// remote's head before any push.
func askPassTabs(t *testing.T, password string) (*testHarness, []*repoTab, *sshtest.Target, string, string) {
	t.Helper()
	repo, srv := loopbackSSHRepo(t)
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repo.Path, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repo.Path, "push", "-q", "-u", "origin", "main")
	before := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main")
	srv.WriteFile(t, repo.Path, "ahead.txt", []byte("ahead\n"))
	srv.RunGit(t, repo.Path, "add", "--", "ahead.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "ahead commit")
	local, _ := landingRepo(t, "askpass-tab-b")

	h := newTestApp(t)
	closeSync(t, h)
	tabs := syncTabs(t, h, true, repo, local)
	if err := tabs[0].session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	gateDir := passwordGateWrapper(t, srv.SSHProgram(), password)
	t.Setenv("PATH", gateDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return h, tabs, srv, bareDir, before
}

// startHeldPush confirms a push from the Push dialog of the tab on screen
// and holds its worker before it runs any git; the caller releases it.
func startHeldPush(t *testing.T, h *testHarness) *gatedWorker {
	t.Helper()
	openToolbarPushDialog(t, h)
	h.queue.PauseWorkers()
	if err := h.ui.Click("Confirm Push"); err != nil {
		t.Fatalf("click Confirm Push: %v", err)
	}
	w := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.ui.Frame()
	return w
}

// passQueued reports whether st's credential dialog holds a question, shown
// or waiting.
func passQueued(st *syncUIState) bool {
	st.pass.mu.Lock()
	defer st.pass.mu.Unlock()
	return st.pass.current != nil || len(st.pass.queue) > 0
}

// passwordShown reports whether the credential dialog is on screen.
func passwordShown(h *testHarness) bool {
	_, ok := h.ui.Find("The remote host requires password")
	return ok
}

// answerTabQuestions answers every password question of the push in the
// tab on screen until its completion arrives. No question may raise a toast:
// every one arrives while its tab is on screen.
func answerTabQuestions(t *testing.T, h *testHarness, password string) {
	t.Helper()
	for range 16 {
		if passwordShown(h) {
			h.ui.Type(password)
			h.ui.Frame()
			if err := h.ui.Click("OK"); err != nil {
				t.Fatalf("click OK in the password dialog: %v", err)
			}
			h.ui.Frame()
		}
		if !h.app.session.Busy() {
			return
		}
		h.queue.RunNext(t)
		if h.app.toast != "" {
			t.Fatalf("a question of the tab on screen raised the toast %q", h.app.toast)
		}
		h.ui.Frame()
	}
	t.Fatal("password questions did not stop after 16 rounds")
}

// TestRepoTabAskPassWaitsInOwningTab pushes from the SSH tab A behind a
// password gate. Switched: the user goes to tab B before the first question
// reaches the window; B shows no dialog but one toast naming A's repository,
// and the question waits in A, where answering it lets the push land.
// Stayed: with the user in A the dialog shows at once, as it always did.
func TestRepoTabAskPassWaitsInOwningTab(t *testing.T) {
	const password = "hunter2t0ps3cret"
	for _, switched := range []bool{true, false} {
		name := "stayed"
		if switched {
			name = "switched"
		}
		t.Run(name, func(t *testing.T) {
			h, tabs, srv, bareDir, _ := askPassTabs(t, password)
			stA := syncStateFor(h.app)
			repoName := tabs[0].session.Meta().Name
			head := srv.RunGit(t, tabs[0].session.Meta().Path, "rev-parse", "HEAD")
			w := startHeldPush(t, h)

			if switched {
				clickTab(t, h, tabs[1])
				h.queue.ReleaseWorker(w)
				h.queue.RunNext(t)
				if !passQueued(stA) {
					t.Fatal("fixture: the first callback after the release was not the question's")
				}
				h.ui.Frame()
				if passwordShown(h) {
					t.Fatalf("tab B shows tab A's password question; texts=%q", h.ui.Texts())
				}
				requireShown(t, h, repoName+" is waiting for credentials")
				h.ui.Frame()
				if !passQueued(stA) {
					t.Fatal("tab A's question is gone while the user is in tab B")
				}
				clickTab(t, h, tabs[0])
				if !passwordShown(h) {
					t.Fatalf("tab A shows no password question after coming back; texts=%q", h.ui.Texts())
				}
			} else {
				h.queue.ReleaseWorker(w)
				h.queue.RunNext(t)
				if h.app.toast != "" {
					t.Fatalf("a question of the tab on screen raised the toast %q", h.app.toast)
				}
				h.ui.Frame()
				if !passwordShown(h) {
					t.Fatalf("the password question did not show in the tab on screen; texts=%q", h.ui.Texts())
				}
			}
			answerTabQuestions(t, h, password)
			h.drain()

			if err := h.app.session.ActionErr(); err != nil {
				t.Fatalf("push from tab A failed after the answers: %v", err)
			}
			if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != head {
				t.Fatalf("remote main = %q, want the pushed %q", got, head)
			}
		})
	}
}

// TestRepoTabCloseCancelsAskPass parks tab A's push on a password question
// while the user is in tab B, then removes A's repository from the list,
// which closes its tab even while it works: the question is canceled, the
// push ends without reaching the remote, A's askpass script directory is
// removed, and tab B's sync state stays live and clean.
func TestRepoTabCloseCancelsAskPass(t *testing.T) {
	const password = "hunter2t0ps3cret"
	h, tabs, srv, bareDir, before := askPassTabs(t, password)
	stA := syncStateFor(h.app)
	repoName := tabs[0].session.Meta().Name
	w := startHeldPush(t, h)
	clickTab(t, h, tabs[1])
	h.queue.ReleaseWorker(w)
	h.queue.RunNext(t)
	h.ui.Frame()
	if !passQueued(stA) || passwordShown(h) {
		t.Fatalf("fixture: tab A's question is not waiting behind tab B; texts=%q", h.ui.Texts())
	}
	dir := stA.askDirForTest()
	if dir == "" {
		t.Fatal("fixture: tab A's push never created its askpass script directory")
	}

	openSwitcherPopup(t, h)
	if err := h.ui.Click("Remove " + repoName); err != nil {
		t.Fatalf("click Remove %s: %v; texts=%q", repoName, err, h.ui.Texts())
	}
	h.drain()

	if len(h.app.tabs) != 1 || h.app.tabs[0] != tabs[1] {
		t.Fatalf("tabs after removing tab A's repository = %d, want tab B alone", len(h.app.tabs))
	}
	if passQueued(stA) {
		t.Fatal("tab A's question still waits after its tab closed")
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != before {
		t.Fatalf("remote main = %q after the canceled push, want the untouched %q", got, before)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("tab A's askpass directory after its tab closed: stat err = %v, want not-exist", err)
	}
	stB := syncStateFor(h.app)
	stB.pass.mu.Lock()
	closedB := stB.pass.closed
	stB.pass.mu.Unlock()
	if stB == stA || stB.ask == nil || closedB {
		t.Fatal("tab B's sync state closed with tab A")
	}
	if err := h.app.session.ActionErr(); err != nil || stB.syncErr != "" || passwordShown(h) {
		t.Fatalf("tab B shows tab A's end: action error %v, sync error %q", err, stB.syncErr)
	}
}

// TestRepoTabTagDraftStaysInTab opens New Tag in tab A and types a name,
// then switches to tab B and back. The dialog is modal, so the switches go
// through switchTab: B never shows A's draft, and A gets it back.
func TestRepoTabTagDraftStaysInTab(t *testing.T) {
	const draft = "v-tab-draft"
	for _, tc := range syncGenCases {
		t.Run(tc.name, func(t *testing.T) {
			repoA, _ := landingRepo(t, "tag-draft-a")
			repoB, _ := landingRepo(t, "tag-draft-b")
			h := newTestApp(t)
			syncTabs(t, h, tc.sameGen, repoA, repoB)

			btn, ok := accessNamed(h.ui, "New Tag", ui.RoleButton)
			if !ok {
				t.Fatal("no New Tag button in tab A")
			}
			h.ui.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
			h.ui.Frame()
			h.ui.Type(draft)
			h.ui.Frame()
			if st := h.app.tagsUI(); !st.newOpen || st.newName != draft {
				t.Fatalf("fixture: New Tag = (open %v, name %q), want open with %q", st.newOpen, st.newName, draft)
			}

			h.app.switchTab(1)
			h.drain()
			if st := h.app.tagsUI(); st.newOpen || st.newName != "" || h.ui.HasText(draft) {
				t.Fatalf("tab B shows tab A's New Tag draft: open %v, name %q", st.newOpen, st.newName)
			}
			h.app.switchTab(0)
			h.drain()
			if st := h.app.tagsUI(); !st.newOpen || st.newName != draft {
				t.Fatalf("tab A's New Tag after the switch = (open %v, name %q), want open with %q", st.newOpen, st.newName, draft)
			}
		})
	}
}

// watchTabs opens two local repositories in tabs of a rigged harness, back
// on the first, and runs one tick, which watches every local tab.
func watchTabs(t *testing.T, prefix string) (*testHarness, *autoRefreshRig, []*repoTab) {
	t.Helper()
	repoA, _ := landingRepo(t, prefix+"-a")
	repoB, _ := landingRepo(t, prefix+"-b")
	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	tabs := landingTabs(t, h, repoA, repoB)
	tickAutoRefresh(t, h)
	return h, rig, tabs
}

// requireWatchedPaths fails unless the rig's watches, in creation order,
// are exactly the paths of tabs.
func requireWatchedPaths(t *testing.T, rig *autoRefreshRig, from int, tabs ...*repoTab) {
	t.Helper()
	var want, got []string
	for _, tab := range tabs {
		want = append(want, tab.session.Meta().Path)
	}
	for i := from; i < rig.factory.count(); i++ {
		got = append(got, rig.factory.path(t, i))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("watched paths = %q, want %q", got, want)
	}
}

// TestRepoTabWatchesEveryLocalTab opens two local tabs and an SSH tab: one
// tick watches both local working trees and not the SSH one, turning
// automatic refresh off in Settings stops both watches, and turning it on
// again watches both once more.
func TestRepoTabWatchesEveryLocalTab(t *testing.T) {
	h, rig, tabs := watchTabs(t, "watch-every")
	sshMeta, _ := loopbackSSHRepo(t)
	h.app.addTab()
	h.app.switchTab(2)
	h.drain()
	h.openRepo(sshMeta)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	h.app.switchTab(0)
	h.drain()
	tickAutoRefresh(t, h)
	requireWatchedPaths(t, rig, 0, tabs...)

	tt := openSettingsTester(t, h)
	if err := tt.Click("Refresh repository status automatically"); err != nil {
		t.Fatalf("uncheck refresh: %v", err)
	}
	tt.Frame()
	tickAutoRefresh(t, h)
	waitClosed(t, rig.factory.watch(t, 0))
	waitClosed(t, rig.factory.watch(t, 1))

	if err := tt.Click("Refresh repository status automatically"); err != nil {
		t.Fatalf("re-check refresh: %v", err)
	}
	tt.Frame()
	tickAutoRefresh(t, h)
	requireWatchedPaths(t, rig, 2, tabs...)
}

// TestRepoTabBackgroundChangeRefreshesOnSwitch sends a file hint to tab A's
// watch while tab B is on screen: A's state turns dirty and no git runs in
// A; once the user switches to A, the next tick runs exactly one status
// check there and consumes the hint.
func TestRepoTabBackgroundChangeRefreshesOnSwitch(t *testing.T) {
	h, rig, tabs := watchTabs(t, "watch-hint")
	requireWatchedPaths(t, rig, 0, tabs...)
	stA := rig.state
	rec := installGitRecorder(t, h)
	clickTab(t, h, tabs[1])
	h.drain()

	m := rec.mark()
	rig.factory.watch(t, 0).hint()
	rig.main.serveOne(t)
	if !stA.dirty {
		t.Fatal("tab A's file hint was dropped while tab B is on screen")
	}
	tickAutoRefresh(t, h)
	if n := rec.countSince(m, gitCall("status")); n != 0 {
		t.Fatalf("tab A ran %d status command(s) in the background, want 0", n)
	}

	clickTab(t, h, tabs[0])
	h.drain()
	m = rec.mark()
	tickAutoRefresh(t, h)
	if n := rec.countSince(m, gitCall("status", "--porcelain=v2")); n != 1 {
		t.Fatalf("the tick after switching to tab A ran %d status check(s), want 1", n)
	}
	if stA.dirty {
		t.Fatal("tab A's hint is still pending after its check")
	}
}

// TestRepoTabCloseStopsWatch closes tab A from the strip while tab B is on
// screen: A's watch is canceled and forgotten, B's keeps running.
func TestRepoTabCloseStopsWatch(t *testing.T) {
	h, rig, tabs := watchTabs(t, "watch-close")
	requireWatchedPaths(t, rig, 0, tabs...)
	stA := rig.state
	clickTab(t, h, tabs[1])
	h.drain()

	nodeA, ok := findTabNode(t, h, tabs[0].session.Meta().Name)
	if !ok {
		t.Fatal("no strip tab for tab A")
	}
	h.ui.Move(nodeA.Bounds.X+nodeA.Bounds.W/2, nodeA.Bounds.Y+nodeA.Bounds.H/2)
	h.ui.Frame()
	if err := h.ui.Click("Close Tab '" + tabs[0].session.Meta().Name + "'"); err != nil {
		t.Fatalf("close tab A: %v", err)
	}
	h.drain()
	if len(h.app.tabs) != 1 {
		t.Fatalf("tabs after closing A = %d, want 1", len(h.app.tabs))
	}
	if stA.watchStop != nil || stA.watch != nil || stA.watchPath != "" {
		t.Fatalf("closed tab A still holds its watch of %q", stA.watchPath)
	}
	waitClosed(t, rig.factory.watch(t, 0))
	select {
	case <-rig.factory.watch(t, 1).closed:
		t.Fatal("tab B's watch closed with tab A")
	default:
	}
	if stB := autoRefresh(h.app); stB.watchStop == nil || stB.watchPath != tabs[1].session.Meta().Path {
		t.Fatalf("tab B's watch = %q, want its own working tree", stB.watchPath)
	}
}
