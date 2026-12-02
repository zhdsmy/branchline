package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitRunTolerant runs git like gitRun but reports whether the command
// succeeded instead of failing the test, for commands whose non-zero exit
// is the point of the fixture, such as a merge stopping on conflicts.
func gitRunTolerant(t *testing.T, dir string, args ...string) bool {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	t.Logf("git %v: %s", args, out)
	return err == nil
}

// submoduleConflictFixtureAt builds a parent repository whose submodule at
// subPath is in a merge conflict: two branches moved the pin to divergent
// commits of the submodule, and merging them stops with stage 1/2/3 entries.
// git submodule status then prints the conflict as a U line carrying an
// all-zero hash. It returns the parent and the base, ours, and theirs pins.
func submoduleConflictFixtureAt(t *testing.T, subPath string) (parent string, divergent [3]string) {
	t.Helper()
	sub := initRepo(t)
	gitCommitFileAt(t, sub, "x.txt", "x\n", "sub base")
	base := strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))
	gitRun(t, sub, "checkout", "-q", "-b", "diverge-two")
	writeFile(t, sub, "x.txt", "x\ntwo\n")
	gitRun(t, sub, "commit", "-q", "-am", "sub two")
	two := strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))
	gitRun(t, sub, "checkout", "-q", "main")
	gitRun(t, sub, "checkout", "-q", "-b", "diverge-three")
	writeFile(t, sub, "y.txt", "y\n")
	gitRun(t, sub, "add", "y.txt")
	gitRun(t, sub, "commit", "-q", "-m", "sub three")
	three := strings.TrimSpace(gitOutput(t, sub, "rev-parse", "HEAD"))

	parent = initRepo(t)
	gitCommitFileAt(t, parent, "main.txt", "m\n", "main commit")
	gitRun(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub, subPath)
	gitRun(t, parent, "-C", subPath, "checkout", "-q", base)
	gitRun(t, parent, "add", "--", subPath)
	gitRun(t, parent, "commit", "-q", "-m", "pin base")

	gitRun(t, parent, "checkout", "-q", "-b", "pin-two")
	gitRun(t, parent, "-C", subPath, "checkout", "-q", two)
	gitRun(t, parent, "add", "--", subPath)
	gitRun(t, parent, "commit", "-q", "-m", "pin two")

	gitRun(t, parent, "checkout", "-q", "main")
	gitRun(t, parent, "checkout", "-q", "-b", "pin-three")
	gitRun(t, parent, "-C", subPath, "checkout", "-q", three)
	gitRun(t, parent, "add", "--", subPath)
	gitRun(t, parent, "commit", "-q", "-m", "pin three")

	if gitRunTolerant(t, parent, "merge", "-m", "merge pin two", "pin-two") {
		t.Fatal("the merge of two divergent submodule pins succeeded, want a conflict")
	}
	status := strings.TrimSpace(gitOutput(t, parent, "-c", "core.quotepath=false", "submodule", "status", "--", subPath))
	if !strings.HasPrefix(status, "U0000000000000000000000000000000000000000 "+subPath) {
		t.Fatalf("fixture broken: git submodule status = %q, want a U line with an all-zero hash for %q", status, subPath)
	}
	return parent, [3]string{base, three, two}
}

func submoduleConflictFixture(t *testing.T) (parent string, divergent [3]string) {
	t.Helper()
	return submoduleConflictFixtureAt(t, "sm")
}

