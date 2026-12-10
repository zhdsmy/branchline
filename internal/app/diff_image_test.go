package app

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
)

// solidImage fills w×h pixels with c.
func solidImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func pngImageBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, solidImage(w, h, c)); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func jpegImageBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, solidImage(w, h, c), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func gifImageBytes(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, solidImage(w, h, c), nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	return buf.Bytes()
}

// bmp24ImageBytes encodes a 24-bit uncompressed BMP, bottom-up rows padded
// to four bytes, so tests need no image/bmp encoder dependency.
func bmp24ImageBytes(w, h int, c color.RGBA) []byte {
	rowLen := w * 3
	if pad := rowLen % 4; pad != 0 {
		rowLen += 4 - pad
	}
	pixLen := rowLen * h
	buf := bytes.NewBuffer(make([]byte, 0, 54+pixLen))
	put16 := func(v uint16) { _ = binary.Write(buf, binary.LittleEndian, v) }
	put32 := func(v uint32) { _ = binary.Write(buf, binary.LittleEndian, v) }
	buf.WriteString("BM")
	put32(uint32(54 + pixLen))
	put32(0)
	put32(54)
	put32(40)
	put32(uint32(w))
	put32(uint32(h))
	put16(1)
	put16(24)
	put32(0)
	put32(uint32(pixLen))
	put32(2835)
	put32(2835)
	put32(0)
	put32(0)
	row := make([]byte, rowLen)
	for x := 0; x < w; x++ {
		row[x*3] = c.B
		row[x*3+1] = c.G
		row[x*3+2] = c.R
	}
	for y := 0; y < h; y++ {
		buf.Write(row)
	}
	return buf.Bytes()
}

// writeImageFile writes binary content into the fixture's working tree.
func writeImageFile(t *testing.T, repo *gitRepoFixture, relPath string, data []byte) {
	t.Helper()
	full := filepath.Join(repo.Path(), relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", relPath, err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", relPath, err)
	}
}

// commitImageFile writes and commits one binary file, returning its hash.
func commitImageFile(t *testing.T, repo *gitRepoFixture, relPath string, data []byte, message string) string {
	t.Helper()
	writeImageFile(t, repo, relPath, data)
	repo.Git("add", "--", relPath)
	repo.Git("commit", "-m", message)
	return strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
}

// diffImageCounters counts the blob reads and decodes of the image preview
// path through the package-level seams.
type diffImageCounters struct {
	sizes    atomic.Int64
	contents atomic.Int64
	decodes  atomic.Int64
}

// countDiffImageReads installs counting wrappers over the image read seams
// for the duration of one test. Image tests must not run in parallel: the
// seams are package-level.
func countDiffImageReads(t *testing.T) *diffImageCounters {
	t.Helper()
	c := &diffImageCounters{}
	origSize, origContent, origDecode := diffImageBlobSize, diffImageBlobContent, decodeDiffImage
	diffImageBlobSize = func(repo *git.Repo, side git.BlobSide) (git.BlobInfo, error) {
		c.sizes.Add(1)
		return origSize(repo, side)
	}
	diffImageBlobContent = func(repo *git.Repo, side git.BlobSide) ([]byte, error) {
		c.contents.Add(1)
		return origContent(repo, side)
	}
	decodeDiffImage = func(data []byte) (*ui.Bitmap, error) {
		c.decodes.Add(1)
		return origDecode(data)
	}
	t.Cleanup(func() {
		diffImageBlobSize, diffImageBlobContent, decodeDiffImage = origSize, origContent, origDecode
	})
	return c
}

// diffImageNames is the accessibility names of the diff preview's images on
// screen. Icons expose under the same role as images, so only the names the
// preview gives its pair count.
func diffImageNames(tt *ui.Tester) []string {
	var names []string
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleImage &&
			(strings.HasPrefix(a.Name, "Old image, ") || strings.HasPrefix(a.Name, "New image, ")) {
			names = append(names, a.Name)
		}
	}
	return names
}

func imageAccessName(word string, w, h int, size int) string {
	return fmt.Sprintf("%s image, %d × %d, %s", word, w, h, diffview.FormatBytes(size))
}

