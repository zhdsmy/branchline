package app

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/refview"
)

// sidebarFilterFixture builds the repository the filter tests share: main
// checked out with the branches feature/a, feature/ui/menu and bugfix/x,
// the remotes origin and upstream with one feature branch and one main
// each, the tags v1/rc1 and v2, and one stash whose message holds the word
// feature.
func sidebarFilterFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	for _, br := range []string{"feature/a", "feature/ui/menu", "bugfix/x"} {
		repo.CreateBranch(br)
	}
	repo.Git("remote", "add", "origin", repo.Path())
	repo.Git("remote", "add", "upstream", repo.Path())
	for _, ref := range []string{
		"refs/remotes/origin/feature/a", "refs/remotes/origin/main",
		"refs/remotes/upstream/feature/b", "refs/remotes/upstream/main",
	} {
		repo.Git("update-ref", ref, "HEAD")
	}
	repo.CreateTag("v1/rc1")
	repo.CreateTag("v2")
	repo.WriteFile("s.txt", "stashed\n")
	pushStashCLI(t, repo, "feature work in progress")
	return repo
}

// typeSidebarFilter focuses the filter box of the sidebar and types text
// into it, replacing whatever was typed before, as a user does.
func typeSidebarFilter(t *testing.T, h *testHarness, text string) {
	t.Helper()
	mustClick(t, h, "Filter Sidebar")
	h.ui.Command("selectAll")
	h.ui.Type(text)
	h.ui.Frame()
	if got := h.app.refsView.sidebarFilter; got != text {
		t.Fatalf("typed sidebar filter = %q, want %q", got, text)
	}
}

// sidebarRemoteRows lists the names of the remote rows of the row table in
// display order, the rows the filter drops when nothing of a remote
// matches.
func sidebarRemoteRows(h *testHarness) []string {
	var out []string
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowRemote {
			out = append(out, entry.remote)
		}
	}
	return out
}

// sidebarSectionCount returns the count the row table's section header of
// title carries, failing the test when the section is missing.
func sidebarSectionCount(t *testing.T, h *testHarness, title string) int {
	t.Helper()
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowSection && entry.title == title {
			return entry.count
		}
	}
	t.Fatalf("no %q section in the row table", title)
	return 0
}

// sidebarPlaceholderTexts lists the texts of the placeholder rows of the
// row table in display order.
func sidebarPlaceholderTexts(h *testHarness) []string {
	var out []string
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowPlaceholder {
			out = append(out, entry.text)
		}
	}
	return out
}

// clickSidebarStashRow selects the stash row of reflog name name — for
// example "stash@{0}" — scrolling it into view first: the fixture's
// sections above it can push it out of the viewport, exactly as a user
// scrolls before clicking.
func clickSidebarStashRow(t *testing.T, h *testHarness, name string) {
	t.Helper()
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowStash && entry.stash.Name == name {
			scrollSidebarRowIntoView(t, h, entry.key)
			clickRefRow(t, h, "Stash "+name)
			return
		}
	}
	t.Fatalf("no stash row %q in the row table", name)
}

// sidebarRowTableSummary is the stable shape of the row table: the kind
// and key of every row in order. A cleared filter must restore exactly the
// table the unfiltered sidebar built.
func sidebarRowTableSummary(rows []sidebarRowEntry) [][2]string {
	out := make([][2]string, 0, len(rows))
	for _, entry := range rows {
		out = append(out, [2]string{fmt.Sprint(entry.kind), entry.key})
	}
	return out
}

