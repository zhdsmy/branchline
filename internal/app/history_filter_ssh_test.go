package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// hfsshOpenHistory opens an SSH repository in a fresh harness on the History
// page and fails on any snapshot load error, so every test of this file
// starts from a fully loaded server history.
func hfsshOpenHistory(t *testing.T, repo store.Repo) *testHarness {
	t.Helper()
	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	if h.app.route.page != pageHistory {
		t.Fatalf("route page = %v, want pageHistory", h.app.route.page)
	}
	return h
}

// hfsshCommitFiles writes one commit per file of files on the server
// repository, each file named <prefix>-<i>.txt with subject "<prefix> <i>".
func hfsshCommitFiles(t *testing.T, srv *sshtest.Target, repoDir, prefix string, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("%s-%d.txt", prefix, i)
		srv.WriteFile(t, repoDir, name, []byte(fmt.Sprintf("%s %d\n", prefix, i)))
		srv.RunGit(t, repoDir, "add", "--", name)
		srv.RunGit(t, repoDir, "commit", "-q", "-m", fmt.Sprintf("%s %d", prefix, i))
	}
}

// hfsshTwoBranchFixture builds the two-branch fixture on the server: base
// and main work on main, side work only on the feature branch, with main
// checked out. It returns the feature-only commit's hash.
func hfsshTwoBranchFixture(t *testing.T, srv *sshtest.Target, repoDir string) string {
	t.Helper()
	srv.WriteFile(t, repoDir, "base.txt", []byte("base\n"))
	srv.RunGit(t, repoDir, "add", "--", "base.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "base commit")
	srv.RunGit(t, repoDir, "branch", "feature")
	srv.RunGit(t, repoDir, "checkout", "-q", "feature")
	srv.WriteFile(t, repoDir, "feat.txt", []byte("feat\n"))
	srv.RunGit(t, repoDir, "add", "--", "feat.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature only work")
	featureHash := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	srv.WriteFile(t, repoDir, "main.txt", []byte("main\n"))
	srv.RunGit(t, repoDir, "add", "--", "main.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "main work")
	return featureHash
}

// hfsshHashes lists the hashes of the loaded snapshot commits.
func hfsshHashes(h *testHarness) []string {
	var out []string
	for _, cm := range h.app.session.Snapshot().Commits {
		out = append(out, cm.Hash)
	}
	return out
}

// hfsshEqualSet reports whether got and want carry the exact same set of
// commit hashes (with identical multiplicity), independent of multi-branch
// tie-breaking order between git rev-list and git log --topo-order.
func hfsshEqualSet(got, want []string) bool {
	a := slices.Clone(got)
	b := slices.Clone(want)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// hfsshMergeFixture builds the merged-branch fixture on the server, mirroring
// the local first-parent paging fixture: main commits, a feature commit on a
// side branch deleted again after the merge, so the feature commit is
// reachable only through the merge's second parent. It returns the hashes of
// the feature commit and the merge commit.
func hfsshMergeFixture(t *testing.T, srv *sshtest.Target, repoDir string) (featureHash, mergeHash string) {
	t.Helper()
	hfsshCommitFiles(t, srv, repoDir, "main", 4)
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature", "HEAD~2")
	srv.WriteFile(t, repoDir, "feat.txt", []byte("feat\n"))
	srv.RunGit(t, repoDir, "add", "--", "feat.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature only work")
	featureHash = strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "checkout", "-q", "main")
	srv.RunGit(t, repoDir, "merge", "--no-ff", "-m", "merge feature into main", "feature")
	mergeHash = strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
	srv.RunGit(t, repoDir, "branch", "-q", "-d", "feature")
	hfsshCommitFiles(t, srv, repoDir, "after", 2)
	return featureHash, mergeHash
}

// Over a real loopback SSH connection, the Current Branch scope of the
// History page lists exactly the commits the server's own git log of HEAD
// reaches: the feature-only commit leaves the list while the scope is on and
// comes back with All Branches.
func TestHistoryFilterLoopbackSSHCurrentBranch(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	featureHash := hfsshTwoBranchFixture(t, srv, repo.Path)
	wantAll := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--branches", "--remotes", "--tags", "HEAD"))
	wantCurrent := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "HEAD"))
	if !slices.Contains(wantAll, featureHash) {
		t.Fatal("fixture broken: the feature commit is not in the unfiltered server walk")
	}
	if slices.Contains(wantCurrent, featureHash) {
		t.Fatal("fixture broken: the feature commit is in the server walk of HEAD")
	}

	h := hfsshOpenHistory(t, repo)
	if !h.ui.HasText("feature only work") {
		t.Fatalf("setup: feature commit missing in All Branches; texts=%q", h.ui.Texts())
	}

	driveHistoryBranchSelect(t, h, 1)

	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("filtered SSH load failed: %v", err)
	}
	if h.ui.HasText("feature only work") {
		t.Fatalf("feature commit still visible in Current Branch; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("main work") || !h.ui.HasText("base commit") {
		t.Fatalf("main history incomplete in Current Branch; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !slices.Equal(got, wantCurrent) {
		t.Fatalf("filtered SSH commits = %q, want exactly the server's rev-list HEAD %q", got, wantCurrent)
	}

	driveHistoryBranchSelect(t, h, 0)

	if !h.ui.HasText("feature only work") {
		t.Fatalf("feature commit missing again after switching back; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !hfsshEqualSet(got, wantAll) {
		t.Fatalf("unfiltered SSH commits = %q, want the server's walk across every ref %q", got, wantAll)
	}
}

// Over a real loopback SSH connection, the First Parent Only filter walks the
// merged server history as git log --first-parent does: the commit of the
// deleted feature branch is out while the merge commit stays, and Load More
// pages the same first-parent chain on — never letting the feature commit in.
func TestHistoryFilterLoopbackSSHFirstParent(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	featureHash, mergeHash := hfsshMergeFixture(t, srv, repo.Path)
	wantChain := strings.Fields(srv.RunGit(t, repo.Path, "rev-list", "--first-parent", "HEAD"))
	if len(wantChain) != 8 {
		t.Fatalf("fixture broken: server first-parent chain = %d commits, want 8", len(wantChain))
	}
	if slices.Contains(wantChain, featureHash) || !slices.Contains(wantChain, mergeHash) {
		t.Fatal("fixture broken: the server first-parent chain itself is wrong")
	}

	h := hfsshOpenHistory(t, repo)
	if !h.ui.HasText("feature only work") {
		t.Fatalf("setup: feature commit missing before the filter; texts=%q", h.ui.Texts())
	}

	if err := h.ui.Click("First Parent Only"); err != nil {
		t.Fatalf("click First Parent Only: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if h.ui.HasText("feature only work") {
		t.Fatalf("feature commit still visible with First Parent on; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("merge feature into main") {
		t.Fatalf("merge commit missing with First Parent on; texts=%q", h.ui.Texts())
	}
	// The walk is linear: main's chain plus the merge. A topo-ordered log of a
	// linear chain lists children before parents exactly like rev-list, so the
	// snapshots compare as slices.
	if got := hfsshHashes(h); !slices.Equal(got, wantChain) {
		t.Fatalf("filtered SSH commits = %q, want exactly the server's rev-list --first-parent HEAD %q", got, wantChain)
	}

	// With the page limit cut below the chain length the first page is short
	// and Load More fills in the rest of the first-parent chain — and nothing
	// else.
	h.app.session.logLimit = 3
	h.app.session.Reload()
	h.drain()

	snap := h.app.session.Snapshot()
	if len(snap.Commits) != 3 || !snap.More {
		t.Fatalf("first page = %d commits (More=%v), want 3 (More=true)", len(snap.Commits), snap.More)
	}
	if got := hfsshHashes(h); !slices.Equal(got, wantChain[:3]) {
		t.Fatalf("first page SSH commits = %q, want prefix %q", got, wantChain[:3])
	}
	if h.ui.HasText("main 1") {
		t.Fatalf("oldest commit visible before Load More; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Load More")
	h.drain()

	snap = h.app.session.Snapshot()
	if got := hfsshHashes(h); !slices.Equal(got, wantChain) {
		t.Fatalf("SSH commits after Load More = %q, want the server's first-parent chain %q", got, wantChain)
	}
	if snap.More {
		t.Fatal("snapshot.More still true after the chain loaded fully")
	}
	for _, cm := range snap.Commits {
		if cm.Hash == featureHash {
			t.Fatal("the feature commit paged into the first-parent walk")
		}
	}
	if !h.ui.HasText("main 1") {
		t.Fatalf("oldest chain commit missing after Load More; texts=%q", h.ui.Texts())
	}
}

// Over a real loopback SSH connection the two filter choices belong to the
// repository: switching to another repository and back through the Repository
// Switcher restores the SSH repository's choices, while the other repository
// never inherits them.
func TestHistoryFilterLoopbackSSHPerRepository(t *testing.T) {
	repoA, srv := loopbackSSHRepo(t)
	hfsshTwoBranchFixture(t, srv, repoA.Path)
	// Also merge and delete a second side branch on repoA so restoring both
	// Current Branch and First Parent Only has an observable effect on the
	// server's commit walk — not only on the stored booleans.
	srv.RunGit(t, repoA.Path, "checkout", "-q", "-b", "merged-side", "HEAD~1")
	srv.WriteFile(t, repoA.Path, "merged-side.txt", []byte("side\n"))
	srv.RunGit(t, repoA.Path, "add", "--", "merged-side.txt")
	srv.RunGit(t, repoA.Path, "commit", "-q", "-m", "merged side work")
	srv.RunGit(t, repoA.Path, "checkout", "-q", "main")
	srv.RunGit(t, repoA.Path, "merge", "--no-ff", "-m", "merge side into main", "merged-side")
	srv.RunGit(t, repoA.Path, "branch", "-q", "-d", "merged-side")
	wantRepoAFiltered := strings.Fields(srv.RunGit(t, repoA.Path, "rev-list", "--first-parent", "HEAD"))

	// A second server repository on the same loopback sshd, as unfiltered as
	// a repository the user never touched.
	repoBDir := srv.InitRepo(t, "repo-b")
	repoB, err := store.ParseAddress(srv.Address(repoBDir))
	if err != nil {
		t.Fatalf("parse second loopback SSH address: %v", err)
	}
	repoB.Name = store.DefaultName(repoB.Path)
	repoB.Identity = srv.Identity
	hfsshTwoBranchFixture(t, srv, repoB.Path)
	wantRepoBAll := strings.Fields(srv.RunGit(t, repoB.Path, "rev-list", "--branches", "--remotes", "--tags", "HEAD"))

	h := hfsshOpenHistory(t, repoA)
	driveHistoryBranchSelect(t, h, 1)
	if err := h.ui.Click("First Parent Only"); err != nil {
		t.Fatalf("click First Parent Only: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if !h.app.session.HistoryCurrentBranch() || !h.app.session.HistoryFirstParent() {
		t.Fatal("setup: the filters never turned on")
	}
	if got := hfsshHashes(h); !slices.Equal(got, wantRepoAFiltered) {
		t.Fatalf("filtered repoA commits = %q, want server rev-list --first-parent HEAD %q", got, wantRepoAFiltered)
	}

	// The store write landed before the repositories switch.
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if !meta.Local.HistoryCurrentBranch || !meta.Local.HistoryFirstParent {
		t.Fatalf("repo settings = %+v, want both filters saved", meta.Local)
	}

	if _, err := h.store.Add(repoB); err != nil {
		t.Fatalf("add repo B: %v", err)
	}
	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, repoB.Name)
	h.drain()

	if h.app.session.HistoryCurrentBranch() || h.app.session.HistoryFirstParent() {
		t.Fatal("the second repository opened filtered, want the unfiltered defaults")
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("second repository SSH load failed: %v", err)
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "All Branches" {
		t.Fatalf("repoB branch select access = %+v (found=%v), want All Branches", sel, ok)
	}
	if cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "First Parent Only"); !ok || cb.Checked {
		t.Fatalf("repoB First Parent checkbox access = %+v (found=%v), want unchecked", cb, ok)
	}
	if !h.ui.HasText("feature only work") {
		t.Fatalf("the second repository did not open on All Branches; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !hfsshEqualSet(got, wantRepoBAll) {
		t.Fatalf("repoB commits = %q, want unfiltered server walk %q", got, wantRepoBAll)
	}

	mustClick(t, h, "Repository Switcher")
	h.ui.Frame()
	mustClick(t, h, repoA.Name)
	h.drain()

	if !h.app.session.HistoryCurrentBranch() || !h.app.session.HistoryFirstParent() {
		t.Fatalf("the SSH repository lost its filters across the switch: current=%v firstParent=%v",
			h.app.session.HistoryCurrentBranch(), h.app.session.HistoryFirstParent())
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH load after switching back failed: %v", err)
	}
	if sel, ok := h.ui.AccessByRole(ui.RolePopUpButton, "History Branches"); !ok || sel.Value != "Current Branch" {
		t.Fatalf("repoA branch select access after switch = %+v (found=%v), want Current Branch", sel, ok)
	}
	if cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "First Parent Only"); !ok || !cb.Checked {
		t.Fatalf("repoA First Parent checkbox access after switch = %+v (found=%v), want checked", cb, ok)
	}
	if h.ui.HasText("feature only work") || h.ui.HasText("merged side work") {
		t.Fatalf("filtered-out commit visible after switching back to repoA; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("merge side into main") || !h.ui.HasText("main work") {
		t.Fatalf("main first-parent history incomplete after switching back; texts=%q", h.ui.Texts())
	}
	if got := hfsshHashes(h); !slices.Equal(got, wantRepoAFiltered) {
		t.Fatalf("repoA commits after switch = %q, want server rev-list --first-parent HEAD %q", got, wantRepoAFiltered)
	}
}
