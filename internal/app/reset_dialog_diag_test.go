package app

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// diagEventLines returns the lines of text whose event field is event. The
// event follows the fixed-width timestamp and either ends the line — an
// event without key=value pairs — or precedes its first key.
func diagEventLines(lines []string, event string) []string {
	var out []string
	for _, line := range lines {
		// The millisecond UTC timestamp is exactly 24 characters wide.
		if len(line) < 25 || line[4] != '-' {
			continue
		}
		rest := line[25:]
		if rest == event || strings.HasPrefix(rest, event+" ") {
			out = append(out, line)
		}
	}
	return out
}

// wantDiagEventCount fails the test unless exactly want lines of text carry
// the event.
func wantDiagEventCount(t *testing.T, text, event string, want int) []string {
	t.Helper()
	lines := diagEventLines(diagLogLines(text), event)
	if len(lines) != want {
		t.Fatalf("log lines for %q = %d, want %d; log:\n%s", event, len(lines), want, text)
	}
	return lines
}

// wantDiagKV fails the test unless line carries key=value.
func wantDiagKV(t *testing.T, line, key, value string) {
	t.Helper()
	if !strings.Contains(line, key+"="+value) {
		t.Fatalf("log line %q missing %s=%s", line, key, value)
	}
}

// wantDiagKey fails the test unless line carries the key at all, whatever
// its value.
func wantDiagKey(t *testing.T, line, key string) {
	t.Helper()
	if !strings.Contains(line, " "+key+"=") {
		t.Fatalf("log line %q missing key %s", line, key)
	}
}

// setupResetDiagFixture builds a two-commit repository, opens it on the
// History page of a harness whose diagnostics log writes into a temporary
// directory, and returns both with the hash of the older commit.
func setupResetDiagFixture(t *testing.T, name string) (*testHarness, string, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.CommitFile("g.txt", "g\n", "add g")

	dir := t.TempDir()
	useDiagLogDir(t, dir)
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	return h, dir, c1
}

// Canceling the Reset dialog writes exactly one open line and one close line
// with reason=cancel, and the close carries how long the dialog was open and
// how many frames it drew.
func TestResetDialogDiagCancel(t *testing.T) {
	h, dir, c1 := setupResetDiagFixture(t, "reset-diag-cancel")

	genAtOpen := h.app.session.Generation()
	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()

	text := readDiagLog(t, dir)
	open := wantDiagEventCount(t, text, "reset-dialog open", 1)
	wantDiagKV(t, open[0], "detached", "false")
	wantDiagKV(t, open[0], "gen", strconv.FormatUint(genAtOpen, 10))
	closeLines := wantDiagEventCount(t, text, "reset-dialog close", 1)
	wantDiagKV(t, closeLines[0], "reason", "cancel")
	wantDiagKey(t, closeLines[0], "open_ms")
	wantDiagKey(t, closeLines[0], "frames")
}

// Confirming the Reset dialog closes it with reason=confirm.
func TestResetDialogDiagConfirm(t *testing.T) {
	h, dir, c1 := setupResetDiagFixture(t, "reset-diag-confirm")

	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Confirm Reset"); err != nil {
		t.Fatalf("click Confirm Reset: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("reset failed: %v", err)
	}

	text := readDiagLog(t, dir)
	wantDiagEventCount(t, text, "reset-dialog open", 1)
	closeLines := wantDiagEventCount(t, text, "reset-dialog close", 1)
	wantDiagKV(t, closeLines[0], "reason", "confirm")
	wantDiagKey(t, closeLines[0], "open_ms")
	wantDiagKey(t, closeLines[0], "frames")
}

// Dismissing the Reset dialog with Escape closes it with reason=dismiss.
func TestResetDialogDiagEscape(t *testing.T) {
	h, dir, c1 := setupResetDiagFixture(t, "reset-diag-escape")

	openResetModalOnMain(t, h, c1, "add f v1")
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if hasExactText(h.ui, "Reset Current Branch to Revision") {
		t.Fatal("Escape did not dismiss the Reset dialog")
	}

	text := readDiagLog(t, dir)
	wantDiagEventCount(t, text, "reset-dialog open", 1)
	closeLines := wantDiagEventCount(t, text, "reset-dialog close", 1)
	wantDiagKV(t, closeLines[0], "reason", "dismiss")
	wantDiagKey(t, closeLines[0], "open_ms")
	wantDiagKey(t, closeLines[0], "frames")
}

