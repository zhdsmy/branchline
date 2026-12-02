package git_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxListFolders lists folders on the configured Linux host:
// special names and links survive a server whose /bin/sh is BusyBox ash, the
// case variants a case-sensitive file system can hold order deterministically,
// the failures map to the same errors as on this machine, and listing ~
// answers with the login's home. The permission half is skipped when the
// login is root, whose access no mode bits deny.
func TestConfiguredLinuxListFolders(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	dir := srv.TempDir(t, "folders")
	ctx := context.Background()

	names := []string{
		"with space", "it's", `say "hi"`, "new\nline",
		"-leading-dash", "-d", "!", ".hidden", "..two-dots",
		"日本語", "ALPHA", "alpha",
	}
	var build strings.Builder
	for _, name := range names {
		safe := name
		if strings.HasPrefix(safe, "-") {
			safe = "./" + safe
		}
		build.WriteString("mkdir " + git.ShellQuote(safe) + "\n")
	}
	build.WriteString("mkdir 'with space/inside'\n")
	build.WriteString("mkdir empty\n")
	build.WriteString("mkdir " + git.ShellQuote("tail\n") + "\n")
	build.WriteString("mkdir " + git.ShellQuote("tail\n/nested") + "\n")
	build.WriteString("printf x > plain.txt\n")
	build.WriteString("ln -s 'with space' link-to-dir\n")
	build.WriteString("ln -s plain.txt link-to-file\n")
	build.WriteString("ln -s missing-target dangling\n")
	srv.RunShell(t, "cd "+git.ShellQuote(dir)+" &&\n"+build.String())

	got, err := git.ListFolders(ctx, srv.Executor(t, dir))
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	want := append(append([]string{}, names...), "empty", "link-to-dir", "tail\n")
	slices.SortFunc(want, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	if !slices.Equal(got.Folders, want) {
		t.Fatalf("Folders = %q, want %q", got.Folders, want)
	}
	alphaIdx := slices.Index(got.Folders, "ALPHA")
	if alphaIdx < 0 || alphaIdx+1 >= len(got.Folders) || got.Folders[alphaIdx+1] != "alpha" {
		t.Fatalf("the case variants are not in exact order: %q", got.Folders)
	}
	if got.Path != dir {
		t.Fatalf("Path %q, want %q", got.Path, dir)
	}

	empty, err := git.ListFolders(ctx, srv.Executor(t, dir+"/empty"))
	if err != nil {
		t.Fatalf("empty: %v", err)
	}
	if empty.Path != dir+"/empty" || len(empty.Folders) != 0 || empty.Truncated {
		t.Fatalf("empty: %+v", empty)
	}

	linkPath := dir + "/link-to-dir"
	linked, err := git.ListFolders(ctx, srv.Executor(t, linkPath))
	if err != nil {
		t.Fatalf("link-to-dir: %v", err)
	}
	if linked.Path != linkPath || !slices.Equal(linked.Folders, []string{"inside"}) {
		t.Fatalf("link-to-dir: %+v, want Path %q Folders [inside]", linked, linkPath)
	}

	tailNL := dir + "/tail\n"
	nlGot, err := git.ListFolders(ctx, srv.Executor(t, tailNL))
	if err != nil {
		t.Fatalf("trailing newline path: %v", err)
	}
	if nlGot.Path != tailNL || !slices.Equal(nlGot.Folders, []string{"nested"}) {
		t.Fatalf("trailing newline path: %+v, want Path %q Folders [nested]", nlGot, tailNL)
	}

	if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/dangling")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dangling: %v", err)
	}
	if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/plain.txt")); !errors.Is(err, git.ErrNotAFolder) {
		t.Fatalf("a file: %v", err)
	}
	if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/link-to-file")); !errors.Is(err, git.ErrNotAFolder) {
		t.Fatalf("link to file: %v", err)
	}

	if strings.TrimSpace(srv.RunShell(t, "id -u")) == "0" {
		t.Log("the login is root: the permission half is skipped")
	} else {
		permCases := []struct {
			name     string
			mode     string
			hasChild bool
		}{
			{"blocked", "000", false},
			{"r-nonempty", "400", true},
			{"r-empty", "400", false},
			{"x-only", "100", true},
		}
		for _, tc := range permCases {
			p := dir + "/" + tc.name
			cmd := "mkdir " + git.ShellQuote(p) + "\n"
			if tc.hasChild {
				cmd += "mkdir " + git.ShellQuote(p+"/child") + "\n"
			}
			cmd += "chmod " + tc.mode + " " + git.ShellQuote(p)
			srv.RunShell(t, cmd)
			cleanupPath := p
			t.Cleanup(func() {
				srv.RunShell(t, "chmod 755 "+git.ShellQuote(cleanupPath))
			})
			if _, err := git.ListFolders(ctx, srv.Executor(t, p)); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("%s (%s): got %v, want fs.ErrPermission", tc.name, tc.mode, err)
			}
		}
	}

	home, err := git.ListFolders(ctx, srv.Executor(t, "~"))
	if err != nil {
		t.Fatalf("~: %v", err)
	}
	wantHome := strings.TrimSpace(srv.RunShell(t, "cd ~ && pwd"))
	if home.Path != wantHome || !strings.HasPrefix(home.Path, "/") {
		t.Fatalf("~: Path %q, want %q", home.Path, wantHome)
	}
}
