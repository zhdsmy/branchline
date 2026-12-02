package git_test

import (
	"context"
	"errors"
	"io/fs"
	"sort"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxFindRepositories scans a tree on the configured Linux
// host — dash and BusyBox Alpine among them — and must get the same answer
// the local scan gives: repositories down to depth four (including .git
// files and symlinks, excluding broken .git links), glob metacharacters in
// intermediate folder names, sibling traversal after deep recursion, nesting,
// hidden folders, symbolic links, exact limit boundaries, and root errors.
// The .git entries are plain filesystem shapes, as the scan never runs git.
func TestConfiguredLinuxFindRepositories(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	root := srv.TempDir(t, "scan")

	repos := []string{
		"a-before",
		"alpha",
		"nested",
		"nested/inner",
		"d1/repo-d2",
		"d1/d2/repo-d3",
		"d1/d2/d3/repo-d4",
		"d1/d2/d3/d4/repo-d5",
		"d1/z-after-deep",
		".hidden/repo-hidden",
		"space dir",
		"it's",
		"new\nline",
		"café",
		"-leading",
		"dir[a]/repo",
		"dira/other",
		"dir*b/repo",
		"dirXb/other",
		"dir?c/repo",
		"dir1/other",
		`dir\d/repo`,
		"z-after",
	}
	var build strings.Builder
	for _, rel := range repos {
		build.WriteString("mkdir -p " + git.ShellQuote(root+"/"+rel+"/.git") + "\n")
	}
	// Worktree-style .git regular file, symlink .git to dir/file, and broken .git link.
	build.WriteString("mkdir -p " + git.ShellQuote(root+"/worktree-file") + " && printf 'gitdir: /elsewhere\\n' > " + git.ShellQuote(root+"/worktree-file/.git") + "\n")
	build.WriteString("mkdir -p " + git.ShellQuote(root+"/gitlink-dir") + " && ln -s ../alpha/.git " + git.ShellQuote(root+"/gitlink-dir/.git") + "\n")
	build.WriteString("mkdir -p " + git.ShellQuote(root+"/gitlink-file") + " && ln -s ../worktree-file/.git " + git.ShellQuote(root+"/gitlink-file/.git") + "\n")
	build.WriteString("mkdir -p " + git.ShellQuote(root+"/broken-gitlink") + " && ln -s ../missing-target " + git.ShellQuote(root+"/broken-gitlink/.git") + "\n")
	// Links to a repository and to a folder holding repositories: neither
	// is followed, so they must not double the finds.
	build.WriteString("ln -s alpha " + git.ShellQuote(root+"/linkrepo") + "\n")
	build.WriteString("ln -s d1 " + git.ShellQuote(root+"/linkd1") + "\n")
	build.WriteString("printf x > " + git.ShellQuote(root+"/plain-file") + "\n")
	srv.RunShell(t, build.String())

	isRoot := strings.TrimSpace(srv.RunShell(t, "id -u")) == "0"
	if !isRoot {
		var permBuild strings.Builder
		for _, sub := range []struct {
			name string
			mode string
		}{
			{"sub-locked", "000"},
			{"sub-ronly", "444"},
			{"sub-xonly", "111"},
		} {
			p := root + "/" + sub.name
			permBuild.WriteString("mkdir -p " + git.ShellQuote(p+"/repo-inside/.git") + "\n")
			permBuild.WriteString("chmod " + sub.mode + " " + git.ShellQuote(p) + "\n")
			cleanupPath := p
			t.Cleanup(func() {
				srv.RunShell(t, "chmod 755 "+git.ShellQuote(cleanupPath))
			})
		}
		srv.RunShell(t, permBuild.String())
	} else {
		t.Log("the login is root: permission-denied subfolder/root assertions are not enforced by Linux")
	}

	var want []string
	for _, rel := range []string{
		"a-before",
		"alpha",
		"nested",
		"d1/repo-d2",
		"d1/d2/repo-d3",
		"d1/d2/d3/repo-d4",
		"d1/z-after-deep",
		"space dir",
		"it's",
		"new\nline",
		"café",
		"-leading",
		"dir[a]/repo",
		"dira/other",
		"dir*b/repo",
		"dirXb/other",
		"dir?c/repo",
		"dir1/other",
		`dir\d/repo`,
		"worktree-file",
		"gitlink-dir",
		"gitlink-file",
		"z-after",
	} {
		want = append(want, root+"/"+rel)
	}
	sort.Slice(want, func(i, j int) bool {
		li, lj := strings.ToLower(want[i]), strings.ToLower(want[j])
		if li != lj {
			return li < lj
		}
		return want[i] < want[j]
	})

	ctx := context.Background()
	ex := srv.Executor(t, root)
	got, err := git.FindRepositories(ctx, ex, git.RepoScanOptions{})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	if got.Root != root {
		t.Fatalf("root %q, want %q", got.Root, root)
	}
	if len(got.Repos) != len(want) {
		t.Fatalf("repos\n got %q\nwant %q", got.Repos, want)
	}
	for i := range want {
		if got.Repos[i] != want[i] {
			t.Fatalf("repos\n got %q\nwant %q", got.Repos, want)
		}
	}
	if got.Truncated {
		t.Fatalf("scan truncated: %q", got.Repos)
	}

	// Exact MaxRepos boundary must not mark Truncated; smaller limits must.
	exact, err := git.FindRepositories(ctx, ex, git.RepoScanOptions{MaxRepos: len(want)})
	if err != nil {
		t.Fatalf("exact repo limit scan: %v", err)
	}
	if len(exact.Repos) != len(want) || exact.Truncated {
		t.Fatalf("exact repo limit scan: len=%d truncated=%v", len(exact.Repos), exact.Truncated)
	}

	cutRepos, err := git.FindRepositories(ctx, ex, git.RepoScanOptions{MaxRepos: 3})
	if err != nil {
		t.Fatalf("repo limit scan: %v", err)
	}
	if len(cutRepos.Repos) != 3 || !cutRepos.Truncated {
		t.Fatalf("repo limit scan: len=%d truncated=%v", len(cutRepos.Repos), cutRepos.Truncated)
	}

	cutFolders, err := git.FindRepositories(ctx, ex, git.RepoScanOptions{MaxFolders: 2})
	if err != nil {
		t.Fatalf("folder limit scan: %v", err)
	}
	if !cutFolders.Truncated || len(cutFolders.Repos) >= len(want) {
		t.Fatalf("folder limit scan: len=%d truncated=%v", len(cutFolders.Repos), cutFolders.Truncated)
	}

	// The depth-five repository is really there, only out of reach.
	if out := srv.RunShell(t, "if [ -d "+git.ShellQuote(root+"/d1/d2/d3/d4/repo-d5/.git")+" ]; then echo yes; fi"); strings.TrimSpace(out) != "yes" {
		t.Fatal("the depth-5 repository of the fixture is missing")
	}

	if _, err := git.FindRepositories(ctx, srv.Executor(t, root+"/no-such-folder"), git.RepoScanOptions{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing root: %v, want fs.ErrNotExist", err)
	}
	if _, err := git.FindRepositories(ctx, srv.Executor(t, root+"/plain-file"), git.RepoScanOptions{}); !errors.Is(err, git.ErrNotAFolder) {
		t.Fatalf("file root: %v, want git.ErrNotAFolder", err)
	}
	if !isRoot {
		for _, rel := range []string{"sub-locked", "sub-ronly", "sub-xonly"} {
			if _, err := git.FindRepositories(ctx, srv.Executor(t, root+"/"+rel), git.RepoScanOptions{}); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("%s root: %v, want fs.ErrPermission", rel, err)
			}
		}
	}

	// A starting folder reached through a symbolic link scans through it:
	// the rows come back along the link, and the real root is the physical
	// path the server resolves, the spelling git rev-parse answers with.
	t.Run("symlink root", func(t *testing.T) {
		target := srv.TempDir(t, "scanlinkreal")
		srv.RunShell(t, "mkdir -p "+git.ShellQuote(target+"/linkalpha/.git")+" "+git.ShellQuote(target+"/linksub/linkbeta/.git"))
		link := root + "-scanlink"
		srv.RunShell(t, "ln -s "+git.ShellQuote(target)+" "+git.ShellQuote(link))
		t.Cleanup(func() {
			srv.RunShell(t, "rm -f -- "+git.ShellQuote(link))
		})
		wantReal := strings.TrimSpace(srv.RunShell(t, "cd "+git.ShellQuote(target)+" && pwd -P"))

		got, err := git.FindRepositories(ctx, srv.Executor(t, link), git.RepoScanOptions{})
		if err != nil {
			t.Fatalf("scan through the link: %v", err)
		}
		if got.Root != link {
			t.Fatalf("root %q, want the logical %q", got.Root, link)
		}
		if got.RealRoot != wantReal {
			t.Fatalf("real root %q, want %q", got.RealRoot, wantReal)
		}
		wantRepos := []string{link + "/linkalpha", link + "/linksub/linkbeta"}
		if len(got.Repos) != len(wantRepos) {
			t.Fatalf("repos\n got %q\nwant %q", got.Repos, wantRepos)
		}
		for i := range wantRepos {
			if got.Repos[i] != wantRepos[i] {
				t.Fatalf("repos\n got %q\nwant %q", got.Repos, wantRepos)
			}
		}
	})
}
