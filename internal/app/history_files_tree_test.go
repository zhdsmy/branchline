package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// historyFilesFixture builds a repository whose commits exercise the
// all-files tree: a chain of single-child folders, a wider folder, a root
// file, and a second commit sharing part of the layout while dropping one
// file and adding another. It returns the hashes of the two commits.
func historyFilesFixture(t *testing.T, name string) (*gitRepoFixture, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "base commit")
	one := historyTreeCommit(repo, "files commit one", map[string]string{
		"chain/deep/down/alpha.txt": "alpha one\n",
		"chain/deep/down/beta.txt":  "beta one\n",
		"pack/one.txt":              "pack one\n",
		"pack/two.txt":              "pack two\n",
		"root.txt":                  "root one\n",
	})
	// The second commit removes pack/two.txt so the selection carry-over
	// has a file that genuinely leaves the tree.
	repo.Git("rm", "-q", "pack/two.txt")
	repo.WriteFile("chain/deep/down/alpha.txt", "alpha two\n")
	repo.WriteFile("pack/three.txt", "pack three\n")
	repo.Git("add", "--", "chain/deep/down/alpha.txt", "pack/three.txt")
	repo.Git("commit", "-m", "files commit two")
	two := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	return repo, one, two
}

// openHistoryFilesCommit opens the fixture's repository on the History page
// with the given commit chosen.
func openHistoryFilesCommit(t *testing.T, repo *gitRepoFixture, hash, subject string) *testHarness {
	t.Helper()
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, hash, subject)
	h.drain()
	return h
}

