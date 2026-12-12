package app

// UI tests of the large-file commit warning: the dialog a commit staging
// payloads over the threshold opens instead of committing, its Commit
// Anyway retry from the captured values, the Track with Git LFS path
// writing .gitattributes and renormalizing the staged blobs without
// committing, the cancel paths, and the states the scan skips. Every test
// runs a shell stand-in for git-lfs under a PATH the test controls, and
// the threshold drops to kilobytes through the package variable, so the
// fixtures never write megabytes.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/diffview"
	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// fakeGitLFSWarnScript is the git-lfs stand-in of the warning tests: it
// records every invocation's arguments NUL-separated and newline-terminated
// into $LFS_FAKE_LOG, answers version with the fixed 3.6.1 line, appends a
// tracked line per pattern of track to the working tree's .gitattributes —
// escaping exactly the way git-lfs writes --filename patterns, verified
// against git-lfs 3.8.1 — and answers clean with the fixed pointer text of
// the fixture, so a renormalized index provably holds the filter's output.
const fakeGitLFSWarnScript = `#!/bin/sh
if [ -n "$LFS_FAKE_LOG" ]; then
  printf '%s\0' "$@" >> "$LFS_FAKE_LOG"
  printf '\n' >> "$LFS_FAKE_LOG"
fi
case "$1" in
  version)
    printf '%s\n' 'git-lfs/3.6.1 (fixture; test fake) linux/amd64; go 1.25'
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

// installLargeFilesWarnEnv puts the warning tests in control of everything
// the git-lfs lookup reads: the stand-in in a disposable bin directory when
// installed is set, a PATH of exactly that directory and the protected
// system ones, an isolated global configuration, and an openRepoFn keeping
// the process PATH instead of adding the Homebrew directories. It returns
// the path of the stand-in's invocation log.
func installLargeFilesWarnEnv(t *testing.T, h *testHarness, installed bool) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "lfs-invocations.log")
	if installed {
		if err := os.WriteFile(filepath.Join(bin, "git-lfs"), []byte(fakeGitLFSWarnScript), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LFS_FAKE_LOG", log)
	t.Setenv("PATH", strings.Join([]string{bin, "/usr/bin", "/bin"}, string(os.PathListSeparator)))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return git.New(meta.ExecutorWith("", git.Trace{}, string(git.PathProcess)))
	}
	return log
}

// warnInvocations parses the stand-in's log: one record per invocation,
// the arguments without the program name.
func warnInvocations(t *testing.T, log string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(log)
	if err != nil {
		return nil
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

// warnInvocationCount counts the stand-in's invocations of verb.
func warnInvocationCount(t *testing.T, log, verb string) int {
	t.Helper()
	n := 0
	for _, args := range warnInvocations(t, log) {
		if len(args) > 0 && args[0] == verb {
			n++
		}
	}
	return n
}

// lowerLargeFileThreshold drops the warning threshold to kilobytes for the
// test and restores it in the cleanup: the fixtures write kilobyte files,
// never the megabytes of the real warning.
func lowerLargeFileThreshold(t *testing.T) int64 {
	t.Helper()
	old := largeFileWarnBytes
	largeFileWarnBytes = 4096
	t.Cleanup(func() { largeFileWarnBytes = old })
	return largeFileWarnBytes
}

// writeWarnLargeFileUnstaged writes size bytes of repeating content to
// relPath in the fixture without staging it, so callers staging many files
// can run a single git add.
func writeWarnLargeFileUnstaged(t *testing.T, f *gitRepoFixture, relPath string, size int) {
	t.Helper()
	line := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"
	var b []byte
	for len(b)+len(line) <= size {
		b = append(b, line...)
	}
	for len(b) < size {
		b = append(b, 'x')
	}
	f.WriteFile(relPath, string(b[:size]))
}

// writeWarnLargeFile writes size bytes of repeating content to relPath in
// the fixture and stages it.
func writeWarnLargeFile(t *testing.T, f *gitRepoFixture, relPath string, size int) {
	t.Helper()
	writeWarnLargeFileUnstaged(t, f, relPath, size)
	f.Git("add", "--", relPath)
}

// assertLatestCommitActivityErr verifies that the newest Activity entry is a
// failed Commit carrying wantErr, and that the Activity window renders it.
func assertLatestCommitActivityErr(t *testing.T, h *testHarness, wantErr string) {
	t.Helper()
	entries := activityEntries(h)
	if len(entries) == 0 {
		t.Fatalf("no Activity entries recorded; want Commit error %q", wantErr)
	}
	last := entries[len(entries)-1]
	if last.Label != "Commit" || last.Status() != activity.Failed {
		t.Fatalf("latest Activity entry = (%q, %q), want (\"Commit\", %q)", last.Label, last.Status(), activity.Failed)
	}
	if last.Err != wantErr {
		t.Fatalf("latest Activity entry error = %q, want %q", last.Err, wantErr)
	}
	act := newActivityTester(t, h)
	if !act.HasText(wantErr) {
		t.Errorf("Activity window missing %q; texts=%q", wantErr, act.Texts())
	}
}

func TestLargeFileWarningRejectsNewIndex(t *testing.T) {
	for _, file := range []string{"shown.bin", "later.bin"} {
		t.Run(file, func(t *testing.T) {
			lowerLargeFileThreshold(t)
			r := newGitRepo(t, "changed-index")
			before := r.CommitFile("base", "base\n", "initial")
			writeWarnLargeFile(t, r, "shown.bin", 5000)
			h, _ := openWarnHarness(t, r, true)
			typeCommitMessage(t, h, "confirm shown.bin")
			mustClick(t, h, "Commit")
			h.drain()
			writeWarnLargeFile(t, r, file, 6500)
			clickWarnButton(t, h, "Commit Anyway")
			h.drain()
			if strings.TrimSpace(r.Git("rev-parse", "HEAD")) != before || h.app.changesView.message != "confirm shown.bin" || h.app.session.ActionErr() == nil {
				t.Fatal("the changed index must stop the retry and preserve the draft")
			}
		})
	}
}

// openWarnHarness opens the fixture in a harness with the warning
// environment installed, drained.
func openWarnHarness(t *testing.T, f *gitRepoFixture, installed bool) (*testHarness, string) {
	t.Helper()
	h := newTestApp(t)
	log := installLargeFilesWarnEnv(t, h, installed)
	h.openRepo(f.StoreRepo())
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("initial snapshot load failed: %v", err)
	}
	return h, log
}

// largeFilesStateOf returns the app's warning dialog state.
func largeFilesStateOf(h *testHarness) *largeFilesUIState {
	return largeFilesUI(h.app)
}

// clickWarnButton clicks the dialog's button with the exact accessibility
// label, requiring it present and enabled.
func clickWarnButton(t *testing.T, h *testHarness, label string) {
	t.Helper()
	btn, ok := h.ui.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("no button %q; texts=%q", label, h.ui.Texts())
	}
	if btn.Disabled {
		t.Fatalf("button %q is disabled; texts=%q", label, h.ui.Texts())
	}
	h.ui.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
	h.ui.Frame()
}

// A commit staging payloads over the threshold never runs: HEAD stays where
// it was, the dialog opens listing the files with their sizes (capped at
// twenty rows with an overflow count), small files are omitted, the setup
// hint shows when LFS is uninitialized, the draft survives, no write error
// shows in the commit box, and Activity records the plural refusal text.
func TestLargeFileCommitWarningOpensDialog(t *testing.T) {
	lowerLargeFileThreshold(t)
	repo := newGitRepo(t, "largefile-dialog")
	head := repo.CommitFile("base.txt", "base\n", "initial commit")
	writeWarnLargeFileUnstaged(t, repo, "big one.bin", 5000)
	writeWarnLargeFileUnstaged(t, repo, "big two.bin", 6000)
	writeWarnLargeFileUnstaged(t, repo, "small.txt", 8)
	for i := 0; i < 21; i++ {
		writeWarnLargeFileUnstaged(t, repo, "z-"+fmt.Sprintf("%02d", i)+".bin", 5000)
	}
	repo.Git("add", "-A")

	h, _ := openWarnHarness(t, repo, true)
	typeCommitMessage(t, h, "add the big files")
	mustClick(t, h, "Commit")
	h.drain()

	if got := headOf(t, repo); got != head {
		t.Fatalf("HEAD moved to %s: the warning committed", got)
	}
	st := largeFilesStateOf(h)
	if !st.open {
		t.Fatalf("the dialog did not open; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Large Files Not in Git LFS") {
		t.Errorf("the dialog title is missing; texts=%q", h.ui.Texts())
	}
	// The number is the threshold's: the fixture's kilobytes render without
	// the fractional part a round number never needs.
	if !h.ui.HasText("These staged files are larger than 4 KB and are not tracked by Git LFS. Hosting services may reject them when you push.") {
		t.Errorf("the warning body is missing; texts=%q", h.ui.Texts())
	}
	if len(st.files) != 23 {
		t.Fatalf("the dialog state holds %d files, want 23", len(st.files))
	}
	if st.files[0].Path != "big one.bin" || st.files[1].Path != "big two.bin" {
		t.Errorf("the dialog's leading files = %+v, want big one.bin then big two.bin", st.files[:2])
	}
	for _, want := range []string{"big one.bin", "big two.bin", diffview.FormatBytes(5000), diffview.FormatBytes(6000), "z-17.bin", "and 3 more"} {
		if countAccessNamed(h.ui, want) == 0 {
			t.Errorf("the dialog does not show %q; texts=%q", want, h.ui.Texts())
		}
	}
	// Sorted alphabetically: big one.bin, big two.bin, z-00..z-17 occupy the
	// twenty visible rows; z-18..z-20 fold into "and 3 more", and small.txt
	// is excluded altogether.
	if countAccessNamed(h.ui, "z-18.bin") > 0 {
		t.Error("the twenty-first file shows past the cap")
	}
	if countAccessNamed(h.ui, "small.txt") > 0 {
		t.Error("the small file lists in the dialog")
	}
	// This repository never initialized the filters: the hint for the
	// missing setup shows, and no Track button offers what cannot run.
	if !h.ui.HasText("Set up Git LFS in Repository → Git LFS… to track these files.") {
		t.Errorf("the setup hint is missing on an uninitialized repository; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Track with Git LFS"); ok {
		t.Error("the Track button shows on an uninitialized repository")
	}
	if got := h.app.changesView.message; got != "add the big files" {
		t.Errorf("the draft = %q after the refusal, want it kept", got)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Errorf("the refusal shows as a write error: %v", err)
	}
	assertLatestCommitActivityErr(t, h, "23 staged files are larger than the warning threshold and not tracked by Git LFS")
}

// Commit Anyway commits with the values captured when the dialog opened:
// the draft, the amend choice, the Signed-off-by option and the Push After
// Commit preference of that moment, not whatever the box or settings say
// when the button is clicked.
func TestLargeFileCommitAnywayUsesCapturedValues(t *testing.T) {
	lowerLargeFileThreshold(t)
	repo := newGitRepo(t, "largefile-anyway")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	bareDir := repo.AddBareRemote("origin")
	writeWarnLargeFile(t, repo, "work.bin", 5000)

	h, _ := openWarnHarness(t, repo, true)
	settings := h.store.Settings()
	settings.SignedOffBy = true
	if err := h.store.SetSettings(settings); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}
	popoverPresentation(t, h)
	togglePushAfterCommit(t, h)
	if !h.store.Settings().PushAfterCommit {
		t.Fatal("Push After Commit did not toggle on")
	}
	typeCommitMessage(t, h, "work to push")
	mustClick(t, h, "Commit and Push")
	h.drain()
	if !largeFilesStateOf(h).open {
		t.Fatalf("the dialog did not open; texts=%q", h.ui.Texts())
	}

	// Mutating the draft, the amend flag, SignedOffBy and PushAfterCommit
	// behind the dialog's back changes nothing the retry commits or pushes.
	h.app.changesView.message = "the edited message"
	h.app.changesView.amend = true
	settings = h.store.Settings()
	settings.PushAfterCommit = false
	settings.SignedOffBy = false
	if err := h.store.SetSettings(settings); err != nil {
		t.Fatalf("SetSettings: %v", err)
	}

	clickWarnButton(t, h, "Commit Anyway")
	h.drain()
	h.drain()

	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "work to push" {
		t.Fatalf("the commit subject = %q, want the captured message", subject)
	}
	if body := repo.Git("log", "-1", "--format=%B"); !strings.Contains(body, "Signed-off-by:") {
		t.Fatalf("the commit body = %q, want Signed-off-by from the captured option", body)
	}
	if parents := strings.TrimSpace(repo.Git("log", "-1", "--format=%P")); len(strings.Fields(parents)) != 1 {
		t.Fatalf("the commit has parents %q, want one: amend was re-read from the box", parents)
	}
	if largeFilesStateOf(h).open {
		t.Error("the dialog stayed open after Commit Anyway")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Errorf("the retried commit shows a write error: %v", err)
	}
	local := headOf(t, repo)
	remote := strings.TrimSpace(runGitCommand(t, bareDir, "rev-parse", "refs/heads/main"))
	if remote != local {
		t.Fatalf("the remote main = %s, want the pushed %s: Push After Commit did not fire", remote, local)
	}
}

// Cancel and Escape write nothing anywhere and keep the draft; when
// trackable, Enter activates the rightmost Track with Git LFS button,
// appending to existing .gitattributes rules, staging it, renormalizing the
// staged blobs into pointer text without committing, and letting the user
// commit the pointers cleanly.
func TestLargeFileTrackAndCancelPaths(t *testing.T) {
	lowerLargeFileThreshold(t)
	repo := newGitRepo(t, "largefile-track")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	head := repo.CommitFile(".gitattributes", "*.txt text eol=lf\n", "seed attributes")
	repo.Git("config", "filter.lfs.clean", "git-lfs clean -- %f")
	writeWarnLargeFileUnstaged(t, repo, "big one.bin", 5000)
	writeWarnLargeFileUnstaged(t, repo, "sub/big two.bin", 6000)
	repo.Git("add", "--", "big one.bin", "sub/big two.bin")

	h, log := openWarnHarness(t, repo, true)
	typeCommitMessage(t, h, "add the big files")
	mustClick(t, h, "Commit")
	h.drain()
	if !largeFilesStateOf(h).open {
		t.Fatalf("the dialog did not open; texts=%q", h.ui.Texts())
	}

	// Cancel writes nothing and keeps the draft.
	clickWarnButton(t, h, "Cancel")
	h.drain()
	if largeFilesStateOf(h).open {
		t.Error("the dialog stayed open after Cancel")
	}
	if got := headOf(t, repo); got != head {
		t.Fatalf("HEAD moved to %s after Cancel", got)
	}
	if warnInvocationCount(t, log, "track") != 0 {
		t.Errorf("git-lfs track ran after Cancel")
	}
	if attrs := repo.Git("status", "--porcelain", "--", ".gitattributes"); strings.TrimSpace(attrs) != "" {
		t.Errorf(".gitattributes changed after Cancel: %q", attrs)
	}
	if got := h.app.changesView.message; got != "add the big files" {
		t.Errorf("the draft = %q after Cancel, want it kept", got)
	}

	// Escape answers identically to Cancel.
	mustClick(t, h, "Commit")
	h.drain()
	if !largeFilesStateOf(h).open {
		t.Fatalf("the dialog did not reopen; texts=%q", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if largeFilesStateOf(h).open {
		t.Error("the dialog stayed open after Escape")
	}
	if got := headOf(t, repo); got != head {
		t.Fatalf("HEAD moved to %s after Escape", got)
	}
	if got := h.app.changesView.message; got != "add the big files" {
		t.Errorf("the draft = %q after Escape, want it kept", got)
	}
	if n := warnInvocationCount(t, log, "track"); n != 0 {
		t.Errorf("git-lfs track ran %d times across the cancel paths, want 0", n)
	}

	// Track with Git LFS via Enter (the rightmost primary button when
	// trackable): preserves existing .gitattributes, tracks both files,
	// renormalizes their staged blobs to pointers, and commits nothing.
	mustClick(t, h, "Commit")
	h.drain()
	if !largeFilesStateOf(h).open {
		t.Fatalf("the dialog did not reopen for track; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Track with Git LFS"); !ok {
		t.Fatalf("Track with Git LFS button missing when trackable; texts=%q", h.ui.Texts())
	}
	h.ui.Key(0, ui.KeyEnter)
	h.drain()

	if got := headOf(t, repo); got != head {
		t.Fatalf("HEAD moved to %s: Enter committed instead of tracking", got)
	}
	if largeFilesStateOf(h).open {
		t.Error("the dialog stayed open after the track")
	}
	if warnInvocationCount(t, log, "track") != 1 {
		t.Fatalf("git-lfs track ran %d times, want 1", warnInvocationCount(t, log, "track"))
	}
	trackSeen := false
	for _, args := range warnInvocations(t, log) {
		if len(args) > 0 && args[0] == "track" {
			want := []string{"track", "--filename", "--", "big one.bin", "sub/big two.bin"}
			if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
				t.Fatalf("the track invocation = %v, want %v", args, want)
			}
			trackSeen = true
		}
	}
	if !trackSeen {
		t.Fatal("no track invocation recorded")
	}

	attributes := strings.TrimSpace(repo.Git("show", ":.gitattributes"))
	for _, want := range []string{"*.txt text eol=lf", "big[[:space:]]one.bin filter=lfs", "sub/big[[:space:]]two.bin filter=lfs"} {
		if !strings.Contains(attributes, want) {
			t.Errorf("staged .gitattributes = %q, want %q in it", attributes, want)
		}
	}
	for _, path := range []string{"big one.bin", "sub/big two.bin"} {
		blob := repo.Git("show", ":"+path)
		if !strings.HasPrefix(blob, "version https://git-lfs.github.com/spec/v1") {
			t.Errorf("staged blob of %q = %q, want the pointer text", path, blob)
		}
	}
	if !h.ui.HasText("Tracked 2 files with Git LFS") {
		t.Errorf("the toast is missing; texts=%q", h.ui.Texts())
	}
	if got := h.app.changesView.message; got != "add the big files" {
		t.Errorf("the draft = %q after the track, want it kept", got)
	}
	// The user commits the pointers with the ordinary commit — which now
	// scans clean: pointer blobs are a hundred bytes, far under the
	// threshold. The shortcut drives it because the track's toast still
	// covers the button in this frame.
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.drain()
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "add the big files" {
		t.Fatalf("the follow-up commit subject = %q, want the draft", subject)
	}
	if largeFilesStateOf(h).open {
		t.Error("the pointer commit re-opened the warning")
	}
}

// Without git-lfs on the machine the dialog carries the setup hint, no
// Track button, Activity records the singular refusal message, and Enter
// runs Commit Anyway.
func TestLargeFileCannotTrackHintAndEnterCommits(t *testing.T) {
	lowerLargeFileThreshold(t)
	repo := newGitRepo(t, "largefile-notrack")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	writeWarnLargeFile(t, repo, "big.bin", 5000)

	h, _ := openWarnHarness(t, repo, false)
	typeCommitMessage(t, h, "commit without lfs")
	mustClick(t, h, "Commit")
	h.drain()

	st := largeFilesStateOf(h)
	if !st.open {
		t.Fatalf("the dialog did not open; texts=%q", h.ui.Texts())
	}
	if st.canTrack {
		t.Error("canTrack is true without git-lfs installed")
	}
	if !h.ui.HasText("Set up Git LFS in Repository → Git LFS… to track these files.") {
		t.Errorf("the setup hint is missing; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleButton, "Track with Git LFS"); ok {
		t.Error("the Track button shows without git-lfs")
	}
	assertLatestCommitActivityErr(t, h, "1 staged file is larger than the warning threshold and not tracked by Git LFS")

	h.ui.Key(0, ui.KeyEnter)
	h.drain()
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "commit without lfs" {
		t.Fatalf("Enter did not run Commit Anyway: subject = %q", subject)
	}
}

// countLargeFileScanCommands returns the executor-level invocation counts of
// the two scan commands — cached raw diff and cat-file batch-check — proving
// they are counted at the executor even though the scan runs on an unlogged
// copy of the repository.
func countLargeFileScanCommands(rec *commandRecorder) (diffs, catFiles int) {
	diffs = rec.countInvocations(func(args []string) bool {
		if !gitSubcommandIs(args, "diff") {
			return false
		}
		for _, a := range args {
			if a == "--cached" {
				return true
			}
		}
		return false
	})
	catFiles = rec.countInvocations(func(args []string) bool {
		if !gitSubcommandIs(args, "cat-file") {
			return false
		}
		for _, a := range args {
			if strings.HasPrefix(a, "--batch-check") {
				return true
			}
		}
		return false
	})
	return diffs, catFiles
}

// A commit without large files runs exactly as it always did, the scan
// costing one cached diff and one cat-file batch-check inside the write and
// nothing more — counted at the executor, not the capped command log.
func TestLargeFilePlainCommitScansOnce(t *testing.T) {
	lowerLargeFileThreshold(t)
	repo := newGitRepo(t, "largefile-plainscan")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	repo.WriteFile("small.txt", "small\n")
	repo.Git("add", "--", "small.txt")

	rec := &commandRecorder{}
	h := newTestApp(t)
	installLargeFilesWarnEnv(t, h, true)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	h.openRepo(repo.StoreRepo())
	h.drain()

	typeCommitMessage(t, h, "small commit")
	diffsBefore, catsBefore := countLargeFileScanCommands(rec)
	mustClick(t, h, "Commit")
	h.drain()

	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "small commit" {
		t.Fatalf("the plain commit did not land: subject = %q", subject)
	}
	diffsAfter, catsAfter := countLargeFileScanCommands(rec)
	if n := diffsAfter - diffsBefore; n != 1 {
		t.Fatalf("the commit ran %d cached diffs, want exactly 1", n)
	}
	if n := catsAfter - catsBefore; n != 1 {
		t.Fatalf("the commit ran %d cat-file --batch-check calls, want exactly 1", n)
	}
	if largeFilesStateOf(h).open {
		t.Error("the dialog opened for a small file")
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Errorf("the plain commit shows a write error: %v", err)
	}
}

// The commit finishing a merge never scans: the staged resolution came
// from the operation's own commits, so even a large payload in it commits
// without a single cached diff or cat-file batch-check.
func TestLargeFileMergeInProgressSkipsScan(t *testing.T) {
	lowerLargeFileThreshold(t)
	repo := newGitRepo(t, "largefile-merge")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	writeWarnLargeFile(t, repo, "big.bin", 5000)
	repo.Git("checkout", "-q", "-b", "feature")
	repo.Git("commit", "-q", "-m", "feature work")
	repo.Git("checkout", "-q", "main")
	repo.CommitFile("other.txt", "other\n", "other work")
	repo.Git("merge", "--no-commit", "--no-ff", "feature")
	if state := repo.Git("status", "--porcelain=v2", "--branch"); !strings.Contains(state, "big.bin") {
		t.Fatalf("the fixture merge never staged the big file: %q", state)
	}

	rec := &commandRecorder{}
	h := newTestApp(t)
	installLargeFilesWarnEnv(t, h, true)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	h.openRepo(repo.StoreRepo())
	h.drain()
	h.drain()

	if st := h.app.session.Snapshot().Status; st.State == "" {
		t.Fatalf("the fixture is not in a merge state: %+v", st)
	}
	typeCommitMessage(t, h, "finish the merge")
	diffsBefore, catsBefore := countLargeFileScanCommands(rec)
	mustClick(t, h, "Commit")
	h.drain()

	diffsAfter, catsAfter := countLargeFileScanCommands(rec)
	if n := diffsAfter - diffsBefore; n != 0 {
		t.Fatalf("the merge commit ran %d cached diffs, want 0: operations never scan", n)
	}
	if n := catsAfter - catsBefore; n != 0 {
		t.Fatalf("the merge commit ran %d cat-file --batch-check calls, want 0: operations never scan", n)
	}
	if subject := strings.TrimSpace(repo.Git("log", "-1", "--format=%s")); subject != "finish the merge" {
		t.Fatalf("the merge commit did not land: subject = %q", subject)
	}
	if largeFilesStateOf(h).open {
		t.Error("the dialog opened during a merge")
	}
}

// Switching repositories closes the dialog and drops the captured plan:
// nothing of the old repository waits to commit in the new one, and
// reopening the original repository never resurrects the warning.
func TestLargeFileRepoSwitchClosesDialog(t *testing.T) {
	lowerLargeFileThreshold(t)
	repoA := newGitRepo(t, "largefile-switch-a")
	headA := repoA.CommitFile("base.txt", "base\n", "initial commit")
	writeWarnLargeFile(t, repoA, "big.bin", 5000)
	repoB := newGitRepo(t, "largefile-switch-b")
	repoB.CommitFile("b.txt", "b\n", "repo b initial")

	h, _ := openWarnHarness(t, repoA, true)
	typeCommitMessage(t, h, "switching away")
	mustClick(t, h, "Commit")
	h.drain()
	if !largeFilesStateOf(h).open {
		t.Fatalf("the dialog did not open; texts=%q", h.ui.Texts())
	}

	h.openRepo(repoB.StoreRepo())
	for h.app.session.Loading() {
		h.queue.RunNext(t)
	}
	h.drain()
	if largeFilesStateOf(h).open {
		t.Fatal("the dialog survived the repository switch")
	}

	// Back on the original repository the warning is gone for good: its
	// captured plan dropped with the generation.
	h.openRepo(repoA.StoreRepo())
	for h.app.session.Loading() {
		h.queue.RunNext(t)
	}
	h.drain()
	if largeFilesStateOf(h).open {
		t.Fatal("returning to the original repository reopened the warning")
	}
	if got := headOf(t, repoA); got != headA {
		t.Fatalf("repo A HEAD moved from %s to %s across the switch", headA, got)
	}
	if subject := strings.TrimSpace(repoA.Git("log", "-1", "--format=%s")); subject != "initial commit" {
		t.Errorf("repo A's HEAD subject = %q: something committed across the switch", subject)
	}
}
