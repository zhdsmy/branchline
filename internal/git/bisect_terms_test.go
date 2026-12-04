package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A bisection started without custom terms reads good and bad as its terms,
// and one started with --term-old/--term-new reads exactly those words, in
// the roles git bisect terms assigns them: the old term is the good one, the
// new term the bad one. The refs of a custom-terms bisection live under the
// custom words, so the progress read must resolve them through the terms
// too: after marking, the boundaries and the searching phase still read.
func TestBisectProgressTermsDefaultAndCustom(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "base\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-qm", "base")
	for i := 0; i < 5; i++ {
		writeFile(t, dir, "a.txt", strings.Repeat("x", i+1)+"\n")
		gitRun(t, dir, "commit", "-qam", "revision")
	}
	r := New(&LocalExecutor{Dir: dir})

	if _, err := r.Bisect("start"); err != nil {
		t.Fatal(err)
	}
	progress, ok, err := r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("default terms progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.GoodTerm != "good" || progress.BadTerm != "bad" {
		t.Fatalf("default terms = %q/%q, want good/bad", progress.GoodTerm, progress.BadTerm)
	}
	if _, err := r.Bisect("reset"); err != nil {
		t.Fatal(err)
	}

	gitRun(t, dir, "bisect", "start", "--term-old=fast", "--term-new=slow")
	progress, ok, err = r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("custom terms progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.GoodTerm != "fast" || progress.BadTerm != "slow" {
		t.Fatalf("custom terms = %q/%q, want fast/slow", progress.GoodTerm, progress.BadTerm)
	}

	// Marking through the custom words must still resolve the boundary refs:
	// the bad boundary lives at refs/bisect/slow, the good ones under
	// refs/bisect/fast-*, and a boundary pair moves the phase to searching.
	gitRun(t, dir, "bisect", "slow", "HEAD")
	progress, ok, err = r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("marked bad progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.Phase != BisectWaiting {
		t.Fatalf("phase after one boundary = %q, want waiting", progress.Phase)
	}
	if !progress.HasBad || progress.HasGood {
		t.Fatalf("boundaries after slow mark: HasBad=%v HasGood=%v, want true/false", progress.HasBad, progress.HasGood)
	}
	if !progress.HeadIsBad {
		t.Fatal("HeadIsBad false with HEAD on the bad boundary")
	}
	gitRun(t, dir, "bisect", "fast", "HEAD~4")
	progress, ok, err = r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("bounded progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.Phase != BisectSearching {
		t.Fatalf("phase with both boundaries = %q, want searching", progress.Phase)
	}
	if !progress.HasBad || !progress.HasGood {
		t.Fatalf("boundaries after fast mark: HasBad=%v HasGood=%v, want true/true", progress.HasBad, progress.HasGood)
	}
	if progress.HeadIsBad {
		t.Fatal("HeadIsBad true after the search checked out a middle commit")
	}
	gitRun(t, dir, "bisect", "reset")
}

// The boundary booleans of a fresh bisect with neither mark read false, and
// a good-only bisect reports its one boundary without implying the other.
func TestBisectProgressBoundaryBooleans(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "base\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-qm", "base")
	writeFile(t, dir, "a.txt", "tip\n")
	gitRun(t, dir, "commit", "-qam", "tip")
	r := New(&LocalExecutor{Dir: dir})

	if _, err := r.Bisect("start"); err != nil {
		t.Fatal(err)
	}
	progress, ok, err := r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("fresh progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.HasBad || progress.HasGood {
		t.Fatalf("fresh bisect boundaries HasBad=%v HasGood=%v, want false/false", progress.HasBad, progress.HasGood)
	}
	if _, err := r.Bisect("good", "HEAD~1"); err != nil {
		t.Fatal(err)
	}
	progress, ok, err = r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("good-only progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.HasBad || !progress.HasGood {
		t.Fatalf("good-only boundaries HasBad=%v HasGood=%v, want false/true", progress.HasBad, progress.HasGood)
	}
	if _, err := r.Bisect("reset"); err != nil {
		t.Fatal(err)
	}
}

