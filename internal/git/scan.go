package git

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
//
// RealRoot is Root with every symbolic link resolved — the physical path
// of the starting folder, in the spelling a repository check such as
// git rev-parse answers with. The scan itself never follows links below
// Root, so the real path of one row is RealRoot joined with the row's
// part below Root. RealRoot is empty when the resolution failed, and
// callers then have only the logical spelling to compare.
type RepoScan struct {
	Root      string
	RealRoot  string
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

// scanLocal scans this machine. A folder counts toward MaxFolders only
// when it is readable and searchable (entered to read its entries), so
// unreadable subfolders are skipped without consuming the folder budget or
// marking the scan truncated, matching the remote script. The real root is
// the starting folder with every symbolic link resolved; when the
// resolution itself fails the scan reports no real root rather than
// refusing to run.
func scanLocal(ctx context.Context, ex *LocalExecutor, maxDepth, maxRepos, maxFolders int) (RepoScan, error) {
	root, err := validateLocalFolder(ctx, ex.Dir)
	if err != nil {
		return RepoScan{}, fmt.Errorf("scan: %w", err)
	}
	realRoot, rerr := filepath.EvalSymlinks(root)
	if rerr != nil {
		realRoot = ""
	}
	if scanHasDotGit(root) {
		return RepoScan{Root: root, RealRoot: realRoot, Repos: []string{root}}, nil
	}
	s := &scanWalk{maxDepth: maxDepth, maxRepos: maxRepos, maxFolders: maxFolders}
	if err := s.localDir(ctx, root, 0); err != nil {
		return RepoScan{}, err
	}
	scanSort(s.repos)
	return RepoScan{Root: root, RealRoot: realRoot, Repos: s.repos, Truncated: s.stop}, nil
}

// scanWalk carries the limits and the running totals of one scan. stop is
// set only when another repository or enterable folder exists beyond a
// limit, so meeting a limit exactly without leaving anything out keeps
// Truncated false.
type scanWalk struct {
	maxDepth   int
	maxRepos   int
	maxFolders int
	folders    int
	repos      []string
	stop       bool
}

func (s *scanWalk) addRepo(path string) {
	if len(s.repos) >= s.maxRepos {
		s.stop = true
		return
	}
	s.repos = append(s.repos, path)
}

func (s *scanWalk) localDir(ctx context.Context, dir string, depth int) error {
	if s.stop {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Check both search (x) and read (r) before consuming the folder budget:
	// an r-- folder lets ReadDir succeed while blocking traversal of its
	// entries, and an --x folder fails Open; either must be skipped without
	// counting toward MaxFolders or recursing into untraversable entries.
	if _, err := os.Stat(scanJoin(dir, ".")); err != nil {
		if depth == 0 {
			return fmt.Errorf("scan: %w", err)
		}
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		if depth == 0 {
			return fmt.Errorf("scan: %w", err)
		}
		return nil
	}
	if s.folders >= s.maxFolders {
		_ = f.Close()
		s.stop = true
		return nil
	}
	s.folders++
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		if depth == 0 {
			return fmt.Errorf("scan: %w", err)
		}
		return nil
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int {
		return strings.Compare(a.Name(), b.Name())
	})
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

// runScanShell runs the remote scan script under /bin/sh with remote
// process-group cancellation so canceling ctx ends the server's walk right
// away instead of leaving it running to MaxFolders.
func runScanShell(ctx context.Context, ex *SSHExecutor, script string) ([]byte, error) {
	if err := ex.Validate(); err != nil {
		return nil, err
	}
	prog := ex.SSH
	if prog == "" {
		prog = sshProgram()
	}
	remote := remoteShellCommand(pgidPrefix + script)
	cmd := exec.CommandContext(ctx, prog, ex.SSHArgs(remote)...)
	cmd.Env = ex.env()
	pw := newPgidWriter()
	cancel := func(c *exec.Cmd) {
		configureShellCancel(c)
		configureSSHCancel(c, ex, pw)
	}
	return ex.runContext(ctx, cmd, nil, []string{"ssh"}, nil, pw, cancel)
}

// scanSSH scans the server in one connection: the shared folder prologue
// prints the status and starting folder's logical path NUL-terminated,
// then the script prints the starting folder's physical path (empty when
// the server could not resolve it), every repository path NUL-terminated —
// names can hold newlines, so nothing line-based can carry them — and ends
// with "1" when a limit ended the scan or "0" when it finished, also
// NUL-terminated.
func scanSSH(ctx context.Context, ex *SSHExecutor, maxDepth, maxRepos, maxFolders int) (RepoScan, error) {
	if err := ctx.Err(); err != nil {
		return RepoScan{}, err
	}
	out, err := runScanShell(ctx, ex, scanScript(ex.Dir, maxDepth, maxRepos, maxFolders))
	if err != nil {
		if ctx.Err() != nil {
			return RepoScan{}, ctx.Err()
		}
		return RepoScan{}, err
	}
	return scanParse(out, ex.Dir)
}

func scanParse(out []byte, dir string) (RepoScan, error) {
	root, rest, err := parseRemoteFolderHeader(out, dir, "repository scan")
	if err != nil {
		return RepoScan{}, fmt.Errorf("scan: %w", err)
	}
	if len(rest) < 2 {
		return RepoScan{}, fmt.Errorf("scan: the server answered with a truncated stream")
	}
	realRoot := string(rest[0])
	if realRoot != "" && !strings.HasPrefix(realRoot, "/") {
		return RepoScan{}, fmt.Errorf("scan: the server answered with a real root that is not absolute: %q", realRoot)
	}
	flag := string(rest[len(rest)-1])
	if flag != "0" && flag != "1" {
		return RepoScan{}, fmt.Errorf("scan: the server answered with a bad truncation flag %q", flag)
	}
	var repos []string
	for _, field := range rest[1 : len(rest)-1] {
		p := string(field)
		if !strings.HasPrefix(p, "/") {
			return RepoScan{}, fmt.Errorf("scan: the server answered with a path that is not absolute: %q", p)
		}
		repos = append(repos, p)
	}
	scanSort(repos)
	return RepoScan{Root: root, RealRoot: realRoot, Repos: repos, Truncated: flag == "1"}, nil
}

// scanScript is the POSIX sh program the server runs. It uses nothing
// beyond what BusyBox carries: test, cd, printf, globbing and arithmetic.
// The script is written on a single line without "!" so that remoteShellCommand
// passes cleanly through non-POSIX login shells such as csh, tcsh and fish
// before exec'ing /bin/sh. The glob never matches names starting with a
// dot, which is exactly the hidden-folder rule; links are rejected by -L
// before -d; unreadable or unsearchable subfolders return before counting
// toward MaxFolders or globbing. Entries expand in byte order under
// LC_ALL=C, matching the sorted order scanLocal walks, so both sides meet
// their limits at the exact same entry. scan_prefix and scan_child are
// never read after the recursive scan call, while $2 is a positional
// parameter local to each invocation.
func scanScript(dir string, maxDepth, maxRepos, maxFolders int) string {
	var b strings.Builder
	b.WriteString("LC_ALL=C; export LC_ALL; ")
	b.WriteString(remoteFolderEnterScript(dir))
	// The physical path of the starting folder heads the scan's own fields:
	// cd -P canonicalizes $PWD in a subshell so a path whose last name is a
	// newline survives (no command substitution to eat it), and a shell too
	// old for cd -P answers with the empty field the parse accepts as
	// unresolved instead of failing the scan.
	b.WriteString("scan_root=$PWD; ")
	b.WriteString("(cd -P . 2>/dev/null && printf '%s\\000' \"$PWD\") || printf '\\000'; ")
	fmt.Fprintf(&b, "scan_maxdepth=%s; scan_maxrepos=%s; scan_maxfolders=%s; ",
		strconv.Itoa(maxDepth), strconv.Itoa(maxRepos), strconv.Itoa(maxFolders))
	b.WriteString("scan_count=0; scan_rcount=0; scan_stop=0; ")
	b.WriteString("scan() { " +
		"if [ \"$scan_stop\" = 1 ]; then return; fi; " +
		"if [ -r \"$1\" ] && [ -x \"$1\" ]; then :; else return; fi; " +
		"if [ \"$scan_count\" -ge \"$scan_maxfolders\" ]; then scan_stop=1; return; fi; " +
		"scan_count=$((scan_count + 1)); " +
		"scan_prefix=$1; if [ \"$scan_prefix\" = / ]; then scan_prefix=\"\"; fi; " +
		"for scan_child in \"$scan_prefix\"/*; do " +
		"if [ \"$scan_stop\" = 1 ]; then return; fi; " +
		"if [ -L \"$scan_child\" ]; then :; " +
		"elif [ -d \"$scan_child\" ]; then " +
		"if [ -d \"$scan_child/.git\" ] || [ -f \"$scan_child/.git\" ]; then " +
		"if [ \"$scan_rcount\" -ge \"$scan_maxrepos\" ]; then scan_stop=1; return; fi; " +
		"printf '%s\\000' \"$scan_child\"; " +
		"scan_rcount=$((scan_rcount + 1)); " +
		"elif [ \"$(($2 + 1))\" -lt \"$scan_maxdepth\" ]; then " +
		"scan \"$scan_child\" \"$(($2 + 1))\"; " +
		"fi; " +
		"fi; " +
		"done; " +
		"}; ")
	// A starting folder that is itself a repository is the whole result;
	// nothing below it is looked at. The scan runs from inside the folder
	// so that the logical working directory is the root the app shows.
	b.WriteString("if [ -d .git ] || [ -f .git ]; then " +
		"printf '%s\\000' \"$scan_root\"; " +
		"else " +
		"scan \"$scan_root\" 0; " +
		"fi; " +
		"if [ \"$scan_stop\" = 1 ]; then printf '1\\000'; else printf '0\\000'; fi; " +
		"exit 0")
	return b.String()
}
