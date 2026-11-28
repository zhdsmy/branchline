package app

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
)

// fastImportRenameHistory appends a linear history to the fixture in one
// fast-import stream: before commits growing old.txt as "<prefix> old <i>",
// one pure rename of old.txt to new.txt, and after commits growing new.txt
// as "<prefix> new <i>", so pagination tests can cross the rename without
// hundreds of shell-outs.
func fastImportRenameHistory(t *testing.T, repo *gitRepoFixture, prefix string, before, after int) {
	t.Helper()
	var b strings.Builder
	writeCommit := func(mark, from int, subject string, fileops string) {
		fmt.Fprintf(&b, "commit refs/heads/main\nmark :%d\n", mark)
		fmt.Fprintf(&b, "author Branchline Test <test@branchline.local> %d +0000\n", 1700000000+mark)
		fmt.Fprintf(&b, "committer Branchline Test <test@branchline.local> %d +0000\n", 1700000000+mark)
		fmt.Fprintf(&b, "data %d\n%s\n", len(subject), subject)
		if from > 0 {
			fmt.Fprintf(&b, "from :%d\n", from)
		}
		b.WriteString(fileops)
	}
	modify := func(file, content string) string {
		return fmt.Sprintf("M 100644 inline %s\ndata %d\n%s\n", file, len(content), content)
	}
	for i := 1; i <= before; i++ {
		content := fmt.Sprintf("%s old %d\n", prefix, i)
		writeCommit(i, i-1, fmt.Sprintf("%s old %d", prefix, i), modify("old.txt", content))
	}
	rename := before + 1
	writeCommit(rename, before, "rename to new", "D old.txt\n"+modify("new.txt", fmt.Sprintf("%s old %d\n", prefix, before)))
	for i := 1; i <= after; i++ {
		mark := rename + i
		content := fmt.Sprintf("%s new %d\n", prefix, i)
		writeCommit(mark, mark-1, fmt.Sprintf("%s new %d", prefix, i), modify("new.txt", content))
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

// fileHistoryRenameFixture builds the shared rename history: old.txt is
// created and extended, then renamed to new.txt. It returns the hash of the
// rename commit, whose changed-file row opens the inspector.
func fileHistoryRenameFixture(t *testing.T, repo *gitRepoFixture) (first, rename string) {
	t.Helper()
	first = repo.CommitFile("old.txt", "l1\nl2\n", "create old")
	repo.CommitFile("old.txt", "l1\nl2\nl3\n", "extend old")
	repo.Git("mv", "old.txt", "new.txt")
	repo.Git("commit", "-m", "rename to new")
	rename = headOf(t, repo)
	return first, rename
}

// File History of a renamed file lists the commits from before the rename
// too, and choosing one of them diffs the file at the path it had then: the
// addition of the file's original lines, not an empty diff at the new name.
func TestFileHistoryRenameFixListsPreRenameCommits(t *testing.T) {
	repo := newGitRepo(t, "fhrf-follow")
	first, rename := fileHistoryRenameFixture(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, rename, "rename to new")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("new.txt"), "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || st.path != "new.txt" {
		t.Fatalf("inspector state open=%v path=%q, want open file history of new.txt", st.open, st.path)
	}
	var subjects []string
	for _, cm := range st.histCommits {
		subjects = append(subjects, cm.Subject)
	}
	wantSubjects := []string{"rename to new", "extend old", "create old"}
	if !slices.Equal(subjects, wantSubjects) {
		t.Fatalf("file history of the renamed file = %q, want the history following the rename %q", subjects, wantSubjects)
	}

	if err := h.ui.Click(fileCommitRowLabel(first, "create old")); err != nil {
		t.Fatalf("click create old file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "l1") {
		t.Fatalf("diff of the pre-rename commit insertions = %q, want the file's original lines including l1", ins)
	}
}

// A pure rename commit's diff reads as a rename: no line is added or
// removed, however unchanged the content stayed.
func TestFileHistoryRenameFixPureRenameShowsNoLineChanges(t *testing.T) {
	repo := newGitRepo(t, "fhrf-pure-rename")
	repo.CommitFile("old.txt", "l1\nl2\n", "create old")
	repo.Git("mv", "old.txt", "new.txt")
	repo.Git("commit", "-m", "rename to new")
	rename := headOf(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, rename, "rename to new")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("new.txt"), "File History…")
	h.drain()

	// The rename commit is the newest of the file's history, so its diff
	// loads at once.
	st := h.app.fileInspectorUI()
	if len(st.histCommits) == 0 || st.histCommits[0].Hash != rename {
		t.Fatalf("fixture: file history head = %+v, want the rename commit first", st.histCommits)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) != 0 {
		t.Fatalf("diff of the pure rename commit shows %q added lines, want none: a rename is not an addition", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("diff of the pure rename commit shows %q deleted lines, want none: a rename is not a deletion", del)
	}
}

// A rename that also edits the file shows the edit: only the changed line
// arrives as an insertion, not the lines the rename carried over unchanged.
func TestFileHistoryRenameFixRenameWithContentChange(t *testing.T) {
	repo := newGitRepo(t, "fhrf-rename-edit")
	repo.CommitFile("old.txt", "alpha\nbeta\ngamma\n", "create old")
	repo.Git("mv", "old.txt", "new.txt")
	repo.WriteFile("new.txt", "alpha\nbeta2\ngamma\n")
	repo.Git("add", "new.txt")
	repo.Git("commit", "-m", "rename and edit")
	rename := headOf(t, repo)

	h := newTestApp(t)
	openHistoryPage(t, h, repo.StoreRepo())
	clickCommitRow(t, h, rename, "rename and edit")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("new.txt"), "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if len(st.histCommits) == 0 || st.histCommits[0].Hash != rename {
		t.Fatalf("fixture: file history head = %+v, want the rename commit first", st.histCommits)
	}
	ins := diffAccessLines(h.ui, ui.RoleInsertion)
	if !slices.Contains(ins, "beta2") {
		t.Fatalf("rename-with-edit diff insertions = %q, want the edited line beta2", ins)
	}
	if slices.Contains(ins, "alpha") || slices.Contains(ins, "gamma") {
		t.Fatalf("rename-with-edit diff re-adds unchanged lines: insertions = %q, want only the edit", ins)
	}
	del := diffAccessLines(h.ui, ui.RoleDeletion)
	if !slices.Contains(del, "beta") {
		t.Fatalf("rename-with-edit diff deletions = %q, want the replaced line beta", del)
	}
	if slices.Contains(del, "alpha") || slices.Contains(del, "gamma") {
		t.Fatalf("rename-with-edit diff removes unchanged lines: deletions = %q, want only the edit", del)
	}
}

// Load More grows the walk across the rename: the commits of the old name
// fill the second page, and choosing one diffs the path the file had in it —
// the original lines of that commit, read from old.txt.
func TestFileHistoryRenameFixLoadMoreAcrossRename(t *testing.T) {
	repo := newGitRepo(t, "fhrf-loadmore")
	fastImportRenameHistory(t, repo, "imp", 60, 60)
	// fast-import updates refs without the index; reset it to HEAD, and an
	// unstaged modification makes the file visible in Local Changes.
	repo.Git("reset")
	repo.WriteFile("new.txt", "imp new 60\ndirty\n")

	h := openChangesHarness(t, repo)
	chooseFileMenuItem(t, h, "Unstaged new.txt", "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if len(st.histCommits) != 100 {
		t.Fatalf("first page = %d commits, want 100", len(st.histCommits))
	}

	if err := h.ui.Click("Load More File History"); err != nil {
		t.Fatalf("click Load More File History: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if len(st.histCommits) != 121 {
		t.Fatalf("commits after Load More = %d, want all 121 (60 old, the rename, 60 new)", len(st.histCommits))
	}

	// The list is virtualized: keyboard-end reveals the oldest commit, one
	// the second page reached back to before the rename.
	clickCommit := st.histCommits[0]
	if err := h.ui.Click(fileCommitRowLabel(clickCommit.Hash, clickCommit.Subject)); err != nil {
		t.Fatalf("click first file commit row: %v", err)
	}
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnd)
	h.ui.Frame()
	oldest := st.histCommits[len(st.histCommits)-1]
	if oldest.Subject != "imp old 1" {
		t.Fatalf("oldest commit = %q, want imp old 1 at the tail of the walk", oldest.Subject)
	}
	if err := h.ui.Click(fileCommitRowLabel(oldest.Hash, oldest.Subject)); err != nil {
		t.Fatalf("click oldest file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "imp old 1") {
		t.Fatalf("diff of the pre-rename root commit insertions = %q, want the original line imp old 1", ins)
	}
}

// Over a real loopback SSH connection, File History of the renamed file
// lists the pre-rename commits and diffs them at their old path, the
// commands running on the server.
func TestFileHistoryRenameFixLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	q := git.ShellQuote
	srv.RunShell(t, "set -eu; cd "+q(repo.Path)+`
printf 'l1\nl2\n' > old.txt
git add old.txt
git commit -q -m 'create old'
printf 'l1\nl2\nl3\n' > old.txt
git commit -q -am 'extend old'
git mv old.txt new.txt
git commit -q -m 'rename to new'
`)
	first := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-list", "--max-count=1", "--grep=create old", "HEAD"))
	rename := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t, repo)
	openSSHRepoInApp(t, h, repo)

	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()
	clickCommitRow(t, h, rename, "rename to new")
	h.drain()

	chooseFileMenuItem(t, h, fileRowLabel("new.txt"), "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || st.path != "new.txt" {
		t.Fatalf("inspector state open=%v path=%q over SSH", st.open, st.path)
	}
	var subjects []string
	for _, cm := range st.histCommits {
		subjects = append(subjects, cm.Subject)
	}
	wantSubjects := []string{"rename to new", "extend old", "create old"}
	if !slices.Equal(subjects, wantSubjects) {
		t.Fatalf("SSH file history of the renamed file = %q, want %q following the rename", subjects, wantSubjects)
	}

	if err := h.ui.Click(fileCommitRowLabel(first, "create old")); err != nil {
		t.Fatalf("click create old file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Contains(ins, "l1") {
		t.Fatalf("SSH diff of the pre-rename commit insertions = %q, want the original lines including l1", ins)
	}
}
