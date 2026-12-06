package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// The refusal of a stash command whose reflog position moved is "nothing
// ran, choose the command again": it is one toast and nothing else. The
// write never starts, so the session's action error stays exactly as it
// was — empty, or still holding the error an earlier operation left.

// stashRefusalSentence is the toast the moved-position refusal shows.
const stashRefusalSentence = "The stash list changed after the menu opened. Choose the command again."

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
	if n, hits := countTextOccurrences(h, stashRefusalSentence); n != 1 {
		t.Fatalf("the refusal sentence shows in %d places %q, want exactly the toast; texts=%q", n, hits, h.ui.Texts())
	}
	if _, err := os.Stat(filepath.Join(repo.Path(), "out-stash-refused.txt")); err == nil {
		t.Fatal("the refused command still wrote its file")
	}
	for _, e := range activityEntries(h) {
		if e.label == "Write stash file" {
			t.Fatalf("the refused command started a write: activity entry status %q", e.status())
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
