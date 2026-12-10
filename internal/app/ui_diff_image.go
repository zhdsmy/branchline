package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/session"
)

// diffImageMaxBytes caps one side of an image preview: a bigger image shows
// the oversized placeholder with both sides' sizes instead of being read.
const diffImageMaxBytes = 16 << 20

// The seams tests count calls through. The variables are read on the UI
// thread and written by background workers, so a test swapping one must not
// run alongside another image test.
var (
	diffImageBlobSize    = func(repo *git.Repo, side git.BlobSide) (git.BlobInfo, error) { return repo.BinaryBlob(side, 0) }
	diffImageBlobContent = func(repo *git.Repo, side git.BlobSide) ([]byte, error) { return repo.BlobContent(side) }
	decodeDiffImage      = ui.DecodeBitmap
)

// diffImageSide is one side of an image diff once decoded: the bitmap, its
// pixel dimensions and the blob's byte size. Exists is false for a side the
// file is not on — the parent of an added file, the working tree of a
// deleted one.
type diffImageSide struct {
	exists bool
	bitmap *ui.Bitmap
	width  int
	height int
	size   int64
}

// diffImages is the panel's image state for the binary diff whose patch
// token is token: loading while the read runs, then either the decoded
// sides, the oversized placeholder data, or the decoding failure marker.
// The token ties the state to the patch on display — a load applying a
// different binary diff invalidates it without resetting the panel.
type diffImages struct {
	token     int
	oldSide   git.BlobSide
	newSide   git.BlobSide
	loading   bool
	tooLarge  bool
	decodeErr bool
	old       diffImageSide
	new       diffImageSide
}

// readDiffImages reads and decodes the two sides of an image diff in the
// background. A side larger than diffImageMaxBytes is never read whole: the
// result carries both sizes for the oversized placeholder instead.
func readDiffImages(repo *git.Repo, oldSide, newSide git.BlobSide) (*diffImages, error) {
	imgs := &diffImages{}
	imgs.old.exists = oldSide.Rev != ""
	imgs.new.exists = newSide.Rev != ""

	readSize := func(side git.BlobSide) (git.BlobInfo, error) {
		if side.Rev == "" {
			return git.BlobInfo{}, nil
		}
		return diffImageBlobSize(repo, side)
	}
	oldInfo, err := readSize(oldSide)
	if err != nil {
		return nil, err
	}
	newInfo, err := readSize(newSide)
	if err != nil {
		return nil, err
	}
	imgs.old.size = oldInfo.Size
	imgs.new.size = newInfo.Size
	if (oldInfo.Exists && oldInfo.Size > diffImageMaxBytes) || (newInfo.Exists && newInfo.Size > diffImageMaxBytes) {
		imgs.tooLarge = true
		return imgs, nil
	}

	readSide := func(side git.BlobSide, dst *diffImageSide) (bool, error) {
		if side.Rev == "" {
			return false, nil
		}
		data, err := diffImageBlobContent(repo, side)
		if err != nil {
			return false, err
		}
		bmp, err := decodeDiffImage(data)
		if err != nil {
			return true, nil
		}
		dst.bitmap = bmp
		dst.width, dst.height = bmp.Size()
		return false, nil
	}
	if decodeFailed, err := readSide(oldSide, &imgs.old); err != nil {
		return nil, err
	} else if decodeFailed {
		imgs.decodeErr = true
		return imgs, nil
	}
	if decodeFailed, err := readSide(newSide, &imgs.new); err != nil {
		return nil, err
	} else if decodeFailed {
		imgs.decodeErr = true
		return imgs, nil
	}
	return imgs, nil
}

// maybeLoadDiffImages keeps the panel's image state in sync with the diff
// result just applied: clearing any previous pair and canceling its read
// when the diff is not a binary image, doing nothing when a matching load
// or decoded pair is already held for the current token and blob sides, and
// starting a fresh background read otherwise.
func (d *diffPanel) maybeLoadDiffImages(s *session.Session, scope string) {
	if !d.binary || !diffview.IsImageFile(d.req) {
		if d.images != nil {
			d.images = nil
			if s != nil && scope != "" {
				s.CancelRead(scope + "-img")
			}
		}
		return
	}
	if s == nil || d.loading || d.err != nil {
		return
	}
	oldSide, newSide := diffview.ImageSides(d.req)
	if d.images != nil && d.images.token == d.rawBytes && d.images.oldSide == oldSide && d.images.newSide == newSide {
		return
	}
	d.loadDiffImages(s, scope)
}

