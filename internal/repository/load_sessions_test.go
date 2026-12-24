package repository

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestLoadsShareOneSSHConnection loads one server's repository three times at
// once, as three tabs do when the user goes through them quickly. Together
// the loads have more commands than the server allows sessions, and none may
// be refused: ssh logs in again for a refused command, or the read fails.
func TestLoadsShareOneSSHConnection(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "load-sessions")
	srv.RunGit(t, dir, "remote", "add", "origin", "/nowhere.git")
	ex := srv.Executor(t, dir)
	said := filepath.Join(t.TempDir(), "stderr")
	quoted := git.ShellQuote(said)
	script := "#!/bin/sh\n" + git.ShellQuote(srv.SSHProgram()) + " \"$@\" 2>" + quoted + ".$$\ncode=$?\ncat " + quoted + ".$$ >>" + quoted + "\ncat " + quoted + ".$$ >&2\nexit $code\n"
	ex.SSH = filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(ex.SSH, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	repo := git.New(ex)
	if _, err := Load(repo, Options{}); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				s, err := Load(repo, Options{})
				if err != nil || !slices.Equal(s.Refs.Remotes, []string{"origin"}) {
					t.Errorf("remotes %q, error %v", s.Refs.Remotes, err)
				}
			})
		}
		wg.Wait()
	}
	out, err := os.ReadFile(said)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(out), "refused"); n > 0 {
		t.Fatalf("the server refused %d sessions:\n%.600s", n, out)
	}
}
