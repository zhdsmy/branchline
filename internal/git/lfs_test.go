package git

// Tests of the Git LFS layer: the version probe with its not-installed
// spelling, the install, the initialization probe, and the tracked-pattern
// list with its .gitattributes parser. Every test runs a stand-in git-lfs
// from a PATH the test controls, so they answer the same whether or not a
// real git-lfs is installed on the machine.

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeGitLFSScript is a git-lfs stand-in: it records every invocation's
// arguments NUL-separated and newline-terminated into $LFS_FAKE_LOG, answers
// version with the fixed 3.6.1 line, writes the filter configuration of a
// real install into the global configuration $GIT_CONFIG_GLOBAL names, and
// appends the tracked lines of track to the working tree's .gitattributes.
// LFS_FAKE_VERSION_FAIL asks version to fail instead, as git-lfs itself
// would when its own installation is broken. ls-files, locks, lock and
// unlock read their answers from files of the state directory
// $LFS_FAKE_STATE names — ls-files.txt for the listing, locks.json for the
// locks, and the presence of ls-files.fail, locks.fail or lock.fail failing
// the command — so a test can change the answers mid-run by rewriting the
// files.
const fakeGitLFSScript = `#!/bin/sh
if [ -n "$LFS_FAKE_LOG" ]; then
  printf '%s\0' "$@" >> "$LFS_FAKE_LOG"
  printf '\n' >> "$LFS_FAKE_LOG"
fi
case "$1" in
  version)
    if [ -n "$LFS_FAKE_VERSION_FAIL" ]; then
      printf '%s\n' "git-lfs is broken in the fixture" >&2
      exit 1
    fi
    printf '%s\n' 'git-lfs/3.6.1 (fixture; test fake) linux/amd64; go 1.25'
    ;;
  install)
    git config --global filter.lfs.clean "git-lfs clean -- %f"
    git config --global filter.lfs.process "git-lfs filter-process"
    git config --global filter.lfs.required true
    ;;
  track)
    shift
    if [ "$1" = "--" ]; then shift; fi
    for p in "$@"; do printf '%s filter=lfs diff=lfs merge=lfs -text\n' "$p" >> .gitattributes; done
    ;;
  ls-files)
    if [ -f "$LFS_FAKE_STATE/ls-files.fail" ]; then
      printf '%s\n' "ls-files unsupported in the fixture" >&2
      exit 3
    fi
    if [ -f "$LFS_FAKE_STATE/ls-files.txt" ]; then
      printf '%s' "$(cat "$LFS_FAKE_STATE/ls-files.txt")"
    fi
    ;;
  locks)
    if [ -f "$LFS_FAKE_STATE/locks.fail" ]; then
      printf '%s\n' "locks unsupported in the fixture" >&2
      exit 3
    fi
    if [ -f "$LFS_FAKE_STATE/locks.json" ]; then
      printf '%s' "$(cat "$LFS_FAKE_STATE/locks.json")"
    else
      printf '%s' '[]'
    fi
    ;;
  lock|unlock)
    force=no
    for a in "$@"; do
      if [ "$a" = "--force" ]; then force=yes; fi
    done
    if [ -f "$LFS_FAKE_STATE/lock.fail" ] && [ "$force" = "no" ]; then
      printf '%s\n' "lock rejected in the fixture" >&2
      exit 3
    fi
    ;;
esac
`

// writeFakeGitLFS installs the git-lfs stand-in into binDir as git-lfs and
// returns the path of the log it records invocations into.
func writeFakeGitLFS(t *testing.T, binDir string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(binDir, "git-lfs"), []byte(fakeGitLFSScript), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "lfs-invocations.log")
	t.Setenv("LFS_FAKE_LOG", log)
	t.Setenv("LFS_FAKE_STATE", t.TempDir())
	return log
}