// On a detached HEAD the open line says so; the menu and the dialog target
// HEAD rather than a branch.
func TestResetDialogDiagDetached(t *testing.T) {
	repo := newGitRepo(t, "reset-diag-detached")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.CommitFile("g.txt", "g\n", "add g")
	repo.Git("checkout", "--detach", "HEAD")

	dir := t.TempDir()
	useDiagLogDir(t, dir)
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	openResetModal(t, h, c1, "add f v1", "Reset HEAD to Here…", "Reset HEAD to Revision")
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()

	text := readDiagLog(t, dir)
	open := wantDiagEventCount(t, text, "reset-dialog open", 1)
	wantDiagKV(t, open[0], "detached", "true")
	wantDiagEventCount(t, text, "reset-dialog close", 1)
}

// Switching the repository while the Reset dialog is open closes it with
// reason=generation, carrying the generations it moved from and to.
func TestResetDialogDiagGeneration(t *testing.T) {
	repoA := newGitRepo(t, "reset-diag-gen-a")
	repoA.CommitFile("base.txt", "base\n", "base commit")
	c1 := repoA.CommitFile("f.txt", "v1\n", "add f v1")
	repoB := newGitRepo(t, "reset-diag-gen-b")
	repoB.CommitFile("b.txt", "b\n", "commit in beta")

	dir := t.TempDir()
	useDiagLogDir(t, dir)
	h := newTestApp(t, repoB.StoreRepo())
	openHistoryPage(t, h, repoA.StoreRepo())

	genAtOpen := h.app.session.Generation()
	openResetModalOnMain(t, h, c1, "add f v1")

	saved, ok := h.store.Get(h.store.Repos()[0].ID)
	if !ok {
		t.Fatal("seeded repository missing from the store")
	}
	h.app.openRepo(saved)
	genAfterSwitch := h.app.session.Generation()
	if genAfterSwitch == genAtOpen {
		t.Fatalf("fixture: the repository switch did not move the generation %d", genAtOpen)
	}
	h.ui.Frame()
	h.drain()

	text := readDiagLog(t, dir)
	wantDiagEventCount(t, text, "reset-dialog open", 1)
	closeLines := wantDiagEventCount(t, text, "reset-dialog close", 1)
	wantDiagKV(t, closeLines[0], "reason", "generation")
	wantDiagKV(t, closeLines[0], "from", strconv.FormatUint(genAtOpen, 10))
	wantDiagKV(t, closeLines[0], "to", strconv.FormatUint(genAfterSwitch, 10))
	wantDiagKey(t, closeLines[0], "open_ms")
	wantDiagKey(t, closeLines[0], "frames")
}

// A frame that does not draw the open Reset dialog — here because the page
// switched away from History — writes one hidden line naming the page and
// the reason; drawing it again writes one shown line. Repetition does not
// repeat the lines: several hidden frames in a row cost one hidden line.
func TestResetDialogDiagHiddenShown(t *testing.T) {
	h, dir, c1 := setupResetDiagFixture(t, "reset-diag-hidden")

	openResetModalOnMain(t, h, c1, "add f v1")
	// Frames on the History page draw the dialog: nothing hidden yet.
	h.ui.Frame()
	h.ui.Frame()
	if text := readDiagLog(t, dir); len(diagEventLines(diagLogLines(text), "reset-dialog hidden")) != 0 {
		t.Fatalf("hidden lines while the dialog draws; log:\n%s", text)
	}

	// Two frames on the Local Changes page draw no Reset dialog at all.
	h.app.open(route{page: pageChanges})
	h.ui.Frame()
	h.ui.Frame()
	text := readDiagLog(t, dir)
	hidden := wantDiagEventCount(t, text, "reset-dialog hidden", 1)
	wantDiagKV(t, hidden[0], "page", "changes")
	wantDiagKV(t, hidden[0], "why", "page")
	if shown := diagEventLines(diagLogLines(text), "reset-dialog shown"); len(shown) != 0 {
		t.Fatalf("shown lines while the dialog is hidden; log:\n%s", text)
	}
	if closes := diagEventLines(diagLogLines(text), "reset-dialog close"); len(closes) != 0 {
		t.Fatalf("close lines while the dialog is merely hidden; log:\n%s", text)
	}

	// Back on History the dialog draws again: one shown line, and further
	// frames add nothing.
	h.app.open(route{page: pageHistory})
	h.ui.Frame()
	h.ui.Frame()
	text = readDiagLog(t, dir)
	wantDiagEventCount(t, text, "reset-dialog hidden", 1)
	wantDiagEventCount(t, text, "reset-dialog shown", 1)
	wantDiagEventCount(t, text, "reset-dialog open", 1)
	if closes := diagEventLines(diagLogLines(text), "reset-dialog close"); len(closes) != 0 {
		t.Fatalf("close lines for a dialog that never closed; log:\n%s", text)
	}
}

