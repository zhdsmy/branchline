package git

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// revOf resolves rev in dir with the real git executable.
func revOf(t *testing.T, dir, rev string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", rev).CombinedOutput()
	if err != nil {
		t.Fatalf("rev-parse %s: %v\n%s", rev, err, out)
	}
	return strings.TrimSpace(string(out))
}

func revMissing(t *testing.T, dir, rev string) bool {
	t.Helper()
	err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", rev).Run()
	return err != nil
}

// flowFixtureRepo builds main with one commit and develop at the same commit.
func flowFixtureRepo(t *testing.T) string {
	t.Helper()
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "one\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-q", "-m", "base")
	gitRun(t, dir, "branch", "develop")
	return dir
}

// FlowConfig reads every git-flow key in a single git invocation: one
// --get-regexp command instead of one --get per key.
func TestFlowConfigOneCommand(t *testing.T) {
	dir := flowFixtureRepo(t)
	gitRun(t, dir, "config", "gitflow.branch.master", "main")
	gitRun(t, dir, "config", "gitflow.branch.develop", "develop")
	gitRun(t, dir, "config", "gitflow.prefix.feature", "feature/")
	gitRun(t, dir, "config", "gitflow.prefix.release", "release/")
	gitRun(t, dir, "config", "gitflow.prefix.hotfix", "hotfix/")
	gitRun(t, dir, "config", "gitflow.prefix.versiontag", "v")
	r := New(&LocalExecutor{Dir: dir})
	log := NewCommandLog()
	logged := r.WithCommandLog(log)
	got, err := logged.FlowConfig()
	if err != nil {
		t.Fatalf("FlowConfig: %v", err)
	}
	want := FlowConfig{Main: "main", Develop: "develop", Feature: "feature/", Release: "release/", Hotfix: "hotfix/", Tag: "v"}
	if got != want {
		t.Fatalf("FlowConfig = %+v, want %+v", got, want)
	}
	configReads := 0
	records, _ := log.Snapshot()
	for _, rec := range records {
		if len(rec.Args) > 0 && rec.Args[0] == "config" {
			configReads++
		}
	}
	if configReads != 1 {
		t.Fatalf("FlowConfig ran %d git config commands, want exactly 1", configReads)
	}
}

// An explicitly empty value is read as the empty string, not mistaken for a
// missing key or for the entries after it: git-flow installations that set
// the version tag prefix to the empty string must not corrupt the parse.
func TestFlowConfigEmptyValues(t *testing.T) {
	dir := flowFixtureRepo(t)
	// Ordered so an empty entry sits ahead of the others in the output: a
	// parser dropping the empty line's newline alignment would misread the
	// keys behind it.
	gitRun(t, dir, "config", "gitflow.branch.master", "main")
	gitRun(t, dir, "config", "gitflow.prefix.versiontag", "")
	gitRun(t, dir, "config", "gitflow.branch.develop", "develop")
	gitRun(t, dir, "config", "gitflow.prefix.feature", "feat/")
	gitRun(t, dir, "config", "gitflow.prefix.release", "")
	gitRun(t, dir, "config", "gitflow.prefix.hotfix", "hot/")
	r := New(&LocalExecutor{Dir: dir})
	got, err := r.FlowConfig()
	if err != nil {
		t.Fatalf("FlowConfig: %v", err)
	}
	want := FlowConfig{Main: "main", Develop: "develop", Feature: "feat/", Release: "", Hotfix: "hot/", Tag: ""}
	if got != want {
		t.Fatalf("FlowConfig = %+v, want %+v", got, want)
	}
}

// A repository without any git-flow key reads as the zero configuration and
// no error: git exits 1 when --get-regexp matches nothing, which is the
// empty answer, not a failure.
func TestFlowConfigNoKeys(t *testing.T) {
	dir := flowFixtureRepo(t)
	r := New(&LocalExecutor{Dir: dir})
	got, err := r.FlowConfig()
	if err != nil {
		t.Fatalf("FlowConfig without keys errored: %v", err)
	}
	if got != (FlowConfig{}) {
		t.Fatalf("FlowConfig without keys = %+v, want the zero configuration", got)
	}
}