// assertImagePair checks the two-column rendering of an image diff: the Old
// and New headers, the dimension lines and the accessibility names carrying
// each side's dimensions and byte size.
func assertImagePair(t *testing.T, tt *ui.Tester, oldW, oldH, oldSize, newW, newH, newSize int) {
	t.Helper()
	names := diffImageNames(tt)
	wantOld := imageAccessName("Old", oldW, oldH, oldSize)
	wantNew := imageAccessName("New", newW, newH, newSize)
	if !slices.Contains(names, wantOld) {
		t.Fatalf("image accessibility names = %q, missing %q", names, wantOld)
	}
	if !slices.Contains(names, wantNew) {
		t.Fatalf("image accessibility names = %q, missing %q", names, wantNew)
	}
	if len(names) != 2 {
		t.Fatalf("image accessibility names = %q, want exactly the two sides", names)
	}
	for _, want := range []string{
		fmt.Sprintf("%d × %d px · %s", oldW, oldH, diffview.FormatBytes(oldSize)),
		fmt.Sprintf("%d × %d px · %s", newW, newH, diffview.FormatBytes(newSize)),
	} {
		if !tt.HasText(want) {
			t.Fatalf("dimension line %q missing; texts=%q", want, tt.Texts())
		}
	}
}

// assertSingleImage checks the one-column rendering of an added or deleted
// image: the column titled, and only the present side's accessibility name.
func assertSingleImage(t *testing.T, tt *ui.Tester, title, word string, w, h, size int) {
	t.Helper()
	names := diffImageNames(tt)
	want := imageAccessName(word, w, h, size)
	if !slices.Contains(names, want) || len(names) != 1 {
		t.Fatalf("image accessibility names = %q, want exactly %q", names, want)
	}
	if !tt.HasText(title) {
		t.Fatalf("single-side column title %q missing; texts=%q", title, tt.Texts())
	}
}

var (
	diffImgRed   = color.RGBA{R: 200, G: 40, B: 40, A: 255}
	diffImgBlue  = color.RGBA{R: 40, G: 80, B: 200, A: 255}
	diffImgGreen = color.RGBA{R: 40, G: 160, B: 80, A: 255}
	diffImgAmber = color.RGBA{R: 220, G: 160, B: 40, A: 255}
)

// A modified image in one commit shows the parent's version beside the
// commit's, and a renamed image reads its old side at the original path.
func TestDiffImageCommitFileModifiedAndRenamed(t *testing.T) {
	repo := newGitRepo(t, "img-commit")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	first := commitImageFile(t, repo, "pic.png", v1, "add pic")
	second := commitImageFile(t, repo, "pic.png", v2, "recolor pic")

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")

	modified := git.Commit{Hash: second, Parents: []string{first}}
	if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(modified, git.FileChange{Path: "pic.png", Status: 'M'})) {
		t.Fatal("expected commit image diff load to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))

	// Rename with a content change: the old side reads the original path.
	v3 := pngImageBytes(t, 40, 24, diffImgGreen)
	writeImageFile(t, repo, "renamed.png", v3)
	if err := os.Remove(filepath.Join(repo.Path(), "pic.png")); err != nil {
		t.Fatalf("remove pic.png: %v", err)
	}
	repo.Git("add", "-A")
	repo.Git("commit", "-m", "rename and recolor pic")
	third := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	renamed := git.Commit{Hash: third, Parents: []string{second}}
	if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(renamed, git.FileChange{Path: "renamed.png", OrigPath: "pic.png", Status: 'R'})) {
		t.Fatal("expected rename image diff load to start")
	}
	h.drain()
	// The old side is the pre-rename content read at pic.png: 32×20, not
	// the first version's 24×16 the wrong path would fail to find at all.
	assertImagePair(t, h.ui, 32, 20, len(v2), 40, 24, len(v3))
	if !h.ui.HasText("pic.png → renamed.png") {
		t.Fatalf("rename diff title missing; texts=%q", h.ui.Texts())
	}
}