// clickHistoryFilesView clicks one segment of the Changes/All Files control
// through its radio accessibility node: plain Click("Changes") would hit the
// sidebar's navigation row of the same name instead.
func clickHistoryFilesView(t *testing.T, h *testHarness, label string) {
	t.Helper()
	node, ok := h.ui.AccessByRole(ui.RoleRadio, label)
	if !ok {
		t.Fatalf("no %q segment; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(node.Bounds.X+node.Bounds.W/2, node.Bounds.Y+node.Bounds.H/2)
	h.ui.Frame()
}

// historyFolderRowShown returns the access info of the all-files folder
// row's button, or whether it exists at all.
func historyFolderRowShown(h *testHarness, label string) (ui.AccessInfo, bool) {
	return h.ui.AccessByRole(ui.RoleButton, label)
}

// historyFilesCountTexts counts the text nodes exactly matching s whose
// horizontal position is inside the detail pane's left column: the changed
// file count of the header lives there, and the diff panel's line numbers
// to its right must never confuse the assertion.
func historyFilesCountTexts(h *testHarness, s string) int {
	n := 0
	for _, node := range h.ui.AccessAll() {
		if node.Name == s && node.Bounds.X < 552 {
			n++
		}
	}
	return n
}

// lsTreeGateExecutor blocks ls-tree invocations on a release channel while
// every other git command passes straight through, so a test can hold the
// tree read of a commit in flight — the entered channel proving the read
// reached the executor — and choose when its result lands. entered closes
// on the first ls-tree invocation, enteredAgain on the second, and release
// unblocks every waiting and future invocation. Cleanup must always release:
// a worker blocked inside the gate keeps the harness's queue from draining.
type lsTreeGateExecutor struct {
	real git.Executor

	mu           sync.Mutex
	release      chan struct{}
	entered      chan struct{}
	enteredAgain chan struct{}
	seen         int
	released     bool
}

func newLsTreeGateExecutor(real git.Executor) *lsTreeGateExecutor {
	return &lsTreeGateExecutor{
		real:         real,
		release:      make(chan struct{}),
		entered:      make(chan struct{}),
		enteredAgain: make(chan struct{}),
	}
}

func (g *lsTreeGateExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if !gitSubcommandIs(args, "ls-tree") {
		return g.real.Run(ctx, stdin, args...)
	}
	g.mu.Lock()
	g.seen++
	switch g.seen {
	case 1:
		close(g.entered)
	case 2:
		close(g.enteredAgain)
	}
	release := g.release
	released := g.released
	g.mu.Unlock()
	if !released {
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return g.real.Run(ctx, stdin, args...)
}

func (g *lsTreeGateExecutor) Describe() string { return g.real.Describe() }

// unblock lets every ls-tree invocation pass, the ones already waiting and
// the ones still to come.
func (g *lsTreeGateExecutor) unblock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.released {
		g.released = true
		close(g.release)
	}
}

// installLsTreeGate wraps the open repository's executor with the gate. The
// cleanup unblocks every read still waiting inside it before the harness
// drains its workers.
func installLsTreeGate(t *testing.T, h *testHarness) *lsTreeGateExecutor {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("cannot install the ls-tree gate without an open repository")
	}
	gate := newLsTreeGateExecutor(repo.Exec)
	real := repo.Exec
	repo.Exec = gate
	t.Cleanup(func() {
		gate.unblock()
		h.queue.releaseAllAndWait()
		repo.Exec = real
	})
	return gate
}

// waitLsTreeEntered waits for the gate's signal with the shared harness
// timeout: the tree read being in flight is what the signal proves.
func waitLsTreeEntered(t *testing.T, entered <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(queueTimeout):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// Switching to All Files replaces the commit's changed-file list with the
// whole tree of the repository at the commit — every folder collapsed, one
// row per folder level — while the file count and the list/tree toggle
// leave the header; switching back to Changes restores exactly the
// changed-file list.
func TestHistoryAllFilesToggleShowsWholeTreeAndBack(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "hfiles-toggle")
	h := openHistoryFilesCommit(t, repo, one, "files commit one")

	// Changes is the default: the commit's changed files and the count.
	for _, path := range []string{"chain/deep/down/alpha.txt", "pack/one.txt", "root.txt"} {
		if !historyFileRowShown(h, path) {
			t.Fatalf("changed-file row %q missing in Changes; texts=%q", path, h.ui.Texts())
		}
	}
	if got := historyFilesCountTexts(h, "5"); got != 1 {
		t.Fatalf("changed-file count nodes = %d, want exactly 1 in the left pane", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Show as Tree"); !ok {
		t.Fatalf("the list/tree toggle missing in Changes; texts=%q", h.ui.Texts())
	}

	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	// The whole tree shows with every folder collapsed: the base commit's
	// file is there, the chain is NOT merged — chain and deep would be
	// separate rows once expanded — and the files inside hide behind their
	// collapsed folders.
	if !historyFileRowShown(h, "base.txt") {
		t.Fatalf("base.txt of the whole tree missing; texts=%q", h.ui.Texts())
	}
	for _, label := range []string{"Folder chain", "Folder pack"} {
		if _, ok := historyFolderRowShown(h, label); !ok {
			t.Fatalf("folder row %q missing in All Files; texts=%q", label, h.ui.Texts())
		}
	}
	if _, ok := historyFolderRowShown(h, "Folder chain/deep"); ok {
		t.Fatal("the chain's second level shows although chain is collapsed")
	}
	if historyFileRowShown(h, "pack/one.txt") {
		t.Fatal("pack/one.txt shows although pack is collapsed")
	}
	if historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatal("alpha.txt shows although chain is collapsed")
	}
	// The count and the list/tree toggle are gone.
	if got := historyFilesCountTexts(h, "5"); got != 0 {
		t.Fatalf("changed-file count nodes = %d in All Files, want none", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Show as Tree"); ok {
		t.Fatal("the list/tree toggle survived switching to All Files")
	}

	// Back in Changes everything is as before.
	clickHistoryFilesView(t, h, "Changes")
	h.drain()
	if !historyFileRowShown(h, "pack/one.txt") {
		t.Fatalf("changed-file row missing after switching back; texts=%q", h.ui.Texts())
	}
	if historyFileRowShown(h, "base.txt") {
		t.Fatal("the whole-tree row base.txt survived switching back to Changes")
	}
	if got := historyFilesCountTexts(h, "5"); got != 1 {
		t.Fatalf("changed-file count nodes = %d after switching back, want exactly 1", got)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Show as Tree"); !ok {
		t.Fatalf("the list/tree toggle missing after switching back; texts=%q", h.ui.Texts())
	}
}

// Folder rows of the whole tree toggle their expansion by click, by Space
// and Enter, and by the Right and Left arrows, exactly as the changed-file
// tree's rows do, one level at a time without chain merging.
func TestHistoryAllFilesFolderKeysAndClick(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "hfiles-keys")
	h := openHistoryFilesCommit(t, repo, one, "files commit one")
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	expanded := func(label string, want bool) {
		t.Helper()
		info, ok := historyFolderRowShown(h, label)
		if !ok {
			t.Fatalf("folder row %q missing; texts=%q", label, h.ui.Texts())
		}
		if info.Expanded != want {
			t.Fatalf("folder row %q Expanded = %v, want %v", label, info.Expanded, want)
		}
	}

	// Clicking chain expands exactly one level: deep shows, down does not.
	mustClick(t, h, "Folder chain")
	h.ui.Frame()
	expanded("Folder chain", true)
	if _, ok := historyFolderRowShown(h, "Folder chain/deep"); !ok {
		t.Fatalf("chain/deep missing after expanding chain; texts=%q", h.ui.Texts())
	}
	if _, ok := historyFolderRowShown(h, "Folder chain/deep/down"); ok {
		t.Fatal("chain/deep/down shows although deep is collapsed")
	}

	// Enter and Space on the focused folder row collapse and expand it.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	expanded("Folder chain", false)
	if _, ok := historyFolderRowShown(h, "Folder chain/deep"); ok {
		t.Fatal("Enter did not collapse the chain row")
	}
	h.ui.Key(0, ui.KeySpace)
	h.ui.Frame()
	expanded("Folder chain", true)
	if _, ok := historyFolderRowShown(h, "Folder chain/deep"); !ok {
		t.Fatal("Space did not expand the chain row")
	}

	// Right and Left do the same and are no-ops in the state they ask for.
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	expanded("Folder chain", false)
	h.ui.Key(0, ui.KeyLeft)
	h.ui.Frame()
	expanded("Folder chain", false)
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	expanded("Folder chain", true)
	h.ui.Key(0, ui.KeyRight)
	h.ui.Frame()
	expanded("Folder chain", true)

	// Expanding every level of the chain shows its files at their depth.
	mustClick(t, h, "Folder chain/deep")
	h.ui.Frame()
	mustClick(t, h, "Folder chain/deep/down")
	h.ui.Frame()
	if !historyFileRowShown(h, "chain/deep/down/alpha.txt") {
		t.Fatalf("alpha.txt missing with every level expanded; texts=%q", h.ui.Texts())
	}
}

// Up and Down move across the rows of the whole tree: landing on a file row
// selects the file, landing on a folder row moves only the selection.
func TestHistoryAllFilesArrowKeysMoveAndSelect(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "hfiles-arrows")
	h := openHistoryFilesCommit(t, repo, one, "files commit one")
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	mustClick(t, h, fileRowLabel("base.txt"))
	h.drain()
	st := &h.app.historyView.filesView
	if st.selFile != "base.txt" {
		t.Fatalf("selFile = %q, want base.txt", st.selFile)
	}
	row, ok := h.ui.AccessByRole(ui.RoleListItem, fileRowLabel("base.txt"))
	if !ok || !row.Selected {
		t.Fatalf("base.txt row access = %+v (found=%v), want selected", row, ok)
	}

	// Folders sort before files at the root, so the rows are chain, pack,
	// then the files: one Up from base.txt lands on the pack folder row,
	// which moves only the focus, and a second Up reaches chain.
	h.ui.Key(0, ui.KeyUp)
	h.ui.Frame()
	if st.focusFolder != "pack" {
		t.Fatalf("focusFolder = %q after Up, want pack", st.focusFolder)
	}
	h.ui.Key(0, ui.KeyUp)
	h.ui.Frame()
	if st.focusFolder != "chain" {
		t.Fatalf("focusFolder = %q after the second Up, want chain", st.focusFolder)
	}
	// Landing on a folder never touches the file selection.
	if st.selFile != "base.txt" {
		t.Fatalf("selFile = %q while resting on a folder, want base.txt kept", st.selFile)
	}
	// Down twice returns to base.txt: the file is selected again and the
	// focus leaves the folder.
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	h.ui.Key(0, ui.KeyDown)
	h.drain()
	if st.focusFolder != "" {
		t.Fatalf("focusFolder = %q after Down back to the file, want empty", st.focusFolder)
	}
	if st.selFile != "base.txt" {
		t.Fatalf("selFile = %q after Down, want base.txt", st.selFile)
	}
}