// ParseBisectResultHash reads the hash and subject out of the log's first
// bad commit line, with default or custom terms. A line without a hash, and
// the no-result lines of an ambiguous bisection, yield nothing rather than a
// partial parse.
func TestParseBisectResultHash(t *testing.T) {
	const hash = "4fff0066484f6ac99bbf359ba371ab9ce240969a"
	cases := []struct {
		result  string
		hash    string
		subject string
	}{
		{"first bad commit: [" + hash + "] commit 5", hash, "commit 5"},
		{"first slow commit: [" + hash + "] revision 3", hash, "revision 3"},
		{"first bad commit: [" + hash + "]", hash, ""},
		{"first bad commit: [" + hash + "] subject with spaces and : colons", hash, "subject with spaces and : colons"},
		{"only skipped commits left to test", "", ""},
		{"There is no single first bad commit", "", ""},
		{"", "", ""},
		{"first bad commit: not-a-bracket", "", ""},
		{"first  commit: [" + hash + "] empty term", "", ""},
		{"first two words commit: [" + hash + "] invalid term", "", ""},
		{"first bad commit: [] empty hash", "", ""},
	}
	for _, tc := range cases {
		hashGot, subjectGot := ParseBisectResultHash(tc.result)
		if hashGot != tc.hash || subjectGot != tc.subject {
			t.Fatalf("ParseBisectResultHash(%q) = %q, %q, want %q, %q", tc.result, hashGot, subjectGot, tc.hash, tc.subject)
		}
	}
}

// Custom-term bisections read their completion and ambiguous outcomes the
// same way default-term ones do: finishing names the first custom-bad commit
// and ParseBisectResultHash extracts it, while skipping every revision ends
// ambiguous without Repo.Bisect treating git's exit code as a failure.
func TestBisectProgressCustomTermsCompletionAndAmbiguous(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "仓库 with space")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "user.name", "Test")
	gitRun(t, dir, "config", "user.email", "test@example.com")
	var hashes []string
	for i := 1; i <= 5; i++ {
		writeFile(t, dir, "a.txt", strings.Repeat("x", i)+"\n")
		gitRun(t, dir, "add", "a.txt")
		gitRun(t, dir, "commit", "-qm", "rev "+string(rune('0'+i)))
		hashes = append(hashes, gitOut(t, dir, "rev-parse", "HEAD"))
	}
	firstSlow := hashes[2] // rev 3
	r := New(&LocalExecutor{Dir: dir})

	if _, err := r.Bisect("start", "--term-old=fast", "--term-new=slow"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Bisect("slow", hashes[4]); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Bisect("fast", hashes[0]); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		p, ok, err := r.BisectProgress()
		if err != nil || !ok {
			t.Fatalf("step %d progress %+v ok %v err %v", i, p, ok, err)
		}
		if p.Phase == BisectCompleted {
			break
		}
		term := "slow"
		if p.FullHead == hashes[0] || p.FullHead == hashes[1] {
			term = "fast"
		}
		if _, err := r.Bisect(term); err != nil {
			t.Fatalf("step %d bisect %s: %v", i, term, err)
		}
	}
	progress, ok, err := r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("completed progress %+v ok %v err %v", progress, ok, err)
	}
	if progress.Phase != BisectCompleted {
		t.Fatalf("custom-term completed phase = %q, want completed (result=%q)", progress.Phase, progress.Result)
	}
	gotHash, gotSubj := ParseBisectResultHash(progress.Result)
	if gotHash != firstSlow || gotSubj != "rev 3" {
		t.Fatalf("ParseBisectResultHash(%q) = %q, %q, want %q, %q", progress.Result, gotHash, gotSubj, firstSlow, "rev 3")
	}
	if _, err := r.Bisect("reset"); err != nil {
		t.Fatal(err)
	}

	// Skipping all remaining commits in a custom-term bisect ends ambiguous
	// and Repo.Bisect returns nil error despite git's exit code 2.
	if _, err := r.Bisect("start", "--term-old=fast", "--term-new=slow"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Bisect("slow", hashes[4]); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Bisect("fast", hashes[0]); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		p, ok, err := r.BisectProgress()
		if err != nil || !ok {
			t.Fatalf("skip step %d progress %+v ok %v err %v", i, p, ok, err)
		}
		if p.Phase == BisectAmbiguous {
			break
		}
		if _, err := r.Bisect("skip"); err != nil {
			t.Fatalf("skip step %d custom-term bisect skip failed: %v", i, err)
		}
	}
	progress, ok, err = r.BisectProgress()
	if err != nil || !ok || progress.Phase != BisectAmbiguous {
		t.Fatalf("custom-term ambiguous progress %+v ok %v err %v", progress, ok, err)
	}
	if _, err := r.Bisect("reset"); err != nil {
		t.Fatal(err)
	}
}

