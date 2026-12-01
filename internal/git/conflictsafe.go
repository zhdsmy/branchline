package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxConflictBytes caps how much of a conflicted file is read for
// display: enough for any hand-written source file, small enough to stay
// fast over SSH.
const DefaultMaxConflictBytes = 2 << 20

// ErrConflictMarkersRemain refuses to stage or write a file that still
// has conflict markers.
var ErrConflictMarkersRemain = errors.New("the file still has conflict markers")

// ErrConflictStateChanged refuses to resolve a conflict whose repository
// state changed since it was read: another process or session touched it.
var ErrConflictStateChanged = errors.New("the conflict state changed since it was read")

// ErrConflictNotUnmerged refuses to touch a path that is no longer
// conflicted, so a resolved file is never overwritten.
var ErrConflictNotUnmerged = errors.New("the path is no longer unmerged")

// ConflictIdentity pins one conflicted path to the exact repository state
// it was read in. The safe write primitives compare it with a live read
// before changing anything.
type ConflictIdentity struct {
	Path      string
	Code      string
	State     string
	Head      string
	Operation string
	BaseOID   string
	OursOID   string
	TheirsOID string
}

// ConflictIdentity returns the identity of the unmerged path, if any.
func (s Status) ConflictIdentity(path string) (ConflictIdentity, bool) {
	stage, ok := s.ConflictStage(path)
	if !ok {
		return ConflictIdentity{}, false
	}
	return ConflictIdentity{
		Path:      stage.Path,
		Code:      stage.Code,
		State:     s.State,
		Head:      s.Head,
		Operation: s.Operation,
		BaseOID:   stage.BaseOID,
		OursOID:   stage.OursOID,
		TheirsOID: stage.TheirsOID,
	}, true
}

// ConflictInspection is everything the conflict view needs for one path:
// which stages exist, what they contain, and the conflict blocks of the
// working tree file. Large or binary stages are flagged, not read out.
type ConflictInspection struct {
	Identity       ConflictIdentity
	HaveBase       bool
	HaveOurs       bool
	HaveTheirs     bool
	BaseMode       string
	OursMode       string
	TheirsMode     string
	WorktreeExists bool
	WorktreeMode   string
	IsSubmodule    bool
	Binary         bool
	TooLarge       bool
	WorktreeText   string
	OursText       string
	TheirsText     string
	BaseText       string
	Hunks          []ConflictHunk
	HasMarkers     bool
}

// InspectConflict reads one unmerged path: its stages, their contents,
// and the working tree file, for the conflict view. Contents bigger than
// maxBytes are flagged TooLarge and left out; binary contents are flagged
// and never decoded as text. maxBytes of 0 or less uses
// DefaultMaxConflictBytes.
func (r *Repo) InspectConflict(path string, maxBytes int) (ConflictInspection, error) {
	var insp ConflictInspection
	if strings.TrimSpace(path) == "" {
		return insp, fmt.Errorf("missing conflict path")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxConflictBytes
	}
	st, err := r.Status()
	if err != nil {
		return insp, err
	}
	identity, ok := st.ConflictIdentity(path)
	if !ok {
		return insp, fmt.Errorf("%s is not unmerged: %w", path, ErrConflictNotUnmerged)
	}
	stage, _ := st.ConflictStage(path)
	live, err := r.unmergedIndexStages(path)
	if err != nil {
		return insp, err
	}
	if err := verifyStageOIDs(stage, live); err != nil {
		return insp, fmt.Errorf("%s: %w", path, err)
	}

	insp.Identity = identity
	insp.HaveBase, insp.HaveOurs, insp.HaveTheirs = stage.HaveBase(), stage.HaveOurs(), stage.HaveTheirs()
	insp.BaseMode, insp.OursMode, insp.TheirsMode = stage.BaseMode, stage.OursMode, stage.TheirsMode
	insp.WorktreeExists, insp.WorktreeMode = stage.WorktreeExists(), stage.WorktreeMode
	insp.IsSubmodule = stage.IsSubmodule()
	if insp.IsSubmodule {
		// Gitlink objects live in the submodule's own object store, so
		// there is nothing to read here.
		return insp, nil
	}

	readSide := func(oid string) string {
		if !oidPresent(oid) || insp.TooLarge {
			return ""
		}
		size, err := r.blobSize(oid)
		if err != nil || size > maxBytes {
			if err == nil {
				insp.TooLarge = true
			}
			return ""
		}
		data, err := r.run(quick, "cat-file", "blob", oid)
		if err != nil {
			return ""
		}
		if IsBinaryContent(data) {
			insp.Binary = true
			return ""
		}
		return string(data)
	}
	insp.BaseText = readSide(stage.BaseOID)
	insp.OursText = readSide(stage.OursOID)
	insp.TheirsText = readSide(stage.TheirsOID)

	if insp.WorktreeExists && !insp.TooLarge {
		if stage.WorktreeMode == "120000" {
			// A symbolic link carries no text to merge: its resolution is the
			// link target, the same bytes git add stages for it. Read those
			// bytes without following the link, so a dangling target and a
			// target file full of conflict markers stay invisible here.
			if data, err := r.worktreeFile(path); err == nil {
				switch {
				case len(data) > maxBytes:
					insp.TooLarge = true
				case IsBinaryContent(data):
					insp.Binary = true
				default:
					insp.WorktreeText = string(data)
					insp.Hunks = ParseConflictHunks(insp.WorktreeText)
					insp.HasMarkers = HasConflictMarkers(insp.WorktreeText)
				}
			}
		} else if oid, err := r.worktreeBlobOID(path); err == nil {
			size, sizeErr := r.blobSize(oid)
			switch {
			case sizeErr != nil:
			case size > maxBytes:
				insp.TooLarge = true
			default:
				data, err := r.run(quick, "cat-file", "blob", oid)
				if err == nil {
					if IsBinaryContent(data) {
						insp.Binary = true
					} else {
						insp.WorktreeText = string(data)
						insp.Hunks = ParseConflictHunks(insp.WorktreeText)
						insp.HasMarkers = HasConflictMarkers(insp.WorktreeText)
					}
				}
			}
		}
	}
	return insp, nil
}

