package app

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/customcmd"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// Custom commands on a configured Linux SSH container (sshlab): from the
// commit row's context menu, a Git custom command creates an annotated tag on
// the clicked non-HEAD commit carrying the remote repository path (with
// spaces, single quotes and a dollar sign) in its message; from the branch
// row's context menu, a shell script with confirmation shows the rendered
// script, writes nothing on Cancel, and writes every placeholder byte for byte
// into the remote repository on Run for a branch name carrying a single quote.
func TestConfiguredLinuxCustomCommands(t *testing.T) {
	base, srv := configuredLinuxRepo(t)
	parent := srv.TempDir(t, "cc-root")
	moved := path.Join(parent, "repo with 'quote' and $pace")
	srv.RunShell(t, "mv -- "+git.ShellQuote(base.Path)+" "+git.ShellQuote(moved))
	repo := base
	repo.Path = moved
	repo.Name = store.DefaultName(moved)

	// Record the initial commit, add a second commit on main so the initial
	// commit is not HEAD, and add a local branch whose name carries a quote.
	first := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	branchName := "feature/it's"
	srv.RunGit(t, repo.Path, "checkout", "-q", "-b", branchName)
	srv.WriteFile(t, repo.Path, "branch.txt", []byte("branch work\n"))
	srv.RunGit(t, repo.Path, "add", "branch.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "quoted branch commit")
	tip := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "main")
	srv.WriteFile(t, repo.Path, "b.txt", []byte("second\n"))
	srv.RunGit(t, repo.Path, "add", "b.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "second commit")

	h := newTestApp(t)
	script := `printf '%s' "${branch}" > out-branch.txt
printf '%s' "${ref}" > out-ref.txt
printf '%s' "${sha}" > out-sha.txt
printf '%s' "${repo}" > out-repo.txt
`
	seedCommands(t, h,
		store.CustomCommand{
			Name:    "Tag commit",
			Command: `tag -a cc-${sha} -m "at ${repo}" ${sha}`,
			Kind:    "git",
			Target:  "commit",
		},
		store.CustomCommand{
			Name:    "Write vars",
			Command: script,
			Kind:    "bash",
			Target:  "branch",
			Confirm: true,
		},
	)

	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// 1. Git custom command from a non-HEAD commit row on History.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	row := commitRowLabel(first, "initial commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Tag commit"); err != nil {
		t.Fatalf("choose Tag commit: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Tag commit failed on Linux SSH: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "refs/tags/cc-"+first+"^{}")); got != first {
		t.Fatalf("remote tag cc-%s… target = %q, want %q", first[:7], got, first)
	}
	wantMsg := "at " + moved
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "for-each-ref", "--format=%(contents)", "refs/tags/cc-"+first)); got != wantMsg {
		t.Fatalf("remote tag message = %q, want %q", got, wantMsg)
	}
	if !h.ui.HasText("Tag commit finished") {
		t.Fatalf("Tag commit success toast missing; texts=%q", h.ui.Texts())
	}

	// 2. Shell script custom command with confirmation from a branch row.
	if err := h.ui.RightClick(branchName); err != nil {
		t.Fatalf("right-click %s: %v\ntexts=%q", branchName, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write vars"); err != nil {
		t.Fatalf("choose Write vars: %v; menu=%q", err, h.ui.Menu())
	}
	h.ui.Frame()
	if !hasExactText(h.ui, `Run "Write vars"?`) {
		t.Fatalf("confirm dialog missing; texts=%q", h.ui.Texts())
	}
	wantDisplay := customcmd.SubstituteForDisplay(script, customcmd.Values("branch", moved, branchName, "refs/heads/"+branchName, tip))
	if !hasExactText(h.ui, wantDisplay) {
		t.Fatalf("confirm dialog misses rendered script %q; texts=%q", wantDisplay, h.ui.Texts())
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.drain()
	if remotePathExists(t, srv, repo.Path, "out-branch.txt") {
		t.Fatal("canceled shell custom command still wrote out-branch.txt on the server")
	}

	if err := h.ui.RightClick(branchName); err != nil {
		t.Fatalf("right-click %s again: %v", branchName, err)
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Write vars"); err != nil {
		t.Fatalf("choose Write vars again: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Run"); err != nil {
		t.Fatalf("click Run: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Write vars failed on Linux SSH: %v", err)
	}
	if !h.ui.HasText("Write vars finished") {
		t.Fatalf("Write vars success toast missing; texts=%q", h.ui.Texts())
	}
	for file, want := range map[string]string{
		"out-branch.txt": branchName,
		"out-ref.txt":    "refs/heads/" + branchName,
		"out-sha.txt":    tip,
		"out-repo.txt":   moved,
	} {
		if got := string(srv.ReadFile(t, repo.Path, file)); got != want {
			t.Fatalf("remote %s = %q, want %q byte for byte", file, got, want)
		}
	}
}

// A tag custom command with Show output on a configured Linux SSH container
// (sshlab): chosen from the tag row's context menu, its git runs on the
// server, and the output dialog reports the success with what the remote git
// printed — the subject of the commit the tag peels to.
func TestConfiguredLinuxCustomCommandTagOutput(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.RunGit(t, repo.Path, "tag", "-a", "linux-ann", "-m", "linux release", head)

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{
			Name:       "Linux tag subject",
			Command:    "log -1 --format=ccout-linux-%s ${sha}",
			Kind:       "git",
			Target:     "tag",
			ShowOutput: true,
		},
	)

	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	if err := h.ui.RightClick("linux-ann"); err != nil {
		t.Fatalf("right-click linux-ann: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Linux tag subject"); err != nil {
		t.Fatalf("choose Linux tag subject: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux tag subject failed on Linux SSH: %v", err)
	}
	if !h.ui.HasText("Finished.") {
		t.Fatalf("output dialog misses the success status; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("ccout-linux-initial commit") {
		t.Fatalf("output dialog misses the remote git output; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Linux tag subject finished") {
		t.Fatal("a Show output command still toasted its success")
	}
}