// BisectProgress handles repository edge states cleanly: an empty repository
// with an unborn HEAD and a repository in a merge conflict both report no
// active bisect, while a bisect started from a detached HEAD reports the
// detached start point and default terms.
func TestBisectProgressEdgeStates(t *testing.T) {
	// Empty repository (unborn HEAD).
	emptyDir := initRepo(t)
	emptyRepo := New(&LocalExecutor{Dir: emptyDir})
	if p, ok, err := emptyRepo.BisectProgress(); err != nil || ok {
		t.Fatalf("unborn HEAD BisectProgress = %+v ok=%v err=%v, want ok=false err=nil", p, ok, err)
	}

	// Detached HEAD start.
	dir := initRepo(t)
	writeFile(t, dir, "a.txt", "base\n")
	gitRun(t, dir, "add", "a.txt")
	gitRun(t, dir, "commit", "-qm", "base")
	baseHash := gitOut(t, dir, "rev-parse", "HEAD")
	writeFile(t, dir, "a.txt", "tip\n")
	gitRun(t, dir, "commit", "-qam", "tip")
	tipHash := gitOut(t, dir, "rev-parse", "HEAD")
	gitRun(t, dir, "checkout", "-q", "--detach", tipHash)
	r := New(&LocalExecutor{Dir: dir})
	if _, err := r.Bisect("start"); err != nil {
		t.Fatal(err)
	}
	progress, ok, err := r.BisectProgress()
	if err != nil || !ok {
		t.Fatalf("detached bisect progress %+v ok=%v err=%v", progress, ok, err)
	}
	if progress.GoodTerm != "good" || progress.BadTerm != "bad" || progress.HasGood || progress.HasBad {
		t.Fatalf("detached bisect progress = %+v", progress)
	}
	if progress.Started == "" || !strings.HasPrefix(tipHash, progress.Started) {
		t.Fatalf("detached bisect Started = %q, want prefix of %q", progress.Started, tipHash)
	}
	if _, err := r.Bisect("reset"); err != nil {
		t.Fatal(err)
	}

	// Merge conflict in progress reports no active bisect.
	gitRun(t, dir, "checkout", "-q", "main")
	gitRun(t, dir, "checkout", "-q", "-b", "side", baseHash)
	writeFile(t, dir, "a.txt", "side\n")
	gitRun(t, dir, "commit", "-qam", "side")
	gitRun(t, dir, "checkout", "-q", "main")
	mergeCmd := exec.Command("git", "-C", dir, "merge", "--no-edit", "side")
	if out, err := mergeCmd.CombinedOutput(); err == nil {
		t.Fatalf("expected merge conflict, got success: %s", out)
	}
	if p, ok, err := r.BisectProgress(); err != nil || ok {
		t.Fatalf("merge conflict BisectProgress = %+v ok=%v err=%v, want ok=false err=nil", p, ok, err)
	}
	gitRun(t, dir, "merge", "--abort")
}
