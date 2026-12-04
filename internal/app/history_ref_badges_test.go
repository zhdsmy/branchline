package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// The tests of the ref badges of the commit rows: in a narrow window the
// badges of the History page and the search results must shrink with an
// ellipsis and fold behind a "+N" pill instead of painting over the author
// column, which always keeps its full width, as the short hash and date do.

// refBadgeFixtureCommit is one commit of the ref-badge fixture stream.
type refBadgeFixtureCommit struct {
	author  string
	subject string
	// stamp spaces the commit dates days apart so the date column of every
	// row reads a distinct text.
	stamp int64
}

// fastImportRefBadges chains the commits on refs/heads/main in one
// fast-import stream, each rewriting f.txt, then points every ref of refs at
// the newest commit and checks the current branch out, so that commit's row
// carries the full set of badges: the current branch as HEAD → name, a remote
// branch, two more long branch names and a long tag.
func fastImportRefBadges(t *testing.T, repo *gitRepoFixture, commits []refBadgeFixtureCommit) {
	t.Helper()
	var b strings.Builder
	for i, cm := range commits {
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\n", i+1)
		fmt.Fprintf(&b, "author %s <%s> %d +0000\n", cm.author, strings.ReplaceAll(cm.author, " ", ".")+"@branchline.test", cm.stamp)
		fmt.Fprintf(&b, "committer Branchline Test <test@branchline.local> %d +0000\n", cm.stamp)
		fmt.Fprintf(&b, "data %d\n%s\n", len(cm.subject), cm.subject)
		if i > 0 {
			fmt.Fprintf(&b, "from :%d\n", i)
		}
		content := fmt.Sprintf("content %d\n", i)
		fmt.Fprintf(&b, "M 100644 inline f.txt\ndata %d\n%s\n", len(content), content)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = repo.Path()
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
}

const (
	refBadgeCurrentBranch = "feature/alpha-long-branch"
	refBadgeSecondBranch  = "release/beta-long-branch"
	refBadgeRemote        = "origin/upstream-long-remote"
	refBadgeTag           = "v1.2.3-long-release-tag"
	refBadgeHeadLabel     = "HEAD → " + refBadgeCurrentBranch

	// refBadgeSubject is the decorated commit's subject, short enough that
	// the five badges and it fit the subject column of a 1400-wide window
	// untouched, and long enough to stay visible there.
	refBadgeSubject = "decorated commit"

	refBadgeAuthor = "Beryl Badge"
)

// refBadgeFixture builds the fixture repository: four commits on main, the
// newest one carrying the current branch feature/alpha-long-branch, the
// branches main and release/beta-long-branch, the remote branch
// origin/upstream-long-remote and the tag v1.2.3-long-release-tag — five
// badges on one row, the current branch checked out so the first badge reads
// HEAD → feature/alpha-long-branch.
func refBadgeFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	fastImportRefBadges(t, repo, []refBadgeFixtureCommit{
		{author: "Branchline Test", subject: "base commit", stamp: 1700000000},
		{author: "Branchline Test", subject: "middle commit", stamp: 1700000000 + 3*86400},
		{author: "Branchline Test", subject: "quiet commit", stamp: 1700000000 + 5*86400},
		{author: refBadgeAuthor, subject: refBadgeSubject, stamp: 1700000000 + 8*86400},
	})
	repo.CreateBranch(refBadgeSecondBranch)
	repo.CreateTag(refBadgeTag)
	repo.Git("update-ref", "refs/remotes/"+refBadgeRemote, "HEAD")
	repo.Git("checkout", "-b", refBadgeCurrentBranch)
	return repo
}

// refBadgeDecoratedHash returns the hash of the fixture's decorated commit,
// the tip of the current branch.
func refBadgeDecoratedHash(t *testing.T, repo *gitRepoFixture) string {
	t.Helper()
	return strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
}

// refBadgeLabels are the badge labels of the decorated commit in their
// display order, as the snapshot reports them: the current branch first as
// HEAD → name, then the tag, remote and remaining branches in the order git
// decorates the commit.
func refBadgeLabels(cm git.Commit) []string {
	var labels []string
	for _, r := range cm.Refs {
		switch {
		case r.Kind == git.RefHead:
			labels = append(labels, "HEAD")
		case r.Kind == git.RefBranch && r.Current:
			labels = append(labels, "HEAD → "+r.Name)
		default:
			labels = append(labels, r.Name)
		}
	}
	return labels
}

// refBadgeRowNodes returns the accessibility nodes inside the row's vertical
// span, keyed by their names, in the order they appear. The commit row's own
// node and nodes of other rows are filtered out by their vertical span; the
// sidebar's same-named branch and tag entries are filtered out by the row's
// horizontal span, since Tester.Find's first match in build order is the
// sidebar's, not the row's.
func refBadgeRowNodes(t *testing.T, tt *ui.Tester, row ui.Rect) []ui.AccessInfo {
	t.Helper()
	var out []ui.AccessInfo
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleListItem || a.Bounds.H > row.H {
			continue
		}
		if a.Bounds.Y < row.Y-0.5 || a.Bounds.Y >= row.Y+row.H-0.5 {
			continue
		}
		if a.Bounds.X < row.X-1 {
			continue
		}
		out = append(out, a)
	}
	return out
}

