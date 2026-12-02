package git

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repoScanBuild lays out a directory tree from a compact table, one entry
// per line element: "d path" a plain folder, "r path" a repository (a .git
// folder inside, as git init leaves it), "w path" a worktree-shaped
// repository (a .git file), and "l link=>target" a symbolic link whose
// target is written as given. Nothing here runs git: a scan only looks at
// the shape of the tree.
func repoScanBuild(t *testing.T, root string, entries []string) {
	t.Helper()
	for _, e := range entries {
		if len(e) < 2 || e[1] != ' ' {
			t.Fatalf("bad scan table entry %q", e)
		}
		rest := e[2:]
		switch e[0] {
		case 'd':
			if err := os.MkdirAll(filepath.Join(root, rest), 0o755); err != nil {
				t.Fatal(err)
			}
		case 'r':
			if err := os.MkdirAll(filepath.Join(root, rest, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
		case 'w':
			dir := filepath.Join(root, rest)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /elsewhere\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		case 'l':
			link, target, ok := strings.Cut(rest, "=>")
			if !ok {
				t.Fatalf("bad scan table link entry %q", e)
			}
			full := filepath.Join(root, link)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, full); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatalf("bad scan table entry %q", e)
		}
	}
}

// repoScanWant is the sorted list of absolute repository paths the scan of
// root must report for the relative paths in rels.
func repoScanWant(root string, rels ...string) []string {
	var out []string
	for _, rel := range rels {
		out = append(out, root+"/"+rel)
	}
	scanSort(out)
	return out
}

// repoScanFakeSSH reaches dir through the fake ssh that runs the remote
// command on this machine, as bothExecutors does.
func repoScanFakeSSH(t *testing.T, dir string) *SSHExecutor {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(bin, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	return &SSHExecutor{Host: "devbox", Dir: dir, SSH: bin, NoMultiplex: true}
}

// repoScanCheck runs the scan through r's executor and wants exactly the
// root, the ordered repositories and the truncation flag given.
func repoScanCheck(t *testing.T, r *Repo, opts RepoScanOptions, wantRoot string, want []string, truncated bool) {
	t.Helper()
	got, err := FindRepositories(context.Background(), r.Exec, opts)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if got.Root != wantRoot {
		t.Fatalf("root %q, want %q", got.Root, wantRoot)
	}
	if !slices.Equal(got.Repos, want) {
		t.Fatalf("repos\n got %q\nwant %q", got.Repos, want)
	}
	if got.Truncated != truncated {
		t.Fatalf("truncated %v, want %v (repos %q)", got.Truncated, truncated, got.Repos)
	}
}

// A scan finds the repositories at every depth down to the default of four
// and no deeper, whatever shape the .git has, and never enters a
// repository, a hidden folder or a symbolic link.
func TestFindRepositories(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r repo-deep1",
		"w repo-worktree",
		"r repo-nested",
		"r repo-nested/inner",
		"d depth1",
		"r depth1/repo-deep2",
		"d depth1/depth2",
		"r depth1/depth2/repo-deep3",
		"d depth1/depth2/depth3",
		"r depth1/depth2/depth3/repo-deep4",
		"d depth1/depth2/depth3/depth4",
		"r depth1/depth2/depth3/depth4/repo-deep5",
		"d .hidden",
		"r .hidden/repo-hidden",
		"l link-repo=>repo-deep1",
		"l link-dir=>depth1",
	})
	want := repoScanWant(root,
		"repo-deep1",
		"repo-worktree",
		"repo-nested",
		"depth1/repo-deep2",
		"depth1/depth2/repo-deep3",
		"depth1/depth2/depth3/repo-deep4",
	)
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, want, false)
		// Depth 1 checks only the starting folder's own children.
		repoScanCheck(t, r, RepoScanOptions{MaxDepth: 1}, root,
			repoScanWant(root, "repo-deep1", "repo-worktree", "repo-nested"), false)
	})
	if _, err := os.Stat(filepath.Join(root, "depth1/depth2/depth3/depth4/repo-deep5/.git")); err != nil {
		t.Fatal("the depth-5 repository of the fixture is missing")
	}
}