// Added, deleted and root-commit images show a single side: the New column
// of an addition titled Added, the Old column of a deletion titled Deleted.
func TestDiffImageCommitFileAddedDeletedAndRoot(t *testing.T) {
	repo := newGitRepo(t, "img-sides")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	root := commitImageFile(t, repo, "root.png", v1, "root adds pic")
	v2 := pngImageBytes(t, 20, 12, diffImgBlue)
	added := commitImageFile(t, repo, "added.png", v2, "add another pic")
	repo.Git("rm", "-q", "added.png")
	repo.Git("commit", "-m", "remove pic again")
	deleted := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")

	// Root commit: no parent, the file is all new.
	rootCommit := git.Commit{Hash: root}
	if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(rootCommit, git.FileChange{Path: "root.png", Status: 'A'})) {
		t.Fatal("expected root image diff load to start")
	}
	h.drain()
	assertSingleImage(t, h.ui, "Added", "New", 24, 16, len(v1))

	// Added in a later commit: no old side in the parent.
	addCommit := git.Commit{Hash: added, Parents: []string{root}}
	if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(addCommit, git.FileChange{Path: "added.png", Status: 'A'})) {
		t.Fatal("expected added image diff load to start")
	}
	h.drain()
	assertSingleImage(t, h.ui, "Added", "New", 20, 12, len(v2))

	// Deleted: no new side in the commit.
	delCommit := git.Commit{Hash: deleted, Parents: []string{added}}
	if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(delCommit, git.FileChange{Path: "added.png", Status: 'D'})) {
		t.Fatal("expected deleted image diff load to start")
	}
	h.drain()
	assertSingleImage(t, h.ui, "Deleted", "Old", 20, 12, len(v2))
}

