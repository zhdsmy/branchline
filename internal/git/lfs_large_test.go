package git

// Tests of the staged large-file listing and the per-file tracking of the
// commit warning: every entry shape of the cached raw diff, the batch size
// read of the candidate blobs, and the track writing .gitattributes and
// renormalizing the staged content through the clean filter. The tracking
// runs a shell stand-in for git-lfs under a PATH the test controls, so the
// answers never depend on a git-lfs installed on the machine.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// largeFilesFixtureThreshold is the size the tests measure against: files
// are a few kilobytes, never the megabytes of the real warning.
const largeFilesFixtureThreshold = 4096

// largeFilesTestGit runs a fixture git in dir with the identity configured
// and the global and system configurations cut off, so a machine's own
// settings never leak into a fixture. The arguments are trimmed of their
// trailing newline, as gitIn does.
func largeFilesTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newLargeFilesTestRepo makes a repository with one committed file and
// returns its directory. The caller's writes decide what gets staged.
func newLargeFilesTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	largeFilesTestGit(t, dir, "init", "-q", "-b", "main")
	largeFilesTestGit(t, dir, "config", "user.name", "Ada")
	largeFilesTestGit(t, dir, "config", "user.email", "ada@example.com")
	writeLargeFile(t, dir, "base.txt", 100)
	largeFilesTestGit(t, dir, "add", "base.txt")
	largeFilesTestGit(t, dir, "commit", "-q", "-m", "base")
	return dir
}