// The expansion of a folder survives choosing another commit of the same
// repository — the same path is open in the new tree — and the selection of
// a file survives with it when the file still exists there, its content
// re-read for the new commit; a file the new commit does not have leaves
// the selection.
func TestHistoryAllFilesExpansionAndSelectionAcrossCommits(t *testing.T) {
	repo, one, two := historyFilesFixture(t, "hfiles-carry")
	h := openHistoryFilesCommit(t, repo, one, "files commit one")
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	// Expand pack in the first commit and select pack/two.txt, which the
	// second commit does not have: the selection leaves with the commit.
	mustClick(t, h, "Folder pack")
	h.ui.Frame()
	mustClick(t, h, fileRowLabel("pack/two.txt"))
	h.drain()
	st := &h.app.historyView.filesView
	if st.selFile != "pack/two.txt" {
		t.Fatalf("setup: selFile = %q, want pack/two.txt", st.selFile)
	}

	clickCommitRow(t, h, two, "files commit two")
	h.drain()
	if st.selFile != "" {
		t.Fatalf("selFile = %q in the second commit, want cleared: pack/two.txt does not exist there", st.selFile)
	}
	// The expansion survived: pack is open in the new tree and shows
	// pack/three.txt, which the first commit did not have.
	info, ok := historyFolderRowShown(h, "Folder pack")
	if !ok {
		t.Fatalf("pack missing in the second commit; texts=%q", h.ui.Texts())
	}
	if !info.Expanded {
		t.Fatal("the expansion of pack did not survive choosing another commit")
	}
	if !historyFileRowShown(h, "pack/three.txt") {
		t.Fatalf("pack/three.txt missing in the expanded pack of the new tree; texts=%q", h.ui.Texts())
	}

	// A file both commits have keeps its selection across the round trip,
	// the content re-read for the new commit.
	clickCommitRow(t, h, one, "files commit one")
	h.drain()
	mustClick(t, h, fileRowLabel("root.txt"))
	h.drain()
	if st.selFile != "root.txt" {
		t.Fatalf("setup: selFile = %q, want root.txt", st.selFile)
	}
	clickCommitRow(t, h, two, "files commit two")
	h.drain()
	if st.selFile != "root.txt" {
		t.Fatalf("selFile = %q after switching commits, want root.txt carried: both commits have it", st.selFile)
	}
	if st.contentPath != "root.txt" || st.contentCommit != two {
		t.Fatalf("content = %q at %q, want root.txt re-read for the second commit", st.contentPath, st.contentCommit)
	}
}

