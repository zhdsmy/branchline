package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitCommitFileAt writes one file and commits it with the given subject.
func gitCommitFileAt(t *testing.T, dir, name, body, subject string) {
	t.Helper()
	writeFile(t, dir, name, body)
	gitRun(t, dir, "add", "--", name)
	gitRun(t, dir, "commit", "-q", "-m", subject)
}

// The working-tree side of a symlink is the link target itself, the text git
// stores in the blob, never the content of the file the link points to: an
// untouched link shows two identical sides, a retargeted link compares the
// two targets, and a link to a file that does not exist still yields its
// target text.
func TestExternalToolFixSymlinkSides(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "target.txt", "the real content\n")
	if err := os.Symlink("target.txt", filepath.Join(dir, "lnk")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "add symlink")

	r := New(&LocalExecutor{Dir: dir})

	// An unchanged symlink compares the link target on both sides.
	local, remote, _, _, err := r.CompareSides("index", "", "lnk")
	if err != nil {
		t.Fatalf("CompareSides unchanged symlink: %v", err)
	}
	if string(local) != "target.txt" {
		t.Errorf("index side of an unchanged symlink = %q, want the link target %q", local, "target.txt")
	}
	if string(remote) != "target.txt" {
		t.Errorf("worktree side of an unchanged symlink = %q, want the link target %q, not the content of the file it points to", remote, "target.txt")
	}

	// Retarget the symlink without staging: the diff compares the two
	// target paths, as git diff does.
	if err := os.Remove(filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.txt", filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	local, remote, _, _, err = r.CompareSides("index", "", "lnk")
	if err != nil {
		t.Fatalf("CompareSides retargeted symlink: %v", err)
	}
	if string(local) != "target.txt" || string(remote) != "other.txt" {
		t.Errorf("retargeted symlink sides = %q vs %q, want the two link targets %q vs %q", local, remote, "target.txt", "other.txt")
	}

	// A symlink pointing at a file that does not exist still yields the
	// target text on the working-tree side.
	if err := os.Remove(filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("does-not-exist.txt", filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	_, remote, _, _, err = r.CompareSides("index", "", "lnk")
	if err != nil {
		t.Fatalf("CompareSides dangling symlink: %v", err)
	}
	if string(remote) != "does-not-exist.txt" {
		t.Errorf("dangling symlink worktree side = %q, want the link target %q", remote, "does-not-exist.txt")
	}
}

// An executor that only exposes Worktree() — as the recording executor of
// the read tests does — reads a symlink's target text exactly like the
// direct local executor.
func TestExternalToolFixSymlinkSidesWorktreeExecutor(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	writeFile(t, dir, "target.txt", "the real content\n")
	if err := os.Symlink("target.txt", filepath.Join(dir, "lnk")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	ex := &recordingExecutor{blobs: map[string][]byte{}, Dir: dir}
	repo := New(ex)
	// The committed side cannot be answered by the recording executor's
	// blob table, so only the worktree side is exercised here: an empty
	// base resolves the empty tree whose side is empty without reading.
	_, remote, _, _, err := repo.CompareSides("", "", "lnk")
	if err != nil {
		t.Fatalf("CompareSides through a Worktree() executor: %v", err)
	}
	if string(remote) != "target.txt" {
		t.Errorf("worktree side through a Worktree() executor = %q, want the link target %q", remote, "target.txt")
	}

	if err := os.Remove(filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing.txt", filepath.Join(dir, "lnk")); err != nil {
		t.Fatal(err)
	}
	_, remote, _, _, err = repo.CompareSides("", "", "lnk")
	if err != nil {
		t.Fatalf("CompareSides dangling symlink through a Worktree() executor: %v", err)
	}
	if string(remote) != "missing.txt" {
		t.Errorf("dangling symlink through a Worktree() executor = %q, want the link target %q", remote, "missing.txt")
	}
}

// submoduleFixture builds a parent repository with a submodule pinned at
// the submodule's first commit and returns both pinned commits: first is in
// HEAD, in the index, and checked out.
func submoduleFixture(t *testing.T) (parent string, first, second string) {
	t.Helper()
	sub := initRepo(t)
	gitCommitFileAt(t, sub, "x.txt", "x\n", "sub commit 1")
	first = strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))
	writeFile(t, sub, "x.txt", "x\ny\n")
	gitRun(t, sub, "commit", "-q", "-am", "sub commit 2")
	second = strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))

	parent = initRepo(t)
	gitCommitFileAt(t, parent, "main.txt", "m\n", "main commit")
	gitRun(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sm")
	gitRun(t, parent, "-C", "sm", "checkout", "-q", first)
	gitRun(t, parent, "add", "sm")
	gitRun(t, parent, "commit", "-q", "-m", "add submodule")
	return parent, first, second
}