// lfsFakeState writes content into the stand-in's state directory as name,
// changing what ls-files, locks or a lock answers on its next invocation.
func lfsFakeState(t *testing.T, name, content string) {
	t.Helper()
	state := os.Getenv("LFS_FAKE_STATE")
	if state == "" {
		t.Fatal("LFS_FAKE_STATE is not set: writeFakeGitLFS did not run")
	}
	if err := os.WriteFile(filepath.Join(state, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lfsFakeRemove deletes name from the stand-in's state directory.
func lfsFakeRemove(t *testing.T, name string) {
	t.Helper()
	state := os.Getenv("LFS_FAKE_STATE")
	if state == "" {
		t.Fatal("LFS_FAKE_STATE is not set: writeFakeGitLFS did not run")
	}
	if err := os.Remove(filepath.Join(state, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// lfsTestPATH is a PATH that certainly holds no git-lfs and no other
// package manager's programs: /usr/bin and /bin are the system directories
// macOS protects, where neither Homebrew nor a user can install git-lfs.
// Prepending dirs puts the test's own programs first.
func lfsTestPATH(dirs ...string) string {
	return strings.Join(append(dirs, "/usr/bin", "/bin"), string(os.PathListSeparator))
}

// lfsFakeInvocation is one recorded invocation of the stand-in: its
// arguments without the program name.
type lfsFakeInvocation struct {
	args []string
}

// readFakeLFSLog parses the log the stand-in recorded: NUL-separated
// arguments, one newline-terminated record per invocation.
func readFakeLFSLog(t *testing.T, log string) []lfsFakeInvocation {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read the stand-in's log: %v", err)
	}
	var out []lfsFakeInvocation
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		var args []string
		for _, a := range strings.Split(line, "\x00") {
			if a != "" {
				args = append(args, a)
			}
		}
		out = append(out, lfsFakeInvocation{args: args})
	}
	return out
}

// isolateLFSGitConfig points git's global configuration at a disposable
// file and switches the system one off, so an install writes nowhere near
// the user's real configuration and the initialization probe reads exactly
// what the test wrote. HOME moves to a disposable directory too: a lookup
// falling back to it must still not find the real configuration. The path
// of the isolated global file comes back for the test's own assertions.
func isolateLFSGitConfig(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	global := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	return global
}

// gitVersion returns the version line of the repository's git-lfs, or
// ErrNoLFS when git answers that lfs is not one of its commands, the state
// of a machine without git-lfs. Any other failure is the command's own.
func TestLFSVersion(t *testing.T) {
	dir := testRepo(t)
	bin := t.TempDir()
	writeFakeGitLFS(t, bin)
	t.Setenv("PATH", lfsTestPATH(bin))
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})

	version, err := r.LFSVersion()
	if err != nil {
		t.Fatalf("LFSVersion: %v", err)
	}
	if version != "git-lfs/3.6.1" {
		t.Fatalf("version = %q, want the first field git-lfs/3.6.1", version)
	}

	// A broken git-lfs whose version fails is an error of its own, never
	// the not-installed spelling.
	t.Setenv("LFS_FAKE_VERSION_FAIL", "1")
	if _, err := r.LFSVersion(); err == nil || errors.Is(err, ErrNoLFS) {
		t.Fatalf("a failing version = %v, want an ordinary error that is not ErrNoLFS", err)
	}
}

// Without git-lfs on PATH git answers that lfs is not one of its commands,
// and the probe reads exactly that as ErrNoLFS. The PATH of this test is
// the system directories alone: no git-lfs can live there whatever the
// machine has installed, so the answer does not depend on the machine.
func TestLFSVersionNotInstalled(t *testing.T) {
	dir := testRepo(t)
	t.Setenv("PATH", lfsTestPATH())
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})
	version, err := r.LFSVersion()
	if !errors.Is(err, ErrNoLFS) {
		t.Fatalf("LFSVersion without git-lfs = %q, %v, want ErrNoLFS", version, err)
	}
	if version != "" {
		t.Fatalf("version = %q, want empty without git-lfs", version)
	}
}

