package git

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// conflictSymlinkGit runs git in dir. args carry the author's isolated
// configuration so the fixture does not depend on the user's settings.
func conflictSymlinkGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "--literal-pathspecs"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func conflictSymlinkGitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := conflictSymlinkGit(t, dir, args...); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func conflictSymlinkGitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := conflictSymlinkGit(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// conflictSymlinkMerge runs a merge that must conflict.
func conflictSymlinkMerge(t *testing.T, dir, branch string) {
	t.Helper()
	out, err := conflictSymlinkGit(t, dir, "merge", "--no-edit", branch)
	if err == nil || !strings.Contains(out, "CONFLICT") {
		t.Fatalf("merge %s: expected conflicts, err=%v\n%s", branch, err, out)
	}
}

func conflictSymlinkWriteFile(t *testing.T, dir, name, body string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// conflictSymlinkLink replaces path with a symlink to target.
func conflictSymlinkLink(t *testing.T, dir, path, target string) {
	t.Helper()
	full := filepath.Join(dir, path)
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

func conflictSymlinkCommitAll(t *testing.T, dir, message string) {
	t.Helper()
	conflictSymlinkGitRun(t, dir, "add", "-A")
	conflictSymlinkGitRun(t, dir, "commit", "-q", "-m", message)
}

// conflictSymlinkEnsure leaves dir a freshly built conflicted merge, whether
// dir is empty or the conflict of a previous run was already resolved: the
// both-executor harness runs local and ssh against the same directory, so the
// second executor needs the conflict recreated. f.txt is a regular file at
// the base and a symbolic link to a different target on each side, uu.txt an
// ordinary both-modified conflict, both in one merge.
func conflictSymlinkEnsure(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		// The previous executor resolved the conflicts. Abortion is the
		// documented way back regardless of how far the resolution went; the
		// reset covers anything the abort already cleaned.
		if _, err := conflictSymlinkGit(t, dir, "merge", "--abort"); err != nil {
			t.Fatalf("merge --abort: %v", err)
		}
		conflictSymlinkGitRun(t, dir, "reset", "--hard", "-q", "main")
		conflictSymlinkMerge(t, dir, "side")
		return
	}
	conflictSymlinkGitRun(t, dir, "init", "-q", "-b", "main")
	conflictSymlinkGitRun(t, dir, "config", "user.name", "Ada")
	conflictSymlinkGitRun(t, dir, "config", "user.email", "ada@example.com")
	conflictSymlinkGitRun(t, dir, "config", "commit.gpgsign", "false")
	conflictSymlinkWriteFile(t, dir, "f.txt", "base\n")
	conflictSymlinkWriteFile(t, dir, "uu.txt", "base\n")
	conflictSymlinkCommitAll(t, dir, "base")
	conflictSymlinkGitRun(t, dir, "checkout", "-q", "-b", "side")
	conflictSymlinkLink(t, dir, "f.txt", "target-side.txt")
	conflictSymlinkWriteFile(t, dir, "uu.txt", "side\n")
	conflictSymlinkCommitAll(t, dir, "side")
	conflictSymlinkGitRun(t, dir, "checkout", "-q", "main")
	conflictSymlinkLink(t, dir, "f.txt", "target-main.txt")
	conflictSymlinkWriteFile(t, dir, "uu.txt", "main\n")
	conflictSymlinkCommitAll(t, dir, "main")
	conflictSymlinkMerge(t, dir, "side")
	if out := conflictSymlinkGitOut(t, dir, "ls-files", "-u"); !strings.Contains(out, "f.txt") || !strings.Contains(out, "uu.txt") {
		t.Fatalf("fixture: unmerged entries missing f.txt or uu.txt: %q", out)
	}
}

// conflictSymlinkIdentity reads the conflict identity of path or fails.
func conflictSymlinkIdentity(t *testing.T, r *Repo, path string) ConflictIdentity {
	t.Helper()
	st, err := r.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	id, ok := st.ConflictIdentity(path)
	if !ok {
		t.Fatalf("%s is not unmerged: %+v", path, st.Conflicts)
	}
	return id
}

// conflictSymlinkHashObjects counts the git hash-object invocations the log
// recorded: a symlink resolution must never write the working tree through
// the object store, while a regular file still does.
func conflictSymlinkHashObjects(l *CommandLog) int {
	records, _ := l.Snapshot()
	n := 0
	for _, rec := range records {
		for _, a := range rec.Args {
			if a == "hash-object" {
				n++
				break
			}
		}
	}
	return n
}

// conflictSymlinkStagedLink verifies path has exactly one index entry: stage
// zero, mode 120000, a blob whose content is wantText, and no unmerged entry
// left. The worktree file must still be a symlink to the same target.
func conflictSymlinkStagedLink(t *testing.T, dir, path, wantText string) {
	t.Helper()
	lines := strings.Split(strings.TrimRight(conflictSymlinkGitOut(t, dir, "ls-files", "-s", "--", path), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("%s index entries = %q, want exactly one staged entry", path, lines)
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 3 || fields[0] != "120000" || fields[2] != "0" {
		t.Fatalf("%s index entry %q, want mode 120000 stage 0", path, lines[0])
	}
	if blob := conflictSymlinkGitOut(t, dir, "cat-file", "-p", fields[1]); blob != wantText {
		t.Fatalf("%s staged blob = %q, want link text %q", path, blob, wantText)
	}
	if out := conflictSymlinkGitOut(t, dir, "ls-files", "-u"); strings.Contains(out, path) {
		t.Fatalf("%s still unmerged: %q", path, out)
	}
	target, err := os.Readlink(filepath.Join(dir, path))
	if err != nil {
		t.Fatalf("%s is no longer a symlink: %v", path, err)
	}
	if target != wantText {
		t.Fatalf("%s target = %q, want %q — the link itself changed", path, target, wantText)
	}
}

// TestConflictSymlinkMarkResolvedMarkerTarget checks that retargeting the
// conflicted symlink at a file full of conflict markers is a valid
// resolution: the scan reads the link text, not the target file, so Mark
// Resolved stages the link as mode 120000 with its own bytes.
func TestConflictSymlinkMarkResolvedMarkerTarget(t *testing.T) {
	dir := t.TempDir()
	conflictSymlinkEnsure(t, dir)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		conflictSymlinkEnsure(t, dir)
		// The user resolves by pointing the link at a file whose content is
		// nothing but conflict markers.
		conflictSymlinkWriteFile(t, dir, "marked.txt", "<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n")
		conflictSymlinkLink(t, dir, "f.txt", "marked.txt")

		log := NewCommandLog()
		rlog := r.WithCommandLog(log)
		id := conflictSymlinkIdentity(t, rlog, "f.txt")
		if err := rlog.SafeMarkConflictResolved("f.txt", id); err != nil {
			t.Fatalf("mark resolved of a retargeted link: %v", err)
		}
		if n := conflictSymlinkHashObjects(log); n != 0 {
			t.Fatalf("hash-object ran %d times for a symlink, want 0", n)
		}
		conflictSymlinkStagedLink(t, dir, "f.txt", "marked.txt")
	})
}

// TestConflictSymlinkMarkResolvedDangling checks that a dangling symlink
// resolves the same way: the target does not exist, but git add stages the
// link itself, so the missing file never enters the read.
func TestConflictSymlinkMarkResolvedDangling(t *testing.T) {
	dir := t.TempDir()
	conflictSymlinkEnsure(t, dir)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		conflictSymlinkEnsure(t, dir)
		conflictSymlinkLink(t, dir, "f.txt", "missing-target.txt")

		log := NewCommandLog()
		rlog := r.WithCommandLog(log)
		id := conflictSymlinkIdentity(t, rlog, "f.txt")
		if err := rlog.SafeMarkConflictResolved("f.txt", id); err != nil {
			t.Fatalf("mark resolved of a dangling link: %v", err)
		}
		if n := conflictSymlinkHashObjects(log); n != 0 {
			t.Fatalf("hash-object ran %d times for a dangling symlink, want 0", n)
		}
		conflictSymlinkStagedLink(t, dir, "f.txt", "missing-target.txt")
	})
}

