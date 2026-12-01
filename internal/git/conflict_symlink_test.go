package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

// conflictSymlinkHook wraps an Executor to run a one-shot hook before or after
// matching git commands, letting tests deterministically trigger working-tree
// changes between verifyConflictIdentity and the file read.
type conflictSymlinkHook struct {
	inner     Executor
	beforeRun func(args []string)
	afterRun  func(args []string)
	once      sync.Once
}

func (h *conflictSymlinkHook) Describe() string { return h.inner.Describe() }

func (h *conflictSymlinkHook) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if h.beforeRun != nil {
		h.beforeRun(args)
	}
	out, err := h.inner.Run(ctx, stdin, args...)
	if err == nil && h.afterRun != nil {
		h.afterRun(args)
	}
	return out, err
}

func (h *conflictSymlinkHook) triggerOnce(fn func()) { h.once.Do(fn) }

// conflictSymlinkLocalHook preserves Worktree() so localWorktreeRoot resolves
// to the repository directory on disk.
type conflictSymlinkLocalHook struct {
	*conflictSymlinkHook
	dir string
}

func (h *conflictSymlinkLocalHook) Worktree() string { return h.dir }

// conflictSymlinkSSHHook preserves RunShell and DirPath so worktreeFile and
// rejectWorktreeSymlink take their SSH branch.
type conflictSymlinkSSHHook struct {
	*conflictSymlinkHook
	ssh       *SSHExecutor
	failShell error
}

func (h *conflictSymlinkSSHHook) DirPath() string { return h.ssh.DirPath() }

func (h *conflictSymlinkSSHHook) RunShell(ctx context.Context, command string) ([]byte, error) {
	if h.failShell != nil {
		return nil, h.failShell
	}
	return h.ssh.RunShell(ctx, command)
}