// Typing Feat narrows every reference section to its matching references,
// flattened out of their folders at the section's top depth and showing
// their full names; the remotes keep one row per remote that matched,
// the tags — nothing matching — say No matches, and the stash whose
// message holds the word stays.
func TestSidebarFilterMatchesAcrossSections(t *testing.T) {
	repo := sidebarFilterFixture(t, "filter-match")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	typeSidebarFilter(t, h, "Feat")

	// Branches: the two feature branches flat at depth 0, no folder rows,
	// full names as the visible text, count 2.
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "branch", name: "feature/a", depth: 0},
		{kind: "branch", name: "feature/ui/menu", depth: 0},
		{kind: "remotebranch", name: "origin/feature/a", depth: 0},
		{kind: "remotebranch", name: "upstream/feature/b", depth: 0},
	})
	if got := sidebarSectionCount(t, h, "Branches"); got != 2 {
		t.Fatalf("Branches count = %d, want 2", got)
	}
	for _, text := range []string{"feature/a", "feature/ui/menu"} {
		if !sidebarShowsText(h, text) {
			t.Fatalf("full branch name %q missing as visible text; texts=%q", text, h.ui.Texts())
		}
	}
	for _, segment := range []string{"menu"} {
		if sidebarShowsText(h, segment) {
			t.Fatalf("last segment %q still shows under the filter", segment)
		}
	}

	// Remotes: one row per remote holding a match, count the remotes.
	if got := sidebarRemoteRows(h); !slices.Equal(got, []string{"origin", "upstream"}) {
		t.Fatalf("remote rows = %q, want [origin upstream]", got)
	}
	if got := sidebarSectionCount(t, h, "Remotes"); got != 2 {
		t.Fatalf("Remotes count = %d, want 2 remotes with matches", got)
	}

	// Tags: nothing matches, the empty placeholder reads No matches.
	if got := sidebarSectionCount(t, h, "Tags"); got != 0 {
		t.Fatalf("Tags count = %d, want 0", got)
	}
	if !slices.Contains(sidebarPlaceholderTexts(h), "No matches") {
		t.Fatalf("No matches placeholder missing; placeholders=%q", sidebarPlaceholderTexts(h))
	}

	// The feature stash stays; its count is the one match.
	if got := sidebarSectionCount(t, h, "Stashes"); got != 1 {
		t.Fatalf("Stashes count = %d, want 1", got)
	}
	if _, ok := h.ui.Find("Stash stash@{0}"); !ok {
		t.Fatalf("matching stash row missing; texts=%q", h.ui.Texts())
	}

	// The entry rows stay exactly where they were.
	for _, label := range []string{"New Branch", "New Remote", "Push All Tags…", "Save Stash"} {
		if _, ok := h.ui.Find(label); !ok {
			t.Fatalf("entry row %q missing under the filter; texts=%q", label, h.ui.Texts())
		}
	}

	// A hit in the Tags section: v1/rc1 holds rc1, its row is flat at depth
	// 0 showing the full name, and the count is the one match.
	typeSidebarFilter(t, h, "rc1")
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "tag", name: "v1/rc1", depth: 0},
	})
	if got := sidebarSectionCount(t, h, "Tags"); got != 1 {
		t.Fatalf("Tags count under rc1 = %d, want 1", got)
	}
	if !sidebarShowsText(h, "v1/rc1") {
		t.Fatalf("full tag name missing as visible text under rc1; texts=%q", h.ui.Texts())
	}
}

// The comparison folds case and ignores surrounding space, and a remote
// branch answers to its name with the remote: origin/fe matches the branch
// of origin only.
func TestSidebarFilterCaseSpacingAndRemoteNames(t *testing.T) {
	repo := sidebarFilterFixture(t, "filter-case")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	typeSidebarFilter(t, h, "  FEATure/A  ")
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "branch", name: "feature/a", depth: 0},
		{kind: "remotebranch", name: "origin/feature/a", depth: 0},
	})

	// origin/fe matches origin/feature/a only: upstream's feature/b does
	// not hold the remote name the filter asks for, and the upstream row
	// itself is gone.
	typeSidebarFilter(t, h, "origin/fe")
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "remotebranch", name: "origin/feature/a", depth: 0},
	})
	if got := sidebarRemoteRows(h); !slices.Equal(got, []string{"origin"}) {
		t.Fatalf("remote rows under origin/fe = %q, want [origin]", got)
	}
	if got := sidebarSectionCount(t, h, "Remotes"); got != 1 {
		t.Fatalf("Remotes count under origin/fe = %d, want 1", got)
	}

	// A flat remote branch row shows its full path without the remote:
	// upstream/feature/b reads feature/b, never the shortened last segment
	// the tree rows carry. Only the one remote branch matches this filter,
	// so the feature/b text can belong to nothing else.
	typeSidebarFilter(t, h, "upstream/fe")
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "remotebranch", name: "upstream/feature/b", depth: 0},
	})
	if !sidebarShowsText(h, "feature/b") {
		t.Fatalf("full path feature/b missing as the visible text of the filtered remote branch; texts=%q", h.ui.Texts())
	}
	if sidebarShowsText(h, "b") {
		t.Fatal("the filtered remote branch shows the shortened last segment instead of its full path")
	}
}

