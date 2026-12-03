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
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// Files dragged over the window frame the outermost row in the accent
// border: everything inside shifts in by the two pixels the border
// takes, and dragging out again takes the border away.
func TestRepoDropHighlightBorder(t *testing.T) {
	h := newTestApp(t)
	h.ui.Frame()

	before, ok := h.ui.Find("Repository Switcher")
	if !ok {
		t.Fatalf("Repository Switcher missing before the drag; texts=%q", h.ui.Texts())
	}
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Fatal("the window did not take the dragged files")
	}
	over, ok := h.ui.Find("Repository Switcher")
	if !ok {
		t.Fatalf("Repository Switcher missing during the drag; texts=%q", h.ui.Texts())
	}
	if dx := over.X - before.X; dx < 1.9 || dx > 2.1 {
		t.Fatalf("with files over the window the content moved right by %.2f, want the 2px accent border", dx)
	}
	if dy := over.Y - before.Y; dy < 1.9 || dy > 2.1 {
		t.Fatalf("with files over the window the content moved down by %.2f, want the 2px accent border", dy)
	}

	h.ui.DragFilesOut()
	out, ok := h.ui.Find("Repository Switcher")
	if !ok {
		t.Fatalf("Repository Switcher missing after dragging out; texts=%q", h.ui.Texts())
	}
	if out.X != before.X || out.Y != before.Y {
		t.Fatalf("after dragging out the content sits at (%v, %v), want the borderless (%v, %v)", out.X, out.Y, before.X, before.Y)
	}
}

// With a dialog open the window takes no files: the drag is refused and
// a drop changes nothing. Closing the dialog restores the target.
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
	// The frame that drew the dialog still carried the previous frame's
	// drop target; the next frame is the first built with the dialog
	// counted, and it is the one the drag below hits.
	h.ui.Frame()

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

	// Close the notice: after the closing frame and the first frame built
	// without the dialog, the drop target is back.
	mustClick(t, h, "Close")
	h.ui.Frame()
	h.ui.Frame()
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the window did not take dragged files after the dialog closed")
	}
	h.ui.DragFilesOut()
}

// The drop target follows the same dialog signal the menu bar reads: the
// frame building while the last frame counted a dialog sets no target, so
// files are taken again only from the first frame built after the count
// cleared. The frames step one at a time through the notice's open flag,
// so each probe hits exactly the frame it means to.
func TestRepoDropTargetSuspendsWhileDialogCounted(t *testing.T) {
	h := newTestApp(t)
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Fatal("control: the window did not take files without a dialog")
	}
	h.ui.DragFilesOut()

	st := h.app.reposUI()
	st.notGitOpen, st.notGitDir = true, "/tmp/drop-gate-nowhere"
	st.notGitRepo = store.Repo{Kind: store.Local, Path: "/tmp/drop-gate-nowhere"}
	h.ui.Frame() // the dialog draws; the frame's end counts it open
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("setup: the notice did not open; texts=%q", h.ui.Texts())
	}
	h.ui.Frame() // the first frame built with the dialog counted
	if h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the window took files with the dialog open")
	}

	st.notGitOpen = false
	h.ui.Frame() // the first frame without the dialog, built while the count still held it
	if h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the closing frame took files: the target must stay suspended while the last counted frame held a dialog")
	}
	h.ui.Frame() // the first frame built with the count clear
	if !h.ui.DragFiles(dropCenterX, dropCenterY) {
		t.Error("the window did not take files again once no counted frame held a dialog")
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