func conflictSymlinkArgsContain(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func conflictSymlinkWrapExecutor(r *Repo, dir string, hook *conflictSymlinkHook) *Repo {
	hook.inner = r.Exec
	if ssh, ok := r.Exec.(*SSHExecutor); ok {
		return r.WithExecutor(&conflictSymlinkSSHHook{conflictSymlinkHook: hook, ssh: ssh})
	}
	return r.WithExecutor(&conflictSymlinkLocalHook{conflictSymlinkHook: hook, dir: dir})
}

// TestConflictSymlinkBoundaries checks symlink conflict inspection and Mark
// Resolved across repository boundaries: unborn HEAD, detached HEAD, paths and
// targets with spaces, single quotes and non-ASCII characters, maxBytes caps,
// directory replacement, and SSH shell read failures.
func TestConflictSymlinkBoundaries(t *testing.T) {
	t.Run("unborn HEAD", func(t *testing.T) {
		dir := t.TempDir()
		conflictSymlinkGitRun(t, dir, "init", "-q", "-b", "main")
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			if _, err := r.InspectConflict("f.txt", 0); !errors.Is(err, ErrConflictNotUnmerged) {
				t.Fatalf("unborn inspect err = %v, want ErrConflictNotUnmerged", err)
			}
			err := r.SafeMarkConflictResolved("f.txt", ConflictIdentity{Path: "f.txt"})
			if !errors.Is(err, ErrConflictNotUnmerged) {
				t.Fatalf("unborn mark resolved err = %v, want ErrConflictNotUnmerged", err)
			}
		})
	})

	t.Run("detached HEAD and non-ASCII spaced path and maxBytes", func(t *testing.T) {
		rel := "dir with space/链接 'café'.txt"
		setupDetached := func(t *testing.T, dir string) {
			t.Helper()
			if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
				if _, err := conflictSymlinkGit(t, dir, "merge", "--abort"); err != nil {
					t.Fatalf("merge --abort: %v", err)
				}
				conflictSymlinkGitRun(t, dir, "checkout", "-q", "--detach", "main")
				conflictSymlinkMerge(t, dir, "side")
				return
			}
			conflictSymlinkGitRun(t, dir, "init", "-q", "-b", "main")
			conflictSymlinkGitRun(t, dir, "config", "user.name", "Ada")
			conflictSymlinkGitRun(t, dir, "config", "user.email", "ada@example.com")
			conflictSymlinkGitRun(t, dir, "config", "commit.gpgsign", "false")
			conflictSymlinkWriteFile(t, dir, rel, "base\n")
			conflictSymlinkCommitAll(t, dir, "base")
			conflictSymlinkGitRun(t, dir, "checkout", "-q", "-b", "side")
			conflictSymlinkLink(t, dir, rel, "side '目标'.txt")
			conflictSymlinkCommitAll(t, dir, "side")
			conflictSymlinkGitRun(t, dir, "checkout", "-q", "main")
			conflictSymlinkLink(t, dir, rel, "main '目标'.txt")
			conflictSymlinkCommitAll(t, dir, "main")
			conflictSymlinkGitRun(t, dir, "checkout", "-q", "--detach", "main")
			conflictSymlinkMerge(t, dir, "side")
		}

		dir := t.TempDir()
		setupDetached(t, dir)
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			setupDetached(t, dir)
			target := "不存在的 'café' 目标.txt"
			conflictSymlinkLink(t, dir, rel, target)

			log := NewCommandLog()
			rlog := r.WithCommandLog(log)

			// maxBytes smaller than the link text flags TooLarge without running hash-object.
			capped, err := rlog.InspectConflict(rel, 4)
			if err != nil {
				t.Fatalf("capped inspect: %v", err)
			}
			if !capped.TooLarge || capped.WorktreeText != "" {
				t.Fatalf("capped inspect = {TooLarge:%v WorktreeText:%q}, want TooLarge with empty text", capped.TooLarge, capped.WorktreeText)
			}

			insp, err := rlog.InspectConflict(rel, 0)
			if err != nil {
				t.Fatalf("inspect: %v", err)
			}
			if insp.WorktreeMode != "120000" || insp.WorktreeText != target || insp.HasMarkers {
				t.Fatalf("inspect = {Mode:%q Text:%q Markers:%v}, want 120000 %q false", insp.WorktreeMode, insp.WorktreeText, insp.HasMarkers, target)
			}

			id := conflictSymlinkIdentity(t, rlog, rel)
			if err := rlog.SafeMarkConflictResolved(rel, id); err != nil {
				t.Fatalf("detached non-ASCII mark resolved: %v", err)
			}
			if n := conflictSymlinkHashObjects(log); n != 0 {
				t.Fatalf("hash-object ran %d times, want 0", n)
			}
			conflictSymlinkStagedLink(t, dir, rel, target)
		})
	})

	t.Run("symlink replaced by directory before read fails closed", func(t *testing.T) {
		dir := t.TempDir()
		conflictSymlinkEnsure(t, dir)
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			conflictSymlinkEnsure(t, dir)
			conflictSymlinkLink(t, dir, "f.txt", "target-main.txt")
			id := conflictSymlinkIdentity(t, r, "f.txt")
			indexBefore := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "f.txt")

			hook := &conflictSymlinkHook{}
			hook.afterRun = func(args []string) {
				if conflictSymlinkArgsContain(args, "ls-files") {
					hook.triggerOnce(func() {
						full := filepath.Join(dir, "f.txt")
						_ = os.Remove(full)
						_ = os.Mkdir(full, 0o755)
						_ = os.WriteFile(filepath.Join(full, "keep.txt"), []byte("untracked\n"), 0o644)
					})
				}
			}
			wrapped := conflictSymlinkWrapExecutor(r, dir, hook)
			if err := wrapped.SafeMarkConflictResolved("f.txt", id); err == nil {
				t.Fatal("mark resolved succeeded after symlink became a directory")
			}
			if data, err := os.ReadFile(filepath.Join(dir, "f.txt", "keep.txt")); err != nil || string(data) != "untracked\n" {
				t.Fatalf("directory content changed: %q %v", data, err)
			}
			if got := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "f.txt"); got != indexBefore {
				t.Fatalf("unmerged stages changed:\n got %q\nwant %q", got, indexBefore)
			}
			// Clean up the directory so the next subtest can merge --abort cleanly.
			_ = os.RemoveAll(filepath.Join(dir, "f.txt"))
		})
	})

	t.Run("SSH read failure on symlink fails closed", func(t *testing.T) {
		dir := t.TempDir()
		conflictSymlinkEnsure(t, dir)
		conflictSymlinkLink(t, dir, "f.txt", "target-main.txt")
		bin := filepath.Join(t.TempDir(), "ssh")
		if err := os.WriteFile(bin, []byte(fakeSSH), 0o755); err != nil {
			t.Fatal(err)
		}
		ssh := &SSHExecutor{Host: "devbox", Dir: dir, SSH: bin, NoMultiplex: true}
		r := New(ssh)
		id := conflictSymlinkIdentity(t, r, "f.txt")
		indexBefore := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "f.txt")

		failing := New(&conflictSymlinkSSHHook{
			conflictSymlinkHook: &conflictSymlinkHook{inner: ssh},
			ssh:                 ssh,
			failShell:           errors.New("injected shell failure"),
		})
		if err := failing.SafeMarkConflictResolved("f.txt", id); err == nil {
			t.Fatal("mark resolved succeeded despite SSH read failure")
		}
		if got := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "f.txt"); got != indexBefore {
			t.Fatalf("unmerged stages changed:\n got %q\nwant %q", got, indexBefore)
		}
		if target, err := os.Readlink(filepath.Join(dir, "f.txt")); err != nil || target != "target-main.txt" {
			t.Fatalf("symlink changed: %q %v", target, err)
		}
	})
}

