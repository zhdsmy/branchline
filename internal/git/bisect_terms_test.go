package git

import (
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
// bad commit line. A line without a hash, and the no-result lines of an
// ambiguous bisection, yield nothing rather than a partial parse.
func TestParseBisectResultHash(t *testing.T) {
	const hash = "4fff0066484f6ac99bbf359ba371ab9ce240969a"
	cases := []struct {
		result  string
		hash    string
		subject string
	}{
		{"first bad commit: [" + hash + "] commit 5", hash, "commit 5"},
		{"first bad commit: [" + hash + "]", hash, ""},
		{"first bad commit: [" + hash + "] subject with spaces and : colons", hash, "subject with spaces and : colons"},
		{"only skipped commits left to test", "", ""},
		{"There is no single first bad commit", "", ""},
		{"", "", ""},
		{"first bad commit: not-a-bracket", "", ""},
	}
	for _, tc := range cases {
		hashGot, subjectGot := ParseBisectResultHash(tc.result)
		if hashGot != tc.hash || subjectGot != tc.subject {
			t.Fatalf("ParseBisectResultHash(%q) = %q, %q, want %q, %q", tc.result, hashGot, subjectGot, tc.hash, tc.subject)
		}
	}
}
