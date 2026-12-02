package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CompareSides reads the two versions named by a difftool request. changed
// "index" is the index and base is its HEAD, or the empty tree when base is
// empty. An empty changed is the working tree. Any other pair is two
// revisions, with an empty base meaning the empty tree. A second path is the
// base path of a rename; a missing version is returned as an empty file.
func (r *Repo) CompareSides(base, changed string, paths ...string) (localData, remoteData []byte, localName, remoteName string, err error) {
	if len(paths) == 0 || paths[0] == "" {
		return nil, nil, "", "", fmt.Errorf("missing file to compare")
	}
	remoteName = paths[0]
	localName = remoteName
	if len(paths) > 1 && paths[1] != "" && paths[1] != remoteName {
		localName = paths[1]
	}
	switch changed {
	case "index":
		if base == "" {
			base = "HEAD"
		}
		localData, err = r.sideContent(base, localName)
		if err != nil {
			return nil, nil, "", "", err
		}
		remoteData, err = r.sideContent("index", remoteName)
	case "":
		if base == "" {
			base = "HEAD"
		}
		localData, err = r.sideContent(base, localName)
		if err != nil {
			return nil, nil, "", "", err
		}
		remoteData, err = r.sideContent("worktree", remoteName)
	default:
		if base == "" {
			tree, terr := r.emptyTreeHash(changed)
			if terr != nil {
				return nil, nil, "", "", terr
			}
			base = tree
		}
		localData, err = r.sideContent(base, localName)
		if err != nil {
			return nil, nil, "", "", err
		}
		remoteData, err = r.sideContent(changed, remoteName)
	}
	if err != nil {
		return nil, nil, "", "", err
	}
	return localData, remoteData, localName, remoteName, nil
}

// sideContent reads one revision of path. A missing path is an empty file,
// which is what an addition, deletion, or comparison with the empty tree
// shows. A submodule pin — a gitlink, mode 160000 — is no blob of this
// repository, so its side is the pin as text, "Subproject commit <hash>"
// plus one newline, exactly what git hands its own external diff. A
// connection, permission, or corrupt-reference failure is returned
// unchanged. The read uses git and therefore works over the repository's SSH
// connection without running a diff tool there.
func (r *Repo) sideContent(rev, path string) ([]byte, error) {
	if rev == "worktree" {
		return r.worktreeFile(path)
	}
	if isEmptyTreeHash(rev) {
		return []byte{}, nil
	}
	spec := ":" + path
	if rev != "index" {
		if err := validateRevisionArg(rev); err != nil {
			return nil, err
		}
		spec = rev + ":" + path
	}
	out, err := r.run(slow, "rev-parse", "-q", "--verify", spec)
	if err != nil {
		if missingObject(err) {
			if err := r.confirmRevision(rev); err != nil {
				return nil, err
			}
			return []byte{}, nil
		}
		return nil, err
	}
	hash := strings.TrimSpace(string(out))
	if !isHex(hash) {
		return nil, fmt.Errorf("git rev-parse returned %q", out)
	}
	data, err := r.run(slow, "cat-file", "blob", hash)
	if err != nil {
		// The object a submodule pin names lives in the submodule's own
		// repository, so reading it as a blob of this one fails. The mode
		// decides: only a gitlink becomes a pin line, anything else keeps
		// the read error.
		if pin, pinErr := r.gitlinkPin(rev, path); pinErr == nil && pin != "" {
			return []byte("Subproject commit " + pin + "\n"), nil
		}
		return nil, err
	}
	return data, nil
}

// gitlinkPin is the commit hash a submodule at path is pinned to in rev, or
// "" when rev records no gitlink for the path. Only a failed blob read calls
// for it, so plain files never pay for the listing.
func (r *Repo) gitlinkPin(rev, path string) (string, error) {
	var out []byte
	var err error
	if rev == "index" {
		out, err = r.run(slow, "ls-files", "--stage", "-z", "--", path)
	} else {
		out, err = r.run(slow, "ls-tree", "-z", rev, "--", path)
	}
	if err != nil {
		return "", err
	}
	for _, entry := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		tab := strings.IndexByte(entry, '\t')
		if tab < 0 || entry[tab+1:] != path {
			continue
		}
		fields := strings.Fields(entry[:tab])
		// ls-files --stage is "mode hash stage", ls-tree is
		// "mode type hash"; a gitlink is mode 160000 in both.
		if len(fields) < 2 || fields[0] != "160000" {
			continue
		}
		hash := fields[1]
		if rev != "index" {
			if len(fields) < 3 {
				continue
			}
			hash = fields[2]
		}
		if !isHex(hash) {
			continue
		}
		return hash, nil
	}
	return "", nil
}

