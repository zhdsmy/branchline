package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// stubPatchSavePicker replaces the Save as Patch system dialog with answer for
// the test, recording every invocation — the options the menu item built and
// how often the picker ran — and restores the production picker afterwards.
// Choosing an item while the picker already answered makes the test fail at
// the assertion of the count.
type patchSavePickerCapture struct {
	mu     sync.Mutex
	opts   []mygo.SaveDialogOptions
	answer func() (string, error)
}

func (c *patchSavePickerCapture) pick(opts mygo.SaveDialogOptions) (string, error) {
	c.mu.Lock()
	c.opts = append(c.opts, opts)
	c.mu.Unlock()
	return c.answer()
}

func (c *patchSavePickerCapture) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.opts)
}

func (c *patchSavePickerCapture) first() mygo.SaveDialogOptions {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.opts) == 0 {
		return mygo.SaveDialogOptions{}
	}
	return c.opts[0]
}

func installPatchSavePicker(t *testing.T, answer func() (string, error)) *patchSavePickerCapture {
	t.Helper()
	c := &patchSavePickerCapture{answer: answer}
	prev := savePatchPathFn
	savePatchPathFn = c.pick
	t.Cleanup(func() { savePatchPathFn = prev })
	return c
}

// chooseSaveAsPatch right-clicks the commit row and chooses Save as Patch…,
// failing the test when the item is missing or disabled.
func chooseSaveAsPatch(t *testing.T, h *testHarness, hash, subject string) {
	t.Helper()
	row := commitRowLabel(hash, subject)
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row %q: %v\ntexts=%q", row, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Save as Patch…"); err != nil {
		t.Fatalf("choose Save as Patch…: %v; menu=%q", err, h.ui.Menu())
	}
}

// exportPatchTo saves the patch of the commit through the real menu entry,
// the picker answering path, and drains the read and the write to completion.
func exportPatchTo(t *testing.T, h *testHarness, hash, subject, path string) {
	t.Helper()
	installPatchSavePicker(t, func() (string, error) { return path, nil })
	chooseSaveAsPatch(t, h, hash, subject)
	h.drain()
}

// patchShowCountingExecutor counts the git show invocations of FormatPatch —
// the "show" commands whose arguments contain --format=email — so a canceled
// export can prove its git read never ran.
type patchShowCountingExecutor struct {
	real  git.Executor
	mu    sync.Mutex
	shows int
}

func (e *patchShowCountingExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "show" && slices.Contains(args, "--format=email") {
		e.mu.Lock()
		e.shows++
		e.mu.Unlock()
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *patchShowCountingExecutor) Describe() string { return e.real.Describe() }

func (e *patchShowCountingExecutor) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shows
}

func installPatchShowCounter(t *testing.T, h *testHarness) *patchShowCountingExecutor {
	t.Helper()
	repo := h.app.session.Repo()
	if repo == nil {
		t.Fatal("no open repository to wrap")
	}
	counting := &patchShowCountingExecutor{real: repo.Exec}
	repo.Exec = counting
	t.Cleanup(func() {
		h.queue.releaseAllAndWait()
		repo.Exec = counting.real
	})
	return counting
}

// gitShowEmail is the Git CLI oracle every exported patch compares against:
// exactly the command FormatPatch runs.
func gitShowEmail(t *testing.T, dir, hash string) string {
	t.Helper()
	return runGitCommand(t, dir, "show", "--format=email", "--first-parent", hash)
}

// gitShowEmailRemote is the same oracle on the server, over SSH. The raw
// bytes of RunShellInput keep the patch byte-exact where RunGit would trim
// the trailing newline.
func gitShowEmailRemote(t *testing.T, srv *sshtest.Target, dir, hash string) []byte {
	t.Helper()
	var b strings.Builder
	b.WriteString("GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C git -C ")
	b.WriteString(git.ShellQuote(dir))
	b.WriteString(" show --format=email --first-parent ")
	b.WriteString(git.ShellQuote(hash))
	return srv.RunShellInput(t, b.String(), nil)
}

