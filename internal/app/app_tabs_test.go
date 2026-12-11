package app

import (
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/session"
)

// appGlobalFields is the allow-list of application-wide state fields of
// app: everything the window, the store, the sessions' shared services and
// the test hooks need exactly once, however many repository tabs exist.
// app embeds repoUIState for the per-tab half of its state; a field added
// to app must land here deliberately, so an unlisted field fails the
// classification test below with the list it belongs to.
var appGlobalFields = map[string]bool{
	"activeTab":            true,
	"activity":             true,
	"activityOpen":         true,
	"activityWin":          true,
	"appFeatures":          true,
	"applyAppearanceFn":    true,
	"darkKnown":            true,
	"dialogOpen":           true,
	"dockMenuRev":          true,
	"dockMenuSink":         true,
	"githubHostURL":        true,
	"githubToken":          true,
	"githubTokenGen":       true,
	"lastDark":             true,
	"menubar":              true,
	"menubarAppFn":         true,
	"menubarEnabled":       true,
	"menubarRecentRepos":   true,
	"menubarReposRev":      true,
	"menubarRev":           true,
	"menubarSink":          true,
	"menuSetEnabledFn":     true,
	"openActivityWindowFn": true,
	"openRepoFn":           true,
	"openSettingsWindowFn": true,
	"pal":                  true,
	"postFn":               true,
	"secrets":              true,
	"session":              true,
	"settings":             true,
	"settingsOpen":         true,
	"settingsWin":          true,
	"spawnFn":              true,
	"store":                true,
	"tabs":                 true,
	"themeGen":             true,
	"toast":                true,
	"updateFetchFn":        true,
	"updateNowFn":          true,
	"win":                  true,
}

// repoUIStateFields is the allow-list of the per-repository-tab fields of
// repoUIState: navigation, scrolling, sidebar folding, the three page
// states and the per-tab feature-state map. A field added to repoUIState
// must be listed here deliberately, so moving one back onto app fails the
// classification test either way round.
var repoUIStateFields = map[string]bool{
	"branchesCollapsed": true,
	"changesView":       true,
	"featureStates":     true,
	"forward":           true,
	"history":           true,
	"historyView":       true,
	"navScroll":         true,
	"pageScroll":        true,
	"refsView":          true,
	"remotesCollapsed":  true,
	"route":             true,
	"scrolled":          true,
	"selectedRepoID":    true,
	"tagsCollapsed":     true,
	"underTop":          true,
}