// writeLargeFile writes size bytes of repeating content to relPath inside
// dir, so a file's byte count is exact.
func writeLargeFile(t *testing.T, dir, relPath string, size int) {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	line := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n")
	var b []byte
	for len(b)+len(line) <= size {
		b = append(b, line...)
	}
	for len(b) < size {
		b = append(b, 'x')
	}
	if err := os.WriteFile(full, b[:size], 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeSmallFile writes a few bytes to relPath inside dir.
func writeSmallFile(t *testing.T, dir, relPath string) {
	t.Helper()
	full := filepath.Join(dir, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("small\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stage writes the file and stages it, as a user preparing a commit.
func stageFile(t *testing.T, dir, relPath string, size int) {
	t.Helper()
	if size > 0 {
		writeLargeFile(t, dir, relPath, size)
	} else {
		writeSmallFile(t, dir, relPath)
	}
	largeFilesTestGit(t, dir, "add", "--", relPath)
}

// largeFilesCountingExecutor counts every invocation by its first real
// argument — past leading -c key=value pairs — so the number of diff and
// cat-file runs is exact however many probes surround them.
type largeFilesCountingExecutor struct {
	real  *LocalExecutor
	diff  int
	cat   int
	other int
}

func (e *largeFilesCountingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	rest := args
	for len(rest) >= 2 && rest[0] == "-c" {
		rest = rest[2:]
	}
	if len(rest) > 0 {
		switch rest[0] {
		case "diff":
			e.diff++
		case "cat-file":
			e.cat++
		default:
			e.other++
		}
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *largeFilesCountingExecutor) Describe() string { return e.real.Describe() }

// An addition over the threshold — including a path with spaces and
// non-ASCII characters — plus a small one list the over-threshold files
// alone, sorted by path, with their exact byte counts.
func TestStagedLargeFiles(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	stageFile(t, dir, "zeta.bin", 5000)
	stageFile(t, dir, "alpha.bin", 6000)
	stageFile(t, dir, "数据 集/大文件.bin", 5500)
	stageFile(t, dir, "small.txt", 0)

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles: %v", err)
	}
	want := []StagedFileSize{
		{Path: "alpha.bin", Size: 6000},
		{Path: "zeta.bin", Size: 5000},
		{Path: "数据 集/大文件.bin", Size: 5500},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StagedLargeFiles = %+v, want %+v", got, want)
	}
}

// A modified file over the threshold lists, because the staged blob is
// new; an unmodified file never enters the index scan as a candidate.
func TestStagedLargeFilesModified(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	stageFile(t, dir, "data.bin", 100)
	largeFilesTestGit(t, dir, "commit", "-q", "-m", "add data")
	writeLargeFile(t, dir, "data.bin", 5000)
	largeFilesTestGit(t, dir, "add", "--", "data.bin")

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles: %v", err)
	}
	want := []StagedFileSize{{Path: "data.bin", Size: 5000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StagedLargeFiles = %+v, want %+v", got, want)
	}
}

// A pure rename of a large file is not a large staged file: the blob the
// commit would hold already lives in the history. Rewriting its content
// before committing is.
func TestStagedLargeFilesRename(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	stageFile(t, dir, "old-name.bin", 6000)
	largeFilesTestGit(t, dir, "commit", "-q", "-m", "add large")
	largeFilesTestGit(t, dir, "mv", "old-name.bin", "new-name.bin")

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("pure rename: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("pure rename listed %+v, want nothing", got)
	}

	// Content barely changed keeps the rename detection while writing a new
	// blob: the destination lists with the new size.
	writeLargeFile(t, dir, "new-name.bin", 6001)
	largeFilesTestGit(t, dir, "add", "--", "new-name.bin")
	got, err = r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("rename with modification: %v", err)
	}
	want := []StagedFileSize{{Path: "new-name.bin", Size: 6001}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rename with modification = %+v, want %+v", got, want)
	}
}

// A typechange listing a large new blob — a symlink replaced by a large
// file — lists; the reverse direction does not, because the symlink's blob
// is the target's few bytes.
func TestStagedLargeFilesTypechange(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	full := filepath.Join(dir, "link.bin")
	if err := os.Symlink("base.txt", full); err != nil {
		t.Fatal(err)
	}
	largeFilesTestGit(t, dir, "add", "--", "link.bin")
	largeFilesTestGit(t, dir, "commit", "-q", "-m", "add symlink")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	writeLargeFile(t, dir, "link.bin", 5000)
	largeFilesTestGit(t, dir, "add", "--", "link.bin")

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("typechange: %v", err)
	}
	want := []StagedFileSize{{Path: "link.bin", Size: 5000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("typechange = %+v, want %+v", got, want)
	}

	// Back to a symlink: the index blob is the target name, eight bytes.
	largeFilesTestGit(t, dir, "commit", "-q", "-m", "symlink to large file")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("base.txt", full); err != nil {
		t.Fatal(err)
	}
	largeFilesTestGit(t, dir, "add", "--", "link.bin")
	got, err = r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("reverse typechange: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("reverse typechange listed %+v, want nothing", got)
	}
}

// A staged submodule — the gitlink, mode 160000 — is no blob of this
// repository: it is filtered out before cat-file ever runs and never sizes
// into the listing even if its hash resolves to an object over the threshold.
func TestStagedLargeFilesSkipsSubmodules(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	writeLargeFile(t, dir, "tmp-obj.bin", 5000)
	largeObj := largeFilesTestGit(t, dir, "hash-object", "-w", filepath.Join(dir, "tmp-obj.bin"))
	if err := os.Remove(filepath.Join(dir, "tmp-obj.bin")); err != nil {
		t.Fatal(err)
	}
	largeFilesTestGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+largeObj+",vendor/lib")

	counting := &largeFilesCountingExecutor{real: &LocalExecutor{Dir: dir}}
	r := New(counting)
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles (gitlink only): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("StagedLargeFiles with only a gitlink = %+v, want nothing", got)
	}
	if counting.diff != 1 || counting.cat != 0 {
		t.Fatalf("gitlink-only scan ran diff=%d cat-file=%d, want 1 and 0", counting.diff, counting.cat)
	}

	stageFile(t, dir, "data.bin", 5000)
	got, err = r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles: %v", err)
	}
	want := []StagedFileSize{{Path: "data.bin", Size: 5000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StagedLargeFiles with a staged gitlink = %+v, want only %+v", got, want)
	}
}

// A repository without a single commit still scans: empty index returns
// nothing, and staging an addition lists it against the empty tree.
func TestStagedLargeFilesUnborn(t *testing.T) {
	dir := t.TempDir()
	largeFilesTestGit(t, dir, "init", "-q", "-b", "main")
	largeFilesTestGit(t, dir, "config", "user.name", "Ada")
	largeFilesTestGit(t, dir, "config", "user.email", "ada@example.com")

	r := New(&LocalExecutor{Dir: dir})
	empty, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles in an empty unborn repository: %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty unborn StagedLargeFiles = %+v, want nothing", empty)
	}

	stageFile(t, dir, "first.bin", 5000)
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles in an unborn repository: %v", err)
	}
	want := []StagedFileSize{{Path: "first.bin", Size: 5000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unborn StagedLargeFiles = %+v, want %+v", got, want)
	}
}

// Detached HEAD scans the staged index identically to a branch tip, and a
// non-repository directory returns an error rather than an empty list.
func TestStagedLargeFilesDetachedAndError(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	largeFilesTestGit(t, dir, "checkout", "-q", "--detach", "HEAD")
	stageFile(t, dir, "detached.bin", 5000)

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles on detached HEAD: %v", err)
	}
	want := []StagedFileSize{{Path: "detached.bin", Size: 5000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detached HEAD StagedLargeFiles = %+v, want %+v", got, want)
	}

	notRepo := New(&LocalExecutor{Dir: t.TempDir()})
	if _, err := notRepo.StagedLargeFiles(largeFilesFixtureThreshold); err == nil {
		t.Fatal("StagedLargeFiles in a non-git directory returned nil error")
	}
}

// Only a file strictly over the threshold warns: exactly at it is small
// enough.
func TestStagedLargeFilesThresholdBoundary(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	stageFile(t, dir, "exact.bin", largeFilesFixtureThreshold)
	stageFile(t, dir, "over.bin", largeFilesFixtureThreshold+1)

	r := New(&LocalExecutor{Dir: dir})
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles: %v", err)
	}
	want := []StagedFileSize{{Path: "over.bin", Size: largeFilesFixtureThreshold + 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("boundary StagedLargeFiles = %+v, want only the strictly-over %+v", got, want)
	}
}

// Without candidates the scan is the cached diff alone: no cat-file ever
// runs, and even the diff does not run once an operation is not in play —
// the caller decides when to ask. With candidates the read costs exactly
// one diff and one batch size lookup, however many files.
func TestStagedLargeFilesCommandCount(t *testing.T) {
	dir := newLargeFilesTestRepo(t)

	counting := &largeFilesCountingExecutor{real: &LocalExecutor{Dir: dir}}
	r := New(counting)
	got, err := r.StagedLargeFiles(largeFilesFixtureThreshold)
	if err != nil {
		t.Fatalf("StagedLargeFiles: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("small files listed %+v, want nothing", got)
	}
	if counting.diff != 1 || counting.cat != 0 {
		t.Fatalf("without candidates diff ran %d and cat-file %d times, want 1 and 0", counting.diff, counting.cat)
	}

	stageFile(t, dir, "one.bin", 5000)
	stageFile(t, dir, "two.bin", 6000)
	stageFile(t, dir, "three.bin", 7000)
	counting.diff, counting.cat = 0, 0
	if _, err := r.StagedLargeFiles(largeFilesFixtureThreshold); err != nil {
		t.Fatalf("StagedLargeFiles with candidates: %v", err)
	}
	if counting.diff != 1 || counting.cat != 1 {
		t.Fatalf("with three candidates diff ran %d and cat-file %d times, want 1 and 1", counting.diff, counting.cat)
	}
}

// fakeGitLFSLargeScript is the stand-in git-lfs of the tracking tests: it
// records every invocation's arguments NUL-separated and newline-terminated
// into $LFS_FAKE_LOG, appends a tracked line per pattern of track to the
// working tree's .gitattributes — honoring --filename the way git-lfs does,
// writing the argument as given — and answers clean with the fixed pointer
// text of the fixture, so the renormalized index provably holds the filter's
// output.
const fakeGitLFSLargeScript = `#!/bin/sh
if [ -n "$LFS_FAKE_LOG" ]; then
  printf '%s\0' "$@" >> "$LFS_FAKE_LOG"
  printf '\n' >> "$LFS_FAKE_LOG"
fi
case "$1" in
  version)
    printf '%s\n' 'git-lfs/3.6.1 (fixture; test fake) linux/amd64; go 1.25'
    ;;
  install)
    git config --global filter.lfs.clean "git-lfs clean -- %f"
    git config --global filter.lfs.process "git-lfs filter-process"
    git config --global filter.lfs.required true
    ;;
  track)
    shift
    if [ "$1" = "--filename" ]; then shift; fi
    if [ "$1" = "--" ]; then shift; fi
    if [ -s .gitattributes ] && [ -n "$(tail -c 1 .gitattributes)" ]; then
      printf '\n' >> .gitattributes
    fi
    for p in "$@"; do
      esc=$(printf '%s' "$p" | sed -e 's/\\/\\\\/g' -e 's/\*/\\*/g' -e 's/?/\\?/g' -e 's/\[/\\[/g' -e 's/\]/\\]/g' -e 's/ /[[:space:]]/g')
      printf '%s filter=lfs diff=lfs merge=lfs -text\n' "$esc" >> .gitattributes
    done
    ;;
  clean)
    printf '%s\n' 'version https://git-lfs.github.com/spec/v1'
    printf '%s\n' 'oid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef'
    printf '%s\n' 'size 5000'
    ;;
  *)
    printf '%s\n' "git-lfs fixture: unexpected command $1" >&2
    exit 2
    ;;
esac
`

// installLargeFilesLFS installs the tracking stand-in under a controlled
// PATH and returns the path of its invocation log. /usr/bin and /bin are
// the system directories macOS protects, so the lookup answers the same
// whether or not the machine has a real git-lfs.
func installLargeFilesLFS(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git-lfs"), []byte(fakeGitLFSLargeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "lfs-invocations.log")
	t.Setenv("LFS_FAKE_LOG", log)
	t.Setenv("PATH", strings.Join([]string{bin, "/usr/bin", "/bin"}, string(os.PathListSeparator)))
	return log
}

// readLargeFilesLFSLog parses the stand-in's log: one record per
// invocation, the arguments without the program name.
func readLargeFilesLFSLog(t *testing.T, log string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the stand-in's log: %v", err)
	}
	var out [][]string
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
		out = append(out, args)
	}
	return out
}

