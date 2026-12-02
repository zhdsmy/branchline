package git_test

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Over loopback SSH, the working-tree side of a conflicted submodule pin is
// the commit the submodule itself has checked out: the U line of git
// submodule status carries an all-zero hash, so HEAD is resolved inside the
// submodule's own repository with one extra git command on the server. A
// conflicted submodule whose directory is empty or gone reports the read
// failure instead of inventing a commit or borrowing the parent's HEAD.
func TestSubmoduleConflictPinCompareSidesSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	runSubmoduleConflictPinOverSSH(t, srv)
}

// On the configured Linux SSH environments (including Git 2.25 and BusyBox),
// CompareSides resolves a conflicted submodule's U line from the submodule's
// own checkout and rejects an empty or missing submodule directory.
func TestConfiguredLinuxSubmoduleConflictPin(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	runSubmoduleConflictPinOverSSH(t, srv)
}

func runSubmoduleConflictPinOverSSH(t *testing.T, srv *sshtest.Target) {
	t.Helper()

	sub := srv.InitRepo(t, "subconflict-sub")
	srv.WriteFile(t, sub, "x.txt", []byte("x\n"))
	srv.RunGit(t, sub, "add", "x.txt")
	srv.RunGit(t, sub, "commit", "-q", "-m", "sub base")
	base := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))
	srv.RunGit(t, sub, "checkout", "-q", "-b", "diverge-two")
	srv.WriteFile(t, sub, "x.txt", []byte("x\ntwo\n"))
	srv.RunGit(t, sub, "commit", "-q", "-am", "sub two")
	two := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))
	srv.RunGit(t, sub, "checkout", "-q", "main")
	srv.RunGit(t, sub, "checkout", "-q", "-b", "diverge-three")
	srv.WriteFile(t, sub, "y.txt", []byte("y\n"))
	srv.RunGit(t, sub, "add", "y.txt")
	srv.RunGit(t, sub, "commit", "-q", "-m", "sub three")
	three := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))

	parent := srv.InitRepo(t, "subconflict-parent")
	srv.WriteFile(t, parent, "main.txt", []byte("m\n"))
	srv.RunGit(t, parent, "add", "main.txt")
	srv.RunGit(t, parent, "commit", "-q", "-m", "main")
	srv.RunGit(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sm")
	srv.RunGit(t, path.Join(parent, "sm"), "checkout", "-q", base)
	srv.RunGit(t, parent, "add", "sm")
	srv.RunGit(t, parent, "commit", "-q", "-m", "pin base")

	srv.RunGit(t, parent, "checkout", "-q", "-b", "pin-two")
	srv.RunGit(t, path.Join(parent, "sm"), "checkout", "-q", two)
	srv.RunGit(t, parent, "add", "sm")
	srv.RunGit(t, parent, "commit", "-q", "-m", "pin two")

	srv.RunGit(t, parent, "checkout", "-q", "main")
	srv.RunGit(t, parent, "checkout", "-q", "-b", "pin-three")
	srv.RunGit(t, path.Join(parent, "sm"), "checkout", "-q", three)
	srv.RunGit(t, parent, "add", "sm")
	srv.RunGit(t, parent, "commit", "-q", "-m", "pin three")

	// The merge of two divergent pins stops on a conflict, so it may exit
	// non-zero; the U line below is the fixture check that it did.
	srv.RunShell(t, "GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C git -C "+git.ShellQuote(parent)+" merge -m 'merge pin two' pin-two || true")
	status := strings.TrimSpace(srv.RunGit(t, parent, "submodule", "status", "--", "sm"))
	if !strings.HasPrefix(status, "U0000000000000000000000000000000000000000 sm") {
		t.Fatalf("fixture broken: git submodule status = %q, want a U line with an all-zero hash", status)
	}

	// Commit on top of the checked-out submodule commit so the answer can
	// never be one of the three conflict stage pins.
	srv.RunGit(t, path.Join(parent, "sm"), "checkout", "-q", "-b", "conflict-work")
	srv.WriteFile(t, path.Join(parent, "sm"), "z.txt", []byte("z\n"))
	srv.RunGit(t, path.Join(parent, "sm"), "add", "z.txt")
	srv.RunGit(t, path.Join(parent, "sm"),
		"-c", "user.name=Branchline Test",
		"-c", "user.email=test@branchline.invalid",
		"-c", "commit.gpgsign=false",
		"commit", "-q", "-m", "sub conflict work")
	checkedOut := strings.TrimSpace(srv.RunGit(t, path.Join(parent, "sm"), "rev-parse", "HEAD"))
	for _, stage := range []string{base, three, two} {
		if checkedOut == stage {
			t.Fatalf("fixture broken: the submodule checkout %s is one of the conflict stages", checkedOut)
		}
	}

	r := srv.Repo(t, parent)
	_, remote, _, _, err := r.CompareSides("index", "", "sm")
	if err != nil {
		t.Fatalf("CompareSides of a conflicted submodule pin over SSH: %v", err)
	}
	if want := "Subproject commit " + checkedOut + "\n"; string(remote) != want {
		t.Errorf("SSH worktree side of a conflicted submodule = %q, want the submodule's own checkout %q", remote, want)
	}

	// Replace the submodule directory with an empty directory: rev-parse
	// resolves in the parent with a non-empty prefix, so the comparison
	// must reject it instead of returning the parent's HEAD.
	smPath := git.ShellQuote(path.Join(parent, "sm"))
	srv.RunShell(t, "rm -rf "+smPath+" && mkdir "+smPath)
	local, remote, _, _, err := r.CompareSides("index", "", "sm")
	if err == nil {
		t.Fatalf("SSH CompareSides of a conflicted submodule with an empty directory succeeded with %q vs %q, want an error", local, remote)
	}
	if !strings.Contains(err.Error(), "not checked out") {
		t.Errorf("empty-directory error = %q, want it to report the submodule is not checked out", err)
	}

	// Remove the submodule's directory on the server: the comparison must
	// report the failure instead of inventing a commit.
	srv.RunShell(t, "rm -rf "+smPath)
	local, remote, _, _, err = r.CompareSides("index", "", "sm")
	if err == nil {
		t.Fatalf("SSH CompareSides of a conflicted submodule whose directory is gone succeeded with %q vs %q, want an error", local, remote)
	}
}
