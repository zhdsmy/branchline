package diffview

import (
	"hash/fnv"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// imageExtensions are the file extensions, lowercased and dotless, whose
// binary diffs preview as images: the formats ui.DecodeBitmap reads.
var imageExtensions = map[string]bool{
	"png":  true,
	"jpg":  true,
	"jpeg": true,
	"gif":  true,
	"webp": true,
	"bmp":  true,
}

// imagePathExt is the extension deciding whether a binary diff previews
// as an image. A deleted file has no new path, so its old path decides.
func imagePathExt(req Request) string {
	path := req.File.Path
	if req.File.Status == 'D' && req.File.OrigPath != "" {
		path = req.File.OrigPath
	}
	slash := strings.LastIndexByte(path, '/')
	dot := strings.LastIndexByte(path, '.')
	if dot <= slash || dot == len(path)-1 {
		return ""
	}
	return strings.ToLower(path[dot+1:])
}

// IsImageFile reports whether the file of req previews as an image when
// its diff is binary.
func IsImageFile(req Request) bool {
	return imageExtensions[imagePathExt(req)]
}

// oldSidePath is the path the old side of a file is at: the original path of
// a rename, the file's own path otherwise.
func oldSidePath(f git.FileChange) string {
	if f.OrigPath != "" {
		return f.OrigPath
	}
	return f.Path
}

// ImageSides computes the two blob sides of an image diff from the
// request, on the UI thread before the background read starts. An empty Rev
// is a side the file is not on: additions have no old side, deletions no
// new one, and untracked files nothing in the index.
func ImageSides(req Request) (old, new git.BlobSide) {
	oldPath := oldSidePath(req.File)
	noOld := req.File.Status == 'A' || req.File.Status == '?' || req.File.Status == '!'
	noNew := req.File.Status == 'D'
	switch req.Kind {
	case KindCommitFile:
		if len(req.Commit.Parents) > 0 && !noOld {
			old = git.BlobSide{Rev: req.Commit.Parents[0], Path: oldPath}
		}
		if !noNew {
			new = git.BlobSide{Rev: req.Commit.Hash, Path: req.File.Path}
		}
	case KindRangeFile:
		if !noOld {
			old = git.BlobSide{Rev: req.Base, Path: oldPath}
		}
		if !noNew {
			new = git.BlobSide{Rev: req.Commit.Hash, Path: req.File.Path}
		}
	case KindWorktreeFile:
		if !noOld {
			old = git.BlobSide{Rev: req.Commit.Hash, Path: oldPath}
		}
		if !noNew {
			new = git.BlobSide{Rev: "worktree", Path: req.File.Path}
		}
	case KindStaged:
		if !noOld {
			old = git.BlobSide{Rev: "HEAD", Path: oldPath}
		}
		if !noNew {
			new = git.BlobSide{Rev: "index", Path: req.File.Path}
		}
	case KindUnstaged:
		if !noOld {
			old = git.BlobSide{Rev: "index", Path: oldPath}
		}
		if !noNew {
			new = git.BlobSide{Rev: "worktree", Path: req.File.Path}
		}
	}
	return old, new
}

// BinaryToken identifies the binary diff a patch text shows. The blob
// hashes inside it change exactly when the compared content does, so the
// whole text is the identity: two patches sharing a byte length but
// differing in content must not read as unchanged, which the byte count
// alone cannot tell apart. The panel keeps the token in rawBytes, where the
// unchanged comparison of a passive refresh already looks.
func BinaryToken(raw string) int {
	h := fnv.New64a()
	_, _ = h.Write([]byte(raw))
	return int(h.Sum64())
}
