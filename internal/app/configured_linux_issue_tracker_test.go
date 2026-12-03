package app

// The issue tracker rules on a configured Linux SSH container (sshlab): the
// overwrite-protected write saves the rules on a real Linux server, the
// strict read answers them back, and a write failing in the middle leaves
// the original file byte for byte intact with no temporary file behind.
// Without a container the test skips, exactly as the other container tests
// do.

import (
	"context"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// failOnExecutor wraps an executor with a failure injection for the
// invocations failOn matches, as the git layer's own write tests use for
// their mid-write failure.
type failOnExecutor struct {
	inner  git.Executor
	failOn func(args []string) bool
}

func (e *failOnExecutor) Describe() string { return e.inner.Describe() }

func (e *failOnExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cp := append([]string(nil), args...)
	if e.failOn != nil && e.failOn(cp) {
		return nil, &git.Error{Args: cp, ExitCode: 1, Stderr: "injected failure"}
	}
	return e.inner.Run(ctx, stdin, args...)
}

func TestConfiguredLinuxIssueTracker(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	r := git.New(srv.Executor(t, repo.Path))

	if rules, err := r.TrackerRulesStrict(); err != nil || len(rules) != 0 {
		t.Fatalf("initial strict read = %+v, %v; want empty", rules, err)
	}

	// A file with content outside the issuetracker sections keeps it through
	// the write.
	preamble := "# a comment of the user's own\n[other]\n\tkey = value\n"
	srv.WriteFile(t, repo.Path, ".git/issuetracker", []byte(preamble))

	next := []git.TrackerRule{{Name: "linux", Regex: `#(\d+)`, URL: "https://linux-tracker.example.com/issues/$1"}}
	if err := r.SafeSetTrackerRules(next, nil, nil); err != nil {
		t.Fatalf("write on Linux: %v", err)
	}
	rules, err := r.TrackerRulesStrict()
	if err != nil || len(rules) != 1 || rules[0] != next[0] {
		t.Fatalf("strict read after write = %+v, %v", rules, err)
	}
	content := string(srv.ReadFile(t, repo.Path, ".git/issuetracker"))
	if !strings.HasPrefix(content, preamble) {
		t.Fatalf("preamble lost or altered:\n%s", content)
	}

	// A write failing mid-way — the move over the target failing — leaves
	// the original byte for byte and no temporary file in the directory.
	before := string(srv.ReadFile(t, repo.Path, ".git/issuetracker"))
	gated := git.New(&failOnExecutor{
		inner: srv.Executor(t, repo.Path),
		failOn: func(args []string) bool {
			// The move step is its own invocation carrying no payload.
			return strings.Contains(strings.Join(args, " "), "mv --") && !strings.Contains(strings.Join(args, " "), "base64 -d")
		},
	})
	err = gated.SafeSetTrackerRules([]git.TrackerRule{{Name: "other", Regex: "z", URL: "https://z.example.com"}}, rules, nil)
	if err == nil {
		t.Fatal("the write with the injected move failure succeeded")
	}
	after := string(srv.ReadFile(t, repo.Path, ".git/issuetracker"))
	if after != before {
		t.Fatalf("the original file changed through the failed write:\nwant:\n%s\ngot:\n%s", before, after)
	}
	out := srv.RunShell(t, "ls "+git.ShellQuote(repo.Path+"/.git")+" | grep branchline-tmp || true")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("temporary files left behind: %q", out)
	}
}