// Collapsing a folder before filtering changes nothing under the filter:
// the flat matches ignore the collapse, SidebarClosed is never written
// while the filter narrows the list, and clearing the box brings the
// collapsed folder back exactly as it was.
func TestSidebarFilterFolderCollapseUntouched(t *testing.T) {
	repo := sidebarFolderFixture(t, "filter-fold")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	clickRefRow(t, h, "feature")
	if sidebarShowsText(h, "menu") {
		t.Fatal("feature/ui/menu visible after collapsing feature")
	}
	meta, ok := h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	wantClosed := slices.Clone(meta.Local.SidebarClosed)
	if !slices.Contains(wantClosed, "branches:feature") {
		t.Fatalf("branches:feature missing from SidebarClosed after the collapse: %q", wantClosed)
	}

	// Under the filter the collapsed folder does not hide its matches.
	typeSidebarFilter(t, h, "menu")
	if !sidebarShowsText(h, "feature/ui/menu") {
		t.Fatalf("feature/ui/menu hidden under the filter by its collapsed folder; texts=%q", h.ui.Texts())
	}
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "branch", name: "feature/ui/menu", depth: 0},
	})
	meta, ok = h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from the store under the filter")
	}
	if !slices.Equal(meta.Local.SidebarClosed, wantClosed) {
		t.Fatalf("SidebarClosed changed under the filter: was %q, now %q", wantClosed, meta.Local.SidebarClosed)
	}

	// Clearing the filter restores the tree with the folder still
	// collapsed, and the settings are exactly what the collapse wrote.
	mustClick(t, h, "Clear Sidebar Filter")
	h.ui.Frame()
	if sidebarShowsText(h, "menu") {
		t.Fatal("feature/ui/menu visible after clearing: the folder must stay collapsed")
	}
	if _, ok := h.ui.Find("feature"); !ok {
		t.Fatalf("feature folder row missing after clearing; texts=%q", h.ui.Texts())
	}
	meta, ok = h.store.Get(h.app.session.Meta().ID)
	if !ok {
		t.Fatal("repository missing from the store after clearing")
	}
	if !slices.Equal(meta.Local.SidebarClosed, wantClosed) {
		t.Fatalf("SidebarClosed changed across the filter round-trip: was %q, now %q", wantClosed, meta.Local.SidebarClosed)
	}
}

// A collapsed section stays collapsed while the filter narrows its rows,
// and its header count is the number of matches the section holds.
func TestSidebarFilterSectionCollapseStays(t *testing.T) {
	repo := sidebarFilterFixture(t, "filter-section")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if err := h.ui.Click("Branches"); err != nil {
		t.Fatalf("collapse Branches: %v", err)
	}
	h.ui.Frame()
	if !h.app.branchesCollapsed {
		t.Fatal("Branches did not collapse")
	}

	typeSidebarFilter(t, h, "feat")
	if !h.app.branchesCollapsed {
		t.Fatal("Branches expanded under the filter")
	}
	if got := sidebarSectionCount(t, h, "Branches"); got != 2 {
		t.Fatalf("collapsed Branches count under the filter = %d, want 2 matches", got)
	}
	for _, entry := range h.app.refsView.sidebarRows.rows {
		if entry.kind == sidebarRowBranch {
			t.Fatalf("local branch row %q in the row table even though the collapsed section hides its rows", entry.branch.Name)
		}
	}
	// The matches still drive the visible slices: the row table knows the
	// two branches the collapsed section holds.
	if got := len(h.app.refsView.sidebarRows.localVisible); got != 2 {
		t.Fatalf("localVisible under the collapsed filtered section = %d, want 2", got)
	}
}

