package git_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Git LFS runs the programs of lfs.extension.<name>.clean around its own
// clean filter. The filter is the user's, from the global configuration, but
// a repository can name an extension in its own configuration, and the
// filter would run that program on every status read.
//
// lfsExtensionFixture has a global lfs filter standing in for Git LFS: it
// leaves a mark and then runs the clean commands of the extensions the
// repository's configuration names, as Git LFS does.
type lfsExtensionFixture struct {
	*filterFixture
	home   string
	extLog string
	extSh  string
	lfsSh  string
	lfsLog string
}

func newLFSExtensionFixture(t *testing.T, name string) *lfsExtensionFixture {
	t.Helper()
	f := &lfsExtensionFixture{filterFixture: newFilterFixture(t, name), home: t.TempDir()}
	f.extLog = filepath.Join(f.dir, "extension.log")
	f.extSh = filepath.Join(f.dir, "extension-clean.sh")
	writeScript(t, f.extSh, f.extLog)
	f.lfsLog = filepath.Join(f.dir, "lfs.log")
	f.lfsSh = filepath.Join(f.dir, "lfs-clean.sh")
	script := "#!/bin/sh\necho ran >> " + git.ShellQuote(f.lfsLog) + "\n" +
		"for c in $(git config --get-regexp '^lfs\\.extension\\..*\\.clean$' | cut -d' ' -f2 | sort -u); do \"$c\" </dev/null >/dev/null; done\n" +
		"exec cat\n"
	if err := os.WriteFile(f.lfsSh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.global(t, "[filter \"lfs\"]\n\tclean = "+f.lfsSh+"\n\trequired = true\n")
	t.Setenv("HOME", f.home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.home, "xdg"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	return f
}

// global writes the user's global configuration.
func (f *lfsExtensionFixture) global(t *testing.T, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.home, ".gitconfig"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commit makes the repository with one file under the lfs filter whose stat
// information no longer matches the index, so that a status must filter it.
func (f *lfsExtensionFixture) commit(t *testing.T) {
	t.Helper()
	f.git(t, "init", "-q", "-b", "main")
	f.git(t, "config", "user.name", "Branchline Test")
	f.git(t, "config", "user.email", "test@branchline.invalid")
	for name, content := range map[string]string{".gitattributes": "*.txt filter=lfs\n", "f.txt": "hello\n"} {
		if err := os.WriteFile(filepath.Join(f.repoDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f.git(t, "add", ".gitattributes", "f.txt")
	f.git(t, "commit", "-q", "-m", "initial")
	f.backdate(t)
}

func (f *lfsExtensionFixture) reset(t *testing.T) {
	t.Helper()
	for _, log := range []string{f.extLog, f.lfsLog} {
		if err := os.Remove(log); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

// userStatus is the status of the user's own terminal: global configuration
// and all. It proves that the fixture runs the extension.
func (f *lfsExtensionFixture) userStatus(t *testing.T) {
	t.Helper()
	repo := git.New(&git.LocalExecutor{Dir: f.repoDir})
	if err := repo.Run("status", "--porcelain=v2", "-z"); err != nil {
		t.Fatalf("control: %v", err)
	}
}

// An extension the repository's own configuration names never runs on a
// status read, wherever that configuration keeps it.
func TestUntrustedLFSExtensionNeverRunsOnStatusRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		// configure names the extension in the repository's configuration.
		configure func(t *testing.T, f *lfsExtensionFixture)
	}{
		{"local", func(t *testing.T, f *lfsExtensionFixture) {
			f.git(t, "config", "lfs.extension.x.clean", f.extSh)
			f.git(t, "config", "lfs.extension.x.priority", "0")
		}},
		{"included", func(t *testing.T, f *lfsExtensionFixture) {
			inc := filepath.Join(f.dir, "lfs.inc")
			if err := os.WriteFile(inc, []byte("[lfs \"extension.x\"]\n\tclean = "+f.extSh+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			f.git(t, "config", "include.path", inc)
		}},
		{"worktree", func(t *testing.T, f *lfsExtensionFixture) {
			f.git(t, "config", "extensions.worktreeConfig", "true")
			f.git(t, "config", "--worktree", "lfs.extension.x.clean", f.extSh)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLFSExtensionFixture(t, "lfs-extension")
			f.commit(t)
			tc.configure(t, f)
			f.reset(t)

			st, err := f.repo().StatusOpts(false)
			if err != nil {
				t.Fatalf("status read: %v", err)
			}
			if f.marked(t, f.extLog) {
				t.Fatal("the repository's own Git LFS extension ran on a passive status read")
			}
			if unstagedHas(st, "f.txt") {
				t.Fatalf("unchanged content reported modified: %+v", st.Unstaged)
			}

			f.userStatus(t)
			if !f.marked(t, f.extLog) {
				t.Fatal("control: a plain status did not run the extension, the fixture is broken")
			}
		})
	}
}

// Old versions of Git LFS read the section without regard to case, and a
// priority alone, with no command, makes Git LFS fail the whole status.
// Either one makes the filter the repository's.
func TestUntrustedLFSExtensionKeysCountWhateverTheySet(t *testing.T) {
	for name, key := range map[string]string{
		"case":     "lfs.Extension.x.clean",
		"priority": "lfs.extension.x.priority",
		"smudge":   "lfs.extension.x.smudge",
		"dots":     "lfs.extension.a.b.clean",
	} {
		t.Run(name, func(t *testing.T) {
			f := newLFSExtensionFixture(t, "lfs-extension-"+name)
			f.commit(t)
			f.git(t, "config", key, "1")
			f.reset(t)
			if _, err := f.repo().StatusOpts(false); err != nil {
				t.Fatalf("status read: %v", err)
			}
			if f.marked(t, f.lfsLog) {
				t.Fatalf("Git LFS ran on a passive status read although the repository sets %s", key)
			}
		})
	}
}

// Git LFS itself keeps running where the repository names no extension of
// its own, and an extension from the user's global configuration is the
// user's.
func TestUserLFSExtensionStillRunsOnStatusRead(t *testing.T) {
	f := newLFSExtensionFixture(t, "lfs-extension-user")
	f.global(t, "[filter \"lfs\"]\n\tclean = "+f.lfsSh+"\n\trequired = true\n[lfs \"extension.x\"]\n\tclean = "+f.extSh+"\n")
	f.commit(t)
	// A repository repeating the user's own value changes nothing, and
	// neither do the settings Git LFS keeps in every repository.
	f.git(t, "config", "lfs.extension.x.clean", f.extSh)
	f.git(t, "config", "lfs.repositoryformatversion", "0")
	f.git(t, "config", "lfs.https://example.invalid/info/lfs.access", "basic")
	f.reset(t)
	if _, err := f.repo().StatusOpts(false); err != nil {
		t.Fatalf("status read: %v", err)
	}
	if !f.marked(t, f.lfsLog) || !f.marked(t, f.extLog) {
		t.Fatal("the user's own Git LFS and its extension were blocked; they must keep running")
	}
}

// The state read of a submodule is guarded against the extension the
// submodule's own configuration names.
func TestUntrustedLFSExtensionNeverRunsInSubmodule(t *testing.T) {
	f := newLFSExtensionFixture(t, "lfs-extension-submodule")
	f.commit(t)
	super := &filterFixture{dir: f.dir, repoDir: filepath.Join(f.dir, "super")}
	if err := os.MkdirAll(super.repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	super.git(t, "init", "-q", "-b", "main")
	super.git(t, "-c", "protocol.file.allow=always", "submodule", "add", "-q", f.repoDir, "lib")
	sub := &filterFixture{dir: f.dir, repoDir: filepath.Join(super.repoDir, "lib")}
	sub.git(t, "config", "lfs.extension.x.clean", f.extSh)
	sub.backdate(t)
	f.reset(t)

	s, err := super.repo().SubmoduleStateOf("lib")
	if err != nil {
		t.Fatalf("submodule state read: %v", err)
	}
	if !s.CheckedOut() {
		t.Fatalf("state = %+v, want the submodule checked out", s)
	}
	if f.marked(t, f.extLog) {
		t.Fatal("the submodule's own Git LFS extension ran on a passive state read")
	}
	if err := sub.repo().Run("status", "--porcelain"); err != nil {
		t.Fatalf("control: %v", err)
	}
	if !f.marked(t, f.extLog) {
		t.Fatal("control: a plain status in the submodule did not run the extension, the fixture is broken")
	}
}

// A repository on a server is guarded in the same way.
func TestUntrustedLFSExtensionNeverRunsOverSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	repoDir := srv.InitRepo(t, "untrusted-lfs-extension")
	dir := srv.TempDir(t, "lfs-extension")
	log := dir + "/ran.log"
	script := dir + "/extension.sh"
	// The filter comes from the repository here, so that the server
	// account's configuration stays as it is; its command is the one named
	// by the extension key.
	srv.RunShell(t, "printf '#!/bin/sh\\necho ran >> %s\\nexec cat\\n' "+git.ShellQuote(log)+" > "+git.ShellQuote(script)+" && chmod +x "+git.ShellQuote(script))
	srv.WriteFile(t, repoDir, ".gitattributes", []byte("*.txt filter=lfs\n"))
	srv.WriteFile(t, repoDir, "f.txt", []byte("hello\n"))
	srv.RunGit(t, repoDir, "add", ".gitattributes", "f.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "lfs setup")
	srv.RunGit(t, repoDir, "config", "lfs.extension.x.clean", script)
	srv.RunShell(t, "rm -f "+git.ShellQuote(log)+" && touch -t 202001010000 "+git.ShellQuote(repoDir+"/f.txt"))

	// The executor's own configuration plays the user's global filter: it
	// reaches git on the command line, which no scope of the repository's
	// files holds, so only the extension key can turn the filter off.
	ex, ok := srv.Repo(t, repoDir).Exec.(*git.SSHExecutor)
	if !ok {
		t.Fatal("the loopback repository does not run over SSH")
	}
	user := *ex
	user.Config = append(append([]string{}, ex.Config...), "-c", "filter.lfs.clean="+script)
	repo := git.New(&user)
	if _, err := repo.StatusOpts(false); err != nil {
		t.Fatalf("SSH status read: %v", err)
	}
	ran := func() string {
		return strings.TrimSpace(srv.RunShell(t, "test -f "+git.ShellQuote(log)+" && echo yes || echo no"))
	}
	if got := ran(); got != "no" {
		t.Fatal("the lfs filter ran on a passive status read over SSH although the repository names an extension")
	}
	if err := repo.Run("status", "--porcelain=v2", "-z"); err != nil {
		t.Fatalf("control: %v", err)
	}
	if got := ran(); got != "yes" {
		t.Fatal("control: a plain status did not run the filter, the fixture is broken")
	}
}