// An automatic refresh that finds the repository unchanged neither closes
// nor hides the Reset dialog: the log gains neither a close nor a hidden
// line.
func TestResetDialogDiagAutoRefreshKeepsOpen(t *testing.T) {
	repo := newGitRepo(t, "reset-diag-refresh")
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", "add f v1")
	repo.CommitFile("g.txt", "g\n", "add g")

	dir := t.TempDir()
	useDiagLogDir(t, dir)
	h := newTestApp(t)
	rig := installAutoRefresh(t, h)
	openAutoRefreshRepo(t, h, rig, repo.StoreRepo())
	openHistoryPageAfterLoad(t, h)

	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement: %v", err)
	}
	h.ui.Frame()
	assertResetDialogOpenWithChoices(t, h, "before the refresh")

	rig.clock.advance(61 * time.Second)
	tickAutoRefresh(t, h)
	checkStamped(t, rig, "the unchanged interval check")
	assertResetDialogOpenWithChoices(t, h, "after the unchanged interval check")

	text := readDiagLog(t, dir)
	wantDiagEventCount(t, text, "reset-dialog open", 1)
	if closes := diagEventLines(diagLogLines(text), "reset-dialog close"); len(closes) != 0 {
		t.Fatalf("close lines after an automatic refresh that kept the dialog; log:\n%s", text)
	}
	if hidden := diagEventLines(diagLogLines(text), "reset-dialog hidden"); len(hidden) != 0 {
		t.Fatalf("hidden lines after an automatic refresh that kept the dialog; log:\n%s", text)
	}
}

// Nothing private reaches the log: a repository path with spaces and
// non-ASCII characters, a non-ASCII branch name, a commit subject and a
// commit hash all stay out of every line.
func TestResetDialogDiagPrivacy(t *testing.T) {
	// The fixture name becomes the repository's directory name, so this one
	// gives the repository path both spaces and non-ASCII characters.
	repo := newGitRepo(t, "私有 repo dir")
	subject := "主题 with spaces"
	repo.CommitFile("base.txt", "base\n", "base commit")
	c1 := repo.CommitFile("f.txt", "v1\n", subject)
	repo.CommitFile("g.txt", "g\n", "add g")
	branch := "功能-分支"
	repo.CreateBranch(branch)
	repo.Checkout(branch)

	dir := t.TempDir()
	useDiagLogDir(t, dir)
	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	openResetModal(t, h, c1, subject, "Reset '"+branch+"' to Here…", "Reset Current Branch to Revision")
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()

	text := readDiagLog(t, dir)
	wantDiagEventCount(t, text, "reset-dialog open", 1)
	wantDiagEventCount(t, text, "reset-dialog close", 1)
	secrets := []struct {
		what, value string
	}{
		{"repository path", repo.Path()},
		{"repository name", repo.name},
		{"branch name", branch},
		{"commit subject", subject},
		{"commit hash", c1},
		{"short commit hash", short7(c1)},
	}
	for _, s := range secrets {
		if strings.Contains(text, s.value) {
			t.Fatalf("the log leaks the %s %q; log:\n%s", s.what, s.value, text)
		}
	}
}

// A key=value detail of the privacy test: the line format itself stays
// intact when the event data is all digits and fixed words, so nothing the
// user typed can break a line into two.
func TestResetDialogDiagLineStaysWhole(t *testing.T) {
	h, dir, c1 := setupResetDiagFixture(t, "reset-diag-whole")

	openResetModalOnMain(t, h, c1, "add f v1")
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()

	lineRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z reset-dialog (open|close)( \w+=\S+)+$`)
	for _, line := range diagLogLines(readDiagLog(t, dir)) {
		if !lineRe.MatchString(line) {
			t.Fatalf("log line is not one whole reset-dialog event: %q", line)
		}
	}
}
