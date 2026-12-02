package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// cldlServerIndexBlob is the blob hash of path in the index of the server
// repository, "" when the path is not in the index.
func cldlServerIndexBlob(t *testing.T, srv *sshtest.Target, dir, rel string) string {
	t.Helper()
	return strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "--verify", "--quiet", ":"+rel))
}

// cldlServerBlobHash hashes content as a blob the server's own way, so a
// test can compare exact bytes against what the index or a commit holds.
func cldlServerBlobHash(t *testing.T, srv *sshtest.Target, dir string, content []byte) string {
	t.Helper()
	out := srv.RunShellInput(t,
		"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(dir)+" hash-object --stdin",
		content)
	return strings.TrimSpace(string(out))
}

// cldlServerCommitBlob is the blob hash of path in rev of the server
// repository, "" when rev does not carry it.
func cldlServerCommitBlob(t *testing.T, srv *sshtest.Target, dir, rev, rel string) string {
	t.Helper()
	return strings.TrimSpace(srv.RunGit(t, dir, "rev-parse", "--verify", "--quiet", rev+":"+rel))
}

// cldlServerFileHash hashes the exact bytes of the file rel in the server
// repository's working tree as a blob.
func cldlServerFileHash(t *testing.T, srv *sshtest.Target, dir, rel string) string {
	t.Helper()
	return strings.TrimSpace(srv.RunGit(t, dir, "hash-object", "--", rel))
}

// Staging and discarding by lines on a configured Linux SSH container
// (sshlab): through the real diff action bar, staging one selected line
// writes exactly that line to the server's index and nothing else, unstaging
// the hunk takes it back out, discarding selected lines after its
// confirmation removes exactly those lines from the server's working tree
// while Cancel writes nothing, and two selected lines of an untracked file
// enter the index alone.
func TestConfiguredLinuxDiffLines(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// a.txt is a committed seven-line file; the working tree then edits the
	// third line and adds a fourth.
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\nthree\nfour\nfive\nsix\nseven\n"))
	srv.RunGit(t, repo.Path, "add", "--", "a.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "seven lines")
	committedBlob := cldlServerCommitBlob(t, srv, repo.Path, "HEAD", "a.txt")
	srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\nTHREE\nfour-NEW\nfive\nsix\nseven\n"))

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	// Stage exactly one selected line over SSH: the index gains THREE ahead
	// of the deletions it answers to, the rest of the hunk stays unstaged.
	mustClick(t, h, "Unstaged a.txt")
	h.drain()
	clickDiffLineGutter(t, h, ui.RoleInsertion, "THREE", false)
	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Stage Lines")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH stage lines action error: %v", err)
	}
	wantBlob := cldlServerBlobHash(t, srv, repo.Path, []byte("one\ntwo\nTHREE\nthree\nfour\nfive\nsix\nseven\n"))
	if got := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"); got != wantBlob {
		t.Fatalf("server index blob of a.txt after staging one line = %q, want %q (only THREE staged)", got, wantBlob)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only")); got != "a.txt" {
		t.Fatalf("server staged files after staging one line = %q, want exactly a.txt", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != "one\ntwo\nTHREE\nfour-NEW\nfive\nsix\nseven\n" {
		t.Fatalf("server worktree a.txt changed by staging lines: %q", got)
	}

	// Unstage the hunk over SSH: the index returns to the committed state
	// byte for byte.
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Staged a.txt")
	h.drain()
	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Unstage Hunk")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH unstage hunk action error: %v", err)
	}
	if got := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"); got != committedBlob {
		t.Fatalf("server index blob of a.txt after unstaging the hunk = %q, want the committed %q", got, committedBlob)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only")); got != "" {
		t.Fatalf("server staged files after unstaging the hunk = %q, want none", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != "one\ntwo\nTHREE\nfour-NEW\nfive\nsix\nseven\n" {
		t.Fatalf("server worktree a.txt changed by unstaging the hunk: %q", got)
	}

	// Discard Lines asks first: Cancel writes nothing on the server.
	mustClick(t, h, "Unstaged a.txt")
	h.drain()
	clickDiffLineGutter(t, h, ui.RoleInsertion, "THREE", false)
	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Discard Lines")
	h.ui.Frame()
	if !h.ui.HasText("Do you want to discard the changes in the selected lines?") {
		t.Fatalf("SSH discard lines confirmation did not open; texts=%q", h.ui.Texts())
	}
	mustClick(t, h, "Cancel")
	h.ui.Frame()
	if h.ui.HasText("Do you want to discard the changes in the selected lines?") {
		t.Fatalf("SSH discard confirmation still open after Cancel; texts=%q", h.ui.Texts())
	}
	if got := string(srv.ReadFile(t, repo.Path, "a.txt")); got != "one\ntwo\nTHREE\nfour-NEW\nfive\nsix\nseven\n" {
		t.Fatalf("server worktree a.txt changed by the canceled discard: %q", got)
	}
	if got := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"); got != committedBlob {
		t.Fatalf("server index changed by the canceled discard: %q, want %q", got, committedBlob)
	}

	// Confirming discards exactly the selected line: THREE leaves the
	// working tree, the other edited line stays, and the index never moves.
	// The canceled question wrote nothing, so the selection is still there:
	// the button simply asks again, and re-clicking the gutter line would
	// only toggle it off.
	hoverDiffLine(t, h, ui.RoleInsertion, "THREE", true)
	mustClick(t, h, "Discard Lines")
	h.ui.Frame()
	mustClick(t, h, "Confirm Discard")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH discard lines action error: %v", err)
	}
	if got, want := string(srv.ReadFile(t, repo.Path, "a.txt")), "one\ntwo\nfour-NEW\nfive\nsix\nseven\n"; got != want {
		t.Fatalf("server worktree a.txt after discarding one line =\n%q\nwant\n%q", got, want)
	}
	if got := cldlServerIndexBlob(t, srv, repo.Path, "a.txt"); got != committedBlob {
		t.Fatalf("server index moved by the confirmed discard: %q, want %q", got, committedBlob)
	}

	// Two selected lines of an untracked file stage alone: the index gains
	// exactly them, the rest of the file stays untracked work.
	srv.RunGit(t, repo.Path, "checkout", "--", "a.txt")
	srv.WriteFile(t, repo.Path, "new.txt", []byte("alpha\nbeta\ngamma\n"))
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Unstaged new.txt")
	h.drain()
	clickDiffLineGutter(t, h, ui.RoleInsertion, "alpha", false)
	clickDiffLineGutter(t, h, ui.RoleInsertion, "beta", true)
	hoverDiffLine(t, h, ui.RoleInsertion, "alpha", true)
	mustClick(t, h, "Stage Lines")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH stage lines of untracked file action error: %v", err)
	}
	wantNew := cldlServerBlobHash(t, srv, repo.Path, []byte("alpha\nbeta\n"))
	if got := cldlServerIndexBlob(t, srv, repo.Path, "new.txt"); got != wantNew {
		t.Fatalf("server index blob of new.txt = %q, want %q (only alpha and beta staged)", got, wantNew)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain", "--", "new.txt")); got != "AM new.txt" {
		t.Fatalf("server status of new.txt after staging two lines = %q, want added-and-modified", got)
	}
	if got := string(srv.ReadFile(t, repo.Path, "new.txt")); got != "alpha\nbeta\ngamma\n" {
		t.Fatalf("server worktree new.txt changed by staging lines: %q", got)
	}
}
