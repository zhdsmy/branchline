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
// host — BusyBox Alpine among them — and must get the same answer the
// local scan gives: repositories down to depth four, however their names
// quote, with nesting, hidden folders and symbolic links left out, and the
// depth-five repository never reached. The .git folders are plain mkdir
// shapes, as the scan looks at the tree and never runs git.
func TestConfiguredLinuxFindRepositories(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	root := srv.TempDir(t, "scan")

	repos := []string{
		"alpha",
		"nested",
		"nested/inner",
		"d1/repo-d2",
		"d1/d2/repo-d3",
		"d1/d2/d3/repo-d4",
		"d1/d2/d3/d4/repo-d5",
		".hidden/repo-hidden",
		"space dir",
		"it's",
		"new\nline",
		"café",
		"-leading",
	}
	var build strings.Builder
	for _, rel := range repos {
		build.WriteString("mkdir -p " + git.ShellQuote(root+"/"+rel+"/.git") + "\n")
	}
	// Links to a repository and to a folder holding repositories: neither
	// is followed, so they must not double the finds.
	build.WriteString("ln -s alpha " + git.ShellQuote(root+"/linkrepo") + "\n")
	build.WriteString("ln -s d1 " + git.ShellQuote(root+"/linkd1") + "\n")
	srv.RunShell(t, build.String())

	var want []string
	for _, rel := range []string{
		"alpha",
		"nested",
		"d1/repo-d2",
		"d1/d2/repo-d3",
		"d1/d2/d3/repo-d4",
		"space dir",
		"it's",
		"new\nline",
		"café",
		"-leading",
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

	got, err := git.FindRepositories(context.Background(), srv.Executor(t, root), git.RepoScanOptions{})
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

	// The depth-five repository is really there, only out of reach.
	if out := srv.RunShell(t, "if [ -d "+git.ShellQuote(root+"/d1/d2/d3/d4/repo-d5/.git")+" ]; then echo yes; fi"); strings.TrimSpace(out) != "yes" {
		t.Fatal("the depth-5 repository of the fixture is missing")
	}

	_, err = git.FindRepositories(context.Background(), srv.Executor(t, root+"/no-such-folder"), git.RepoScanOptions{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing root: %v, want fs.ErrNotExist", err)
	}
}