// A range comparison of two commits reads the base commit's version against
// the target's.
func TestDiffImageRangeCompare(t *testing.T) {
	repo := newGitRepo(t, "img-range")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	base := commitImageFile(t, repo, "pic.png", v1, "base pic")
	target := commitImageFile(t, repo, "pic.png", v2, "target pic")

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	req := diffview.RangeFileRequest(git.Commit{Hash: base}, git.Commit{Hash: target}, git.FileChange{Path: "pic.png", Status: 'M'})
	if !h.panel.Load(h.session, h.scope, req) {
		t.Fatal("expected range image diff load to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// Comparing a commit against the working tree reads the commit's version
// against the file on disk.
func TestDiffImageWorktreeCompare(t *testing.T) {
	repo := newGitRepo(t, "img-worktree")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	commit := commitImageFile(t, repo, "pic.png", v1, "commit pic")
	writeImageFile(t, repo, "pic.png", v2)

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	req := diffview.WorktreeFileRequest(git.Commit{Hash: commit, Parents: []string{}}, git.FileChange{Path: "pic.png", Status: 'M'}, "rev-1")
	if !h.panel.Load(h.session, h.scope, req) {
		t.Fatal("expected worktree image diff load to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// A staged image modification reads HEAD against the index.
func TestDiffImageStaged(t *testing.T) {
	repo := newGitRepo(t, "img-staged")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	commitImageFile(t, repo, "pic.png", v1, "commit pic")
	writeImageFile(t, repo, "pic.png", v2)
	repo.Git("add", "--", "pic.png")

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	if !h.panel.Load(h.session, h.scope, diffview.StagedRequest(git.FileChange{Path: "pic.png", Status: 'M', Staged: true}, "rev-1")) {
		t.Fatal("expected staged image diff load to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// An unstaged image modification reads the index against the working tree;
// an untracked image has only its New side.
func TestDiffImageUnstaged(t *testing.T) {
	repo := newGitRepo(t, "img-unstaged")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	v3 := pngImageBytes(t, 18, 10, diffImgGreen)
	commitImageFile(t, repo, "pic.png", v1, "commit pic")
	writeImageFile(t, repo, "pic.png", v2)
	writeImageFile(t, repo, "fresh.png", v3)

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-1")) {
		t.Fatal("expected unstaged image diff load to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))

	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "fresh.png", Status: '?'}, "rev-1")) {
		t.Fatal("expected untracked image diff load to start")
	}
	h.drain()
	assertSingleImage(t, h.ui, "Added", "New", 18, 10, len(v3))
}

// The extension match is case-insensitive, and JPEG, GIF and BMP previews
// decode like PNG.
func TestDiffImageFormatsAndExtensions(t *testing.T) {
	repo := newGitRepo(t, "img-formats")
	pngV1 := pngImageBytes(t, 24, 16, diffImgRed)
	pngV2 := pngImageBytes(t, 32, 20, diffImgBlue)
	jpgV1 := jpegImageBytes(t, 30, 22, diffImgGreen)
	jpgV2 := jpegImageBytes(t, 36, 26, diffImgAmber)
	gifV1 := gifImageBytes(t, 16, 16, diffImgRed)
	gifV2 := gifImageBytes(t, 20, 20, diffImgBlue)
	bmpV1 := bmp24ImageBytes(14, 10, diffImgGreen)
	bmpV2 := bmp24ImageBytes(18, 12, diffImgAmber)

	first := commitImageFile(t, repo, "upper.PNG", pngV1, "add png")
	second := commitImageFile(t, repo, "upper.PNG", pngV2, "recolor png")
	third := commitImageFile(t, repo, "photo.jpg", jpgV1, "add jpeg")
	fourth := commitImageFile(t, repo, "photo.jpg", jpgV2, "reencode jpeg")
	fifth := commitImageFile(t, repo, "anim.gif", gifV1, "add gif")
	sixth := commitImageFile(t, repo, "anim.gif", gifV2, "redraw gif")
	seventh := commitImageFile(t, repo, "bitmap.bmp", bmpV1, "add bmp")
	eighth := commitImageFile(t, repo, "bitmap.bmp", bmpV2, "repaint bmp")

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")

	load := func(hash, parent, path string) {
		t.Helper()
		c := git.Commit{Hash: hash, Parents: []string{parent}}
		if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(c, git.FileChange{Path: path, Status: 'M'})) {
			t.Fatalf("expected %s diff load to start", path)
		}
		h.drain()
	}

	// Uppercase .PNG previews exactly like lowercase.
	load(second, first, "upper.PNG")
	assertImagePair(t, h.ui, 24, 16, len(pngV1), 32, 20, len(pngV2))

	// JPEG keeps the pixel dimensions of the source though its byte content
	// is lossy.
	load(fourth, third, "photo.jpg")
	assertImagePair(t, h.ui, 30, 22, len(jpgV1), 36, 26, len(jpgV2))

	// GIF decodes its first frame.
	load(sixth, fifth, "anim.gif")
	assertImagePair(t, h.ui, 16, 16, len(gifV1), 20, 20, len(gifV2))

	// BMP reads through the same decoder.
	load(eighth, seventh, "bitmap.bmp")
	assertImagePair(t, h.ui, 14, 10, len(bmpV1), 18, 12, len(bmpV2))
}

// A binary file whose extension is not an image keeps the plain binary
// placeholder and reads nothing.
func TestDiffImageNonImageBinaryKeepsPlaceholder(t *testing.T) {
	counts := countDiffImageReads(t)
	repo := newGitRepo(t, "img-nonimage")
	commitImageFile(t, repo, "logo.bin", []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0x01, 0x02}, "add binary")
	writeImageFile(t, repo, "logo.bin", []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff, 0xee})

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "logo.bin", Status: 'M'}, "rev-1"))
	h.drain()
	if !h.ui.HasText("Binary file") || !h.ui.HasText("Diff preview is unavailable for binary files.") {
		t.Fatalf("non-image binary placeholder missing; texts=%q", h.ui.Texts())
	}
	if names := diffImageNames(h.ui); len(names) != 0 {
		t.Fatalf("non-image binary shows image elements: %q", names)
	}
	if counts.sizes.Load() != 0 || counts.contents.Load() != 0 || counts.decodes.Load() != 0 {
		t.Fatalf("non-image binary read images: sizes=%d contents=%d decodes=%d, want all 0",
			counts.sizes.Load(), counts.contents.Load(), counts.decodes.Load())
	}
}

// An SVG file is text: its diff stays textual, with no image preview.
func TestDiffImageSVGStaysTextual(t *testing.T) {
	repo := newGitRepo(t, "img-svg")
	repo.CommitFile("icon.svg", "<svg width=\"10\">\n<rect/>\n</svg>\n", "add svg")
	writeImageFile(t, repo, "icon.svg", []byte("<svg width=\"20\">\n<rect/>\n<circle/>\n</svg>\n"))

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "icon.svg", Status: 'M'}, "rev-1"))
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "<circle/>") {
		t.Fatalf("svg diff insertions = %q, missing the added element", ins)
	}
	if h.ui.HasText("Binary file") {
		t.Fatalf("svg rendered as binary; texts=%q", h.ui.Texts())
	}
	if names := diffImageNames(h.ui); len(names) != 0 {
		t.Fatalf("svg shows image elements: %q", names)
	}
}