// TestAppFieldClassification walks the fields of app by reflection: every
// field must either be the embedded repoUIState — itself classified field
// by field — or be named in appGlobalFields. A new field not classified in
// either list fails here, because an application-wide field inside
// repoUIState would be switched away with its tab, and a per-tab field on
// app would leak across every tab switch.
func TestAppFieldClassification(t *testing.T) {
	appType := reflect.TypeFor[app]()
	directFields := make(map[string]bool, appType.NumField())
	var unclassified []string
	embedded := 0
	for i := range appType.NumField() {
		f := appType.Field(i)
		if f.Anonymous && f.Type == reflect.TypeFor[repoUIState]() {
			embedded++
			continue
		}
		directFields[f.Name] = true
		if !appGlobalFields[f.Name] {
			unclassified = append(unclassified, f.Name)
		}
	}
	sort.Strings(unclassified)
	if embedded != 1 {
		t.Errorf("app embeds repoUIState %d times, want exactly 1", embedded)
	}
	if len(unclassified) > 0 {
		t.Errorf("app fields not classified as application-wide: %v; "+
			"either add the name to appGlobalFields when the state is shared by all tabs, "+
			"or move the field into repoUIState and repoUIStateFields when it belongs to one tab",
			unclassified)
	}
	// Every application-wide name must still exist directly on app: a rename
	// or move into repoUIState would otherwise stay hidden behind Go's
	// promoted-field lookup in FieldByName.
	var stale []string
	for name := range appGlobalFields {
		if !directFields[name] {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("appGlobalFields names no direct app field: %v; keep the list in sync with the struct", stale)
	}
	var overlap []string
	for name := range appGlobalFields {
		if repoUIStateFields[name] {
			overlap = append(overlap, name)
		}
	}
	sort.Strings(overlap)
	if len(overlap) > 0 {
		t.Errorf("fields listed in both appGlobalFields and repoUIStateFields: %v", overlap)
	}

	repoType := reflect.TypeFor[repoUIState]()
	var repoUnclassified []string
	for i := range repoType.NumField() {
		name := repoType.Field(i).Name
		if !repoUIStateFields[name] {
			repoUnclassified = append(repoUnclassified, name)
		}
	}
	sort.Strings(repoUnclassified)
	if len(repoUnclassified) > 0 {
		t.Errorf("repoUIState fields not classified as per-tab: %v; "+
			"add the name to repoUIStateFields when the state belongs to one tab, "+
			"or move the field onto app and appGlobalFields when all tabs share it",
			repoUnclassified)
	}
	var repoStale []string
	for name := range repoUIStateFields {
		if _, ok := repoType.FieldByName(name); !ok {
			repoStale = append(repoStale, name)
		}
	}
	sort.Strings(repoStale)
	if len(repoStale) > 0 {
		t.Errorf("repoUIStateFields names no repoUIState field: %v; keep the list in sync with the struct", repoStale)
	}
}

// TestAppFeatureStateSameAppSameType checks that one app asking for one
// application-wide type twice gets the same pointer back and the
// constructor runs exactly once — the per-type memoization featureState
// gives per-tab states, at application scope.
func TestAppFeatureStateSameAppSameType(t *testing.T) {
	a := &app{}
	calls := 0
	newState := func() *featureStateTestAlpha {
		calls++
		return &featureStateTestAlpha{n: calls}
	}
	first := appFeatureState(a, newState)
	second := appFeatureState(a, newState)
	if first != second {
		t.Fatal("two appFeatureState calls for the same app and type returned different pointers")
	}
	if calls != 1 {
		t.Fatalf("constructor ran %d times, want exactly 1", calls)
	}
}

// TestAppFeatureStateSeparateApps checks that two apps each get their own
// application-wide state of one type, so writing through one app's pointer
// never reaches the other.
func TestAppFeatureStateSeparateApps(t *testing.T) {
	a := &app{}
	b := &app{}
	newState := func() *featureStateTestAlpha { return &featureStateTestAlpha{} }
	sa := appFeatureState(a, newState)
	sb := appFeatureState(b, newState)
	if sa == sb {
		t.Fatal("two apps share one application-wide state pointer")
	}
	sa.n = 42
	if sb.n != 0 {
		t.Fatalf("writing one app's state leaked into the other: got %d, want 0", sb.n)
	}
}

// TestFeatureStateSeesAppFeatureState pins the lookup precedence between
// application-wide and per-tab feature states: a type registered through
// appFeatureState always resolves to that shared instance from featureState
// — even when featureState ran first and created an earlier per-tab entry —
// while a state created through featureState never writes into appFeatures
// and a purely per-tab type remains memoized per tab.
func TestFeatureStateSeesAppFeatureState(t *testing.T) {
	a := &app{}
	global := appFeatureState(a, func() *featureStateTestAlpha { return &featureStateTestAlpha{n: 9} })
	ctorCalls := 0
	got := featureState(a, func() *featureStateTestAlpha {
		ctorCalls++
		return &featureStateTestAlpha{}
	})
	if got != global {
		t.Fatal("featureState did not resolve the application-wide state of the same type")
	}
	if ctorCalls != 0 {
		t.Fatalf("featureState called constructor %d times when appFeatures already held the type, want 0", ctorCalls)
	}

	b := &app{}
	before := featureState(b, func() *featureStateTestBeta { return &featureStateTestBeta{s: "tab"} })
	globalB := appFeatureState(b, func() *featureStateTestBeta { return &featureStateTestBeta{s: "app"} })
	if globalB == before {
		t.Fatal("appFeatureState returned the per-tab state: featureState must not populate appFeatures")
	}
	if after := featureState(b, func() *featureStateTestBeta { return &featureStateTestBeta{} }); after != globalB {
		t.Fatal("featureState kept returning a stale per-tab copy after appFeatureState registered the type")
	}

	// A purely per-tab type never registered via appFeatureState stays
	// memoized in the per-tab map across repeated lookups.
	c := &app{}
	perTab := featureState(c, func() *featureStateTestAlpha { return &featureStateTestAlpha{n: 3} })
	if again := featureState(c, func() *featureStateTestAlpha { return &featureStateTestAlpha{} }); again != perTab {
		t.Fatal("featureState lost a per-tab state it created itself")
	}
}

// tabUIMismatch compares two copies of one tab's interface state on the
// user-visible facts a switch must preserve, returning the first
// difference it finds or "". Whole-struct comparison is impossible —
// reflect.DeepEqual treats the diff panel's non-nil hook functions as
// never equal — and unnecessary, since the state moves as one struct
// value: what the check must pin is that the switch swaps exactly this
// value, so every carried field is inspected here. Scroll positions compare
// on X and Y alone: the handle and glide are frame plumbing a render
// legitimately rewrites.
func tabUIMismatch(got, want repoUIState) string {
	if got.route != want.route {
		return "route"
	}
	if got.selectedRepoID != want.selectedRepoID || got.scrolled != want.scrolled {
		return "navigation identity"
	}
	if !slices.Equal(got.history, want.history) || !slices.Equal(got.forward, want.forward) {
		return "navigation stacks"
	}
	if got.navScroll.X != want.navScroll.X || got.navScroll.Y != want.navScroll.Y ||
		got.pageScroll.X != want.pageScroll.X || got.pageScroll.Y != want.pageScroll.Y {
		return "scroll positions"
	}
	if got.underTop != want.underTop || got.branchesCollapsed != want.branchesCollapsed ||
		got.remotesCollapsed != want.remotesCollapsed || got.tagsCollapsed != want.tagsCollapsed {
		return "sidebar folding"
	}
	if len(got.featureStates) != len(want.featureStates) {
		return "feature state count"
	}
	for key, ptr := range want.featureStates {
		if got.featureStates[key] != ptr {
			return "feature state identity"
		}
	}
	gv, wv := got.historyView, want.historyView
	if gv.sel != wv.sel || gv.commit.Hash != wv.commit.Hash || gv.detailLoading != wv.detailLoading ||
		gv.detailErr != wv.detailErr || gv.fileSel != wv.fileSel {
		return "history selection"
	}
	if len(gv.files) != len(wv.files) {
		return "history files"
	}
	for i := range gv.files {
		if gv.files[i].Path != wv.files[i].Path {
			return "history files"
		}
	}
	if got.changesView.message != want.changesView.message {
		return "commit draft"
	}
	if got.refsView.repoGen != want.refsView.repoGen || got.refsView.newOpen != want.refsView.newOpen {
		return "refs state"
	}
	return ""
}

// uiStateIsZero reports whether the interface state is the untouched zero
// value — the invariant of the active tab's own copy inside its repoTab.
func uiStateIsZero(st repoUIState) bool {
	return st.route == route{} && st.selectedRepoID == "" && len(st.history) == 0 &&
		len(st.forward) == 0 && len(st.featureStates) == 0 && st.historyView.sel == "" &&
		st.navScroll.X == 0 && st.navScroll.Y == 0 && st.pageScroll.X == 0 && st.pageScroll.Y == 0 &&
		!st.underTop && !st.branchesCollapsed && !st.remotesCollapsed && !st.tagsCollapsed &&
		st.changesView.message == ""
}

// TestRepoTabSwitchPreservesPerTabState opens a repository in each of two
// tabs, shapes the first tab's interface state, and checks that switching
// away and back restores it exactly while the second tab keeps its own:
// the whole repoUIState value moves with the tab, feature states included.
func TestRepoTabSwitchPreservesPerTabState(t *testing.T) {
	repoA := newGitRepo(t, "tab-a")
	headA := repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "tab-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	sessA := h.app.session
	openHistoryPage(t, h, repoA.StoreRepo())
	clickCommitRow(t, h, headA, "commit a1")
	h.ui.Frame()
	h.drain()

	h.app.navScroll.Y = 42
	h.app.pageScroll.Y = 17
	h.app.underTop = true
	h.app.branchesCollapsed = true
	h.app.remotesCollapsed = true
	h.app.tagsCollapsed = true
	perTabA := h.app.stashUI()
	perTabA.collapsed = true
	stateA := h.app.repoUIState
	if len(stateA.featureStates) == 0 {
		t.Fatal("fixture: tab A has no per-tab feature states to carry")
	}

	h.app.addTab()
	if len(h.app.tabs) != 2 {
		t.Fatalf("tabs after addTab = %d, want 2", len(h.app.tabs))
	}
	if h.app.activeTab != 0 || h.app.session != sessA {
		t.Fatal("addTab must not switch away from the active tab")
	}
	h.app.switchTab(1)
	if h.app.activeTab != 1 {
		t.Fatalf("activeTab after switchTab(1) = %d, want 1", h.app.activeTab)
	}
	sessB := h.app.session
	if sessB == sessA {
		t.Fatal("switchTab did not change the session")
	}
	// The fresh tab must show nothing of the one switched away from — and
	// this must be read before any frame: the scroll container clamps
	// positions back into bounds while rendering, erasing the evidence of a
	// scroll position leaked across the switch.
	if got := h.app.historyView.sel; got != "" {
		t.Fatalf("tab B inherits tab A's selected commit %q, want none", got)
	}
	if h.app.branchesCollapsed || h.app.remotesCollapsed || h.app.tagsCollapsed {
		t.Fatal("tab B inherits tab A's sidebar folding")
	}
	if h.app.navScroll.Y != 0 || h.app.pageScroll.Y != 0 || h.app.underTop {
		t.Fatal("tab B inherits tab A's scrolling")
	}
	if h.app.route.page != pageChanges {
		t.Fatalf("tab B page = %v, want the fresh Local Changes", h.app.route.page)
	}
	h.ui.Frame()
	h.openRepo(repoB.StoreRepo())
	h.drain()

	stateAStored := h.app.tabs[0].ui
	if diff := tabUIMismatch(stateAStored, stateA); diff != "" {
		t.Fatalf("tab A's stored interface state changed by the switch away: %s", diff)
	}

	h.app.switchTab(0)
	if h.app.session != sessA {
		t.Fatal("switching back did not restore tab A's session")
	}
	if diff := tabUIMismatch(h.app.repoUIState, stateA); diff != "" {
		t.Fatalf("tab A's interface state after switching back differs: %s", diff)
	}
	if !uiStateIsZero(h.app.tabs[0].ui) {
		t.Fatal("the active tab's own copy is not empty: the state must live in the app alone")
	}
	if h.app.historyView.sel != headA {
		t.Fatalf("tab A selected commit = %q, want %q", h.app.historyView.sel, headA)
	}
	if len(h.app.historyView.files) != 1 {
		t.Fatalf("tab A detail files = %d, want the 1 of its selected commit", len(h.app.historyView.files))
	}
	if got := h.app.stashUI(); got != perTabA || !got.collapsed {
		t.Fatal("tab A's per-tab feature state did not survive the round trip")
	}
	if h.app.session.ActionErr() != nil || h.app.session.LoadErr() != nil {
		t.Fatalf("tab A session errored across the switch: action %v load %v", h.app.session.ActionErr(), h.app.session.LoadErr())
	}
	h.ui.Frame()
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("tab A renders after switching back: %v", err)
	}
}