// worktreeFile reads a working-tree path without writing an object. A
// symlink yields its target text, the same bytes the blob of a symlink
// holds, not the content of the file the link points at. A submodule —
// present as a directory — yields its pin as text, like the revision sides
// do. A local repository opens the file directly. SSH prints the file from
// the server without invoking a diff tool. Only a confirmed missing file is
// an empty side.
func (r *Repo) worktreeFile(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" || pathEscapes(path) {
		return nil, fmt.Errorf("missing file to compare")
	}
	if root, ok := r.localWorktreeRoot(); ok {
		return r.localWorktreeFile(path, filepath.Join(root, filepath.FromSlash(path)))
	}
	type remoteShell interface {
		RunShell(context.Context, string) ([]byte, error)
		DirPath() string
	}
	ssh, ok := r.Exec.(remoteShell)
	if direct, directOK := r.Exec.(*SSHExecutor); directOK {
		ssh, ok = direct, true
	}
	if !ok {
		return nil, fmt.Errorf("cannot read the working tree of %s", r.Exec.Describe())
	}
	ctx, cancel := context.WithTimeout(context.Background(), slow)
	defer cancel()
	// One round trip covers both shapes: a symlink prints its target
	// without a trailing newline, anything else is the file's content.
	full := remoteJoin(ssh.DirPath(), path)
	out, err := ssh.RunShell(ctx, "if [ -L "+full+" ]; then readlink -n -- "+full+"; else cat -- "+full+"; fi")
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("read %s: timed out after %s", path, slow)
	}
	if err != nil {
		// cat of a directory fails, and a submodule is one in the working
		// tree: its pin is the answer when it is one. A missing file is a
		// missing submodule's directory too, so the probe comes first,
		// unless SSH itself failed to connect.
		if ExitCode(err) != 255 {
			if pin, pinErr := r.worktreeSubmodulePin(path); pinErr != nil {
				return nil, pinErr
			} else if pin != "" {
				return []byte("Subproject commit " + pin + "\n"), nil
			}
		}
		if missingRemoteFile(err) {
			return []byte{}, nil
		}
		return nil, err
	}
	return out, nil
}

// localWorktreeRoot is the root of the executor's working tree when it is
// one reachable through the file system: the worktree of an executor that
// names its own, the directory of a plain local executor. The bool is false
// for a repository reached over SSH.
func (r *Repo) localWorktreeRoot() (string, bool) {
	if rooted, ok := r.Exec.(interface{ Worktree() string }); ok {
		if root := strings.TrimSpace(rooted.Worktree()); root != "" {
			return root, true
		}
	}
	if local, ok := r.Exec.(*LocalExecutor); ok && strings.TrimSpace(local.Dir) != "" {
		return local.Dir, true
	}
	return "", false
}

// localWorktreeFile reads one path inside a working tree reachable through
// the file system, following the rules worktreeFile documents.
func (r *Repo) localWorktreeFile(path, full string) ([]byte, error) {
	info, err := os.Lstat(full)
	switch {
	case os.IsNotExist(err):
		// A missing file can still be the never-initialized directory of a
		// submodule; the probe answers "" for anything else. Its failure —
		// a conflicted submodule whose own checkout cannot be read — is
		// reported instead of comparing an empty file that was never there.
		if pin, pinErr := r.worktreeSubmodulePin(path); pinErr != nil {
			return nil, pinErr
		} else if pin != "" {
			return []byte("Subproject commit " + pin + "\n"), nil
		}
		return []byte{}, nil
	case err != nil:
		return nil, err
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(full)
		if err != nil {
			return nil, err
		}
		return []byte(target), nil
	case info.IsDir():
		if pin, pinErr := r.worktreeSubmodulePin(path); pinErr != nil {
			return nil, pinErr
		} else if pin != "" {
			return []byte("Subproject commit " + pin + "\n"), nil
		}
		// A directory that is no submodule cannot be read as a file; that
		// failure is the answer, as it always was.
	}
	data, err := os.ReadFile(full)
	if os.IsNotExist(err) {
		return []byte{}, nil
	}
	return data, err
}

// worktreeSubmodulePin is the commit the submodule at path has checked out
// in the working tree, or "" when path is no submodule. git submodule
// status prints one line per submodule as "<marker><hash> <path>" followed
// optionally by " (<describe>)"; the "-" marker of a submodule that was
// never initialized already carries the index pin, which is the
// comparison's documented fallback. Matching the remainder against path
// instead of splitting on whitespace preserves paths that contain spaces
// while keeping a parent directory from borrowing a nested submodule's pin.
// Only a failed file read calls for it, so plain files never pay for the
// command. The "U" marker of a submodule whose merge conflict left its pin
// unmerged carries an all-zero hash — no commit at all — so the checkout is
// resolved inside the submodule's own repository instead, and the failure
// to read it is the answer rather than a made-up commit.
func (r *Repo) worktreeSubmodulePin(path string) (string, error) {
	out, err := r.run(slow, "submodule", "status", "--", path)
	if err != nil {
		// The listing itself fails for a path the index does not know, so a
		// missing file is exactly such a failure: the probe answers no
		// submodule, as it always did. Only the conflicted checkout's own
		// resolution below reports errors.
		return "", nil
	}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case ' ', '+', '-':
		case 'U':
			hash, rest, ok := strings.Cut(line[1:], " ")
			if !ok || !isHex(hash) {
				continue
			}
			if rest != path && !strings.HasPrefix(rest, path+" (") {
				continue
			}
			return r.conflictedSubmodulePin(path)
		default:
			continue
		}
		hash, rest, ok := strings.Cut(line[1:], " ")
		if !ok || !isHex(hash) {
			continue
		}
		if rest != path && !strings.HasPrefix(rest, path+" (") {
			continue
		}
		return hash, nil
	}
	return "", nil
}