// The working-tree side of a conflicted submodule pin is the commit the
// submodule itself has checked out: git submodule status prints the
// conflict as a U line whose hash column is all zeros, so the answer is
// read with one extra git -C <submodule> rev-parse resolving HEAD inside
// the submodule's own repository. A commit that is none of the three
// conflict stages proves the answer is the checkout, never a stage pin.
func TestSubmoduleConflictPinWorktreeSide(t *testing.T) {
	parent, stages := submoduleConflictFixture(t)

	// Commit on top of the checked-out submodule commit and check it out:
	// the conflicted parent never touches the submodule's own checkout.
	gitRun(t, parent, "-C", "sm", "checkout", "-q", "-b", "conflict-work")
	writeFile(t, filepath.Join(parent, "sm"), "z.txt", "z\n")
	gitRun(t, parent, "-C", "sm", "add", "z.txt")
	gitRun(t, parent, "-C", "sm", "commit", "-q", "-m", "sub conflict work")
	checkedOut := strings.TrimSpace(gitOutput(t, parent, "-C", "sm", "rev-parse", "HEAD"))
	for _, stage := range stages {
		if checkedOut == stage {
			t.Fatalf("fixture broken: the submodule checkout %s is one of the conflict stages", checkedOut)
		}
	}

	log := NewCommandLog()
	r := New(&LocalExecutor{Dir: parent}).WithCommandLog(log)
	_, remote, _, _, err := r.CompareSides("index", "", "sm")
	if err != nil {
		t.Fatalf("CompareSides of a conflicted submodule pin: %v", err)
	}
	if want := "Subproject commit " + checkedOut + "\n"; string(remote) != want {
		t.Errorf("worktree side of a conflicted submodule = %q, want the submodule's own checkout %q", remote, want)
	}

	// The U line costs exactly one extra command: the rev-parse resolving
	// HEAD inside the submodule. Nothing else may probe the submodule.
	records, dropped := log.Snapshot()
	if dropped != 0 {
		t.Fatalf("command log dropped %d records", dropped)
	}
	statusCalls, headCalls := 0, 0
	for _, rec := range records {
		args := strings.Join(rec.Args, " ")
		switch {
		case strings.HasPrefix(args, "submodule status"):
			statusCalls++
		case strings.Contains(args, "rev-parse") && strings.Contains(args, "--show-prefix"):
			headCalls++
		}
	}
	if statusCalls != 1 {
		t.Errorf("submodule status ran %d times, want exactly 1; records=%v", statusCalls, records)
	}
	if headCalls != 1 {
		t.Errorf("submodule HEAD rev-parse ran %d times, want exactly 1; records=%v", headCalls, records)
	}
}

// A conflicted submodule pin whose directory is gone cannot name a checked
// out commit: the comparison reports the read failure instead of inventing
// one, and never falls back to the parent's own HEAD.
func TestSubmoduleConflictPinMissingDirectoryErrors(t *testing.T) {
	parent, _ := submoduleConflictFixture(t)
	if err := os.RemoveAll(filepath.Join(parent, "sm")); err != nil {
		t.Fatalf("remove the submodule directory: %v", err)
	}

	r := New(&LocalExecutor{Dir: parent})
	local, remote, _, _, err := r.CompareSides("index", "", "sm")
	if err == nil {
		t.Fatalf("CompareSides of a conflicted submodule whose directory is gone succeeded with %q vs %q, want an error", local, remote)
	}
}

// A conflicted submodule whose directory exists but is empty resolves
// rev-parse inside the parent repository with a non-empty prefix: the
// comparison must reject it as not checked out rather than returning the
// parent's HEAD as the submodule pin.
func TestSubmoduleConflictPinEmptyDirectoryErrors(t *testing.T) {
	parent, _ := submoduleConflictFixture(t)
	smDir := filepath.Join(parent, "sm")
	if err := os.RemoveAll(smDir); err != nil {
		t.Fatalf("remove the submodule directory: %v", err)
	}
	if err := os.Mkdir(smDir, 0o755); err != nil {
		t.Fatalf("recreate empty submodule directory: %v", err)
	}

	r := New(&LocalExecutor{Dir: parent})
	local, remote, _, _, err := r.CompareSides("index", "", "sm")
	if err == nil {
		t.Fatalf("CompareSides of a conflicted submodule with an empty directory succeeded with %q vs %q, want an error", local, remote)
	}
	if !strings.Contains(err.Error(), "not checked out") {
		t.Errorf("error = %q, want it to report the submodule is not checked out", err)
	}
}

// A conflicted submodule whose path holds spaces and non-ASCII characters
// resolves its checked-out HEAD cleanly through CompareSides.
func TestSubmoduleConflictPinSpacedNonASCIIPath(t *testing.T) {
	subPath := "sub dir/模块"
	parent, stages := submoduleConflictFixtureAt(t, subPath)

	gitRun(t, parent, "-C", subPath, "checkout", "-q", "-b", "conflict-work")
	writeFile(t, filepath.Join(parent, filepath.FromSlash(subPath)), "z.txt", "z\n")
	gitRun(t, parent, "-C", subPath, "add", "z.txt")
	gitRun(t, parent, "-C", subPath, "commit", "-q", "-m", "sub conflict work")
	checkedOut := strings.TrimSpace(gitOutput(t, parent, "-C", subPath, "rev-parse", "HEAD"))
	for _, stage := range stages {
		if checkedOut == stage {
			t.Fatalf("fixture broken: the submodule checkout %s is one of the conflict stages", checkedOut)
		}
	}

	r := New(&LocalExecutor{Dir: parent})
	_, remote, _, _, err := r.CompareSides("index", "", subPath)
	if err != nil {
		t.Fatalf("CompareSides of spaced non-ASCII conflicted submodule: %v", err)
	}
	if want := "Subproject commit " + checkedOut + "\n"; string(remote) != want {
		t.Errorf("worktree side = %q, want %q", remote, want)
	}
}
