package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// RepoScanOptions are the limits of a repository scan. A zero field takes
// the default: depth 4, at most 500 repositories and at most 20000 folders
// read. A negative field is an error.
type RepoScanOptions struct {
	MaxDepth   int
	MaxRepos   int
	MaxFolders int
}

// RepoScan is what a scan below one folder found. Repos are absolute paths
// of the folders that hold a .git, sorted without regard to case; they are
// logical paths under Root, with no symbolic link resolved. Truncated
// reports that a limit ended the scan early, so more repositories may
// exist than Repos holds.
type RepoScan struct {
	Root      string
	Repos     []string
	Truncated bool
}

// The scan defaults, per the product rule: four levels down from the
// chosen folder, and the scan stops at 500 repositories or 20000 folders.
const (
	scanDefaultDepth   = 4
	scanDefaultRepos   = 500
	scanDefaultFolders = 20000
)

// Exit codes of the remote scan script, one per way the starting folder
// can fail. They are the script's contract with scanSSH; the small numbers
// leave 1 and 2 to the shell's own failures and 255 to ssh itself.
const (
	scanExitNotExist   = 3
	scanExitPermission = 4
	scanExitNotFolder  = 5
)

// FindRepositories scans the folder the executor's Dir names, and the
// folders under it down to the scan depth, for Git repositories: a folder
// holding a .git directory or file is a repository, whatever shape that
// .git has. The scan does not check that a .git is a valid repository —
// the server need not even have git installed — because adding a scanned
// repository to the app's list checks it with TopLevel then. A .git that
// is a symbolic link to a directory or a file counts as well, the form
// worktrees and submodules carry.
//
// The scan is the same on this machine and on a server: folders whose
// name starts with a dot are not entered (the starting folder itself is
// scanned even then), symbolic links are not followed (besides the .git
// check and a starting folder that is itself a link, which the user
// picked), and folders that cannot be read or entered are skipped without
// error. A repository is not entered, so repositories nested inside one —
// submodules among them — are not listed. The starting folder is depth 0;
// folders up to MaxDepth are checked for .git, and only folders above
// MaxDepth are entered.
//
// The scan stops early when MaxRepos repositories are found or MaxFolders
// folders have been read, reporting what it found with Truncated set; the
// remote scan enforces the limits on the server instead of shipping the
// whole tree back. Canceling ctx ends the scan on either side, with an
// error that is ctx.Err().
func FindRepositories(ctx context.Context, ex Executor, opts RepoScanOptions) (RepoScan, error) {
	depth, repos, folders, err := scanLimits(opts)
	if err != nil {
		return RepoScan{}, err
	}
	switch e := ex.(type) {
	case *LocalExecutor:
		return scanLocal(ctx, e, depth, repos, folders)
	case *SSHExecutor:
		return scanSSH(ctx, e, depth, repos, folders)
	}
	return RepoScan{}, fmt.Errorf("scan: cannot scan with executor %T", ex)
}

func scanLimits(opts RepoScanOptions) (depth, repos, folders int, err error) {
	if opts.MaxDepth < 0 || opts.MaxRepos < 0 || opts.MaxFolders < 0 {
		return 0, 0, 0, fmt.Errorf("scan: the limits cannot be negative: %+v", opts)
	}
	depth, repos, folders = opts.MaxDepth, opts.MaxRepos, opts.MaxFolders
	if depth == 0 {
		depth = scanDefaultDepth
	}
	if repos == 0 {
		repos = scanDefaultRepos
	}
	if folders == 0 {
		folders = scanDefaultFolders
	}
	return depth, repos, folders, nil
}

// scanJoin joins a path element with a slash, keeping the logical form of
// the parent: no cleaning that would resolve dots the remote shell never
// saw, and no double slash when the parent is the root folder itself.
func scanJoin(parent, name string) string {
	return strings.TrimSuffix(parent, "/") + "/" + name
}

// scanHasDotGit reports whether dir holds a .git directory or regular
// file. os.Stat follows the link of a .git that is one, as the rule asks;
// a broken link, or one neither directory nor file, is not a repository.
func scanHasDotGit(dir string) bool {
	st, err := os.Stat(scanJoin(dir, ".git"))
	return err == nil && (st.IsDir() || st.Mode().IsRegular())
}

// scanSort orders repository paths case-insensitively, breaking ties of
// names equal but for case by the exact bytes, so the result never depends
// on the order the scan happened to find them in.
func scanSort(paths []string) {
	sort.Slice(paths, func(i, j int) bool {
		li, lj := strings.ToLower(paths[i]), strings.ToLower(paths[j])
		if li != lj {
			return li < lj
		}
		return paths[i] < paths[j]
	})
}