// Saving the patch of a commit through the context menu writes a file whose
// bytes are exactly what the Git CLI prints for the commit, and applying that
// file with git am in a clone at the parent commit reproduces the commit's
// tree, author and message.
func TestPatchExportSavedFileAppliesToParentClone(t *testing.T) {
	repo := newGitRepo(t, "patch-export-apply")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c2 := repo.CommitFile("feature.txt", "feature v1\n", "add the feature")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	path := filepath.Join(t.TempDir(), "out.patch")
	exportPatchTo(t, h, c2, "add the feature", path)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the saved patch: %v", err)
	}
	want := gitShowEmail(t, repo.Path(), c2)
	if string(got) != want {
		t.Fatalf("saved patch bytes differ from git show --format=email --first-parent\nsaved head: %q\ncli head:   %q\nsaved %d bytes, cli %d bytes",
			firstLine(string(got)), firstLine(want), len(got), len(want))
	}
	if !strings.HasPrefix(string(got), "From "+c2) {
		t.Fatalf("saved patch does not start with the From line of %s: %q", c2, firstLine(string(got)))
	}
	if !h.ui.HasText("Saved out.patch") {
		t.Fatalf("missing the success toast; texts=%q", h.ui.Texts())
	}

	// A clone at the parent commit takes the patch with git am, reproducing
	// the commit's tree, author and message.
	cloneDir := filepath.Join(t.TempDir(), "clone")
	runGitCommand(t, "", "clone", "-q", repo.Path(), cloneDir)
	runGitCommand(t, cloneDir, "reset", "-q", "--hard", "HEAD~1")
	runGitCommand(t, cloneDir, "config", "user.name", "Branchline Test")
	runGitCommand(t, cloneDir, "config", "user.email", "test@branchline.local")
	runGitCommand(t, cloneDir, "am", "-q", path)

	if got, want := gitOutTrim(t, cloneDir, "rev-parse", "HEAD^{tree}"), gitOutTrim(t, repo.Path(), "rev-parse", c2+"^{tree}"); got != want {
		t.Fatalf("tree of the applied commit = %q, want %q", got, want)
	}
	if got, want := gitOutTrim(t, cloneDir, "log", "-1", "--format=%an <%ae>"), gitOutTrim(t, repo.Path(), "log", "-1", "--format=%an <%ae>", c2); got != want {
		t.Fatalf("author of the applied commit = %q, want %q", got, want)
	}
	if got, want := gitOutTrim(t, cloneDir, "log", "-1", "--format=%B"), gitOutTrim(t, repo.Path(), "log", "-1", "--format=%B", c2); got != want {
		t.Fatalf("message of the applied commit = %q, want %q", got, want)
	}
	if got := gitOutTrim(t, cloneDir, "rev-list", "--count", "HEAD"); got != "2" {
		t.Fatalf("clone history after git am = %s commits, want 2: the patch must apply on top of the parent", got)
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// The save panel of the menu item is titled Save as Patch, filters to .patch
// files, and offers the file name git format-patch would give the commit:
// the subject reduced to lowercase-safe words, slashes and non-ASCII
// characters collapsed into dashes.
func TestPatchExportDefaultFileName(t *testing.T) {
	repo := newGitRepo(t, "patch-export-names")
	cases := []struct {
		subject string
		file    string
	}{
		{"plain subject", "0001-plain-subject.patch"},
		{"dir/move with slash", "0001-dir-move-with-slash.patch"},
		{"résumé über unicode", "0001-r-sum-ber-unicode.patch"},
	}
	for _, tc := range cases {
		repo.CommitFile("n.txt", tc.subject+"\n", tc.subject)
	}
	hashes := make([]string, len(cases))
	log := strings.Split(strings.TrimSpace(repo.Git("log", "--format=%H%x00%s")), "\n")
	for _, line := range log {
		hash, subject, _ := strings.Cut(line, "\x00")
		for j, tc := range cases {
			if subject == tc.subject {
				hashes[j] = hash
			}
		}
	}
	for i, tc := range cases {
		if hashes[i] == "" {
			t.Fatalf("fixture: commit %q missing from log %q", tc.subject, log)
		}
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	for i, tc := range cases {
		// The picker answers canceled, so the test reads the options without
		// any file or git read happening.
		capture := installPatchSavePicker(t, func() (string, error) { return "", nil })
		chooseSaveAsPatch(t, h, hashes[i], tc.subject)
		h.drain()

		if capture.count() != 1 {
			t.Fatalf("subject %q: picker ran %d times, want 1", tc.subject, capture.count())
		}
		opts := capture.first()
		if opts.Title != "Save as Patch" {
			t.Fatalf("subject %q: dialog title = %q, want Save as Patch", tc.subject, opts.Title)
		}
		if opts.DefaultPath != tc.file {
			t.Fatalf("subject %q: default file name = %q, want %q", tc.subject, opts.DefaultPath, tc.file)
		}
		if opts.DefaultPath != git.PatchFileName(1, tc.subject) {
			t.Fatalf("subject %q: default file name = %q, want the PatchFileName answer %q", tc.subject, opts.DefaultPath, git.PatchFileName(1, tc.subject))
		}
		if len(opts.Filters) != 1 || opts.Filters[0].Name != "Patches" || !slices.Equal(opts.Filters[0].Extensions, []string{"patch"}) {
			t.Fatalf("subject %q: filters = %+v, want the .patch filter", tc.subject, opts.Filters)
		}
	}
}

// A root commit exports the diff of the empty tree to its tree, byte-identical
// with the CLI; a merge commit exports the diff against its first parent, not
// the combined diff or the second parent's.
func TestPatchExportRootAndMergeCommit(t *testing.T) {
	repo := newGitRepo(t, "patch-export-root-merge")
	root := repo.CommitFile("base.txt", "base\n", "base commit")

	// Merge commit: main and side edit different files, so the merge is clean.
	repo.CommitFile("main.txt", "main\n", "main edits")
	repo.Git("checkout", "-q", "-b", "side", root)
	repo.CommitFile("side.txt", "side\n", "side edits")
	repo.Checkout("main")
	repo.Git("merge", "--no-edit", "side")
	merge := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	if len(strings.Fields(repo.Git("rev-list", "--parents", "-1", merge))) != 3 {
		t.Fatalf("fixture: %s is not a merge commit", merge)
	}

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Root commit.
	rootPath := filepath.Join(t.TempDir(), "root.patch")
	exportPatchTo(t, h, root, "base commit", rootPath)
	if got, want := readFileString(t, rootPath), gitShowEmail(t, repo.Path(), root); got != want {
		t.Fatalf("root patch %d bytes, CLI %d bytes — not byte-identical", len(got), len(want))
	}

	mergePath := filepath.Join(t.TempDir(), "merge.patch")
	exportPatchTo(t, h, merge, "Merge branch 'side'", mergePath)
	got := readFileString(t, mergePath)
	want := gitShowEmail(t, repo.Path(), merge)
	if got != want {
		t.Fatalf("merge patch %d bytes, CLI %d bytes — not byte-identical", len(got), len(want))
	}
	if !strings.Contains(got, "side.txt") {
		t.Fatalf("merge patch missing the first-parent diff of side.txt; head: %q", firstLine(got))
	}
	if strings.Contains(got, "main.txt") {
		t.Fatalf("merge patch contains main.txt, which the first-parent diff does not touch; head: %q", firstLine(got))
	}
}

func readFileString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// Canceling the save panel ends the flow before anything ran: the picker
// answered once, git show never ran for the patch, and no toast claims a
// save.
func TestPatchExportCancelRunsNoGit(t *testing.T) {
	repo := newGitRepo(t, "patch-export-cancel")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c2 := repo.CommitFile("f.txt", "v1\n", "add f v1")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	counting := installPatchShowCounter(t, h)

	capture := installPatchSavePicker(t, func() (string, error) { return "", nil })
	chooseSaveAsPatch(t, h, c2, "add f v1")
	h.drain()

	if capture.count() != 1 {
		t.Fatalf("picker ran %d times, want 1", capture.count())
	}
	if n := counting.count(); n != 0 {
		t.Fatalf("canceled export ran git show %d times, want 0", n)
	}
	if h.ui.HasText("Saved ") {
		t.Fatalf("a save toast appeared for a canceled export; texts=%q", h.ui.Texts())
	}
}

// When git cannot read the commit — here because its object was deleted
// after the snapshot — the export reports the failure and never creates or
// truncates the target: a file already there keeps every byte.
func TestPatchExportReadFailureKeepsExistingFile(t *testing.T) {
	repo := newGitRepo(t, "patch-export-readfail")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c2 := repo.CommitFile("f.txt", "v1\n", "add f v1")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Delete the loose object of the commit after the snapshot loaded, so the
	// export's git show fails for real.
	obj := filepath.Join(repo.Path(), ".git", "objects", c2[:2], c2[2:])
	if err := os.Remove(obj); err != nil {
		t.Fatalf("remove the commit object %s: %v", obj, err)
	}
	if _, err := tryGitCommand(repo.Path(), "cat-file", "-e", c2); err == nil {
		t.Fatalf("fixture: commit object %s still readable after removal", c2)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "existing.patch")
	if err := os.WriteFile(path, []byte("previous content\n"), 0o644); err != nil {
		t.Fatalf("write the pre-existing file: %v", err)
	}

	exportPatchTo(t, h, c2, "add f v1", path)

	if !h.ui.HasText("Cannot save patch:") {
		t.Fatalf("missing the failure toast; texts=%q", h.ui.Texts())
	}
	if got := readFileString(t, path); got != "previous content\n" {
		t.Fatalf("target content after the failed export = %q, want the untouched original", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the target directory: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "existing.patch" {
			t.Fatalf("unexpected entry %q in the target directory — a temporary file survived", e.Name())
		}
	}
	if h.ui.HasText("Saved ") {
		t.Fatalf("a save toast appeared for a failed export; texts=%q", h.ui.Texts())
	}
}

// When the write cannot start — the target's directory does not exist — or
// the rename cannot complete — the target is a directory — the export reports
// the failure and no temporary file stays behind anywhere.
func TestPatchExportWriteFailureLeavesNoTempFile(t *testing.T) {
	repo := newGitRepo(t, "patch-export-writefail")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c2 := repo.CommitFile("f.txt", "v1\n", "add f v1")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	// Phase one: the target's directory does not exist, so the temporary file
	// cannot even be created; the directory must not be created either.
	parent := t.TempDir()
	missing := filepath.Join(parent, "missing", "out.patch")
	exportPatchTo(t, h, c2, "add f v1", missing)
	if !h.ui.HasText("Cannot save patch:") {
		t.Fatalf("missing-directory export: missing the failure toast; texts=%q", h.ui.Texts())
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatalf("missing-directory export: parent entries = %v (err %v), want empty", entries, err)
	}

	// Phase two: the read succeeds and the temporary file is written, but the
	// rename fails because the target exists as a directory; the temporary
	// file must be removed and the directory untouched.
	parent2 := t.TempDir()
	target := filepath.Join(parent2, "out.patch")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("mkdir the colliding target: %v", err)
	}
	exportPatchTo(t, h, c2, "add f v1", target)
	if !h.ui.HasText("Cannot save patch:") {
		t.Fatalf("directory-target export: missing the failure toast; texts=%q", h.ui.Texts())
	}
	for _, e := range readDirEntries(t, parent2) {
		if e.Name() != "out.patch" {
			t.Fatalf("directory-target export: unexpected entry %q in %s — a temporary file survived", e.Name(), parent2)
		}
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		t.Fatalf("directory-target export: target = %v (err %v), want the directory untouched", info, err)
	}
	if entries := readDirEntries(t, target); len(entries) != 0 {
		t.Fatalf("directory-target export: target directory holds %v, want empty", entries)
	}
}

func readDirEntries(t *testing.T, dir string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read directory %s: %v", dir, err)
	}
	return entries
}

// While a repository write is busy the Save as Patch item is disabled, as
// Compare to Local Changes is: the read would race the write.
func TestPatchExportMenuItemDisabledWhileBusy(t *testing.T) {
	repo := newGitRepo(t, "patch-export-busy")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.Git("commit", "--allow-empty", "-m", "tip commit")
	repo.WriteFile("pending.txt", "pending\n")

	h := newTestApp(t)
	h.openRepo(repo.StoreRepo())
	h.drain()
	if err := h.ui.Click("Changes"); err != nil {
		t.Fatalf("click Changes: %v", err)
	}
	h.ui.Frame()

	h.queue.PauseWorkers()
	if err := h.ui.Click("Stage pending.txt"); err != nil {
		t.Fatalf("click Stage pending.txt: %v", err)
	}
	writeWorker := h.queue.WaitWorker(t)
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy while the stage worker is held")
	}

	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History while busy: %v", err)
	}
	h.ui.Frame()
	row := commitRowLabel(c1, "add f v1")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row while busy: %v", err)
	}
	err := h.ui.ChooseMenuItem("Save as Patch…")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Save as Patch… while busy = %v, want a disabled error", err)
	}
	h.ui.CloseMenu()

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("stage write failed: %v", err)
	}
}

