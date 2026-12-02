package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clseServerLogHashes runs git log on the server with exactly the arguments
// the product's search composes for the invocation under test, reduced to
// commit hashes, and returns them in order.
func clseServerLogHashes(t *testing.T, srv *sshtest.Target, dir string, args ...string) []string {
	t.Helper()
	full := append([]string{"log", "--format=%H"}, args...)
	out := srv.RunGit(t, dir, full...)
	var hashes []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			hashes = append(hashes, line)
		}
	}
	return hashes
}

// clseResultHashes are the hashes of the search results in order.
func clseResultHashes(st *searchUIState) []string {
	var hashes []string
	for _, cm := range st.results {
		hashes = append(hashes, cm.Hash)
	}
	return hashes
}

// clseEqualHashSet reports whether got and want contain the exact same commit
// hashes regardless of tie-breaking order between independent branches.
func clseEqualHashSet(got, want []string) bool {
	a := slices.Clone(got)
	b := slices.Clone(want)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// Commit search on a configured Linux SSH container (sshlab): searching from
// the real ⌘F entry by message, author and content returns exactly the
// constructed expected commits and matches the server's own git log hash by
// hash in order; Match case narrows case-sensitively; the In path filter
// intersects with the file query; checked on a detached HEAD, Current branch
// scopes the search to what HEAD reaches; and an unborn HEAD answers without
// an error — branches for the unscoped walk, nothing for the HEAD-scoped one.
func TestConfiguredLinuxCommitSearch(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// cAlpha1 seeds the alpha text in src/deep; cGrace (by Grace) rewrites the
	// second line keeping the alpha count; cAlpha3 adds alpha lines elsewhere;
	// cSrcOther writes src/other.txt; cRootNeedle and cSrcNeedle add
	// needle-named files with lowercase "needle" subjects — one outside src,
	// one inside — and cDotLit's message holds the literal "a.c" beside
	// cDotRegex holding "abc", so a fixed-string search for a.c finds only
	// cDotLit.
	cAlpha1 := remoteCommitFile(t, srv, repo.Path, "src/deep/keep.txt", "keep\nalpha beta\n", "introduce alpha")
	srv.WriteFile(t, repo.Path, "src/deep/keep.txt", []byte("keep\nalpha gamma\n"))
	srv.RunGit(t, repo.Path, "add", "--", "src/deep/keep.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "--author", "Grace Hopper <grace@example.com>", "-m", "alpha count unchanged")
	cGrace := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	cAlpha3 := remoteCommitFile(t, srv, repo.Path, "other/unrelated.txt", "alpha beta\nalpha gamma\n", "alpha elsewhere")
	remoteCommitFile(t, srv, repo.Path, "src/other.txt", "plain\n", "touch src other")
	cRootNeedle := remoteCommitFile(t, srv, repo.Path, "rootneedle.txt", "x\n", "touch root needle")
	cSrcNeedle := remoteCommitFile(t, srv, repo.Path, "src/myneedle.txt", "y\n", "touch src needle")
	cDotLit := remoteCommitFile(t, srv, repo.Path, "dotlit.txt", "d\n", "fix a.c edge")
	remoteCommitFile(t, srv, repo.Path, "dotregex.txt", "e\n", "fix abc edge")

	// An uppercase NEEDLE commit reachable only through the side branch, so
	// both Match case and Current branch have a distinct commit to drop.
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", "side")
	cSideNeedle := remoteCommitFile(t, srv, repo.Path, "side.txt", "s\n", "NEEDLE on side")
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")

	// The oracle argument sets of the default revision walk. The product
	// composes log --topo-order --decorate=short with -n 500 before them;
	// the fixture is shorter than the page, and every search is checked both
	// against the independently constructed expected commit set and against
	// the server's ordered git log walk.
	allRevs := []string{"--branches", "--remotes", "--tags", "HEAD"}
	tail := append(append([]string{}, allRevs...), "--")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	h.ui.Key(ui.Cmd, ui.KeyF)
	h.ui.Frame()
	st := searchState(h)
	if !st.open {
		t.Fatal("SSH commit search view did not open from ⌘F")
	}

	assertSearch := func(what string, expected []string, strictOrder bool, oracleArgs ...string) {
		t.Helper()
		if st.err != nil {
			t.Fatalf("%s search error: %v", what, st.err)
		}
		got := clseResultHashes(st)
		if strictOrder {
			if !slices.Equal(got, expected) {
				t.Fatalf("%s results = %q, want constructed %q", what, got, expected)
			}
		} else if !clseEqualHashSet(got, expected) {
			t.Fatalf("%s results = %q, want constructed set %q", what, got, expected)
		}
		want := clseServerLogHashes(t, srv, repo.Path, oracleArgs...)
		if !slices.Equal(got, want) {
			t.Fatalf("%s results = %q, want exactly the server's walk %q", what, got, want)
		}
	}

	// Message: the needle subjects over every ref (case-insensitive finds both
	// lowercase "needle" commits and uppercase "NEEDLE on side").
	submitSearchQuery(t, h, "needle")
	assertSearch("SSH message", []string{cSideNeedle, cSrcNeedle, cRootNeedle}, false, append([]string{
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)

	// Match case: uppercase "NEEDLE" finds only the side commit, and lowercase
	// "needle" drops it, leaving only the two lowercase commits on main.
	if err := h.ui.Click("Match case"); err != nil {
		t.Fatalf("click Match case: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH match-case lower", []string{cSrcNeedle, cRootNeedle}, true, append([]string{
		"--topo-order", "--grep=needle", "--fixed-strings", "-n", "500",
	}, tail...)...)
	submitSearchQuery(t, h, "NEEDLE")
	assertSearch("SSH match-case upper", []string{cSideNeedle}, true, append([]string{
		"--topo-order", "--grep=NEEDLE", "--fixed-strings", "-n", "500",
	}, tail...)...)
	if err := h.ui.Click("Match case"); err != nil {
		t.Fatalf("uncheck Match case: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	// A literal message search treats the dot as a character, never a regex
	// wildcard: exactly cDotLit, and its auto-selected detail and diff load
	// over SSH.
	submitSearchQuery(t, h, "a.c")
	assertSearch("SSH literal message", []string{cDotLit}, true, append([]string{
		"--topo-order", "--grep=a.c", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)
	if st.detailErr != nil {
		t.Fatalf("SSH search result detail error: %v", st.detailErr)
	}
	if !h.ui.HasText(cDotLit) {
		t.Fatalf("SSH search result detail missing full hash %s; texts=%q", cDotLit, h.ui.Texts())
	}
	if len(st.files) != 1 || st.files[0].Path != "dotlit.txt" {
		t.Fatalf("SSH search result files = %+v, want [dotlit.txt]", st.files)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Equal(ins, []string{"d"}) {
		t.Fatalf("SSH search result diff insertions = %q, want [d]", ins)
	}

	// Author: Grace's email addresses exactly her commit.
	typeSearchQuery(t, h, "grace@example.com")
	if err := h.ui.Click("Author"); err != nil {
		t.Fatalf("click Author segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH author", []string{cGrace}, true, append([]string{
		"--topo-order", "--author=grace@example.com", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)

	// Content: -G finds every commit touching alpha lines (cAlpha3, cGrace,
	// cAlpha1); the pickaxe -S finds only the ones changing how many times
	// alpha occurs, dropping the count-preserving rewrite cGrace.
	typeSearchQuery(t, h, "alpha")
	if err := h.ui.Click("Content"); err != nil {
		t.Fatalf("click Content segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH content -G", []string{cAlpha3, cGrace, cAlpha1}, true, append([]string{
		"--topo-order", "-Galpha", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)
	if err := h.ui.Click("Added or removed"); err != nil {
		t.Fatalf("click Added or removed: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH content -S", []string{cAlpha3, cAlpha1}, true, append([]string{
		"--topo-order", "-Salpha", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)
	if err := h.ui.Click("Added or removed"); err != nil {
		t.Fatalf("uncheck Added or removed: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()

	// File dimension: the needle-named files wherever they live.
	typeSearchQuery(t, h, "needle")
	if err := h.ui.Click("File"); err != nil {
		t.Fatalf("click File segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH file", []string{cSrcNeedle, cRootNeedle}, true, append(append([]string{
		"--topo-order", "-n", "500",
	}, allRevs...), "--", ":(glob,icase)**/*needle*")...)
	// The filtered walk intersects: a commit matches only when it changed a
	// file both inside src and named for the query.
	if err := h.ui.Click("Filter path"); err != nil {
		t.Fatalf("click Filter path: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Type("src")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	assertSearch("SSH file intersected", []string{cSrcNeedle}, true, append(append([]string{
		"--topo-order", "-n", "500",
	}, allRevs...), "--", ":(glob,icase)src/**/*needle*")...)
	if got := searchResultSubjects(st); !slices.Equal(got, []string{"touch src needle"}) {
		t.Fatalf("SSH intersected file subjects = %q, want exactly [touch src needle]", got)
	}
	// The unfiltered file search finds both needle-named files; the filter
	// intersection dropped exactly the one outside src.
	if err := h.ui.Click("Filter path"); err != nil {
		t.Fatalf("click Filter path again: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Command("selectAll")
	h.ui.Key(0, ui.KeyBackspace)
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if got := clseResultHashes(st); !slices.Equal(got, []string{cSrcNeedle, cRootNeedle}) {
		t.Fatalf("SSH unfiltered file hashes = %q, want [%s %s]", got, cSrcNeedle, cRootNeedle)
	}

	// Detached HEAD: Current branch scopes the search to what HEAD reaches —
	// exactly [cSrcNeedle, cRootNeedle] — and the side branch's commit drops
	// out, while the unscoped walk still spans every branch.
	mainTip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "main"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "--detach", mainTip)
	h.app.session.Reload()
	h.drain()
	if got := h.app.session.Snapshot().Status.Branch; got != "" {
		t.Fatalf("fixture not detached: branch = %q", got)
	}
	if cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Current branch"); !ok || cb.Disabled {
		t.Fatalf("Current branch checkbox on detached HEAD = %+v (found=%v), want present and enabled", cb, ok)
	}
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("click Current branch on detached HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if err := h.ui.Click("Message"); err != nil {
		t.Fatalf("click Message segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	typeSearchQuery(t, h, "needle")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	assertSearch("SSH detached current-branch", []string{cSrcNeedle, cRootNeedle}, true,
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500", "HEAD", "--")
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("uncheck Current branch: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	assertSearch("SSH detached unscoped", []string{cSideNeedle, cSrcNeedle, cRootNeedle}, false, append([]string{
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
	}, tail...)...)

	// Unborn HEAD: the scoped walk answers no commits without failing, and
	// the unscoped walk still lists the branches' matches — the oracle for
	// it drops the HEAD revision exactly as the product's retry does.
	srv.RunGit(t, repo.Path, "checkout", "-q", "--orphan", "fresh-start")
	srv.RunGit(t, repo.Path, "rm", "-q", "-rf", "--ignore-unmatch", ".")
	h.app.session.Reload()
	h.drain()
	typeSearchQuery(t, h, "needle")
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	assertSearch("SSH unborn unscoped", []string{cSideNeedle, cSrcNeedle, cRootNeedle}, false,
		"--topo-order", "--grep=needle", "--fixed-strings", "--regexp-ignore-case", "-n", "500",
		"--branches", "--remotes", "--tags", "--")

	// Checking Current branch — it was unchecked at the end of the detached
	// phase — re-runs the search scoped to HEAD alone: an unborn HEAD
	// reaches no commits, and the empty answer is no failure.
	if err := h.ui.Click("Current branch"); err != nil {
		t.Fatalf("click Current branch on unborn HEAD: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if st.err != nil {
		t.Fatalf("SSH unborn HEAD-scoped search error: %v", st.err)
	}
	if len(st.results) != 0 {
		t.Fatalf("SSH unborn HEAD-scoped results = %q, want none — an unborn HEAD reaches no commits", searchResultSubjects(st))
	}
	if !h.ui.HasText("No commits match") {
		t.Fatalf("missing the no-match state on an unborn HEAD; texts=%q", h.ui.Texts())
	}
}
