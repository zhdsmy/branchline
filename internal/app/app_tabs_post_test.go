package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/session"
)

// TestRepoTabPostInTabRunsInOwningTab pins the capture-time binding of the
// tab poster: the func(func()) an operation takes before spawning runs its
// completions inside runInTab with the tab it was taken in — the owning
// tab's session active for the length of the callback — even when the
// completion arrives while another tab is on screen.
func TestRepoTabPostInTabRunsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "postbind-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "postbind-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	postA := h.app.postInTab()

	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	postB := h.app.postInTab()

	var order []string
	var sessions []*session.Session
	postB(func() {
		order = append(order, "B")
		sessions = append(sessions, h.app.session)
	})
	postA(func() {
		order = append(order, "A")
		sessions = append(sessions, h.app.session)
	})
	h.queue.Drain(t)

	if len(order) != 2 || order[0] != "B" || order[1] != "A" {
		t.Fatalf("completion order = %v, want the FIFO [B A] they were posted in", order)
	}
	if len(sessions) != 2 || sessions[0] != sessB {
		t.Fatalf("tab B's completion ran with session %p, want its own %p", sessions[0], sessB)
	}
	if sessions[1] != sessA {
		t.Fatalf("tab A's completion ran with session %p while tab B was active, want its own %p — it must run in the tab it was captured in", sessions[1], sessA)
	}
	if h.app.session != sessB {
		t.Fatal("the completions lost the active tab's session afterwards")
	}
	if h.app.activeTab != 1 {
		t.Fatalf("activeTab = %d after the completions, want 1: runInTab never moves the active tab", h.app.activeTab)
	}
}

// TestRepoTabPostInTabDropsClosedTab pins the drop: a completion of a tab
// the user closed never runs — the session it would mutate is closed, its
// repository gone.
func TestRepoTabPostInTabDropsClosedTab(t *testing.T) {
	h := newTestApp(t)
	sessA := h.app.session
	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	postB := h.app.postInTab()

	h.app.switchTab(0)
	// The close of subfeature 3 does not exist yet; remove the tab exactly
	// as closing will: out of the list, its session closed.
	h.app.tabs = h.app.tabs[:1]
	sessB.Close()

	ran := false
	postB(func() { ran = true })
	h.queue.Drain(t)
	if ran {
		t.Fatal("a completion of a closed tab ran")
	}
	// The surviving tab's completions still run.
	ranA := false
	h.app.postInTab()(func() { ranA = true })
	h.queue.Drain(t)
	if !ranA {
		t.Fatal("the surviving tab's completion did not run")
	}
	if h.app.session != sessA {
		t.Fatal("the drops lost the active tab's session")
	}
}

// TestRepoTabPostInTabInsideRunInTabBindsSwappedTab pins chained completions:
// when a background completion running inside runInTab(tabA, ...) captures
// postInTab() while tabB is active on screen, the follow-up poster must bind
// tabA (the swapped-in session's owner), never tabs[activeTab] (tabB).
func TestRepoTabPostInTabInsideRunInTabBindsSwappedTab(t *testing.T) {
	h := newTestApp(t)
	tabA := h.app.tabs[0]
	sessA := tabA.session

	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session

	var followUp func(func())
	h.app.runInTab(tabA, func() {
		followUp = h.app.postInTab()
	})

	var gotSession *session.Session
	followUp(func() {
		gotSession = h.app.session
	})
	h.queue.Drain(t)
	if gotSession != sessA {
		t.Fatalf("chained postInTab captured inside runInTab(tabA) ran with session %p (tabB=%p), want tabA %p", gotSession, sessB, sessA)
	}

	// Once tabA is closed, follow-up completions captured for it must drop
	// rather than running in tabB.
	h.app.closeTabAt(0)
	ranAfterClose := false
	followUp(func() {
		ranAfterClose = true
	})
	h.queue.Drain(t)
	if ranAfterClose {
		t.Fatal("chained postInTab captured inside runInTab(tabA) still ran after tabA closed")
	}
}

