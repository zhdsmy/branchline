package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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
// and no deeper, whatever shape the .git has (including a symbolic link to a
// directory or file, but not a broken link), preserves sibling traversal
// across recursive returns, and never enters a repository, a hidden folder
// or a symbolic link.
func TestFindRepositories(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r a-before",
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
		"r depth1/z-after-deep",
		"r z-after-root",
		"d .hidden",
		"r .hidden/repo-hidden",
		"l link-repo=>repo-deep1",
		"l link-dir=>depth1",
		"d repo-gitlink-dir",
		"l repo-gitlink-dir/.git=>../repo-deep1/.git",
		"d repo-gitlink-file",
		"l repo-gitlink-file/.git=>../repo-worktree/.git",
		"d broken-gitlink",
		"l broken-gitlink/.git=>../missing-target",
	})
	want := repoScanWant(root,
		"a-before",
		"repo-deep1",
		"repo-worktree",
		"repo-nested",
		"depth1/repo-deep2",
		"depth1/depth2/repo-deep3",
		"depth1/depth2/depth3/repo-deep4",
		"depth1/z-after-deep",
		"z-after-root",
		"repo-gitlink-dir",
		"repo-gitlink-file",
	)
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, want, false)
		// Depth 1 checks only the starting folder's own children.
		repoScanCheck(t, r, RepoScanOptions{MaxDepth: 1}, root,
			repoScanWant(root, "a-before", "repo-deep1", "repo-worktree", "repo-nested", "z-after-root", "repo-gitlink-dir", "repo-gitlink-file"), false)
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
// the link, with nothing resolved. RealRoot is the root with every link
// resolved, so a caller can still recognize the repositories when another
// spelling of their paths is the one it knows.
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
	wantReal, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatalf("resolve the real folder: %v", err)
	}
	bothExecutors(t, link, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, link,
			repoScanWant(link, "repo-real", "sub/repo-deep"), false)
		got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{})
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if got.RealRoot != wantReal {
			t.Fatalf("real root %q, want %q (root %q)", got.RealRoot, wantReal, got.Root)
		}
	})
}

// A starting folder that is itself a repository, reached through a
// symbolic link, still answers the scan's real root: the shortcut result
// of one repository does not skip it.
func TestFindRepositoriesSymlinkRootIsRepo(t *testing.T) {
	parent := t.TempDir()
	real := filepath.Join(parent, "realrepo")
	repoScanBuild(t, real, []string{"r ."})
	link := filepath.Join(parent, "linkrepo")
	if err := os.Symlink("realrepo", link); err != nil {
		t.Fatal(err)
	}
	wantReal, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatalf("resolve the real folder: %v", err)
	}
	bothExecutors(t, link, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, link, []string{link}, false)
		got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{})
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if got.RealRoot != wantReal {
			t.Fatalf("real root %q, want %q (root %q)", got.RealRoot, wantReal, got.Root)
		}
	})
}

// The real root of a scan of a plain folder is the folder itself: no link
// on the way means nothing to resolve. A machine whose temporary folder
// itself sits behind a link — this Mac's /tmp among them — resolves to
// what filepath.EvalSymlinks answers on both sides.
func TestFindRepositoriesRealRootWithoutLinks(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo-here"})
	want, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("resolve the root: %v", err)
	}
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{})
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if got.RealRoot != want {
			t.Fatalf("real root %q, want %q", got.RealRoot, want)
		}
	})
}

// Names that quote or break a careless shell — spaces, quotes of both
// kinds, a newline, a leading dash, glob metacharacters in both repository
// names and intermediate parent folders, and non-ASCII — come through the
// scan unchanged.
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
		"dir[a]/repo",
		"dira/other",
		"dir*b/repo",
		"dirXb/other",
		"dir?c/repo",
		"dir1/other",
		`dir\d/repo`,
		"dir[unclosed/repo",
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

// The repository limit stops only when more repositories exist beyond the
// limit: finding exactly MaxRepos repositories with nothing left out keeps
// Truncated false, while finding another sets Truncated true.
func TestFindRepositoriesTruncateRepos(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo1", "r repo2", "r repo3", "r repo4", "r repo5"})
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{MaxRepos: 3}, root,
			repoScanWant(root, "repo1", "repo2", "repo3"), true)
		repoScanCheck(t, r, RepoScanOptions{MaxRepos: 5}, root,
			repoScanWant(root, "repo1", "repo2", "repo3", "repo4", "repo5"), false)
		repoScanCheck(t, r, RepoScanOptions{}, root,
			repoScanWant(root, "repo1", "repo2", "repo3", "repo4", "repo5"), false)
	})

	exact := t.TempDir()
	repoScanBuild(t, exact, []string{"r repo1", "r repo2", "r repo3"})
	bothExecutors(t, exact, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{MaxRepos: 3}, exact,
			repoScanWant(exact, "repo1", "repo2", "repo3"), false)
	})
}