// FlowStart creates a feature branch from develop and checks it out, and the
// full name is the configured prefix ahead of the typed name.
func TestFlowStartFeatureFromDevelop(t *testing.T) {
	dir := flowFixtureRepo(t)
	gitRun(t, dir, "checkout", "-q", "develop")
	writeFile(t, dir, "dev.txt", "dev\n")
	gitRun(t, dir, "add", "dev.txt")
	gitRun(t, dir, "commit", "-q", "-m", "develop work")
	devTip := revOf(t, dir, "develop")
	if devTip == revOf(t, dir, "main") {
		t.Fatal("fixture: develop carries no commit of its own")
	}
	r := New(&LocalExecutor{Dir: dir})
	branch, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Feature: "feature/"}, "feature", "pay")
	if err != nil {
		t.Fatalf("FlowStart feature: %v", err)
	}
	if branch != "feature/pay" {
		t.Fatalf("FlowStart branch = %q, want feature/pay", branch)
	}
	if got := revOf(t, dir, "refs/heads/feature/pay"); got != devTip {
		t.Fatalf("feature/pay points at %q, want the develop tip %q", got, devTip)
	}
	if got := revOf(t, dir, "HEAD"); got != devTip {
		t.Fatalf("HEAD after start = %q, want the new branch checked out", got)
	}
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--short", "HEAD").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "feature/pay" {
		t.Fatalf("current branch = %q %v, want feature/pay", out, err)
	}
}

// FlowStart creates a release from develop the same way a feature is.
func TestFlowStartReleaseFromDevelop(t *testing.T) {
	dir := flowFixtureRepo(t)
	gitRun(t, dir, "checkout", "-q", "develop")
	writeFile(t, dir, "dev.txt", "dev\n")
	gitRun(t, dir, "add", "dev.txt")
	gitRun(t, dir, "commit", "-q", "-m", "develop work")
	gitRun(t, dir, "checkout", "-q", "main")
	devTip := revOf(t, dir, "develop")
	r := New(&LocalExecutor{Dir: dir})
	branch, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Release: "release/"}, "release", "1.2.0")
	if err != nil {
		t.Fatalf("FlowStart release: %v", err)
	}
	if branch != "release/1.2.0" {
		t.Fatalf("FlowStart branch = %q, want release/1.2.0", branch)
	}
	if got := revOf(t, dir, "refs/heads/release/1.2.0"); got != devTip {
		t.Fatalf("release/1.2.0 points at %q, want the develop tip %q", got, devTip)
	}
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--short", "HEAD").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "release/1.2.0" {
		t.Fatalf("current branch = %q %v, want release/1.2.0", out, err)
	}
}

// A hotfix starts from the production branch, never from develop: develop
// carrying commits main does not have must not leak into the hotfix.
func TestFlowStartHotfixFromMain(t *testing.T) {
	dir := flowFixtureRepo(t)
	gitRun(t, dir, "checkout", "-q", "develop")
	writeFile(t, dir, "dev.txt", "dev\n")
	gitRun(t, dir, "add", "dev.txt")
	gitRun(t, dir, "commit", "-q", "-m", "develop work")
	gitRun(t, dir, "checkout", "-q", "main")
	mainTip := revOf(t, dir, "main")
	r := New(&LocalExecutor{Dir: dir})
	branch, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Hotfix: "hotfix/"}, "hotfix", "crash")
	if err != nil {
		t.Fatalf("FlowStart hotfix: %v", err)
	}
	if branch != "hotfix/crash" {
		t.Fatalf("FlowStart branch = %q, want hotfix/crash", branch)
	}
	if got := revOf(t, dir, "refs/heads/hotfix/crash"); got != mainTip {
		t.Fatalf("hotfix/crash points at %q, want the main tip %q", got, mainTip)
	}
	if _, err := os.Stat(dir + "/dev.txt"); err == nil {
		t.Fatal("develop-only file leaked into the hotfix checkout")
	}
}