// TestRepoTabStashPatchExportLandsInOwningTab drives the stash entry's Save
// as Patch flow in tab A, holds the save-panel worker, and switches to tab B
// before letting it finish: the export must read tab A's repository and land
// its file, with tab B's session never involved.
func TestRepoTabStashPatchExportLandsInOwningTab(t *testing.T) {
	repoA := setupStashRepo(t, "post-stash-a")
	hash := strings.TrimSpace(repoA.Git("rev-parse", "stash@{0}"))
	repoB := newGitRepo(t, "post-stash-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := openStashApp(t, repoA)
	sessA := h.app.session
	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	h.drain()

	out := filepath.Join(t.TempDir(), "tab-a-stash.patch")
	installPatchSavePicker(t, func() (string, error) { return out, nil })
	h.queue.PauseWorkers()
	saveStashPatchAs(t, h, "stash@{0}")
	w := h.queue.WaitWorker(t) // the save-panel worker
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	want := cliStashPatch(t, repoA.Path(), hash)
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("the export of tab A's stash never wrote %s: %v — the completion ran in the tab on screen instead of the one it started in", out, err)
	}
	if string(got) != want {
		t.Fatalf("exported bytes differ from tab A's StashPatch\nsaved head: %q\nwant head: %q", firstLine(string(got)), firstLine(want))
	}
	if err := sessB.ActionErr(); err != nil {
		t.Fatalf("tab B action error = %v, want none — the export is not its own", err)
	}
	if err := sessA.ActionErr(); err != nil {
		t.Fatalf("tab A action error = %v, want a successful export", err)
	}
}

// TestRepoTabMergeToolLandsInOwningTab opens the merge tool of tab A's
// conflicted file, holds the tool with its gate, and switches to tab B
// before letting it exit: the resolution must write back through tab A's
// session — the direct write of the generation the tool opened in — not
// land as a kept result of whatever tab is on screen.
func TestRepoTabMergeToolLandsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "post-merge-a")
	uuMergeFixture(t, repoA)
	repoB := newGitRepo(t, "post-merge-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := openConflictedMerge(t, repoA)
	sessA := h.app.session
	conflictBytes, err := os.ReadFile(filepath.Join(repoA.Path(), "f.txt"))
	if err != nil {
		t.Fatalf("read conflicted f.txt: %v", err)
	}
	gate := filepath.Join(t.TempDir(), "tool-gate")
	setupMergeTool(t, h, fakeMergeToolOpts{gate: gate, writeResult: true, resultFile: mergeToolResultFile(t, "resolved-in-tab-a\n")})

	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	h.drain()

	h.queue.PauseWorkers()
	openMergeToolFor(t, h, "f.txt")
	w := h.queue.WaitWorker(t) // the whole detached merge tool pipeline
	h.app.switchTab(1)
	h.ui.Frame()
	if err := os.WriteFile(gate, []byte("go\n"), 0o644); err != nil {
		t.Fatalf("write tool gate: %v", err)
	}
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	assertFileBytes(t, repoA, "f.txt", "resolved-in-tab-a\n")
	if out := gitOutTrim(t, repoA.Path(), "ls-files", "-u"); out != "" {
		t.Fatalf("unmerged entries survived the resolution that landed in tab A: %q", out)
	}
	if err := sessA.ActionErr(); err != nil {
		t.Fatalf("tab A action error = %v, want a successful resolution", err)
	}
	if err := sessB.ActionErr(); err != nil {
		t.Fatalf("tab B action error = %v, want none — the merge is not its own", err)
	}
	if mt := mergeToolUI(h.app); len(mt.results) != 0 {
		t.Fatalf("tab B's merge tool state holds %d results, want none: nothing of tab A's merge belongs to it", len(mt.results))
	}
	// The pre-write bytes prove the fixture really was conflicted, so the
	// resolution above is the merge tool's doing and not a fixture slip.
	if !strings.Contains(string(conflictBytes), "<<<<<<<") {
		t.Fatal("fixture: the conflicted file carries no conflict markers")
	}
}