// Local and SSH walk entries in the same byte order (LC_ALL=C) even when the
// remote server's locale collates differently, so hitting MaxRepos picks the
// exact same subset on both sides.
func TestFindRepositoriesLimitOrderParity(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r Z-repo",
		"r a-repo",
		"r B-repo",
		"r m-repo",
		"r é-repo",
	})
	// Byte order is B-repo, Z-repo, a-repo, m-repo, é-repo (whereas
	// en_US.UTF-8 puts a-repo before B-repo).
	want := repoScanWant(root, "B-repo", "Z-repo")
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{MaxRepos: 2}, root, want, true)
	})

	// Simulate a remote server whose login shell starts with en_US.UTF-8
	// (SSHExecutor.env sets LC_ALL=C on the local ssh client, not on a real
	// remote server, so fakeSSH must set the server locale itself).
	bin := filepath.Join(t.TempDir(), "ssh-utf8")
	serverUTF8SSH := strings.Replace(fakeSSH, `exec sh -c "$1"`, `LC_ALL=en_US.UTF-8; export LC_ALL; exec sh -c "$1"`, 1)
	if err := os.WriteFile(bin, []byte(serverUTF8SSH), 0o755); err != nil {
		t.Fatal(err)
	}
	ex := &SSHExecutor{Host: "devbox", Dir: root, SSH: bin, NoMultiplex: true}
	repoScanCheck(t, New(ex), RepoScanOptions{MaxRepos: 2}, root, want, true)
}

// The folder limit bounds how many enterable folders are read and marks
// Truncated only when another enterable folder remains beyond the limit.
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
		// MaxFolders 1 reads root; plain1 sorts before repo-top and hits the limit.
		repoScanCheck(t, r, RepoScanOptions{MaxFolders: 1}, root, nil, true)
		// MaxFolders 2 reads root and plain1; plain2 hits the limit.
		repoScanCheck(t, r, RepoScanOptions{MaxFolders: 2}, root,
			repoScanWant(root, "plain1/repo-a"), true)
		// MaxFolders 3 reads root, plain1 and plain2 — all three folders, nothing cut.
		repoScanCheck(t, r, RepoScanOptions{MaxFolders: 3}, root,
			repoScanWant(root, "repo-top", "plain1/repo-a", "plain2/repo-b"), false)
		// MaxDepth 1 never enters plain1 or plain2, so MaxFolders 1 finishes cleanly.
		repoScanCheck(t, r, RepoScanOptions{MaxDepth: 1, MaxFolders: 1}, root,
			repoScanWant(root, "repo-top"), false)
		repoScanCheck(t, r, RepoScanOptions{}, root,
			repoScanWant(root, "repo-top", "plain1/repo-a", "plain2/repo-b"), false)
	})
}

// Subfolders lacking read or search permission (000, r--, --x) are skipped
// without error, without counting toward MaxFolders, and without truncating,
// matching on both sides; an --x folder that itself holds .git is detected
// the same way on both sides.
func TestFindRepositoriesUnreadableSubfolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads whatever the permissions say")
	}
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"d locked",
		"r locked/repo-inside",
		"d ronly",
		"r ronly/repo-inside",
		"d ronly/sub1",
		"d ronly/sub2",
		"d xonly",
		"r xonly/repo-inside",
		"r xonly/*",
		"r xonly-repo",
		"d readable",
		"r readable/repo-ok",
		"r visible-repo",
	})
	modes := map[string]os.FileMode{
		"locked":     0o000,
		"ronly":      0o444,
		"xonly":      0o111,
		"xonly-repo": 0o111,
	}
	for rel, mode := range modes {
		p := filepath.Join(root, rel)
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		pathToFix := p
		t.Cleanup(func() {
			if err := os.Chmod(pathToFix, 0o755); err != nil {
				t.Errorf("restore %s permissions: %v", pathToFix, err)
			}
		})
	}
	want := repoScanWant(root, "visible-repo", "readable/repo-ok", "xonly-repo")
	bothExecutors(t, root, func(t *testing.T, r *Repo) {
		repoScanCheck(t, r, RepoScanOptions{}, root, want, false)
		// Only root and readable are enterable; skipped permission-denied
		// folders must not consume MaxFolders or set Truncated.
		repoScanCheck(t, r, RepoScanOptions{MaxFolders: 2}, root, want, false)
	})
}