// refBadgeRowNode finds the one row node of the exact name.
func refBadgeRowNode(nodes []ui.AccessInfo, name string) (ui.AccessInfo, bool) {
	for _, a := range nodes {
		if a.Name == name {
			return a, true
		}
	}
	return ui.AccessInfo{}, false
}

// refBadgeRowAt opens the decorated commit's row in the frame and returns its
// nodes and bounds.
func refBadgeRowAt(t *testing.T, h *testHarness, rowLabel string) (ui.Rect, []ui.AccessInfo) {
	t.Helper()
	row, ok := h.ui.Access(rowLabel)
	if !ok {
		t.Fatalf("no row %q; texts=%q", rowLabel, h.ui.Texts())
	}
	return row.Bounds, refBadgeRowNodes(t, h.ui, row.Bounds)
}

// assertRefBadgeColumnsWhole proves the author, short hash and date columns
// of one row keep their full size inside the row, whatever the badges do:
// the author name keeps the width the column always had, and the hash and
// date texts sit complete inside the row's bounds.
func assertRefBadgeColumnsWhole(t *testing.T, row ui.Rect, nodes []ui.AccessInfo, author, hash, date string) {
	t.Helper()
	name, ok := refBadgeRowNode(nodes, author)
	if !ok {
		t.Fatalf("no author text %q in the row's nodes", author)
	}
	if name.Bounds.W < authorNameWidth*0.95 {
		t.Errorf("author name width %.2f < %.2f (95%% of %v): the author column shrank", name.Bounds.W, authorNameWidth*0.95, authorNameWidth)
	}
	for _, want := range [][2]string{{"hash", hash}, {"date", date}} {
		n, ok := refBadgeRowNode(nodes, want[1])
		if !ok {
			t.Errorf("no %s text %q in the row's nodes", want[0], want[1])
			continue
		}
		if n.Bounds.X < row.X-0.5 || n.Bounds.X+n.Bounds.W > row.X+row.W+0.5 {
			t.Errorf("%s %+v escapes the row %+v", want[0], n.Bounds, row)
		}
		if want[0] == "hash" && n.Bounds.W < 63 {
			t.Errorf("hash width %.2f < 63: the short hash column shrank", n.Bounds.W)
		}
		if want[0] == "date" && n.Bounds.W < 100 {
			t.Errorf("date width %.2f < 100: the date column shrank", n.Bounds.W)
		}
	}
}

// assertRefBadgesContained proves every badge text of the row stays left of
// the author column: with the padding of the badge's rounded box, a badge
// text ending at the author's left edge would already paint its background
// over the author cell. The visible width of each present badge must be at
// least minVisible — clipping rather than shrinking cuts the trailing badges
// off entirely or slices them below any floor, while proper shrinking keeps
// every badge wide enough to read. The first badge must always be present.
func assertRefBadgesContained(t *testing.T, row ui.Rect, nodes []ui.AccessInfo, labels []string, author string, minVisible float32) {
	t.Helper()
	name, ok := refBadgeRowNode(nodes, author)
	if !ok {
		t.Fatalf("no author text %q in the row's nodes", author)
	}
	authorCellLeft := name.Bounds.X - authorAvatarRowSize - authorAvatarCellGap
	present := 0
	for _, label := range labels {
		n, ok := refBadgeRowNode(nodes, label)
		if !ok {
			continue
		}
		present++
		if n.Bounds.X+n.Bounds.W > authorCellLeft+0.5 {
			t.Errorf("badge %q right edge %.2f crosses the author column left edge %.2f", label, n.Bounds.X+n.Bounds.W, authorCellLeft)
		}
		if n.Bounds.W < minVisible {
			t.Errorf("badge %q visible width %.2f < %.2f: below what a badge must stay readable at", label, n.Bounds.W, minVisible)
		}
	}
	if present == 0 {
		t.Errorf("no badge of %v present in the row", labels)
	}
	if _, ok := refBadgeRowNode(nodes, labels[0]); !ok {
		t.Errorf("first badge %q missing: it must stay visible even in the narrowest window", labels[0])
	}
}

// assertRefBadgeAX proves every badge keeps its full ref name inside this
// row's accessibility nodes — never shadowed by same-named sidebar entries —
// however it is truncated or folded on screen: a folded badge reads inside
// the "+N" pill's label, which names every folded ref and reports the exact
// folded count, and the subject reads in full as well.
func assertRefBadgeAX(t *testing.T, nodes []ui.AccessInfo, labels []string, subject string) {
	t.Helper()
	names := map[string]bool{}
	var foldLabels []string
	for _, a := range nodes {
		names[a.Name] = true
		if strings.Contains(a.Name, "more refs: ") {
			foldLabels = append(foldLabels, a.Name)
		}
	}
	foldedCount := 0
	for _, label := range labels {
		if names[label] {
			continue
		}
		foldedCount++
		folded := false
		for _, f := range foldLabels {
			if strings.Contains(f, label) {
				folded = true
				break
			}
		}
		if !folded {
			t.Errorf("badge %q missing from the row's accessibility nodes", label)
		}
	}
	if foldedCount > 0 {
		wantPrefix := fmt.Sprintf("%d more refs: ", foldedCount)
		if !slices.ContainsFunc(foldLabels, func(f string) bool { return strings.HasPrefix(f, wantPrefix) }) {
			t.Errorf("row fold labels %q lack prefix %q for %d folded refs", foldLabels, wantPrefix, foldedCount)
		}
	}
	if !names[subject] {
		t.Errorf("subject %q missing from the row's accessibility nodes", subject)
	}
}

