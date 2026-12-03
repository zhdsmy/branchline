package app

// End-to-end tests of the window's folder drop: a folder dragged in from
// another app and dropped anywhere in the window goes through the same
// add-and-open flow as Add Local Repository — a subdirectory reduces to
// its repository root, an already listed repository only switches, a
// folder outside any repository opens the not-a-git notice, and anything
// that is not exactly one folder is refused with a toast. While files
// hover the window shows an accent border; with a dialog open the drop
// target is suspended.

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/zhdsmy/branchline/internal/store"
)

// dropCenter is a point over the main area of the 1200x800 test window:
// the outermost row is the drop target, so a drop there reaches it from
// whatever page content sits underneath.
const (
	dropCenterX = 600
	dropCenterY = 400
)

// resolvedRoot is the repository root git reports for dir: rev-parse
// resolves the macOS /var symlink of the temporary directories.
func resolvedRoot(t *testing.T, dir string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve %q: %v", dir, err)
	}
	return root
}

// A repository's root dropped on the empty window is added to the list
// and opened: the empty state takes the drop like any other page.
func TestRepoDropRootAddsAndOpens(t *testing.T) {
	repo := newGitRepo(t, "drop-root")
	hash := repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	if h.app.session.HasRepo() {
		t.Fatal("the harness opened a repository — the empty-state premise is gone")
	}
	if !h.ui.DropFiles(dropCenterX, dropCenterY, repo.Path()) {
		t.Fatal("the window did not take the dropped folder")
	}
	h.drain()

	wantRoot := resolvedRoot(t, repo.Path())
	if !h.app.session.HasRepo() {
		t.Fatalf("no repository open after the drop; texts=%q", h.ui.Texts())
	}
	if got := h.app.session.Meta().Path; got != wantRoot {
		t.Fatalf("opened path = %q, want repository root %q", got, wantRoot)
	}
	if got := h.app.session.Snapshot().Status.Head; got != hash {
		t.Fatalf("HEAD = %q, want %q", got, hash)
	}
	repos := h.store.Repos()
	if len(repos) != 1 || repos[0].Path != wantRoot {
		t.Fatalf("store repos = %+v, want one entry at %q", repos, wantRoot)
	}
}

// A subdirectory of a repository dropped on the window adds and opens
// the repository's root, exactly as choosing the subdirectory in the
// Add Local Repository picker does.
func TestRepoDropSubfolderAddsRoot(t *testing.T) {
	repo := newGitRepo(t, "drop-sub")
	repo.CommitFile("sub/dir/file.txt", "x\n", "sub commit")
	sub := filepath.Join(repo.Path(), "sub", "dir")

	h := newTestApp(t)
	if !h.ui.DropFiles(dropCenterX, dropCenterY, sub) {
		t.Fatal("the window did not take the dropped subfolder")
	}
	h.drain()

	wantRoot := resolvedRoot(t, repo.Path())
	if !h.app.session.HasRepo() {
		t.Fatalf("no repository open after dropping %q", sub)
	}
	if got := h.app.session.Meta().Path; got != wantRoot {
		t.Fatalf("opened path = %q, want the repository root %q, not the dropped subfolder", got, wantRoot)
	}
	if repos := h.store.Repos(); len(repos) != 1 || repos[0].Path != wantRoot {
		t.Fatalf("store repos = %+v, want one entry at the root %q", repos, wantRoot)
	}
}

// A folder whose repository is already in the list is not added again:
// the drop only switches to it.
func TestRepoDropAlreadyListedNoDuplicate(t *testing.T) {
	listed := newGitRepo(t, "drop-listed")
	listed.CommitFile("a.txt", "one\n", "listed commit")
	other := newGitRepo(t, "drop-other")
	other.CommitFile("b.txt", "two\n", "other commit")

	// Every path the store lists went through rev-parse on its way in, so
	// the seed is the resolved root the store would really hold — the same
	// form the drop's root reduction produces.
	listedRoot := resolvedRoot(t, listed.Path())
	h := newTestApp(t, store.Repo{Kind: store.Local, Path: listedRoot, Name: "drop-listed"})
	h.openRepo(other.StoreRepo())
	h.drain()
	if got := h.app.session.Meta().Name; got != "drop-other" {
		t.Fatalf("active before the drop = %q, want drop-other", got)
	}
	before := len(h.store.Repos())

	if !h.ui.DropFiles(dropCenterX, dropCenterY, listed.Path()) {
		t.Fatal("the window did not take the dropped listed folder")
	}
	h.drain()

	if got := h.app.session.Meta().Name; got != "drop-listed" {
		t.Fatalf("active after the drop = %q, want the dropped drop-listed", got)
	}
	repos := h.store.Repos()
	if len(repos) != before {
		t.Fatalf("store holds %d entries after dropping a listed repository, want unchanged %d: %+v", len(repos), before, repos)
	}
	count := 0
	for _, r := range repos {
		if r.Name == "drop-listed" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("drop-listed appears %d times in the list, want exactly 1: %+v", count, repos)
	}
}

