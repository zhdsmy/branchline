package app

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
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
		if a.Bounds.H > row.H {
			continue
		}
		if a.Bounds.Y < row.Y-1 || a.Bounds.Y > row.Y+row.H+1 {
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
			t.Errorf("badge %q visible width %.2f < %.2f: the badge was clipped instead of shrinking with an ellipsis", label, n.Bounds.W, minVisible)
		}
	}
	if present == 0 {
		t.Errorf("no badge of %v present in the row", labels)
	}
	if _, ok := refBadgeRowNode(nodes, labels[0]); !ok {
		t.Errorf("first badge %q missing: it must stay visible even in the narrowest window", labels[0])
	}
}

// assertRefBadgeAX proves every badge keeps its full ref name in the
// accessibility tree however it is truncated or folded on screen — a folded
// badge reads inside the "+N" pill's label, which names them all — and that
// the subject reads in full as well.
func assertRefBadgeAX(t *testing.T, h *testHarness, labels []string, subject string) {
	t.Helper()
	names := map[string]bool{}
	var foldLabels []string
	for _, a := range h.ui.AccessAll() {
		names[a.Name] = true
		if strings.Contains(a.Name, "more refs: ") {
			foldLabels = append(foldLabels, a.Name)
		}
	}
	for _, label := range labels {
		if names[label] {
			continue
		}
		folded := false
		for _, f := range foldLabels {
			if strings.Contains(f, label) {
				folded = true
				break
			}
		}
		if !folded {
			t.Errorf("badge %q missing from the accessibility tree", label)
		}
	}
	if !names[subject] {
		t.Errorf("subject %q missing from the accessibility tree", subject)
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
	assertRefBadgeAX(t, h, labels, refBadgeSubject)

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
	assertRefBadgeAX(t, h, labels, refBadgeSubject)

	_ = repo
}

// At the narrow widths the subject column cannot hold even the minimum
// widths of every badge, the trailing badges fold behind a "+N" pill rather
// than clipping mid-glyph, the pill names them all to assistive technology,
// and the first badge stays visible. The window here is narrower than the
// production minimum of 880 on purpose: it is the only way to reach the
// fold.
func TestHistoryRefBadgesVeryNarrowFold(t *testing.T) {
	h, _, hash, labels := openRefBadgeHistory(t, "refbadges-fold", 700)
	rowLabel := commitRowLabel(hash, refBadgeSubject)
	date := refBadgeDateText(1700000000 + 8*86400)

	// The fold reads the subject column's width of the frame before, so give
	// it the extra frames a resize needs to settle.
	h.ui.Frame()
	h.ui.Frame()

	row, nodes := refBadgeRowAt(t, h, rowLabel)
	assertRefBadgeFoldRow(t, h, row, nodes, labels, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, h, labels, refBadgeSubject)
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
	assertRefBadgeAX(t, h, labels, refBadgeSubject)

	// Emphasized: clicking the decorated row itself selects it with the list
	// focused, so the row paints in the accent.
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click decorated result: %v", err)
	}
	h.drain()
	row, nodes = refBadgeRowAt(t, h, rowLabel)
	assertRefBadgesContained(t, row, nodes, labels, refBadgeAuthor, 20)
	assertRefBadgeColumnsWhole(t, row, nodes, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, h, labels, refBadgeSubject)
}

// The search rows in a wide window show the badges complete, as the History
// rows do.
func TestSearchRefBadgesWideWindow(t *testing.T) {
	h, _, hash, labels := openRefBadgeSearch(t, "refbadges-search-wide", 1400)
	rowLabel := searchRowLabel(hash, refBadgeSubject)

	row, nodes := refBadgeRowAt(t, h, rowLabel)
	for _, label := range labels {
		n, ok := refBadgeRowNode(nodes, label)
		if !ok {
			t.Errorf("badge %q missing at 1400 wide", label)
			continue
		}
		if n.Bounds.W < 20 {
			t.Errorf("badge %q width %.2f at 1400 wide is not its complete width", label, n.Bounds.W)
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
// trailing badges behind the +N pill as the History rows do, without giving
// up the author column.
func TestSearchRefBadgesVeryNarrowFold(t *testing.T) {
	h, _, hash, labels := openRefBadgeSearch(t, "refbadges-search-fold", 700)
	rowLabel := searchRowLabel(hash, refBadgeSubject)
	date := refBadgeDateText(1700000000 + 8*86400)

	h.ui.Frame()
	h.ui.Frame()

	row, nodes := refBadgeRowAt(t, h, rowLabel)
	assertRefBadgeFoldRow(t, h, row, nodes, labels, refBadgeAuthor, short7(hash), date)
	assertRefBadgeAX(t, h, labels, refBadgeSubject)
}
