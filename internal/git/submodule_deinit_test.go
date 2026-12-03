package git

// SubmoduleDeinit without force must pass git's refusal through instead of
// retrying with --force: a submodule holding changes, untracked files or a
// freshly staged addition keeps every byte of them when the caller did not
// ask to discard. With force the working tree goes. A submodule whose git
// directory lives inside its own working tree keeps its local commits —
// either because deinit migrates the directory into .git/modules first, or
// because git refuses and nothing moves.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// deinitFixture builds a superproject with one committed submodule at path
// lib cloned from a source with one commit, and returns the superproject's
// directory and its Repo. The file transport of the fixture's own clone is
// permitted through the test process environment, never a config file.
func deinitFixture(t *testing.T) (string, *Repo) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	src := initRepo(t)
	writeFile(t, src, "lib.txt", "lib one\n")
	gitRun(t, src, "add", "lib.txt")
	gitRun(t, src, "commit", "-q", "-m", "lib one")
	super := initRepo(t)
	writeFile(t, super, "main.txt", "main\n")
	gitRun(t, super, "add", "main.txt")
	gitRun(t, super, "commit", "-q", "-m", "base")
	gitRun(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", src, "lib")
	gitRun(t, super, "commit", "-q", "-m", "add lib")
	return super, New(&LocalExecutor{Dir: super})
}

// gitRevParse is gitOutput of sshdiff_test.go with the trailing newline
// trimmed, for the commit ids this test compares.
func gitRevParse(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return strings.TrimSpace(gitOutput(t, dir, args...))
}

// requireFileBytes asserts the file at path holds exactly want.
func requireFileBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != string(want) {
		t.Fatalf("%s = %q, want exactly %q", path, got, want)
	}
}

// requireFileGone asserts nothing exists at path.
func requireFileGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s still exists (stat error %v)", path, err)
	}
}