// scanLocal scans this machine. The folder count that bounds the scan is
// the count of folders the scan tried to read, the root included, because
// the remote side cannot tell an unreadable folder apart from an empty
// one and the two sides must agree.
func scanLocal(ctx context.Context, ex *LocalExecutor, maxDepth, maxRepos, maxFolders int) (RepoScan, error) {
	if !filepath.IsAbs(ex.Dir) {
		return RepoScan{}, fmt.Errorf("scan: %q is not an absolute path", ex.Dir)
	}
	root := filepath.Clean(ex.Dir)
	st, err := os.Stat(root)
	if err != nil {
		return RepoScan{}, fmt.Errorf("scan: %w", err)
	}
	if !st.IsDir() {
		return RepoScan{}, fmt.Errorf("scan: %s exists but is not a folder", root)
	}
	if scanHasDotGit(root) {
		return RepoScan{Root: root, Repos: []string{root}}, nil
	}
	s := &scanWalk{maxDepth: maxDepth, maxRepos: maxRepos, maxFolders: maxFolders}
	if err := s.localDir(ctx, root, 0); err != nil {
		return RepoScan{}, err
	}
	scanSort(s.repos)
	return RepoScan{Root: root, Repos: s.repos, Truncated: s.stop}, nil
}

// scanWalk carries the limits and the running totals of one scan. stop is
// set the moment a limit is reached, ending the walk with Truncated.
type scanWalk struct {
	maxDepth   int
	maxRepos   int
	maxFolders int
	folders    int
	repos      []string
	stop       bool
}

// limited notes one more folder read and reports whether the scan must
// stop: the limit is reached the moment the count meets it, even when the
// entries of exactly that last folder would have finished the scan anyway
// — a scan at its limit cannot know nothing more follows.
func (s *scanWalk) limited() bool {
	s.folders++
	if s.folders >= s.maxFolders {
		s.stop = true
		return true
	}
	return false
}

func (s *scanWalk) addRepo(path string) {
	s.repos = append(s.repos, path)
	if len(s.repos) >= s.maxRepos {
		s.stop = true
	}
}

