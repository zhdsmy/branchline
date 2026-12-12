package ops

import (
	"errors"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// SplitBranchUpstream resolves an upstream name against configured remotes,
// preferring the longest remote prefix when one remote name is a prefix of
// another.
func TestSplitBranchUpstreamLongestRemotePrefix(t *testing.T) {
	remotes := []string{"origin", "origin/mirror", "upstream"}
	rem, br, ok := SplitBranchUpstream("origin/mirror/feature/x", remotes)
	if !ok || rem != "origin/mirror" || br != "feature/x" {
		t.Fatalf("split(origin/mirror/feature/x) = (%q, %q, %v), want (origin/mirror, feature/x, true)", rem, br, ok)
	}
	rem, br, ok = SplitBranchUpstream("origin/main", remotes)
	if !ok || rem != "origin" || br != "main" {
		t.Fatalf("split(origin/main) = (%q, %q, %v), want (origin, main, true)", rem, br, ok)
	}
	if _, _, ok := SplitBranchUpstream("origin/", remotes); ok {
		t.Fatal("split(origin/) unexpectedly succeeded with empty branch name")
	}
	if _, _, ok := SplitBranchUpstream("other/main", remotes); ok {
		t.Fatal("split(other/main) unexpectedly matched unknown remote")
	}
}

// NormalizePushDest strips surrounding whitespace and the refs/heads/ prefix
// of a full ref spelling.
func TestNormalizePushDest(t *testing.T) {
	cases := []struct{ in, want string }{
		{"feature", "feature"},
		{"  feature  ", "feature"},
		{"refs/heads/feature", "feature"},
		{" refs/heads/feature ", "feature"},
		{"refs/heads/", ""},
		{"", ""},
		{"   ", ""},
		{"release/x", "release/x"},
		{"refs/heads/release/x", "release/x"},
	}
	for _, tc := range cases {
		if got := NormalizePushDest(tc.in); got != tc.want {
			t.Errorf("NormalizePushDest(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// PushDestProblem answers an empty name first and then shares the branch
// name rules, including the leading dash and the trailing slash Git would
// misread.
func TestPushDestProblem(t *testing.T) {
	cases := []struct{ in, want string }{
		{"feature", ""},
		{"release/x", ""},
		{"", "Enter a remote branch name"},
		{"   ", "Enter a remote branch name"},
		{"refs/heads/", "Enter a remote branch name"},
		{"-mine", "name cannot begin with '-'"},
		{"two words", "name cannot contain whitespace"},
		{"trailing/", "name cannot end with '/'"},
		{"bad..name", "Must not contain '..'."},
	}
	for _, tc := range cases {
		if got := PushDestProblem(tc.in); got != tc.want {
			t.Errorf("PushDestProblem(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// PushDialogDefaults follows the upstream when it is live, and the default
// remote with the branch's own name and tracking otherwise.
func TestPushDialogDefaults(t *testing.T) {
	remotes := []string{"origin", "backup"}

	tracked := git.Branch{Name: "main", Upstream: "origin/main"}
	if remote, dest, setUpstream := PushDialogDefaults(tracked, remotes); remote != "origin" || dest != "main" || setUpstream {
		t.Errorf("defaults of tracked main = (%q, %q, %v), want (origin, main, false)", remote, dest, setUpstream)
	}

	renamed := git.Branch{Name: "work", Upstream: "origin/release"}
	if remote, dest, setUpstream := PushDialogDefaults(renamed, remotes); remote != "origin" || dest != "release" || setUpstream {
		t.Errorf("defaults of renamed upstream = (%q, %q, %v), want (origin, release, false)", remote, dest, setUpstream)
	}

	untracked := git.Branch{Name: "feature"}
	if remote, dest, setUpstream := PushDialogDefaults(untracked, remotes); remote != "origin" || dest != "feature" || !setUpstream {
		t.Errorf("defaults of untracked feature = (%q, %q, %v), want (origin, feature, true)", remote, dest, setUpstream)
	}

	gone := git.Branch{Name: "stale", Upstream: "origin/stale", Gone: true}
	if remote, dest, setUpstream := PushDialogDefaults(gone, remotes); remote != "origin" || dest != "stale" || !setUpstream {
		t.Errorf("defaults of gone upstream = (%q, %q, %v), want (origin, stale, true)", remote, dest, setUpstream)
	}

	// An upstream whose remote is no longer configured is not live, and the
	// default is the first remote when there is no origin.
	dangling := git.Branch{Name: "orphaned", Upstream: "removed/orphaned"}
	if remote, dest, setUpstream := PushDialogDefaults(dangling, remotes); remote != "origin" || dest != "orphaned" || !setUpstream {
		t.Errorf("defaults of dangling upstream = (%q, %q, %v), want (origin, orphaned, true)", remote, dest, setUpstream)
	}
	if remote, _, _ := PushDialogDefaults(untracked, []string{"mirror", "upstream"}); remote != "mirror" {
		t.Errorf("default remote without origin = %q, want mirror (the first remote)", remote)
	}
}

func TestResolvePushTarget(t *testing.T) {
	for _, tt := range []struct {
		name     string
		head     git.HEADKind
		remotes  []string
		upstream string
		want     PushTarget
		problem  string
	}{
		{"unborn", git.HEADUnborn, nil, "", PushTarget{}, ErrMsgPushUnborn},
		{"detached", git.HEADDetached, nil, "", PushTarget{}, ErrMsgPushDetached},
		{"no remote", git.HEADBranch, nil, "", PushTarget{}, ErrMsgPushNoRemote},
		{"publish", git.HEADBranch, []string{"backup", "origin"}, "", PushTarget{Branch: "work", Remote: "origin", Dest: "work", SetUpstream: true}, ""},
		{"tracking", git.HEADBranch, []string{"team", "team/fork"}, "team/fork/review", PushTarget{Branch: "work", Remote: "team/fork", Dest: "review"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			refs := git.Refs{Remotes: tt.remotes, Branches: []git.Branch{{Name: "work", Current: true, Upstream: tt.upstream}}}
			got, err := ResolvePushTarget(refs, tt.head)
			if got != tt.want || (err != nil) != (tt.problem != "") || (err != nil && err.Error() != tt.problem) {
				t.Fatalf("target = %+v, error = %v, want %+v, %q", got, err, tt.want, tt.problem)
			}
		})
	}
}

// FormatPushError leads with the lease reason when the porcelain output says
// the remote moved since the last fetch, merges rejection reasons stderr
// never printed, and leaves an unrelated error alone.
func TestFormatPushError(t *testing.T) {
	staleErr := &git.Error{
		Args:     []string{"push"},
		ExitCode: 1,
		Stderr:   "error: failed to push some refs to '/tmp/bare.git'",
		Stdout:   []byte("!\trefs/heads/main:refs/heads/main\t[rejected] (stale info)\n"),
	}
	err := FormatPushError(staleErr, true)
	if err == nil {
		t.Fatal("FormatPushError returned nil for a stale lease rejection")
	}
	if !strings.HasPrefix(err.Error(), "Force push rejected (stale info)") {
		t.Fatalf("stale force push error = %q, want it to lead with the stale info reason", err)
	}
	if !strings.Contains(err.Error(), "refs/heads/main:refs/heads/main") {
		t.Fatalf("stale error %q missing the rejected ref", err)
	}
	if err := FormatPushError(staleErr, false); err == nil || !strings.HasPrefix(err.Error(), "Push rejected (stale info)") {
		t.Fatalf("non-force stale error = %v, want the Push rejected prefix", err)
	}

	nonFF := &git.Error{
		Args:     []string{"push"},
		ExitCode: 1,
		Stderr:   "error: failed to push some refs to '/tmp/bare.git'",
		Stdout:   []byte("!\trefs/heads/main:refs/heads/main\t[rejected] (non-fast-forward)\n"),
	}
	err = FormatPushError(nonFF, false)
	if !strings.Contains(err.Error(), "(non-fast-forward)") {
		t.Fatalf("merged error = %q, want the porcelain reason merged in", err)
	}

	already := &git.Error{
		Args:     []string{"push"},
		ExitCode: 1,
		Stderr:   "error: failed to push some refs\n! [rejected] (hook declined)\n",
		Stdout:   []byte("!\trefs/heads/main:refs/heads/main\t[rejected] (hook declined)\n"),
	}
	if got := FormatPushError(already, false); got.Error() != already.Error() {
		t.Fatalf("already-reported reason got merged again: %q", got)
	}

	plain := errors.New("plain failure")
	if got := FormatPushError(plain, false); got.Error() != "plain failure" {
		t.Fatalf("unrelated error changed: %q", got)
	}
	if got := FormatPushError(nil, false); got != nil {
		t.Fatalf("nil error became %v", got)
	}
}
