package git_test

// The batch submodule state read on a configured Linux SSH server: every
// scenario answers field by field exactly as the single-path read, and the
// status inside the submodule never executes the filter the submodule's own
// configuration defines. The test skips without the container; the reviewer
// runs it there.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

func TestConfiguredLinuxSubmoduleStates(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)

	src := srv.InitRepo(t, "substates-src")
	srv.WriteFile(t, src, ".gitattributes", []byte("* filter=x\n"))
	srv.WriteFile(t, src, "s.txt", []byte("sub one\n"))
	srv.RunGit(t, src, "add", ".gitattributes", "s.txt")
	srv.RunGit(t, src, "commit", "-q", "-m", "sub one")
	srv.WriteFile(t, src, "s.txt", []byte("sub one\ntwo\n"))
	srv.RunGit(t, src, "commit", "-q", "-am", "sub two")

	super := srv.InitRepo(t, "substates-super")
	srv.RunGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
	srv.RunGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "behind")
	srv.RunGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "gone")
	srv.RunGit(t, super, "commit", "-q", "-m", "add submodules")

	// behind stands one commit before the recorded one; gone never clones.
	srv.RunGit(t, super+"/behind", "checkout", "-q", "HEAD~1")
	srv.RunGit(t, super, "submodule", "deinit", "-q", "-f", "--", "gone")

	// lib's own configuration defines a filter for every file, and its
	// file's modification time no longer matches the index: a status in a
	// terminal runs the filter.
	scriptDir := srv.TempDir(t, "substate-filter")
	srv.RunShell(t, "cat > "+git.ShellQuote(scriptDir+"/filter-clean.sh")+" <<'EOF'\n#!/bin/sh\necho ran >> "+scriptDir+"/clean.log\nexec cat\nEOF\nchmod +x "+git.ShellQuote(scriptDir+"/filter-clean.sh"))
	srv.RunGit(t, super+"/lib", "config", "filter.x.clean", "sh "+scriptDir+"/filter-clean.sh")
	srv.RunShell(t, "rm -f "+git.ShellQuote(scriptDir+"/clean.log")+" && touch -t 202001010000 "+git.ShellQuote(super+"/lib/s.txt"))

	r := srv.Repo(t, super)
	recorded := strings.TrimSpace(srv.RunGit(t, super+"/lib", "rev-parse", "HEAD"))

	results, err := r.SubmoduleStates([]string{"lib", "behind", "gone"})
	if err != nil {
		t.Fatalf("batch read over SSH: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("batch read answered %d results, want 3", len(results))
	}
	for i, res := range results {
		if res.Err != nil {
			t.Fatalf("path %d: %v", i, res.Err)
		}
	}
	libState := results[0].State
	if libState.Recorded != recorded || libState.Head != libState.Recorded {
		t.Fatalf("lib = %+v, want in step with the recorded %q", libState, recorded)
	}
	if libState.Ahead != 0 || libState.Behind != 0 {
		t.Fatalf("lib = %+v, want no divergence", libState)
	}
	// The backdated file hashes to the same content: unchanged, although
	// hashing it is exactly what would have run the filter.
	if libState.Uncommitted != 0 {
		t.Fatalf("lib = %+v, want no uncommitted files", libState)
	}
	behind := results[1].State
	if behind.Behind != 1 || behind.Ahead != 0 || !behind.CheckedOut() {
		t.Fatalf("behind = %+v, want one behind, checked out", behind)
	}
	gone := results[2].State
	if gone.CheckedOut() || gone.Recorded == "" {
		t.Fatalf("gone = %+v, want not checked out with the recorded commit", gone)
	}

	// The filter never ran for the batch read.
	if out := srv.RunShell(t, "test -f "+git.ShellQuote(scriptDir+"/clean.log")+" && echo yes || echo no"); strings.TrimSpace(out) != "no" {
		t.Fatal("the submodule's own filter ran on the batch state read over SSH")
	}

	// The control proves the fixture: plain git status inside the submodule
	// runs it.
	srv.RunGit(t, super+"/lib", "status", "--porcelain")
	if out := srv.RunShell(t, "test -f "+git.ShellQuote(scriptDir+"/clean.log")+" && echo yes || echo no"); strings.TrimSpace(out) != "yes" {
		t.Fatal("control: plain git status in the submodule did not run the filter, the fixture is broken")
	}

	// The single-path wrapper agrees with the batch on the same server.
	s, err := r.SubmoduleStateOf("behind")
	if err != nil || s != behind {
		t.Fatalf("wrapper read of behind = %+v %v, want exactly %+v", s, err, behind)
	}
}
