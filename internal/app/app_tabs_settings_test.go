package app

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// TestRepoTabInTabSkipsClosedTab pins inTab's drop: a live background tab
// runs fn with its own session swapped in and reports true, while a tab the
// user closed runs nothing and reports false.
func TestRepoTabInTabSkipsClosedTab(t *testing.T) {
	h := newTestApp(t)
	tabA := h.app.tabs[0]
	h.app.addTab()
	h.app.addTab()
	tabB, tabC := h.app.tabs[1], h.app.tabs[2]
	h.app.switchTab(1)

	var got *repoSession
	if !h.app.inTab(tabC, func() { got = h.app.session }) {
		t.Fatal("inTab reported false for a live background tab")
	}
	if got != tabC.session {
		t.Fatalf("inTab ran fn with session %p, want tab C's %p", got, tabC.session)
	}
	if h.app.session != tabB.session {
		t.Fatal("inTab lost the active tab's session afterwards")
	}

	h.app.closeTabAt(2)
	ran := false
	if h.app.inTab(tabC, func() { ran = true }) {
		t.Fatal("inTab reported true for a closed tab")
	}
	if ran {
		t.Fatal("inTab ran fn for a closed tab")
	}

	got = nil
	if !h.app.inTab(tabA, func() { got = h.app.session }) || got != tabA.session {
		t.Fatalf("inTab(tab A) ran with %p, want tab A's %p", got, tabA.session)
	}
}

// TestRepoTabCurrentTabInsideRunInTab pins currentTab's binding: outside a
// swap it is the active tab, inside runInTab it is the swapped-in tab even
// though activeTab still names another one.
func TestRepoTabCurrentTabInsideRunInTab(t *testing.T) {
	h := newTestApp(t)
	tabA := h.app.tabs[0]
	h.app.addTab()
	tabB := h.app.tabs[1]
	h.app.switchTab(1)

	if got := h.app.currentTab(); got != tabB {
		t.Fatalf("currentTab() = %p outside a swap, want the active tab B %p", got, tabB)
	}
	var inside *repoTab
	h.app.runInTab(tabA, func() { inside = h.app.currentTab() })
	if inside != tabA {
		t.Fatalf("currentTab() inside runInTab(tab A) = %p, want tab A %p (active tab B is %p)", inside, tabA, tabB)
	}
	if got := h.app.currentTab(); got != tabB {
		t.Fatalf("currentTab() after the swap = %p, want tab B %p", got, tabB)
	}

	var visited []*repoSession
	h.app.forEachSession(func(s *repoSession) { visited = append(visited, s) })
	if len(visited) != 2 || visited[0] != tabA.session || visited[1] != tabB.session {
		t.Fatalf("forEachSession visited %v, want both tabs' sessions [%p %p]", visited, tabA.session, tabB.session)
	}
}

// tabRepoRig is two tabs, each with its own repository open, whose
// executors are built as production builds them and counted per repository:
// builds[id] is how often openRepoFn made an executor for the repository,
// cmds[id] records every git invocation that executor ran.
type tabRepoRig struct {
	h      *testHarness
	tabA   *repoTab
	tabB   *repoTab
	idA    string
	idB    string
	mu     sync.Mutex
	builds map[string]int
	cmds   map[string]*commandRecorder
}

// newTabRepoRig opens repoA in tab A and repoB in tab B, leaving tab A
// active and tab B in the background.
func newTabRepoRig(t *testing.T, h *testHarness, repoA, repoB *gitRepoFixture) *tabRepoRig {
	t.Helper()
	rig := &tabRepoRig{h: h, builds: map[string]int{}, cmds: map[string]*commandRecorder{}}
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		rig.mu.Lock()
		rig.builds[meta.ID]++
		rec := rig.cmds[meta.ID]
		if rec == nil {
			rec = &commandRecorder{}
			rig.cmds[meta.ID] = rec
		}
		rig.mu.Unlock()
		repo := git.New(meta.ExecutorFor(h.app.store.Settings()))
		repo.Exec = wrapRecordingExecutor(repo.Exec, rec)
		return repo
	}
	rig.idA = h.openRepo(repoA.StoreRepo()).ID
	h.drain()
	h.app.addTab()
	h.app.switchTab(1)
	rig.idB = h.openRepo(repoB.StoreRepo()).ID
	h.drain()
	rig.tabA, rig.tabB = h.app.tabs[0], h.app.tabs[1]
	h.app.switchTab(0)
	h.drain()
	if got := rig.buildsOf(rig.idA); got != 1 {
		t.Fatalf("opening tab A built %d executors, want 1", got)
	}
	if got := rig.buildsOf(rig.idB); got != 1 {
		t.Fatalf("opening tab B built %d executors, want 1", got)
	}
	return rig
}