// An image side beyond the size cap shows the oversized placeholder with
// both sides' sizes and reads no content.
func TestDiffImageOversized(t *testing.T) {
	counts := countDiffImageReads(t)
	repo := newGitRepo(t, "img-oversize")
	// 2400×2400×3 B of BMP rows is past the 16 MiB cap.
	bigV1 := bmp24ImageBytes(2400, 2400, diffImgRed)
	bigV2 := bmp24ImageBytes(2400, 2400, diffImgBlue)
	first := commitImageFile(t, repo, "huge.bmp", bigV1, "add huge bmp")
	second := commitImageFile(t, repo, "huge.bmp", bigV2, "repaint huge bmp")

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	c := git.Commit{Hash: second, Parents: []string{first}}
	h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(c, git.FileChange{Path: "huge.bmp", Status: 'M'}))
	h.drain()

	if !h.ui.HasText("Image too large to preview") {
		t.Fatalf("oversized image placeholder missing; texts=%q", h.ui.Texts())
	}
	for _, size := range []string{diffview.FormatBytes(len(bigV1)), diffview.FormatBytes(len(bigV2))} {
		if !h.ui.HasText(size) {
			t.Fatalf("oversized placeholder missing size %q; texts=%q", size, h.ui.Texts())
		}
	}
	if names := diffImageNames(h.ui); len(names) != 0 {
		t.Fatalf("oversized image shows image elements: %q", names)
	}
	if got := counts.contents.Load(); got != 0 {
		t.Fatalf("oversized image read content %d times, want 0", got)
	}
	if got := counts.decodes.Load(); got != 0 {
		t.Fatalf("oversized image decoded %d times, want 0", got)
	}
}

// Content that is not a decodable image behind an image extension falls back
// to the binary placeholder with the decoding failure note.
func TestDiffImageDecodeFailure(t *testing.T) {
	repo := newGitRepo(t, "img-decodefail")
	badV1 := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff, 0x01, 0x02, 0x03}
	badV2 := []byte{0x89, 0x50, 0x4e, 0x47, 0x00, 0xff, 0x04, 0x05, 0x06, 0x07}
	first := commitImageFile(t, repo, "broken.png", badV1, "add broken png")
	second := commitImageFile(t, repo, "broken.png", badV2, "edit broken png")

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	c := git.Commit{Hash: second, Parents: []string{first}}
	h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(c, git.FileChange{Path: "broken.png", Status: 'M'}))
	h.drain()
	if !h.ui.HasText("Binary file") || !h.ui.HasText("The image could not be decoded.") {
		t.Fatalf("decode failure placeholder missing; texts=%q", h.ui.Texts())
	}
	if names := diffImageNames(h.ui); len(names) != 0 {
		t.Fatalf("undecodable image shows image elements: %q", names)
	}
}