// A starting folder that is itself a repository is the scan's whole
// result: nothing below it is looked at, however many repositories it
// holds.
func TestFindRepositoriesRootIsRepo(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r .",
		"r child-ignored",
		"d sub",
		"r sub/deeper-ignored",
	})
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, []string{root}, false)
	})
}

// Hidden folders are never entered, but a hidden folder the user picked as
// the starting point scans like any other.
func TestFindRepositoriesHiddenRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".config")
	repoScanBuild(t, root, []string{
		"r repo-inside",
		"d sub",
		"r sub/repo-deep",
	})
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root,
			repoScanWant(root, "repo-inside", "sub/repo-deep"), false)
	})
}

// A starting folder reached through a symbolic link scans through it, as
// the user asked for exactly that folder, and the paths come back along
// the link, with nothing resolved.
func TestFindRepositoriesSymlinkRoot(t *testing.T) {
	parent := t.TempDir()
	real := filepath.Join(parent, "realdir")
	repoScanBuild(t, real, []string{
		"r repo-real",
		"d sub",
		"r sub/repo-deep",
	})
	link := filepath.Join(parent, "linkdir")
	if err := os.Symlink("realdir", link); err != nil {
		t.Fatal(err)
	}
	bothExecutors(t, link, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, link,
			repoScanWant(link, "repo-real", "sub/repo-deep"), false)
	})
}

// Names that quote or break a careless shell — spaces, quotes of both
// kinds, a newline, a leading dash, non-ASCII — come through the scan
// unchanged.
func TestFindRepositoriesSpecialNames(t *testing.T) {
	root := t.TempDir()
	names := []string{
		"space name",
		"it's",
		`say "hi"`,
		"new\nline",
		"-leading",
		"café",
		"仓库",
	}
	var entries []string
	for _, n := range names {
		entries = append(entries, "r "+n)
	}
	repoScanBuild(t, root, entries)
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, repoScanWant(root, names...), false)
	})
}

// The result is sorted without regard to case, so the order never depends
// on how the scan happened to walk the tree.
func TestFindRepositoriesSorting(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r zebra", "r Apple", "r banana"})
	want := repoScanWant(root, "zebra", "Apple", "banana")
	if !slices.Equal(want, repoScanWant(root, "Apple", "banana", "zebra")) {
		t.Fatalf("the want helper did not sort: %q", want)
	}
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, want, false)
	})
}

// Names equal but for their case order by the exact bytes, so the sort is
// total and the answer deterministic even where the filesystem allows
// both spellings.
func TestFindRepositoriesSortTies(t *testing.T) {
	paths := []string{"/x/ab", "/x/AB", "/x/aB", "/x/aa"}
	scanSort(paths)
	if !slices.Equal(paths, []string{"/x/aa", "/x/AB", "/x/aB", "/x/ab"}) {
		t.Fatalf("sort %q", paths)
	}
}

// The repository limit ends the scan where it is met and reports exactly
// that many, marked truncated.
func TestFindRepositoriesTruncateRepos(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo1", "r repo2", "r repo3", "r repo4", "r repo5"})
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{MaxRepos: 3}, root,
			repoScanWant(root, "repo1", "repo2", "repo3"), true)
		got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{})
		if err != nil || len(got.Repos) != 5 || got.Truncated {
			t.Fatalf("unlimited scan: %q truncated %v, %v", got.Repos, got.Truncated, err)
		}
	})
}

// The folder limit ends the scan where it is met: the root and plain1 are
// the two folders read here, so the repository inside plain1 is the only
// find, and the scan is marked truncated even though the repository at the
// top level was never even checked.
func TestFindRepositoriesTruncateFolders(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r repo-top",
		"d plain1",
		"r plain1/repo-a",
		"d plain2",
		"r plain2/repo-b",
	})
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{MaxFolders: 3}, root,
			repoScanWant(root, "plain1/repo-a"), true)
		repoScanCheck(t, r, RepoScanOptions{}, root,
			repoScanWant(root, "repo-top", "plain1/repo-a", "plain2/repo-b"), false)
	})
}