// A folder outside any repository opens the not-a-git notice naming the
// dropped folder itself, adds nothing and opens nothing.
func TestRepoDropNotGitOpensNotice(t *testing.T) {
	notGit := t.TempDir()

	h := newTestApp(t)
	if !h.ui.DropFiles(dropCenterX, dropCenterY, notGit) {
		t.Fatal("the window did not take the dropped folder")
	}
	h.drain()

	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("not-a-git notice missing; texts=%q", h.ui.Texts())
	}
	st := h.app.reposUI()
	if !st.notGitOpen {
		t.Fatal("the not-a-git notice state is not open")
	}
	if st.notGitDir != notGit {
		t.Fatalf("notice dir = %q, want the dropped folder %q", st.notGitDir, notGit)
	}
	if !h.ui.HasText(notGit) {
		t.Fatalf("the notice does not name the dropped folder %q; texts=%q", notGit, h.ui.Texts())
	}
	if len(h.store.Repos()) != 0 {
		t.Fatalf("the store gained an entry for a non-git folder: %+v", h.store.Repos())
	}
	if h.app.session.HasRepo() {
		t.Fatal("a repository opened for a non-git folder")
	}
}

// Dropping a plain file — not a folder — adds nothing and answers with
// the drop-a-folder toast.
func TestRepoDropFileToasts(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(file, []byte("not a folder\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := newTestApp(t)
	if !h.ui.DropFiles(dropCenterX, dropCenterY, file) {
		t.Fatal("the window did not take the dropped file")
	}
	h.drain()

	if !h.ui.HasText("Drop a folder to add it as a repository.") {
		t.Fatalf("drop-a-folder toast missing; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != 0 {
		t.Fatalf("the store gained an entry for a plain file: %+v", h.store.Repos())
	}
	if h.app.session.HasRepo() {
		t.Fatal("a repository opened for a plain file")
	}
	if h.ui.HasText("Not a Git Repository") {
		t.Fatal("a plain file opened the not-a-git notice")
	}
}

// Dropping several folders at once adds none of them and answers with
// the one-at-a-time toast.
func TestRepoDropMultipleToasts(t *testing.T) {
	first := newGitRepo(t, "drop-multi-a")
	first.CommitFile("a.txt", "one\n", "commit a")
	second := newGitRepo(t, "drop-multi-b")
	second.CommitFile("b.txt", "two\n", "commit b")

	h := newTestApp(t)
	if !h.ui.DropFiles(dropCenterX, dropCenterY, first.Path(), second.Path()) {
		t.Fatal("the window did not take the dropped folders")
	}
	h.drain()

	if !h.ui.HasText("Drop one folder at a time.") {
		t.Fatalf("one-at-a-time toast missing; texts=%q", h.ui.Texts())
	}
	if len(h.store.Repos()) != 0 {
		t.Fatalf("the store gained entries for a multi-folder drop: %+v", h.store.Repos())
	}
	if h.app.session.HasRepo() {
		t.Fatal("a repository opened for a multi-folder drop")
	}
}

// Files dragged over the window paint a 2px inner accent border around
// all four edges without shifting layout, and dragging out restores the
// resting frame pixel-for-pixel.
func TestRepoDropHighlightBorder(t *testing.T) {
	h := newTestApp(t)
	h.ui.Frame()

	beforeRect, ok := h.ui.Find("Repository Switcher")
	if !ok {
		t.Fatalf("Repository Switcher missing before the drag; texts=%q", h.ui.Texts())
	}
	beforeImg := copyImage(h.ui.Image())
	b := beforeImg.Bounds()
	midX, midY := b.Dx()/2, b.Dy()/2

	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Fatal("the window did not take the dragged files")
	}
	overRect, ok := h.ui.Find("Repository Switcher")
	if !ok {
		t.Fatalf("Repository Switcher missing during the drag; texts=%q", h.ui.Texts())
	}
	if overRect != beforeRect {
		t.Fatalf("dragging files shifted content layout from %+v to %+v; highlight must not move layout", beforeRect, overRect)
	}

	overImg := copyImage(h.ui.Image())
	accent := h.app.pal.accent
	want := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: accent.A}
	edgeSamples := [][2]int{
		{midX, 0},
		{midX, 1},
		{midX, b.Dy() - 1},
		{midX, b.Dy() - 2},
		{0, midY},
		{1, midY},
		{b.Dx() - 1, midY},
		{b.Dx() - 2, midY},
	}
	for _, pt := range edgeSamples {
		if got := overImg.RGBAAt(pt[0], pt[1]); got != want {
			t.Fatalf("edge pixel (%d,%d) during drag = %+v, want accent %+v", pt[0], pt[1], got, want)
		}
	}
	// Just inside the 2px stroke must stay unchanged from the resting frame.
	if got, orig := overImg.RGBAAt(midX, 4), beforeImg.RGBAAt(midX, 4); got != orig {
		t.Fatalf("interior pixel (%d,4) changed during drag from %+v to %+v", midX, orig, got)
	}

	h.ui.DragFilesOut()
	outRect, ok := h.ui.Find("Repository Switcher")
	if !ok {
		t.Fatalf("Repository Switcher missing after dragging out; texts=%q", h.ui.Texts())
	}
	if outRect != beforeRect {
		t.Fatalf("after dragging out the content sits at %+v, want %+v", outRect, beforeRect)
	}
	if imagesDiffer(beforeImg, h.ui.Image()) {
		t.Fatal("after dragging out the rendered frame still differs from the resting frame")
	}
}

// With a dialog open the window takes no files: the drag is refused and
// a drop changes nothing. Closing the dialog restores the target
// immediately on the closing frame without waiting for another redraw.
func TestRepoDropDialogOpenIgnores(t *testing.T) {
	repo := newGitRepo(t, "drop-dialog")
	repo.CommitFile("a.txt", "one\n", "initial commit")

	h := newTestApp(t)
	// Open a real dialog through the drop itself: a folder outside any
	// repository opens the not-a-git notice.
	if !h.ui.DropFiles(dropCenterX, dropCenterY, t.TempDir()) {
		t.Fatal("setup: the window did not take the non-git folder")
	}
	h.drain()
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("setup: the not-a-git notice did not open; texts=%q", h.ui.Texts())
	}

	if h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the window took dragged files while a dialog is open")
	}
	if h.ui.DropFiles(dropCenterX, dropCenterY, repo.Path()) {
		t.Error("the window took a dropped folder while a dialog is open")
	}
	h.drain()
	if len(h.store.Repos()) != 0 {
		t.Fatalf("the store gained an entry from a drop onto a dialog: %+v", h.store.Repos())
	}
	if h.app.session.HasRepo() {
		t.Fatal("a repository opened from a drop onto a dialog")
	}

	// Closing the notice restores the drop target on the same settled
	// closing frame, with no extra Frame call needed.
	mustClick(t, h, "Close")
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the window did not take dragged files immediately after the dialog closed")
	}
	h.ui.DragFilesOut()
}

