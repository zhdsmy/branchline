package git

// Edge-case coverage for the submodule git-layer helpers: spaces and non-ASCII
// paths, unborn HEAD, detached HEAD, in-progress merge conflicts, and failure
// paths across SubmoduleFolder, SubmoduleAdd, SubmoduleAddAt, SubmoduleInit,
// SubmoduleSync, SubmoduleDeinit, and SubmoduleStateOf.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func submoduleEdgeSource(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, src, "init", "-q", "-b", "main")
	gitRun(t, src, "config", "user.name", "Ada")
	gitRun(t, src, "config", "user.email", "ada@example.com")
	writeFile(t, src, "lib.txt", "lib one\n")
	gitRun(t, src, "add", "lib.txt")
	gitRun(t, src, "commit", "-q", "-m", "lib one")
	return src
}

func isolateGitFileProtocol(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
}

func TestSubmoduleEdges(t *testing.T) {
	// Spaced and non-ASCII paths work across SubmoduleFolder, SubmoduleAddAt,
	// SubmoduleStateOf, SubmoduleInit, SubmoduleSync, and SubmoduleDeinit.
	t.Run("SpacedAndNonASCIIPath", func(t *testing.T) {
		isolateGitFileProtocol(t)
		const subPath = "vendor/my lib café"
		if got := SubmoduleFolder("https://example.invalid/team/my lib café.git", ""); got != "my lib café" {
			t.Fatalf("SubmoduleFolder(non-ASCII url) = %q, want %q", got, "my lib café")
		}
		if got := SubmoduleFolder("https://example.invalid/team/lib.git", "vendor/my café/"); got != "vendor/my café/lib" {
			t.Fatalf("SubmoduleFolder(non-ASCII folder) = %q, want %q", got, "vendor/my café/lib")
		}

		src := submoduleEdgeSource(t, "src lib café")
		moved := submoduleEdgeSource(t, "moved lib café")
		super := initRepo(t)
		writeFile(t, super, "main.txt", "main\n")
		gitRun(t, super, "add", "main.txt")
		gitRun(t, super, "commit", "-q", "-m", "base")

		r := New(&LocalExecutor{Dir: super})
		if err := r.SubmoduleAddAt(src, subPath, false); err != nil {
			t.Fatalf("SubmoduleAddAt spaced non-ASCII: %v", err)
		}
		gitRun(t, super, "commit", "-q", "-m", "add spaced non-ASCII submodule")

		st, err := r.SubmoduleStateOf(subPath)
		if err != nil {
			t.Fatalf("SubmoduleStateOf clean: %v", err)
		}
		if !st.CheckedOut() || st.Recorded == "" || st.Head != st.Recorded || st.Ahead != 0 || st.Behind != 0 || st.Uncommitted != 0 {
			t.Fatalf("SubmoduleStateOf clean = %+v, want checked-out in-step clean", st)
		}

		// Ahead commit and untracked file inside the spaced non-ASCII path.
		subDir := filepath.Join(super, filepath.FromSlash(subPath))
		gitRun(t, subDir, "commit", "-q", "--allow-empty", "-m", "ahead one")
		writeFile(t, subDir, "note.txt", "keep bytes\n")
		st, err = r.SubmoduleStateOf(subPath)
		if err != nil {
			t.Fatalf("SubmoduleStateOf dirty: %v", err)
		}
		if !st.CheckedOut() || st.Ahead != 1 || st.Uncommitted != 1 {
			t.Fatalf("SubmoduleStateOf dirty = %+v, want ahead=1 uncommitted=1", st)
		}

		// Init on an already-registered, checked-out, dirty submodule is a
		// harmless no-op that leaves working-tree files intact.
		if err := r.SubmoduleInit(subPath); err != nil {
			t.Fatalf("SubmoduleInit on checked-out dirty submodule: %v", err)
		}
		requireFileBytes(t, filepath.Join(subDir, "note.txt"), []byte("keep bytes\n"))

		// Sync updates both the superproject config and the submodule's remote.
		gitRun(t, super, "config", "--file", ".gitmodules", "submodule."+subPath+".url", moved)
		if err := r.SubmoduleSync(subPath); err != nil {
			t.Fatalf("SubmoduleSync spaced non-ASCII: %v", err)
		}
		if got := gitRevParse(t, super, "config", "--get", "submodule."+subPath+".url"); got != moved {
			t.Fatalf("super config url = %q, want %q", got, moved)
		}
		if got := gitRevParse(t, subDir, "config", "--get", "remote.origin.url"); got != moved {
			t.Fatalf("submodule origin url = %q, want %q", got, moved)
		}

		// Deinit without force refuses and preserves the untracked file;
		// forced deinit empties the directory and SubmoduleStateOf reports not
		// checked out; SubmoduleInit then re-registers without checking out.
		if err := r.SubmoduleDeinit(subPath, false); err == nil {
			t.Fatal("SubmoduleDeinit without force succeeded on dirty non-ASCII submodule")
		}
		requireFileBytes(t, filepath.Join(subDir, "note.txt"), []byte("keep bytes\n"))
		if err := r.SubmoduleDeinit(subPath, true); err != nil {
			t.Fatalf("forced SubmoduleDeinit spaced non-ASCII: %v", err)
		}
		requireFileGone(t, filepath.Join(subDir, "note.txt"))
		st, err = r.SubmoduleStateOf(subPath)
		if err != nil {
			t.Fatalf("SubmoduleStateOf after deinit: %v", err)
		}
		if st.CheckedOut() || st.Recorded == "" {
			t.Fatalf("SubmoduleStateOf after deinit = %+v, want not checked out with Recorded set", st)
		}
		if err := r.SubmoduleInit(subPath); err != nil {
			t.Fatalf("SubmoduleInit after deinit: %v", err)
		}
		if got := gitRevParse(t, super, "config", "--get", "submodule."+subPath+".url"); got != moved {
			t.Fatalf("super config url after re-init = %q, want %q", got, moved)
		}
		entries, err := os.ReadDir(subDir)
		if err != nil || len(entries) != 0 {
			t.Fatalf("re-init populated %q: entries=%d err=%v", subDir, len(entries), err)
		}
	})

	// Empty repository with unborn HEAD: SubmoduleAddAt, SubmoduleStateOf,
	// SubmoduleInit, SubmoduleSync, and SubmoduleDeinit behave safely without
	// requiring an initial commit.
	t.Run("EmptyRepoUnbornHEAD", func(t *testing.T) {
		isolateGitFileProtocol(t)
		src := submoduleEdgeSource(t, "unborn-src")
		moved := submoduleEdgeSource(t, "unborn-moved")
		super := initRepo(t) // no commits: HEAD is unborn

		r := New(&LocalExecutor{Dir: super})
		if err := r.SubmoduleAddAt(src, "lib", false); err != nil {
			t.Fatalf("SubmoduleAddAt on unborn HEAD: %v", err)
		}
		// HEAD is still unborn after staging the submodule.
		if err := exec.Command("git", "-C", super, "rev-parse", "--verify", "-q", "HEAD").Run(); err == nil {
			t.Fatal("SubmoduleAddAt unexpectedly created a commit on an unborn HEAD")
		}
		st, err := r.SubmoduleStateOf("lib")
		if err != nil {
			t.Fatalf("SubmoduleStateOf on unborn HEAD: %v", err)
		}
		if !st.CheckedOut() || st.Recorded == "" || st.Head != st.Recorded || st.Uncommitted != 0 {
			t.Fatalf("SubmoduleStateOf on unborn HEAD = %+v, want checked-out matching Recorded", st)
		}
		if err := r.SubmoduleInit("lib"); err != nil {
			t.Fatalf("SubmoduleInit on unborn HEAD: %v", err)
		}
		gitRun(t, super, "config", "--file", ".gitmodules", "submodule.lib.url", moved)
		if err := r.SubmoduleSync("lib"); err != nil {
			t.Fatalf("SubmoduleSync on unborn HEAD: %v", err)
		}
		if got := gitRevParse(t, filepath.Join(super, "lib"), "config", "--get", "remote.origin.url"); got != moved {
			t.Fatalf("remote.origin.url after sync on unborn HEAD = %q, want %q", got, moved)
		}
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("unforced SubmoduleDeinit succeeded for staged submodule on unborn HEAD")
		}
		requireFileBytes(t, filepath.Join(super, "lib", "lib.txt"), []byte("lib one\n"))
		if err := r.SubmoduleDeinit("lib", true); err != nil {
			t.Fatalf("forced SubmoduleDeinit on unborn HEAD: %v", err)
		}
		requireFileGone(t, filepath.Join(super, "lib", "lib.txt"))
	})

	// Detached HEAD superproject: add, state, init, sync, and deinit all work
	// identically without requiring a named branch.
	t.Run("DetachedHEAD", func(t *testing.T) {
		isolateGitFileProtocol(t)
		src := submoduleEdgeSource(t, "detached-src")
		moved := submoduleEdgeSource(t, "detached-moved")
		super := initRepo(t)
		writeFile(t, super, "main.txt", "main\n")
		gitRun(t, super, "add", "main.txt")
		gitRun(t, super, "commit", "-q", "-m", "base")
		gitRun(t, super, "checkout", "-q", "--detach", "HEAD")

		r := New(&LocalExecutor{Dir: super})
		if err := r.SubmoduleAddAt(src, "lib", false); err != nil {
			t.Fatalf("SubmoduleAddAt on detached HEAD: %v", err)
		}
		gitRun(t, super, "commit", "-q", "-m", "add lib on detached HEAD")

		st, err := r.SubmoduleStateOf("lib")
		if err != nil || !st.CheckedOut() || st.Head != st.Recorded {
			t.Fatalf("SubmoduleStateOf on detached HEAD = %+v, err=%v", st, err)
		}
		gitRun(t, super, "config", "--file", ".gitmodules", "submodule.lib.url", moved)
		if err := r.SubmoduleSync("lib"); err != nil {
			t.Fatalf("SubmoduleSync on detached HEAD: %v", err)
		}
		if got := gitRevParse(t, filepath.Join(super, "lib"), "config", "--get", "remote.origin.url"); got != moved {
			t.Fatalf("remote.origin.url after sync on detached HEAD = %q, want %q", got, moved)
		}
		gitRun(t, super, "add", ".gitmodules")
		gitRun(t, super, "commit", "-q", "-m", "record moved url")
		if err := r.SubmoduleDeinit("lib", false); err != nil {
			t.Fatalf("clean SubmoduleDeinit on detached HEAD: %v", err)
		}
		requireFileGone(t, filepath.Join(super, "lib", "lib.txt"))
		if err := r.SubmoduleInit("lib"); err != nil {
			t.Fatalf("SubmoduleInit on detached HEAD: %v", err)
		}
		if got := gitRevParse(t, super, "config", "--get", "submodule.lib.url"); got != moved {
			t.Fatalf("submodule.lib.url after init on detached HEAD = %q, want %q", got, moved)
		}
	})

	// Conflict in progress: both an unrelated file merge conflict and a
	// submodule gitlink conflict keep all submodule operations predictable and
	// safe (no accidental data loss).
	t.Run("ConflictInProgress", func(t *testing.T) {
		isolateGitFileProtocol(t)
		src := submoduleEdgeSource(t, "conflict-src")
		moved := submoduleEdgeSource(t, "conflict-moved")
		extraSrc := submoduleEdgeSource(t, "conflict-extra")
		super := initRepo(t)
		writeFile(t, super, "shared.txt", "base\n")
		gitRun(t, super, "add", "shared.txt")
		gitRun(t, super, "commit", "-q", "-m", "base")
		gitRun(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
		gitRun(t, super, "commit", "-q", "-m", "add lib")

		// Create an unrelated file merge conflict.
		gitRun(t, super, "checkout", "-q", "-b", "side")
		writeFile(t, super, "shared.txt", "side\n")
		gitRun(t, super, "add", "shared.txt")
		gitRun(t, super, "commit", "-q", "-m", "side edit")
		gitRun(t, super, "checkout", "-q", "main")
		writeFile(t, super, "shared.txt", "main\n")
		gitRun(t, super, "add", "shared.txt")
		gitRun(t, super, "commit", "-q", "-m", "main edit")
		mergeCmd := exec.Command("git", "-C", super, "merge", "side")
		if err := mergeCmd.Run(); err == nil {
			t.Fatal("expected merge conflict on shared.txt")
		}

		r := New(&LocalExecutor{Dir: super})
		st, err := r.SubmoduleStateOf("lib")
		if err != nil || !st.CheckedOut() || st.Head != st.Recorded {
			t.Fatalf("SubmoduleStateOf during unrelated conflict = %+v, err=%v", st, err)
		}
		if err := r.SubmoduleInit("lib"); err != nil {
			t.Fatalf("SubmoduleInit during unrelated conflict: %v", err)
		}
		gitRun(t, super, "config", "--file", ".gitmodules", "submodule.lib.url", moved)
		if err := r.SubmoduleSync("lib"); err != nil {
			t.Fatalf("SubmoduleSync during unrelated conflict: %v", err)
		}
		if got := gitRevParse(t, filepath.Join(super, "lib"), "config", "--get", "remote.origin.url"); got != moved {
			t.Fatalf("remote.origin.url after sync during conflict = %q, want %q", got, moved)
		}
		if err := r.SubmoduleAddAt(extraSrc, "extra", false); err != nil {
			t.Fatalf("SubmoduleAddAt during unrelated conflict: %v", err)
		}
		requireFileBytes(t, filepath.Join(super, "extra", "lib.txt"), []byte("lib one\n"))
		writeFile(t, filepath.Join(super, "lib"), "dirty.txt", "keep\n")
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("unforced SubmoduleDeinit succeeded on dirty submodule during conflict")
		}
		requireFileBytes(t, filepath.Join(super, "lib", "dirty.txt"), []byte("keep\n"))
		if err := os.Remove(filepath.Join(super, "lib", "dirty.txt")); err != nil {
			t.Fatal(err)
		}
		if err := r.SubmoduleDeinit("lib", false); err != nil {
			t.Fatalf("clean SubmoduleDeinit during unrelated conflict: %v", err)
		}
		// Unrelated conflict markers stay untouched.
		shared, err := os.ReadFile(filepath.Join(super, "shared.txt"))
		if err != nil || !strings.Contains(string(shared), "<<<<<<<") {
			t.Fatalf("shared.txt conflict damaged: %q err=%v", shared, err)
		}

		// Submodule gitlink conflict itself: SubmoduleStateOf still reads a
		// valid checked-out state, and unforced SubmoduleDeinit refuses.
		gitRun(t, super, "merge", "--abort")
		super2 := initRepo(t)
		writeFile(t, super2, "main.txt", "base\n")
		gitRun(t, super2, "add", "main.txt")
		gitRun(t, super2, "commit", "-q", "-m", "base")
		gitRun(t, super2, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
		gitRun(t, super2, "commit", "-q", "-m", "add lib")

		gitRun(t, super2, "checkout", "-q", "-b", "other")
		writeFile(t, filepath.Join(super2, "lib"), "lib.txt", "other branch\n")
		gitRun(t, filepath.Join(super2, "lib"), "add", "lib.txt")
		gitRun(t, filepath.Join(super2, "lib"), "commit", "-q", "-m", "other sub commit")
		gitRun(t, super2, "add", "lib")
		gitRun(t, super2, "commit", "-q", "-m", "bump lib on other")

		gitRun(t, super2, "checkout", "-q", "main")
		gitRun(t, super2, "submodule", "update", "-q", "--", "lib")
		writeFile(t, filepath.Join(super2, "lib"), "lib.txt", "main branch\n")
		gitRun(t, filepath.Join(super2, "lib"), "add", "lib.txt")
		gitRun(t, filepath.Join(super2, "lib"), "commit", "-q", "-m", "main sub commit")
		gitRun(t, super2, "add", "lib")
		gitRun(t, super2, "commit", "-q", "-m", "bump lib on main")

		if err := exec.Command("git", "-C", super2, "merge", "other").Run(); err == nil {
			t.Fatal("expected gitlink merge conflict on lib")
		}
		r2 := New(&LocalExecutor{Dir: super2})
		st2, err := r2.SubmoduleStateOf("lib")
		if err != nil || !st2.CheckedOut() || st2.Recorded == "" {
			t.Fatalf("SubmoduleStateOf on conflicted gitlink = %+v, err=%v", st2, err)
		}
		// With local modifications inside a conflicted submodule, unforced
		// deinit refuses and keeps the file intact.
		writeFile(t, filepath.Join(super2, "lib"), "local.txt", "keep\n")
		if err := r2.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("unforced SubmoduleDeinit succeeded on dirty conflicted gitlink")
		}
		requireFileBytes(t, filepath.Join(super2, "lib", "local.txt"), []byte("keep\n"))
		// When clean, unforced deinit empties the checkout while preserving
		// both .git/modules/lib and the unmerged gitlink stages in the index.
		if err := os.Remove(filepath.Join(super2, "lib", "local.txt")); err != nil {
			t.Fatal(err)
		}
		if err := r2.SubmoduleDeinit("lib", false); err != nil {
			t.Fatalf("clean SubmoduleDeinit on conflicted gitlink: %v", err)
		}
		if unmerged := strings.TrimSpace(gitOutput(t, super2, "ls-files", "-u", "--", "lib")); unmerged == "" {
			t.Fatal("deinit cleared unmerged gitlink stages for lib")
		}
		if _, err := os.Stat(filepath.Join(super2, ".git", "modules", "lib", "HEAD")); err != nil {
			t.Fatalf(".git/modules/lib missing after deinit during conflict: %v", err)
		}
	})

	// Explicit failure paths for each submodule git-layer function.
	t.Run("FailurePaths", func(t *testing.T) {
		isolateGitFileProtocol(t)
		super, r := deinitFixture(t)
		if err := r.SubmoduleAdd("", "x"); err == nil {
			t.Fatal("SubmoduleAdd accepted empty URL")
		}
		if err := r.SubmoduleAdd("https://example.invalid/lib.git", " "); err == nil {
			t.Fatal("SubmoduleAdd accepted empty path")
		}
		if err := r.SubmoduleAdd(filepath.Join(t.TempDir(), "does-not-exist"), "missing"); err == nil {
			t.Fatal("SubmoduleAdd accepted missing source repo")
		}
		if err := r.SubmoduleAddAt(" ", "x", false); err == nil {
			t.Fatal("SubmoduleAddAt accepted empty URL")
		}
		if err := r.SubmoduleAddAt("https://example.invalid/lib.git", ".", false); err == nil {
			t.Fatal("SubmoduleAddAt accepted '.' folder")
		}
		if err := r.SubmoduleDeinit(" ", false); err == nil {
			t.Fatal("SubmoduleDeinit accepted empty path")
		}
		if err := r.SubmoduleDeinit("no-such-submodule", false); err == nil {
			t.Fatal("SubmoduleDeinit accepted unknown path")
		}
		if err := r.SubmoduleInit("no-such-submodule"); err == nil {
			t.Fatal("SubmoduleInit accepted unknown path")
		}
		if err := r.SubmoduleSync("no-such-submodule"); err == nil {
			t.Fatal("SubmoduleSync accepted unknown path")
		}
		// Unknown path in a valid repo yields an unchecked-out state with no error.
		st, err := r.SubmoduleStateOf("no-such-submodule")
		if err != nil || st.CheckedOut() || st.Recorded != "" {
			t.Fatalf("SubmoduleStateOf(unknown) = %+v, err=%v", st, err)
		}
		// Non-repository directory causes SubmoduleStateOf to return an error.
		notRepo := New(&LocalExecutor{Dir: t.TempDir()})
		if _, err := notRepo.SubmoduleStateOf("lib"); err == nil {
			t.Fatal("SubmoduleStateOf succeeded outside a git repository")
		}
		// Original submodule stayed intact throughout the failed calls.
		requireFileBytes(t, filepath.Join(super, "lib", "lib.txt"), []byte("lib one\n"))
	})
}