// refBadgePillNode finds the "+N" pill of a folded row in the row's nodes.
func refBadgePillNode(nodes []ui.AccessInfo) (ui.AccessInfo, bool) {
	for _, a := range nodes {
		if len(a.Name) >= 2 && a.Name[0] == '+' {
			digits := true
			for _, r := range a.Name[1:] {
				if r < '0' || r > '9' {
					digits = false
					break
				}
			}
			if digits {
				return a, true
			}
		}
	}
	return ui.AccessInfo{}, false
}

// assertRefBadgeFoldRow proves the invariants the fix guarantees wherever
// the badges fold: the badges still showing stay inside the subject column
// with the first one visible and readable, a "+N" pill carries the rest,
// the author keeps its width and the hash stays complete, and no badge
// paints over the author column. The date is only checked for staying inside
// the row: windows narrower than the production minimum of 880 clip the
// widest rows at the window edge before any column can shrink for them.
func assertRefBadgeFoldRow(t *testing.T, h *testHarness, row ui.Rect, nodes []ui.AccessInfo, labels []string, author, hash, date string) {
	t.Helper()
	assertRefBadgesContained(t, row, nodes, labels, author, 20)
	if _, ok := refBadgePillNode(nodes); !ok {
		t.Errorf("no +N pill in the folded row; nodes=%v", nodes)
	}
	name, ok := refBadgeRowNode(nodes, author)
	if !ok {
		t.Fatalf("no author text %q in the row's nodes", author)
	}
	if name.Bounds.W < authorNameWidth*0.95 {
		t.Errorf("author name width %.2f < %.2f: the author column shrank", name.Bounds.W, authorNameWidth*0.95)
	}
	hn, ok := refBadgeRowNode(nodes, hash)
	if !ok {
		t.Fatalf("no hash text %q in the row's nodes", hash)
	}
	if hn.Bounds.W < 63 {
		t.Errorf("hash width %.2f < 63: the short hash column shrank", hn.Bounds.W)
	}
	if dn, ok := refBadgeRowNode(nodes, date); ok {
		if dn.Bounds.X < row.X-0.5 || dn.Bounds.X+dn.Bounds.W > row.X+row.W+0.5 {
			t.Errorf("date %+v escapes the row %+v", dn.Bounds, row)
		}
	} else {
		t.Errorf("no date text %q in the row's nodes", date)
	}
	assertNoSaturatedPixelsOverAuthor(t, h, nodes, author)
}

// assertNoSaturatedPixelsOverAuthor scans the author name's rectangle of the
// row for saturated pixels: the badges' branch blue, remote red and tag
// purple spread far beyond the ~40-of-255 channel spread the muted gray of
// the author text never reaches, so any badge painting over the name shows.
func assertNoSaturatedPixelsOverAuthor(t *testing.T, h *testHarness, nodes []ui.AccessInfo, author string) {
	t.Helper()
	name, ok := refBadgeRowNode(nodes, author)
	if !ok {
		t.Fatalf("no author text %q in the row's nodes", author)
	}
	img := h.ui.Image()
	x0 := int(name.Bounds.X)
	x1 := int(name.Bounds.X + name.Bounds.W)
	y0 := int(name.Bounds.Y) - 2
	y1 := int(name.Bounds.Y+name.Bounds.H) + 2
	if got := saturatedPixels(img, x0, y0, x1, y1); got != 0 {
		t.Errorf("%d saturated pixels over the author name %+v: badges paint over the author column", got, name.Bounds)
	}
}

// refBadgeDateText is the date text of a fixture commit in the list, as
// historyRelDate formats it for its spaced timestamps.
func refBadgeDateText(stamp int64) string {
	return historyRelDate(time.Unix(stamp, 0))
}

// openRefBadgeHistory builds the fixture and opens the History page of a
// harness sized to width w, returning the harness, the decorated commit's
// hash and its badge labels.
func openRefBadgeHistory(t *testing.T, name string, w int) (*testHarness, *gitRepoFixture, string, []string) {
	t.Helper()
	repo := refBadgeFixture(t, name)
	h := newTestApp(t)
	h.ui.SetSize(w, 800)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	hash := refBadgeDecoratedHash(t, repo)
	var labels []string
	for _, cm := range h.app.session.Snapshot().Commits {
		if cm.Hash == hash {
			labels = refBadgeLabels(cm)
		}
	}
	if len(labels) != 5 {
		t.Fatalf("fixture: decorated commit badges = %v, want five refs", labels)
	}
	return h, repo, hash, labels
}