// TestRepoTabGlobalFeatureStateSharedAcrossTabs checks the split's other
// half: application-wide feature states are one instance every tab sees,
// while per-tab feature states stay apart.
func TestRepoTabGlobalFeatureStateSharedAcrossTabs(t *testing.T) {
	repoA := newGitRepo(t, "tab-glob-a")
	repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "tab-glob-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	openChangesHarness := func() { h.openRepo(repoA.StoreRepo()); h.drain() }
	openChangesHarness()
	sessA := h.app.session
	shared := h.app.quickLaunchUI()
	shared.keyActiveID = "written-in-tab-a"
	perTabA := h.app.stashUI()

	h.app.addTab()
	h.app.switchTab(1)
	if h.app.session == sessA {
		t.Fatal("fixture: switching did not change the session")
	}
	h.openRepo(repoB.StoreRepo())
	h.drain()

	sharedFromB := h.app.quickLaunchUI()
	if sharedFromB != shared {
		t.Fatal("the Quick Launch state is not shared across tabs")
	}
	if sharedFromB.keyActiveID != "written-in-tab-a" {
		t.Fatalf("a write through tab A's Quick Launch state is invisible in tab B: %q", sharedFromB.keyActiveID)
	}
	if got := h.app.stashUI(); got == perTabA {
		t.Fatal("tab B shares tab A's per-tab stash state: per-tab states must not cross tabs")
	}
}