// blobSize is the byte size of an object, or an error when git cannot
// read it.
func (r *Repo) blobSize(oid string) (int, error) {
	out, err := r.run(quick, "cat-file", "-s", oid)
	if err != nil {
		return 0, err
	}
	var size int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &size); err != nil {
		return 0, fmt.Errorf("git cat-file -s: unexpected size %q", strings.TrimSpace(string(out)))
	}
	return size, nil
}

// worktreeBlobOID writes the working tree file of path into the object
// store and returns its id, reading the file the same way on this
// machine and over SSH. git hash-object follows a symbolic link, so this
// is for regular files only: the callers read a symlink's target text
// with worktreeFile instead, never the file the link points at.
func (r *Repo) worktreeBlobOID(path string) (string, error) {
	out, err := r.run(quick, "hash-object", "-w", "--", path)
	if err != nil {
		return "", err
	}
	oid := strings.TrimSpace(string(out))
	if !oidPresent(oid) {
		return "", fmt.Errorf("git hash-object returned no object id for %s", path)
	}
	return oid, nil
}

// unmergedIndexStages are the stage entries of one unmerged path, by
// stage number.
func (r *Repo) unmergedIndexStages(path string) (map[string][2]string, error) {
	out, err := r.run(quick, "--literal-pathspecs", "ls-files", "--unmerged", "-z", "--", path)
	if err != nil {
		return nil, err
	}
	stages := map[string][2]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		if entry == "" {
			continue
		}
		meta, name, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || !isHex(fields[1]) {
			return nil, fmt.Errorf("invalid conflict index entry %q", entry)
		}
		if name != path {
			continue
		}
		stages[fields[2]] = [2]string{fields[0], fields[1]}
	}
	return stages, nil
}

// verifyStageOIDs cross-checks the stage objects the status recorded
// against the index itself: a mismatch means the conflict changed while
// it was being read.
func verifyStageOIDs(stage ConflictStage, live map[string][2]string) error {
	want := map[string]string{}
	if stage.HaveBase() {
		want["1"] = stage.BaseOID
	}
	if stage.HaveOurs() {
		want["2"] = stage.OursOID
	}
	if stage.HaveTheirs() {
		want["3"] = stage.TheirsOID
	}
	if len(want) != len(live) {
		return fmt.Errorf("conflict index stages do not match the status: %w", ErrConflictStateChanged)
	}
	for key, oid := range want {
		entry, ok := live[key]
		if !ok || entry[1] != oid {
			return fmt.Errorf("conflict index stages do not match the status: %w", ErrConflictStateChanged)
		}
	}
	return nil
}

