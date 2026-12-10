package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/customcmd"
	"github.com/zhdsmy/branchline/internal/store"
)

// The refusal of a stash command whose reflog position moved is "nothing
// ran, choose the command again": it is one toast and nothing else. The
// write never starts, so the session's action error stays exactly as it
// was — empty, or still holding the error an earlier operation left.

// stashRefusalSentence is the toast the moved-position refusal shows.
const stashRefusalSentence = "The stash list changed after the menu opened. Choose the command again."

// hasToastAccessNode reports whether the last frame's accessibility tree holds
// a status node (as toasts build) whose accessible name contains s. Unlike
// HasText, this distinguishes a toast from the commit box error line
// (RoleText) and the toolbar's Repository Error pill (whose name is
// "Repository Error").
func hasToastAccessNode(tt *ui.Tester, s string) bool {
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleStatus && strings.Contains(a.Name, s) {
			return true
		}
	}
	return false
}

// countTextOccurrences counts the texts of the last frame containing s.
func countTextOccurrences(h *testHarness, s string) (int, []string) {
	n := 0
	var hits []string
	for _, text := range h.ui.Texts() {
		if strings.Contains(text, s) {
			n++
			hits = append(hits, text)
		}
	}
	return n, hits
}

// chooseStashCommand opens the context menu of the first stash entry and
// chooses the named custom command from it.
func chooseStashCommand(t *testing.T, h *testHarness, name string) {
	t.Helper()
	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", name); err != nil {
		t.Fatalf("choose %s: %v; menu=%q", name, err, h.ui.Menu())
	}
}

