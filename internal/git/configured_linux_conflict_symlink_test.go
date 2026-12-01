package git_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// TestConfiguredLinuxConflictSymlink checks the main path of the symlink
// conflict resolution on the configured Linux targets (including Git 2.25
// and BusyBox Alpine): marker-carrying target files, dangling non-ASCII and
// spaced symlink paths/targets, and refusal when a link's own target string
// contains conflict markers.
func TestConfiguredLinuxConflictSymlink(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	dir := srv.InitRepo(t, "conflict-symlink")
	q := git.ShellQuote
	specialPath := "dir with space/café 'link'.txt"
	specialTarget := "missing '目标'.txt"

	// f.txt and specialPath are regular files at the base and symbolic links
	// to different targets on each side; badlink.txt tests marker-text refusal.
	script := `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
cd ` + q(dir) + `
mkdir -p 'dir with space'
printf 'base\n' > f.txt
printf 'base\n' > ` + q(specialPath) + `
printf 'base\n' > badlink.txt
git add -A
git commit -q -m base
git checkout -q -b side
rm f.txt ` + q(specialPath) + ` badlink.txt
ln -s target-side.txt f.txt
ln -s side-special.txt ` + q(specialPath) + `
ln -s bad-side.txt badlink.txt
git add -A
git commit -q -m side
git checkout -q main
rm f.txt ` + q(specialPath) + ` badlink.txt
ln -s target-main.txt f.txt
ln -s main-special.txt ` + q(specialPath) + `
ln -s bad-main.txt badlink.txt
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

	// Point f.txt at a file full of conflict markers, specialPath at a missing
	// non-ASCII/quoted target, and badlink.txt at text with a conflict marker.
	script = `set -eu
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C
cd ` + q(dir) + `
printf '<<<<<<< HEAD\nmain\n=======\nside\n>>>>>>> side\n' > marked.txt
rm f.txt ` + q(specialPath) + ` badlink.txt
ln -s marked.txt f.txt
ln -s ` + q(specialTarget) + ` ` + q(specialPath) + `
ln -s "$(printf '<<<<<<< HEAD\nrest')" badlink.txt
`
	srv.RunShell(t, script)

	r := srv.Repo(t, dir)
	st, err := r.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, tc := range []struct {
		path   string
		target string
	}{
		{"f.txt", "marked.txt"},
		{specialPath, specialTarget},
	} {
		stage, ok := st.ConflictStage(tc.path)
		if !ok {
			t.Fatalf("%s is not unmerged: %+v", tc.path, st.Conflicts)
		}
		if stage.WorktreeMode != "120000" {
			t.Fatalf("%s fixture: worktree mode %q, want 120000", tc.path, stage.WorktreeMode)
		}
		id, ok := st.ConflictIdentity(tc.path)
		if !ok {
			t.Fatalf("%s conflict identity missing: %+v", tc.path, st.Conflicts)
		}

		// The inspection reads the link text, never the target file: its
		// conflict markers or missing target stay invisible.
		insp, err := r.InspectConflict(tc.path, 0)
		if err != nil {
			t.Fatalf("%s inspect: %v", tc.path, err)
		}
		if insp.WorktreeText != tc.target {
			t.Fatalf("%s worktree text %q, want the link text %q", tc.path, insp.WorktreeText, tc.target)
		}
		if insp.HasMarkers {
			t.Fatalf("%s: unexpected markers in link inspection", tc.path)
		}

		if err := r.SafeMarkConflictResolved(tc.path, id); err != nil {
			t.Fatalf("%s mark resolved: %v", tc.path, err)
		}

		// The index records exactly one entry: stage 0, mode 120000, the blob
		// the link text itself.
		lines := strings.Split(srv.RunGit(t, dir, "ls-files", "-s", "--", tc.path), "\n")
		if len(lines) != 1 {
			t.Fatalf("%s index entries %q, want exactly one staged entry", tc.path, lines)
		}
		fields := strings.Fields(lines[0])
		if len(fields) < 3 || fields[0] != "120000" || fields[2] != "0" {
			t.Fatalf("%s index entry %q, want mode 120000 stage 0", tc.path, lines[0])
		}
		if blob := srv.RunGit(t, dir, "cat-file", "-p", fields[1]); blob != tc.target {
			t.Fatalf("%s staged blob %q, want the link text %q", tc.path, blob, tc.target)
		}
		if out := srv.RunGit(t, dir, "ls-files", "-u"); strings.Contains(out, tc.path) {
			t.Fatalf("%s still unmerged: %q", tc.path, out)
		}
		gotTarget := srv.RunShell(t, "readlink -n -- "+q(dir+"/"+tc.path))
		if gotTarget != tc.target {
			t.Fatalf("%s worktree link target %q, want %q — the link itself changed", tc.path, gotTarget, tc.target)
		}
	}

	// A symlink whose own target string carries conflict markers is refused.
	badID, ok := st.ConflictIdentity("badlink.txt")
	if !ok {
		t.Fatalf("badlink.txt conflict identity missing: %+v", st.Conflicts)
	}
	if err := r.SafeMarkConflictResolved("badlink.txt", badID); !errors.Is(err, git.ErrConflictMarkersRemain) {
		t.Fatalf("badlink.txt err = %v, want ErrConflictMarkersRemain", err)
	}
	if out := srv.RunGit(t, dir, "ls-files", "-u"); !strings.Contains(out, "badlink.txt") {
		t.Fatalf("refused badlink.txt was staged: %q", out)
	}
}