// In an 880-wide window — the window's minimum width — the badges of the
// decorated commit's row shrink with an ellipsis inside the subject column
// instead of painting over the author column, the author, short hash and
// date keep their full size, and the accessibility tree reads every ref in
// full. Both the unselected row and the emphasized selected row are checked,
// their badge colors differing.
func TestHistoryRefBadgesNarrowWindow(t *testing.T) {
	h, repo, hash, labels := openRefBadgeHistory(t, "refbadges-narrow", 880)
	rowLabel := commitRowLabel(hash, refBadgeSubject)
	date := refBadgeDateText(1700000000 + 8*86400)

	// Unselected: no row is chosen before the click below.
	row, nodes := refBadgeRowAt(t, h, rowLabel)
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
	assertRefBadgeColumnsWhole(t, row, nodes, refBadgeAuthor, short7(hash), date)
	assertNoSaturatedPixelsOverAuthor(t, h, nodes, refBadgeAuthor)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)

	// Emphasized: clicking the row selects it and focuses the list, so the
	// row paints in the selection blue and the badges switch to their
	// high-contrast pills.
	clickCommitRow(t, h, hash, refBadgeSubject)
	h.drain()
	if !h.app.historyView.selection.Has(hash) {
		t.Fatalf("the decorated commit is not selected after clicking its row")
	}
	row, nodes = refBadgeRowAt(t, h, rowLabel)
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
	assertRefBadgeColumnsWhole(t, row, nodes, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)
	assertEmphasizedBadgeContrast(t, h, row, nodes, labels[0])

	_ = repo
}

// At the narrow widths the subject column cannot hold even the minimum
// widths of every badge, the trailing badges fold behind a "+N" pill rather
// than clipping mid-glyph, the pill names them all to assistive technology,
// and the first badge stays visible. Opening directly at 700 settles into
// the folded layout automatically without extra manual Frame calls.
func TestHistoryRefBadgesVeryNarrowFold(t *testing.T) {
	h, _, hash, labels := openRefBadgeHistory(t, "refbadges-fold", 700)
	rowLabel := commitRowLabel(hash, refBadgeSubject)
	date := refBadgeDateText(1700000000 + 8*86400)

	if h.ui.FramePending() {
		t.Errorf("history view still requests frames after settling at 700 wide")
	}
	row, nodes := refBadgeRowAt(t, h, rowLabel)
	assertRefBadgeFoldRow(t, h, row, nodes, labels, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)
}

// In a wide window the badges of the same row show complete — as wide as in
// an even wider window, so nothing shrank — and the subject keeps a visible
// width of its own.
func TestHistoryRefBadgesWideWindow(t *testing.T) {
	h, _, hash, labels := openRefBadgeHistory(t, "refbadges-wide", 1400)
	rowLabel := commitRowLabel(hash, refBadgeSubject)

	hWide, _, hashWide, labelsWide := openRefBadgeHistory(t, "refbadges-wider", 2000)
	if hashWide != hash {
		t.Fatalf("fixture: the same repository built twice with different hashes")
	}

	row, nodes := refBadgeRowAt(t, h, rowLabel)
	rowWide, nodesWide := refBadgeRowAt(t, hWide, rowLabel)
	for i, label := range labels {
		n, ok := refBadgeRowNode(nodes, label)
		if !ok {
			t.Errorf("badge %q missing at 1400 wide", label)
			continue
		}
		nw, ok := refBadgeRowNode(nodesWide, labelsWide[i])
		if !ok {
			t.Fatalf("badge %q missing at 2000 wide", labelsWide[i])
		}
		if n.Bounds.W < nw.Bounds.W-0.5 {
			t.Errorf("badge %q width %.2f at 1400 shrank below its full width %.2f", label, n.Bounds.W, nw.Bounds.W)
		}
	}
	subj, ok := refBadgeRowNode(nodes, refBadgeSubject)
	if !ok {
		t.Fatalf("subject missing at 1400 wide")
	}
	if subj.Bounds.W < 60 {
		t.Errorf("subject width %.2f < 60 at 1400 wide: the badges ate the subject", subj.Bounds.W)
	}
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
	_ = rowWide
}

// openRefBadgeSearch opens the commit search with the results of the
// fixture's "commit" query, all four commits matching.
func openRefBadgeSearch(t *testing.T, name string, w int) (*testHarness, *gitRepoFixture, string, []string) {
	t.Helper()
	h, repo, hash, labels := openRefBadgeHistory(t, name, w)
	openSearchView(t, h)
	submitSearchQuery(t, h, "commit")
	if got := len(searchState(h).results); got != 4 {
		t.Fatalf("fixture: search results = %q, want the four commits", searchResultSubjects(searchState(h)))
	}
	return h, repo, hash, labels
}

// The search result rows follow the same rules as the History rows: at 880
// the badges shrink with an ellipsis inside the subject column without
// covering the author column, in the unselected row as in the emphasized
// selected one.
func TestSearchRefBadgesNarrowWindow(t *testing.T) {
	h, _, hash, labels := openRefBadgeSearch(t, "refbadges-search-narrow", 880)
	rowLabel := searchRowLabel(hash, refBadgeSubject)
	date := refBadgeDateText(1700000000 + 8*86400)

	// The decorated commit is the newest, so the first result is it; the
	// search selects it on its own, but the list has no focus yet, so the
	// row is chosen without emphasis. Choose another result first so the
	// decorated row shows unselected.
	quietHash := ""
	for _, cm := range searchState(h).results {
		if cm.Subject == "quiet commit" {
			quietHash = cm.Hash
		}
	}
	if quietHash == "" {
		t.Fatalf("fixture: results missing the quiet commit")
	}
	if err := h.ui.Click(searchRowLabel(quietHash, "quiet commit")); err != nil {
		t.Fatalf("click quiet commit result: %v", err)
	}
	h.drain()

	row, nodes := refBadgeRowAt(t, h, rowLabel)
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
	assertRefBadgeColumnsWhole(t, row, nodes, refBadgeAuthor, short7(hash), date)
	assertNoSaturatedPixelsOverAuthor(t, h, nodes, refBadgeAuthor)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)

	// Emphasized: clicking the decorated row itself selects it with the list
	// focused, so the row paints in the accent and the badges switch to
	// their high-contrast pills.
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click decorated result: %v", err)
	}
	h.drain()
	row, nodes = refBadgeRowAt(t, h, rowLabel)
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
	assertRefBadgeColumnsWhole(t, row, nodes, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)
	assertEmphasizedBadgeContrast(t, h, row, nodes, labels[0])
}