// Tracking the listed files runs one git lfs track with --filename over the
// exact paths, stages .gitattributes, and renormalizes the staged blobs: the
// index afterwards holds the clean filter's pointer text for the large
// files, while nothing is committed and the small file is untouched.
func TestLFSTrackFiles(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	log := installLargeFilesLFS(t)
	largeFilesTestGit(t, dir, "config", "filter.lfs.clean", "git-lfs clean -- %f")
	stageFile(t, dir, "large one.bin", 5000)
	stageFile(t, dir, "sub/large two.bin", 6000)
	stageFile(t, dir, "small.txt", 0)

	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})
	if err := r.LFSTrackFiles([]string{"large one.bin", "sub/large two.bin"}); err != nil {
		t.Fatalf("LFSTrackFiles: %v", err)
	}

	// The track invocation carries --filename and the exact paths after the
	// separator — one invocation, both files.
	var tracks [][]string
	for _, args := range readLargeFilesLFSLog(t, log) {
		if len(args) > 0 && args[0] == "track" {
			tracks = append(tracks, args)
		}
	}
	wantTrack := []string{"track", "--filename", "--", "large one.bin", "sub/large two.bin"}
	if len(tracks) != 1 || !reflect.DeepEqual(tracks[0], wantTrack) {
		t.Fatalf("track invocations = %v, want exactly one %v", tracks, wantTrack)
	}

	// .gitattributes records both paths — spaces surviving through the NUL
	// separation — and is itself staged.
	attributes := largeFilesTestGit(t, dir, "show", ":.gitattributes")
	for _, want := range []string{"large[[:space:]]one.bin filter=lfs", "sub/large[[:space:]]two.bin filter=lfs"} {
		if !strings.Contains(attributes, want) {
			t.Errorf("staged .gitattributes = %q, want %q in it", attributes, want)
		}
	}
	// The escaped patterns genuinely match the files: real git check-attr
	// answers lfs for both paths, spaces and all.
	for _, path := range []string{"large one.bin", "sub/large two.bin"} {
		if got := largeFilesTestGit(t, dir, "check-attr", "filter", "--", path); !strings.HasSuffix(got, "filter: lfs") {
			t.Errorf("check-attr filter of %q = %q, want lfs", path, got)
		}
	}

	// The staged blobs of the large files are the fixture's pointer text:
	// renormalize ran the clean filter over their staged content.
	for _, path := range []string{"large one.bin", "sub/large two.bin"} {
		blob := largeFilesTestGit(t, dir, "show", ":"+path)
		if !strings.HasPrefix(blob, "version https://git-lfs.github.com/spec/v1") {
			t.Errorf("staged blob of %q = %q, want the filter's pointer text", path, blob)
		}
	}
	// The small file the track never named keeps its own bytes.
	if blob := largeFilesTestGit(t, dir, "show", ":small.txt"); blob != "small" {
		t.Errorf("staged small.txt = %q, want its own content", blob)
	}

	// Nothing was committed: HEAD is still the initial commit, and the
	// renormalized files wait in the index for the user.
	if subject := largeFilesTestGit(t, dir, "log", "-1", "--format=%s"); subject != "base" {
		t.Errorf("HEAD subject = %q, want base: the track committed nothing", subject)
	}
	if count := largeFilesTestGit(t, dir, "diff", "--cached", "--name-only"); !strings.Contains(count, "large one.bin") {
		t.Errorf("the renormalized file is not staged: %q", count)
	}
}

