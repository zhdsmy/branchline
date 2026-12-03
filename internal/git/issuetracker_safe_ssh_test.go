package git_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Over a real loopback sshd, the tracker rules write and read run on the
// server: the clone-local file of the server repository holds the written
// rules, and the strict read answers them.
func TestTrackerRulesLoopbackSSH(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "local-gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "server-gitconfig")),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
	)
	dir := srv.InitRepo(t, "tracker-rules")
	r := srv.Repo(t, dir)

	if rules, err := r.TrackerRulesStrict(); err != nil || len(rules) != 0 {
		t.Fatalf("initial strict read over SSH = %+v, %v; want empty", rules, err)
	}

	next := []git.TrackerRule{
		{Name: "mine", Regex: `#(\d+)`, URL: "https://tracker.example.com/issues/$1"},
	}
	if err := r.SafeSetTrackerRules(next, nil, nil); err != nil {
		t.Fatalf("write over SSH: %v", err)
	}
	rules, err := r.TrackerRulesStrict()
	if err != nil || len(rules) != 1 || rules[0] != next[0] {
		t.Fatalf("strict read after write over SSH = %+v, %v", rules, err)
	}
	content := string(srv.ReadFile(t, dir, ".git/issuetracker"))
	if content == "" || content[0] != '[' {
		t.Fatalf("the server file lacks the written rules:\n%s", content)
	}

	// Clearing the rules over SSH leaves a file without issuetracker keys.
	if err := r.SafeSetTrackerRules(nil, rules, nil); err != nil {
		t.Fatalf("clear over SSH: %v", err)
	}
	if rules, err := r.TrackerRulesStrict(); err != nil || len(rules) != 0 {
		t.Fatalf("strict read after clear over SSH = %+v, %v; want empty", rules, err)
	}
}