// The search rows in a wide window show the badges complete, as the History
// rows do.
func TestSearchRefBadgesWideWindow(t *testing.T) {
	h, _, hash, labels := openRefBadgeSearch(t, "refbadges-search-wide", 1400)
	rowLabel := searchRowLabel(hash, refBadgeSubject)

	hWide, _, _, labelsWide := openRefBadgeSearch(t, "refbadges-search-wider", 2000)

	row, nodes := refBadgeRowAt(t, h, rowLabel)
	_, nodesWide := refBadgeRowAt(t, hWide, rowLabel)
	for i, label := range labels {
		n, ok := refBadgeRowNode(nodes, label)
		if !ok {
			t.Errorf("badge %q missing at 1400 wide", label)
			continue
		}
		nw, ok := refBadgeRowNode(nodesWide, labelsWide[i])
		if !ok {
			t.Fatalf("badge %q missing at 2000 wide", labelsWide[i])
		}
		if n.Bounds.W < nw.Bounds.W-0.5 {
			t.Errorf("badge %q width %.2f at 1400 shrank below its full width %.2f", label, n.Bounds.W, nw.Bounds.W)
		}
	}
	subj, ok := refBadgeRowNode(nodes, refBadgeSubject)
	if !ok {
		t.Fatalf("subject missing at 1400 wide")
	}
	if subj.Bounds.W < 60 {
		t.Errorf("subject width %.2f < 60 at 1400 wide: the badges ate the subject", subj.Bounds.W)
	}
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
}

// The search rows at the width below the production minimum fold the
// trailing badges behind the +N pill automatically without extra manual
// frames, without giving up the author column.
func TestSearchRefBadgesVeryNarrowFold(t *testing.T) {
	h, _, hash, labels := openRefBadgeSearch(t, "refbadges-search-fold", 700)
	rowLabel := searchRowLabel(hash, refBadgeSubject)
	date := refBadgeDateText(1700000000 + 8*86400)

	if h.ui.FramePending() {
		t.Errorf("search view still requests frames after settling at 700 wide")
	}
	row, nodes := refBadgeRowAt(t, h, rowLabel)
	assertRefBadgeFoldRow(t, h, row, nodes, labels, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)
}

// newCountingRefBadgeApp creates a test harness whose UI tester increments
// *builds on every view build so tests can distinguish automatic follow-up
// frames on resize/mount from quiet frames that must run exactly once.
func newCountingRefBadgeApp(t *testing.T, w int) (*testHarness, *int) {
	t.Helper()
	storePath := filepath.Join(t.TempDir(), "repositories.json")
	s, err := store.Open(storePath)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	q := newUIQueue()
	t.Cleanup(q.releaseAllAndWait)
	a := newApp(s)
	a.postFn = q.post
	a.spawnFn = q.spawn

	builds := 0
	baseView := instantView(a.view)
	h := &testHarness{
		t:     t,
		app:   a,
		store: s,
		ui: ui.NewTester(func(c *ui.Context) {
			builds++
			baseView(c)
		}, w, 800),
		queue: q,
	}
	h.ui.Frame()
	return h, &builds
}

// assertEmphasizedBadgeContrast verifies that the named badge or "+N" pill
// on an emphasized selection row paints a pill distinct from the selection
// fill and text reaching WCAG AA (4.5:1) against that pill on rendered
// pixels at 2x scale.
func assertEmphasizedBadgeContrast(t *testing.T, h *testHarness, row ui.Rect, nodes []ui.AccessInfo, badgeName string) {
	t.Helper()
	h.ui.SetScale(2)
	defer h.ui.SetScale(1)
	h.ui.Frame()

	node, ok := refBadgeRowNode(nodes, badgeName)
	if !ok {
		t.Fatalf("badge %q missing from emphasized row nodes", badgeName)
	}
	img := copyImage(h.ui.Image())
	const scale = float32(2)
	rowBg := dominantColor(img, dipRectToPixels(img, row, scale))
	pillX := int((node.Bounds.X - 3) * scale)
	pillY := int((node.Bounds.Y + node.Bounds.H/2) * scale)
	pill := img.RGBAAt(pillX, pillY)
	if d := maxChannelDiff(pill, rowBg); d < 25 {
		t.Errorf("emphasized badge %q pill %+v merges into row fill %+v (channel diff %d < 25)", badgeName, pill, rowBg, d)
	}
	if peak := peakContrastIn(img, node.Bounds, scale, pill); peak < 4.5 {
		t.Errorf("emphasized badge %q peak contrast %.2f against pill %+v, want >= 4.5", badgeName, peak, pill)
	}
}