// TestConflictSymlinkMarkResolvedMarkerTextRefused checks the marker scan
// reads the link text itself: a link whose own target string carries a
// conflict marker is refused, exactly like a regular file would be.
func TestConflictSymlinkMarkResolvedMarkerTextRefused(t *testing.T) {
	dir := t.TempDir()
	conflictSymlinkEnsure(t, dir)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		conflictSymlinkEnsure(t, dir)
		conflictSymlinkLink(t, dir, "f.txt", "<<<<<<< HEAD\nrest")

		log := NewCommandLog()
		rlog := r.WithCommandLog(log)
		id := conflictSymlinkIdentity(t, rlog, "f.txt")
		err := rlog.SafeMarkConflictResolved("f.txt", id)
		if !errors.Is(err, ErrConflictMarkersRemain) {
			t.Fatalf("err %v, want ErrConflictMarkersRemain", err)
		}
		if n := conflictSymlinkHashObjects(log); n != 0 {
			t.Fatalf("hash-object ran %d times for a symlink, want 0", n)
		}
		target, lerr := os.Readlink(filepath.Join(dir, "f.txt"))
		if lerr != nil || target != "<<<<<<< HEAD\nrest" {
			t.Fatalf("the refused write touched the link: target %q err %v", target, lerr)
		}
		if out := conflictSymlinkGitOut(t, dir, "ls-files", "-u"); !strings.Contains(out, "f.txt") {
			t.Fatalf("the refused write staged f.txt: %q", out)
		}
	})
}