func subprojectLine(sha string) string {
	return "Subproject commit " + sha + "\n"
}

// The external diff of a submodule compares the two pins as text —
// "Subproject commit <hash>" plus one newline on each side, exactly what git
// hands its own external diff: commits and the index use the recorded pins,
// the working tree uses the commit the submodule has checked out, and a
// submodule that was never initialized compares the index pin instead.
func TestExternalToolFixSubmodulePins(t *testing.T) {
	parent, first, second := submoduleFixture(t)
	r := New(&LocalExecutor{Dir: parent})

	// Bump the pin in the index to the newer commit while the checkout
	// stays at the older one.
	gitRun(t, parent, "-C", "sm", "checkout", "-q", second)
	gitRun(t, parent, "add", "sm")
	gitRun(t, parent, "-C", "sm", "checkout", "-q", first)

	local, remote, _, _, err := r.CompareSides("", "index", "sm")
	if err != nil {
		t.Fatalf("CompareSides HEAD vs index of a submodule bump: %v", err)
	}
	if string(local) != subprojectLine(first) || string(remote) != subprojectLine(second) {
		t.Errorf("staged bump sides = %q vs %q, want %q vs %q", local, remote, subprojectLine(first), subprojectLine(second))
	}

	// Committing the bump gives two revisions whose pins compare the same
	// way.
	gitRun(t, parent, "commit", "-q", "-m", "bump submodule")
	bumpCommit := strings.TrimSpace(gitOutput(t, parent, "rev-parse", "HEAD"))
	baseCommit := strings.TrimSpace(gitOutput(t, parent, "rev-parse", "HEAD~1"))
	local, remote, _, _, err = r.CompareSides(baseCommit, bumpCommit, "sm")
	if err != nil {
		t.Fatalf("CompareSides two revisions of a submodule: %v", err)
	}
	if string(local) != subprojectLine(first) || string(remote) != subprojectLine(second) {
		t.Errorf("revision sides = %q vs %q, want %q vs %q", local, remote, subprojectLine(first), subprojectLine(second))
	}

	// The working-tree side is the commit the submodule has checked out:
	// checked out at the newer commit while the index still pins it there
	// is uninteresting, so check out the older one and compare the index
	// against the working tree.
	gitRun(t, parent, "-C", "sm", "checkout", "-q", second)
	gitRun(t, parent, "add", "sm")
	gitRun(t, parent, "-C", "sm", "checkout", "-q", first)
	local, remote, _, _, err = r.CompareSides("index", "", "sm")
	if err != nil {
		t.Fatalf("CompareSides index vs worktree of a submodule: %v", err)
	}
	if string(local) != subprojectLine(second) || string(remote) != subprojectLine(first) {
		t.Errorf("worktree sides = %q vs %q, want %q vs %q", local, remote, subprojectLine(second), subprojectLine(first))
	}

	// A deinitialized submodule has no checkout at all: the working-tree
	// side falls back to the pin the index records.
	gitRun(t, parent, "-c", "protocol.file.allow=always", "submodule", "deinit", "-q", "-f", "sm")
	_, remote, _, _, err = r.CompareSides("index", "", "sm")
	if err != nil {
		t.Fatalf("CompareSides deinitialized submodule: %v", err)
	}
	if string(remote) != subprojectLine(second) {
		t.Errorf("deinitialized worktree side = %q, want the index pin %q", remote, subprojectLine(second))
	}
}