// Resizing a settled window from wide to narrow or scrolling a previously
// unmounted decorated row into view requests the follow-up frame needed for
// previous-frame width folding without manual Frame calls, and settles
// cleanly so subsequent quiet frames build exactly once.
func TestHistoryRefBadgesSettleOnResizeAndScroll(t *testing.T) {
	// Part 1: resize 1400 -> 700 -> 1400 with no manual Frame calls in between.
	repo := refBadgeFixture(t, "refbadges-resize-settle")
	h, builds := newCountingRefBadgeApp(t, 1400)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	hash := refBadgeDecoratedHash(t, repo)
	var labels []string
	for _, cm := range h.app.session.Snapshot().Commits {
		if cm.Hash == hash {
			labels = refBadgeLabels(cm)
		}
	}
	rowLabel := commitRowLabel(hash, refBadgeSubject)
	if _, nodes := refBadgeRowAt(t, h, rowLabel); len(labels) != 5 {
		t.Fatalf("fixture: labels = %v, want 5", labels)
	} else if _, hasPill := refBadgePillNode(nodes); hasPill {
		t.Fatalf("unexpected +N pill at 1400 wide")
	}

	beforeResize := *builds
	h.ui.SetSize(700, 800)
	if *builds-beforeResize < 2 {
		t.Errorf("SetSize 1400->700 ran %d build(s), want >= 2 so the fold updates after layout", *builds-beforeResize)
	}
	if h.ui.FramePending() {
		t.Errorf("FramePending is true after SetSize 1400->700 settled")
	}
	row, nodes := refBadgeRowAt(t, h, rowLabel)
	date := refBadgeDateText(1700000000 + 8*86400)
	assertRefBadgeFoldRow(t, h, row, nodes, labels, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)

	// Quiet frame after resize must run exactly one build and ask for no more.
	beforeQuiet := *builds
	h.ui.Frame()
	if got := *builds - beforeQuiet; got != 1 {
		t.Errorf("quiet Frame after resize ran %d builds, want 1", got)
	}
	if h.ui.FramePending() {
		t.Errorf("FramePending is true after quiet Frame")
	}

	// Resizing back to 1400 unfolds automatically without manual Frame calls.
	h.ui.SetSize(1400, 800)
	if h.ui.FramePending() {
		t.Errorf("FramePending is true after SetSize 700->1400 settled")
	}
	_, nodes = refBadgeRowAt(t, h, rowLabel)
	if _, hasPill := refBadgePillNode(nodes); hasPill {
		t.Errorf("unexpected +N pill after resizing back to 1400")
	}
	assertRefBadgeAX(t, nodes, labels, refBadgeSubject)

	// Part 2: scroll a previously unmounted decorated row into view at 700.
	scrollRepo := newGitRepo(t, "refbadges-scroll-settle")
	commits := make([]refBadgeFixtureCommit, 60)
	for i := range commits {
		commits[i] = refBadgeFixtureCommit{
			author:  refBadgeAuthor,
			subject: fmt.Sprintf("scroll commit %02d", i),
			stamp:   1700000000 + int64(i)*86400,
		}
	}
	fastImportRefBadges(t, scrollRepo, commits)
	oldest := strings.TrimSpace(scrollRepo.Git("rev-list", "--max-parents=0", "HEAD"))
	scrollRepo.Git("branch", "old-alpha-long-branch", oldest)
	scrollRepo.Git("branch", "old-beta-long-branch", oldest)
	scrollRepo.Git("branch", "old-gamma-long-branch", oldest)
	scrollRepo.Git("tag", "v0.1.0-old-long-release-tag", oldest)
	scrollRepo.Git("update-ref", "refs/remotes/origin/old-upstream-long", oldest)

	hs, sBuilds := newCountingRefBadgeApp(t, 700)
	openHistoryPage(t, hs, scrollRepo.StoreRepo())
	hs.drain()
	oldRowLabel := commitRowLabel(oldest, "scroll commit 00")
	if _, ok := hs.ui.Access(oldRowLabel); ok {
		t.Fatalf("fixture: oldest commit row should start offscreen before scrolling")
	}
	var oldLabels []string
	for _, cm := range hs.app.session.Snapshot().Commits {
		if cm.Hash == oldest {
			oldLabels = refBadgeLabels(cm)
		}
	}
	if len(oldLabels) != 5 {
		t.Fatalf("fixture: oldest commit badges = %v, want 5", oldLabels)
	}

	scrollHistoryStep(t, hs, 3000)
	if hs.ui.FramePending() {
		t.Errorf("FramePending is true after scrolling new row into view")
	}
	oldRow, oldNodes := refBadgeRowAt(t, hs, oldRowLabel)
	assertRefBadgeFoldRow(t, hs, oldRow, oldNodes, oldLabels, refBadgeAuthor, short7(oldest), refBadgeDateText(1700000000))
	assertRefBadgeAX(t, oldNodes, oldLabels, "scroll commit 00")

	beforeScrollQuiet := *sBuilds
	hs.ui.Frame()
	if got := *sBuilds - beforeScrollQuiet; got != 1 {
		t.Errorf("quiet Frame after scroll ran %d builds, want 1", got)
	}
	if hs.ui.FramePending() {
		t.Errorf("FramePending is true after quiet Frame following scroll")
	}
}