// Choosing another commit while the tree read of the commit before is still
// in flight drops the late result: the tree of the new commit shows once its
// read lands, and the old commit's entries never surface for it.
func TestHistoryAllFilesLateTreeDiscardedOnCommitSwitch(t *testing.T) {
	repo := newGitRepo(t, "hfiles-late")
	repo.CommitFile("base.txt", "base\n", "base commit")
	one := historyTreeCommit(repo, "late one", map[string]string{"only-in-one.txt": "one\n"})
	repo.Git("rm", "-q", "only-in-one.txt")
	repo.WriteFile("only-in-two.txt", "two\n")
	repo.Git("add", "--", "only-in-two.txt")
	repo.Git("commit", "-m", "late two")
	two := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "late one")
	h.drain()

	gate := installLsTreeGate(t, h)
	clickHistoryFilesView(t, h, "All Files")
	h.ui.Frame()
	waitLsTreeEntered(t, gate.entered, "the first commit's tree read to reach the executor")

	// Choosing the second commit starts its own tree read, which queues
	// behind the first inside the gate; releasing unblocks both in order.
	clickCommitRow(t, h, two, "late two")
	h.ui.Frame()
	waitLsTreeEntered(t, gate.enteredAgain, "the second commit's tree read to reach the executor")
	gate.unblock()
	h.drain()

	st := &h.app.historyView.filesView
	if st.treeCommit != two {
		t.Fatalf("treeCommit = %q, want the second commit %q", st.treeCommit, two)
	}
	if historyFileRowShown(h, "only-in-one.txt") {
		t.Fatalf("the late tree of the first commit surfaced for the second; texts=%q", h.ui.Texts())
	}
	if !historyFileRowShown(h, "only-in-two.txt") {
		t.Fatalf("the second commit's tree missing; texts=%q", h.ui.Texts())
	}
}