// runExtDiffCapture runs git diff with an external diff tool that copies the
// two files it receives into captureDir as "left" and "right", using the
// positional arguments git difftool passes. extraArgs select the diff range.
func runExtDiffCapture(t *testing.T, repo, captureDir string, extraArgs ...string) {
	t.Helper()
	script := filepath.Join(captureDir, "capture.sh")
	content := "#!/bin/sh\ncp \"$2\" \"$CAPDIR/left\"\ncp \"$5\" \"$CAPDIR/right\"\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-C", repo, "diff", "--ext-diff", "--no-color"}, extraArgs...)
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(),
		"GIT_EXTERNAL_DIFF="+script,
		"CAPDIR="+captureDir,
		"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func readCapture(t *testing.T, captureDir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(captureDir, name))
	if err != nil {
		t.Fatalf("read captured %s: %v (the external diff may never have run)", name, err)
	}
	return string(data)
}

// CompareSides hands the external tool byte-for-byte the two files git's own
// external diff receives, for a symlink and for a submodule.
func TestExternalToolFixMatchesGitExtDiff(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		// A retargeted symlink: git diff compares the index against the
		// working tree, the same pairing CompareSides("index", "") reads.
		dir := initRepo(t)
		writeFile(t, dir, "target.txt", "the real content\n")
		if err := os.Symlink("target.txt", filepath.Join(dir, "lnk")); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "add", ".")
		gitRun(t, dir, "commit", "-q", "-m", "add symlink")
		if err := os.Remove(filepath.Join(dir, "lnk")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other.txt", filepath.Join(dir, "lnk")); err != nil {
			t.Fatal(err)
		}

		capture := t.TempDir()
		runExtDiffCapture(t, dir, capture, "--", "lnk")
		wantLocal := readCapture(t, capture, "left")
		wantRemote := readCapture(t, capture, "right")

		r := New(&LocalExecutor{Dir: dir})
		local, remote, _, _, err := r.CompareSides("index", "", "lnk")
		if err != nil {
			t.Fatalf("CompareSides: %v", err)
		}
		if string(local) != wantLocal {
			t.Errorf("left side = %q, git handed its diff tool %q", local, wantLocal)
		}
		if string(remote) != wantRemote {
			t.Errorf("right side = %q, git handed its diff tool %q", remote, wantRemote)
		}
	})

	t.Run("submodule staged bump", func(t *testing.T) {
		// A pin bump staged in the index: git diff --cached compares HEAD
		// against the index, the pairing CompareSides("", "index") reads.
		parent, first, second := submoduleFixture(t)
		gitRun(t, parent, "-C", "sm", "checkout", "-q", second)
		gitRun(t, parent, "add", "sm")
		gitRun(t, parent, "-C", "sm", "checkout", "-q", first)

		capture := t.TempDir()
		runExtDiffCapture(t, parent, capture, "--cached", "--", "sm")
		wantLocal := readCapture(t, capture, "left")
		wantRemote := readCapture(t, capture, "right")
		if wantLocal != subprojectLine(first) || wantRemote != subprojectLine(second) {
			t.Fatalf("test setup: git handed its diff tool %q vs %q, want the two pins", wantLocal, wantRemote)
		}

		r := New(&LocalExecutor{Dir: parent})
		local, remote, _, _, err := r.CompareSides("", "index", "sm")
		if err != nil {
			t.Fatalf("CompareSides: %v", err)
		}
		if string(local) != wantLocal || string(remote) != wantRemote {
			t.Errorf("sides = %q vs %q, git handed its diff tool %q vs %q", local, remote, wantLocal, wantRemote)
		}
	})

	t.Run("submodule clean worktree", func(t *testing.T) {
		// A clean submodule checked out at a different commit than the index
		// pins: git diff compares the index against the working tree.
		parent, first, second := submoduleFixture(t)
		gitRun(t, parent, "-C", "sm", "checkout", "-q", second)
		gitRun(t, parent, "add", "sm")
		gitRun(t, parent, "-C", "sm", "checkout", "-q", first)

		capture := t.TempDir()
		runExtDiffCapture(t, parent, capture, "--", "sm")
		wantLocal := readCapture(t, capture, "left")
		wantRemote := readCapture(t, capture, "right")

		r := New(&LocalExecutor{Dir: parent})
		local, remote, _, _, err := r.CompareSides("index", "", "sm")
		if err != nil {
			t.Fatalf("CompareSides: %v", err)
		}
		if string(local) != wantLocal || string(remote) != wantRemote {
			t.Errorf("sides = %q vs %q, git handed its diff tool %q vs %q", local, remote, wantLocal, wantRemote)
		}
	})
}