// At an intermediate width where a long subject is visibly truncated with
// an ellipsis, every ref badge must still render at its full natural width
// without shrinking or ellipsizing, in both History and search rows, and
// short badges must not be stretched past their natural width.
func TestHistoryRefBadgesIntermediateWidthNoEllipsis(t *testing.T) {
	const longSubject = "Refactor commit graph lane assignment to preserve branch colors across octopus merges and very long repository histories"
	const shortTag = "v1"

	buildRepo := func(name string) (*gitRepoFixture, string) {
		repo := newGitRepo(t, name)
		fastImportRefBadges(t, repo, []refBadgeFixtureCommit{
			{author: "Branchline Test", subject: "base commit", stamp: 1700000000},
			{author: refBadgeAuthor, subject: longSubject, stamp: 1700000000 + 8*86400},
		})
		repo.CreateTag(refBadgeTag)
		repo.CreateTag(shortTag)
		repo.Git("checkout", "-b", refBadgeCurrentBranch)
		return repo, refBadgeDecoratedHash(t, repo)
	}

	repoMid, hash := buildRepo("refbadges-mid")
	repoWide, _ := buildRepo("refbadges-mid-wide")

	hMid := newTestApp(t)
	hMid.ui.SetSize(1050, 800)
	openHistoryPage(t, hMid, repoMid.StoreRepo())
	hMid.drain()

	hWide := newTestApp(t)
	hWide.ui.SetSize(2000, 800)
	openHistoryPage(t, hWide, repoWide.StoreRepo())
	hWide.drain()

	var labels []string
	for _, cm := range hMid.app.session.Snapshot().Commits {
		if cm.Hash == hash {
			labels = refBadgeLabels(cm)
		}
	}
	if len(labels) != 4 {
		t.Fatalf("fixture: labels = %v, want 4", labels)
	}

	checkIntermediate := func(view string, hM, hW *testHarness, rowLabel string) {
		t.Helper()
		_, nodesM := refBadgeRowAt(t, hM, rowLabel)
		_, nodesW := refBadgeRowAt(t, hW, rowLabel)
		subjM, ok := refBadgeRowNode(nodesM, longSubject)
		if !ok {
			t.Fatalf("%s: subject missing at 1050 wide", view)
		}
		subjW, ok := refBadgeRowNode(nodesW, longSubject)
		if !ok {
			t.Fatalf("%s: subject missing at 2000 wide", view)
		}
		if subjM.Bounds.W <= 20 || subjM.Bounds.W >= subjW.Bounds.W*0.5 {
			t.Fatalf("%s: subject at 1050 wide has width %.2f (wide %.2f), want truncated yet visible", view, subjM.Bounds.W, subjW.Bounds.W)
		}
		if _, hasPill := refBadgePillNode(nodesM); hasPill {
			t.Errorf("%s: unexpected +N pill while subject still has %.2f DIP", view, subjM.Bounds.W)
		}
		for _, label := range labels {
			nm, ok := refBadgeRowNode(nodesM, label)
			if !ok {
				t.Errorf("%s: badge %q missing at 1050 wide", view, label)
				continue
			}
			nw, ok := refBadgeRowNode(nodesW, label)
			if !ok {
				t.Fatalf("%s: badge %q missing at 2000 wide", view, label)
			}
			if diff := nw.Bounds.W - nm.Bounds.W; diff > 0.5 || diff < -0.5 {
				t.Errorf("%s: badge %q width %.2f at 1050 differs from natural width %.2f (diff %.2f)", view, label, nm.Bounds.W, nw.Bounds.W, diff)
			}
		}
		assertRefBadgeAX(t, nodesM, labels, longSubject)
	}

	checkIntermediate("history", hMid, hWide, commitRowLabel(hash, longSubject))

	// Same check on search results at 1050 wide.
	openSearchView(t, hMid)
	submitSearchQuery(t, hMid, "Refactor")
	openSearchView(t, hWide)
	submitSearchQuery(t, hWide, "Refactor")
	checkIntermediate("search", hMid, hWide, searchRowLabel(hash, longSubject))
}