// FlowStart refuses a name already taken: git reports the collision and
// neither the branch nor HEAD moves.
func TestFlowStartNameTaken(t *testing.T) {
	dir := flowFixtureRepo(t)
	gitRun(t, dir, "branch", "feature/pay", "develop")
	headBefore := revOf(t, dir, "HEAD")
	r := New(&LocalExecutor{Dir: dir})
	_, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Feature: "feature/"}, "feature", "pay")
	if err == nil {
		t.Fatal("FlowStart over an existing branch succeeded")
	}
	if got := revOf(t, dir, "HEAD"); got != headBefore {
		t.Fatalf("HEAD moved to %q despite the refused start", got)
	}
}

// Local changes the checkout would have to overwrite stop the start: git
// refuses, the typed error surfaces verbatim, and no branch is left behind.
func TestFlowStartLocalChangesBlock(t *testing.T) {
	dir := flowFixtureRepo(t)
	writeFile(t, dir, "conflict.txt", "main version\n")
	gitRun(t, dir, "add", "conflict.txt")
	gitRun(t, dir, "commit", "-q", "-m", "main version")
	gitRun(t, dir, "checkout", "-q", "develop")
	writeFile(t, dir, "conflict.txt", "develop version\n")
	gitRun(t, dir, "add", "conflict.txt")
	gitRun(t, dir, "commit", "-q", "-m", "develop version")
	gitRun(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "conflict.txt", "uncommitted edits\n")
	headBefore := revOf(t, dir, "HEAD")
	r := New(&LocalExecutor{Dir: dir})
	_, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Feature: "feature/"}, "feature", "pay")
	if err == nil {
		t.Fatal("FlowStart over blocking local changes succeeded")
	}
	if !strings.Contains(err.Error(), "conflict.txt") {
		t.Fatalf("FlowStart error = %q, want git's refusal naming the file", err)
	}
	if !revMissing(t, dir, "refs/heads/feature/pay") {
		t.Fatal("feature/pay was created despite the refused checkout")
	}
	if got := revOf(t, dir, "HEAD"); got != headBefore {
		t.Fatalf("HEAD moved to %q despite the refused start", got)
	}
	data, err := os.ReadFile(dir + "/conflict.txt")
	if err != nil || string(data) != "uncommitted edits\n" {
		t.Fatalf("uncommitted content = %q %v, want preserved", data, err)
	}
}

// A release merge that hits a conflict stops the finish where it stopped:
// the error names the stopped step and lists the steps that never ran, in
// order — the tag is not created, develop is never merged into, and the
// release branch survives.
func TestFlowFinishStoppedErrorListsRemainingSteps(t *testing.T) {
	dir := flowFixtureRepo(t)
	writeFile(t, dir, "conflict.txt", "main version\n")
	gitRun(t, dir, "add", "conflict.txt")
	gitRun(t, dir, "commit", "-q", "-m", "main version")
	gitRun(t, dir, "checkout", "-q", "-b", "release/1.2.0", "develop")
	writeFile(t, dir, "conflict.txt", "release version\n")
	gitRun(t, dir, "add", "conflict.txt")
	gitRun(t, dir, "commit", "-q", "-m", "release version")
	gitRun(t, dir, "checkout", "-q", "main")
	r := New(&LocalExecutor{Dir: dir})
	err := r.FlowFinish(FlowFinishOptions{
		Kind: "release", Branch: "release/1.2.0", Main: "main", Develop: "develop",
		Tag: "v1.2.0", Delete: true, BackMerge: true,
	})
	var stopped *FlowStoppedError
	if !errors.As(err, &stopped) {
		t.Fatalf("FlowFinish conflict error = %v (%T), want a FlowStoppedError", err, err)
	}
	if stopped.Stopped != "merge release/1.2.0 into main" {
		t.Fatalf("stopped step = %q, want the merge into main", stopped.Stopped)
	}
	want := []string{"create tag v1.2.0", "merge main into develop", "delete release/1.2.0"}
	if len(stopped.Remaining) != len(want) {
		t.Fatalf("remaining = %q, want %q", stopped.Remaining, want)
	}
	for i := range want {
		if stopped.Remaining[i] != want[i] {
			t.Fatalf("remaining = %q, want %q", stopped.Remaining, want)
		}
	}
	if !revMissing(t, dir, "refs/tags/v1.2.0") {
		t.Fatal("the tag was created despite the stopped merge")
	}
	if revMissing(t, dir, "refs/heads/release/1.2.0") {
		t.Fatal("the release branch was deleted despite the stopped merge")
	}
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "MERGE_HEAD").CombinedOutput()
	if err != nil {
		t.Fatalf("no merge in progress after the conflict stop: %v\n%s", err, out)
	}
	// develop never moved: the back-merge never ran.
	gitRun(t, dir, "merge", "--abort")
	if exec.Command("git", "-C", dir, "merge-base", "--is-ancestor", "main", "develop").Run() == nil {
		t.Fatal("main is an ancestor of develop: the back-merge ran despite the stop")
	}
}