// loadDiffImages starts the background read of the image pair the binary
// diff on display previews. The read applies only while the panel still
// shows the same repository generation, binary diff token and pending image
// record — so a repository switch, a file switch, a clear, or a newer patch
// replacing this one all drop the stale result, while an unchanged passive
// refresh that merely updates the request revision still lets the in-flight
// pair complete. A failed read surfaces through the panel's error
// placeholder with Retry, as the diff's own read does.
func (d *diffPanel) loadDiffImages(s *session.Session, scope string) {
	gen := d.repoGen
	token := d.rawBytes
	oldSide, newSide := diffview.ImageSides(d.req)
	imgs := &diffImages{token: token, oldSide: oldSide, newSide: newSide, loading: true}
	d.images = imgs
	started := session.Read(s, scope+"-img", func(repo *git.Repo) (*diffImages, error) {
		return readDiffImages(repo, oldSide, newSide)
	}, func(res *diffImages, err error) {
		if d.repoGen != gen || !d.binary || d.rawBytes != token || d.images != imgs {
			return
		}
		if err != nil {
			d.images = nil
			d.err = session.RedactError(err)
			return
		}
		res.token = token
		res.oldSide = oldSide
		res.newSide = newSide
		d.images = res
	})
	if !started {
		d.images = nil
	}
}

// diffImageSideLabel is the word naming one side in a column title: Added or
// Deleted when the file is on one side only, Old or New for a pair.
func diffImageSideLabel(imgs *diffImages, isOld bool) string {
	if imgs.old.exists && imgs.new.exists {
		if isOld {
			return "Old"
		}
		return "New"
	}
	if imgs.old.exists {
		return "Deleted"
	}
	return "Added"
}

// diffImageAccessName is the accessibility name of one side's image: the
// side's word, its pixel dimensions and the blob's size.
func diffImageAccessName(word string, side diffImageSide) string {
	return fmt.Sprintf("%s image, %d × %d, %s", word, side.width, side.height, diffview.FormatBytes(int(side.size)))
}

// imageDiffBody renders the body of a binary diff: the two images side by
// side when the file is an image and its previews loaded, the matching
// placeholders while they load or cannot show, and the plain binary card
// for every other binary file.
func (d *diffPanel) imageDiffBody(c *ui.Context, p palette) {
	if !diffview.IsImageFile(d.req) {
		placeholderCard(c, "Binary file", "Diff preview is unavailable for binary files.", d.req.Title(), p)
		return
	}
	imgs := d.images
	switch {
	case imgs == nil || imgs.loading:
		placeholderCard(c, "Loading image preview…", d.req.Title(), "", p)
	case imgs.tooLarge:
		var parts []string
		if imgs.old.exists {
			parts = append(parts, "Old: "+diffview.FormatBytes(int(imgs.old.size)))
		}
		if imgs.new.exists {
			parts = append(parts, "New: "+diffview.FormatBytes(int(imgs.new.size)))
		}
		placeholderCard(c, "Image too large to preview", strings.Join(parts, " · "), d.req.Title(), p)
	case imgs.decodeErr:
		placeholderCard(c, "Binary file", "The image could not be decoded.", d.req.Title(), p)
	default:
		d.imagePairView(c, imgs, p)
	}
}

// imagePairView renders the loaded image sides in columns of equal width:
// Old against New, or the single side of an addition or deletion alone. The
// layout never depends on the Split/Unified choice of textual diffs. Every
// image scales down into its column and never stretches past its pixels.
func (d *diffPanel) imagePairView(c *ui.Context, imgs *diffImages, p palette) {
	ui.Scroll(c.Key("diff-images")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Stretch).Padding(12).Gap(12).Children(func() {
			if imgs.old.exists {
				d.imageColumn(c, imgs, imgs.old, true, p)
			}
			if imgs.new.exists {
				d.imageColumn(c, imgs, imgs.new, false, p)
			}
		})
	})
}

func (d *diffPanel) imageColumn(c *ui.Context, imgs *diffImages, side diffImageSide, isOld bool, p palette) {
	title := diffImageSideLabel(imgs, isOld)
	word := "New"
	if isOld {
		word = "Old"
	}
	ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Padding(4).Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.text).SingleLine()
			ui.Text(c, fmt.Sprintf("%d × %d px · %s", side.width, side.height, diffview.FormatBytes(int(side.size)))).
				FontSize(11).TextColor(p.muted).SingleLine()
		})
		if side.bitmap != nil {
			ui.Image(c, side.bitmap).
				Label(diffImageAccessName(word, side)).
				Fit(ui.ScaleDown).
				Grow(1).
				FillWidth().
				MinHeight(0)
		}
	})
}
