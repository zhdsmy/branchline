package app

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// setupTripleStashRepo builds a repository with three stash entries pushed
// oldest to newest: "first stash", "middle stash", "newest stash".
func setupTripleStashRepo(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("a.txt", "one\n", "initial commit")
	for i, message := range []string{"first stash", "middle stash", "newest stash"} {
		repo.WriteFile("a.txt", strings.Repeat("x", i+1)+"\n")
		pushStashCLI(t, repo, message)
	}
	return repo
}

// chooseStashMenuItem right-clicks the stash row named name and chooses the
// context menu item, failing the test when either is impossible.
func chooseStashMenuItem(t *testing.T, h *testHarness, rowName, item string) {
	t.Helper()
	if err := h.ui.RightClick("Stash " + rowName); err != nil {
		t.Fatalf("right-click stash row %q: %v\ntexts=%q", rowName, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem(item); err != nil {
		t.Fatalf("choose %s: %v; menu=%q", item, err, h.ui.Menu())
	}
	h.ui.Frame()
}

// openRenameStashDialog opens the Rename Stash dialog of the entry named
// name through the row's context menu.
func openRenameStashDialog(t *testing.T, h *testHarness, name string) {
	t.Helper()
	chooseStashMenuItem(t, h, name, "Rename…")
	if !h.ui.HasText("Rename Stash") {
		t.Fatalf("Rename Stash dialog did not open for %s; texts=%q", name, h.ui.Texts())
	}
}

// stashMessages returns the trimmed reflog subjects of the stash entries of
// dir, newest first — the text the sidebar rows show.
func stashMessages(t *testing.T, dir string) []string {
	t.Helper()
	out := strings.TrimSpace(runGitCommand(t, dir, "stash", "list", "--format=%gs"))
	if out == "" {
		return nil
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines
}

// The Rename Stash dialog opens from the row's context menu with the
// entry's identity line, the input prefilled with the current message and
// every rune of it selected — typing replaces the whole draft — and the
// Rename button disabled while the draft is empty or unchanged. Enter in
// the input confirms exactly like the button.
func TestStashRenameDialogPrefillSelectionAndDisabledStates(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-ren-form")
	h := openStashApp(t, repo)

	openRenameStashDialog(t, h, "stash@{1}")

	// The dialog names the entry with the same monospace identity line the
	// Drop dialog uses, and the input starts from the current message.
	if !h.ui.HasText("stash@{1}") {
		t.Fatalf("dialog does not name the target entry; texts=%q", h.ui.Texts())
	}
	field, ok := h.ui.AccessByRole(ui.RoleTextField, "Stash message")
	if !ok {
		t.Fatalf("rename input missing; texts=%q", h.ui.Texts())
	}
	if field.Value != "On main: middle stash" {
		t.Fatalf("input prefill = %q, want the entry message %q", field.Value, "On main: middle stash")
	}

	// Unchanged is no rename: the button starts disabled. An empty draft is
	// disabled too, and neither state starts a write.
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Rename Stash"); !ok || !btn.Disabled {
		t.Fatalf("Confirm Rename Stash at open = %+v (found=%v), want disabled on the unchanged draft", btn, ok)
	}
	h.ui.Command("selectAll")
	h.ui.Frame()
	h.ui.Key(0, ui.KeyBackspace)
	h.ui.Frame()
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Stash message"); !ok || field.Value != "" {
		v := ""
		if ok {
			v = field.Value
		}
		t.Fatalf("input after select-all backspace = %q, want empty", v)
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Rename Stash"); !ok || !btn.Disabled {
		t.Fatalf("Confirm Rename Stash with an empty draft = %+v (found=%v), want disabled", btn, ok)
	}
	if n := stashCount(t, repo.Path()); n != 3 {
		t.Fatalf("stash count after the disabled states = %d, want 3", n)
	}

	// Select-all is the opening state: reopening the dialog and typing one
	// word replaces the whole prefilled message instead of inserting into it.
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	openRenameStashDialog(t, h, "stash@{1}")
	h.ui.Type("replacement")
	h.ui.Frame()
	field, ok = h.ui.AccessByRole(ui.RoleTextField, "Stash message")
	if !ok || field.Value != "replacement" {
		v := ""
		if ok {
			v = field.Value
		}
		t.Fatalf("input after typing over the opening selection = %q, want %q — the prefill was not selected", v, "replacement")
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Rename Stash"); !ok || btn.Disabled {
		t.Fatalf("Confirm Rename Stash with a changed draft = %+v (found=%v), want enabled", btn, ok)
	}
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if h.ui.HasText("Rename Stash") {
		t.Fatal("the dialog stayed open after Cancel")
	}
	if n := stashCount(t, repo.Path()); n != 3 {
		t.Fatalf("stash count after cancel = %d, want 3", n)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("canceling recorded an error: %v", err)
	}
}

// Confirming the rename moves the entry to the front of the list with the
// new message — stash store always lands at stash@{0} — rewrites the commit
// without touching its tree or parents, and leaves every other entry in
// place. Enter in the input is the confirm.
func TestStashRenameEntryMovesToFrontKeepingTreeAndOthers(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-ren-apply")
	before := stashHashes(t, repo.Path())
	if len(before) != 3 {
		t.Fatalf("fixture: stash hashes = %v, want three", before)
	}
	middleHash := before[1]
	middleTree := strings.TrimSpace(repo.Git("rev-parse", "stash@{1}^{tree}"))
	middleParents := strings.TrimSpace(repo.Git("show", "-s", "--format=%P", "stash@{1}"))

	h := openStashApp(t, repo)
	openRenameStashDialog(t, h, "stash@{1}")
	h.ui.Command("selectAll")
	h.ui.Frame()
	h.ui.Type("renamed middle work")
	h.ui.Frame()
	// Enter in the input confirms exactly like the Rename button.
	h.ui.Key(0, ui.KeyEnter)
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected rename error: %v", err)
	}
	messages := stashMessages(t, repo.Path())
	if len(messages) != 3 {
		t.Fatalf("stash messages after rename = %v, want three entries", messages)
	}
	if messages[0] != "renamed middle work" {
		t.Fatalf("newest entry message = %q, want the rename — the entry did not move to the front", messages[0])
	}
	if messages[1] != "On main: newest stash" || messages[2] != "On main: first stash" {
		t.Fatalf("the other entries changed or reordered: %v", messages)
	}
	after := stashHashes(t, repo.Path())
	if after[0] == middleHash {
		t.Fatal("the rename kept the original commit — nothing was rewritten")
	}
	if after[1] != before[0] || after[2] != before[2] {
		t.Fatalf("the other entries' commits changed: before %v after %v", before, after)
	}
	if got := strings.TrimSpace(repo.Git("rev-parse", after[0]+"^{tree}")); got != middleTree {
		t.Fatalf("renamed commit tree = %q, want the original %q", got, middleTree)
	}
	if got := strings.TrimSpace(repo.Git("show", "-s", "--format=%P", after[0])); got != middleParents {
		t.Fatalf("renamed commit parents = %q, want the original %q", got, middleParents)
	}
	if msg := strings.TrimSpace(repo.Git("log", "-1", "--format=%B", after[0])); msg != "renamed middle work" {
		t.Fatalf("renamed commit message = %q, want exactly the typed text — no On <branch>: prefix may be added", msg)
	}
	// The row key carries the hash, so the selection does not follow the
	// renamed entry.
	if row, ok := findAccessNode(t, h.ui, "Stash stash@{0}"); ok && row.Selected {
		t.Fatal("the renamed entry is selected in the sidebar")
	}
	if h.ui.HasText("Rename Stash") {
		t.Fatal("the dialog stayed open after a successful rename")
	}
}

