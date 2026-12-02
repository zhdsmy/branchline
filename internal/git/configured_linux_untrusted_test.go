package git_test

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// clunPathExists checks on the Linux server whether the absolute path exists,
// without failing the test when it does not.
func clunPathExists(t *testing.T, srv *sshtest.Target, path string) bool {
	t.Helper()
	out := strings.TrimSpace(srv.RunShell(t,
		"if [ -e "+git.ShellQuote(path)+" ]; then printf present; else printf absent; fi"))
	return out == "present"
}

// clunWriteExecutable writes a small executable shell script on the server
// inside dir and returns its absolute path.
func clunWriteExecutable(t *testing.T, srv *sshtest.Target, dir, name, script string) string {
	t.Helper()
	full := dir + "/" + name
	srv.WriteFile(t, dir, name, []byte(script))
	srv.RunShell(t, "chmod +x "+git.ShellQuote(full))
	return full
}

// The untrusted-repository defenses on a configured Linux SSH container
// (sshlab): reads of a repository whose own configuration names an fsmonitor
// hook or a clean filter never execute those programs, and a branch whose
// upstream is named like the --upload-pack option is fast-forwarded as the
// refspec it is. The control reads prove every trap is live on the server,
// so the programs' absence from the product's reads is the defense working,
// not a broken fixture.
func TestConfiguredLinuxUntrusted(t *testing.T) {
	// core.fsmonitor on the server repository points at a script that would
	// leave a marker file. The executor's passive reads must never run it
	// while they still list the repository's untracked file; plain git on
	// the server does run it, proving the trap is live.
	t.Run("fsmonitor", func(t *testing.T) {
		srv := sshtest.ConfiguredLinux(t)
		workDir := srv.InitRepo(t, "untrusted-fsmonitor")
		scratch := srv.TempDir(t, "untrusted-fsmonitor-scratch")
		marker := scratch + "/fsmonitor-ran"
		hook := clunWriteExecutable(t, srv, scratch, "fsmonitor-hook",
			"#!/bin/sh\ntouch "+git.ShellQuote(marker)+"\n")
		srv.WriteFile(t, workDir, "untracked.txt", []byte("new\n"))
		srv.RunGit(t, workDir, "config", "core.fsmonitor", hook)

		repo := srv.Repo(t, workDir)
		st, err := repo.Status()
		if err != nil {
			t.Fatalf("Status over SSH: %v", err)
		}
		found := false
		for _, f := range st.Unstaged {
			if f.Path == "untracked.txt" {
				found = true
			}
		}
		if !found {
			t.Errorf("untracked.txt missing in Status over SSH: %+v", st.Unstaged)
		}
		if clunPathExists(t, srv, marker) {
			t.Error("the executor's reads over SSH executed the repository's core.fsmonitor program")
		}

		// Control: plain git on the server, without the executor's -c
		// core.fsmonitor=false, does run the hook, so the absence above is
		// the defense and not a dead trap.
		srv.RunGit(t, workDir, "status", "--porcelain")
		if !clunPathExists(t, srv, marker) {
			t.Fatal("control: plain git status on the server did not run core.fsmonitor; the trap itself is broken")
		}
	})

	// The server repository defines a clean filter whose script logs every
	// run. The passive status read must never run it; the control read of
	// plain git does, proving the filter would fire.
	t.Run("filter", func(t *testing.T) {
		srv := sshtest.ConfiguredLinux(t)
		repoDir := srv.InitRepo(t, "untrusted-filter")
		scriptDir := srv.TempDir(t, "filter-scripts")
		cleanLog := scriptDir + "/clean.log"

		srv.RunShell(t, "cat > "+git.ShellQuote(scriptDir+"/filter-clean.sh")+" <<'EOF'\n#!/bin/sh\necho ran >> "+scriptDir+"/clean.log\nexec cat\nEOF\nchmod +x "+git.ShellQuote(scriptDir+"/filter-clean.sh"))
		srv.RunGit(t, repoDir, "config", "filter.x.clean", "sh "+scriptDir+"/filter-clean.sh")
		srv.WriteFile(t, repoDir, ".gitattributes", []byte("*.txt filter=x\n"))
		srv.WriteFile(t, repoDir, "f.txt", []byte("hello\n"))
		srv.RunGit(t, repoDir, "add", ".gitattributes", "f.txt")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "filter setup")
		srv.RunShell(t, "rm -f "+git.ShellQuote(cleanLog)+" && touch -t 202001010000 "+git.ShellQuote(repoDir+"/f.txt"))

		repo := srv.Repo(t, repoDir)
		if _, err := repo.StatusOpts(false); err != nil {
			t.Fatalf("SSH status read: %v", err)
		}
		if clunPathExists(t, srv, cleanLog) {
			t.Fatal("the server's own clean filter ran on a passive status read over SSH")
		}

		// Control: plain git on the server, without the guard overriding the
		// repository's filter commands, runs the filter for the comparison.
		srv.RunGit(t, repoDir, "status", "--porcelain=v2", "-z")
		if !clunPathExists(t, srv, cleanLog) {
			t.Fatal("control: plain git status on the server did not run the filter; the fixture is broken")
		}
	})

	// A branch whose upstream is named like the --upload-pack option is
	// fast-forwarded as the refspec it is: the name behind the separator
	// reaches git fetch as a reference, the branch moves to the upstream's
	// commit, and the script the option value would name never runs.
	t.Run("upload-pack", func(t *testing.T) {
		srv := sshtest.ConfiguredLinux(t)
		repoDir := srv.InitRepo(t, "untrusted-uploadpack")
		scratch := srv.TempDir(t, "uploadpack-scratch")
		marker := scratch + "/uploadpack-ran"
		script := clunWriteExecutable(t, srv, scratch, "evil-uploadpack",
			"#!/bin/sh\ntouch "+git.ShellQuote(marker)+"\n")

		srv.WriteFile(t, repoDir, "a.txt", []byte("two\n"))
		srv.RunGit(t, repoDir, "commit", "-q", "-am", "ahead")
		ahead := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD"))
		base := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD~1"))

		upstream := "--upload-pack=" + script
		srv.RunGit(t, repoDir, "update-ref", "refs/heads/"+upstream, ahead)
		srv.RunGit(t, repoDir, "update-ref", "refs/heads/mine", base)

		repo := srv.Repo(t, repoDir)
		moved, err := repo.FastForwardToUpstreams([]git.Branch{{Name: "mine", Upstream: upstream, Behind: 1}})
		if err != nil {
			t.Fatalf("FastForwardToUpstreams over SSH: %v", err)
		}
		if len(moved) != 1 || moved[0] != "mine" {
			t.Fatalf("moved = %v, want [mine]", moved)
		}
		if got := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "refs/heads/mine")); got != ahead {
			t.Fatalf("refs/heads/mine = %q, want %q", got, ahead)
		}
		if clunPathExists(t, srv, marker) {
			t.Fatal("the --upload-pack program ran on the server: the upstream name was read as the option, not the refspec")
		}
	})
}