// Install runs git lfs install without --local, so the filters land in the
// global configuration — here the disposable file the test points git at —
// and nothing touches the user's real configuration: the bytes of the real
// ~/.gitconfig, when there is one, compare equal before and after.
func TestLFSInstall(t *testing.T) {
	dir := testRepo(t)
	bin := t.TempDir()
	writeFakeGitLFS(t, bin)
	// The real home is captured before the isolation moves HOME, so the
	// comparison afterwards reads the real ~/.gitconfig, not the disposable
	// one.
	realHome, homeErr := os.UserHomeDir()
	realConfig := filepath.Join(realHome, ".gitconfig")
	var before []byte
	beforeExisted := false
	if homeErr == nil {
		if raw, err := os.ReadFile(realConfig); err == nil {
			before = raw
			beforeExisted = true
		}
	}
	t.Setenv("PATH", lfsTestPATH(bin))
	global := isolateLFSGitConfig(t)
	log := os.Getenv("LFS_FAKE_LOG")

	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})
	if err := r.LFSInstall(); err != nil {
		t.Fatalf("LFSInstall: %v", err)
	}

	calls := readFakeLFSLog(t, log)
	if len(calls) != 1 || len(calls[0].args) != 1 || calls[0].args[0] != "install" {
		t.Fatalf("the install invocation = %+v, want exactly [install] without --local", calls)
	}
	raw, err := os.ReadFile(global)
	if err != nil {
		t.Fatalf("the install wrote no global configuration: %v", err)
	}
	if !strings.Contains(string(raw), "filter") || !strings.Contains(string(raw), "lfs") {
		t.Fatalf("the isolated global configuration = %q, want the lfs filters", raw)
	}
	if homeErr == nil {
		if beforeExisted {
			after, err := os.ReadFile(realConfig)
			if err != nil {
				t.Fatalf("the real ~/.gitconfig is unreadable after the install: %v", err)
			}
			if string(after) != string(before) {
				t.Fatal("the real ~/.gitconfig changed during the install")
			}
		} else if _, err := os.Stat(realConfig); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the install created the real ~/.gitconfig (stat err=%v)", err)
		}
	}
}

// The initialization probe answers whether the effective configuration —
// local over global, as git merges them — defines the lfs clean or process
// filter, in whichever scope.
func TestLFSInitialized(t *testing.T) {
	dir := testRepo(t)
	global := isolateLFSGitConfig(t)
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})

	initialized, err := r.LFSInitialized()
	if err != nil {
		t.Fatalf("LFSInitialized: %v", err)
	}
	if initialized {
		t.Fatal("initialized without any filter configuration")
	}

	// A global filter.lfs.clean initializes, exactly what git lfs install
	// writes.
	gitIn(t, dir, "config", "-f", global, "filter.lfs.clean", "git-lfs clean -- %f")
	if initialized, err := r.LFSInitialized(); err != nil || !initialized {
		t.Fatalf("with a global clean filter initialized=%v err=%v, want true", initialized, err)
	}

	// A repository's own filter.lfs.process initializes even without the
	// global one.
	gitIn(t, dir, "config", "-f", global, "--unset-all", "filter.lfs.clean")
	gitIn(t, dir, "config", "filter.lfs.process", "git-lfs filter-process")
	if initialized, err := r.LFSInitialized(); err != nil || !initialized {
		t.Fatalf("with a local process filter initialized=%v err=%v, want true", initialized, err)
	}

	// filter.lfs.required alone is not the filters.
	gitIn(t, dir, "config", "--unset-all", "filter.lfs.process")
	gitIn(t, dir, "config", "filter.lfs.required", "true")
	if initialized, err := r.LFSInitialized(); err != nil || initialized {
		t.Fatalf("with only filter.lfs.required initialized=%v err=%v, want false", initialized, err)
	}
}