// verifyConflictIdentity guards every write primitive: the path must
// still be unmerged in exactly the state the caller read, or nothing is
// touched and an error comes back.
func (r *Repo) verifyConflictIdentity(path string, expected ConflictIdentity) (ConflictStage, error) {
	if strings.TrimSpace(path) == "" || expected.Path != path {
		return ConflictStage{}, fmt.Errorf("conflict identity does not name %q", path)
	}
	st, err := r.Status()
	if err != nil {
		return ConflictStage{}, err
	}
	stage, ok := st.ConflictStage(path)
	if !ok {
		return ConflictStage{}, fmt.Errorf("%s: %w", path, ErrConflictNotUnmerged)
	}
	live, ok := st.ConflictIdentity(path)
	if !ok || live != expected {
		return ConflictStage{}, fmt.Errorf("%s: %w", path, ErrConflictStateChanged)
	}
	stages, err := r.unmergedIndexStages(path)
	if err != nil {
		return ConflictStage{}, err
	}
	if err := verifyStageOIDs(stage, stages); err != nil {
		return ConflictStage{}, fmt.Errorf("%s: %w", path, err)
	}
	return stage, nil
}

// SafeTakeConflictSide resolves an unmerged path to one side of the
// merge: "ours" or "theirs". A side that does not exist resolves to a
// deletion. The conflict must still be exactly as expected describes it,
// or nothing is changed, and a path obstructed by untracked or ignored
// content is refused rather than destroying it.
func (r *Repo) SafeTakeConflictSide(path, side string, expected ConflictIdentity) error {
	switch side {
	case "ours", "theirs":
	default:
		return fmt.Errorf("unknown conflict side %q", side)
	}
	stage, err := r.verifyConflictIdentity(path, expected)
	if err != nil {
		return err
	}
	if stage.IsSubmodule() {
		return fmt.Errorf("%s is a submodule conflict: resolve it inside the submodule", path)
	}
	// Whatever the resolution writes at the path's place — the side's
	// content or the deletion — an obstructing directory of untracked or
	// ignored files is never part of it, and git would destroy it silently.
	if err := r.checkWorktreeObstructions([]string{path}); err != nil {
		return err
	}
	have := stage.HaveOurs()
	if side == "theirs" {
		have = stage.HaveTheirs()
	}
	other := stage.HaveOurs() || stage.HaveTheirs()
	switch {
	case have:
		if _, err := r.run(quick, "--literal-pathspecs", "checkout", "--"+side, "--", path); err != nil {
			return err
		}
		_, err := r.run(quick, "--literal-pathspecs", "add", "-A", "--", path)
		return err
	case other:
		// The chosen side was deleted: the resolution is the deletion.
		_, err := r.run(quick, "--literal-pathspecs", "rm", "-f", "-q", "--", path)
		return err
	default:
		return fmt.Errorf("%s is deleted on both sides: use SafeDeleteConflictFile", path)
	}
}

// SafeDeleteConflictFile stages the deletion of an unmerged path, for
// conflicts where at least one side deleted the file. The conflict must
// still be exactly as expected describes it, or nothing is changed.
func (r *Repo) SafeDeleteConflictFile(path string, expected ConflictIdentity) error {
	stage, err := r.verifyConflictIdentity(path, expected)
	if err != nil {
		return err
	}
	if stage.HaveOurs() && stage.HaveTheirs() {
		return fmt.Errorf("%s exists on both sides: deleting it would lose a version", path)
	}
	_, err = r.run(quick, "--literal-pathspecs", "rm", "-f", "-q", "--", path)
	return err
}

// SafeMarkConflictResolved stages the working tree file of an unmerged
// path as its resolution. A file that still has conflict markers is
// never staged, and a path gone from the working tree is staged as a
// deletion. A symbolic link is staged as the link itself: its target
// text is the resolution and the marker scan reads that text without
// following the link, because git add records a link's own bytes, never
// the content of the file it points at. The conflict must still be
// exactly as expected describes it.
func (r *Repo) SafeMarkConflictResolved(path string, expected ConflictIdentity) error {
	stage, err := r.verifyConflictIdentity(path, expected)
	if err != nil {
		return err
	}
	if !stage.WorktreeExists() {
		_, err := r.run(quick, "--literal-pathspecs", "rm", "-f", "-q", "--", path)
		return err
	}
	var body []byte
	if stage.WorktreeMode == "120000" {
		// A symbolic link's bytes are its target text. Reading the link
		// itself never fails over a dangling target and never mistakes the
		// target file's content — conflict markers included — for the link.
		body, err = r.worktreeFile(path)
	} else {
		var oid string
		oid, err = r.worktreeBlobOID(path)
		if err == nil {
			body, err = r.run(quick, "cat-file", "blob", oid)
		}
	}
	if err != nil {
		return err
	}
	if !IsBinaryContent(body) && HasConflictMarkers(string(body)) {
		return fmt.Errorf("%s: %w", path, ErrConflictMarkersRemain)
	}
	if stage.WorktreeMode != "120000" {
		// git hash-object follows symlinks: if the regular file became a
		// symbolic link after verifyConflictIdentity, the scan above checked
		// the target file rather than the link text git add is about to stage.
		if err := r.rejectWorktreeSymlink(path); err != nil {
			return err
		}
	}
	_, err = r.run(quick, "--literal-pathspecs", "add", "-A", "--", path)
	return err
}

