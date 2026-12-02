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

	names := []string{"with space", "it's", `say "hi"`, "new\nline", "-leading-dash", "日本語", "ALPHA", "alpha"}
	var build strings.Builder
	for _, name := range names {
		safe := name
		if strings.HasPrefix(safe, "-") {
			safe = "./" + safe
		}
		build.WriteString("mkdir " + git.ShellQuote(safe) + "\n")
	}
	build.WriteString("printf x > plain.txt\n")
	build.WriteString("ln -s 'with space' link-to-dir\n")
	build.WriteString("ln -s plain.txt link-to-file\n")
	build.WriteString("ln -s missing-target dangling\n")
	srv.RunShell(t, "cd "+git.ShellQuote(dir)+" &&\n"+build.String())

	got, err := git.ListFolders(ctx, srv.Executor(t, dir))
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	want := append(append([]string{}, names...), "link-to-dir")
	slices.SortFunc(want, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	if !slices.Equal(got.Folders, want) {
		t.Fatalf("Folders = %q, want %q", got.Folders, want)
	}
	if got.Folders[0] != "ALPHA" || got.Folders[1] != "alpha" {
		t.Fatalf("the case variants are not in exact order: %q", got.Folders)
	}
	if got.Path != dir {
		t.Fatalf("Path %q, want %q", got.Path, dir)
	}

	if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/plain.txt")); !errors.Is(err, git.ErrNotAFolder) {
		t.Fatalf("a file: %v", err)
	}

	if strings.TrimSpace(srv.RunShell(t, "id -u")) == "0" {
		t.Log("the login is root: the permission half is skipped")
	} else {
		srv.RunShell(t, "mkdir "+git.ShellQuote(dir+"/blocked")+"\nchmod 000 "+git.ShellQuote(dir+"/blocked"))
		t.Cleanup(func() {
			srv.RunShell(t, "chmod 755 "+git.ShellQuote(dir+"/blocked"))
		})
		if _, err := git.ListFolders(ctx, srv.Executor(t, dir+"/blocked")); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("unreadable: %v", err)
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
