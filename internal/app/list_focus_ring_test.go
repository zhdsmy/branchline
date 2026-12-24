package app

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// focusRingWidth is how wide, in points, the focus ring of a list shows along
// each of its sides.
type focusRingWidth struct {
	left, top, right, bottom float32
}

// listHolding returns the bounds of the list that shows the row labeled
// rowLabel: several lists of the app carry no name of their own.
func listHolding(t *testing.T, h *testHarness, rowLabel string) ui.Rect {
	t.Helper()
	row, ok := h.ui.Find(rowLabel)
	if !ok {
		t.Fatalf("row %q not found; texts=%q", rowLabel, h.ui.Texts())
	}
	x, y := row.X+row.W/2, row.Y+row.H/2
	var best ui.Rect
	for _, info := range h.ui.AccessAll() {
		b := info.Bounds
		if info.Role != ui.RoleList || x < b.X || x > b.X+b.W || y < b.Y || y > b.Y+b.H {
			continue
		}
		if best.W == 0 || b.W*b.H < best.W*best.H {
			best = b
		}
	}
	if best.W == 0 {
		t.Fatalf("no list holds row %q", rowLabel)
	}
	return best
}

// measureFocusRing focuses the list of rowLabel with the mouse and then with
// the keyboard. Only the second focus shows the ring, so the pixels that
// differ between the two frames are the ring.
func measureFocusRing(t *testing.T, h *testHarness, rowLabel string) focusRingWidth {
	t.Helper()
	const scale = 2
	h.ui.SetScale(scale)
	h.ui.SetWindowActive(true)
	h.ui.SetDark(false)
	if err := h.ui.Click(rowLabel); err != nil {
		t.Fatalf("click row %q: %v\ntexts=%q", rowLabel, err, h.ui.Texts())
	}
	h.drain()
	capture := func(how string) *image.RGBA {
		t.Helper()
		h.ui.Move(2, 2)
		settleFrame(h.ui)
		if !h.ui.Focused(rowLabel) {
			t.Fatalf("the list of %q does not have the focus after %s", rowLabel, how)
		}
		return copyImage(h.ui.Image())
	}
	plain := capture("the click")
	h.ui.Key(0, ui.KeyTab)
	h.ui.Key(ui.Shift, ui.KeyTab)
	h.drain()
	ringed := capture("Tab and Shift+Tab")

	list := listHolding(t, h, rowLabel)
	// The corners are round; leave them out.
	const corner, reach = 8, 4
	x0, x1 := int((list.X+corner)*scale), int((list.X+list.W-corner)*scale)
	y0, y1 := int((list.Y+corner)*scale), int((list.Y+list.H-corner)*scale)
	// The chosen line of a file's content has the ring's own color, which
	// hides the ring over it.
	accent := rgba8(lightPalette().accent)
	covered := func(x, y int) bool {
		return image.Pt(x, y).In(plain.Bounds()) &&
			(plain.RGBAAt(x, y) != ringed.RGBAAt(x, y) || colorNear(ringed.RGBAAt(x, y), accent))
	}
	// The lines beside and inside an edge that the ring covers from end to end.
	width := func(edge float32, from, to int, at func(line, pos int) image.Point) float32 {
		lines := 0
		for line := int((edge - reach) * scale); line < int((edge+reach)*scale); line++ {
			n := 0
			for pos := from; pos < to; pos++ {
				if p := at(line, pos); covered(p.X, p.Y) {
					n++
				}
			}
			if float64(n) >= 0.95*float64(to-from) {
				lines++
			}
		}
		return float32(lines) / scale
	}
	column := func(x, y int) image.Point { return image.Pt(x, y) }
	row := func(y, x int) image.Point { return image.Pt(x, y) }
	return focusRingWidth{
		left:   width(list.X, y0, y1, column),
		top:    width(list.Y, x0, x1, row),
		right:  width(list.X+list.W, y0, y1, column),
		bottom: width(list.Y+list.H, x0, x1, row),
	}
}