// The tracked-pattern list reads the first column of every .gitattributes
// line that assigns filter=lfs, in the file's order. The parser honors
// comments, blank lines, unset and other-valued filters, quoted patterns,
// and the last assignment of a line winning. A missing file is an empty
// list, not an error.
func TestLFSTrackedPatterns(t *testing.T) {
	dir := testRepo(t)
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})

	patterns, err := r.LFSTrackedPatterns()
	if err != nil {
		t.Fatalf("LFSTrackedPatterns of a missing file: %v", err)
	}
	if len(patterns) != 0 {
		t.Fatalf("a missing file tracks %+v, want nothing", patterns)
	}

	attributes := `# a comment

*.psd filter=lfs diff=lfs merge=lfs -text
*.bin filter=lfs
video/*.mov filter=other
*.dat -filter
"x y.bin" filter=lfs
dup.bin filter=other filter=lfs
un.bin filter=lfs -filter
*.raw text filter=lfs
`
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte(attributes), 0o644); err != nil {
		t.Fatal(err)
	}
	patterns, err = r.LFSTrackedPatterns()
	if err != nil {
		t.Fatalf("LFSTrackedPatterns: %v", err)
	}
	want := []string{"*.psd", "*.bin", "x y.bin", "dup.bin", "*.raw"}
	if !reflect.DeepEqual(patterns, want) {
		t.Fatalf("patterns = %q, want %q", patterns, want)
	}
}