// Switching the file while an image pair is still reading drops the late
// result: the pair of the file left behind never appears.
func TestDiffImageStaleResultDiscarded(t *testing.T) {
	repo := newGitRepo(t, "img-stale")
	a1 := pngImageBytes(t, 24, 16, diffImgRed)
	a2 := pngImageBytes(t, 32, 20, diffImgBlue)
	b1 := pngImageBytes(t, 18, 10, diffImgGreen)
	b2 := pngImageBytes(t, 22, 14, diffImgAmber)
	commitImageFile(t, repo, "a.png", a1, "add a")
	commitImageFile(t, repo, "b.png", b1, "add b")
	writeImageFile(t, repo, "a.png", a2)
	writeImageFile(t, repo, "b.png", b2)

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")

	h.queue.PauseWorkers()
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "a.png", Status: 'M'}, "rev-1")) {
		t.Fatal("expected a.png diff load to start")
	}
	patchWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(patchWorker)
	// The patch completion applies and starts the image read, which the
	// pause holds before it can run.
	h.queue.RunNext(t)
	h.ui.Frame()
	imageWorker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	// Switch files while the first image pair is unread.
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "b.png", Status: 'M'}, "rev-1")) {
		t.Fatal("expected b.png diff load to start")
	}
	h.queue.ReleaseWorker(imageWorker)
	h.drain()

	if h.panel.req.File.Path != "b.png" {
		t.Fatalf("active diff path = %q, want b.png", h.panel.req.File.Path)
	}
	names := diffImageNames(h.ui)
	wantNew := imageAccessName("New", 22, 14, len(b2))
	if !slices.Contains(names, wantNew) {
		t.Fatalf("image accessibility names = %q, missing b.png's %q", names, wantNew)
	}
	staleNew := imageAccessName("New", 32, 20, len(a2))
	if slices.Contains(names, staleNew) {
		t.Fatalf("stale a.png image leaked into b.png's diff: %q", names)
	}
	if len(names) != 2 {
		t.Fatalf("image accessibility names = %q, want exactly b.png's two sides", names)
	}
}