// The ring around a list with the keyboard focus shows whole, 2 points wide,
// on all four sides. Most of these lists fill their pane, which clips what
// goes past its edge.
func TestListFocusRingShowsOnAllSides(t *testing.T) {
	check := func(t *testing.T, h *testHarness, rowLabel string) {
		t.Helper()
		got := measureFocusRing(t, h, rowLabel)
		t.Logf("ring of the list of %q: %+v", rowLabel, got)
		for side, width := range map[string]float32{"left": got.left, "top": got.top, "right": got.right, "bottom": got.bottom} {
			if width < 2 {
				t.Errorf("the ring of the list of %q shows %v points wide on the %s side, want 2", rowLabel, width, side)
			}
		}
	}

	t.Run("history", func(t *testing.T) {
		repo := newGitRepo(t, "ring-history")
		repo.CommitFile("base.txt", "base\n", "base commit")
		tip := repo.CommitFile("ring.txt", "ring\n", "ring tip")
		h := newTestApp(t)
		openHistoryPage(t, h, repo.StoreRepo())
		check(t, h, commitRowLabel(tip, "ring tip"))
		check(t, h, fileRowLabel("ring.txt"))

		mustClick(t, h, "Show as Tree")
		h.ui.Frame()
		check(t, h, fileRowLabel("ring.txt"))

		clickHistoryFilesView(t, h, "All Files")
		h.drain()
		check(t, h, fileRowLabel("ring.txt"))
		check(t, h, "Line 1")
	})

	t.Run("search", func(t *testing.T) {
		repo := newGitRepo(t, "ring-search")
		hit := repo.CommitFile("ring.txt", "ring\n", "ring search target")
		h := newTestApp(t)
		openHistoryPage(t, h, repo.StoreRepo())
		openSearchView(t, h)
		submitSearchQuery(t, h, "ring search target")
		check(t, h, searchRowLabel(hit, "ring search target"))
	})

	t.Run("file inspector", func(t *testing.T) {
		repo, fx := lineHistoryDiffFixture(t, "ring-inspector")
		h := newTestApp(t)
		h.openRepo(repo.StoreRepo())
		h.drain()
		h.app.openLineHistoryAt(pageChanges, "demo.txt", fx.c2, 5, 6)
		h.drain()
		check(t, h, "Line History Commit "+short7(fx.c2)+" revise demo")
		clickHistoryFilesView(t, h, "Blame")
		h.drain()
		check(t, h, "Blame Line 1")
	})

	t.Run("file history", func(t *testing.T) {
		repo := newGitRepo(t, "ring-filehist")
		tip := repo.CommitFile("ring.txt", "ring\n", "ring file commit")
		repo.WriteFile("ring.txt", "ring\nmore\n")
		h := openChangesHarness(t, repo)
		chooseFileMenuItem(t, h, "Unstaged ring.txt", "File History…")
		h.drain()
		check(t, h, fileCommitRowLabel(tip, "ring file commit"))
	})

	t.Run("reflog", func(t *testing.T) {
		repo, _, _ := reflogAppFixture(t, "ring-reflog")
		h := openReflogHarness(t, repo)
		check(t, h, reflogRowLabel("HEAD@{2}", "commit: drop me", "drop me"))
	})

	t.Run("gitignore templates", func(t *testing.T) {
		h := openChangesHarness(t, gitignoreTemplateFixture(t, "ring-gitignore"))
		openGitignoreTemplateThroughMenu(t, h)
		h.drain()
		check(t, h, "Template C++")
	})

	t.Run("server folders", func(t *testing.T) {
		root := t.TempDir()
		for _, name := range []string{"alpha", "beta"} {
			if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		h := newTestApp(t)
		h.app.openRepoFn = func(meta store.Repo) *git.Repo {
			return git.New(&git.LocalExecutor{Dir: meta.Path})
		}
		sshBrowseOpenDialog(t, h, "ssh://alice@example.test:2222"+root, "")
		h.drain()
		sshBrowseAssertListed(t, h)
		check(t, h, "beta")
	})
}
