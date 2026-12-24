package git

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// HardResetVersion captures the tracked changes a hard reset can discard.
// Untracked and ignored files are checked separately against the target tree.
type HardResetVersion struct {
	index [32]byte
	paths []FileChange
	files []DiscardVersion
}

func (r *Repo) HardResetVersion(st Status) (*HardResetVersion, error) {
	raw, err := r.run(quick, "diff", "--cached", "--raw", "-z", "--no-abbrev", "--no-renames")
	if err != nil {
		return nil, err
	}
	v := &HardResetVersion{index: sha256.Sum256(raw)}
	for _, f := range st.Unstaged {
		if f.Status != '?' && f.Status != '!' {
			v.paths = append(v.paths, f)
		}
	}
	v.files, err = r.DiscardVersions(v.paths)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (v *HardResetVersion) Matches(other *HardResetVersion) bool {
	return v != nil && other != nil && v.index == other.index &&
		slices.Equal(v.paths, other.paths) && slices.Equal(v.files, other.files)
}

func (v *HardResetVersion) ModifiedDuring(start, end time.Time) bool {
	for _, f := range v.files {
		if f.ModifiedDuring(start, end) {
			return true
		}
	}
	return false
}

// DiscardVersion identifies both the content to lose and its replacement.
type DiscardVersion struct {
	index    [2]string
	worktree string
	Modified time.Time // Local files only. A remote clock cannot be compared with the UI clock.
}

// ModifiedDuring reports a local file saved between start and end, the end of
// the check. A time past end is no save: an unpacked archive or a clock that
// was set back leaves one, and the file would never pass the check.
func (v DiscardVersion) ModifiedDuring(start, end time.Time) bool {
	return v.Modified.After(start) && !v.Modified.After(end)
}

func (r *Repo) DiscardVersions(files []FileChange) ([]DiscardVersion, error) {
	paths := make([]string, len(files))
	for i, f := range files {
		if err := validateWorktreePath(f.Path); err != nil {
			return nil, err
		}
		paths[i] = f.Path
	}
	entries, err := r.lsFilesStageEntries(paths)
	if err != nil {
		return nil, err
	}
	versions := make([]DiscardVersion, len(files))
	for i, f := range files {
		v := &versions[i]
		v.index = entries[f.Path]
		switch {
		case f.Status == 'D':
			// The status check verifies the deletion is still present.
		case v.index[0] == "160000":
			v.worktree, err = r.worktreeSubmodulePin(f.Path)
		default:
			v.worktree, err = r.discardFileID(f.Path)
			// Stat after hashing so a save during the read is also detected.
			if root, local := r.localWorktreeRoot(); err == nil && local {
				info, statErr := os.Lstat(filepath.Join(root, filepath.FromSlash(f.Path)))
				if statErr != nil {
					return nil, statErr
				}
				v.Modified = info.ModTime()
			}
		}
		if err != nil {
			return nil, fmt.Errorf("cannot check %s before discard: %w", f.Path, err)
		}
	}
	return versions, nil
}

// Read links as links and keep regular-file content on the repository host.
func (r *Repo) discardFileID(path string) (string, error) {
	if root, ok := r.localWorktreeRoot(); ok {
		full := filepath.Join(root, filepath.FromSlash(path))
		info, err := os.Lstat(full)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(full)
			return "link:" + target, err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("not a regular file")
		}
	}
	if ssh, ok := r.Exec.(*SSHExecutor); ok {
		ctx, cancel := context.WithTimeout(r.baseCtx(), slow)
		defer cancel()
		p := remoteJoin(ssh.DirPath(), path)
		out, err := ssh.RunShell(ctx, "if [ -L "+p+" ]; then printf 'link:' && readlink -n -- "+p+"; elif [ -f "+p+" ]; then git hash-object --no-filters -- "+p+"; else exit 1; fi")
		return string(out), err
	}
	out, err := r.run(slow, "hash-object", "--no-filters", "--", path)
	if err == nil && !oidPresent(strings.TrimSpace(string(out))) {
		return "", fmt.Errorf("missing file hash")
	}
	return string(out), err
}
