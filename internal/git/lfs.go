package git

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNoLFS says git-lfs is not installed where the repository's git runs.
var ErrNoLFS = errors.New("Git LFS is not installed")

// LFSVersion returns the first field of git lfs version — the version and
// build of the git-lfs git runs — or ErrNoLFS when git answers that lfs is
// not one of its commands, the state of a machine without git-lfs. Any
// other failure is the command's own.
func (r *Repo) LFSVersion() (string, error) {
	out, err := r.run(quick, "lfs", "version")
	if err != nil {
		if lfsMissing(err) {
			return "", ErrNoLFS
		}
		return "", err
	}
	version := strings.TrimSpace(string(out))
	if fields := strings.Fields(version); len(fields) > 0 {
		return fields[0], nil
	}
	return "", fmt.Errorf("git lfs version printed nothing")
}

// lfsMissing reports whether the failure is git refusing lfs as one of its
// commands: exit status 1 with the complaint on standard error. The message
// covers whatever subcommand name was tried, so a stray lfs-something of
// the user's own configuration never reads as git-lfs missing.
func lfsMissing(err error) bool {
	if ExitCode(err) != 1 {
		return false
	}
	var ge *Error
	if !errors.As(err, &ge) {
		return false
	}
	return strings.Contains(ge.Stderr, "'lfs' is not a git command")
}

// LFSInstall runs git lfs install: the Git LFS filters go into the global
// configuration and the Git LFS hooks into this repository. Install is not
// scoped to the repository (--local): the repository's own filters would be
// neutralized by the filter protection of the passive reads, while the
// user's global ones run everywhere — see repofilters.go.
func (r *Repo) LFSInstall() error {
	_, err := r.run(quick, "lfs", "install")
	return err
}

// LFSInitialized reports whether the effective configuration — local over
// global, as git merges them — defines the lfs clean or process filter, in
// whichever scope.
func (r *Repo) LFSInitialized() (bool, error) {
	_, err := r.run(quick, "config", "--get-regexp", `^filter\.lfs\.(clean|process)$`)
	if ExitCode(err) == 1 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// LFSTrackedPatterns lists the patterns the top-level .gitattributes tracks
// in Git LFS: the first column of every line assigning filter=lfs, in the
// file's order. A missing file is an empty list, not an error. Subdirectory
// .gitattributes files do not count: only the top-level one is read.
func (r *Repo) LFSTrackedPatterns() ([]string, error) {
	text, err := r.ReadFile(".gitattributes")
	if err != nil {
		return nil, err
	}
	return ParseLFSTrackedPatterns(text), nil
}

// ParseLFSTrackedPatterns reads the LFS-tracked patterns of one
// .gitattributes text: the first column of every line whose filter
// attribute resolves to lfs. Comment lines — # before any attribute — and
// blank lines count nothing. The pattern column may be double-quoted, as
// git reads it for names with whitespace, with \" and \\ escaping; a line
// whose quote never closes is malformed and counts nothing, exactly as a
// line without filter=lfs does. One line's later assignment of an attribute
// wins over the earlier, as git applies them, so filter=lfs followed by
// -filter tracks nothing while the reverse order tracks.
func ParseLFSTrackedPatterns(text string) []string {
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		if pattern, tracked := parseLFSAttributesLine(line); tracked {
			out = append(out, pattern)
		}
	}
	return out
}

// parseLFSAttributesLine reads one line of a .gitattributes, reporting the
// pattern of a line whose filter attribute resolves to lfs. Leading
// whitespace before the pattern is not part of it, as git reads attribute
// lines.
func parseLFSAttributesLine(line string) (string, bool) {
	line = strings.TrimLeft(line, " \t")
	if line == "" || strings.HasPrefix(line, "#") {
		return "", false
	}
	var pattern string
	if strings.HasPrefix(line, `"`) {
		var b strings.Builder
		rest := line[1:]
		closed := false
		for len(rest) > 0 {
			ch := rest[0]
			switch {
			case ch == '\\' && len(rest) > 1:
				b.WriteByte(rest[1])
				rest = rest[2:]
			case ch == '\\':
				rest = rest[1:]
			case ch == '"':
				closed = true
				rest = rest[1:]
			default:
				b.WriteByte(ch)
				rest = rest[1:]
			}
			if closed {
				break
			}
		}
		if !closed {
			return "", false
		}
		pattern = b.String()
		line = rest
	} else {
		end := strings.IndexAny(line, " \t")
		if end < 0 {
			// A line of one word is a pattern without attributes: nothing
			// assigns filter=lfs on it.
			return "", false
		}
		pattern = line[:end]
		line = line[end:]
	}
	if pattern == "" {
		return "", false
	}

	// state tracks the filter attribute as the line's assignments apply in
	// order: 0 unset/unspecified or never set, 1 set to a value, 2 the bare attribute.
	state := 0
	value := ""
	for _, tok := range strings.Fields(line) {
		switch {
		case tok == "-filter" || tok == "!filter" || strings.HasPrefix(tok, "-filter="):
			state, value = 0, ""
		case tok == "filter":
			state, value = 2, ""
		case strings.HasPrefix(tok, "filter="):
			state, value = 1, strings.TrimPrefix(tok, "filter=")
		}
	}
	return pattern, state == 1 && value == "lfs"
}