// rejectWorktreeSymlink reports ErrConflictStateChanged when path is currently
// a symbolic link in the working tree. SafeMarkConflictResolved calls it after
// scanning a regular file through git hash-object so a concurrent swap to a
// symlink can never stage unscanned link text.
func (r *Repo) rejectWorktreeSymlink(path string) error {
	if err := validateWorktreePath(path); err != nil {
		return err
	}
	if root, ok := r.localWorktreeRoot(); ok {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(path)))
		switch {
		case os.IsNotExist(err):
			return nil
		case err != nil:
			return err
		case info.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s: %w", path, ErrConflictStateChanged)
		default:
			return nil
		}
	}
	type remoteShell interface {
		RunShell(context.Context, string) ([]byte, error)
		DirPath() string
	}
	ssh, ok := r.Exec.(remoteShell)
	if direct, directOK := r.Exec.(*SSHExecutor); directOK {
		ssh, ok = direct, true
	}
	if ok {
		ctx, cancel := context.WithTimeout(r.baseCtx(), quick)
		defer cancel()
		full := remoteJoin(ssh.DirPath(), path)
		out, err := ssh.RunShell(ctx, "if [ -L "+full+" ]; then printf symlink; fi")
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("check %s: timed out after %s", path, quick)
		}
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(out)) == "symlink" {
			return fmt.Errorf("%s: %w", path, ErrConflictStateChanged)
		}
		return nil
	}
	st, err := r.Status()
	if err != nil {
		return err
	}
	live, ok := st.ConflictStage(path)
	if !ok {
		return fmt.Errorf("%s: %w", path, ErrConflictNotUnmerged)
	}
	if live.WorktreeMode == "120000" {
		return fmt.Errorf("%s: %w", path, ErrConflictStateChanged)
	}
	return nil
}

// SafeWriteResolvedConflict resolves an unmerged path with content: it
// writes the object, updates the index keeping the file's mode, and
// checks the file out, atomically enough that a failed write never
// touches the working tree. Content that still has conflict markers is
// refused before anything runs, and a path obstructed by untracked or
// ignored content is refused before even the object is written, so the
// resolution stays with the caller exactly as a failed write left it.
func (r *Repo) SafeWriteResolvedConflict(path, content string, expected ConflictIdentity) error {
	if HasConflictMarkers(content) {
		return fmt.Errorf("%s: %w", path, ErrConflictMarkersRemain)
	}
	stage, err := r.verifyConflictIdentity(path, expected)
	if err != nil {
		return err
	}
	if stage.IsSubmodule() {
		return fmt.Errorf("%s is a submodule conflict: resolve it inside the submodule", path)
	}
	for _, mode := range []string{stage.OursMode, stage.TheirsMode, stage.WorktreeMode} {
		if mode == "120000" {
			return fmt.Errorf("%s is a symbolic link conflict: edit it outside the conflict view", path)
		}
	}
	mode := "100644"
	for _, m := range []string{stage.OursMode, stage.TheirsMode, stage.WorktreeMode} {
		if m == "100755" {
			mode = "100755"
			break
		}
	}
	// Writing the resolution where a directory of untracked or ignored
	// files stands would make checkout-index destroy them silently, and
	// they are never part of the resolution: refuse before anything runs,
	// so the resolution stays with the caller exactly as a failed write
	// always left it.
	if err := r.checkWorktreeObstructions([]string{path}); err != nil {
		return err
	}
	out, err := r.runInput(quick, []byte(content), "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	hash := strings.TrimSpace(string(out))
	if !oidPresent(hash) {
		return fmt.Errorf("git hash-object returned no object id")
	}
	// The three-argument cacheinfo form keeps paths with commas intact,
	// and the working tree stays untouched until the index has it.
	if _, err := r.run(quick, "update-index", "--add", "--cacheinfo", mode, hash, path); err != nil {
		return err
	}
	_, err = r.run(quick, "--literal-pathspecs", "checkout-index", "-f", "--", path)
	return err
}