// Reading the two sides of a plain file sends exactly the git commands it
// always sent: one rev-parse and one cat-file per revision side, nothing
// for the working tree, and no ls-files or ls-tree probes.
func TestExternalToolFixPlainFileCommandCount(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "a.txt", "two\n")

	log := NewCommandLog()
	r := New(&LocalExecutor{Dir: dir}).WithCommandLog(log)
	if _, _, _, _, err := r.CompareSides("index", "", "a.txt"); err != nil {
		t.Fatalf("CompareSides: %v", err)
	}

	records, dropped := log.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records", dropped)
	}
	var got []string
	for _, rec := range records {
		got = append(got, strings.Join(rec.Args, " "))
	}
	want := []string{
		"rev-parse -q --verify :a.txt",
		"cat-file blob " + strings.TrimSpace(gitOutput(t, dir, "rev-parse", "-q", "--verify", ":a.txt")),
	}
	if len(got) != len(want) {
		t.Fatalf("commands = %v, want exactly %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("command %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// Symlinks pointing at a directory and symlinks whose paths contain spaces
// and single quotes still yield their link target text, and a plain file over
// SSH still uses a single shell round trip.
func TestExternalToolFixSymlinkEdgeCases(t *testing.T) {
	dir := initRepo(t)
	if err := os.MkdirAll(filepath.Join(dir, "target dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "target dir/inside.txt", "inside\n")
	if err := os.Symlink("target dir", filepath.Join(dir, "dirlink")); err != nil {
		t.Fatalf("dir symlink: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	special := "sub dir/it's a link"
	if err := os.Symlink("target dir/inside.txt", filepath.Join(dir, special)); err != nil {
		t.Fatalf("special symlink: %v", err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "add edge-case symlinks")

	r := New(&LocalExecutor{Dir: dir})
	local, remote, _, _, err := r.CompareSides("index", "", "dirlink")
	if err != nil {
		t.Fatalf("CompareSides dirlink: %v", err)
	}
	if string(local) != "target dir" || string(remote) != "target dir" {
		t.Errorf("dirlink sides = %q vs %q, want %q", local, remote, "target dir")
	}

	// Retarget the path with spaces and a single quote to a dangling target.
	if err := os.Remove(filepath.Join(dir, special)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing 'target' dir", filepath.Join(dir, special)); err != nil {
		t.Fatal(err)
	}
	local, remote, _, _, err = r.CompareSides("index", "", special)
	if err != nil {
		t.Fatalf("CompareSides special path symlink: %v", err)
	}
	if string(local) != "target dir/inside.txt" || string(remote) != "missing 'target' dir" {
		t.Errorf("special symlink sides = %q vs %q, want %q vs %q", local, remote, "target dir/inside.txt", "missing 'target' dir")
	}

	// Verify the Worktree() executor handles a symlink pointing at a directory.
	wx := &recordingExecutor{blobs: map[string][]byte{}, Dir: dir}
	_, remote, _, _, err = New(wx).CompareSides("", "", "dirlink")
	if err != nil {
		t.Fatalf("Worktree() dirlink: %v", err)
	}
	if string(remote) != "target dir" {
		t.Errorf("Worktree() dirlink = %q, want %q", remote, "target dir")
	}

	// Verify a plain file over SSH sends one shell command and no git probe.
	sh := &shellExecutor{out: []byte("plain content\n")}
	data, err := (&Repo{Exec: sh}).worktreeFile("sub dir/it's plain.txt")
	if err != nil {
		t.Fatalf("ssh plain file: %v", err)
	}
	if string(data) != "plain content\n" {
		t.Errorf("ssh plain file = %q, want %q", data, "plain content\n")
	}
	quoted := remoteJoin("/srv/app", "sub dir/it's plain.txt")
	wantCmd := "if [ -L " + quoted + " ]; then readlink -n -- " + quoted + "; else cat -- " + quoted + "; fi"
	if sh.command != wantCmd {
		t.Errorf("ssh command =\n  %s\nwant\n  %s", sh.command, wantCmd)
	}
}

// A submodule whose path contains spaces compares its pins on the commit,
// index, working-tree, and deinitialized sides, while a regular parent
// directory containing that submodule never borrows the nested submodule's pin.
func TestExternalToolFixSubmoduleSpacedPathAndParentDir(t *testing.T) {
	sub := initRepo(t)
	gitCommitFileAt(t, sub, "x.txt", "x\n", "sub commit 1")
	first := strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))
	writeFile(t, sub, "x.txt", "x\ny\n")
	gitRun(t, sub, "commit", "-q", "-am", "sub commit 2")
	second := strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))

	parent := initRepo(t)
	gitCommitFileAt(t, parent, "main.txt", "m\n", "main commit")
	subPath := "dir with space/sub mod"
	gitRun(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, subPath)
	gitRun(t, parent, "-C", subPath, "checkout", "-q", first)
	gitRun(t, parent, "add", subPath)
	gitRun(t, parent, "commit", "-q", "-m", "add spaced submodule")

	r := New(&LocalExecutor{Dir: parent})

	// Stage a bump to second while leaving the working tree on first.
	gitRun(t, parent, "-C", subPath, "checkout", "-q", second)
	gitRun(t, parent, "add", subPath)
	gitRun(t, parent, "-C", subPath, "checkout", "-q", first)

	// HEAD vs index matches git diff --ext-diff --cached.
	capture := t.TempDir()
	runExtDiffCapture(t, parent, capture, "--cached", "--", subPath)
	local, remote, _, _, err := r.CompareSides("", "index", subPath)
	if err != nil {
		t.Fatalf("CompareSides staged spaced submodule: %v", err)
	}
	if string(local) != readCapture(t, capture, "left") || string(remote) != readCapture(t, capture, "right") {
		t.Errorf("staged spaced submodule = %q vs %q, want %q vs %q", local, remote, subprojectLine(first), subprojectLine(second))
	}

	// Index vs working tree matches git diff --ext-diff.
	captureWT := t.TempDir()
	runExtDiffCapture(t, parent, captureWT, "--", subPath)
	local, remote, _, _, err = r.CompareSides("index", "", subPath)
	if err != nil {
		t.Fatalf("CompareSides worktree spaced submodule: %v", err)
	}
	if string(local) != readCapture(t, captureWT, "left") || string(remote) != readCapture(t, captureWT, "right") {
		t.Errorf("worktree spaced submodule = %q vs %q, want %q vs %q", local, remote, subprojectLine(second), subprojectLine(first))
	}

	// A regular directory that merely contains a submodule must fail as an
	// unreadable directory, never return the nested submodule's pin.
	if gotL, gotR, _, _, derr := r.CompareSides("index", "", "dir with space"); derr == nil {
		t.Fatalf("CompareSides on regular parent directory succeeded with %q vs %q, want error", gotL, gotR)
	}
	if gotL, gotR, _, _, derr := r.CompareSides("HEAD", "HEAD", "dir with space"); derr == nil {
		t.Fatalf("CompareSides revision on regular parent directory succeeded with %q vs %q, want error", gotL, gotR)
	}

	// Deinitialized spaced submodule falls back to the index pin.
	gitRun(t, parent, "-c", "protocol.file.allow=always", "submodule", "deinit", "-q", "-f", subPath)
	_, remote, _, _, err = r.CompareSides("index", "", subPath)
	if err != nil {
		t.Fatalf("CompareSides deinitialized spaced submodule: %v", err)
	}
	if string(remote) != subprojectLine(second) {
		t.Errorf("deinitialized spaced submodule = %q, want %q", remote, subprojectLine(second))
	}
}
