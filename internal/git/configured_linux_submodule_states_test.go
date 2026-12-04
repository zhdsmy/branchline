package git_test

// The batch submodule state read on a configured Linux SSH server: every
// scenario answers field by field exactly as the single-path read, and the
// status inside the submodule never executes the filter the submodule's own
// configuration defines. The test skips without the container; the reviewer
// runs it there.

import (
	"path"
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

	// Nested submodule (super -> outer -> inner) with its own local filter and
	// info/attributes: batch and wrapper reads skip dirty checks inside inner
	// so inner's filter never runs over SSH across Git versions.
	innerSrc := srv.InitRepo(t, "substates-inner-src")
	srv.WriteFile(t, innerSrc, "c.txt", []byte("hello\n"))
	srv.RunGit(t, innerSrc, "add", "c.txt")
	srv.RunGit(t, innerSrc, "commit", "-q", "-m", "inner one")

	outerSrc := srv.InitRepo(t, "substates-outer-src")
	srv.WriteFile(t, outerSrc, "b.txt", []byte("outer\n"))
	srv.RunGit(t, outerSrc, "add", "b.txt")
	srv.RunGit(t, outerSrc, "commit", "-q", "-m", "outer one")
	srv.RunGit(t, outerSrc, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", innerSrc, "inner")
	srv.RunGit(t, outerSrc, "commit", "-q", "-m", "add inner")

	srv.RunGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", outerSrc, "outer")
	srv.RunGit(t, super, "commit", "-q", "-m", "add outer")
	srv.RunGit(t, super, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive", "-q")

	innerDir := path.Join(super, "outer", "inner")
	nestedMarker := path.Join(scriptDir, "nested-clean.log")
	nestedScript := path.Join(scriptDir, "nested-clean.sh")
	srv.RunShell(t, "cat > "+git.ShellQuote(nestedScript)+" <<'EOF'\n#!/bin/sh\necho ran >> "+git.ShellQuote(nestedMarker)+"\nexec cat\nEOF\nchmod +x "+git.ShellQuote(nestedScript))
	srv.RunGit(t, innerDir, "config", "filter.evil.clean", "sh "+nestedScript)
	attrPath := strings.TrimSpace(srv.RunGit(t, innerDir, "rev-parse", "--git-path", "info/attributes"))
	if !strings.HasPrefix(attrPath, "/") {
		attrPath = path.Join(innerDir, attrPath)
	}
	srv.RunShell(t, "mkdir -p "+git.ShellQuote(path.Dir(attrPath))+" && printf '* filter=evil\\n' > "+git.ShellQuote(attrPath))
	srv.WriteFile(t, innerDir, "c.txt", []byte("xello\n"))
	srv.RunShell(t, "rm -f "+git.ShellQuote(nestedMarker)+" && touch -t 202001010000 "+git.ShellQuote(path.Join(innerDir, "c.txt")))

	nestedRes, err := r.SubmoduleStates([]string{"outer"})
	if err != nil || len(nestedRes) != 1 || nestedRes[0].Err != nil {
		t.Fatalf("nested batch read over SSH = %+v %v", nestedRes, err)
	}
	if nestedRes[0].State.Uncommitted != 0 {
		t.Fatalf("outer Uncommitted over SSH = %d with only nested worktree edits, want 0", nestedRes[0].State.Uncommitted)
	}
	if out := srv.RunShell(t, "test -f "+git.ShellQuote(nestedMarker)+" && echo yes || echo no"); strings.TrimSpace(out) != "no" {
		t.Fatal("nested submodule's own filter ran on batch read over SSH")
	}
	// Control: direct status inside inner runs the nested filter.
	srv.RunGit(t, innerDir, "status", "--porcelain")
	if out := srv.RunShell(t, "test -f "+git.ShellQuote(nestedMarker)+" && echo yes || echo no"); strings.TrimSpace(out) != "yes" {
		t.Fatal("control: plain git status in nested submodule over SSH did not run filter")
	}
}
