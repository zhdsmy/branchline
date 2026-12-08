package app

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// fastImportFileCommitsChain appends commits numbered start through end to
// the fixture's main through git fast-import, each rewriting file. Unlike
// fastImportFileCommits it chains onto the current HEAD, which fast-import
// never does on its own: the first commit of the stream names its parent
// explicitly. Commits of fastImportFileCommits are numbered from 1, so a
// chain following them starts at their count plus one.
func fastImportFileCommitsChain(t *testing.T, repo *gitRepoFixture, file, prefix string, start, end int) {
	t.Helper()
	head := strings.TrimSpace(repo.Git("rev-parse", "--verify", "HEAD"))
	var b strings.Builder
	for i := start; i <= end; i++ {
		subject := fmt.Sprintf("%s %d", prefix, i)
		content := fmt.Sprintf("%s content %d\n", prefix, i)
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\n", i)
		fmt.Fprintf(&b, "author Branchline Test <test@branchline.local> %d +0000\n", 1700000000+i)
		fmt.Fprintf(&b, "committer Branchline Test <test@branchline.local> %d +0000\n", 1700000000+i)
		fmt.Fprintf(&b, "data %d\n%s\n", len(subject), subject)
		if i == start {
			fmt.Fprintf(&b, "from %s\n", head)
		} else {
			fmt.Fprintf(&b, "from :%d\n", i-1)
		}
		fmt.Fprintf(&b, "M 100644 inline %s\ndata %d\n%s\n", file, len(content), content)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = repo.Path()
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
	)
	cmd.Stdin = strings.NewReader(b.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git fast-import: %v\n%s", err, out)
	}
}

// recInvocationsMatching lists the recorded invocations match accepts, in
// the order they ran.
func recInvocationsMatching(r *commandRecorder, match func(args []string) bool) [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out [][]string
	for _, args := range r.args {
		if match(args) {
			out = append(out, args)
		}
	}
	return out
}

// historyStashFixture builds a repository whose stash sits on the second
// commit of four: initial work, the stashed change, then two later commits,
// so the stash row must appear in the middle of the list, directly above
// the commit it was made on. It returns the base commit's hash and subject.
func historyStashFixture(t *testing.T, name, message string) (*gitRepoFixture, string) {
	t.Helper()
	repo := newGitRepo(t, name)
	base := repo.CommitFile("a.txt", "one\n", "base work")
	repo.WriteFile("a.txt", "one\nstashed change\n")
	pushStashCLI(t, repo, message)
	repo.CommitFile("b.txt", "two\n", "later one")
	repo.CommitFile("c.txt", "three\n", "later two")
	return repo, base
}

// historyStashMessage is the reflog subject git records for a stash pushed
// with the given message on branch main.
func historyStashMessage(message string) string {
	return "On main: " + message
}

// The stash entry of the repository appears in the History list as its own
// row directly above the commit it was made on: the row carries the reflog
// name, the stash message and the entry's accessibility label, and the
// header's commit count still counts only commits.
func TestHistoryStashRowVisible(t *testing.T) {
	repo, base := historyStashFixture(t, "hst-visible", "saved work")

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())

	texts := h.ui.Texts()
	stashLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	idxStash := slices.Index(texts, stashLabel)
	if idxStash < 0 {
		t.Fatalf("stash row label missing; texts=%q", texts)
	}
	idxBase := slices.Index(texts, commitRowLabel(base, "base work"))
	idxLaterOne := slices.Index(texts, "later one")
	if idxBase < 0 || idxLaterOne < 0 {
		t.Fatalf("commit rows missing: base=%d later-one=%d; texts=%q", idxBase, idxLaterOne, texts)
	}
	if !(idxLaterOne < idxStash && idxStash < idxBase) {
		t.Fatalf("row order later-one=%d stash=%d base=%d, want the stash row directly above its base commit", idxLaterOne, idxStash, idxBase)
	}
	if !h.ui.HasText("stash@{0}") {
		t.Fatalf("reflog name text missing from the stash row; texts=%q", texts)
	}
	if !h.ui.HasText("3 commits") {
		t.Fatalf("commit count header missing or counting stashes; texts=%q", texts)
	}
	// The row's own accessibility label is the only element of that name:
	// the sidebar's stash rows are "Stash stash@{0}" without the message.
	if n := countExactText(h.ui, stashLabel); n != 1 {
		t.Fatalf("exact stash row labels = %d, want the one History row", n)
	}
	cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Show Stashes")
	if !ok || !cb.Checked {
		t.Fatalf("Show Stashes checkbox access = %+v (found=%v), want present and checked", cb, ok)
	}
	if wantTip := "Show stashes above the commits they were made on"; cb.Description != wantTip {
		t.Fatalf("Show Stashes tooltip/description = %q, want %q", cb.Description, wantTip)
	}
	if fp, ok := h.ui.AccessByRole(ui.RoleCheckBox, "First Parent Only"); !ok || cb.Bounds.X <= fp.Bounds.X {
		t.Fatalf("Show Stashes bounds %+v must sit after First Parent Only bounds %+v (found=%v)", cb.Bounds, fp.Bounds, ok)
	}
}