// A feature finish stopped by a rebase conflict leaves the merge into
// develop and the branch deletion undone, and the error says so.
func TestFlowFinishRebaseStopListsRemaining(t *testing.T) {
	dir := flowFixtureRepo(t)
	gitRun(t, dir, "checkout", "-q", "develop")
	writeFile(t, dir, "conflict.txt", "develop version\n")
	gitRun(t, dir, "add", "conflict.txt")
	gitRun(t, dir, "commit", "-q", "-m", "develop version")
	gitRun(t, dir, "checkout", "-q", "-b", "feature/pay", "main")
	writeFile(t, dir, "conflict.txt", "feature version\n")
	gitRun(t, dir, "add", "conflict.txt")
	gitRun(t, dir, "commit", "-q", "-m", "feature version")
	gitRun(t, dir, "checkout", "-q", "main")
	r := New(&LocalExecutor{Dir: dir})
	err := r.FlowFinish(FlowFinishOptions{
		Kind: "feature", Branch: "feature/pay", Develop: "develop", Rebase: true, Delete: true,
	})
	var stopped *FlowStoppedError
	if !errors.As(err, &stopped) {
		t.Fatalf("FlowFinish rebase conflict error = %v (%T), want a FlowStoppedError", err, err)
	}
	if stopped.Stopped != "rebase feature/pay onto develop" {
		t.Fatalf("stopped step = %q, want the rebase", stopped.Stopped)
	}
	want := []string{"merge feature/pay into develop", "delete feature/pay"}
	if len(stopped.Remaining) != len(want) {
		t.Fatalf("remaining = %q, want %q", stopped.Remaining, want)
	}
	for i := range want {
		if stopped.Remaining[i] != want[i] {
			t.Fatalf("remaining = %q, want %q", stopped.Remaining, want)
		}
	}
	if revMissing(t, dir, "refs/heads/feature/pay") {
		t.Fatal("the feature branch was deleted despite the stopped rebase")
	}
}

// The step list of the finish dialog and the stopped error share one source:
// a feature finish without extras lists exactly merge and delete.
func TestFlowFinishStepsShape(t *testing.T) {
	steps := FlowFinishSteps(FlowFinishOptions{Kind: "feature", Branch: "feature/pay", Develop: "develop", Delete: true})
	want := []string{"merge feature/pay into develop", "delete feature/pay"}
	if len(steps) != len(want) || steps[0] != want[0] || steps[1] != want[1] {
		t.Fatalf("feature steps = %q, want %q", steps, want)
	}
	steps = FlowFinishSteps(FlowFinishOptions{Kind: "feature", Branch: "feature/pay", Develop: "develop", Rebase: true})
	want = []string{"rebase feature/pay onto develop", "merge feature/pay into develop"}
	if len(steps) != len(want) || steps[0] != want[0] || steps[1] != want[1] {
		t.Fatalf("rebase feature steps = %q, want %q", steps, want)
	}
	steps = FlowFinishSteps(FlowFinishOptions{Kind: "hotfix", Branch: "hotfix/1", Main: "main", Develop: "develop", Tag: "v1", BackMerge: true, Delete: true})
	want = []string{"merge hotfix/1 into main", "create tag v1", "merge main into develop", "delete hotfix/1"}
	if len(steps) != len(want) {
		t.Fatalf("hotfix steps = %q, want %q", steps, want)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Fatalf("hotfix steps = %q, want %q", steps, want)
		}
	}
	// No tag and no back-merge: exactly merge and delete.
	steps = FlowFinishSteps(FlowFinishOptions{Kind: "release", Branch: "release/2", Main: "main", Delete: true})
	want = []string{"merge release/2 into main", "delete release/2"}
	if len(steps) != len(want) || steps[0] != want[0] || steps[1] != want[1] {
		t.Fatalf("bare release steps = %q, want %q", steps, want)
	}
}