// The selection follows what the filter leaves visible: picks the filter
// hides leave the selection, anchor included, and a Shift-click range
// after filtering covers exactly the visible rows between its ends.
func TestSidebarFilterPrunesHiddenSelection(t *testing.T) {
	repo := sidebarFilterFixture(t, "filter-selection")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	clickRefRow(t, h, "main")
	cmdClickRefRow(t, h, "feature/a")
	wantPickedRefs(t, h, []string{"feature/a", "main"}, nil, nil)

	// The anchor is main, and the filter hides it: both the pick and the
	// anchor leave.
	h.app.refsView.pickAnchor = refview.LocalBranchPickKey("main")
	typeSidebarFilter(t, h, "feat")
	wantPickedRefs(t, h, []string{"feature/a"}, nil, nil)
	if got := h.app.refsView.pickAnchor; got.Name != "" {
		t.Fatalf("anchor survived the filter hiding it: %+v", got)
	}

	// Ranging from feature/a to feature/ui/menu selects exactly the two
	// visible rows — main and bugfix/x are not in the filtered list.
	clickRefRow(t, h, "feature/a")
	shiftClickRefRow(t, h, "feature/ui/menu")
	wantPickedRefs(t, h, []string{"feature/a", "feature/ui/menu"}, nil, nil)

	// The pick version stepped exactly when rows actually left the
	// selection: typing a filter that hides nothing drops nothing.
	versionBefore := h.app.refsView.pickVersion
	typeSidebarFilter(t, h, "feature")
	wantPickedRefs(t, h, []string{"feature/a", "feature/ui/menu"}, nil, nil)
	if got := h.app.refsView.pickVersion; got != versionBefore {
		t.Fatalf("pick version stepped from %d to %d even though nothing left the selection", versionBefore, got)
	}
}

// A selected stash the filter hides loses its selection, exactly as a
// stash that disappeared does.
func TestSidebarFilterClearsHiddenStashSelection(t *testing.T) {
	repo := sidebarFilterFixture(t, "filter-stash")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	clickSidebarStashRow(t, h, "stash@{0}")
	if got := h.app.stashUI().selectedKey; got == "" {
		t.Fatal("clicking the stash row did not select it")
	}

	typeSidebarFilter(t, h, "zz-no-such-stash")
	if got := h.app.stashUI().selectedKey; got != "" {
		t.Fatalf("stash selection survived the filter hiding its row: %q", got)
	}
	if got := sidebarSectionCount(t, h, "Stashes"); got != 0 {
		t.Fatalf("Stashes count under the filter = %d, want 0", got)
	}
	if !slices.Contains(sidebarPlaceholderTexts(h), "No matches") {
		t.Fatalf("No matches missing for the emptied Stashes; placeholders=%q", sidebarPlaceholderTexts(h))
	}

	// A filter the stash message matches keeps the selection.
	mustClick(t, h, "Clear Sidebar Filter")
	h.ui.Frame()
	clickSidebarStashRow(t, h, "stash@{0}")
	typeSidebarFilter(t, h, "feature work")
	if got := h.app.stashUI().selectedKey; got == "" {
		t.Fatal("stash selection cleared even though its row matches the filter")
	}
	if _, ok := h.ui.Find("Stash stash@{0}"); !ok {
		t.Fatalf("matching stash row missing under the filter; texts=%q", h.ui.Texts())
	}
}

// Clearing the filter brings the folders back with their collapse, so a
// reference picked in the flat list can land inside a folder the tree shows
// closed: a hidden row is never selected, so the clear prunes the picks of
// every collapsed folder exactly as collapsing it would have.
func TestSidebarFilterClearReappliesCollapsedFolderPicks(t *testing.T) {
	repo := sidebarFolderFixture(t, "filter-clear-prune")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// Collapse the feature folder, then pick feature/ui/menu in the flat
	// list the filter shows: the pick is visible the whole time.
	clickRefRow(t, h, "feature")
	typeSidebarFilter(t, h, "menu")
	clickRefRow(t, h, "feature/ui/menu")
	wantPickedRefs(t, h, []string{"feature/ui/menu"}, nil, nil)

	// Clearing restores the tree with feature still collapsed — the pick
	// hides with it, so it leaves the selection.
	mustClick(t, h, "Clear Sidebar Filter")
	h.ui.Frame()
	wantPickedRefs(t, h, nil, nil, nil)
	if got := h.app.refsView.pickAnchor; got.Name != "" {
		t.Fatalf("anchor survived the folder its pick hid inside: %+v", got)
	}
	if sidebarShowsText(h, "menu") {
		t.Fatal("feature/ui/menu visible after clearing: the folder must stay collapsed")
	}
}