// TestConflictSymlinkInspectReadsLinkText checks the conflict view reads the
// working tree side of a symlink as its link text: the target file's content
// — conflict markers included — never enters the view, and a dangling link
// inspects the same.
func TestConflictSymlinkInspectReadsLinkText(t *testing.T) {
	dir := t.TempDir()
	conflictSymlinkEnsure(t, dir)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		conflictSymlinkEnsure(t, dir)
		conflictSymlinkWriteFile(t, dir, "marked.txt", "<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n")
		conflictSymlinkLink(t, dir, "f.txt", "marked.txt")

		log := NewCommandLog()
		rlog := r.WithCommandLog(log)
		insp, err := rlog.InspectConflict("f.txt", 0)
		if err != nil {
			t.Fatalf("inspect: %v", err)
		}
		if insp.WorktreeMode != "120000" {
			t.Fatalf("fixture: worktree mode %q, want 120000", insp.WorktreeMode)
		}
		if insp.WorktreeText != "marked.txt" {
			t.Fatalf("worktree text %q, want the link text %q", insp.WorktreeText, "marked.txt")
		}
		if insp.HasMarkers {
			t.Fatal("the target file's conflict markers leaked into the link inspection")
		}
		if len(insp.Hunks) != 0 {
			t.Fatalf("hunks of bare link text %+v, want none", insp.Hunks)
		}
		if insp.Binary || insp.TooLarge {
			t.Fatalf("flags binary=%v large=%v, want both false", insp.Binary, insp.TooLarge)
		}
		if n := conflictSymlinkHashObjects(log); n != 0 {
			t.Fatalf("hash-object ran %d times inspecting a symlink, want 0", n)
		}

		conflictSymlinkLink(t, dir, "f.txt", "missing-target.txt")
		dangling, err := rlog.InspectConflict("f.txt", 0)
		if err != nil {
			t.Fatalf("dangling inspect: %v", err)
		}
		if dangling.WorktreeText != "missing-target.txt" || dangling.HasMarkers {
			t.Fatalf("dangling worktree text %q markers %v, want the link text", dangling.WorktreeText, dangling.HasMarkers)
		}
	})
}

// TestConflictSymlinkRegularFileStillScanned is the control: a regular file
// with conflict markers is still refused through the hash-object read, so the
// symlink handling changed nothing for ordinary conflicts.
func TestConflictSymlinkRegularFileStillScanned(t *testing.T) {
	dir := t.TempDir()
	conflictSymlinkEnsure(t, dir)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		conflictSymlinkEnsure(t, dir)

		log := NewCommandLog()
		rlog := r.WithCommandLog(log)
		id := conflictSymlinkIdentity(t, rlog, "uu.txt")
		err := rlog.SafeMarkConflictResolved("uu.txt", id)
		if !errors.Is(err, ErrConflictMarkersRemain) {
			t.Fatalf("err %v, want ErrConflictMarkersRemain", err)
		}
		if n := conflictSymlinkHashObjects(log); n < 1 {
			t.Fatalf("hash-object ran %d times for a regular file, want at least 1", n)
		}
		if out := conflictSymlinkGitOut(t, dir, "ls-files", "-u"); !strings.Contains(out, "uu.txt") {
			t.Fatalf("the refused write staged uu.txt: %q", out)
		}
	})
}