// A real git config failure (exit code other than 1, such as corrupt config)
// returns an error instead of masquerading as an uninitialized repository.
func TestFlowConfigCorruptReturnsError(t *testing.T) {
	dir := flowFixtureRepo(t)
	cfgPath := filepath.Join(dir, ".git", "config")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, append(raw, []byte("\n[gitflow \"broken\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	r := New(&LocalExecutor{Dir: dir})
	if _, err := r.FlowConfig(); err == nil {
		t.Fatal("FlowConfig on a corrupt git config returned nil error")
	}
}

// FlowConfig and FlowStart handle unborn repositories, detached HEADs, and
// repository paths carrying spaces and non-ASCII characters.
func TestFlowConfigAndStartBoundaries(t *testing.T) {
	t.Run("empty-unborn-repo", func(t *testing.T) {
		dir := initRepo(t)
		r := New(&LocalExecutor{Dir: dir})
		got, err := r.FlowConfig()
		if err != nil {
			t.Fatalf("FlowConfig on unborn repo: %v", err)
		}
		if got != (FlowConfig{}) {
			t.Fatalf("FlowConfig on unborn repo = %+v, want zero", got)
		}
		if _, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Feature: "feature/"}, "feature", "x"); err == nil {
			t.Fatal("FlowStart on unborn repo succeeded")
		}
	})

	t.Run("detached-head", func(t *testing.T) {
		dir := flowFixtureRepo(t)
		gitRun(t, dir, "checkout", "-q", "develop")
		writeFile(t, dir, "dev.txt", "dev\n")
		gitRun(t, dir, "add", "dev.txt")
		gitRun(t, dir, "commit", "-q", "-m", "develop work")
		devTip := revOf(t, dir, "develop")
		mainTip := revOf(t, dir, "main")
		gitRun(t, dir, "checkout", "-q", "--detach", mainTip)

		r := New(&LocalExecutor{Dir: dir})
		branch, err := r.FlowStart(FlowConfig{Main: "main", Develop: "develop", Feature: "feature/"}, "feature", "from-detached")
		if err != nil {
			t.Fatalf("FlowStart from detached HEAD: %v", err)
		}
		if branch != "feature/from-detached" {
			t.Fatalf("branch = %q, want feature/from-detached", branch)
		}
		if got := revOf(t, dir, "refs/heads/feature/from-detached"); got != devTip {
			t.Fatalf("feature/from-detached = %q, want develop tip %q", got, devTip)
		}
	})

	t.Run("space-and-non-ascii-path", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "repo 空格 日本語")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "init", "-b", "main")
		gitRun(t, dir, "config", "user.name", "Test")
		gitRun(t, dir, "config", "user.email", "test@example.com")
		writeFile(t, dir, "a.txt", "one\n")
		gitRun(t, dir, "add", "a.txt")
		gitRun(t, dir, "commit", "-q", "-m", "base")
		gitRun(t, dir, "branch", "develop")

		r := New(&LocalExecutor{Dir: dir})
		if err := r.FlowInit(FlowConfig{Main: "main", Develop: "develop", Feature: "feature/", Release: "release/", Hotfix: "hotfix/", Tag: "v"}); err != nil {
			t.Fatalf("FlowInit in non-ASCII path: %v", err)
		}
		got, err := r.FlowConfig()
		if err != nil {
			t.Fatalf("FlowConfig in non-ASCII path: %v", err)
		}
		if got.Main != "main" || got.Develop != "develop" || got.Tag != "v" {
			t.Fatalf("FlowConfig = %+v, want initialized", got)
		}
		if _, err := r.FlowStart(got, "feature", "unicode-path"); err != nil {
			t.Fatalf("FlowStart in non-ASCII path: %v", err)
		}
		if revMissing(t, dir, "refs/heads/feature/unicode-path") {
			t.Fatal("feature/unicode-path missing after FlowStart")
		}
	})
}
