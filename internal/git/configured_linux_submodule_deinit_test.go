package git_test

// Submodule Sync and Deinit on a configured Linux SSH server: Sync copies
// the .gitmodules URL into the server clone's configuration and the
// submodule's own remote, a clean deinit empties the working tree and
// unregisters the submodule while .git/modules stays, and a dirty
// submodule refuses without force and keeps every byte. The test skips
// without the container; the reviewer runs it there.

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

func TestConfiguredLinuxSubmoduleDeinit(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)

	src := srv.InitRepo(t, "subdeinit-src")
	srv.WriteFile(t, src, "lib.txt", []byte("lib one\n"))
	srv.RunGit(t, src, "add", "lib.txt")
	srv.RunGit(t, src, "commit", "-q", "-m", "lib one")

	super := srv.InitRepo(t, "subdeinit-super")
	srv.RunGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
	srv.RunGit(t, super, "commit", "-q", "-m", "add lib")
	lib := path.Join(super, "lib")
	r := srv.Repo(t, super)

	// Sync: the .gitmodules URL changes, and both the superproject's
	// configuration and the submodule's own remote pick the new one up.
	moved := srv.InitRepo(t, "subdeinit-moved")
	srv.RunGit(t, super, "config", "--file", ".gitmodules", "submodule.lib.url", moved)
	if err := r.SubmoduleSync("lib"); err != nil {
		t.Fatalf("SubmoduleSync: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, super, "config", "--get", "submodule.lib.url")); got != moved {
		t.Fatalf("submodule.lib.url after sync = %q, want %q", got, moved)
	}
	if got := strings.TrimSpace(srv.RunGit(t, lib, "config", "--get", "remote.origin.url")); got != moved {
		t.Fatalf("remote.origin.url after sync = %q, want %q", got, moved)
	}

	// Commit the .gitmodules update so the deinit checks below exercise the
	// submodule's own working tree rather than an unstaged .gitmodules edit.
	srv.RunGit(t, super, "add", ".gitmodules")
	srv.RunGit(t, super, "commit", "-q", "-m", "record moved submodule url")

	// A dirty submodule refuses without force and keeps the changed bytes.
	srv.WriteFile(t, lib, "lib.txt", []byte("changed on linux\n"))
	err := r.SubmoduleDeinit("lib", false)
	if err == nil {
		t.Fatal("deinit of a dirty submodule without force succeeded on Linux")
	}
	t.Logf("unforced deinit error verbatim: %v", err)
	if got := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(lib, "lib.txt"))); got != "changed on linux\n" {
		t.Fatalf("lib.txt after the refused deinit = %q, want the changed bytes", got)
	}

	// A clean submodule deinitializes: the working tree empties, the
	// registration goes, .git/modules keeps the objects, and .gitmodules
	// stays byte for byte.
	srv.RunGit(t, lib, "checkout", "-q", "--", "lib.txt")
	gitmodulesBefore := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(super, ".gitmodules")))
	if err := r.SubmoduleDeinit("lib", false); err != nil {
		t.Fatalf("deinit of a clean submodule failed on Linux: %v", err)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "ls -A "+git.ShellQuote(lib)+" | wc -l")); got != "0" {
		t.Fatalf("the deinitialized working tree holds %s entries, want 0", got)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "git -C "+git.ShellQuote(super)+" config --get submodule.lib.url 2>/dev/null || echo unset")); got != "unset" {
		t.Fatalf("submodule.lib.url after deinit = %q, want unregistered", got)
	}
	if got := strings.TrimSpace(srv.RunShell(t, "git -C "+git.ShellQuote(path.Join(super, ".git", "modules", "lib"))+" rev-parse --verify -q HEAD 2>/dev/null || echo missing")); got == "missing" {
		t.Fatal(".git/modules/lib lost its objects after deinit")
	}
	if got := srv.RunShell(t, "cat "+git.ShellQuote(path.Join(super, ".gitmodules"))); got != gitmodulesBefore {
		t.Fatalf(".gitmodules changed by deinit:\n%q\nwant byte for byte:\n%q", got, gitmodulesBefore)
	}
}