// The button path confirms the same way: clicking Rename after editing the
// draft renames the entry.
func TestStashRenameConfirmButton(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-ren-button")
	h := openStashApp(t, repo)

	openRenameStashDialog(t, h, "stash@{0}")
	h.ui.Command("selectAll")
	h.ui.Frame()
	h.ui.Type("button renamed")
	h.ui.Frame()
	if err := h.ui.Click("Confirm Rename Stash"); err != nil {
		t.Fatalf("click Confirm Rename Stash: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected rename error: %v", err)
	}
	messages := stashMessages(t, repo.Path())
	if len(messages) != 3 || messages[0] != "button renamed" {
		t.Fatalf("stash messages after button rename = %v, want the new message at the front", messages)
	}
}

// A duplicate of the target's (hash, message) group appearing while the
// dialog waits changes the group size: confirming errors and not a single
// entry is renamed — the original keeps its message and position.
func TestStashRenameGroupGrowthRefuses(t *testing.T) {
	repo := newGitRepo(t, "stash-ren-dup")
	repo.CommitFile("a.txt", "one\n", "initial commit")
	repo.WriteFile("a.txt", "target\n")
	targetHash := pushStashCLI(t, repo, "duplicated rename")
	targetMessage := strings.TrimSpace(repo.Git("stash", "list", "--format=%gs", "-1"))

	h := openStashApp(t, repo)
	openRenameStashDialog(t, h, "stash@{0}")

	// A second writer pushes an unrelated entry and stores the target's
	// commit again with its exact reflog message: the group grows 1 → 2.
	repo.WriteFile("a.txt", "in between\n")
	pushStashCLI(t, repo, "in between stash")
	repo.Git("stash", "store", "-m", targetMessage, targetHash)
	if n := stashCount(t, repo.Path()); n != 3 {
		t.Fatalf("fixture: stash count after duplication = %d, want 3", n)
	}

	h.ui.Command("selectAll")
	h.ui.Frame()
	h.ui.Type("should never land")
	h.ui.Frame()
	if err := h.ui.Click("Confirm Rename Stash"); err != nil {
		t.Fatalf("click Confirm Rename Stash: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("renaming with a grown duplicate group produced no ActionErr")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("no Repository Error status after the refusal; texts=%q", h.ui.Texts())
	}
	if n := stashCount(t, repo.Path()); n != 3 {
		t.Fatalf("stash count after the refusal = %d, want 3: nothing may change", n)
	}
	for _, message := range stashMessages(t, repo.Path()) {
		if message == "should never land" {
			t.Fatalf("the refused rename landed its message: %v", stashMessages(t, repo.Path()))
		}
	}
	if count := 0; true {
		for _, hash := range stashHashes(t, repo.Path()) {
			if hash == targetHash {
				count++
			}
		}
		if count != 2 {
			t.Fatalf("target hash occurrences = %d, want the two original duplicates untouched", count)
		}
	}
}

// Without a committer identity the rewrite cannot create its commit: the
// rename errors and the list is unchanged.
func TestStashRenameWithoutCommitterIdentityFails(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-ren-noident")
	before := stashHashes(t, repo.Path())

	// Identity only for the git subprocesses: the repository config loses
	// its user, useConfigOnly forbids the auto-detected fallback, and the
	// child environment points at empty global and system configuration so
	// nothing else can answer.
	repo.Git("config", "--unset", "user.name")
	repo.Git("config", "--unset", "user.email")
	repo.Git("config", "user.useConfigOnly", "true")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	h := openStashApp(t, repo)
	openRenameStashDialog(t, h, "stash@{0}")
	h.ui.Command("selectAll")
	h.ui.Frame()
	h.ui.Type("never written")
	h.ui.Frame()
	if err := h.ui.Click("Confirm Rename Stash"); err != nil {
		t.Fatalf("click Confirm Rename Stash: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("renaming without a committer identity produced no ActionErr")
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("no Repository Error status after the identity failure; texts=%q", h.ui.Texts())
	}
	after := stashHashes(t, repo.Path())
	if strings.Join(after, ",") != strings.Join(before, ",") {
		t.Fatalf("the stash changed despite the failed rename: before %v after %v", before, after)
	}
}

// While a write runs, Rename… is disabled in the context menu so a second
// operation cannot start.
func TestStashRenameMenuItemDisabledWhileBusy(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-ren-busy")
	h := openStashApp(t, repo)

	clickStashRow(t, h, "stash@{0}")
	h.queue.PauseWorkers()
	if err := h.ui.Click("Pop"); err != nil {
		t.Fatalf("click inline Pop: %v", err)
	}
	worker := h.queue.WaitWorker(t)
	h.queue.ResumeWorkers()
	h.ui.Frame()
	if !h.app.session.Busy() {
		t.Fatal("session not busy with the pop held")
	}

	if err := h.ui.RightClick("Stash stash@{1}"); err != nil {
		t.Fatalf("right-click stash row while busy: %v", err)
	}
	if err := h.ui.ChooseMenuItem("Rename…"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("choosing Rename… while busy = %v, want a disabled refusal", err)
	}
	h.ui.CloseMenu()

	h.queue.ReleaseWorker(worker)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected held pop error: %v", err)
	}
}

// Switching repositories closes the Rename Stash dialog with every other
// stash dialog: the captured identity belongs to the repository it was
// taken from.
func TestStashRenameDialogClosesOnRepoSwitch(t *testing.T) {
	repo := setupTripleStashRepo(t, "stash-ren-switch-a")
	h := openStashApp(t, repo)

	openRenameStashDialog(t, h, "stash@{0}")

	repoB := newGitRepo(t, "stash-ren-switch-b")
	repoB.CommitFile("b.txt", "b\n", "initial commit")
	repoB.WriteFile("b.txt", "more\n")
	pushStashCLI(t, repoB, "other repo stash")
	h.openRepo(repoB.StoreRepo())
	h.drain()

	if h.ui.HasText("Rename Stash") {
		t.Fatal("the Rename Stash dialog survived the repository switch")
	}
	if st := h.app.stashUI(); st.renOpen {
		t.Fatal("the rename dialog state survived the repository switch")
	}
}