// Leaving All Files for Changes and switching the commit while a tree read
// is still in flight drops the read's late result even though no other tree
// read ever supersedes it: back in All Files the pane starts the new
// commit's read showing loading, never the stale rows of the commit before.
func TestHistoryAllFilesLateTreeDiscardedAcrossViewFlip(t *testing.T) {
	repo := newGitRepo(t, "hfiles-flip")
	repo.CommitFile("base.txt", "base\n", "base commit")
	one := historyTreeCommit(repo, "flip one", map[string]string{"only-in-one.txt": "one\n"})
	repo.Git("rm", "-q", "only-in-one.txt")
	repo.WriteFile("only-in-two.txt", "two\n")
	repo.Git("add", "--", "only-in-two.txt")
	repo.Git("commit", "-m", "flip two")
	two := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "flip one")
	h.drain()

	gate := installLsTreeGate(t, h)
	clickHistoryFilesView(t, h, "All Files")
	h.ui.Frame()
	waitLsTreeEntered(t, gate.entered, "the tree read to reach the executor")

	// Leave for Changes, then choose the second commit while the first tree
	// is still blocked in flight. Nothing starts a read of the second
	// commit's tree in Changes, so the first read is never superseded: only
	// the read's own staleness check can drop its result.
	clickHistoryFilesView(t, h, "Changes")
	h.ui.Frame()
	clickCommitRow(t, h, two, "flip two")
	h.ui.Frame()
	gate.unblock()
	h.drain()
	h.ui.Frame()

	// Back in All Files the read of the second commit's tree starts: while
	// it runs the pane shows loading, never the first commit's stale rows.
	clickHistoryFilesView(t, h, "All Files")
	h.ui.Frame()
	if historyFileRowShown(h, "only-in-one.txt") {
		t.Fatalf("the stale tree of the first commit surfaced for the second; texts=%q", h.ui.Texts())
	}
	h.drain()
	if !historyFileRowShown(h, "only-in-two.txt") {
		t.Fatalf("the second commit's tree missing after its read; texts=%q", h.ui.Texts())
	}
}