// TestRepoTabBackgroundWriteLandsInOwningTab runs a commit in tab A, holds
// its worker, switches to tab B, and releases: the completion must mutate
// tab A's interface state — clearing the draft the commit consumed — while
// tab B's draft, session and history view stay untouched, and the activity
// record of the write exists exactly once.
func TestRepoTabBackgroundWriteLandsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "tab-write-a")
	headBeforeA := repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoA.WriteFile("a.txt", "one\ntwo\n")
	repoA.Git("add", "--", "a.txt")
	repoB := newGitRepo(t, "tab-write-b")
	headBeforeB := repoB.CommitFile("b.txt", "one\n", "commit b1")
	repoB.WriteFile("b.txt", "one\ntwo\n")
	repoB.Git("add", "--", "b.txt")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	sessA := h.app.session
	typeCommitMessage(t, h, "tab A commit")

	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	typeCommitMessage(t, h, "tab B draft")

	h.app.switchTab(0)
	if got := h.app.changesView.message; got != "tab A commit" {
		t.Fatalf("tab A draft after switching back = %q, want the captured message", got)
	}
	h.drain() // render tab A again and settle its reads: the Commit click resolves against the live tree
	h.queue.PauseWorkers()
	if err := h.ui.Click("Commit"); err != nil {
		t.Fatalf("click Commit: %v", err)
	}
	w := h.queue.WaitWorker(t)
	if !h.app.session.Busy() {
		t.Fatal("fixture: the commit write never started")
	}
	h.app.switchTab(1)
	// The completion respawns a reload worker: release the write first, then
	// open the gate before consuming the completion so the reload cannot be
	// caught behind a paused queue.
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.queue.RunNext(t) // the write's completion callback
	if got := strings.TrimSpace(repoA.Git("rev-parse", "HEAD")); got == headBeforeA {
		t.Fatal("the commit never landed in repository A")
	}
	if err := sessB.ActionErr(); err != nil {
		t.Fatalf("tab B action error = %v, want none — the write is not its own", err)
	}
	if h.app.historyView.sel != "" || len(h.app.historyView.files) != 0 {
		t.Fatal("tab B's history view changed for tab A's write")
	}
	if got := h.app.changesView.message; got != "tab B draft" {
		t.Fatalf("tab B draft = %q after tab A's write completed, want it untouched", got)
	}
	countCommits := func() int {
		n := 0
		for _, e := range h.app.activity.Entries {
			if e.Label == "Commit" {
				n++
			}
		}
		return n
	}
	if got := countCommits(); got != 1 {
		t.Fatalf("Commit entries in the activity log = %d, want exactly 1", got)
	}

	// A write from a tab created by addTab must record into the same shared
	// activity log (verifying wireSession ran on the added tab). Tab A's
	// commit finished in the background: its toast, naming the repository,
	// covers tab B's Commit button until it expires, which it does not
	// while the pointer rests on it.
	h.drain()
	if !h.ui.HasText("Commit finished in tab-write-a") {
		t.Fatalf("no toast for tab A's background commit; texts=%q", h.ui.Texts())
	}
	h.ui.Move(0, 0)
	h.ui.Advance(5 * time.Second)
	h.ui.Frame()
	if err := h.ui.Click("Commit"); err != nil {
		t.Fatalf("click Commit in tab B: %v", err)
	}
	h.drain()
	if got := strings.TrimSpace(repoB.Git("rev-parse", "HEAD")); got == headBeforeB {
		t.Fatal("the commit never landed in repository B")
	}
	if got := countCommits(); got != 2 {
		t.Fatalf("Commit entries in the activity log after tab B commit = %d, want 2", got)
	}
	if err := sessB.ActionErr(); err != nil {
		t.Fatalf("tab B action error = %v, want a successful commit", err)
	}

	h.app.switchTab(0)
	h.drain()
	if got := h.app.changesView.message; got != "" {
		t.Fatalf("tab A draft = %q after its commit completed, want cleared", got)
	}
	if err := sessA.ActionErr(); err != nil {
		t.Fatalf("tab A action error = %v, want a successful commit", err)
	}
}