// TestConflictSymlinkTypeSwapBetweenVerifyAndRead checks both directions of a
// concurrent type change between verifyConflictIdentity and the content read:
// a symlink replaced by a marked regular file is refused by the marker scan,
// and a regular file replaced by a symlink whose own target carries a conflict
// marker (pointing to a clean file) is refused with ErrConflictStateChanged
// before git add can stage unscanned link text.
func TestConflictSymlinkTypeSwapBetweenVerifyAndRead(t *testing.T) {
	t.Run("symlink becomes marked regular file", func(t *testing.T) {
		dir := t.TempDir()
		conflictSymlinkEnsure(t, dir)
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			conflictSymlinkEnsure(t, dir)
			conflictSymlinkLink(t, dir, "f.txt", "target-main.txt")
			id := conflictSymlinkIdentity(t, r, "f.txt")
			indexBefore := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "f.txt")

			marked := "<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n"
			hook := &conflictSymlinkHook{}
			hook.afterRun = func(args []string) {
				if conflictSymlinkArgsContain(args, "ls-files") {
					hook.triggerOnce(func() {
						full := filepath.Join(dir, "f.txt")
						_ = os.Remove(full)
						_ = os.WriteFile(full, []byte(marked), 0o644)
					})
				}
			}
			wrapped := conflictSymlinkWrapExecutor(r, dir, hook)
			err := wrapped.SafeMarkConflictResolved("f.txt", id)
			if !errors.Is(err, ErrConflictMarkersRemain) {
				t.Fatalf("err = %v, want ErrConflictMarkersRemain", err)
			}
			if got := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "f.txt"); got != indexBefore {
				t.Fatalf("unmerged stages changed:\n got %q\nwant %q", got, indexBefore)
			}
			if data, rerr := os.ReadFile(filepath.Join(dir, "f.txt")); rerr != nil || string(data) != marked {
				t.Fatalf("regular file changed: %q %v", data, rerr)
			}
		})
	})

	t.Run("regular file becomes symlink to marker-named clean file", func(t *testing.T) {
		dir := t.TempDir()
		conflictSymlinkEnsure(t, dir)
		markerName := "<<<<<<< HEAD"
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			conflictSymlinkEnsure(t, dir)
			conflictSymlinkWriteFile(t, dir, markerName, "clean target content\n")
			id := conflictSymlinkIdentity(t, r, "uu.txt")
			indexBefore := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "uu.txt")

			hook := &conflictSymlinkHook{}
			hook.beforeRun = func(args []string) {
				if conflictSymlinkArgsContain(args, "hash-object") {
					hook.triggerOnce(func() {
						conflictSymlinkLink(t, dir, "uu.txt", markerName)
					})
				}
			}
			wrapped := conflictSymlinkWrapExecutor(r, dir, hook)
			err := wrapped.SafeMarkConflictResolved("uu.txt", id)
			if !errors.Is(err, ErrConflictStateChanged) {
				t.Fatalf("err = %v, want ErrConflictStateChanged", err)
			}
			if got := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "uu.txt"); got != indexBefore {
				t.Fatalf("unmerged stages changed:\n got %q\nwant %q", got, indexBefore)
			}
			if target, lerr := os.Readlink(filepath.Join(dir, "uu.txt")); lerr != nil || target != markerName {
				t.Fatalf("symlink changed: %q %v", target, lerr)
			}
		})

		// Plain custom Executor without Worktree() or RunShell() takes the
		// git status fallback in rejectWorktreeSymlink and must refuse too.
		conflictSymlinkEnsure(t, dir)
		conflictSymlinkWriteFile(t, dir, markerName, "clean target content\n")
		base := New(&LocalExecutor{Dir: dir, NoGlobalConfig: true})
		id := conflictSymlinkIdentity(t, base, "uu.txt")
		indexBefore := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "uu.txt")
		plainHook := &conflictSymlinkHook{inner: base.Exec}
		plainHook.beforeRun = func(args []string) {
			if conflictSymlinkArgsContain(args, "hash-object") {
				plainHook.triggerOnce(func() {
					conflictSymlinkLink(t, dir, "uu.txt", markerName)
				})
			}
		}
		err := New(plainHook).SafeMarkConflictResolved("uu.txt", id)
		if !errors.Is(err, ErrConflictStateChanged) {
			t.Fatalf("plain executor err = %v, want ErrConflictStateChanged", err)
		}
		if got := conflictSymlinkGitOut(t, dir, "ls-files", "--stage", "--", "uu.txt"); got != indexBefore {
			t.Fatalf("plain executor changed unmerged stages:\n got %q\nwant %q", got, indexBefore)
		}
	})
}

