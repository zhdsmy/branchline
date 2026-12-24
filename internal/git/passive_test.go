package git

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestWithoutPromptsKeepsSSHConnectionSettings(t *testing.T) {
	original := &SSHExecutor{Host: "example", User: "user", Dir: "~/repo", Port: 2222, Identity: "/key", AskPass: &AskPass{}}
	passive := New(original).WithoutPrompts().Exec.(*SSHExecutor)
	if passive.AskPass != nil || original.AskPass == nil || passive.controlPath() != original.controlPath() {
		t.Fatal("poll changed interactive auth or connection identity")
	}
	args := strings.Join(passive.SSHArgs("git status"), " ")
	if !strings.Contains(args, "BatchMode=yes") || !strings.Contains(args, "-p 2222") || !strings.Contains(args, "-i /key") {
		t.Fatalf("passive SSH args: %s", args)
	}
	if passive.Dir != original.Dir || passive.User != original.User {
		t.Fatal("poll changed repository location")
	}
}

// Every command of WithoutTransports gets the environment that keeps git
// from connecting to a remote: here and on a server, with its output
// collected or streamed, and through every other copy made from it. The
// Repo it was made from stays as it is.
func TestWithoutTransportsReachesEveryCommand(t *testing.T) {
	bothExecutors(t, initRepo(t), func(t *testing.T, r *Repo) {
		env := func(r *Repo) string {
			t.Helper()
			args := []string{"-c", `alias.env=!echo "$GIT_NO_LAZY_FETCH $GIT_ALLOW_PROTOCOL"`, "env"}
			out, err := r.run(quick, args...)
			if err != nil {
				t.Fatal(err)
			}
			var streamed bytes.Buffer
			if err := r.runStreaming(context.Background(), quick, nil, &streamed, args...); err != nil {
				t.Fatal(err)
			}
			if streamed.String() != string(out) {
				t.Errorf("a streamed command got %q, a collected one %q", streamed.String(), out)
			}
			return strings.TrimSpace(string(out))
		}
		kept := r.WithoutTransports()
		for name, repo := range map[string]*Repo{
			"WithoutTransports": kept,
			"WithContext":       kept.WithContext(context.Background()),
			"WithCommandLog":    kept.WithCommandLog(NewCommandLog()),
			"WithExecutor":      kept.WithExecutor(r.Exec),
			"WithoutPrompts":    kept.WithoutPrompts(),
		} {
			if got := env(repo); !strings.HasPrefix(got, "1 none-") {
				t.Errorf("%s: a command got %q, want both variables", name, got)
			}
		}
		if got := env(r); got != "" {
			t.Errorf("a command of the original got %q, want nothing", got)
		}
	})
}
