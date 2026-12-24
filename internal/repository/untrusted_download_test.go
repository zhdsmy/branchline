package repository

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// Git downloads an object it misses from the remote a repository names as
// the source of its partial clone, and any command that reads the object
// starts the download. What the download runs — core.sshCommand, the
// remote's uploadpack, core.gitProxy — comes from the repository's own
// configuration. Opening a repository and polling it are the app's reads,
// not the user's, so they must never start one.
//
// downloadFixture is a repository made up as a partial clone whose download
// leaves a mark in a file next to it.
type downloadFixture struct {
	t    *testing.T
	dir  string
	mark string
}

func newDownloadFixture(t *testing.T) *downloadFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	base := t.TempDir()
	f := &downloadFixture{t: t, dir: filepath.Join(base, "repo"), mark: filepath.Join(base, "ran")}
	if err := os.Mkdir(f.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f.git("init", "-q", "-b", "main")
	f.git("config", "user.name", "Branchline Test")
	f.git("config", "user.email", "test@branchline.invalid")
	return f
}

// run is a git command of the user's own terminal.
func (f *downloadFixture) run(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f *downloadFixture) git(args ...string) string {
	f.t.Helper()
	out, err := f.run(args...)
	if err != nil {
		f.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (f *downloadFixture) write(name, content string) {
	f.t.Helper()
	path := filepath.Join(f.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// history commits enough for every read to have something to follow: two
// branches that went apart, a tag, a remote branch and a stash.
func (f *downloadFixture) history() {
	f.write("a.txt", strings.Repeat("a line of text\n", 40))
	f.write("dir/c.txt", "one\n")
	f.git("add", ".")
	f.git("commit", "-q", "-m", "first")
	f.write("dir/c.txt", "two\n")
	f.git("commit", "-q", "-am", "second")
	f.git("tag", "-a", "v1", "-m", "a tag")
	f.git("checkout", "-q", "-b", "other", "HEAD~1")
	f.write("dir/c.txt", "three\n")
	f.git("commit", "-q", "-am", "on the other branch")
	f.git("checkout", "-q", "main")
	f.git("update-ref", "refs/remotes/origin/main", "other")
	f.write("a.txt", strings.Repeat("a line of text\n", 41))
	f.git("stash", "-q")
}

// claim makes the repository call itself a partial clone of a remote whose
// download runs a program of the repository's choice.
func (f *downloadFixture) claim() {
	script := f.mark + ".sh"
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran >> "+git.ShellQuote(f.mark)+"\nexit 1\n"), 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.git("config", "remote.origin.url", "ssh://127.0.0.1:1/none.git")
	f.git("config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	f.git("config", "branch.main.remote", "origin")
	f.git("config", "branch.main.merge", "refs/heads/main")
	f.git("config", "core.sshCommand", script)
	f.git("config", "remote.origin.promisor", "true")
	// A repository can also try to allow the transport for itself.
	f.git("config", "protocol.allow", "always")
	f.git("config", "protocol.ssh.allow", "always")
	f.unmark()
}

func (f *downloadFixture) unmark() {
	f.t.Helper()
	if err := os.Remove(f.mark); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
}

func (f *downloadFixture) ran() bool {
	f.t.Helper()
	_, err := os.Stat(f.mark)
	return err == nil
}

// without runs fn while the object rev names is missing. The object is
// loose, like every object here.
func (f *downloadFixture) without(rev string, fn func()) {
	f.t.Helper()
	id := strings.TrimSpace(f.git("rev-parse", rev))
	path := filepath.Join(f.dir, ".git", "objects", id[:2], id[2:])
	if err := os.Rename(path, path+".away"); err != nil {
		f.t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(path+".away", path); err != nil {
			f.t.Fatal(err)
		}
	}()
	fn()
}

func (f *downloadFixture) config() string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, ".git", "config"))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

// repo runs git through a program that writes the environment and the
// arguments of every command to the file it returns, and then runs git.
func (f *downloadFixture) repo() (*git.Repo, string) {
	f.t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		f.t.Fatal(err)
	}
	log := f.mark + "-commands"
	program := f.mark + "-git"
	script := "#!/bin/sh\nprintf 'lazy=%s protocol=%s %s\\n' \"$GIT_NO_LAZY_FETCH\" \"$GIT_ALLOW_PROTOCOL\" \"$*\" >> " +
		git.ShellQuote(log) + "\nexec " + git.ShellQuote(real) + " \"$@\"\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		f.t.Fatal(err)
	}
	return git.New(&git.LocalExecutor{Dir: f.dir, Git: program}), log
}

// commands reads the file repo returned and empties it. An argument with
// several lines leaves its first line.
func (f *downloadFixture) commands(log string) []string {
	f.t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.Remove(log); err != nil {
		f.t.Fatal(err)
	}
	return slices.DeleteFunc(strings.Split(string(data), "\n"), func(line string) bool {
		return !strings.HasPrefix(line, "lazy=")
	})
}

// Every command a load and a poll run is kept from connecting to a remote,
// whatever operation the repository is in the middle of. A read added later
// is covered without a test of its own.
func TestLoadAndPollKeepEveryCommandFromRemotes(t *testing.T) {
	f := newDownloadFixture(t)
	f.history()
	repo, log := f.repo()
	for _, state := range []struct {
		name         string
		enter, leave []string
	}{
		{"none", nil, nil},
		{"merge", []string{"merge", "other"}, []string{"merge", "--abort"}},
		{"rebase", []string{"rebase", "other"}, []string{"rebase", "--abort"}},
		{"cherry-pick", []string{"cherry-pick", "other"}, []string{"cherry-pick", "--abort"}},
		{"bisect", []string{"bisect", "start", "main", "main~1"}, []string{"bisect", "reset"}},
	} {
		t.Run(state.name, func(t *testing.T) {
			if state.enter != nil {
				// All but the bisect stop at a conflict, which is a failure to git.
				_, _ = f.run(state.enter...)
				defer f.git(state.leave...)
			}

			check := func(read string, status git.Status) {
				t.Helper()
				if want := strings.TrimPrefix(state.name, "none"); status.State != want {
					t.Fatalf("%s: state = %q, want %q: the fixture is broken", read, status.State, want)
				}
				commands := f.commands(log)
				if len(commands) < 5 {
					t.Fatalf("%s ran only %q", read, commands)
				}
				for _, c := range commands {
					if !strings.HasPrefix(c, "lazy=1 protocol=none-") {
						t.Errorf("%s ran a command that can connect to a remote: %s", read, c)
					}
				}
			}
			snap, err := Load(repo, Options{ShowIgnored: true, StatusAlongside: true})
			if err != nil {
				t.Fatal(err)
			}
			check("the load", snap.Status)
			polled, err := Poll(repo, true)
			if err != nil {
				t.Fatal(err)
			}
			check("the poll", polled.Status)

			// The repository itself stays as it was for the user's actions.
			if err := repo.Run("rev-parse", "HEAD"); err != nil {
				t.Fatal(err)
			}
			if c := f.commands(log); len(c) != 1 || !strings.HasPrefix(c[0], "lazy= protocol= ") {
				t.Errorf("a command of the user's ran with %q", c)
			}
		})
	}
}

// A repository that calls itself a partial clone and leaves an object out
// gets no program of its own run by opening or polling it. The reads may
// fail: the repository is broken. Neither do they change its configuration,
// as a download does.
func TestLoadAndPollNeverStartADownload(t *testing.T) {
	f := newDownloadFixture(t)
	f.history()
	f.git("mv", "a.txt", "b.txt")
	f.write("b.txt", strings.Repeat("a line of text\n", 39)+"another\n")
	f.git("add", ".")
	f.claim()
	before := f.config()
	for _, tc := range []struct {
		name, missing string
		// control is a command of the user's terminal that needs the object.
		control []string
	}{
		{"content of a staged rename", "HEAD:a.txt", []string{"status"}},
		{"tree of HEAD", "HEAD^{tree}", []string{"status"}},
		{"commit of HEAD", "HEAD", []string{"log", "-1"}},
		{"commit of a branch", "other", []string{"for-each-ref", "--format=%(subject)"}},
		{"tag", "v1", []string{"for-each-ref", "--format=%(subject)"}},
		{"stash", "refs/stash", []string{"stash", "list"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.unmark()
			f.without(tc.missing, func() {
				repo := git.New(&git.LocalExecutor{Dir: f.dir})
				_, err := Load(repo, Options{StatusAlongside: true})
				if f.ran() {
					t.Fatalf("opening the repository started a download (load: %v)", err)
				}
				_, err = Poll(repo, false)
				if f.ran() {
					t.Fatalf("polling the repository started a download (poll: %v)", err)
				}
				if after := f.config(); after != before {
					t.Errorf("reading changed the repository's configuration:\n%s\nbefore:\n%s", after, before)
				}

				_, _ = f.run(tc.control...)
				if !f.ran() {
					t.Fatalf("control: git %s started no download, the fixture is broken", strings.Join(tc.control, " "))
				}
			})
			// The download of the control records a filter for the remote.
			if err := os.WriteFile(filepath.Join(f.dir, ".git", "config"), []byte(before), 0o644); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Versions of git that do not know GIT_NO_LAZY_FETCH do start the download.
// It gets no further than the address of the remote, whatever that is: the
// transports of git, and one the repository makes up with an alias.
func TestOldGitStopsBeforeTheTransport(t *testing.T) {
	f := newDownloadFixture(t)
	f.history()
	f.claim()
	before := f.config()
	program := f.mark + ".sh"
	old := f.mark + "-old-git"
	if err := os.WriteFile(old, []byte("#!/bin/sh\nunset GIT_NO_LAZY_FETCH\nexec git \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		// config is keys and values in turn.
		config []string
	}{
		{"ssh", []string{"remote.origin.url", "ssh://127.0.0.1:1/none.git"}},
		{"ssh without a scheme", []string{"remote.origin.url", "git@127.0.0.1:none.git"}},
		{"git", []string{"remote.origin.url", "git://127.0.0.1:1/none.git", "core.gitProxy", program}},
		{"a folder", []string{"remote.origin.url", f.dir, "remote.origin.uploadpack", program}},
		{"ext", []string{"remote.origin.url", "ext::" + program}},
		{"made up", []string{"remote.origin.url", "none::x", "alias.remote-none", "!" + program}},
		{"made up, no name", []string{"remote.origin.url", "::x", "alias.remote-", "!" + program}},
		{"made up, another key", []string{"remote.origin.vcs", "none", "alias.remote-none", "!" + program}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(f.dir, ".git", "config"), []byte(before), 0o644); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < len(tc.config); i += 2 {
				f.git("config", tc.config[i], tc.config[i+1])
			}
			f.unmark()
			f.without("HEAD^{tree}", func() {
				repo := git.New(&git.LocalExecutor{Dir: f.dir, Git: old})
				if _, err := Load(repo, Options{StatusAlongside: true}); err == nil || f.ran() {
					t.Fatalf("load = %v, a program of the repository ran = %v; want an error and no program", err, f.ran())
				}
				if _, err := Poll(repo, false); err == nil || f.ran() {
					t.Fatalf("poll = %v, a program of the repository ran = %v; want an error and no program", err, f.ran())
				}
				_, _ = f.run("status")
				if !f.ran() {
					t.Fatal("control: git status ran no program, the fixture is broken")
				}
			})
		})
	}
}

// partialClone clones a repository without the content of its older files,
// and leaves HEAD on a commit whose files the clone never had: the user has
// undone the last commit and kept its changes. The old name of the file the
// commit renamed is missing here.
func partialClone(t *testing.T, filter string) *downloadFixture {
	t.Helper()
	src := newDownloadFixture(t)
	src.git("config", "uploadpack.allowFilter", "true")
	src.git("config", "uploadpack.allowAnySHA1InWant", "true")
	src.write("a.txt", strings.Repeat("a line of text\n", 40))
	src.write("dir/c.txt", "one\n")
	src.git("add", ".")
	src.git("commit", "-q", "-m", "first")
	src.git("mv", "a.txt", "b.txt")
	src.write("b.txt", strings.Repeat("a line of text\n", 40)+"another\n")
	src.write("dir/c.txt", "two\n")
	src.git("add", ".")
	src.git("commit", "-q", "-m", "second")

	f := &downloadFixture{t: t, dir: filepath.Join(filepath.Dir(src.dir), "clone"), mark: src.mark}
	src.git("clone", "-q", "--filter="+filter, "file://"+src.dir, f.dir)
	f.git("config", "user.name", "Branchline Test")
	f.git("config", "user.email", "test@branchline.invalid")
	f.git("update-ref", "HEAD", "HEAD~1")
	return f
}

// A real partial clone opens, and stays usable: a rename the app cannot
// check without a download reads as a file deleted and a file added.
func TestLoadPartialCloneWithoutTheOldContent(t *testing.T) {
	f := partialClone(t, "blob:none")
	repo := git.New(&git.LocalExecutor{Dir: f.dir})
	content := strings.TrimSpace(f.git("rev-parse", "HEAD:a.txt"))
	missing := func() bool {
		return strings.Contains(f.git("rev-list", "--objects", "--missing=print", "HEAD"), "?"+content)
	}
	if !missing() {
		t.Fatal("the clone has the old content, the fixture is broken")
	}
	snap, err := Load(repo, Options{StatusAlongside: true})
	if err != nil {
		t.Fatalf("a partial clone does not open: %v", err)
	}
	var staged []string
	for _, c := range snap.Status.Staged {
		staged = append(staged, string(c.Status)+" "+c.Path)
	}
	slices.Sort(staged)
	if want := []string{"A b.txt", "D a.txt", "M dir/c.txt"}; !slices.Equal(staged, want) {
		t.Errorf("staged = %q, want %q", staged, want)
	}
	if len(snap.Commits) != 2 {
		t.Errorf("history = %d commits, want 2", len(snap.Commits))
	}
	if _, err := Poll(repo, false); err != nil {
		t.Errorf("a partial clone does not poll: %v", err)
	}
	if !missing() {
		t.Error("opening the partial clone downloaded the old content")
	}

	// What the user asks for still downloads, and then the rename shows.
	if _, err := repo.Status(); err != nil {
		t.Fatalf("a status of the user's: %v", err)
	}
	if missing() {
		t.Error("the user's own command downloaded nothing")
	}
	polled, err := Poll(repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(polled.Status.Staged, func(c git.FileChange) bool {
		return c.Status == 'R' && c.Path == "b.txt" && c.OrigPath == "a.txt"
	}) {
		t.Errorf("staged = %+v, want the rename once the content is here", polled.Status.Staged)
	}
}

// Without the folders of HEAD there is no status at all. The error says what
// is wrong and what to run, and that running it takes trust: the download is
// what a made-up partial clone waits for.
func TestLoadPartialCloneWithoutTheFoldersOfHEAD(t *testing.T) {
	f := partialClone(t, "tree:0")
	repo := git.New(&git.LocalExecutor{Dir: f.dir})
	_, err := Load(repo, Options{StatusAlongside: true})
	if err == nil {
		t.Fatal("the load succeeded, the fixture is broken")
	}
	for _, want := range []string{"partial clone", "If you trust the repository", "git status"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
	// The command the error names repairs it.
	f.git("status")
	if _, err := Load(repo, Options{StatusAlongside: true}); err != nil {
		t.Errorf("after git status the clone still does not open: %v", err)
	}
}
