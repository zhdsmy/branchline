package app

import (
	"errors"
	"strings"
	"testing"
)

// When the write worker of the Save Stash dialog's Selected files scope
// cannot re-read the working tree status, the push is refused with an error
// before a single path is stashed: the working tree and the index keep every
// change exactly as they were and `git stash list` gains nothing. This holds
// on a local repository and on a loopback SSH repository alike.
func TestStashSelectedReadFailureProtectsWorkingTree(t *testing.T) {
	// On the local fixture the failing status read keeps every modified,
	// staged and untracked file untouched and the stash list empty.
	t.Run("local status read fails", func(t *testing.T) {
		repo := setupSelectedStashRepo(t, "stashselrf-status")

		h := openStashApp(t, repo)
		openSaveStashDialog(t, h)
		switchSaveStashToSelected(t, h)
		if box := mustSaveStashCheck(t, h, "a.txt"); !box.Checked {
			t.Fatal("checkbox of a.txt starts unchecked")
		}

		statusBefore := repo.Git("status", "--porcelain")
		diffBefore := repo.Git("diff")
		stagedBefore := repo.Git("diff", "--cached")
		installFailFirstExecutor(t, h, isStatusCommand, errors.New("injected status failure"))
		confirmSaveStash(t, h)

		assertRepoErrorShown(t, h, "injected status failure")
		if n := stashCount(t, repo.Path()); n != 0 {
			t.Fatalf("stash count = %d, want 0: the refused push must not create an entry", n)
		}
		if got := repo.Git("status", "--porcelain"); got != statusBefore {
			t.Fatalf("status after the refused stash = %q, want unchanged %q", got, statusBefore)
		}
		if got := repo.Git("diff"); got != diffBefore {
			t.Fatalf("unstaged diff changed despite the refused stash")
		}
		if got := repo.Git("diff", "--cached"); got != stagedBefore {
			t.Fatalf("staged diff changed despite the refused stash")
		}
		assertFileBytes(t, repo, "b.txt", "base\nchanged b\n")
		assertFileBytes(t, repo, "new.txt", "brand new\n")
	})

	// The same refusal holds on a loopback SSH repository: the failing
	// status read on the server keeps the server's working tree, index and
	// stash list exactly as they were.
	t.Run("loopback ssh status read fails", func(t *testing.T) {
		repo, srv := loopbackSSHRepo(t)
		dir := repo.Path

		for _, f := range []string{"sa.txt", "sb.txt", "sc.txt"} {
			srv.WriteFile(t, dir, f, []byte("base\n"))
			srv.RunGit(t, dir, "add", f)
		}
		srv.RunGit(t, dir, "commit", "-q", "-m", "seed files")
		srv.WriteFile(t, dir, "sa.txt", []byte("base\nchanged a\n"))
		srv.WriteFile(t, dir, "sb.txt", []byte("base\nchanged b\n"))
		srv.RunGit(t, dir, "add", "sb.txt")
		srv.WriteFile(t, dir, "sc.txt", []byte("base\nchanged c\n"))
		srv.WriteFile(t, dir, "snew.txt", []byte("brand new\n"))

		h := newTestApp(t)
		h.openRepo(repo)
		h.drain()
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("SSH snapshot load failed: %v", err)
		}

		openSaveStashDialog(t, h)
		switchSaveStashToSelected(t, h)
		if box := mustSaveStashCheck(t, h, "sa.txt"); !box.Checked {
			t.Fatal("checkbox of sa.txt starts unchecked")
		}

		statusBefore := srv.RunGit(t, dir, "status", "--porcelain")
		diffBefore := srv.RunGit(t, dir, "diff")
		stagedBefore := srv.RunGit(t, dir, "diff", "--cached")
		installFailFirstExecutor(t, h, isStatusCommand, errors.New("injected status failure"))
		confirmSaveStash(t, h)

		assertRepoErrorShown(t, h, "injected status failure")
		if n := len(sshStashLines(t, srv, dir)); n != 0 {
			t.Fatalf("server stash count = %d, want 0: the refused push must not create an entry", n)
		}
		if got := srv.RunGit(t, dir, "status", "--porcelain"); got != statusBefore {
			t.Fatalf("server status after the refused stash = %q, want unchanged %q", got, statusBefore)
		}
		if got := srv.RunGit(t, dir, "diff"); got != diffBefore {
			t.Fatalf("server unstaged diff changed despite the refused stash")
		}
		if got := srv.RunGit(t, dir, "diff", "--cached"); got != stagedBefore {
			t.Fatalf("server staged diff changed despite the refused stash")
		}
		if content := string(srv.ReadFile(t, dir, "sb.txt")); content != "base\nchanged b\n" {
			t.Fatalf("server sb.txt = %q, want the staged change kept", content)
		}
		if content := string(srv.ReadFile(t, dir, "snew.txt")); content != "brand new\n" {
			t.Fatalf("server snew.txt = %q, want the untracked file kept", content)
		}
		if out := srv.RunGit(t, dir, "--literal-pathspecs", "status", "--porcelain", "--", "sb.txt"); !strings.HasPrefix(out, "M  sb.txt") {
			t.Fatalf("server status of sb.txt = %q, want the staged modification intact", out)
		}
	})
}