func TestSubmoduleDeinit(t *testing.T) {
	// A tracked file changed inside the submodule: deinit without force
	// fails and passes git's refusal through, and neither the change nor
	// the file is touched. With force the change and the file go.
	t.Run("ModifiedFilesSurviveWithoutForce", func(t *testing.T) {
		super, r := deinitFixture(t)
		lib := filepath.Join(super, "lib")
		writeFile(t, lib, "lib.txt", "changed content\n")
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("deinit of a dirty submodule without force succeeded")
		}
		requireFileBytes(t, filepath.Join(lib, "lib.txt"), []byte("changed content\n"))
		if err := r.SubmoduleDeinit("lib", true); err != nil {
			t.Fatalf("forced deinit: %v", err)
		}
		requireFileGone(t, filepath.Join(lib, "lib.txt"))
	})

	// The byte-for-byte check of a surviving modification: the file keeps
	// exactly the bytes the test wrote, not the committed ones.
	t.Run("ModifiedBytesExactlyKept", func(t *testing.T) {
		super, r := deinitFixture(t)
		lib := filepath.Join(super, "lib")
		recorded := []byte(gitOutput(t, lib, "show", "HEAD:lib.txt"))
		changed := append(append([]byte(nil), recorded...), []byte("extra line\n")...)
		writeFile(t, lib, "lib.txt", string(changed))
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("deinit of a dirty submodule without force succeeded")
		}
		requireFileBytes(t, filepath.Join(lib, "lib.txt"), changed)
	})

	// Untracked files alone refuse the same way and survive byte for byte.
	t.Run("UntrackedFilesSurviveWithoutForce", func(t *testing.T) {
		super, r := deinitFixture(t)
		lib := filepath.Join(super, "lib")
		writeFile(t, lib, "notes.txt", "untracked bytes\x00with binary\n")
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("deinit of a submodule with untracked files without force succeeded")
		}
		requireFileBytes(t, filepath.Join(lib, "notes.txt"), []byte("untracked bytes\x00with binary\n"))
		if err := r.SubmoduleDeinit("lib", true); err != nil {
			t.Fatalf("forced deinit: %v", err)
		}
		requireFileGone(t, filepath.Join(lib, "notes.txt"))
		requireFileGone(t, filepath.Join(lib, "lib.txt"))
	})

	// A submodule added but not yet committed has the addition staged,
	// which git counts as a local modification: the unforced deinit fails
	// and the freshly cloned working tree survives.
	t.Run("NewlyAddedSurvivesWithoutForce", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		t.Setenv("GIT_CONFIG_COUNT", "1")
		t.Setenv("GIT_CONFIG_KEY_0", "protocol.file.allow")
		t.Setenv("GIT_CONFIG_VALUE_0", "always")
		src := initRepo(t)
		writeFile(t, src, "lib.txt", "lib one\n")
		gitRun(t, src, "add", "lib.txt")
		gitRun(t, src, "commit", "-q", "-m", "lib one")
		super := initRepo(t)
		writeFile(t, super, "main.txt", "main\n")
		gitRun(t, super, "add", "main.txt")
		gitRun(t, super, "commit", "-q", "-m", "base")
		r := New(&LocalExecutor{Dir: super})
		if err := r.SubmoduleAdd(src, "lib"); err != nil {
			t.Fatalf("submodule add: %v", err)
		}
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("deinit of a just-added submodule without force succeeded")
		}
		requireFileBytes(t, filepath.Join(super, "lib", "lib.txt"), []byte("lib one\n"))
		if err := r.SubmoduleDeinit("lib", true); err != nil {
			t.Fatalf("forced deinit: %v", err)
		}
		requireFileGone(t, filepath.Join(super, "lib", "lib.txt"))
	})

	// A submodule whose git directory is its own .git directory — not the
	// .git file of one cloned through the superproject — is deinitialized
	// with force after one local commit lands on no branch. Either git
	// migrates the git directory into .git/modules first, and the commit
	// is reachable there, or git refuses and the working tree stands
	// untouched. The one outcome that must never happen is the commit
	// disappearing.
	t.Run("EmbeddedGitDirKeepsLocalCommits", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		super := initRepo(t)
		writeFile(t, super, "main.txt", "main\n")
		gitRun(t, super, "add", "main.txt")
		gitRun(t, super, "commit", "-q", "-m", "base")
		lib := filepath.Join(super, "lib")
		if err := os.Mkdir(lib, 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, lib, "init", "-q", "-b", "main")
		gitRun(t, lib, "config", "user.name", "Ada")
		gitRun(t, lib, "config", "user.email", "ada@example.com")
		writeFile(t, lib, "emb.txt", "embedded one\n")
		gitRun(t, lib, "add", "emb.txt")
		gitRun(t, lib, "commit", "-q", "-m", "embedded one")
		embeddedHead := gitRevParse(t, lib, "rev-parse", "HEAD")
		gitRun(t, super, "config", "--file", ".gitmodules", "submodule.lib.path", "lib")
		gitRun(t, super, "config", "--file", ".gitmodules", "submodule.lib.url", "https://example.invalid/lib.git")
		gitRun(t, super, "add", ".gitmodules")
		gitRun(t, super, "update-index", "--add", "--cacheinfo", "160000,"+embeddedHead+",lib")
		gitRun(t, super, "commit", "-q", "-m", "record lib")
		if info, err := os.Stat(filepath.Join(lib, ".git")); err != nil || !info.IsDir() {
			t.Fatalf("the fixture's submodule has no embedded git directory: %v", err)
		}
		r := New(&LocalExecutor{Dir: super})
		err := r.SubmoduleDeinit("lib", true)
		modules := filepath.Join(super, ".git", "modules", "lib")
		if err == nil {
			// Git migrated the git directory: the local commit must be
			// reachable inside .git/modules.
			objects, oerr := os.ReadDir(modules)
			if oerr != nil || len(objects) == 0 {
				t.Fatalf("deinit succeeded but %s holds no git directory: %v", modules, oerr)
			}
			if got := gitRevParse(t, modules, "rev-parse", "--verify", "-q", embeddedHead+"^{commit}"); got != embeddedHead {
				t.Fatalf("the embedded commit is %q in .git/modules, want reachable %q", got, embeddedHead)
			}
			return
		}
		// Git refused: the working tree and its git directory must stand
		// exactly as they were, the local commit included.
		t.Logf("embedded deinit refused, accepting the untouched outcome: %v", err)
		if info, serr := os.Stat(filepath.Join(lib, ".git")); serr != nil || !info.IsDir() {
			t.Fatalf("refused deinit still touched the embedded git directory: %v", serr)
		}
		requireFileBytes(t, filepath.Join(lib, "emb.txt"), []byte("embedded one\n"))
		if got := gitRevParse(t, lib, "rev-parse", "HEAD"); got != embeddedHead {
			t.Fatalf("the embedded submodule HEAD = %q, want still %q", got, embeddedHead)
		}
	})

	// Over a real loopback SSH connection the same refusal passes through:
	// the dirty submodule on the server reports git's error and keeps its
	// change.
	t.Run("LoopbackSSHRefusalPassesThrough", func(t *testing.T) {
		super, _ := deinitFixture(t)
		lib := filepath.Join(super, "lib")
		writeFile(t, lib, "lib.txt", "changed over ssh\n")
		srv := startSSHD(t)
		r := New(srv.executor(t, super))
		if err := r.SubmoduleDeinit("lib", false); err == nil {
			t.Fatal("deinit of a dirty submodule over SSH without force succeeded")
		}
		requireFileBytes(t, filepath.Join(lib, "lib.txt"), []byte("changed over ssh\n"))
	})
}
