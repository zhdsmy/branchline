package git_test

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxConflictSymlink checks the main path of the symlink
// conflict resolution on the configured Linux targets (including Git 2.25
// and BusyBox Alpine): the conflicted path is a link whose target file
// carries conflict markers, Mark Resolved reads the link text over the wire
// and stages the link itself — mode 120000, the blob exactly the link text —
// never the file it points at.
func TestConfiguredLinuxConflictSymlink(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	dir := srv.InitRepo(t, "conflict-symlink")
	q := git.ShellQuote

	// f.txt is a regular file at the base and a symbolic link to a different
	// target on each side.
	script := `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
cd ` + q(dir) + `
printf 'base\n' > f.txt
git add -A
git commit -q -m base
git checkout -q -b side
rm f.txt
ln -s target-side.txt f.txt
git add -A
git commit -q -m side
git checkout -q main
rm f.txt
ln -s target-main.txt f.txt
git add -A
git commit -q -m main
if git merge --no-edit side > merge.out 2>&1; then
  echo "merge unexpectedly succeeded" >&2
  exit 1
fi
grep -q CONFLICT merge.out
`
	srv.RunShell(t, script)
	if out := srv.RunGit(t, dir, "ls-files", "-u"); !strings.Contains(out, "f.txt") {
		t.Fatalf("fixture: no unmerged entries for f.txt: %q", out)
	}

	// The user resolves by pointing the link at a file whose content is
	// nothing but conflict markers.
	script = `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
cd ` + q(dir) + `
printf '<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n' > marked.txt
rm f.txt
ln -s marked.txt f.txt
`
	srv.RunShell(t, script)

	r := srv.Repo(t, dir)
	st, err := r.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	stage, ok := st.ConflictStage("f.txt")
	if !ok {
		t.Fatalf("f.txt is not unmerged: %+v", st.Conflicts)
	}
	if stage.WorktreeMode != "120000" {
		t.Fatalf("fixture: worktree mode %q, want 120000", stage.WorktreeMode)
	}
	id, ok := st.ConflictIdentity("f.txt")
	if !ok {
		t.Fatalf("f.txt conflict identity missing: %+v", st.Conflicts)
	}

	// The inspection reads the link text, never the target file: its
	// conflict markers stay invisible.
	insp, err := r.InspectConflict("f.txt", 0)
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if insp.WorktreeText != "marked.txt" {
		t.Fatalf("worktree text %q, want the link text marked.txt", insp.WorktreeText)
	}
	if insp.HasMarkers {
		t.Fatal("the target file's conflict markers leaked into the link inspection")
	}

	if err := r.SafeMarkConflictResolved("f.txt", id); err != nil {
		t.Fatalf("mark resolved of the retargeted link: %v", err)
	}

	// The index records exactly one entry: stage 0, mode 120000, the blob
	// the link text itself.
	lines := strings.Split(srv.RunGit(t, dir, "ls-files", "-s", "--", "f.txt"), "\n")
	if len(lines) != 1 {
		t.Fatalf("index entries %q, want exactly one staged entry", lines)
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 3 || fields[0] != "120000" || fields[2] != "0" {
		t.Fatalf("index entry %q, want mode 120000 stage 0", lines[0])
	}
	if blob := srv.RunGit(t, dir, "cat-file", "-p", fields[1]); blob != "marked.txt" {
		t.Fatalf("staged blob %q, want the link text marked.txt", blob)
	}
	if out := srv.RunGit(t, dir, "ls-files", "-u"); strings.Contains(out, "f.txt") {
		t.Fatalf("f.txt still unmerged: %q", out)
	}
	target := strings.TrimRight(srv.RunShell(t, "readlink -n -- "+q(dir+"/f.txt")), "\r\n")
	if target != "marked.txt" {
		t.Fatalf("worktree link target %q, want marked.txt — the link itself changed", target)
	}
}
