package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// moveSSHRepo renames the repository's remote directory on the server to a
// path with a space and a dollar sign and returns the store.Repo pointing at
// it, so the exported ${repo} placeholder has something to prove.
func moveSSHRepo(t *testing.T, repo store.Repo, srv *sshtest.Target, to string) store.Repo {
	t.Helper()
	srv.RunShell(t, "mv -- "+git.ShellQuote(repo.Path)+" "+git.ShellQuote(to))
	repo.Path = to
	return repo
}

// On a loopback SSH repository a Git custom command runs on the server: the
// tag it creates lands in the remote repository on exactly the commit whose
// row was clicked, and nothing ever runs locally.
func TestCustomCommandRunGitOnLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Tag commit", Command: "tag cc-${sha} ${sha}", Kind: "git", Target: "commit"},
	)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()

	row := commitRowLabel(head, "initial commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err != nil {
		t.Fatalf("choose Tag commit: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "refs/tags/cc-"+head)); got != head {
		t.Fatalf("remote tag cc-%s… = %q, want %q", head[:7], got, head)
	}
	if !h.ui.HasText("Tag commit finished") {
		t.Fatalf("success toast missing; texts=%q", h.ui.Texts())
	}
}

// On a loopback SSH repository a shell custom command runs in the top folder
// of the remote repository, over the same connection as every other command:
// the file it writes sits on the server with every placeholder byte for
// byte, including the space and dollar sign of the repository's own path.
func TestCustomCommandRunScriptOnLoopbackSSH(t *testing.T) {
	base, srv := loopbackSSHRepo(t)
	moved := srv.RunShell(t, "dirname -- "+git.ShellQuote(base.Path))
	moved = strings.TrimSpace(moved) + "/repo with $pace"
	repo := moveSSHRepo(t, base, srv, moved)
	tip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "refs/heads/main"))

	h := newTestApp(t)
	script := `printf '%s' "${branch}" > out-branch.txt
printf '%s' "${ref}" > out-ref.txt
printf '%s' "${sha}" > out-sha.txt
printf '%s' "${repo}" > out-repo.txt
`
	seedCommands(t, h,
		store.CustomCommand{Name: "Write vars", Command: script, Kind: "bash", Target: "branch"},
	)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH initial load failed: %v", err)
	}

	if err := h.ui.RightClick("main"); err != nil {
		t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write vars"); err != nil {
		t.Fatalf("choose Write vars: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the command failed: %v", err)
	}
	for file, want := range map[string]string{
		"out-branch.txt": "main",
		"out-ref.txt":    "refs/heads/main",
		"out-sha.txt":    tip,
		"out-repo.txt":   moved,
	} {
		if got := string(srv.ReadFile(t, repo.Path, file)); got != want {
			t.Fatalf("remote %s = %q, want %q byte for byte", file, got, want)
		}
	}
}