func (r *tabRepoRig) buildsOf(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.builds[id]
}

// countOf counts the invocations of the repository's executors match accepts.
func (r *tabRepoRig) countOf(id string, match func([]string) bool) int {
	r.mu.Lock()
	rec := r.cmds[id]
	r.mu.Unlock()
	if rec == nil {
		return 0
	}
	return rec.countInvocations(match)
}

// assertEveryTabRebuilt checks that each tab's repository got exactly one
// new executor and that the background tab reloaded on it.
func (r *tabRepoRig) assertEveryTabRebuilt(t *testing.T, statusB int) {
	t.Helper()
	if got := r.buildsOf(r.idA); got != 2 {
		t.Errorf("tab A's executor built %d times in total, want 2 (open + one rebuild)", got)
	}
	if got := r.buildsOf(r.idB); got != 2 {
		t.Errorf("background tab B's executor built %d times in total, want 2 (open + one rebuild)", got)
	}
	isStatus := func(args []string) bool { return gitSubcommandIs(args, "status") }
	if got := r.countOf(r.idB, isStatus); got <= statusB {
		t.Errorf("background tab B ran %d git status after the save, want a reload beyond the %d before", got, statusB)
	}
}

// TestRepoTabGitSettingsSaveRebuildsEveryTab saves the Git settings from the
// Settings window while tab A is active: both tabs' repositories get a new
// executor, and the background tab reloads on its new one.
func TestRepoTabGitSettingsSaveRebuildsEveryTab(t *testing.T) {
	repoA := newGitRepo(t, "gitset-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "gitset-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	h := newTestApp(t)
	rig := newTabRepoRig(t, h, repoA, repoB)

	tt := openCommitGitSettingsTester(t, h)
	clickSettingsTab(t, tt, "Git")
	drainSettings(t, h, tt)
	if err := tt.Click("Enable verbose Git output"); err != nil {
		t.Fatalf("check verbose master: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("GIT_TRACE"); err != nil {
		t.Fatalf("check GIT_TRACE: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	statusB := rig.countOf(rig.idB, func(args []string) bool { return gitSubcommandIs(args, "status") })
	if err := tt.Click("Save Git Settings"); err != nil {
		t.Fatalf("click Save Git Settings: %v; texts=%q", err, tt.Texts())
	}
	drainSettings(t, h, tt)
	if errText := commitGitState(h.app).saveErr; errText != "" {
		t.Fatalf("unexpected save error: %s", errText)
	}
	if !h.store.Settings().TraceGit {
		t.Fatal("the GIT_TRACE switch did not persist")
	}
	rig.assertEveryTabRebuilt(t, statusB)
}

// TestRepoTabSSHKeySaveRebuildsEveryTab checks a key's Use box on the SSH
// Keys page while tab A is active: both tabs' repositories get a new
// executor carrying the key, the background tab reloading on its new one.
func TestRepoTabSSHKeySaveRebuildsEveryTab(t *testing.T) {
	home := isolateSSHKeysTest(t)
	key := makeSSHKeyPair(t, filepath.Join(home, ".ssh"), "id_ed25519")
	repoA := newGitRepo(t, "sshkey-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "sshkey-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	h := newTestApp(t)
	rig := newTabRepoRig(t, h, repoA, repoB)

	tt := openSSHKeysPage(t, h)
	statusB := rig.countOf(rig.idB, func(args []string) bool { return gitSubcommandIs(args, "status") })
	if err := tt.Click("Use id_ed25519"); err != nil {
		t.Fatalf("check Use id_ed25519: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	h.drain()
	if keys := h.store.Settings().SSHKeys; len(keys) != 1 || keys[0] != key.Path {
		t.Fatalf("active keys = %q, want exactly %q", keys, key.Path)
	}
	rig.assertEveryTabRebuilt(t, statusB)
}

// TestRepoTabDiffPrefsReachEveryTab clicks Ignore Whitespace in tab A while
// tab B has a History commit diff open in the background: the store is
// written once, both sessions read the new choice, tab B does not re-read
// while hidden, and switching to it re-reads its open diff once with the
// new option. The History detail only loads a diff on a selection, so the
// re-read on showing is the diff panel's own.
func TestRepoTabDiffPrefsReachEveryTab(t *testing.T) {
	fixture := func(name string) *gitRepoFixture {
		repo := newGitRepo(t, name)
		writeWhitespaceFixture(repo, "code.go", "var x = 1", "var y = 1")
		repo.Git("add", "code.go")
		repo.Git("commit", "-m", "base")
		writeWhitespaceFixture(repo, "code.go", "var x  =  1", "var y = 2")
		return repo
	}
	repoB := fixture("prefs-b")
	repoB.Git("commit", "-qam", "ws and real change")
	headB := strings.TrimSpace(repoB.Git("rev-parse", "HEAD"))
	h := newTestApp(t)
	rig := newTabRepoRig(t, h, fixture("prefs-a"), repoB)
	isIgnoreDiff := func(args []string) bool { return hasArg(args, "-w") && !gitSubcommandIs(args, "hash-object") }

	h.app.switchTab(1)
	h.drain()
	mustClick(t, h, "History")
	h.drain()
	clickCommitRow(t, h, headB, "ws and real change")
	h.drain()
	if !slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "var x  =  1") {
		t.Fatalf("tab B's diff misses the whitespace-only insertion before the toggle: %q", diffAccessLines(h.ui, ui.RoleInsertion))
	}
	h.app.switchTab(0)
	h.drain()
	mustClick(t, h, "Unstaged code.go")
	h.drain()

	rev := h.store.SettingsRev()
	mustClick(t, h, "Ignore Whitespace")
	h.drain()
	if got := h.store.SettingsRev() - rev; got != 1 {
		t.Errorf("the toggle wrote the settings %d times, want once", got)
	}
	if !h.store.Settings().IgnoreSpace {
		t.Fatal("the store does not hold the new choice")
	}
	if !rig.tabA.session.IgnoreSpace() || !rig.tabB.session.IgnoreSpace() {
		t.Fatalf("sessions read ignore-whitespace A=%v B=%v, want both true",
			rig.tabA.session.IgnoreSpace(), rig.tabB.session.IgnoreSpace())
	}
	if got := rig.countOf(rig.idA, isIgnoreDiff); got != 1 {
		t.Errorf("tab A re-read its diff with -w %d times, want once", got)
	}
	if got := rig.countOf(rig.idB, isIgnoreDiff); got != 0 {
		t.Fatalf("hidden tab B re-read its diff with -w %d times, want none until it shows", got)
	}

	h.app.switchTab(1)
	h.drain()
	h.drain()
	if got := rig.countOf(rig.idB, isIgnoreDiff); got != 1 {
		t.Fatalf("tab B re-read its open diff with -w %d times after switching to it, want once", got)
	}
	if slices.Contains(diffAccessLines(h.ui, ui.RoleInsertion), "var x  =  1") {
		t.Fatalf("tab B still shows the whitespace-only insertion: %q", diffAccessLines(h.ui, ui.RoleInsertion))
	}
}

// TestRepoTabDateOrderReachesEveryTab chooses By date in Settings → General
// while tab A is active: both sessions sort by date, and each one walks its
// history again with --date-order at once.
func TestRepoTabDateOrderReachesEveryTab(t *testing.T) {
	repoA := newGitRepo(t, "order-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "order-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")
	h := newTestApp(t)
	rig := newTabRepoRig(t, h, repoA, repoB)
	isDateLog := func(args []string) bool { return gitSubcommandIs(args, "log") && hasArg(args, "--date-order") }
	if rig.countOf(rig.idA, isDateLog)+rig.countOf(rig.idB, isDateLog) != 0 {
		t.Fatal("a history walk ran in date order before the choice")
	}

	tt := openSettingsTester(t, h)
	if err := tt.Click("Commit Order By date"); err != nil {
		t.Fatalf("click Commit Order By date: %v", err)
	}
	tt.Frame()
	h.drain()
	if !h.store.Settings().DateOrder {
		t.Fatal("DateOrder not persisted after choosing By date")
	}
	if !rig.tabA.session.DateOrder() || !rig.tabB.session.DateOrder() {
		t.Fatalf("sessions read date order A=%v B=%v, want both true",
			rig.tabA.session.DateOrder(), rig.tabB.session.DateOrder())
	}
	if got := rig.countOf(rig.idA, isDateLog); got == 0 {
		t.Error("tab A never walked its history with --date-order")
	}
	if got := rig.countOf(rig.idB, isDateLog); got == 0 {
		t.Error("background tab B never walked its history with --date-order")
	}
}