// LFSTrack records a Git LFS pattern in .gitattributes and stages that file.
// Git LFS writes the pattern itself; this does not copy file contents.
func (r *Repo) LFSTrack(pattern string) error {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return fmt.Errorf("a Git LFS pattern is empty")
	}
	if _, err := r.run(quick, "lfs", "track", "--", pattern); err != nil {
		return err
	}
	return r.Stage(".gitattributes")
}

// LFSFetch downloads every Git LFS object from remote. An empty remote
// uses the remote Git LFS would choose itself.
func (r *Repo) LFSFetch(remote string) error {
	args := []string{"lfs", "fetch", "--all"}
	if remote = strings.TrimSpace(remote); remote != "" {
		if strings.HasPrefix(remote, "-") {
			// git-lfs is its own program: how it forwards the remote to the
			// git commands it runs is out of reach of a separator here, so a
			// name that would read as options is refused instead.
			return fmt.Errorf("fetching Git LFS objects: the remote name %q is not usable", remote)
		}
		args = append(args, remote)
	}
	_, err := r.run(slow, args...)
	return err
}

// LFSPull downloads Git LFS objects for the checked-out revision from remote
// and updates the working copy. An empty remote lets Git LFS choose.
func (r *Repo) LFSPull(remote string) error {
	args := []string{"lfs", "pull"}
	if remote = strings.TrimSpace(remote); remote != "" {
		if strings.HasPrefix(remote, "-") {
			return fmt.Errorf("pulling Git LFS objects: the remote name %q is not usable", remote)
		}
		args = append(args, remote)
	}
	_, err := r.run(slow, args...)
	return err
}

func (r *Repo) LFSPrune() error {
	_, err := r.run(slow, "lfs", "prune")
	return err
}

// LFSLock locks path on the Git LFS server. LFSUnlock removes that lock.
// force removes a lock held by someone else when the server allows it.
func (r *Repo) LFSLock(path string, unlock, force bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("a Git LFS lock needs a file")
	}
	verb := "lock"
	if unlock {
		verb = "unlock"
	}
	args := []string{"lfs", verb}
	if unlock && force {
		args = append(args, "--force")
	}
	args = append(args, "--", path)
	_, err := r.run(slow, args...)
	return err
}

// LFSLockInfo is one lock the Git LFS server reports: the path it holds,
// who holds it, and the server's own id of the lock.
type LFSLockInfo struct {
	Path  string
	Owner string
	ID    string
}

// LFSLocks lists every lock the Git LFS server reports for this
// repository. The command talks to the server, so a repository whose
// remote has no lock support — or none at all — fails here; the error is
// the command's own, never an empty list, so the caller can tell the lock
// answers apart from there simply being no locks.
func (r *Repo) LFSLocks() ([]LFSLockInfo, error) {
	out, err := r.run(slow, "lfs", "locks", "--json")
	if err != nil {
		return nil, err
	}
	return parseLFSLockOwners(out), nil
}

// LFSFile is one path Git LFS tracks in the checked-out revision. Present
// is false when the pointer is checked out but the object is not in the
// local cache.
type LFSFile struct {
	Path    string
	ID      string
	Present bool
}

// LFSFiles lists every path Git LFS tracks in the checked-out revision,
// and whether its object is present — never --all of every revision: locks
// and pulls act on the checkout, so the list a lock button hangs on is the
// checkout's. Locks are not read here: the lock server can be slow or
// unreachable, and the listing must not wait on it — LFSLocks reads them
// separately.
func (r *Repo) LFSFiles() ([]LFSFile, error) {
	out, err := r.run(slow, "lfs", "ls-files", "-l")
	if err != nil {
		return nil, err
	}
	return ParseLFSFiles(out), nil
}