// The starting folder's own failures are the scan's errors: one that is
// absent is fs.ErrNotExist, one that is a plain file is ErrNotAFolder, and
// one missing read or search permission (000, r-- empty/non-empty/repo,
// --x plain/repo) is fs.ErrPermission on both sides, while r-x scans fine.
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
			if !errors.Is(err, ErrNotAFolder) {
				t.Fatalf("file root: %v, want ErrNotAFolder", err)
			}
			if !strings.Contains(err.Error(), plain) && !strings.Contains(err.Error(), filepath.Clean(plain)) {
				t.Fatalf("file root error names no path: %v", err)
			}
		})
	}

	t.Run("permissions", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads whatever the permissions say")
		}
		cases := []struct {
			name    string
			entries []string
			mode    os.FileMode
			wantErr bool
		}{
			{"000", []string{"r repo-inside"}, 0o000, true},
			{"r-- non-empty", []string{"r repo-inside"}, 0o444, true},
			{"r-- empty", nil, 0o444, true},
			{"r-- repo", []string{"r ."}, 0o444, true},
			{"--x plain", []string{"r repo-inside"}, 0o111, true},
			{"--x repo", []string{"r ."}, 0o111, true},
			{"r-x ok", []string{"r repo-inside"}, 0o555, false},
		}
		for _, tc := range cases {
			dir := filepath.Join(root, "perm-"+strings.ReplaceAll(tc.name, " ", "-"))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			repoScanBuild(t, dir, tc.entries)
			if err := os.Chmod(dir, tc.mode); err != nil {
				t.Fatal(err)
			}
			dirToFix := dir
			t.Cleanup(func() {
				if err := os.Chmod(dirToFix, 0o755); err != nil {
					t.Errorf("restore %s permissions: %v", dirToFix, err)
				}
			})
			for _, ex := range []Executor{&LocalExecutor{Dir: dir}, repoScanFakeSSH(t, dir)} {
				got, err := FindRepositories(context.Background(), ex, RepoScanOptions{})
				if tc.wantErr {
					if !errors.Is(err, fs.ErrPermission) {
						t.Fatalf("%s via %T: %v, want fs.ErrPermission", tc.name, ex, err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s via %T: %v", tc.name, ex, err)
				}
				want := repoScanWant(dir, "repo-inside")
				if !slices.Equal(got.Repos, want) {
					t.Fatalf("%s via %T: repos %q, want %q", tc.name, ex, got.Repos, want)
				}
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
// anything, with the context's error, even when the starting folder itself
// is a repository.
func TestFindRepositoriesCanceled(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{"r repo-here"})
	rootRepo := t.TempDir()
	repoScanBuild(t, rootRepo, []string{"r ."})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, dir := range []string{root, rootRepo} {
		for _, ex := range []Executor{&LocalExecutor{Dir: dir}, repoScanFakeSSH(t, dir)} {
			_, err := FindRepositories(ctx, ex, RepoScanOptions{})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled scan of %s via %T: %v", dir, ex, err)
			}
		}
	}
}

// The remote scan command runs cleanly through every login shell an account
// may use (including non-POSIX shells such as tcsh or fish), naming its
// process group and producing the exact repository list.
func TestFindRepositoriesLoginShells(t *testing.T) {
	root := t.TempDir()
	repoScanBuild(t, root, []string{
		"r alpha",
		"d sub",
		"r sub/beta",
		"l skip=>alpha",
	})
	want := repoScanWant(root, "alpha", "sub/beta")
	remote := remoteShellCommand(pgidPrefix + scanScript(root, scanDefaultDepth, scanDefaultRepos, scanDefaultFolders))
	for _, shell := range loginShells(t) {
		t.Run(filepath.Base(shell), func(t *testing.T) {
			if _, err := os.Stat(shell); err != nil {
				t.Skipf("no %s on this machine", shell)
			}
			env, _ := shellEnv(t)
			cmd := exec.Command(shell, "-c", remote)
			cmd.Env = env
			var out, downstream bytes.Buffer
			cmd.Stdout = &out
			pw := newPgidWriter()
			pw.chain(&downstream)
			cmd.Stderr = pw
			if err := cmd.Run(); err != nil {
				t.Fatalf("%s: %v (stderr %q)", shell, err, downstream.String())
			}
			pw.finish()
			if wantPG := cmd.Process.Pid; pw.pgid() != wantPG {
				t.Fatalf("%s: pgid %d, want %d", shell, pw.pgid(), wantPG)
			}
			if downstream.Len() != 0 {
				t.Fatalf("%s: unexpected stderr %q", shell, downstream.String())
			}
			got, err := scanParse(out.Bytes(), root)
			if err != nil {
				t.Fatalf("%s: scanParse: %v", shell, err)
			}
			if got.Root != root || !slices.Equal(got.Repos, want) || got.Truncated {
				t.Fatalf("%s: got %+v, want root=%q repos=%q truncated=false", shell, got, root, want)
			}
		})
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

	got, err = FindRepositories(context.Background(), r.Exec, RepoScanOptions{MaxRepos: len(want)})
	if err != nil {
		t.Fatalf("exact repo limit scan: %v", err)
	}
	if !slices.Equal(got.Repos, want) || got.Truncated {
		t.Fatalf("exact repo limit scan: %q truncated %v", got.Repos, got.Truncated)
	}

	plainFile := filepath.Join(root, "plain-file")
	if err := os.WriteFile(plainFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FindRepositories(context.Background(), srv.executor(t, filepath.Join(root, "missing")), RepoScanOptions{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("loopback missing root: %v, want fs.ErrNotExist", err)
	}
	if _, err := FindRepositories(context.Background(), srv.executor(t, plainFile), RepoScanOptions{}); !errors.Is(err, ErrNotAFolder) {
		t.Fatalf("loopback file root: %v, want ErrNotAFolder", err)
	}
	if os.Geteuid() != 0 {
		for _, tc := range []struct {
			name string
			mode os.FileMode
		}{
			{"000", 0o000},
			{"r--", 0o444},
			{"--x", 0o111},
		} {
			p := t.TempDir()
			repoScanBuild(t, p, []string{"r repo-inside"})
			if err := os.Chmod(p, tc.mode); err != nil {
				t.Fatal(err)
			}
			dirToFix := p
			t.Cleanup(func() { _ = os.Chmod(dirToFix, 0o755) })
			if _, err := FindRepositories(context.Background(), srv.executor(t, p), RepoScanOptions{}); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("loopback %s root: %v, want fs.ErrPermission", tc.name, err)
			}
		}
	}
}

// Canceling an active remote scan over loopback sshd returns context.Canceled
// promptly and stops the server's shell process group instead of letting it
// continue walking the tree to MaxFolders.
func TestFindRepositoriesLoopbackSSHCancel(t *testing.T) {
	srv := startSSHD(t)
	token := fmt.Sprintf("scancancel%d", time.Now().UnixNano())
	root := filepath.Join(t.TempDir(), token)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		d := filepath.Join(root, fmt.Sprintf("d%03d", i))
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 100; j++ {
			if err := os.Mkdir(filepath.Join(d, fmt.Sprintf("s%02d", j)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	ex := srv.executor(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := FindRepositories(ctx, ex, RepoScanOptions{MaxFolders: 30000})
		done <- err
	}()

	var pg int
	deadline := time.Now().Add(5 * time.Second)
	for pg == 0 {
		for _, e := range psEntries(t) {
			if e[0] == e[1] && strings.HasPrefix(e[2], "/bin/sh -c ") && strings.Contains(e[2], token) {
				if v, err := strconv.Atoi(e[1]); err == nil {
					pg = v
					break
				}
			}
		}
		if pg == 0 {
			if time.Now().After(deadline) {
				t.Fatal("remote scan shell never appeared")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	cancelAt := time.Now()
	cancel()
	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("FindRepositories did not return within five seconds of cancellation")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled loopback scan: %v, want context.Canceled", err)
	}
	waitGroupGone(t, pg, cancelAt.Add(5*time.Second))
}

// Over a real loopback SSH connection the scan of a starting folder
// reached through a symbolic link answers the logical paths along the
// link and the real root the server resolved: the physical working
// directory, the same spelling git rev-parse would give there.
func TestFindRepositoriesSymlinkRootLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	parent := t.TempDir()
	real := filepath.Join(parent, "realdir")
	repoScanBuild(t, real, []string{
		"r alpha",
		"d sub",
		"r sub/beta",
	})
	link := filepath.Join(parent, "linkdir")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	wantReal, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatalf("resolve the real folder: %v", err)
	}

	r := New(srv.executor(t, link))
	repoScanCheck(t, r, RepoScanOptions{}, link,
		repoScanWant(link, "alpha", "sub/beta"), false)
	got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if got.RealRoot != wantReal {
		t.Fatalf("real root %q, want %q (root %q)", got.RealRoot, wantReal, got.Root)
	}
}

// scanParse reads the real root the server's scan prints ahead of the
// repository rows: an empty field means the server could not resolve it,
// and an answer too short to carry the field at all is the truncation the
// parser reports.
func TestScanParseRealRoot(t *testing.T) {
	stream := func(fields ...string) []byte {
		var b bytes.Buffer
		for _, f := range fields {
			b.WriteString(f)
			b.WriteByte(0)
		}
		return b.Bytes()
	}

	got, err := scanParse(stream("OK", "/work", "/private/work", "/work/alpha", "0"), "/work")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.RealRoot != "/private/work" {
		t.Fatalf("real root %q, want /private/work", got.RealRoot)
	}
	if got.Root != "/work" || len(got.Repos) != 1 || got.Repos[0] != "/work/alpha" || got.Truncated {
		t.Fatalf("scan %+v, want root /work with alpha untruncated", got)
	}

	got, err = scanParse(stream("OK", "/work", "", "/work/alpha", "1"), "/work")
	if err != nil {
		t.Fatalf("parse with empty real root: %v", err)
	}
	if got.RealRoot != "" {
		t.Fatalf("real root %q, want empty", got.RealRoot)
	}
	if !got.Truncated {
		t.Fatal("the truncation flag did not survive")
	}

	if _, err := scanParse(stream("OK", "/work", "relative/work", "/work/alpha", "0"), "/work"); err == nil {
		t.Fatal("an answer with a relative real root parsed")
	}
	if _, err := scanParse(stream("OK", "/work", "0"), "/work"); err == nil {
		t.Fatal("an answer without the real root field parsed")
	}
	if _, err := scanParse(stream("OK", "/work"), "/work"); err == nil {
		t.Fatal("an answer cut after the root parsed")
	}
}

// A scan root whose physical target ends with a newline keeps that trailing
// newline in RealRoot on both sides: the remote script prints $PWD after
// cd -P without command substitution, so nothing trims the newline.
func TestFindRepositoriesSymlinkRootTrailingNewline(t *testing.T) {
	parent := t.TempDir()
	real := filepath.Join(parent, "real\n")
	repoScanBuild(t, real, []string{"r alpha"})
	link := filepath.Join(parent, "linkdir")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	wantReal, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatalf("resolve the real folder: %v", err)
	}
	bothExecutors(t, link, func(t *testing.T, r *Repo) {
		got, err := FindRepositories(context.Background(), r.Exec, RepoScanOptions{})
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		if got.RealRoot != wantReal {
			t.Fatalf("real root %q, want %q (root %q)", got.RealRoot, wantReal, got.Root)
		}
		if !slices.Equal(got.Repos, repoScanWant(link, "alpha")) {
			t.Fatalf("repos %q, want %q", got.Repos, repoScanWant(link, "alpha"))
		}
	})
}

// RealRowPath re-roots a logical scan row at RealRoot without
// introducing double slashes at "/", losing spaces or newlines, or
// matching sibling folders that only share a string prefix with root.
func TestRealRowPath(t *testing.T) {
	cases := []struct {
		name     string
		realRoot string
		root     string
		rowPath  string
		want     string
	}{
		{"empty real root", "", "/tmp/link", "/tmp/link/alpha", ""},
		{"same root", "/tmp/real", "/tmp/real", "/tmp/real/alpha", ""},
		{"row is root", "/private/tmp/real", "/tmp/link", "/tmp/link", "/private/tmp/real"},
		{"normal subfolder", "/private/tmp/real", "/tmp/link", "/tmp/link/sub/alpha", "/private/tmp/real/sub/alpha"},
		{"root is slash", "/real", "/", "/alpha", "/real/alpha"},
		{"real root is slash", "/", "/link", "/link/alpha", "/alpha"},
		{"spaces and newline in row", "/private/tmp/real", "/tmp/link", "/tmp/link/sub dir/new\nline", "/private/tmp/real/sub dir/new\nline"},
		{"trailing newline in root", "/private/tmp/real\n", "/tmp/link\n", "/tmp/link\n/alpha", "/private/tmp/real\n/alpha"},
		{"sibling prefix outside root", "/private/tmp/real", "/tmp/link", "/tmp/link2/alpha", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RealRowPath(tc.realRoot, tc.root, tc.rowPath); got != tc.want {
				t.Fatalf("RealRowPath(%q, %q, %q) = %q, want %q", tc.realRoot, tc.root, tc.rowPath, got, tc.want)
			}
		})
	}
}
