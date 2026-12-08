package git

import (
	"strings"
	"testing"
)

// Log with IgnoreMissing walks a living branch exactly as without the flag —
// only the commits the branch reaches — while a missing revision reads as no
// commits with no error instead of failing the walk; without the flag the
// same missing revision fails as it always did.
func TestLogIgnoreMissing(t *testing.T) {
	dir := testRepo(t)
	r := New(&LocalExecutor{Dir: dir})

	// A missing reference without the flag fails the walk, as before.
	if _, err := r.Log(LogOptions{Revs: []string{"refs/heads/nope"}}); err == nil {
		t.Fatal("log of a missing revision without IgnoreMissing succeeded, want the failure")
	}

	// With the flag the missing revision reads as no commits, no error — and
	// never falls back to HEAD, which an empty answer proves.
	missing, err := r.Log(LogOptions{Revs: []string{"refs/heads/nope"}, IgnoreMissing: true})
	if err != nil {
		t.Fatalf("log of a missing revision with IgnoreMissing failed: %v", err)
	}
	if len(missing) != 0 {
		t.Fatalf("log of a missing revision = %d commits, want 0", len(missing))
	}

	// A living branch walks exactly its own commits: testRepo's feature/x is
	// one commit ahead of the merged main chain, and the walk is identical
	// with or without the flag.
	want, err := r.Log(LogOptions{Revs: []string{"refs/heads/feature/x"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Log(LogOptions{Revs: []string{"refs/heads/feature/x"}, IgnoreMissing: true})
	if err != nil {
		t.Fatalf("log of a living branch with IgnoreMissing failed: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("log of a living branch with IgnoreMissing came back empty")
	}
	if len(got) != len(want) {
		t.Fatalf("log with IgnoreMissing = %d commits, want %d without it", len(got), len(want))
	}
	for i := range want {
		if got[i].Hash != want[i].Hash {
			t.Fatalf("commit %d = %q, want %q", i, got[i].Hash, want[i].Hash)
		}
	}
	var subjects []string
	for _, c := range got {
		subjects = append(subjects, c.Subject)
	}
	if !strings.Contains(strings.Join(subjects, ","), "feature") {
		t.Fatalf("branch walk subjects = %q, want the feature commit", subjects)
	}
}

// IgnoreMissing composes with the caller-chosen revision options: the
// first-parent walk of a missing revision is empty too, no retry or
// fallback re-adds HEAD, and a leading-dash revision still lands behind
// --end-of-options rather than acting as an option like --all.
func TestLogIgnoreMissingFirstParent(t *testing.T) {
	dir := testRepo(t)
	r := New(&LocalExecutor{Dir: dir})

	got, err := r.Log(LogOptions{Revs: []string{"refs/heads/nope"}, IgnoreMissing: true, FirstParent: true})
	if err != nil {
		t.Fatalf("first-parent log of a missing revision failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("first-parent log of a missing revision = %d commits, want 0", len(got))
	}

	dash, err := r.Log(LogOptions{Revs: []string{"--all"}, IgnoreMissing: true})
	if err != nil {
		t.Fatalf("dash-prefixed revision with IgnoreMissing failed: %v", err)
	}
	if len(dash) != 0 {
		t.Fatalf("dash-prefixed revision with IgnoreMissing walked %d commits, want 0", len(dash))
	}
}