// A subfolder that cannot be read is skipped without error and without
// truncating: the scan reports the rest of the tree.
func TestFindRepositoriesUnreadableSubfolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads whatever the permissions say")
	}
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"d locked",
		"r locked/repo-inside",
		"r visible-repo",
	})
	if err := os.Chmod(filepath.Join(root, "locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(filepath.Join(root, "locked"), 0o755); err != nil {
			t.Errorf("restore locked folder permissions: %v", err)
		}
	})
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, repoScanWant(root, "visible-repo"), false)
	})
}

// The starting folder's own failures are the scan's errors: one that is
// absent is fs.ErrNotExist, one that cannot be entered is fs.ErrPermission,
// and one that is a plain file is neither, its message naming the path.
func TestFindRepositoriesRootErrors(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo-here"})
	plain := filepath.Join(root, "plain-file")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, ex := range []struct {
		name string
		make func(dir string) Executor
	}{
		{"local", func(dir string) Executor { return &LocalExecutor{Dir: dir} }},
		{"ssh", func(dir string) Executor { return repoScanFakeSSH(t, dir) }},
	} {
		t.Run(ex.name, func(t *testing.T) {
			missing := filepath.Join(root, "no-such-folder")
			_, err := FindRepositories(context.Background(), ex.make(missing), RepoScanOptions{})
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("missing root: %v, want fs.ErrNotExist", err)
			}
			_, err = FindRepositories(context.Background(), ex.make(plain), RepoScanOptions{})
			if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				t.Fatalf("file root: %v, want a plain error", err)
			}
			if !strings.Contains(err.Error(), plain) && !strings.Contains(err.Error(), filepath.Clean(plain)) {
				t.Fatalf("file root error names no path: %v", err)
			}
		})
	}

	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads whatever the permissions say")
		}
		locked := filepath.Join(root, "locked-root")
		repoScanBuild(t, locked, []string{"r repo-inside"})
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(locked, 0o755); err != nil {
				t.Errorf("restore locked root permissions: %v", err)
			}
		})
		for _, ex := range []Executor{&LocalExecutor{Dir: locked}, repoScanFakeSSH(t, locked)} {
			_, err := FindRepositories(context.Background(), ex, RepoScanOptions{})
			if !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("unreadable root via %T: %v, want fs.ErrPermission", ex, err)
			}
		}
	})
}

// On this machine the scan needs an absolute path; a relative one, or one
// for the shell to expand, is an error rather than a scan of wherever the
// process happens to sit. A negative limit is an error on either side.
func TestFindRepositoriesBadInput(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo-here"})
	for _, dir := range []string{"relative/path", "~/somewhere"} {
		if _, err := FindRepositories(context.Background(), &LocalExecutor{Dir: dir}, RepoScanOptions{}); err == nil {
			t.Fatalf("local scan of %q ran", dir)
		}
	}
	for _, opts := range []RepoScanOptions{
		{MaxDepth: -1},
		{MaxRepos: -1},
		{MaxFolders: -1},
	} {
		if _, err := FindRepositories(context.Background(), &LocalExecutor{Dir: root}, opts); err == nil {
			t.Fatalf("negative options %+v scanned", opts)
		}
		if _, err := FindRepositories(context.Background(), repoScanFakeSSH(t, root), opts); err == nil {
			t.Fatalf("negative options %+v scanned over ssh", opts)
		}
	}
}

// scanUnsupportedExecutor is an Executor of neither known kind.
type scanUnsupportedExecutor struct{}

func (scanUnsupportedExecutor) Run(context.Context, []byte, ...string) ([]byte, error) {
	return nil, errors.New("unsupported")
}
func (scanUnsupportedExecutor) Describe() string { return "unsupported" }