// Save as Patch… sits in the same group as Compare to Local Changes, directly
// after it, before the separator of the copy items.
func TestPatchExportMenuItemPosition(t *testing.T) {
	repo := newGitRepo(t, "patch-export-menu")
	c1 := repo.CommitFile("base.txt", "base\n", "base commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	row := commitRowLabel(c1, "base commit")
	if err := h.ui.RightClick(row); err != nil {
		t.Fatalf("right-click commit row: %v", err)
	}
	menu := h.ui.Menu()
	compare := slices.Index(menu, "Compare to Local Changes")
	patch := slices.Index(menu, "Save as Patch…")
	if compare < 0 || patch != compare+1 {
		t.Fatalf("menu %q: Save as Patch… at %d, want directly after Compare to Local Changes at %d", menu, patch, compare)
	}
	tail := menu[len(menu)-4:]
	if tail[0] != "-" || tail[1] != "Copy Commit SHA" || tail[2] != "Copy Commit Subject" || tail[3] != "Copy Commit Info" {
		t.Fatalf("menu %q does not end with separator + the three copy items", menu)
	}
	if patch >= len(menu)-4 {
		t.Fatalf("Save as Patch… sits in the copy tail of menu %q", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Over a real SSH connection the patch is read on the server — where the
// repository's git runs — and written to a file on this Mac, byte-identical
// with what the server's own Git CLI prints for the commit.
func TestPatchExportLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	c1 := remoteCommitFile(t, srv, repo.Path, "f.txt", "v1\n", "add f over ssh")

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	path := filepath.Join(t.TempDir(), "ssh.patch")
	exportPatchTo(t, h, c1, "add f over ssh", path)

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the saved patch: %v", err)
	}
	want := gitShowEmailRemote(t, srv, repo.Path, c1)
	if string(got) != string(want) {
		t.Fatalf("saved SSH patch %d bytes, server CLI %d bytes — not byte-identical\nsaved head: %q\nserver head: %q",
			len(got), len(want), firstLine(string(got)), firstLine(string(want)))
	}
	if !strings.HasPrefix(string(got), "From "+c1) {
		t.Fatalf("saved SSH patch does not start with the From line of %s: %q", c1, firstLine(string(got)))
	}
	if !h.ui.HasText("Saved ssh.patch") {
		t.Fatalf("missing the success toast; texts=%q", h.ui.Texts())
	}
}

// Saving over an existing file preserves its permission bits instead of
// widening a private 0600 file to 0644, while a brand-new patch file is
// created with mode 0644.
func TestPatchExportPreservesExistingFileMode(t *testing.T) {
	repo := newGitRepo(t, "patch-export-mode")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	dir := t.TempDir()
	existing := filepath.Join(dir, "private.patch")
	if err := os.WriteFile(existing, []byte("old\n"), 0o600); err != nil {
		t.Fatalf("write existing private file: %v", err)
	}
	if err := os.Chmod(existing, 0o600); err != nil {
		t.Fatalf("chmod existing private file: %v", err)
	}

	exportPatchTo(t, h, c1, "add f v1", existing)
	info, err := os.Stat(existing)
	if err != nil {
		t.Fatalf("stat overwritten file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("overwritten patch mode = %04o, want preserved 0600", perm)
	}
	if got, want := readFileString(t, existing), gitShowEmail(t, repo.Path(), c1); got != want {
		t.Fatalf("overwritten patch content does not match CLI")
	}

	fresh := filepath.Join(dir, "fresh.patch")
	exportPatchTo(t, h, c1, "add f v1", fresh)
	info, err = os.Stat(fresh)
	if err != nil {
		t.Fatalf("stat fresh file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("new patch mode = %04o, want 0644", perm)
	}
}

// Switching repositories while the system save panel is open discards the
// pending export: the new repository runs no git show and no file is written.
func TestPatchExportRepoSwitchDuringPickerDropsExport(t *testing.T) {
	repoA := newGitRepo(t, "patch-export-repo-a")
	cA := repoA.CommitFile("a.txt", "a\n", "commit in a")
	repoB := newGitRepo(t, "patch-export-repo-b")
	repoB.CommitFile("b.txt", "b\n", "commit in b")

	h := newTestApp(t, repoA.StoreRepo(), repoB.StoreRepo())
	openHistoryPage(t, h, repoA.StoreRepo())

	path := filepath.Join(t.TempDir(), "switched.patch")
	installPatchSavePicker(t, func() (string, error) { return path, nil })

	h.queue.PauseWorkers()
	chooseSaveAsPatch(t, h, cA, "commit in a")
	pickerWorker := h.queue.WaitWorker(t)

	// Switch to repo B while repo A's save panel is still open. Keep workers
	// paused so repo B's initial Reload waits until the counter wraps repo B's
	// executor without racing.
	h.openRepo(repoB.StoreRepo())
	reloadB := h.queue.WaitWorker(t)
	countingB := installPatchShowCounter(t, h)

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(reloadB)
	h.queue.ReleaseWorker(pickerWorker)
	h.drain()

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("export from old repository wrote %s after repo switch: err=%v", path, err)
	}
	if n := countingB.count(); n != 0 {
		t.Fatalf("repo switch export ran git show %d times on the new repository, want 0", n)
	}
}

// When a second export targets the same destination path while an earlier
// export's local write is still queued, the older write is superseded and
// never overwrites the newer commit's patch file.
func TestPatchExportSupersedeSamePathKeepsNewerCommit(t *testing.T) {
	repo := newGitRepo(t, "patch-export-supersede")
	c1 := repo.CommitFile("one.txt", "one\n", "first commit")
	c2 := repo.CommitFile("two.txt", "two\n", "second commit")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	path := filepath.Join(t.TempDir(), "shared.patch")
	installPatchSavePicker(t, func() (string, error) { return path, nil })

	h.queue.PauseWorkers()
	chooseSaveAsPatch(t, h, c1, "first commit")
	pick1 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(pick1)
	h.queue.RunNext(t) // posts exportPatch(c1, path) -> starts sessionRead
	read1 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(read1)
	h.queue.RunNext(t) // sessionRead done -> spawns local write worker for c1
	write1 := h.queue.WaitWorker(t)

	// Before c1's write runs, export c2 to the exact same path and finish it.
	chooseSaveAsPatch(t, h, c2, "second commit")
	pick2 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(pick2)
	h.queue.RunNext(t)
	read2 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(read2)
	h.queue.RunNext(t)
	write2 := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(write2)
	h.queue.RunNext(t)
	h.ui.Frame()

	// Now release c1's superseded write worker: it must not overwrite c2.
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(write1)
	h.drain()

	got := readFileString(t, path)
	want := gitShowEmail(t, repo.Path(), c2)
	if got != want {
		t.Fatalf("superseded older export overwrote the newer commit's patch\ngot head:  %q\nwant head: %q",
			firstLine(got), firstLine(want))
	}
	if !h.ui.HasText("Saved shared.patch") {
		t.Fatalf("missing the success toast; texts=%q", h.ui.Texts())
	}
}
