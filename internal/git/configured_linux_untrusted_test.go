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

		filterScript := clunWriteExecutable(t, srv, scriptDir, "filter-clean.sh",
			"#!/bin/sh\necho ran >> "+git.ShellQuote(cleanLog)+"\nexec cat\n")
		srv.RunGit(t, repoDir, "config", "filter.x.clean", "sh "+git.ShellQuote(filterScript))
		srv.WriteFile(t, repoDir, ".gitattributes", []byte("*.txt filter=x\n"))
		srv.WriteFile(t, repoDir, "f.txt", []byte("hello\n"))
		srv.RunGit(t, repoDir, "add", ".gitattributes", "f.txt")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "filter setup")
		// Remove the log written during add/commit, rewrite f.txt with a
		// same-length edit ("HELLO\n" vs "hello\n") and a stale mtime: keeping
		// the byte size equal avoids Git 2.54's size-mismatch fast path while
		// the content and mtime change force both the guarded read and the
		// unguarded control to hash f.txt through its clean-filter path.
		srv.WriteFile(t, repoDir, "f.txt", []byte("HELLO\n"))
		srv.RunShell(t, "rm -f "+git.ShellQuote(cleanLog)+" && touch -t 202001010000 "+git.ShellQuote(repoDir+"/f.txt"))

		repo := srv.Repo(t, repoDir)
		st, err := repo.StatusOpts(false)
		if err != nil {
			t.Fatalf("SSH status read: %v", err)
		}
		found := false
		for _, f := range st.Unstaged {
			if f.Path == "f.txt" {
				found = true
			}
		}
		if !found {
			t.Fatalf("modified f.txt missing in passive StatusOpts over SSH: %+v", st.Unstaged)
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
	// commit, and the script the option value would name never runs. The
	// trailing semicolon keeps the ref valid while making an unguarded
	// git fetch execute the script before the refspec suffix, so the
	// control proves the trap is live on the server.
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

		upstream := "--upload-pack=" + script + ";"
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

		// Control: without the "--" separator, git fetch interprets the
		// same refspec argument as --upload-pack and runs the script on the
		// server, proving the trap is live.
		srv.RunGit(t, repoDir, "update-ref", "refs/heads/mine", base)
		srv.RunShell(t,
			"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C git -C "+git.ShellQuote(repoDir)+
				" fetch . "+git.ShellQuote(upstream+":refs/heads/mine")+" >/dev/null 2>&1 || true")
		if !clunPathExists(t, srv, marker) {
			t.Fatal("control: unguarded git fetch on the server did not execute the --upload-pack trap; the fixture is broken")
		}
	})

	// The server's repository names an extension of Git LFS in its own
	// configuration. The filter that would run it is not the repository's,
	// yet the status read keeps it off.
	t.Run("lfs-extension", func(t *testing.T) {
		srv := sshtest.ConfiguredLinux(t)
		repoDir := srv.InitRepo(t, "untrusted-lfs-extension")
		scratch := srv.TempDir(t, "lfs-extension-scratch")
		log := scratch + "/ran.log"
		script := clunWriteExecutable(t, srv, scratch, "extension.sh",
			"#!/bin/sh\necho ran >> "+git.ShellQuote(log)+"\nexec cat\n")
		srv.WriteFile(t, repoDir, ".gitattributes", []byte("*.txt filter=lfs\n"))
		srv.WriteFile(t, repoDir, "f.txt", []byte("hello\n"))
		srv.RunGit(t, repoDir, "add", ".gitattributes", "f.txt")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "lfs setup")
		srv.RunGit(t, repoDir, "config", "lfs.extension.x.clean", script)
		srv.RunShell(t, "touch -t 202001010000 "+git.ShellQuote(repoDir+"/f.txt"))

		// The command line plays the server account's global filter: no file
		// of the repository holds it.
		user := *srv.Executor(t, repoDir)
		user.Config = append(append([]string{}, user.Config...), "-c", "filter.lfs.clean="+script)
		repo := git.New(&user)
		if _, err := repo.StatusOpts(false); err != nil {
			t.Fatalf("SSH status read: %v", err)
		}
		if clunPathExists(t, srv, log) {
			t.Fatal("the lfs filter ran on a passive status read although the repository names an extension")
		}
		if err := repo.Run("status", "--porcelain=v2", "-z"); err != nil {
			t.Fatalf("control: %v", err)
		}
		if !clunPathExists(t, srv, log) {
			t.Fatal("control: a plain status on the server did not run the filter; the fixture is broken")
		}
	})

	// The server's repository calls itself a partial clone and leaves an
	// object out. Git would download it with the command the repository's
	// configuration names. None of the app's own reads starts that download.
	t.Run("download", func(t *testing.T) {
		srv := sshtest.ConfiguredLinux(t)
		repoDir := srv.InitRepo(t, "untrusted-download")
		scratch := srv.TempDir(t, "download-scratch")
		marker := scratch + "/download-ran"
		script := clunWriteExecutable(t, srv, scratch, "download.sh",
			"#!/bin/sh\ntouch "+git.ShellQuote(marker)+"\nexit 1\n")
		srv.WriteFile(t, repoDir, "a.txt", []byte(strings.Repeat("a line of text\n", 40)))
		srv.RunGit(t, repoDir, "add", ".")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "text")
		srv.RunGit(t, repoDir, "branch", "other", "HEAD~1")
		srv.RunGit(t, repoDir, "tag", "-a", "v1", "-m", "a tag")
		srv.WriteFile(t, repoDir, "a.txt", []byte("stashed\n"))
		srv.RunGit(t, repoDir, "stash", "-q")
		srv.RunGit(t, repoDir, "mv", "a.txt", "b.txt")
		srv.WriteFile(t, repoDir, "b.txt", []byte(strings.Repeat("a line of text\n", 39)+"another\n"))
		srv.RunGit(t, repoDir, "add", ".")
		srv.RunGit(t, repoDir, "config", "remote.origin.url", "ssh://127.0.0.1:1/none.git")
		srv.RunGit(t, repoDir, "config", "remote.origin.promisor", "true")
		srv.RunGit(t, repoDir, "config", "protocol.ssh.allow", "always")
		srv.RunGit(t, repoDir, "config", "core.sshCommand", script)

		repo := srv.Repo(t, repoDir).WithoutTransports()
		for _, tc := range []struct {
			name, missing string
			control       string
		}{
			{"content of a staged rename", "HEAD:a.txt", "status"},
			{"tree of HEAD", "HEAD^{tree}", "status"},
			{"commit of a branch", "other", "for-each-ref --format='%(subject)'"},
			{"tag", "v1", "for-each-ref --format='%(subject)'"},
			{"stash", "refs/stash", "stash list"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				id := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", tc.missing))
				object := git.ShellQuote(repoDir + "/.git/objects/" + id[:2] + "/" + id[2:])
				srv.RunShell(t, "rm -f "+git.ShellQuote(marker)+" && mv "+object+" "+object+".away")
				defer srv.RunShell(t, "mv "+object+".away "+object)

				// A repository without its objects may fail to read.
				_, statusErr := repo.StatusOpts(false)
				_, refsErr := repo.Refs()
				_, logErr := repo.Log(git.LogOptions{})
				_, stashErr := repo.Stashes()
				_, messagesErr := repo.RecentMessages(10)
				if clunPathExists(t, srv, marker) {
					t.Fatalf("a read of the app's own started a download (status: %v; refs: %v; log: %v; stashes: %v; messages: %v)",
						statusErr, refsErr, logErr, stashErr, messagesErr)
				}
				srv.RunShell(t, "git -C "+git.ShellQuote(repoDir)+" "+tc.control+" >/dev/null 2>&1 || true")
				if !clunPathExists(t, srv, marker) {
					t.Fatalf("control: git %s on the server started no download; the fixture is broken", tc.control)
				}
			})
		}

		// The whole content is there again: the rename shows, and without
		// the old content it reads as a file deleted and a file added.
		st, err := repo.StatusOpts(false)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Staged) != 1 || st.Staged[0].Status != 'R' {
			t.Fatalf("staged = %+v, want one rename", st.Staged)
		}
		id := strings.TrimSpace(srv.RunGit(t, repoDir, "rev-parse", "HEAD:a.txt"))
		srv.RunShell(t, "rm -f "+git.ShellQuote(repoDir+"/.git/objects/"+id[:2]+"/"+id[2:]))
		st, err = repo.StatusOpts(false)
		if err != nil {
			t.Fatalf("status without the old content: %v", err)
		}
		if len(st.Staged) != 2 {
			t.Fatalf("staged = %+v, want a file deleted and a file added", st.Staged)
		}
	})

	// With the filter of the server's repository off, a switch of branches
	// leaves no file on the list that nobody touched, and an edit of the
	// same length stays on it.
	t.Run("untouched", func(t *testing.T) {
		srv := sshtest.ConfiguredLinux(t)
		repoDir := srv.InitRepo(t, "untouched-filtered")
		srv.RunGit(t, repoDir, "config", "filter.x.clean", "tr a-z A-Z")
		srv.RunGit(t, repoDir, "config", "filter.x.smudge", "tr A-Z a-z")
		srv.WriteFile(t, repoDir, ".gitattributes", []byte("*.txt filter=x\n"))
		names := []string{"f.txt", "with space.txt", "it's.txt"}
		for _, name := range names {
			srv.WriteFile(t, repoDir, name, []byte("one\n"))
		}
		srv.RunGit(t, repoDir, "add", ".")
		srv.RunGit(t, repoDir, "commit", "-q", "-m", "one")
		srv.RunGit(t, repoDir, "checkout", "-q", "-b", "other")
		for _, name := range names {
			srv.WriteFile(t, repoDir, name, []byte("two\n"))
		}
		srv.RunGit(t, repoDir, "commit", "-q", "-am", "two")

		repo := srv.Repo(t, repoDir)
		at := "cd " + git.ShellQuote(repoDir) + " && "
		// The index gets the time of the oldest file, as if the switch took
		// less than a second.
		srv.RunShell(t, at+"git checkout -q - && touch -r f.txt .git/index")
		raw := srv.RunShell(t, at+"git --no-optional-locks -c filter.x.clean= status --porcelain")
		if got := strings.Count(raw, " M "); got != len(names) {
			t.Fatalf("git without the filter lists %d files, want %d; the fixture is broken\n%s", got, len(names), raw)
		}
		st, err := repo.StatusOpts(false)
		if err != nil {
			t.Fatal(err)
		}
		if len(st.Unstaged) != 0 {
			t.Errorf("unstaged = %+v, want none right after a switch of branches", st.Unstaged)
		}
		srv.RunShell(t, at+"printf '0ne\\n' > f.txt && touch -r f.txt .git/index")
		if st, err = repo.StatusOpts(false); err != nil {
			t.Fatal(err)
		}
		if len(st.Unstaged) != 1 || !unstagedHas(st, "f.txt") {
			t.Errorf("unstaged = %+v, want the edited file alone", st.Unstaged)
		}
	})
}