// An executor the scan does not know gets an error, never a panic.
func TestFindRepositoriesUnknownExecutor(t *testing.T) {
	if _, err := FindRepositories(context.Background(), scanUnsupportedExecutor{}, RepoScanOptions{}); err == nil {
		t.Fatal("an unknown executor scanned")
	}
}

// A scan asked for with an already-canceled context stops before reporting
// anything, with the context's error.
func TestFindRepositoriesCanceled(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo-here"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ex := range []Executor{&LocalExecutor{Dir: root}, repoScanFakeSSH(t, root)} {
		_, err := FindRepositories(ctx, ex, RepoScanOptions{})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled scan via %T: %v", ex, err)
		}
	}
}

// The server's folder may be named with ~ or relative to the login
// directory; the answer comes back as the absolute logical path. The fake
// ssh runs the script on this machine, where the test's HOME stands in for
// the login directory.
func TestFindRepositoriesTildeSSH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	scanRoot := filepath.Join(home, "scanroot")
	repoScanBuild(t, scanRoot, []string{"r repo-here", "d sub", "r sub/repo-deep"})
	want := repoScanWant(scanRoot, "repo-here", "sub/repo-deep")
	for dir, wantRoot := range map[string]string{"~/scanroot": scanRoot, "scanroot": scanRoot, "~": home} {
		ex := repoScanFakeSSH(t, dir)
		got, err := FindRepositories(context.Background(), ex, RepoScanOptions{})
		if err != nil {
			t.Fatalf("scan of %q: %v", dir, err)
		}
		if got.Root != wantRoot {
			t.Fatalf("scan of %q: root %q, want %q", dir, got.Root, wantRoot)
		}
		if !slices.Equal(got.Repos, want) {
			t.Fatalf("scan of %q: repos %q, want %q", dir, got.Repos, want)
		}
	}
}

// Over a real loopback SSH connection the scan walks the server's tree
// exactly as locally: depths, nesting, hidden folders, links and the
// difficult names all agree, and both limits hold on the server.
func TestFindRepositoriesLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r alpha",
		"w worktree-file",
		"r repo-nested",
		"r repo-nested/inner",
		"d d1",
		"r d1/repo-d2",
		"d d1/d2",
		"r d1/d2/repo-d3",
		"d d1/d2/d3",
		"r d1/d2/d3/repo-d4",
		"d d1/d2/d3/d4",
		"r d1/d2/d3/d4/repo-d5",
		"d .hidden",
		"r .hidden/repo-hidden",
		"l link-repo=>alpha",
		"l link-d1=>d1",
		"r space dir",
		"r it's quoted",
		"r new\nline",
		"r caféré",
	})
	want := repoScanWant(root,
		"alpha",
		"worktree-file",
		"repo-nested",
		"d1/repo-d2",
		"d1/d2/repo-d3",
		"d1/d2/d3/repo-d4",
		"space dir",
		"it's quoted",
		"new\nline",
		"caféré",
	)

	r := New(srv.executor(t, root))
	repoScanCheck(t, r, RepoScanOptions{}, root, want, false)

	got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{MaxRepos: 3})
	if err != nil {
		t.Fatalf("repo limit scan: %v", err)
	}
	if len(got.Repos) != 3 || !got.Truncated {
		t.Fatalf("repo limit scan: %q truncated %v", got.Repos, got.Truncated)
	}
	for _, p := range got.Repos {
		if !slices.Contains(want, p) {
			t.Fatalf("repo limit scan returned %q outside the full set", p)
		}
	}

	got, err = FindRepositories(context.Background(), r.Exec, RepoScanOptions{MaxFolders: 2})
	if err != nil {
		t.Fatalf("folder limit scan: %v", err)
	}
	if !got.Truncated {
		t.Fatalf("folder limit scan did not truncate: %q", got.Repos)
	}
	if len(got.Repos) >= len(want) {
		t.Fatalf("folder limit scan found everything anyway: %q", got.Repos)
	}
}