// TestRepoTabBackgroundReadLandsInOwningTab starts the commit-detail read
// of tab A's selection, holds its worker, and completes it after switching
// to tab B: the detail belongs to tab A, and tab B's history view is never
// touched by it.
func TestRepoTabBackgroundReadLandsInOwningTab(t *testing.T) {
	repoA := newGitRepo(t, "tab-read-a")
	headA := repoA.CommitFile("a.txt", "one\n", "commit a1")
	repoB := newGitRepo(t, "tab-read-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	openHistoryPage(t, h, repoA.StoreRepo())
	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	h.app.switchTab(0)
	sessA := h.app.session
	h.ui.Frame()

	h.queue.PauseWorkers()
	clickCommitRow(t, h, headA, "commit a1")
	h.ui.Frame()
	w := h.queue.WaitWorker(t) // the commit-detail read
	h.app.switchTab(1)
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.queue.RunNext(t) // the detail read's completion
	h.drain()

	if got := h.app.historyView.sel; got != "" {
		t.Fatalf("tab B history selection = %q, want none — the read belongs to tab A", got)
	}
	if len(h.app.historyView.files) != 0 {
		t.Fatalf("tab B history files = %d, want none", len(h.app.historyView.files))
	}

	h.app.switchTab(0)
	h.drain()
	hv := &h.app.historyView
	if hv.sel != headA {
		t.Fatalf("tab A selection = %q, want %q", hv.sel, headA)
	}
	if hv.detailLoading {
		t.Fatal("tab A detail read never completed")
	}
	if len(hv.files) != 1 || hv.files[0].Path != "a.txt" {
		t.Fatalf("tab A detail files = %+v, want the one a.txt change", hv.files)
	}
	if hv.detailErr != nil {
		t.Fatalf("tab A detail error = %v", hv.detailErr)
	}
	if sessA != h.app.session || sessB == sessA {
		t.Fatal("fixture: sessions confused across the read test")
	}
}

// runInTabCatching is runInTab with the panic reported instead of
// propagated, for the tests of the swap's panic unwinding.
func (a *app) runInTabCatching(tab *repoTab, fn func()) (panicked bool) {
	defer func() {
		panicked = recover() != nil
	}()
	a.runInTab(tab, fn)
	return false
}

// TestRunInTabPanicRestoresActiveTab checks the swap's unwind: a panic
// inside the completion still returns the session and the interface state
// to the active tab, and a runInTab inside another panics instead of
// corrupting the swap.
func TestRunInTabPanicRestoresActiveTab(t *testing.T) {
	repoB := newGitRepo(t, "tab-panic-b")
	repoB.CommitFile("b.txt", "one\n", "commit b1")

	h := newTestApp(t)
	sessA := h.app.session
	h.app.addTab()
	h.app.switchTab(1)
	sessB := h.app.session
	h.openRepo(repoB.StoreRepo())
	h.drain()
	tabA, tabB := h.app.tabs[0], h.app.tabs[1]
	stateBefore := h.app.repoUIState

	if h.app.runInTabCatching(tabB, func() {
		if h.app.session != sessB {
			t.Error("runInTab for the active tab did not run directly")
		}
	}) {
		t.Fatal("runInTab for the active tab panicked")
	}

	var insideSession *session.Session
	panicked := h.app.runInTabCatching(tabA, func() {
		insideSession = h.app.session
		panic("boom")
	})
	if !panicked {
		t.Fatal("the panic inside runInTab did not propagate")
	}
	if insideSession != sessA {
		t.Fatal("runInTab did not activate the owning tab's session inside")
	}
	if h.app.session != sessB {
		t.Fatal("a panic inside runInTab lost the active tab's session")
	}
	if diff := tabUIMismatch(h.app.repoUIState, stateBefore); diff != "" {
		t.Fatalf("a panic inside runInTab lost the active tab's interface state: %s", diff)
	}
	if h.app.activeTab != 1 {
		t.Fatalf("activeTab = %d after the panic, want 1", h.app.activeTab)
	}

	nested := false
	completed := false
	h.app.runInTabCatching(tabA, func() {
		nested = h.app.runInTabCatching(tabA, func() {})
		completed = true
	})
	if !nested {
		t.Fatal("runInTab inside runInTab must panic instead of nesting the swap")
	}
	if !completed {
		t.Fatal("the outer runInTab did not complete after the nested panic was contained")
	}
	if h.app.session != sessB {
		t.Fatal("a nested runInTab lost the active tab's session")
	}
	nestedActive := false
	h.app.runInTabCatching(tabA, func() {
		nestedActive = h.app.runInTabCatching(tabB, func() {})
	})
	if !nestedActive {
		t.Fatal("runInTab for the active tab inside a swap must panic too: inside the swap nothing is active")
	}
	if h.app.session != sessB {
		t.Fatal("a nested active-tab runInTab lost the active tab's session")
	}
}