// TestRepoTabPatchApplyPickLandsInOwningTab chooses Apply Patch… in tab A,
// holds the picker worker, and switches to tab B before letting it finish:
// the dialog must open in tab A's state — visible when the user switches
// back — and never in the tab the completion found on screen.
func TestRepoTabPatchApplyPickLandsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "post-patch-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "post-patch-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	patch := makeChangePatch(t, repoA, "a.txt", "one\ntwo\n")
	patchPath := writeTestPatchFile(t, "tab-a.patch", patch)

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	rig := installMenuBar(h)
	h.ui.Frame()

	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	h.drain()
	h.ui.Frame()

	stubPatchPicker(t, func() (string, error) { return patchPath, nil })
	h.queue.PauseWorkers()
	clickMenuItem(t, rig, menuIDApplyPatch)
	w := h.queue.WaitWorker(t) // the picker and file-read worker
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if patchDialogOpen(h) {
		t.Fatal("the Apply Patch dialog opened in tab B — the patch belongs to tab A")
	}
	if patchApplyUI(h.app).open {
		t.Fatal("tab B's patch apply state opened for tab A's patch")
	}

	h.app.switchTab(0)
	h.drain()
	if !patchApplyUI(h.app).open {
		t.Fatal("tab A's Apply Patch dialog never opened: the pick finishing after the switch did not land in the tab it started in")
	}
	if !patchDialogOpen(h) {
		t.Fatalf("the Apply Patch dialog of tab A is not on screen after switching back; texts=%q", h.ui.Texts())
	}
	if err := sessB.ActionErr(); err != nil {
		t.Fatalf("tab B action error = %v, want none", err)
	}
	if err := sessA.ActionErr(); err != nil {
		t.Fatalf("tab A action error = %v, want none", err)
	}
}

// TestRepoTabRepoSettingsSaveLandsInOwningTab saves the repository identity
// of tab A through the real dialog, holds the write worker, and switches to
// tab B before it finishes: the completion must close tab A's dialog and
// publish there, never drop onto or off the tab on screen — in the tab the
// completion does not own the dialog stays open forever.
func TestRepoTabRepoSettingsSaveLandsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "post-rps-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "post-rps-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	h.drain()

	openRepoSettingsThroughMenu(t, h)
	h.drain() // the identity read of the dialog
	typeInRepoSettingsField(t, h, "Repository user name", "Tab A Author")

	h.queue.PauseWorkers()
	if err := h.ui.Click("Save Repository Settings"); err != nil {
		t.Fatalf("click Save Repository Settings: %v\ntexts=%q", err, h.ui.Texts())
	}
	w := h.queue.WaitWorker(t) // the identity write worker
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatal("tab B's repository settings state opened for tab A's save")
	}
	h.app.switchTab(0)
	h.drain()
	st := repoSettingsUI(h.app)
	if st.open {
		t.Fatal("tab A's Repository Settings dialog never closed: the save completion landed in the tab on screen instead of the one it started in")
	}
	if st.saveErr != "" {
		t.Fatalf("tab A save error = %q, want a successful save", st.saveErr)
	}
	if got := strings.TrimSpace(repoA.Git("config", "--local", "--get", "user.name")); got != "Tab A Author" {
		t.Fatalf("repository A user.name = %q, want the typed identity", got)
	}
	if err := sessB.ActionErr(); err != nil {
		t.Fatalf("tab B action error = %v, want none", err)
	}
	if err := sessA.ActionErr(); err != nil {
		t.Fatalf("tab A action error = %v, want none", err)
	}
}