// The "+N" overflow pill meets WCAG AA text contrast (4.5:1) in both light
// and dark themes on ordinary rows, unfocused selected rows, emphasized
// selected rows, and inactive-window selection rows, verified both by
// palette math and on rendered pixels.
func TestRefBadgeFoldPillContrast(t *testing.T) {
	inactiveFill := ui.Hex("#737373")
	for theme, p := range palettes() {
		surfPressed := overOp(p.press, p.surface)
		unBg, unFg := refBadgeFoldColors(p, false)
		emBg, emFg := refBadgeFoldColors(p, true)
		var pairs []contrastPair
		for _, bgCase := range []struct {
			name string
			base ui.Color
			bg   ui.Color
			fg   ui.Color
		}{
			{"unselected +N on bg", p.bg, unBg, unFg},
			{"unfocused selected +N on SurfacePressed", surfPressed, unBg, unFg},
			{"emphasized +N on listSelected", p.listSelected, emBg, emFg},
			{"inactive emphasized +N on #737373", inactiveFill, emBg, emFg},
		} {
			compBg := overOp(bgCase.bg, bgCase.base)
			compFg := overOp(bgCase.fg, compBg)
			pairs = append(pairs, contrastPair{
				name: bgCase.name,
				fg:   compFg,
				bg:   compBg,
				min:  4.6,
				use:  "refBadgeFoldColors",
			})
		}
		checkContrastPairs(t, theme, pairs)
	}

	// Rendered pixel check on emphasized folded History rows (light and dark).
	for _, tc := range []struct {
		name string
		dark bool
	}{{"light", false}, {"dark", true}} {
		h, _, hash, _ := openRefBadgeHistory(t, "refbadges-pill-"+tc.name, 700)
		h.ui.SetDark(tc.dark)
		clickCommitRow(t, h, hash, refBadgeSubject)
		h.drain()
		rowLabel := commitRowLabel(hash, refBadgeSubject)
		row, nodes := refBadgeRowAt(t, h, rowLabel)
		pill, ok := refBadgePillNode(nodes)
		if !ok {
			t.Fatalf("%s history: no +N pill on emphasized 700-wide row", tc.name)
		}
		assertEmphasizedBadgeContrast(t, h, row, nodes, pill.Name)
	}

	// Rendered pixel check on emphasized folded Search row.
	hs, _, shash, _ := openRefBadgeSearch(t, "refbadges-search-pill", 700)
	sRowLabel := searchRowLabel(shash, refBadgeSubject)
	if err := hs.ui.Click(sRowLabel); err != nil {
		t.Fatalf("click decorated search result: %v", err)
	}
	hs.drain()
	sRow, sNodes := refBadgeRowAt(t, hs, sRowLabel)
	sPill, ok := refBadgePillNode(sNodes)
	if !ok {
		t.Fatalf("search: no +N pill on emphasized 700-wide row")
	}
	assertEmphasizedBadgeContrast(t, hs, sRow, sNodes, sPill.Name)
}

// At 700 wide, ten consecutive frames in both History and search keep the
// exact same fold count and visible badges without oscillating or requesting
// extra redraws.
func TestHistoryRefBadgesStableTenFramesAtVeryNarrow(t *testing.T) {
	checkStable := func(view string, h *testHarness, builds *int, rowLabel string, labels []string) {
		t.Helper()
		snapshot := func() ([]string, string, string) {
			_, nodes := refBadgeRowAt(t, h, rowLabel)
			var shown []string
			for _, label := range labels {
				if _, ok := refBadgeRowNode(nodes, label); ok {
					shown = append(shown, label)
				}
			}
			pill, ok := refBadgePillNode(nodes)
			if !ok {
				t.Fatalf("%s: expected +N pill at 700 wide", view)
			}
			foldLabel := ""
			for _, n := range nodes {
				if strings.Contains(n.Name, "more refs: ") {
					foldLabel = n.Name
					break
				}
			}
			return shown, pill.Name, foldLabel
		}

		wantShown, wantPill, wantFoldLabel := snapshot()
		for frame := 1; frame <= 10; frame++ {
			before := *builds
			h.ui.Frame()
			if got := *builds - before; got != 1 {
				t.Fatalf("%s frame %d: ran %d builds, want 1 (continuous redraw)", view, frame, got)
			}
			if h.ui.FramePending() {
				t.Fatalf("%s frame %d: FramePending is true", view, frame)
			}
			gotShown, gotPill, gotFoldLabel := snapshot()
			if !slices.Equal(gotShown, wantShown) || gotPill != wantPill || gotFoldLabel != wantFoldLabel {
				t.Fatalf("%s frame %d oscillated: got shown=%v pill=%q fold=%q, want shown=%v pill=%q fold=%q",
					view, frame, gotShown, gotPill, gotFoldLabel, wantShown, wantPill, wantFoldLabel)
			}
		}
	}

	repo := refBadgeFixture(t, "refbadges-stable-10")
	h, builds := newCountingRefBadgeApp(t, 700)
	openHistoryPage(t, h, repo.StoreRepo())
	h.drain()
	hash := refBadgeDecoratedHash(t, repo)
	var labels []string
	for _, cm := range h.app.session.Snapshot().Commits {
		if cm.Hash == hash {
			labels = refBadgeLabels(cm)
		}
	}
	checkStable("history", h, builds, commitRowLabel(hash, refBadgeSubject), labels)

	openSearchView(t, h)
	submitSearchQuery(t, h, "commit")
	checkStable("search", h, builds, searchRowLabel(hash, refBadgeSubject), labels)
}

// refBadgeFold folds nothing before a width is measured (avail <= 0), handles
// empty badge lists, and always keeps at least the first badge however narrow
// the column gets.
func TestRefBadgeFoldBounds(t *testing.T) {
	if got := refBadgeFold(0, 100); got != 0 {
		t.Errorf("refBadgeFold(0, 100) = %d, want 0", got)
	}
	if got := refBadgeFold(5, 0); got != 5 {
		t.Errorf("refBadgeFold(5, 0) = %d, want 5 (unmeasured first frame must not fold)", got)
	}
	if got := refBadgeFold(5, -10); got != 5 {
		t.Errorf("refBadgeFold(5, -10) = %d, want 5", got)
	}
	if got := refBadgeFold(5, 10); got != 1 {
		t.Errorf("refBadgeFold(5, 10) = %d, want 1 (first badge must always stay)", got)
	}
	if got := refBadgeFold(5, 50); got != 1 {
		t.Errorf("refBadgeFold(5, 50) = %d, want 1", got)
	}
	if got := refBadgeFold(5, 250); got != 5 {
		t.Errorf("refBadgeFold(5, 250) = %d, want 5 (all minimum widths fit)", got)
	}
}