// Unchecking Stashes drops the stash row without touching git: not one
// command runs — the snapshot already in memory is all the rearrangement
// needs. The choice lands in the repository's settings and is read back
// when the app reopens the repository.
func TestHistoryStashToggleHidesRows(t *testing.T) {
	repo, _ := historyStashFixture(t, "hst-toggle", "saved work")

	rec := &commandRecorder{}
	h := newTestApp(t)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	openHistoryPage(t, h, repo.StoreRepo())

	stashLabel := "Stash stash@{0} " + historyStashMessage("saved work")
	if !h.ui.HasText(stashLabel) {
		t.Fatalf("setup: stash row missing; texts=%q", h.ui.Texts())
	}
	if err := h.ui.Click(stashLabel); err != nil {
		t.Fatalf("select stash row before hiding: %v", err)
	}
	h.drain()
	if h.app.historyView.mode != historySingleCommit || !h.app.historyView.selection.Has("stash@{0}") {
		t.Fatalf("setup: stash row not selected (mode=%v, len=%d)", h.app.historyView.mode, h.app.historyView.selection.Len())
	}
	before := rec.countInvocations(func(args []string) bool { return true })

	if err := h.ui.Click("Show Stashes"); err != nil {
		t.Fatalf("click Show Stashes: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()

	if h.ui.HasText(stashLabel) {
		t.Fatalf("stash row still visible with Stashes off; texts=%q", h.ui.Texts())
	}
	if h.app.historyView.selection.Has("stash@{0}") || h.app.historyView.mode != historyNoSelection {
		t.Fatalf("hiding stashes left selected stash behind: has=%v mode=%v", h.app.historyView.selection.Has("stash@{0}"), h.app.historyView.mode)
	}
	if cb, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Show Stashes"); !ok || cb.Checked {
		t.Fatalf("Show Stashes checkbox access = %+v (found=%v), want unchecked", cb, ok)
	}
	if !h.ui.HasText("3 commits") {
		t.Fatalf("commit count header changed; texts=%q", h.ui.Texts())
	}
	if after := rec.countInvocations(func(args []string) bool { return true }); after != before {
		t.Fatalf("git invocations across the toggle = %d, want %d: hiding stashes must not run one command", after, before)
	}
	if !h.app.session.HistoryHideStashes() {
		t.Fatal("session did not record the hide choice")
	}
	id := h.app.session.Meta().ID
	meta, ok := h.store.Get(id)
	if !ok {
		t.Fatal("repository missing from the store")
	}
	if !meta.Local.HistoryHideStashes {
		t.Fatalf("repo settings = %+v, want historyHideStashes saved", meta.Local)
	}
	rawSettings, err := os.ReadFile(h.store.Path())
	if err != nil {
		t.Fatalf("read settings file: %v", err)
	}
	if !strings.Contains(string(rawSettings), `"historyHideStashes": true`) {
		t.Fatalf("settings file missing historyHideStashes key:\n%s", rawSettings)
	}

	// A new app instance over the same store file reopens the repository:
	// the stash rows stay hidden, and showing them again runs no git either.
	rec2 := &commandRecorder{}
	h2 := newTestAppAtStore(t, h.store.Path())
	h2.app.openRepoFn = recordingOpenRepoFn(h2, rec2)
	openHistoryPage(t, h2, repo.StoreRepo())
	if !h2.app.session.HistoryHideStashes() {
		t.Fatal("reopened session lost the hide choice")
	}
	if cb, ok := h2.ui.AccessByRole(ui.RoleCheckBox, "Show Stashes"); !ok || cb.Checked {
		t.Fatalf("reopened Show Stashes checkbox access = %+v (found=%v), want unchecked", cb, ok)
	}
	if h2.ui.HasText(stashLabel) {
		t.Fatalf("stash row visible in the reopened app; texts=%q", h2.ui.Texts())
	}
	beforeShow := rec2.countInvocations(func(args []string) bool { return true })
	if err := h2.ui.Click("Show Stashes"); err != nil {
		t.Fatalf("re-check Show Stashes: %v", err)
	}
	h2.drain()
	if !h2.ui.HasText(stashLabel) {
		t.Fatalf("stash row missing after re-checking Show Stashes; texts=%q", h2.ui.Texts())
	}
	if afterShow := rec2.countInvocations(func(args []string) bool { return true }); afterShow != beforeShow {
		t.Fatalf("git invocations when showing stashes again = %d, want %d", afterShow, beforeShow)
	}
}

// A stash whose base commit is deeper than the first page appears once
// paging reaches its commit — through the ordinary page append, not a full
// reload: the page read is the single git log call carrying --skip.
func TestHistoryStashRowsAppearAfterPaging(t *testing.T) {
	repo := newGitRepo(t, "hst-paging")
	// Three commits first so the stash's base lands at the end of the
	// chain: with 600 commits in total it is only reachable on page two.
	fastImportFileCommits(t, repo, "f.txt", "hist", 3)
	base := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))
	repo.Git("reset", "--hard", "-q")
	repo.WriteFile("f.txt", "hist content 3\nstashed\n")
	pushStashCLI(t, repo, "deep work")
	fastImportFileCommitsChain(t, repo, "f.txt", "hist", 4, 600)

	rec := &commandRecorder{}
	h := newTestApp(t)
	h.app.openRepoFn = recordingOpenRepoFn(h, rec)
	openHistoryPage(t, h, repo.StoreRepo())

	if got := len(h.app.session.Snapshot().Commits); got != 500 {
		t.Fatalf("first page = %d commits, want 500", got)
	}
	stashLabel := "Stash stash@{0} " + historyStashMessage("deep work")
	if h.ui.HasText(stashLabel) {
		t.Fatal("setup: stash row visible before its base commit was paged in")
	}
	logsBefore := rec.countInvocations(func(args []string) bool { return gitSubcommandIs(args, "log") })

	if !scrollHistoryToLoad(t, h) {
		t.Fatal("reached the end of the commit list without a page read starting")
	}
	h.drain()

	if got := len(h.app.session.Snapshot().Commits); got != 600 {
		t.Fatalf("commits after paging = %d, want 600 appended to the 500 loaded", got)
	}
	// The page append runs exactly one git log, and it is the paginated
	// walk: --skip proves the seam join, a fresh full-page walk would not
	// carry it.
	logs := recInvocationsMatching(rec, func(args []string) bool { return gitSubcommandIs(args, "log") })
	if len(logs)-logsBefore != 1 {
		t.Fatalf("git log invocations during paging = %d, want exactly one", len(logs)-logsBefore)
	}
	if !slices.Contains(logs[len(logs)-1], "--skip") {
		t.Fatalf("the paging read %v carries no --skip: the history silently fell back to a full reload", logs[len(logs)-1])
	}

	// The display rows hold one row more than the commits — the stash —
	// even though the virtual list has not mounted it yet: mounting it is
	// what scrolling to the end of the list does next.
	if got := h.app.historyView.rowsCache.result.count(); got != 601 {
		t.Fatalf("display rows after paging = %d, want 601 (600 commits plus the stash row)", got)
	}
	for step := 0; step < 200; step++ {
		_, last := h.app.historyView.list.Visible()
		if last >= 600 {
			break
		}
		scrollHistoryStep(t, h, 1500)
		if step == 199 {
			t.Fatalf("never reached the bottom rows; last visible %d", last)
		}
	}

	texts := h.ui.Texts()
	idxStash := slices.Index(texts, stashLabel)
	if idxStash < 0 {
		t.Fatalf("stash row missing after its base commit paged in; texts tail=%q", texts[len(texts)-min(len(texts), 40):])
	}
	// Directly above its base commit, at the end of the walk: no other
	// row's label — one row renders several texts — may lie between the
	// stash row's label and the base commit row's.
	idxBase := slices.Index(texts, commitRowLabel(base, "hist 3"))
	if idxBase < 0 {
		t.Fatalf("base commit row missing; texts tail=%q", texts[len(texts)-min(len(texts), 40):])
	}
	if idxBase < idxStash {
		t.Fatalf("stash row at text %d renders below its base commit row at %d", idxStash, idxBase)
	}
	for _, between := range texts[idxStash+1 : idxBase] {
		if strings.HasPrefix(between, "Commit ") || strings.HasPrefix(between, "Stash ") {
			t.Fatalf("row %q renders between the stash row and its base commit: the stash is not directly above it", between)
		}
	}
}