// TestRepoTabWorktreeFolderPickLandsInOwningTab clicks Choose… inside tab A's
// New Worktree dialog, holds the folder-picker worker, and switches to tab B
// before letting it finish: the chosen parent must update tab A's New Worktree
// state and never mutate tab B's.
func TestRepoTabWorktreeFolderPickLandsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "post-wtpick-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "post-wtpick-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	picked := filepath.Join(t.TempDir(), "picked-parent")

	stubPickCloneFolder(t, func() (string, error) { return picked, nil })

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	rig := installMenuBar(h)
	h.ui.Frame()

	h.app.addTab()
	h.app.switchTab(1)
	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	h.drain()

	openNewWorktreeFromMenu(t, h, rig)
	h.ui.Type("feat")
	h.ui.Frame()
	before := worktreeNewUI(h.app).folder

	h.queue.PauseWorkers()
	if err := h.ui.Click("Choose…"); err != nil {
		t.Fatalf("click Choose…: %v\ntexts=%q", err, h.ui.Texts())
	}
	w := h.queue.WaitWorker(t)
	h.app.switchTab(1)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()

	if gotB := worktreeNewUI(h.app).folder; gotB != "" {
		t.Fatalf("tab B worktree folder = %q, want empty: tab A's folder pick leaked into tab B", gotB)
	}

	h.app.switchTab(0)
	h.drain()
	want := filepath.Join(picked, filepath.Base(before))
	if gotA := worktreeNewUI(h.app).folder; gotA != want {
		t.Fatalf("tab A worktree folder = %q, want %q", gotA, want)
	}
}

// TestRepoTabRemoteEditDiscardCleansGlobalEntryAfterTabClose pins the
// window-level cleanup of global remoteEditState: discarding an unchanged
// remote copy deletes its directory in the background worker, and even if
// the initiating tab closes before completion arrives, the global entry must
// still be removed instead of staying stuck with discarding=true.
func TestRepoTabRemoteEditDiscardCleansGlobalEntryAfterTabClose(t *testing.T) {
	sshRepo, srv := loopbackSSHRepo(t)
	localRepo := newGitRepo(t, "post-remedit-local")
	localRepo.CommitFile("b.txt", "one\n", "commit b1")

	h, _, _ := openRemoteEditHarness(t, sshRepo, srv)
	savedSSH, err := h.store.Add(sshRepo)
	if err != nil {
		t.Fatalf("add ssh repo: %v", err)
	}
	h.openRepo(savedSSH)
	h.drain()
	key := remoteEditKeyFor(h.app.session.Meta(), "a.txt")

	rig := installMenuBar(h)
	h.ui.Frame()
	clickMenuItem(t, rig, menuIDNewTab)
	h.drain()
	h.openRepo(localRepo.StoreRepo())
	h.drain()

	// Return to the SSH tab, download a.txt for editing, then start discarding it.
	h.app.switchTab(0)
	h.drain()
	chooseRemoteEditItem(t, h, "a.txt", "Open for Editing")
	h.drain()
	if entry := remoteEditUI(h.app).entries[key]; entry == nil || !entry.hasCopy {
		t.Fatal("fixture: remote edit entry was not created")
	}

	h.queue.PauseWorkers()
	chooseRemoteEditItem(t, h, "a.txt", "Discard Local Copy")
	w := h.queue.WaitWorker(t)

	// Switch to tab 1 and close the SSH tab before the discard worker finishes.
	h.app.switchTab(1)
	h.ui.Frame()
	h.app.closeTabAt(0)
	// Closing the last tab on the server spawns the stop of its shared
	// connection, held by the pause like the discard.
	stop := h.queue.WaitWorker(t)
	h.ui.Frame()

	h.queue.ReleaseWorker(w)
	h.queue.ReleaseWorker(stop)
	h.queue.ResumeWorkers()
	h.drain()

	if entry := remoteEditUI(h.app).entries[key]; entry != nil {
		t.Fatalf("global remoteEditState kept stale entry %+v after discarding and closing the tab", entry)
	}
}