// conflictedSubmodulePin resolves the commit the conflicted submodule at
// path has checked out, running one git command inside it through the
// repository's own connection. In a real checkout the submodule is the root
// of its own repository, where rev-parse --show-prefix prints an empty line
// ahead of the HEAD hash. Anything else — the directory missing, an empty
// directory resolving in the parent repository, or a checkout without a
// commit — answers the error instead of a commit that was never read.
func (r *Repo) conflictedSubmodulePin(path string) (string, error) {
	out, err := r.run(quick, "-C", path, "rev-parse", "--show-prefix", "HEAD")
	if err != nil {
		return "", fmt.Errorf("cannot read the conflicted submodule %s: %w", path, err)
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) != 2 || lines[0] != "" {
		return "", fmt.Errorf("the conflicted submodule %s is not checked out", path)
	}
	if !isHex(lines[1]) {
		return "", fmt.Errorf("the conflicted submodule %s resolved no commit", path)
	}
	return lines[1], nil
}

// confirmRevision checks that rev itself can be resolved before a missing
// path is treated as an empty side. A missing index entry or path in a valid
// revision exits 1, but so can a bad revision. HEAD in an unborn repository
// is a valid empty base. Any other revision failure is returned.
func (r *Repo) confirmRevision(rev string) error {
	if rev == "index" {
		return r.confirmIndex()
	}
	if rev == "HEAD" {
		if err := r.confirmCommit("HEAD"); err == nil {
			return nil
		} else if !missingObject(err) {
			return err
		}
		return r.confirmUnbornHEAD()
	}
	return r.confirmCommit(rev)
}

// confirmIndex accepts a readable index, including one with no entry for the
// requested path and one in an unborn repository. A damaged index is an error.
// The check only lists the index, so it does not refresh or rewrite it.
func (r *Repo) confirmIndex() error {
	_, err := r.run(slow, "ls-files", "--stage", "--")
	return err
}

// confirmUnbornHEAD accepts the missing commit only after HEAD is symbolic and
// its target ref does not exist. A detached HEAD and a ref naming a missing or
// unsuitable object are not an unborn repository.
func (r *Repo) confirmUnbornHEAD() error {
	out, err := r.run(slow, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return fmt.Errorf("git HEAD does not resolve to a commit")
	}
	ref := strings.TrimSpace(string(out))
	if ref == "" {
		return fmt.Errorf("git symbolic-ref returned an empty HEAD")
	}
	_, err = r.run(slow, "show-ref", "--verify", "--quiet", ref)
	if missingObject(err) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("git HEAD does not resolve to a commit")
	}
	return err
}

// confirmCommit requires rev to resolve to a commit. A quiet missing result
// is still a failure: exit 1 also covers a ref whose object cannot be read.
func (r *Repo) confirmCommit(rev string) error {
	if err := validateRevisionArg(rev); err != nil {
		return err
	}
	out, err := r.run(slow, "rev-parse", "-q", "--verify", rev+"^{commit}")
	if err != nil {
		return err
	}
	if !isHex(strings.TrimSpace(string(out))) {
		return fmt.Errorf("git rev-parse returned %q", out)
	}
	return nil
}

func missingObject(err error) bool {
	return ExitCode(err) == 1
}

func missingRemoteFile(err error) bool {
	var ge *Error
	if !errors.As(err, &ge) || ge.ExitCode == 255 {
		return false
	}
	msg := strings.ToLower(ge.Stderr)
	return strings.Contains(msg, "no such file") || strings.Contains(msg, "not a directory")
}

func pathEscapes(path string) bool {
	rel := strings.TrimPrefix(filepath.ToSlash(path), "/")
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return true
		}
	}
	return rel == ""
}

func remoteJoin(root, path string) string {
	rel := strings.TrimPrefix(filepath.ToSlash(path), "/")
	base := strings.TrimRight(root, "/")
	switch {
	case base == "~":
		base = "~"
	case strings.HasPrefix(base, "~/"):
		base = "~/" + ShellQuote(base[2:])
	default:
		base = ShellQuote(base)
	}
	return base + "/" + ShellQuote(rel)
}