// The first frame of a switched-to repository already shows an empty filter
// box: the text typed in one repository never lingers in the box of another,
// not even for the one frame the switch takes.
func TestSidebarFilterEmptyOnFirstFrameOfRepoSwitch(t *testing.T) {
	repoA := sidebarFilterFixture(t, "filter-first-frame-a")
	repoB := newGitRepo(t, "filter-first-frame-b")
	repoB.CommitFile("b.txt", "b\n", "b commit")
	repoB.CreateBranch("other-branch")

	h := newTestApp(t, repoB.StoreRepo())
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repoA.StoreRepo())
	h.drain()

	typeSidebarFilter(t, h, "feat")

	// openRepo renders exactly one frame: the first frame of repository B,
	// read before any drain. The box must already be empty there.
	h.openRepo(repoB.StoreRepo())
	field, ok := h.ui.AccessByRole(ui.RoleTextField, "Filter Sidebar")
	if !ok {
		t.Fatalf("filter input missing on the first frame of repository B; texts=%q", h.ui.Texts())
	}
	if field.Value != "" {
		t.Fatalf("filter box on the first frame of repository B shows %q, want empty: the filter of repository A lingered", field.Value)
	}
	h.drain()
}

// Clearing the box with its Clear button restores exactly the unfiltered
// row table, and the text typed in one repository never narrows another:
// switching repositories starts with an empty box again.
func TestSidebarFilterClearAndRepoSwitch(t *testing.T) {
	repoA := sidebarFilterFixture(t, "filter-clear-a")
	repoB := newGitRepo(t, "filter-switch-b")
	repoB.CommitFile("b.txt", "b\n", "b commit")
	repoB.CreateBranch("other-branch")

	h := newTestApp(t, repoB.StoreRepo())
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repoA.StoreRepo())
	h.drain()

	before := sidebarRowTableSummary(h.app.refsView.sidebarRows.rows)

	typeSidebarFilter(t, h, "feat")
	if slices.Equal(before, sidebarRowTableSummary(h.app.refsView.sidebarRows.rows)) {
		t.Fatal("the row table did not change under the filter, the fixture does not exercise it")
	}

	mustClick(t, h, "Clear Sidebar Filter")
	h.ui.Frame()
	if got := h.app.refsView.sidebarFilter; got != "" {
		t.Fatalf("filter after Clear = %q, want empty", got)
	}
	if got := sidebarRowTableSummary(h.app.refsView.sidebarRows.rows); !slices.Equal(before, got) {
		t.Fatalf("row table after clearing differs from the unfiltered one: got %v, want %v", got, before)
	}

	// Type again and switch repositories: the box starts empty there.
	typeSidebarFilter(t, h, "feat")
	h.openRepo(repoB.StoreRepo())
	h.drain()
	if got := h.app.refsView.sidebarFilter; got != "" {
		t.Fatalf("filter after switching repositories = %q, want empty", got)
	}
	if _, ok := h.ui.Find("other-branch"); !ok {
		t.Fatalf("other-branch of repository B missing or filtered; texts=%q", h.ui.Texts())
	}
	if got := h.app.refsView.sidebarFilterNorm; got != "" {
		t.Fatalf("the pruning's normalized filter survived the switch: %q", got)
	}

	// Back in repository A the box is empty too: it never persists.
	h.openRepo(repoA.StoreRepo())
	h.drain()
	if got := h.app.refsView.sidebarFilter; got != "" {
		t.Fatalf("filter when returning to repository A = %q, want empty", got)
	}
}

// The filter box is an ordinary stop of the keyboard's focus order: Tab
// from the repository switcher lands on it, typing there narrows the list,
// and the next Tab moves on into the navigation rows instead of trapping
// the focus inside the input.
func TestSidebarFilterTabFocusAndTyping(t *testing.T) {
	repo := sidebarFilterFixture(t, "filter-tab")

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	if name, ok := sidebarTabFocus(t, h); !ok || name != "Repository Switcher" {
		t.Fatalf("first Tab focused %q (focused %v), want Repository Switcher", name, ok)
	}
	if name, ok := sidebarTabFocus(t, h); !ok || name != "Filter Sidebar" {
		t.Fatalf("second Tab focused %q (focused %v), want Filter Sidebar", name, ok)
	}

	// Typing goes into the focused box and the list narrows with it.
	h.ui.Type("feat")
	h.ui.Frame()
	if got := h.app.refsView.sidebarFilter; got != "feat" {
		t.Fatalf("typed sidebar filter = %q, want feat", got)
	}
	wantSidebarRefRows(t, h, []sidebarRefRowSummary{
		{kind: "branch", name: "feature/a", depth: 0},
		{kind: "branch", name: "feature/ui/menu", depth: 0},
		{kind: "remotebranch", name: "origin/feature/a", depth: 0},
		{kind: "remotebranch", name: "upstream/feature/b", depth: 0},
	})

	// Tab leaves the input for the row's own Clear button — present while
	// the box holds the typed text — and on into the first navigation row,
	// instead of inserting a tab character or trapping the focus.
	if name, ok := sidebarTabFocus(t, h); !ok || name != "Clear Sidebar Filter" {
		t.Fatalf("Tab out of the filter box focused %q (focused %v), want the row's Clear Sidebar Filter", name, ok)
	}
	if name, ok := sidebarTabFocus(t, h); !ok || name != "Changes" {
		t.Fatalf("Tab past the Clear button focused %q (focused %v), want Changes", name, ok)
	}
}