// A stash moved after the menu opened refuses with the explanation as a
// toast alone: the same sentence shows nowhere else on the page, the
// session carries no action error, and nothing of the command runs — no
// output file, and no write operation in the activity record at all.
func TestCustomCommandStashMovedRefusalToastOnly(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-toast-only")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${sha}" > out-stash-refused.txt`, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// The menu opens on the entry as it stands; a newer stash pushed outside
	// the app then moves every position behind it, so the position the menu
	// captured no longer names the entry it was captured for.
	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	repo.WriteFile("newer.txt", "newer change\n")
	pushStashCLI(t, repo, "newer stash")

	if err := h.ui.ChooseMenuItem("Custom Commands", "Write stash file"); err != nil {
		t.Fatalf("choose Write stash file: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if !h.ui.HasText(stashRefusalSentence) {
		t.Fatalf("the refusal toast is missing; texts=%q", h.ui.Texts())
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the refusal recorded an action error: %v", err)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); ok {
		t.Fatalf("the refusal showed a Repository Error status; texts=%q", h.ui.Texts())
	}
	if n, hits := countTextOccurrences(h, stashRefusalSentence); n != 1 {
		t.Fatalf("the refusal sentence shows in %d places %q, want exactly the toast; texts=%q", n, hits, h.ui.Texts())
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-refused.txt")); err == nil {
		t.Fatal("the refused command still wrote its file")
	}
	for _, e := range activityEntries(h) {
		if e.Label == "Write stash file" {
			t.Fatalf("the refused command started a write: activity entry status %q", e.Status())
		}
	}
}

// The refusal touches nothing of what the session already showed: an action
// error an earlier operation left stays exactly as it was — the refusal's
// toast joins it instead of replacing it.
func TestCustomCommandStashMovedRefusalKeepsActionErr(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-keeps-err")

	h := newTestApp(t)
	seedCommands(t, h,
		store.CustomCommand{Name: "Always fails", Command: "exit 3", Kind: "bash", Target: "stash"},
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${sha}" > out-stash-refused.txt`, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	// An earlier operation fails the ordinary way: its error is what the
	// page shows until the user dismisses it.
	chooseStashCommand(t, h, "Always fails")
	h.drain()
	before := h.app.session.ActionErr()
	if before == nil {
		t.Fatal("setup: the failing command produced no action error")
	}

	// The menu opens on the entry and the position moves behind it.
	if err := h.ui.RightClick("Stash stash@{0}"); err != nil {
		t.Fatalf("right-click stash row: %v\ntexts=%q", err, h.ui.Texts())
	}
	repo.WriteFile("newer.txt", "newer change\n")
	pushStashCLI(t, repo, "newer stash")

	if err := h.ui.ChooseMenuItem("Custom Commands", "Write stash file"); err != nil {
		t.Fatalf("choose Write stash file: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	after := h.app.session.ActionErr()
	if after == nil {
		t.Fatalf("the refusal cleared the earlier action error %q", before)
	}
	if after.Error() != before.Error() {
		t.Fatalf("the action error changed: was %q, now %q — the refusal must leave it untouched", before, after)
	}
	if !h.ui.HasText(stashRefusalSentence) {
		t.Fatalf("the refusal toast is missing; texts=%q", h.ui.Texts())
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-refused.txt")); err == nil {
		t.Fatal("the refused command still wrote its file")
	}
}

// isCustomCommandScriptWith recognizes a custom shell script invocation whose
// body mentions marker, independent of any command-log entry limit.
func isCustomCommandScriptWith(marker string) func(args []string) bool {
	return func(args []string) bool {
		for _, arg := range args {
			if strings.HasPrefix(arg, "alias.branchlinescript=") && strings.Contains(arg, marker) {
				return true
			}
		}
		return false
	}
}

// isStashVerifyRevParse recognizes customcmd.VerifyStashPositionUnmoved's reflog lookup
// for the given stash position.
func isStashVerifyRevParse(stash string) func(args []string) bool {
	return func(args []string) bool {
		return len(args) == 3 && args[0] == "rev-parse" && args[1] == "--verify" && args[2] == stash
	}
}

// Even when the pre-write read check passes, a stash shifted before the write
// worker executes must still be refused by the worker's own re-check: the
// command never runs (verified via executor recording), no output file is
// created, and the moved-position toast still appears.
func TestCustomCommandStashMovedBetweenVerifyAndWriteRefuses(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-race")

	h := newTestApp(t)
	rec := &commandRecorder{}
	h.app.session.OpenRepo = recordingOpenRepoFn(h, rec)
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${sha}" > out-stash-race.txt`, Kind: "bash", Target: "stash"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	chooseStashCommand(t, h, "Write stash file")

	// Let the pre-write verification read finish while the stash has not moved.
	verifyWorker := h.queue.WaitWorker(t)
	h.queue.ReleaseWorker(verifyWorker)
	h.queue.RunNext(t)

	// The read's completion has now queued the write worker, which stays
	// paused before running its body. Shift the stash list before releasing it.
	writeWorker := h.queue.WaitWorker(t)
	repo.WriteFile("newer.txt", "newer change\n")
	pushStashCLI(t, repo, "newer stash")

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(writeWorker)
	h.drain()

	if n := rec.countInvocations(isCustomCommandScriptWith("out-stash-race.txt")); n != 0 {
		t.Fatalf("the custom command executed %d times after the stash shifted between verify and write, want 0", n)
	}
	if n := rec.countInvocations(isStashVerifyRevParse("stash@{0}")); n != 2 {
		t.Fatalf("stash verification ran %d times, want 2 (pre-read and write worker)", n)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-race.txt")); err == nil {
		t.Fatal("the refused command still wrote its file")
	}
	if !hasToastAccessNode(h.ui, stashRefusalSentence) {
		t.Fatalf("the refusal toast status node is missing; texts=%q", h.ui.Texts())
	}
	if !errors.Is(h.app.session.ActionErr(), customcmd.ErrStashPositionMoved) {
		t.Fatalf("ActionErr = %v, want customcmd.ErrStashPositionMoved", h.app.session.ActionErr())
	}
}

// When another write starts while a stash custom command's pre-write check is
// in flight, the check completing into a busy session must explain the
// refusal with a toast instead of silently dropping the command.
func TestCustomCommandStashVerifyCompletesWhileBusyToasts(t *testing.T) {
	repo := setupStashRepo(t, "cc-stash-busy")

	h := newTestApp(t)
	rec := &commandRecorder{}
	h.app.session.OpenRepo = recordingOpenRepoFn(h, rec)
	seedCommands(t, h,
		store.CustomCommand{Name: "Write stash file", Command: `printf '%s' "${sha}" > out-stash-busy.txt`, Kind: "bash", Target: "stash"},
		store.CustomCommand{Name: "Mark branch", Command: "tag cc-busy-other ${sha}", Kind: "git", Target: "branch"},
	)
	h.openRepo(repo.StoreRepo())
	h.drain()

	h.queue.PauseWorkers()
	chooseStashCommand(t, h, "Write stash file")
	verifyWorker := h.queue.WaitWorker(t)

	// Start another real write from the sidebar while the verification read is
	// still paused in flight.
	if err := h.ui.RightClick("main"); err != nil {
		t.Fatalf("right-click main: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Custom Commands", "Mark branch"); err != nil {
		t.Fatalf("choose Mark branch: %v; menu=%q", err, h.ui.Menu())
	}
	otherWriteWorker := h.queue.WaitWorker(t)
	if !h.app.session.Busy() {
		t.Fatal("setup: session is not busy while the other write worker is paused")
	}

	// Let the pre-write verification finish while the other write still holds
	// the session busy.
	h.queue.ReleaseWorker(verifyWorker)
	h.queue.RunNext(t)
	h.ui.Frame()

	if !h.ui.HasText(customCommandBusyToast) {
		t.Fatalf("busy refusal toast missing; texts=%q", h.ui.Texts())
	}
	if !h.app.session.Busy() {
		t.Fatal("the busy refusal disturbed the in-flight write")
	}

	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(otherWriteWorker)
	h.drain()

	if n := rec.countInvocations(isCustomCommandScriptWith("out-stash-busy.txt")); n != 0 {
		t.Fatalf("the stash custom command executed %d times while another write was running, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-busy.txt")); err == nil {
		t.Fatal("the busy-refused stash command still wrote its file")
	}
	for _, e := range activityEntries(h) {
		if e.Label == "Write stash file" {
			t.Fatalf("the busy-refused stash command recorded an activity entry: %q", e.Status())
		}
	}
	if out, err := tryGitCommand(repo.Path(), "rev-parse", "--verify", "refs/tags/cc-busy-other"); err != nil {
		t.Fatalf("the other write did not finish cleanly: %v\n%s", err, out)
	}
}
