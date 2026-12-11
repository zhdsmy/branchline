package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// Strip dot labels, as assistive technology reads them.
const (
	dotUncommitted = "Uncommitted changes"
	dotFinished    = "Finished in the background"
	dotFailed      = "Failed in the background"
)

// tabsWithDot returns, in strip order, the names of the strip's tabs
// showing the dot label names: the tab's tooltip names its dots, and
// assistive technology reads the tooltip as the tab's description.
func tabsWithDot(t *testing.T, h *testHarness, label string) []string {
	t.Helper()
	var out []string
	for _, tab := range tabStripNodes(t, h) {
		if strings.Contains(tab.Description, label) {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(tab.Name, "Tab '"), "'"))
		}
	}
	return out
}

// setMarkDirtyTabs writes the Mark tabs with uncommitted changes setting
// straight to the store, as the settings page does.
func setMarkDirtyTabs(t *testing.T, h *testHarness, on bool) {
	t.Helper()
	prefs := h.store.Settings()
	prefs.MarkDirtyTabs = on
	if err := h.store.SetSettings(prefs); err != nil {
		t.Fatalf("set MarkDirtyTabs: %v", err)
	}
}

// TestRepoTabDirtyDots opens a clean repository beside one with a staged
// file, one with an unstaged edit and one with an untracked file: each of
// the three carries the dot, the clean one none. Switching the
// setting off clears every dot and on brings them back; a repository
// cleaned while its tab waited keeps its dot until its status reads again.
func TestRepoTabDirtyDots(t *testing.T) {
	clean := newGitRepo(t, "dots-clean")
	clean.CommitFile("a.txt", "a\n", "clean")
	staged := newGitRepo(t, "dots-staged")
	staged.CommitFile("a.txt", "a\n", "staged base")
	staged.WriteFile("b.txt", "b\n")
	staged.Git("add", "b.txt")
	unstaged := newGitRepo(t, "dots-unstaged")
	unstaged.CommitFile("a.txt", "a\n", "unstaged base")
	unstaged.WriteFile("a.txt", "edited\n")
	untracked := newGitRepo(t, "dots-untracked")
	untracked.CommitFile("a.txt", "a\n", "untracked base")
	untracked.WriteFile("new.txt", "new\n")

	h := newTestApp(t)
	h.openRepo(clean.StoreRepo())
	h.drain()
	for _, r := range []*gitRepoFixture{staged, unstaged, untracked} {
		h.app.newTab()
		h.openRepo(r.StoreRepo())
		h.drain()
	}
	h.app.switchTab(0)
	h.drain()

	want := []string{"dots-staged", "dots-unstaged", "dots-untracked"}
	if got := tabsWithDot(t, h, dotUncommitted); !slices.Equal(got, want) {
		t.Fatalf("tabs with the uncommitted-changes dot = %q, want %q", got, want)
	}

	setMarkDirtyTabs(t, h, false)
	h.ui.Frame()
	if got := tabsWithDot(t, h, dotUncommitted); len(got) != 0 {
		t.Fatalf("tabs with the dot after switching the setting off = %q, want none", got)
	}
	setMarkDirtyTabs(t, h, true)
	h.ui.Frame()
	if got := tabsWithDot(t, h, dotUncommitted); !slices.Equal(got, want) {
		t.Fatalf("tabs with the dot after switching the setting back on = %q, want %q", got, want)
	}

	// Cleaned behind the app while its tab waits: the dot stays — a waiting
	// tab runs no git — until the tab shows and its status reads again.
	unstaged.Git("checkout", "--", "a.txt")
	h.ui.Frame()
	if got := tabsWithDot(t, h, dotUncommitted); !slices.Equal(got, want) {
		t.Fatalf("tabs with the dot while the cleaned tab waits = %q, want %q", got, want)
	}
	h.app.switchTab(2)
	h.app.session.Reload()
	h.drain()
	want = []string{"dots-staged", "dots-untracked"}
	if got := tabsWithDot(t, h, dotUncommitted); !slices.Equal(got, want) {
		t.Fatalf("tabs with the dot after showing the cleaned tab = %q, want %q", got, want)
	}
}

// TestSettingsGeneralMarkDirtyTabsPersists finds the Mark tabs with
// uncommitted changes checkbox under Check for updates automatically,
// checked as a fresh store's default, and unchecking it persists through
// the store.
func TestSettingsGeneralMarkDirtyTabsPersists(t *testing.T) {
	h := newTestApp(t)
	tt := openSettingsTester(t, h)
	updates, ok := tt.AccessByRole(ui.RoleCheckBox, "Check for updates automatically")
	if !ok {
		t.Fatalf("no Check for updates automatically checkbox; texts=%q", tt.Texts())
	}
	box, ok := tt.AccessByRole(ui.RoleCheckBox, "Mark tabs with uncommitted changes")
	if !ok {
		t.Fatalf("no Mark tabs with uncommitted changes checkbox; texts=%q", tt.Texts())
	}
	terminal, ok := tt.AccessByRole(ui.RolePopUpButton, "Terminal")
	if !ok {
		t.Fatalf("no Terminal control; texts=%q", tt.Texts())
	}
	if !(updates.Bounds.Y < box.Bounds.Y && box.Bounds.Y < terminal.Bounds.Y) {
		t.Fatalf("Tabs checkbox Y=%.1f must sit between Updates (Y=%.1f) and Terminal (Y=%.1f)", box.Bounds.Y, updates.Bounds.Y, terminal.Bounds.Y)
	}
	if !box.Checked {
		t.Fatal("the checkbox does not start checked though marking defaults on")
	}

	if err := tt.Click("Mark tabs with uncommitted changes"); err != nil {
		t.Fatalf("click Mark tabs with uncommitted changes: %v", err)
	}
	tt.Frame()
	reopened, err := store.Open(h.store.Path())
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if reopened.Settings().MarkDirtyTabs {
		t.Fatal("unchecking did not persist MarkDirtyTabs off")
	}
	if h.store.Settings().DisableUpdateCheck {
		t.Fatal("unchecking Mark tabs switched automatic update checks off")
	}
}

