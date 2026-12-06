package app

// The Ignore submenu of a Local Changes file row: untracked files offer
// their exact file, their extension and every parent folder as gitignore
// rules; choosing one appends it to .gitignore without staging anything,
// the file leaves the Unstaged list, and the toast names the outcome.
// Files of every other status offer no Ignore at all.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// gitignoreMenuFixture builds a repository with one committed file and the
// untracked files the Ignore menu tests share.
func gitignoreMenuFixture(t *testing.T, name string) *gitRepoFixture {
	t.Helper()
	repo := newGitRepo(t, name)
	repo.CommitFile("base.txt", "base\n", "initial commit")
	return repo
}

// chooseIgnoreRule opens the context menu of the file row and chooses the
// rule from its Ignore submenu, then drains the write.
func chooseIgnoreRule(t *testing.T, h *testHarness, rowLabel, rule string) {
	t.Helper()
	if err := h.ui.RightClick(rowLabel); err != nil {
		t.Fatalf("right-click %q: %v\ntexts=%q", rowLabel, err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Ignore", rule); err != nil {
		t.Fatalf("choose Ignore > %q of %q: %v; menu=%q", rule, rowLabel, err, h.ui.Menu())
	}
	h.drain()
}

// repoFileBytes reads exact bytes of a file inside the fixture.
func repoFileBytes(t *testing.T, repo *gitRepoFixture, rel string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repo.Path(), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return raw
}

// assertGitignoreInWorktreeOnly proves .gitignore shows as a worktree
// change — untracked or modified — and never as a staged one.
func assertGitignoreInWorktreeOnly(t *testing.T, h *testHarness) {
	t.Helper()
	for _, text := range h.ui.Texts() {
		if strings.HasPrefix(text, "Staged .gitignore") {
			t.Fatalf(".gitignore is staged; texts=%q", text)
		}
	}
	snap := h.app.session.Snapshot().Status
	for _, f := range snap.Staged {
		if f.Path == ".gitignore" {
			t.Fatalf(".gitignore in the staged snapshot: %+v", snap.Staged)
		}
	}
}

// The context menu of an untracked file carries the Ignore submenu right
// before Stash Changes…, and choosing the exact-file rule appends it to
// .gitignore: the file leaves the Unstaged list, .gitignore itself shows
// as a worktree change and nothing is staged, the toast names the rule,
// and git check-ignore answers the file ignored but not the same file
// name outside the anchor.
func TestIgnoreMenuExactFileRule(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-exact")
	repo.WriteFile("src/gen/out.txt", "generated\n")
	repo.WriteFile("x/src/gen/out.txt", "namesake\n")

	h := openChangesHarness(t, repo)

	if err := h.ui.RightClick("Unstaged src/gen/out.txt"); err != nil {
		t.Fatalf("right-click untracked row: %v\ntexts=%q", err, h.ui.Texts())
	}
	wantMenu := []string{
		"Open", "Open With…", "Quick Look", "-",
		"Open in External Diff Tool", "-", "Ignore", "Stash Changes…", "File History…", "Blame…",
	}
	if menu := h.ui.Menu(); !slices.Equal(menu, wantMenu) {
		t.Fatalf("untracked file menu = %q, want %q", menu, wantMenu)
	}
	if err := h.ui.ChooseMenuItem("Ignore", "/src/gen/out.txt"); err != nil {
		t.Fatalf("choose the exact-file rule: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "/src/gen/out.txt\n" {
		t.Fatalf(".gitignore = %q, want exactly the chosen rule", got)
	}
	h.ui.Frame()
	if !hasToastAccessNode(h.ui, "Added /src/gen/out.txt to .gitignore") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Unstaged src/gen/out.txt") {
		t.Fatalf("the ignored file still lists in Unstaged; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged x/src/gen/out.txt") {
		t.Fatalf("the namesake outside the anchor vanished too; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged .gitignore") {
		t.Fatalf(".gitignore does not show as an untracked change; texts=%q", h.ui.Texts())
	}
	assertGitignoreInWorktreeOnly(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the write recorded an error: %v", err)
	}
}

// Choosing the extension rule ignores every untracked file of the
// extension, not only the row's file.
func TestIgnoreMenuExtensionRule(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-ext")
	repo.WriteFile("a.log", "one\n")
	repo.WriteFile("b.log", "two\n")
	repo.WriteFile("c.txt", "three\n")

	h := openChangesHarness(t, repo)
	chooseIgnoreRule(t, h, "Unstaged a.log", "*.log")

	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "*.log\n" {
		t.Fatalf(".gitignore = %q, want exactly *.log", got)
	}
	h.ui.Frame()
	if !hasToastAccessNode(h.ui, "Added *.log to .gitignore") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Unstaged a.log") || h.ui.HasText("Unstaged b.log") {
		t.Fatalf("a .log file still lists in Unstaged; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged c.txt") {
		t.Fatalf("the .txt file vanished with the .log ones; texts=%q", h.ui.Texts())
	}
	assertGitignoreInWorktreeOnly(t, h)
}

// Choosing a folder rule ignores every untracked file inside the folder.
func TestIgnoreMenuFolderRule(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-folder")
	repo.WriteFile("src/one.txt", "one\n")
	repo.WriteFile("src/two.txt", "two\n")
	repo.WriteFile("top.txt", "top\n")

	h := openChangesHarness(t, repo)
	chooseIgnoreRule(t, h, "Unstaged src/one.txt", "/src/")

	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "/src/\n" {
		t.Fatalf(".gitignore = %q, want exactly /src/", got)
	}
	if h.ui.HasText("Unstaged src/one.txt") || h.ui.HasText("Unstaged src/two.txt") {
		t.Fatalf("a file of src still lists in Unstaged; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Unstaged top.txt") {
		t.Fatalf("the file outside src vanished with it; texts=%q", h.ui.Texts())
	}
	assertGitignoreInWorktreeOnly(t, h)
}

// Choosing a rule .gitignore already carries writes nothing and answers
// the already-has toast instead. The second choice runs before the first
// write's reload lands in the snapshot: the second file still lists at
// that point, and its menu offers the same extension rule.
func TestIgnoreMenuAlreadyHasRuleToasts(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-already")
	repo.WriteFile("a.log", "one\n")
	repo.WriteFile("b.log", "two\n")

	h := openChangesHarness(t, repo)
	if err := h.ui.RightClick("Unstaged a.log"); err != nil {
		t.Fatalf("right-click a.log: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Ignore", "*.log"); err != nil {
		t.Fatalf("choose *.log: %v; menu=%q", err, h.ui.Menu())
	}
	// Run exactly the write's completion: busy clears and the toast posts,
	// but the reload it spawned has not landed in the snapshot, so b.log
	// still lists as untracked.
	h.queue.RunNext(t)
	h.ui.Frame()

	if err := h.ui.RightClick("Unstaged b.log"); err != nil {
		t.Fatalf("right-click b.log before the reload: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Ignore", "*.log"); err != nil {
		t.Fatalf("choose *.log again: %v; menu=%q", err, h.ui.Menu())
	}
	h.drain()

	h.ui.Frame()
	if !hasToastAccessNode(h.ui, ".gitignore already has *.log") {
		t.Fatalf("the already-has toast is missing; texts=%q", h.ui.Texts())
	}
	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "*.log\n" {
		t.Fatalf(".gitignore = %q, want the single rule unrewritten", got)
	}
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the duplicate write recorded an error: %v", err)
	}
}

// Files of every other status — tracked, staged, conflicted, already
// ignored — never carry the Ignore submenu.
func TestIgnoreMenuHiddenForOtherStatuses(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-hidden")
	repo.WriteFile("base.txt", "base\nmodified\n")
	repo.WriteFile("staged-new.txt", "staged\n")
	repo.Git("add", "--", "staged-new.txt")
	repo.WriteFile(".gitignore", "ignored.txt\n")
	repo.WriteFile("ignored.txt", "hidden\n")
	repo.WriteFile("untracked.txt", "visible\n")

	h := openChangesHarness(t, repo)

	assertNoIgnore := func(rowLabel string) {
		t.Helper()
		if err := h.ui.RightClick(rowLabel); err != nil {
			t.Fatalf("right-click %q: %v\ntexts=%q", rowLabel, err, h.ui.Texts())
		}
		menu := h.ui.Menu()
		if slices.Contains(menu, "Ignore") {
			t.Fatalf("menu of %q = %q carries Ignore", rowLabel, menu)
		}
		h.ui.CloseMenu()
		h.ui.Frame()
	}

	assertNoIgnore("Unstaged base.txt")
	assertNoIgnore("Staged staged-new.txt")

	// A conflicted file: tracked on both sides of a merge stop.
	repo.WriteFile("conflict.txt", "main\n")
	repo.Git("add", "--", "conflict.txt")
	repo.Git("commit", "-m", "conflict base")
	repo.Git("checkout", "-q", "-b", "side")
	repo.WriteFile("conflict.txt", "side\n")
	repo.Git("commit", "-q", "-am", "side change")
	repo.Git("checkout", "-q", "main")
	repo.WriteFile("conflict.txt", "main changed\n")
	repo.Git("commit", "-q", "-am", "main change")
	if _, err := tryGitCommand(repo.Path(), "merge", "side"); err == nil {
		t.Fatal("fixture broken: the merge of side did not conflict")
	}
	h.app.session.Reload()
	h.drain()
	if len(h.app.session.Snapshot().Status.Conflicts) == 0 {
		t.Fatal("fixture broken: no conflicted files in the snapshot")
	}
	assertNoIgnore("Conflicted conflict.txt")

	// The ignored file itself never lists without the ignored-files view,
	// so it can never carry the menu either.
	if h.ui.HasText("Unstaged ignored.txt") {
		t.Fatal("fixture broken: the ignored file lists without the ignored view")
	}

	// The untracked file of the same repository does carry it: the probe
	// above is not vacuous.
	if err := h.ui.RightClick("Unstaged untracked.txt"); err != nil {
		t.Fatalf("right-click untracked.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	if menu := h.ui.Menu(); !slices.Contains(menu, "Ignore") {
		t.Fatalf("menu of the untracked file = %q misses Ignore", menu)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// While a write is in flight the Ignore submenu is disabled and choosing
// it is impossible, exactly as Stash Changes… is.
func TestIgnoreMenuDisabledWhileBusy(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-busy")
	repo.WriteFile("a.txt", "one\n")

	h := openChangesHarness(t, repo)
	// Positive control first: idle, the rule applies.
	chooseIgnoreRule(t, h, "Unstaged a.txt", "/a.txt")
	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "/a.txt\n" {
		t.Fatalf("positive control: .gitignore = %q", got)
	}

	// Busy: the submenu cannot open.
	repo.WriteFile("b.txt", "two\n")
	h.app.session.Reload()
	h.drain()
	h.app.session.busy = true
	h.app.session.busyLabel = "Busy for test"
	if err := h.ui.RightClick("Unstaged b.txt"); err != nil {
		t.Fatalf("right-click b.txt: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Ignore", "/b.txt"); err == nil {
		t.Fatal("the Ignore submenu opened while busy")
	}
	h.ui.CloseMenu()
	h.ui.Frame()
	h.app.session.busy = false
	h.app.session.busyLabel = ""
	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "/a.txt\n" {
		t.Fatalf(".gitignore changed through the disabled submenu: %q", got)
	}
}

// The rules the submenu offers come from git.IgnoreRules in its own order:
// the exact file, the extension, then the parent folders nearest first.
// Choosing each of the three in turn proves every one is wired where it
// belongs.
func TestIgnoreMenuOffersEveryRuleInOrder(t *testing.T) {
	rules := git.IgnoreRules("src/gen/out.txt")
	var want []string
	for _, r := range rules {
		want = append(want, r.Pattern)
	}
	if !slices.Equal(want, []string{"/src/gen/out.txt", "*.txt", "/src/gen/", "/src/"}) {
		t.Fatalf("fixture broken: IgnoreRules = %q", want)
	}

	for i, rule := range want {
		t.Run(rule, func(t *testing.T) {
			repo := gitignoreMenuFixture(t, "ign-each")
			repo.WriteFile("src/gen/out.txt", "generated\n")
			h := openChangesHarness(t, repo)
			chooseIgnoreRule(t, h, "Unstaged src/gen/out.txt", rule)
			got := string(repoFileBytes(t, repo, ".gitignore"))
			if !strings.Contains(got, rule+"\n") {
				t.Fatalf("rule %d %q: .gitignore = %q misses it", i, rule, got)
			}
			if h.ui.HasText("Unstaged src/gen/out.txt") {
				t.Fatalf("rule %d %q did not hide the file it stands for; texts=%q", i, rule, h.ui.Texts())
			}
		})
	}
}

// An untracked nested repository reports a trailing-slash path like
// nested/sub.mod/: its Ignore submenu offers one folder rule per directory
// level without duplicating the nested repository itself and without
// inventing an extension rule from the folder name.
func TestIgnoreMenuNestedRepoTrailingSlash(t *testing.T) {
	repo := gitignoreMenuFixture(t, "ign-nested-repo")
	nestedDir := filepath.Join(repo.Path(), "nested", "sub.mod")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("mkdir nested repo: %v", err)
	}
	runGitCommand(t, nestedDir, "init", "-q", "-b", "main")
	runGitCommand(t, nestedDir, "config", "user.name", "Test")
	runGitCommand(t, nestedDir, "config", "user.email", "test@branchline.local")
	if err := os.WriteFile(filepath.Join(nestedDir, "inner.txt"), []byte("inner\n"), 0o644); err != nil {
		t.Fatalf("write nested repo file: %v", err)
	}
	runGitCommand(t, nestedDir, "add", "inner.txt")
	runGitCommand(t, nestedDir, "commit", "-q", "-m", "nested init")

	h := openChangesHarness(t, repo)
	if !h.ui.HasText("Unstaged nested/sub.mod/") {
		t.Fatalf("nested repository did not appear as trailing-slash untracked row; texts=%q", h.ui.Texts())
	}
	if rules := git.IgnoreRules("nested/sub.mod/"); len(rules) != 2 || rules[0].Pattern != "/nested/sub.mod/" || rules[1].Pattern != "/nested/" {
		t.Fatalf("IgnoreRules(\"nested/sub.mod/\") = %+v, want [/nested/sub.mod/ /nested/]", rules)
	}

	if err := h.ui.RightClick("Unstaged nested/sub.mod/"); err != nil {
		t.Fatalf("right-click nested repo row: %v\ntexts=%q", err, h.ui.Texts())
	}
	if err := h.ui.ChooseMenuItem("Ignore", "*.mod"); err == nil {
		t.Fatal("trailing-slash nested repo offered an extension rule *.mod")
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	chooseIgnoreRule(t, h, "Unstaged nested/sub.mod/", "/nested/sub.mod/")
	if got := string(repoFileBytes(t, repo, ".gitignore")); got != "/nested/sub.mod/\n" {
		t.Fatalf(".gitignore = %q, want /nested/sub.mod/", got)
	}
	h.ui.Frame()
	if !hasToastAccessNode(h.ui, "Added /nested/sub.mod/ to .gitignore") {
		t.Fatalf("the added toast is missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("Unstaged nested/sub.mod/") {
		t.Fatalf("the ignored nested repo still lists in Unstaged; texts=%q", h.ui.Texts())
	}
	assertGitignoreInWorktreeOnly(t, h)
}
