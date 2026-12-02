package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// File History on a configured Linux SSH container (sshlab): for a file whose
// name holds a space and non-ASCII characters, the inspector opened through
// the real context menu of the commit detail's file row lists exactly the
// commits of the server's git log --follow for it — hash by hash in order —
// the commits before the rename carry the path the file had then, the rename
// commit's diff reads as a rename, and choosing a pre-rename commit diffs the
// file at its original path.
func TestConfiguredLinuxFileHistory(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	const oldPath = "docs/说明 one.txt"
	const newPath = "docs/说明 two.txt"

	// The file is created and extended under its old name, renamed to the
	// new one — the rename commit changing nothing else — and extended once
	// more there.
	srv.WriteFile(t, repo.Path, oldPath, []byte("l1\nl2\n"))
	srv.RunGit(t, repo.Path, "add", "--", oldPath)
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "create 说明 one")
	cCreate := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.WriteFile(t, repo.Path, oldPath, []byte("l1\nl2\nl3\n"))
	srv.RunGit(t, repo.Path, "add", "--", oldPath)
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "extend 说明 one")
	cExtendOld := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.RunGit(t, repo.Path, "mv", "--", oldPath, newPath)
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "rename 说明 one to two")
	rename := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	srv.WriteFile(t, repo.Path, newPath, []byte("l1\nl2\nl3\nl4\n"))
	srv.RunGit(t, repo.Path, "add", "--", newPath)
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "extend 说明 two")
	cExtendNew := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	constructedHashes := []string{cExtendNew, rename, cExtendOld, cCreate}

	// The oracle: the server's own git log --follow of the file at its
	// current name, hash and subject per line.
	wantOut := srv.RunGit(t, repo.Path, "log", "--follow", "--format=%H%x00%s", "HEAD", "--", newPath)
	var wantHashes, wantSubjects []string
	for _, line := range strings.Split(wantOut, "\n") {
		hash, subject, _ := strings.Cut(line, "\x00")
		wantHashes = append(wantHashes, hash)
		wantSubjects = append(wantSubjects, subject)
	}
	if !slices.Equal(wantHashes, constructedHashes) {
		t.Fatalf("fixture: server's git log --follow hashes = %q, want constructed %q", wantHashes, constructedHashes)
	}
	if len(wantSubjects) != 4 {
		t.Fatalf("fixture: server's git log --follow subjects = %q, want exactly the four of the file", wantSubjects)
	}
	if wantSubjects[1] != "rename 说明 one to two" || wantSubjects[3] != "create 说明 one" {
		t.Fatalf("fixture: server's git log --follow order = %q, want rename second and create last", wantSubjects)
	}

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	mustClick(t, h, "History")
	h.ui.Frame()
	clickCommitRow(t, h, rename, "rename 说明 one to two")
	h.drain()
	if h.app.historyView.detailErr != nil {
		t.Fatalf("rename commit detail load error: %v", h.app.historyView.detailErr)
	}
	if len(h.app.historyView.files) != 1 || h.app.historyView.files[0].Status != 'R' ||
		h.app.historyView.files[0].Path != newPath || h.app.historyView.files[0].OrigPath != oldPath {
		t.Fatalf("fixture: rename commit files = %+v, want exactly one R entry %q -> %q", h.app.historyView.files, oldPath, newPath)
	}

	chooseFileMenuItem(t, h, fileRowLabel(newPath), "File History…")
	h.drain()

	st := h.app.fileInspectorUI()
	if !st.open || st.path != newPath {
		t.Fatalf("SSH inspector state open=%v path=%q, want open file history of %q", st.open, st.path, newPath)
	}
	if len(st.histCommits) != len(wantHashes) {
		t.Fatalf("SSH file history commits = %d, server's git log --follow = %d", len(st.histCommits), len(wantHashes))
	}
	for i, cm := range st.histCommits {
		if cm.Hash != wantHashes[i] || cm.Subject != wantSubjects[i] {
			t.Fatalf("SSH file history commit %d = %s %q, want the server's %s %q", i, cm.Hash, cm.Subject, wantHashes[i], wantSubjects[i])
		}
	}
	for _, subject := range wantSubjects {
		if !h.ui.HasText(subject) {
			t.Fatalf("SSH file history missing subject %q; texts=%q", subject, h.ui.Texts())
		}
	}

	// The commits before the rename carry the path the file had then; the
	// rename commit itself is the only one naming the original path as its
	// rename source.
	for _, cm := range st.histCommits {
		switch cm.Subject {
		case "extend 说明 one", "create 说明 one":
			if cm.Path != oldPath {
				t.Fatalf("pre-rename commit %q carries path %q, want %q", cm.Subject, cm.Path, oldPath)
			}
			if cm.OrigPath != "" {
				t.Fatalf("pre-rename commit %q reads as a rename from %q, want none", cm.Subject, cm.OrigPath)
			}
		case "rename 说明 one to two":
			if cm.Path != newPath || cm.OrigPath != oldPath {
				t.Fatalf("rename commit carries %q (orig %q), want %q renamed from %q", cm.Path, cm.OrigPath, newPath, oldPath)
			}
		default:
			if cm.Path != newPath {
				t.Fatalf("post-rename commit %q carries path %q, want %q", cm.Subject, cm.Path, newPath)
			}
		}
	}

	// The rename commit's diff reads as a rename: no error, and no line added or removed.
	if err := h.ui.Click(fileCommitRowLabel(rename, "rename 说明 one to two")); err != nil {
		t.Fatalf("click rename file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.diff.err != nil {
		t.Fatalf("SSH diff of the pure rename failed: %v", st.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); len(ins) != 0 {
		t.Fatalf("SSH diff of the pure rename shows %q added lines, want none", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("SSH diff of the pure rename shows %q deleted lines, want none", del)
	}

	// Pre-rename modification diffed at its old path shows only the line it added.
	if err := h.ui.Click(fileCommitRowLabel(cExtendOld, "extend 说明 one")); err != nil {
		t.Fatalf("click extend 说明 one file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.diff.err != nil {
		t.Fatalf("SSH diff of pre-rename edit failed: %v", st.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Equal(ins, []string{"l3"}) {
		t.Fatalf("SSH diff of pre-rename edit insertions = %q, want [l3]", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("SSH diff of pre-rename edit deletions = %q, want none", del)
	}

	// The oldest commit diffed at its old path shows the file's original
	// lines; the newest one diffed at the new path shows the last addition.
	oldest := st.histCommits[len(st.histCommits)-1]
	if err := h.ui.Click(fileCommitRowLabel(oldest.Hash, "create 说明 one")); err != nil {
		t.Fatalf("click create 说明 one file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.diff.err != nil {
		t.Fatalf("SSH diff of pre-rename create failed: %v", st.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Equal(ins, []string{"l1", "l2"}) {
		t.Fatalf("SSH diff of the pre-rename commit insertions = %q, want [l1 l2]", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("SSH diff of the pre-rename commit deletions = %q, want none", del)
	}
	newest := st.histCommits[0]
	if err := h.ui.Click(fileCommitRowLabel(newest.Hash, "extend 说明 two")); err != nil {
		t.Fatalf("click extend 说明 two file commit row: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.drain()
	if st.diff.err != nil {
		t.Fatalf("SSH diff of newest commit failed: %v", st.diff.err)
	}
	if ins := diffAccessLines(h.ui, ui.RoleInsertion); !slices.Equal(ins, []string{"l4"}) {
		t.Fatalf("SSH diff of the newest commit insertions = %q, want [l4]", ins)
	}
	if del := diffAccessLines(h.ui, ui.RoleDeletion); len(del) != 0 {
		t.Fatalf("SSH diff of the newest commit deletions = %q, want none", del)
	}
	if row, ok := h.ui.AccessByRole(ui.RoleListItem, fileCommitRowLabel(newest.Hash, "extend 说明 two")); !ok || !row.Selected {
		t.Fatalf("SSH selected file commit row access = %+v (found=%v), want Selected=true", row, ok)
	}
}