// TestSettingsGeneralMarkDirtyTabsPrimesFromStore primes the checkbox
// unchecked for a store with marking off.
func TestSettingsGeneralMarkDirtyTabsPrimesFromStore(t *testing.T) {
	h := newTestApp(t)
	setMarkDirtyTabs(t, h, false)
	tt := openSettingsTester(t, h)
	box, ok := tt.AccessByRole(ui.RoleCheckBox, "Mark tabs with uncommitted changes")
	if !ok || box.Checked {
		t.Fatalf("checkbox = %+v (found=%v) for a store with marking off, want unchecked", box, ok)
	}
}

// backgroundWrite starts a write in tab from and lets it finish only after
// the window switched to tab to, so its completion runs in the background.
// Its own after callback sets a toast of its own, as the app's writes do.
func backgroundWrite(t *testing.T, h *testHarness, from, to int, label string, err error) {
	t.Helper()
	h.app.switchTab(from)
	h.drain()
	h.queue.PauseWorkers()
	if !h.app.session.DoThen(label, func(*git.Repo) error { return err }, func(error) { h.app.toast = label + " done" }) {
		t.Fatalf("%s did not start", label)
	}
	w := h.queue.WaitWorker(t)
	h.app.switchTab(to)
	h.ui.Frame()
	h.queue.ReleaseWorker(w)
	h.queue.ResumeWorkers()
	h.drain()
}

// TestRepoTabBackgroundWriteMarks finishes a write in a background tab, then
// fails one: each says so in a toast naming the repository and marks the
// tab, the failure in its own color, and showing the tab clears the mark
// while the failure's error waits there. A write in the tab on screen
// shows neither.
func TestRepoTabBackgroundWriteMarks(t *testing.T) {
	repoA := newGitRepo(t, "marks-a")
	repoA.CommitFile("a.txt", "a\n", "a1")
	repoB := newGitRepo(t, "marks-b")
	repoB.CommitFile("b.txt", "b\n", "b1")
	h := newTestApp(t)
	h.openRepo(repoA.StoreRepo())
	h.drain()
	h.app.newTab()
	h.openRepo(repoB.StoreRepo())
	h.drain()
	sessA := h.app.tabs[0].session

	backgroundWrite(t, h, 0, 1, "Fetch", nil)
	if !h.ui.HasText("Fetch finished in marks-a") {
		t.Fatalf("no toast naming the repository after a background fetch; texts=%q", h.ui.Texts())
	}
	if got := tabsWithDot(t, h, dotFinished); !slices.Equal(got, []string{"marks-a"}) {
		t.Fatalf("tabs marked finished = %q, want [marks-a]", got)
	}
	if got := tabsWithDot(t, h, dotFailed); len(got) != 0 {
		t.Fatalf("tabs marked failed after a successful write = %q", got)
	}

	h.app.switchTab(0)
	h.drain()
	if got := tabsWithDot(t, h, dotFinished); len(got) != 0 {
		t.Fatalf("tabs marked finished after showing the tab = %q, want none", got)
	}
	if mark := h.app.tabs[0].mark; mark != tabMarkNone {
		t.Fatalf("tab A mark after showing it = %d, want none", mark)
	}

	backgroundWrite(t, h, 0, 1, "Push", errors.New("remote hung up"))
	if !h.ui.HasText("Push failed in marks-a") {
		t.Fatalf("no failure toast naming the repository; texts=%q", h.ui.Texts())
	}
	if got := tabsWithDot(t, h, dotFailed); !slices.Equal(got, []string{"marks-a"}) {
		t.Fatalf("tabs marked failed = %q, want [marks-a]", got)
	}
	if got := tabsWithDot(t, h, dotFinished); len(got) != 0 {
		t.Fatalf("tabs marked finished after a failed write = %q", got)
	}
	if sessA.ActionErr() == nil {
		t.Fatal("the failed write left no error in its tab")
	}
	h.app.switchTab(0)
	h.drain()
	if got := tabsWithDot(t, h, dotFailed); len(got) != 0 {
		t.Fatalf("tabs marked failed after showing the tab = %q, want none", got)
	}
	if sessA.ActionErr() == nil {
		t.Fatal("showing the tab dropped the failed write's error before the user saw it")
	}

	// A write in the tab on screen keeps its own toast and marks nothing.
	if !h.app.session.DoThen("Fetch", func(*git.Repo) error { return nil }, func(error) { h.app.toast = "Fetch done" }) {
		t.Fatal("foreground fetch did not start")
	}
	h.queue.Drain(t)
	if h.app.toast != "Fetch done" {
		t.Fatalf("toast after a write in the tab on screen = %q, want the write's own", h.app.toast)
	}
	h.ui.Frame()
	for _, tab := range h.app.tabs {
		if tab.mark != tabMarkNone {
			t.Fatalf("a write in the tab on screen marked tab %q", tabName(tab))
		}
	}
}