// The parser itself, against the shapes a .gitattributes written by hand or
// by git-lfs takes.
func TestParseLFSTrackedPatterns(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
		want []string
	}{
		{"empty", "", nil},
		{"comments and blanks", "# one\n\n   \n#two\n", nil},
		{"plain", "*.psd filter=lfs\n", []string{"*.psd"}},
		{"leading whitespace", "  *.psd filter=lfs\n", []string{"*.psd"}},
		{"leading whitespace comment", "  # comment\n", nil},
		{"tab separated", "*.psd\tfilter=lfs\n", []string{"*.psd"}},
		{"other filter", "*.psd filter=other\n", nil},
		{"unset filter", "*.psd -filter\n", nil},
		{"dash filter equals lfs", "*.psd -filter=lfs\n", nil},
		{"bare filter", "*.psd filter\n", nil},
		{"empty filter value", "*.psd filter=\n", nil},
		{"longer value", "*.psd filter=lfs2\n", nil},
		{"prefix attribute", "*.psd xfilter=lfs\n", nil},
		{"quoted with space", `"x y.bin" filter=lfs` + "\n", []string{"x y.bin"}},
		{"quoted escaped quote", `"a\"b.bin" filter=lfs` + "\n", []string{`a"b.bin`}},
		{"unterminated quote", `"x.bin filter=lfs` + "\n", nil},
		{"empty quoted pattern", `"" filter=lfs` + "\n", nil},
		{"quoted without filter", `"x y.bin" diff=lfs` + "\n", nil},
		{"last assignment wins up", "a.bin filter=other filter=lfs\n", []string{"a.bin"}},
		{"last assignment wins down", "a.bin filter=lfs -filter\n", nil},
		{"last assignment unspecified", "a.bin filter=lfs !filter\n", nil},
		{"last assignment dash filter equals lfs", "a.bin filter=lfs -filter=lfs\n", nil},
		{"order kept", "*.a filter=lfs\n*.b filter=lfs\n", []string{"*.a", "*.b"}},
		{"duplicate kept", "*.a filter=lfs\n*.a filter=lfs\n", []string{"*.a", "*.a"}},
		{"no newline at end", "*.psd filter=lfs", []string{"*.psd"}},
		{"crlf", "*.psd filter=lfs\r\n", []string{"*.psd"}},
	} {
		got := ParseLFSTrackedPatterns(tc.text)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: ParseLFSTrackedPatterns = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The Git LFS probes and install work across repository boundary states: an
// empty repository with an unborn HEAD, a detached HEAD, a repository path
// carrying spaces and non-ASCII characters, and a repository with a merge
// conflict in progress.
func TestLFSBoundaries(t *testing.T) {
	bin := t.TempDir()
	writeFakeGitLFS(t, bin)
	t.Setenv("PATH", lfsTestPATH(bin))

	checkRepo := func(t *testing.T, dir string) {
		t.Helper()
		isolateLFSGitConfig(t)
		r := New(&LocalExecutor{Dir: dir, Path: PathProcess})

		version, err := r.LFSVersion()
		if err != nil || version != "git-lfs/3.6.1" {
			t.Fatalf("LFSVersion = %q, %v; want git-lfs/3.6.1", version, err)
		}
		if init, err := r.LFSInitialized(); err != nil || init {
			t.Fatalf("LFSInitialized before install = %v, %v; want false", init, err)
		}
		if err := r.LFSInstall(); err != nil {
			t.Fatalf("LFSInstall: %v", err)
		}
		if init, err := r.LFSInitialized(); err != nil || !init {
			t.Fatalf("LFSInitialized after install = %v, %v; want true", init, err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("\"dir name/文件.bin\" filter=lfs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		patterns, err := r.LFSTrackedPatterns()
		if err != nil {
			t.Fatalf("LFSTrackedPatterns: %v", err)
		}
		want := []string{"dir name/文件.bin"}
		if !reflect.DeepEqual(patterns, want) {
			t.Fatalf("LFSTrackedPatterns = %q, want %q", patterns, want)
		}
	}

	t.Run("empty unborn HEAD", func(t *testing.T) {
		dir := t.TempDir()
		gitIn(t, dir, "init", "-q", "-b", "main")
		checkRepo(t, dir)
	})

	t.Run("detached HEAD", func(t *testing.T) {
		dir := testRepo(t)
		head := strings.TrimSpace(gitIn(t, dir, "rev-parse", "HEAD"))
		gitIn(t, dir, "checkout", "-q", "--detach", head)
		checkRepo(t, dir)
	})

	t.Run("spaces and non-ASCII path", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "repo with 空格 日本語")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "init", "-q", "-b", "main")
		gitIn(t, dir, "config", "user.name", "Ada")
		gitIn(t, dir, "config", "user.email", "ada@example.com")
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", "a.txt")
		gitIn(t, dir, "commit", "-q", "-m", "initial")
		checkRepo(t, dir)
	})

	t.Run("conflict in progress", func(t *testing.T) {
		dir := testRepo(t)
		gitIn(t, dir, "checkout", "-q", "-b", "side")
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("side\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "commit", "-q", "-am", "side")
		gitIn(t, dir, "checkout", "-q", "main")
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "commit", "-q", "-am", "main")
		// Merge fails with conflict; leave the conflict in progress.
		_, _ = New(&LocalExecutor{Dir: dir, Path: PathProcess}).run(quick, "merge", "side")
		checkRepo(t, dir)
	})
}

// The file list runs git lfs ls-files -l exactly — the checked-out revision
// alone, never --all of every revision — and asks the lock server nothing:
// locks have their own function, so no locks invocation may appear in the
// stand-in's log. The parsed rows carry the path, the object id and the
// presence mark of the checkout.
func TestLFSFiles(t *testing.T) {
	dir := testRepo(t)
	bin := t.TempDir()
	log := writeFakeGitLFS(t, bin)
	t.Setenv("PATH", lfsTestPATH(bin))
	lfsFakeState(t, "ls-files.txt", "aaaa1111 * assets/present.bin\nbbbb2222 - assets/pointer file 日本語.bin\n")
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})

	files, err := r.LFSFiles()
	if err != nil {
		t.Fatalf("LFSFiles: %v", err)
	}
	want := []LFSFile{
		{Path: "assets/present.bin", ID: "aaaa1111", Present: true},
		{Path: "assets/pointer file 日本語.bin", ID: "bbbb2222", Present: false},
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %+v, want %+v", files, want)
	}

	calls := readFakeLFSLog(t, log)
	if len(calls) != 1 {
		t.Fatalf("LFSFiles ran %d invocations %+v, want exactly one ls-files", len(calls), calls)
	}
	if !reflect.DeepEqual(calls[0].args, []string{"ls-files", "-l"}) {
		t.Fatalf("the ls-files invocation = %v, want [ls-files -l] without --all", calls[0].args)
	}

	// An empty output returns no files and no error.
	lfsFakeState(t, "ls-files.txt", "")
	files, err = r.LFSFiles()
	if err != nil {
		t.Fatalf("LFSFiles of an empty listing: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("files of empty listing = %+v, want none", files)
	}

	// A failing ls-files returns the command's own error.
	lfsFakeState(t, "ls-files.fail", "x")
	if _, err := r.LFSFiles(); err == nil {
		t.Fatal("LFSFiles of a failing ls-files returned no error")
	} else if !strings.Contains(err.Error(), "ls-files unsupported in the fixture") {
		t.Fatalf("LFSFiles error = %q, want the stand-in's complaint", err)
	}
	lfsFakeRemove(t, "ls-files.fail")

	// Without git-lfs on PATH, LFSFiles returns an error.
	t.Setenv("PATH", lfsTestPATH(t.TempDir()))
	if _, err := r.LFSFiles(); err == nil {
		t.Fatal("LFSFiles without git-lfs installed returned no error")
	}
}

