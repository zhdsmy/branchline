package git_test

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Over loopback SSH, CompareSides reads symlink targets (including dangling
// links, links to directories, and paths with spaces and single quotes),
// submodule pins (including spaced paths and deinitialized checkouts), and
// rejects a plain parent directory containing a submodule.
func TestExternalToolFixCompareSidesSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	runExternalToolCompareOverSSH(t, srv)
}

// On the configured Linux SSH environments (including Git 2.25 and BusyBox),
// CompareSides reads symlink targets through readlink -n, compares submodule
// pins across commits, index, and working tree (including spaced paths), and
// rejects a plain parent directory containing a submodule.
func TestConfiguredLinuxExternalToolCompareSides(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	runExternalToolCompareOverSSH(t, srv)
}

func runExternalToolCompareOverSSH(t *testing.T, srv *sshtest.Target) {
	t.Helper()

	t.Run("symlinks and plain file", func(t *testing.T) {
		dir := srv.InitRepo(t, "exttool-sym")
		srv.WriteFile(t, dir, "target.txt", []byte("real content\n"))
		srv.WriteFile(t, dir, "target dir/inside.txt", []byte("inside\n"))
		srv.WriteFile(t, dir, "plain.txt", []byte("one\n"))

		special := "sub dir/it's a link"
		srv.RunShell(t, strings.Join([]string{
			"mkdir -p " + git.ShellQuote(path.Join(dir, "sub dir")),
			"ln -s target.txt " + git.ShellQuote(path.Join(dir, "lnk")),
			"ln -s " + git.ShellQuote("target dir") + " " + git.ShellQuote(path.Join(dir, "dirlink")),
			"ln -s " + git.ShellQuote("target dir/inside.txt") + " " + git.ShellQuote(path.Join(dir, special)),
		}, " && "))
		srv.RunGit(t, dir, "add", ".")
		srv.RunGit(t, dir, "commit", "-q", "-m", "add symlinks")

		// Retarget lnk to a dangling path, retarget special to a quoted target,
		// and edit plain.txt.
		srv.RunShell(t, strings.Join([]string{
			"rm -f " + git.ShellQuote(path.Join(dir, "lnk")) + " " + git.ShellQuote(path.Join(dir, special)),
			"ln -s does-not-exist.txt " + git.ShellQuote(path.Join(dir, "lnk")),
			"ln -s " + git.ShellQuote("missing 'target' dir") + " " + git.ShellQuote(path.Join(dir, special)),
		}, " && "))
		srv.WriteFile(t, dir, "plain.txt", []byte("two\n"))

		r := srv.Repo(t, dir)

		// Dangling symlink on the working-tree side yields its target text.
		local, remote, _, _, err := r.CompareSides("index", "", "lnk")
		if err != nil {
			t.Fatalf("CompareSides dangling symlink: %v", err)
		}
		if string(local) != "target.txt" || string(remote) != "does-not-exist.txt" {
			t.Errorf("dangling symlink = %q vs %q, want %q vs %q", local, remote, "target.txt", "does-not-exist.txt")
		}

		// Symlink pointing at a directory yields the directory name, not an error.
		local, remote, _, _, err = r.CompareSides("index", "", "dirlink")
		if err != nil {
			t.Fatalf("CompareSides dirlink: %v", err)
		}
		if string(local) != "target dir" || string(remote) != "target dir" {
			t.Errorf("dirlink = %q vs %q, want %q", local, remote, "target dir")
		}

		// Symlink whose path has spaces and single quotes works end to end.
		local, remote, _, _, err = r.CompareSides("index", "", special)
		if err != nil {
			t.Fatalf("CompareSides spaced quoted symlink: %v", err)
		}
		if string(local) != "target dir/inside.txt" || string(remote) != "missing 'target' dir" {
			t.Errorf("special symlink = %q vs %q, want %q vs %q", local, remote, "target dir/inside.txt", "missing 'target' dir")
		}

		// Plain file still reads its content unchanged.
		local, remote, _, _, err = r.CompareSides("index", "", "plain.txt")
		if err != nil {
			t.Fatalf("CompareSides plain file: %v", err)
		}
		if string(local) != "one\n" || string(remote) != "two\n" {
			t.Errorf("plain file = %q vs %q, want %q vs %q", local, remote, "one\n", "two\n")
		}
	})

	t.Run("submodule pins and parent dir", func(t *testing.T) {
		sub := srv.InitRepo(t, "exttool-sub")
		srv.WriteFile(t, sub, "x.txt", []byte("x\n"))
		srv.RunGit(t, sub, "add", "x.txt")
		srv.RunGit(t, sub, "commit", "-q", "-m", "sub 1")
		first := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))
		srv.WriteFile(t, sub, "x.txt", []byte("x\ny\n"))
		srv.RunGit(t, sub, "commit", "-q", "-am", "sub 2")
		second := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))

		parent := srv.InitRepo(t, "exttool-parent")
		srv.WriteFile(t, parent, "main.txt", []byte("m\n"))
		srv.RunGit(t, parent, "add", "main.txt")
		srv.RunGit(t, parent, "commit", "-q", "-m", "main")
		subPath := "dir with space/sub mod"
		srv.RunGit(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "--", sub, subPath)
		srv.RunGit(t, path.Join(parent, subPath), "checkout", "-q", first)
		srv.RunGit(t, parent, "add", subPath)
		srv.RunGit(t, parent, "commit", "-q", "-m", "add submodule")

		// Stage a bump to second while leaving the working tree on first.
		srv.RunGit(t, path.Join(parent, subPath), "checkout", "-q", second)
		srv.RunGit(t, parent, "add", subPath)
		srv.RunGit(t, path.Join(parent, subPath), "checkout", "-q", first)

		r := srv.Repo(t, parent)
		wantFirst := "Subproject commit " + first + "\n"
		wantSecond := "Subproject commit " + second + "\n"

		// HEAD (ls-tree -z) vs index (ls-files --stage -z).
		local, remote, _, _, err := r.CompareSides("", "index", subPath)
		if err != nil {
			t.Fatalf("CompareSides staged submodule: %v", err)
		}
		if string(local) != wantFirst || string(remote) != wantSecond {
			t.Errorf("staged submodule = %q vs %q, want %q vs %q", local, remote, wantFirst, wantSecond)
		}

		// Index vs working tree (git submodule status).
		local, remote, _, _, err = r.CompareSides("index", "", subPath)
		if err != nil {
			t.Fatalf("CompareSides worktree submodule: %v", err)
		}
		if string(local) != wantSecond || string(remote) != wantFirst {
			t.Errorf("worktree submodule = %q vs %q, want %q vs %q", local, remote, wantSecond, wantFirst)
		}

		// Regular parent directory containing the submodule must fail, never
		// return the nested submodule's pin.
		if gotL, gotR, _, _, derr := r.CompareSides("index", "", "dir with space"); derr == nil {
			t.Fatalf("CompareSides on regular parent dir succeeded with %q vs %q, want error", gotL, gotR)
		}

		// Deinitialized submodule falls back to the index pin.
		srv.RunGit(t, parent, "-c", "protocol.file.allow=always", "submodule", "deinit", "-q", "-f", subPath)
		_, remote, _, _, err = r.CompareSides("index", "", subPath)
		if err != nil {
			t.Fatalf("CompareSides deinitialized submodule: %v", err)
		}
		if string(remote) != wantSecond {
			t.Errorf("deinitialized submodule = %q, want %q", remote, wantSecond)
		}
	})
}