// A passive refresh re-reading the identical diff reads and decodes nothing
// again; once the file really changes, the refresh shows the new pair.
func TestDiffImagePassiveRefresh(t *testing.T) {
	counts := countDiffImageReads(t)
	repo := newGitRepo(t, "img-refresh")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	v3 := pngImageBytes(t, 40, 24, diffImgGreen)
	commitImageFile(t, repo, "pic.png", v1, "commit pic")
	writeImageFile(t, repo, "pic.png", v2)

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-1"))
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
	loaded := h.panel.images
	if loaded == nil {
		t.Fatal("image pair missing after the first load")
	}
	sizes, contents, decodes := counts.sizes.Load(), counts.contents.Load(), counts.decodes.Load()

	// Passive refresh of an unchanged file: the patch re-reads identical,
	// nothing applies, and the image path never runs again.
	if !h.panel.Refresh(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-2")) {
		t.Fatal("expected passive refresh to start")
	}
	h.drain()
	if h.panel.images != loaded {
		t.Fatal("unchanged passive refresh replaced the image pair")
	}
	if counts.sizes.Load() != sizes || counts.contents.Load() != contents || counts.decodes.Load() != decodes {
		t.Fatalf("unchanged passive refresh re-read images: sizes %d→%d contents %d→%d decodes %d→%d",
			sizes, counts.sizes.Load(), contents, counts.contents.Load(), decodes, counts.decodes.Load())
	}

	// The file really changes: the next passive refresh applies the new
	// patch and reads the new pair.
	writeImageFile(t, repo, "pic.png", v3)
	if !h.panel.Refresh(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-3")) {
		t.Fatal("expected second passive refresh to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 40, 24, len(v3))
	if counts.decodes.Load() == decodes {
		t.Fatal("changed passive refresh decoded nothing new")
	}
}

// Choosing an image file of a commit through the History page shows the pair.
func TestDiffImageUIFromHistory(t *testing.T) {
	repo := newGitRepo(t, "img-ui-history")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	commitImageFile(t, repo, "pic.png", v1, "add pic")
	head := commitImageFile(t, repo, "pic.png", v2, "recolor pic")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, head, "recolor pic")
	h.drain()
	mustClick(t, h, fileRowLabel("pic.png"))
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// Choosing an unstaged image file in Local Changes shows the pair.
func TestDiffImageUIFromChanges(t *testing.T) {
	repo := newGitRepo(t, "img-ui-changes")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	commitImageFile(t, repo, "pic.png", v1, "commit pic")
	writeImageFile(t, repo, "pic.png", v2)

	h := openChangesHarness(t, repo)
	mustClick(t, h, "Unstaged pic.png")
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// An image diff of a commit on a loopback SSH repository reads both sides
// over the connection and shows the pair.
func TestDiffImageLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	srv.WriteFile(t, repo.Path, "pic.png", v1)
	srv.RunGit(t, repo.Path, "add", "--", "pic.png")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "add pic")
	srv.WriteFile(t, repo.Path, "pic.png", v2)
	srv.RunGit(t, repo.Path, "commit", "-q", "-a", "-m", "recolor pic")
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	mustClick(t, h, "History")
	h.ui.Frame()
	h.drain()
	clickCommitRow(t, h, head, "recolor pic")
	h.drain()
	mustClick(t, h, fileRowLabel("pic.png"))
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// A BlobContent read failure surfaces through the diff error placeholder
// with redacted text and Retry instead of the decode-failure card, and
// clicking Retry loads the pair once the read succeeds.
func TestDiffImageBlobContentReadErrorSurfacesRetry(t *testing.T) {
	repo := newGitRepo(t, "img-read-err")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	first := commitImageFile(t, repo, "pic.png", v1, "add pic")
	second := commitImageFile(t, repo, "pic.png", v2, "recolor pic")

	var failOnce atomic.Bool
	failOnce.Store(true)
	origContent := diffImageBlobContent
	diffImageBlobContent = func(r *git.Repo, side git.BlobSide) ([]byte, error) {
		if failOnce.Load() {
			return nil, errors.New("fatal: unable to access 'https://alice:top-secret-token@example.test/repo.git': connection reset")
		}
		return origContent(r, side)
	}
	t.Cleanup(func() { diffImageBlobContent = origContent })

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")
	c := git.Commit{Hash: second, Parents: []string{first}}
	if !h.panel.Load(h.session, h.scope, diffview.CommitFileRequest(c, git.FileChange{Path: "pic.png", Status: 'M'})) {
		t.Fatal("expected image diff load to start")
	}
	h.drain()

	if !h.ui.HasText("Failed to load diff") {
		t.Fatalf("read error placeholder missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("The image could not be decoded.") {
		t.Fatalf("blob read failure was misclassified as decode failure; texts=%q", h.ui.Texts())
	}
	if strings.Contains(strings.Join(h.ui.Texts(), "\n"), "top-secret-token") {
		t.Fatalf("credential leaked into diff error text; texts=%q", h.ui.Texts())
	}

	failOnce.Store(false)
	if err := h.ui.Click("Retry Diff"); err != nil {
		t.Fatalf("click Retry Diff on image read error: %v; texts=%q", err, h.ui.Texts())
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))
}

// A passive refresh arriving while an image pair is still loading neither
// wedges on the loading placeholder (when unchanged) nor drops the newer
// pair (when the file changed in the meantime).
func TestDiffImagePassiveRefreshDuringInFlightLoad(t *testing.T) {
	repo := newGitRepo(t, "img-inflight-refresh")
	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	v3 := pngImageBytes(t, 40, 24, diffImgGreen)
	commitImageFile(t, repo, "pic.png", v1, "commit pic")
	writeImageFile(t, repo, "pic.png", v2)

	h := newDiffPanelHarness(t, repo.StoreRepo(), "img-diff")

	// 1. Unchanged passive refresh while the first image load is paused.
	h.queue.PauseWorkers()
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-1")) {
		t.Fatal("expected initial image diff load to start")
	}
	patch1 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(patch1)
	h.queue.RunNext(t)
	img1 := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	if !h.panel.Refresh(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-2")) {
		t.Fatal("expected unchanged passive refresh to start")
	}
	// Let the unchanged patch refresh settle before the in-flight image returns.
	h.queue.RunNext(t)
	h.queue.ReleaseWorker(img1)
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))

	// 2. Changed passive refresh while an image load for v2 is paused.
	h.panel.Clear(h.session, h.scope)
	h.queue.PauseWorkers()
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-3")) {
		t.Fatal("expected reload of v2 to start")
	}
	patch2 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(patch2)
	h.queue.RunNext(t)
	img2 := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	writeImageFile(t, repo, "pic.png", v3)
	if !h.panel.Refresh(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-4")) {
		t.Fatal("expected changed passive refresh to start")
	}
	// Let the changed patch apply while img2 is still paused, then release img2.
	h.queue.RunNext(t)
	h.queue.ReleaseWorker(img2)
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 40, 24, len(v3))
}