// A tree read that fails shows its error in place of the rows.
func TestHistoryAllFilesTreeErrorShowsMessage(t *testing.T) {
	repo, one, _ := historyFilesFixture(t, "hfiles-err")
	h := openHistoryFilesCommit(t, repo, one, "files commit one")

	injected := fmt.Errorf("injected tree read failure")
	installFailFirstExecutor(t, h, func(args []string) bool {
		return gitSubcommandIs(args, "ls-tree")
	}, injected)

	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	if !h.ui.HasText("Could not list files") {
		t.Fatalf("the tree read failure is missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("injected tree read failure") {
		t.Fatalf("the failure detail is missing; texts=%q", h.ui.Texts())
	}
}

// The comparison of two commits has no Changes/All Files switch: its header
// still reads Changed files, and no radio segment shows.
func TestHistoryAllFilesHiddenInCompareMode(t *testing.T) {
	repo, one, two := historyFilesFixture(t, "hfiles-compare")
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	selectComparePair(t, h, two, "files commit two", one, "files commit one")

	if _, ok := h.ui.AccessByRole(ui.RoleRadio, "All Files"); ok {
		t.Fatal("the All Files segment shows in compare mode")
	}
	if !h.ui.HasText("Changed files") {
		t.Fatalf("the comparison's Changed files header missing; texts=%q", h.ui.Texts())
	}
}

// The view choice and the expansion set belong to the repository: switching
// away and back reopens Changes with every folder collapsed again.
func TestHistoryAllFilesRepoSwitchResets(t *testing.T) {
	repoA, oneA, _ := historyFilesFixture(t, "hfiles-switch-a")
	repoB := newGitRepo(t, "hfiles-switch-b")
	repoB.CommitFile("base.txt", "base\n", "initial")
	repoB.CommitFile("loose/nested.txt", "n\n", "nested file")

	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	if _, err := h.store.Add(repoB.StoreRepo()); err != nil {
		t.Fatalf("add repo B: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, oneA, "files commit one")
	h.drain()

	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	mustClick(t, h, "Folder pack")
	h.ui.Frame()
	info, ok := historyFolderRowShown(h, "Folder pack")
	if !ok || !info.Expanded {
		t.Fatalf("setup: pack is not expanded: %+v found=%v", info, ok)
	}

	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "hfiles-switch-b")
	h.drain()
	if h.app.historyView.filesView.view != historyFilesChangesView {
		t.Fatal("the All Files view choice survived the repository switch")
	}

	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, "hfiles-switch-a")
	h.drain()
	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, oneA, "files commit one")
	h.drain()

	if h.app.historyView.filesView.view != historyFilesChangesView {
		t.Fatal("the All Files view choice survived the repository round trip")
	}
	if historyFileRowShown(h, "base.txt") {
		t.Fatal("tree rows show although the view reset to Changes")
	}
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	info, ok = historyFolderRowShown(h, "Folder pack")
	if !ok {
		t.Fatalf("pack missing after switching back; texts=%q", h.ui.Texts())
	}
	if info.Expanded {
		t.Fatal("the expansion of pack survived the repository switch")
	}
	if historyFileRowShown(h, "pack/one.txt") {
		t.Fatal("pack/one.txt shows although pack is collapsed again")
	}
}

// Entering comparison or multi-select mode and returning to a single commit
// preserves the All Files view choice and the folder expansion set while
// clearing the selected file path.
func TestHistoryAllFilesModeRoundTripPreservesExpansion(t *testing.T) {
	repo, one, two := historyFilesFixture(t, "hfiles-mode-rt")
	base := strings.TrimSpace(repo.Git("rev-parse", one+"~1"))
	h := openHistoryFilesCommit(t, repo, one, "files commit one")
	clickHistoryFilesView(t, h, "All Files")
	h.drain()

	mustClick(t, h, "Folder pack")
	h.ui.Frame()
	mustClick(t, h, fileRowLabel("root.txt"))
	h.drain()

	// Enter two-commit comparison mode and return to the second commit.
	cmdClickCommitRow(t, h, two, "files commit two")
	h.ui.Frame()
	h.drain()
	if h.app.historyView.mode != historyCompare {
		t.Fatalf("mode = %d after Cmd-click, want historyCompare", h.app.historyView.mode)
	}
	clickCommitRow(t, h, two, "files commit two")
	h.drain()
	if h.app.historyView.filesView.view != historyFilesAllView {
		t.Fatal("All Files view choice did not survive compare round trip")
	}
	info, ok := historyFolderRowShown(h, "Folder pack")
	if !ok || !info.Expanded {
		t.Fatalf("Folder pack after compare round trip = %+v (found=%v), want expanded", info, ok)
	}
	if !historyFileRowShown(h, "pack/three.txt") {
		t.Fatalf("pack/three.txt missing inside expanded pack after compare round trip; texts=%q", h.ui.Texts())
	}
	if h.app.historyView.filesView.selFile != "" {
		t.Fatalf("selFile = %q after compare round trip, want cleared", h.app.historyView.filesView.selFile)
	}
	if !h.ui.HasText("Select a file to view its contents") {
		t.Fatalf("content placeholder missing after compare round trip; texts=%q", h.ui.Texts())
	}

	// Enter three-commit multi-select mode and return to the first commit.
	cmdClickCommitRow(t, h, one, "files commit one")
	h.ui.Frame()
	cmdClickCommitRow(t, h, base, "base commit")
	h.ui.Frame()
	h.drain()
	if h.app.historyView.mode != historyMultiSelect {
		t.Fatalf("mode = %d after selecting three commits, want historyMultiSelect", h.app.historyView.mode)
	}
	clickCommitRow(t, h, one, "files commit one")
	h.drain()
	info, ok = historyFolderRowShown(h, "Folder pack")
	if !ok || !info.Expanded {
		t.Fatalf("Folder pack after multi-select round trip = %+v (found=%v), want expanded", info, ok)
	}
	if !historyFileRowShown(h, "pack/two.txt") {
		t.Fatalf("pack/two.txt missing inside expanded pack after multi-select round trip; texts=%q", h.ui.Texts())
	}
}