// The lock list runs git lfs locks --json exactly once, parses each lock's
// path, owner (both nested owner.name and flat ownername, or none) and id,
// preserves paths with spaces, and returns the command's own failure — the
// file list the caller already has must not silently lose the lock answers,
// so the error travels back instead of an empty list.
func TestLFSLocks(t *testing.T) {
	dir := testRepo(t)
	bin := t.TempDir()
	log := writeFakeGitLFS(t, bin)
	t.Setenv("PATH", lfsTestPATH(bin))
	lfsFakeState(t, "locks.json", `[{"path":"assets/a file.bin","owner":{"name":"Ada"},"id":"42"},{"path":"flat.dat","ownername":"Bea","id":"7"},{"path":"assets/no-owner.bin","id":"99"},{"path":"assets/empty-owner.bin","owner":{"name":""},"id":"100"}]`)
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})

	locks, err := r.LFSLocks()
	if err != nil {
		t.Fatalf("LFSLocks: %v", err)
	}
	want := []LFSLockInfo{
		{Path: "assets/a file.bin", Owner: "Ada", ID: "42"},
		{Path: "flat.dat", Owner: "Bea", ID: "7"},
		{Path: "assets/no-owner.bin", Owner: "", ID: "99"},
		{Path: "assets/empty-owner.bin", Owner: "", ID: "100"},
	}
	if !reflect.DeepEqual(locks, want) {
		t.Fatalf("locks = %+v, want %+v", locks, want)
	}
	calls := readFakeLFSLog(t, log)
	if len(calls) != 1 {
		t.Fatalf("LFSLocks ran %d invocations %+v, want exactly one locks", len(calls), calls)
	}
	if !equalStringSlices(calls[0].args, []string{"locks", "--json"}) {
		t.Fatalf("the locks invocation = %v, want [locks --json]", calls[0].args)
	}

	// The lock server refusing — no lock support on the remote — is the
	// command's own error, never an empty list.
	lfsFakeState(t, "locks.fail", "x")
	if _, err := r.LFSLocks(); err == nil {
		t.Fatal("LFSLocks of a failing lock server returned no error")
	} else if !strings.Contains(err.Error(), "locks unsupported in the fixture") {
		t.Fatalf("LFSLocks error = %q, want the stand-in's complaint", err)
	}
	lfsFakeRemove(t, "locks.fail")

	// Empty array and null answers both parse as no locks.
	for _, raw := range []string{"[]", "null"} {
		lfsFakeState(t, "locks.json", raw)
		locks, err = r.LFSLocks()
		if err != nil {
			t.Fatalf("LFSLocks of %s: %v", raw, err)
		}
		if len(locks) != 0 {
			t.Fatalf("locks of %s = %+v, want none", raw, locks)
		}
	}

	// Without git-lfs on PATH, LFSLocks returns an error.
	t.Setenv("PATH", lfsTestPATH(t.TempDir()))
	if _, err := r.LFSLocks(); err == nil {
		t.Fatal("LFSLocks without git-lfs installed returned no error")
	}
}

// equalStringSlices compares two argument lists exactly.
func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