// Opening a dialog while files are hovering over the window suspends the
// drop target and clears its hover highlight on the exact frame the dialog
// opens, rather than letting the accent stroke bleed behind the modal
// backdrop until another drag event arrives; closing the dialog restores
// the drop target immediately.
func TestRepoDropHighlightClearsWhenDialogOpens(t *testing.T) {
	h := newTestApp(t)
	rig := installMenuBar(h)

	// Capture the resting modal edges when Quick Launch opens without any
	// file hovering over the window.
	openQuickLaunchThroughMenu(t, h, rig)
	modalNoHover := copyImage(h.ui.Image())
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if quickLaunchStateOf(h).palette.Open {
		t.Fatal("setup: Escape did not close Quick Launch")
	}

	// Hover files over the window and confirm the accent stroke draws.
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Fatal("control: the window did not take files before Quick Launch opened")
	}
	b := modalNoHover.Bounds()
	midX, midY := b.Dx()/2, b.Dy()/2
	accent := h.app.pal.accent
	wantAccent := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: accent.A}
	if got := h.ui.Image().RGBAAt(midX, 0); got != wantAccent {
		t.Fatalf("top edge pixel during hover = %+v, want accent %+v", got, wantAccent)
	}

	// Open Quick Launch while the file drag is still hovering (no new drag
	// event): the dialog gate must drop the highlight immediately.
	openQuickLaunchThroughMenu(t, h, rig)
	modalWhileHover := copyImage(h.ui.Image())
	for _, pt := range [][2]int{{midX, 0}, {midX, b.Dy() - 1}, {0, midY}, {b.Dx() - 1, midY}} {
		if got, want := modalWhileHover.RGBAAt(pt[0], pt[1]), modalNoHover.RGBAAt(pt[0], pt[1]); got != want {
			t.Fatalf("edge pixel (%d,%d) with Quick Launch open during drag = %+v, want %+v (hover highlight bled through modal)", pt[0], pt[1], got, want)
		}
	}

	// Closing Quick Launch restores the drop target immediately.
	h.ui.Key(0, ui.KeyEscape)
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the window did not take dragged files immediately after Quick Launch closed")
	}
	h.ui.DragFilesOut()
}

// The dropped folder's own text reaches the notice unmodified: the drop
// path never rewrites the path it shows.
func TestRepoDropNotGitNoticeNamesDroppedPath(t *testing.T) {
	base := t.TempDir()
	nested := filepath.Join(base, "nested folder")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	h := newTestApp(t)
	if !h.ui.DropFiles(dropCenterX, dropCenterY, nested) {
		t.Fatal("the window did not take the dropped folder")
	}
	h.drain()

	st := h.app.reposUI()
	if st.notGitDir != nested {
		t.Fatalf("notice dir = %q, want exactly the dropped %q", st.notGitDir, nested)
	}
	if !strings.Contains(strings.Join(h.ui.Texts(), "\n"), nested) {
		t.Fatalf("the notice does not show the dropped path %q; texts=%q", nested, h.ui.Texts())
	}
}