func (s *scanWalk) localDir(ctx context.Context, dir string, depth int) error {
	if s.stop {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.limited() {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		// A folder that cannot be read or entered is skipped, unless it is
		// the starting folder itself, whose failure the caller reports.
		if depth == 0 {
			return fmt.Errorf("scan: %w", err)
		}
		return nil
	}
	for _, entry := range entries {
		if s.stop {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		typ := entry.Type()
		isLink := typ&fs.ModeSymlink != 0
		isDir := typ.IsDir()
		if typ == 0 {
			// The directory entries of some filesystems carry no type;
			// ask for it, as a folder mistaken for a file would hide
			// every repository under it.
			info, statErr := entry.Info()
			if statErr != nil {
				continue
			}
			isLink = info.Mode()&fs.ModeSymlink != 0
			isDir = info.IsDir()
		}
		if !isDir || isLink {
			continue
		}
		child := scanJoin(dir, name)
		if scanHasDotGit(child) {
			s.addRepo(child)
			continue
		}
		if depth+1 < s.maxDepth {
			if err := s.localDir(ctx, child, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// scanSSH scans the server in one connection: the script walks the tree
// on the server, prints every repository path NUL-terminated — names can
// hold newlines, so nothing line-based can carry them — and ends with the
// starting folder's logical path and the truncation flag, each terminated
// the same. The stream is therefore: the repository paths in scan order,
// then the root, then "1" when a limit ended the scan or "0" when it
// finished. A path is absolute and the flag is one digit, so the fields
// cannot be mistaken for one another.
func scanSSH(ctx context.Context, ex *SSHExecutor, maxDepth, maxRepos, maxFolders int) (RepoScan, error) {
	out, err := ex.RunShell(ctx, scanScript(ex.Dir, maxDepth, maxRepos, maxFolders))
	if err != nil {
		if ctx.Err() != nil {
			return RepoScan{}, ctx.Err()
		}
		var ge *Error
		if errors.As(err, &ge) {
			switch ge.ExitCode {
			case scanExitNotExist:
				return RepoScan{}, fmt.Errorf("scan: %s: %w", ex.Dir, fs.ErrNotExist)
			case scanExitPermission:
				return RepoScan{}, fmt.Errorf("scan: %s: %w", ex.Dir, fs.ErrPermission)
			case scanExitNotFolder:
				return RepoScan{}, fmt.Errorf("scan: %s exists but is not a folder", ex.Dir)
			}
		}
		return RepoScan{}, err
	}
	return scanParse(string(out))
}

func scanParse(out string) (RepoScan, error) {
	fields := strings.Split(out, "\x00")
	if len(fields) < 3 || fields[len(fields)-1] != "" {
		return RepoScan{}, fmt.Errorf("scan: the server answered with a truncated stream")
	}
	flag := fields[len(fields)-2]
	if flag != "0" && flag != "1" {
		return RepoScan{}, fmt.Errorf("scan: the server answered with a bad truncation flag %q", flag)
	}
	root := fields[len(fields)-3]
	if !strings.HasPrefix(root, "/") {
		return RepoScan{}, fmt.Errorf("scan: the server answered with a root that is not absolute: %q", root)
	}
	var repos []string
	for _, p := range fields[:len(fields)-3] {
		if !strings.HasPrefix(p, "/") {
			return RepoScan{}, fmt.Errorf("scan: the server answered with a path that is not absolute: %q", p)
		}
		repos = append(repos, p)
	}
	scanSort(repos)
	return RepoScan{Root: root, Repos: repos, Truncated: flag == "1"}, nil
}

// scanScript is the POSIX sh program the server runs. It uses nothing
// beyond what BusyBox carries: test, cd, printf, globbing and arithmetic.
// The glob never matches names starting with a dot, which is exactly the
// hidden-folder rule; links fail the -d test once -L names them, so they
// are never followed; an unreadable folder globs to nothing and is left
// behind. Entries expand in byte order under LC_ALL=C, matching the
// sorted order os.ReadDir returns on this machine, so both sides meet
// their limits at the same folder.
func scanScript(dir string, maxDepth, maxRepos, maxFolders int) string {
	rp := RemotePath(dir)
	var b strings.Builder
	b.WriteString("LC_ALL=C\nexport LC_ALL\n")
	if !strings.HasPrefix(dir, "/") && dir != "~" && !strings.HasPrefix(dir, "~/") {
		// A relative path means one under the login directory. sshd starts
		// the shell there, but nothing promises it, so the script goes
		// itself: the checks below and the final cd must not depend on
		// wherever the connection happened to start.
		fmt.Fprintf(&b, "cd || { echo 'scan: cannot enter the login directory' >&2; exit %d; }\n", scanExitPermission)
	}
	// The starting folder's own failures are the scan's errors, one exit
	// code each; a folder met deeper down is only skipped.
	fmt.Fprintf(&b, "if [ -e %s ]; then :; else echo 'scan: the folder does not exist' >&2; exit %d; fi\n", rp, scanExitNotExist)
	fmt.Fprintf(&b, "if [ -d %s ]; then :; else echo 'scan: not a folder' >&2; exit %d; fi\n", rp, scanExitNotFolder)
	fmt.Fprintf(&b, "if [ -r %s ] && [ -x %s ]; then :; else echo 'scan: the folder cannot be read' >&2; exit %d; fi\n", rp, rp, scanExitPermission)
	fmt.Fprintf(&b, "cd %s || { echo 'scan: cannot enter the folder' >&2; exit %d; }\n", rp, scanExitPermission)
	b.WriteString("scan_root=$PWD\n")
	fmt.Fprintf(&b, "scan_maxdepth=%s\nscan_maxrepos=%s\nscan_maxfolders=%s\n",
		strconv.Itoa(maxDepth), strconv.Itoa(maxRepos), strconv.Itoa(maxFolders))
	b.WriteString(`scan_count=0
scan_rcount=0
scan_stop=0
scan() {
  if [ "$scan_stop" = 1 ]; then return; fi
  scan_count=$((scan_count + 1))
  if [ "$scan_count" -ge "$scan_maxfolders" ]; then scan_stop=1; return; fi
  for scan_child in "$1"/*; do
    if [ "$scan_stop" = 1 ]; then return; fi
    if [ -d "$scan_child" ] && [ ! -L "$scan_child" ]; then
      if [ -d "$scan_child/.git" ] || [ -f "$scan_child/.git" ]; then
        printf '%s\000' "$scan_child"
        scan_rcount=$((scan_rcount + 1))
        if [ "$scan_rcount" -ge "$scan_maxrepos" ]; then scan_stop=1; return; fi
      elif [ "$(($2 + 1))" -lt "$scan_maxdepth" ]; then
        scan "$scan_child" "$(($2 + 1))"
      fi
    fi
  done
}
`)
	// A starting folder that is itself a repository is the whole result;
	// nothing below it is looked at. The scan runs from inside the folder
	// so that the logical working directory is the root the app shows.
	b.WriteString(`if [ -d .git ] || [ -f .git ]; then
  printf '%s\000' "$scan_root"
else
  scan "$scan_root" 0
fi
printf '%s\000' "$scan_root"
if [ "$scan_stop" = 1 ]; then printf '1\000'; else printf '0\000'; fi
exit 0
`)
	return b.String()
}