// TestConflictSymlinkLoopbackSSH exercises symlink conflict inspection and
// Mark Resolved over a real loopback sshd connection: marker-containing target
// files, dangling non-ASCII links on a detached HEAD, marker-carrying link
// text refusal, regular-to-symlink swap refusal, and ordinary regular file
// marker refusal.
func TestConflictSymlinkLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	dir := t.TempDir()
	conflictSymlinkEnsure(t, dir)

	ex := srv.executor(t, dir)
	r := New(ex)

	// 1. Retargeted symlink pointing to a file full of conflict markers.
	conflictSymlinkWriteFile(t, dir, "marked.txt", "<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n")
	conflictSymlinkLink(t, dir, "f.txt", "marked.txt")

	log := NewCommandLog()
	rlog := r.WithCommandLog(log)
	insp, err := rlog.InspectConflict("f.txt", 0)
	if err != nil {
		t.Fatalf("loopback inspect: %v", err)
	}
	if insp.WorktreeMode != "120000" || insp.WorktreeText != "marked.txt" || insp.HasMarkers {
		t.Fatalf("loopback inspect = {Mode:%q Text:%q Markers:%v}, want 120000 marked.txt false", insp.WorktreeMode, insp.WorktreeText, insp.HasMarkers)
	}
	id := conflictSymlinkIdentity(t, rlog, "f.txt")
	if err := rlog.SafeMarkConflictResolved("f.txt", id); err != nil {
		t.Fatalf("loopback mark resolved: %v", err)
	}
	if n := conflictSymlinkHashObjects(log); n != 0 {
		t.Fatalf("loopback hash-object ran %d times for symlink, want 0", n)
	}
	conflictSymlinkStagedLink(t, dir, "f.txt", "marked.txt")

	// 2. Link whose own target string carries a conflict marker is refused.
	conflictSymlinkEnsure(t, dir)
	conflictSymlinkLink(t, dir, "f.txt", "<<<<<<< HEAD\nrest")
	id = conflictSymlinkIdentity(t, r, "f.txt")
	if err := r.SafeMarkConflictResolved("f.txt", id); !errors.Is(err, ErrConflictMarkersRemain) {
		t.Fatalf("loopback marker-text link err = %v, want ErrConflictMarkersRemain", err)
	}
	if out := conflictSymlinkGitOut(t, dir, "ls-files", "-u"); !strings.Contains(out, "f.txt") {
		t.Fatalf("loopback refused marker-text link staged f.txt: %q", out)
	}

	// 3. Regular conflicted file still refused via hash-object, and swapping it
	// to a marker-named symlink before read is refused with ErrConflictStateChanged.
	uuID := conflictSymlinkIdentity(t, r, "uu.txt")
	if err := r.SafeMarkConflictResolved("uu.txt", uuID); !errors.Is(err, ErrConflictMarkersRemain) {
		t.Fatalf("loopback regular file err = %v, want ErrConflictMarkersRemain", err)
	}
	markerName := "<<<<<<< HEAD"
	conflictSymlinkWriteFile(t, dir, markerName, "clean\n")
	swapHook := &conflictSymlinkHook{}
	swapHook.beforeRun = func(args []string) {
		if conflictSymlinkArgsContain(args, "hash-object") {
			swapHook.triggerOnce(func() {
				conflictSymlinkLink(t, dir, "uu.txt", markerName)
			})
		}
	}
	swapRepo := conflictSymlinkWrapExecutor(r, dir, swapHook)
	if err := swapRepo.SafeMarkConflictResolved("uu.txt", uuID); !errors.Is(err, ErrConflictStateChanged) {
		t.Fatalf("loopback regular->symlink swap err = %v, want ErrConflictStateChanged", err)
	}
	if out := conflictSymlinkGitOut(t, dir, "ls-files", "-u"); !strings.Contains(out, "uu.txt") {
		t.Fatalf("loopback swap staged uu.txt: %q", out)
	}

	// 4. Detached HEAD with a dangling non-ASCII/spaced symlink path and target.
	dir2 := t.TempDir()
	rel := "dir with space/链接 'café'.txt"
	target := "不存在的 'café' 目标.txt"
	conflictSymlinkGitRun(t, dir2, "init", "-q", "-b", "main")
	conflictSymlinkGitRun(t, dir2, "config", "user.name", "Ada")
	conflictSymlinkGitRun(t, dir2, "config", "user.email", "ada@example.com")
	conflictSymlinkGitRun(t, dir2, "config", "commit.gpgsign", "false")
	conflictSymlinkWriteFile(t, dir2, rel, "base\n")
	conflictSymlinkCommitAll(t, dir2, "base")
	conflictSymlinkGitRun(t, dir2, "checkout", "-q", "-b", "side")
	conflictSymlinkLink(t, dir2, rel, "side.txt")
	conflictSymlinkCommitAll(t, dir2, "side")
	conflictSymlinkGitRun(t, dir2, "checkout", "-q", "main")
	conflictSymlinkLink(t, dir2, rel, "main.txt")
	conflictSymlinkCommitAll(t, dir2, "main")
	conflictSymlinkGitRun(t, dir2, "checkout", "-q", "--detach", "main")
	conflictSymlinkMerge(t, dir2, "side")
	conflictSymlinkLink(t, dir2, rel, target)

	log2 := NewCommandLog()
	r2 := New(srv.executor(t, dir2)).WithCommandLog(log2)
	insp2, err := r2.InspectConflict(rel, 0)
	if err != nil {
		t.Fatalf("loopback dangling inspect: %v", err)
	}
	if insp2.WorktreeText != target || insp2.HasMarkers {
		t.Fatalf("loopback dangling inspect = {Text:%q Markers:%v}, want %q false", insp2.WorktreeText, insp2.HasMarkers, target)
	}
	id2 := conflictSymlinkIdentity(t, r2, rel)
	if err := r2.SafeMarkConflictResolved(rel, id2); err != nil {
		t.Fatalf("loopback dangling mark resolved: %v", err)
	}
	if n := conflictSymlinkHashObjects(log2); n != 0 {
		t.Fatalf("loopback dangling hash-object ran %d times, want 0", n)
	}
	conflictSymlinkStagedLink(t, dir2, rel, target)
}
