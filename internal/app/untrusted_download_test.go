package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
)

// Git downloads the objects a partial clone misses while it reads, and a
// repository's own configuration names the programs the download runs. So
// every command the app runs without being asked is kept from connecting to
// a remote: the load, the poll, the next page of the history, the commit
// graph, the defaults of the commit box, the states of the submodules and
// the question whether a stopped rebase allows an amend. The repository's
// git is a program that writes down what each command got.
func TestAutomaticReadsNeverConnectToARemote(t *testing.T) {
	allowFileProtocol(t)
	lowerCommitGraphThreshold(t, 10)
	sub := newGitRepo(t, "unattended-sub")
	sub.CommitFile("s.txt", "sub\n", "sub commit")
	repo := newGitRepo(t, "unattended")
	historyPagingImport(t, repo, historyPagingLinearStream(40, ""))
	repo.Git("reset", "-q", "--hard")
	repo.Git("submodule", "add", "-q", sub.Path(), "lib")
	repo.Git("commit", "-q", "-m", "add lib")
	repo.Git("-c", "sequence.editor=perl -pi -e 's/^pick/edit/'", "rebase", "-q", "-i", "HEAD~1")

	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "commands")
	program := filepath.Join(dir, "git")
	script := "#!/bin/sh\nprintf 'lazy=%s protocol=%s %s\\n' \"$GIT_NO_LAZY_FETCH\" \"$GIT_ALLOW_PROTOCOL\" \"$*\" >> " +
		git.ShellQuote(log) + "\nexec " + git.ShellQuote(real) + " \"$@\"\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	h := newTestApp(t)
	prefs := h.store.Settings()
	prefs.GitPath = program
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatal(err)
	}
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())
	if got := h.app.session.Snapshot().Status; got.State != "rebase" || got.Stopped != "edit" {
		t.Fatalf("state = %q, stopped = %q, want a rebase stopped to edit", got.State, got.Stopped)
	}
	h.app.session.LogLimit = 10
	h.app.session.Reload()
	h.drain()
	if err := h.ui.Click("History"); err != nil {
		t.Fatal(err)
	}
	h.drain()
	h.app.session.LoadMore(10)
	h.drain()
	if got := len(h.app.session.Snapshot().Commits); got != 20 {
		t.Fatalf("commits = %d, want two pages of 10", got)
	}
	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, read := range []string{
		" status ", " --format=%B", " --skip 9 ", " commit-graph write", "branchline-substate", " config ",
	} {
		if !strings.Contains(string(data), read) {
			t.Errorf("the app ran no command with %q, the test covers less than it says", read)
		}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "lazy=") && !strings.HasPrefix(line, "lazy=1 protocol=none-") {
			_, command, _ := strings.Cut(line, "-c protocol.ext.allow=never ")
			t.Errorf("a command that can connect to a remote: git %.200s", command)
		}
	}
}