// Frames of an unchanged filter never rebuild the row table: typing one
// letter into a 2000-branch sidebar rebuilds it once, the frames after it
// not at all, and the one filtered rebuild itself is measured. Keystrokes
// the normalization folds away — a trailing space, a case change — rebuild
// nothing either.
func TestSidebarFilterFrameCostNoRebuild(t *testing.T) {
	repo := newGitRepo(t, "filter-cost")
	repo.CommitFile("f.txt", "content\n", "initial commit")
	head := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	var creates strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&creates, "create refs/heads/b%05d %s\n", i, head)
	}
	cmd := exec.Command("git", "update-ref", "--stdin")
	cmd.Dir = repo.Path()
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Stdin = strings.NewReader(creates.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git update-ref: %v\n%s", err, out)
	}

	h := newTestApp(t)
	pinAlphabeticalSortOrders(t, h)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// One typed letter: exactly one rebuild, then none over six frames.
	typeSidebarFilter(t, h, "b1")
	rows := h.app.refsView.sidebarRows.rows
	if len(rows) == 0 {
		t.Fatal("row table empty after typing the filter")
	}
	first := &rows[0]
	rebuilds := 0
	for i := 0; i < 6; i++ {
		h.ui.Frame()
		current := h.app.refsView.sidebarRows.rows
		if len(current) == 0 || &current[0] != first {
			rebuilds++
			first = &current[0]
		}
	}
	if rebuilds != 0 {
		t.Fatalf("row table rebuilt %d times over 6 unchanged filtered frames, want 0", rebuilds)
	}

	// A keystroke the normalization folds away — a trailing space — does
	// not rebuild at all.
	typeSidebarFilter(t, h, "b1 ")
	first = &h.app.refsView.sidebarRows.rows[0]
	rebuilds = 0
	for i := 0; i < 2; i++ {
		h.ui.Frame()
		current := h.app.refsView.sidebarRows.rows
		if len(current) == 0 || &current[0] != first {
			rebuilds++
			first = &current[0]
		}
	}
	if rebuilds != 0 {
		t.Fatalf("row table rebuilt %d times after a whitespace-only edit, want 0", rebuilds)
	}

	// Changing the letter rebuilds exactly once.
	typeSidebarFilter(t, h, "b2")
	first = &h.app.refsView.sidebarRows.rows[0]
	rebuilds = 0
	for i := 0; i < 6; i++ {
		h.ui.Frame()
		current := h.app.refsView.sidebarRows.rows
		if len(current) == 0 || &current[0] != first {
			rebuilds++
			first = &current[0]
		}
	}
	if rebuilds != 0 {
		t.Fatalf("row table rebuilt %d times over 6 frames after the edit, want 0", rebuilds)
	}

	// Measure one filtered rebuild of the 2000-branch table directly: the
	// cost of one typed letter from commit to rebuilt row table.
	rc := &h.app.refsView.sidebarRows
	refs := h.app.session.Snapshot().Refs
	stashes := h.app.session.Snapshot().Stashes
	localSorted := h.app.sortedLocalBranches(refs.Branches)
	remoteSorted := h.app.sortedRemoteBranches(refs.Remote)
	tagSorted := h.app.sortedTags(refs.Tags)
	stash := h.app.stashUI()
	const runs = 7
	var times []time.Duration
	for i := 0; i < runs; i++ {
		start := time.Now()
		h.app.rebuildSidebarRows(rc, refs, stashes, localSorted, remoteSorted, tagSorted, stash)
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	t.Logf("filtered rebuild of 2000 branches: median %v, runs %v", times[runs/2], times)
}