// Leaving single-commit mode for comparison while a tree read is in flight
// cancels and discards the late tree so returning to single-commit mode never
// surfaces rows from the earlier commit.
func TestHistoryAllFilesLateTreeDiscardedAcrossCompareRoundTrip(t *testing.T) {
	repo := newGitRepo(t, "hfiles-cmp-late")
	repo.CommitFile("base.txt", "base\n", "base commit")
	one := historyTreeCommit(repo, "cmp late one", map[string]string{"only-in-one.txt": "one\n"})
	repo.Git("rm", "-q", "only-in-one.txt")
	repo.WriteFile("only-in-two.txt", "two\n")
	repo.Git("add", "--", "only-in-two.txt")
	repo.Git("commit", "-m", "cmp late two")
	two := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, one, "cmp late one")
	h.drain()

	gate := installLsTreeGate(t, h)
	clickHistoryFilesView(t, h, "All Files")
	h.ui.Frame()
	waitLsTreeEntered(t, gate.entered, "the first commit's tree read to reach the executor")

	// Enter comparison mode while the tree read is blocked in flight, then
	// release and drain before returning to the second commit.
	cmdClickCommitRow(t, h, two, "cmp late two")
	h.ui.Frame()
	if h.app.historyView.mode != historyCompare {
		t.Fatalf("mode = %d, want historyCompare", h.app.historyView.mode)
	}
	gate.unblock()
	h.drain()

	// Returning to the second commit must never show the first commit's rows,
	// even on the immediate frame before the second commit's tree completes.
	clickCommitRow(t, h, two, "cmp late two")
	if historyFileRowShown(h, "only-in-one.txt") {
		t.Fatalf("stale tree of the first commit surfaced after compare round trip; texts=%q", h.ui.Texts())
	}
	h.drain()
	if historyFileRowShown(h, "only-in-one.txt") {
		t.Fatalf("stale tree of the first commit survived after drain; texts=%q", h.ui.Texts())
	}
	if !historyFileRowShown(h, "only-in-two.txt") {
		t.Fatalf("second commit's tree missing after compare round trip; texts=%q", h.ui.Texts())
	}
}

// An empty-tree commit displays "No files" in All Files, and deselecting every
// commit leaves the tree pane quiet rather than showing a stuck loading label.
func TestHistoryAllFilesEmptyTreeAndNoSelection(t *testing.T) {
	repo := newGitRepo(t, "hfiles-empty-tree")
	repo.Git("commit", "--allow-empty", "-m", "empty root")
	emptyHash := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := openHistoryFilesCommit(t, repo, emptyHash, "empty root")
	clickHistoryFilesView(t, h, "All Files")
	h.drain()
	if !h.ui.HasText("No files") {
		t.Fatalf("empty-tree placeholder missing; texts=%q", h.ui.Texts())
	}

	// Cmd-click the sole selected commit to deselect it: no commit is chosen,
	// so the tree pane must not claim it is loading files.
	cmdClickCommitRow(t, h, emptyHash, "empty root")
	h.ui.Frame()
	if h.app.historyView.mode != historyNoSelection {
		t.Fatalf("mode = %d after deselecting sole commit, want historyNoSelection", h.app.historyView.mode)
	}
	if h.ui.HasText("Loading files…") {
		t.Fatalf("Loading files… shown with no commit selected; texts=%q", h.ui.Texts())
	}
}