// RefreshIfChanged updates the image pair immediately when content changes,
// drops the image state when the file becomes textual, and switching
// repositories discards an in-flight image read. Switching to Unified keeps
// both columns visible.
func TestDiffImageRefreshIfChangedRepoSwitchAndUnified(t *testing.T) {
	repo1 := newGitRepo(t, "img-ric-1")
	repo2 := newGitRepo(t, "img-ric-2")
	repo2.CommitFile("readme.txt", "other repo\n", "init repo2")

	v1 := pngImageBytes(t, 24, 16, diffImgRed)
	v2 := pngImageBytes(t, 32, 20, diffImgBlue)
	v3 := pngImageBytes(t, 40, 24, diffImgGreen)
	commitImageFile(t, repo1, "pic.png", v1, "commit pic")
	writeImageFile(t, repo1, "pic.png", v2)

	h := newDiffPanelHarness(t, repo1.StoreRepo(), "img-diff")
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-1")) {
		t.Fatal("expected initial image diff load to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))

	// Unified toggle keeps both Old and New image columns side by side.
	if err := h.ui.Click("Unified"); err != nil {
		t.Fatalf("click Unified: %v", err)
	}
	h.ui.Frame()
	assertImagePair(t, h.ui, 24, 16, len(v1), 32, 20, len(v2))

	// RefreshIfChanged detects on-disk content change and loads v3 in one drain.
	writeImageFile(t, repo1, "pic.png", v3)
	if !h.panel.RefreshIfChanged(h.session, h.scope) {
		t.Fatal("expected RefreshIfChanged to start")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 40, 24, len(v3))

	// Switching repositories while an image read is paused drops the stale pair.
	h.panel.Clear(h.session, h.scope)
	h.queue.PauseWorkers()
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-2")) {
		t.Fatal("expected reload before repo switch to start")
	}
	patchW := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(patchW)
	h.queue.RunNext(t)
	imgW := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()

	h.session.Open(repo2.StoreRepo())
	h.queue.ReleaseWorker(imgW)
	h.drain()
	if h.panel.images != nil {
		t.Fatalf("stale image state survived repo switch: %+v", h.panel.images)
	}
	if names := diffImageNames(h.ui); len(names) != 0 {
		t.Fatalf("stale images rendered after repo switch: %q", names)
	}

	// Replacing a binary image diff with a textual diff via RefreshIfChanged clears images.
	h.session.Open(repo1.StoreRepo())
	h.drain()
	if !h.panel.Load(h.session, h.scope, diffview.UnstagedRequest(git.FileChange{Path: "pic.png", Status: 'M'}, "rev-3")) {
		t.Fatal("expected reload after returning to repo1")
	}
	h.drain()
	assertImagePair(t, h.ui, 24, 16, len(v1), 40, 24, len(v3))

	// Overwrite tracked pic.png with identical v1 so the diff becomes empty (non-binary).
	writeImageFile(t, repo1, "pic.png", v1)
	if !h.panel.RefreshIfChanged(h.session, h.scope) {
		t.Fatal("expected RefreshIfChanged to start after restoring pic.png")
	}
	h.drain()
	if h.panel.images != nil {
		t.Fatalf("image state lingered after RefreshIfChanged switched to non-binary diff: %+v", h.panel.images)
	}
	if names := diffImageNames(h.ui); len(names) != 0 {
		t.Fatalf("image elements lingered after RefreshIfChanged switched to non-binary diff: %q", names)
	}
}