// A track that names nothing is refused before git-lfs runs at all.
func TestLFSTrackFilesEmpty(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	log := installLargeFilesLFS(t)
	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})
	if err := r.LFSTrackFiles(nil); err == nil {
		t.Fatal("an empty path list was tracked")
	}
	for _, args := range readLargeFilesLFSLog(t, log) {
		if len(args) > 0 && args[0] == "track" {
			t.Fatalf("git-lfs track ran for an empty list: %v", args)
		}
	}
}

// When .gitattributes already exists with other rules (even without a
// trailing newline), LFSTrackFiles appends the new LFS rule rather than
// overwriting existing attributes, stages the merged file, and renormalizes
// only the listed path without committing.
func TestLFSTrackFilesAppendsExistingAttributes(t *testing.T) {
	dir := newLargeFilesTestRepo(t)
	log := installLargeFilesLFS(t)
	_ = log
	largeFilesTestGit(t, dir, "config", "filter.lfs.clean", "git-lfs clean -- %f")

	existing := "*.txt text eol=lf\n*.png binary"
	if err := os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	largeFilesTestGit(t, dir, "add", "--", ".gitattributes")
	largeFilesTestGit(t, dir, "commit", "-q", "-m", "existing attributes")
	stageFile(t, dir, "big file.bin", 5000)

	r := New(&LocalExecutor{Dir: dir, Path: PathProcess})
	if err := r.LFSTrackFiles([]string{"big file.bin"}); err != nil {
		t.Fatalf("LFSTrackFiles: %v", err)
	}

	stagedAttrs := largeFilesTestGit(t, dir, "show", ":.gitattributes")
	for _, want := range []string{"*.txt text eol=lf", "*.png binary", "big[[:space:]]file.bin filter=lfs"} {
		if !strings.Contains(stagedAttrs, want) {
			t.Errorf("staged .gitattributes = %q, want %q preserved", stagedAttrs, want)
		}
	}
	if got := largeFilesTestGit(t, dir, "check-attr", "eol", "--", "note.txt"); !strings.HasSuffix(got, "eol: lf") {
		t.Errorf("existing eol rule lost: check-attr = %q", got)
	}
	if got := largeFilesTestGit(t, dir, "check-attr", "binary", "--", "pic.png"); !strings.HasSuffix(got, "binary: set") {
		t.Errorf("existing binary rule lost: check-attr = %q", got)
	}
	if got := largeFilesTestGit(t, dir, "check-attr", "filter", "--", "big file.bin"); !strings.HasSuffix(got, "filter: lfs") {
		t.Errorf("new LFS rule missing: check-attr = %q", got)
	}
	if blob := largeFilesTestGit(t, dir, "show", ":big file.bin"); !strings.HasPrefix(blob, "version https://git-lfs.github.com/spec/v1") {
		t.Errorf("staged blob of big file.bin = %q, want pointer text", blob)
	}
	if subject := largeFilesTestGit(t, dir, "log", "-1", "--format=%s"); subject != "existing attributes" {
		t.Errorf("HEAD subject = %q, want existing attributes (track must not commit)", subject)
	}
}
