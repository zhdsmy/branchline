package app

import (
	"context"
	"testing"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/git"
)

// requireCommandLogComplete fails when l dropped records. A CommandLog holds
// at most git.MaxLoggedCommands entries and counts what does not fit instead
// of keeping it, so a test asserting from the log — above all one proving a
// command never ran — reads a prefix of what really happened once anything
// dropped, and the assertion proves nothing.
func requireCommandLogComplete(t *testing.T, l *git.CommandLog) {
	t.Helper()
	if _, dropped := l.Snapshot(); dropped > 0 {
		t.Fatalf("the command log dropped %d record(s) past the %d-entry cap: assertions about what did not run are unreliable because the dropped commands are invisible", dropped, git.MaxLoggedCommands)
	}
}

// entryCommands is e's recorded commands for a test that asserts from
// them; it fails when the log dropped records (see requireCommandLogComplete).
func entryCommands(t *testing.T, e *activity.Entry) []git.CommandRecord {
	t.Helper()
	cmds, dropped := e.Commands()
	if dropped > 0 {
		t.Fatalf("the activity entry %q dropped %d record(s) past the %d-entry cap: assertions read only a prefix of the commands it ran, so what did not run is invisible", e.Label, dropped, git.MaxLoggedCommands)
	}
	return cmds
}

// wrapRecordingExecutor preserves only the optional interfaces the wrapped
// executor itself satisfies: local executors expose Worktree without remote
// shell hooks, while SSH executors expose remote shell and edit hooks without
// a local worktree root.
func TestWrapRecordingExecutorInterfaceFidelity(t *testing.T) {
	type remoteShell interface {
		RunShell(context.Context, string) ([]byte, error)
		DirPath() string
	}
	type remoteEditShell interface {
		RunShellInput(context.Context, string, []byte) ([]byte, error)
		DirPath() string
	}

	rec := &commandRecorder{}
	localDir := t.TempDir()
	localWrapped := wrapRecordingExecutor(&git.LocalExecutor{Dir: localDir}, rec)
	rooted, ok := localWrapped.(interface{ Worktree() string })
	if !ok {
		t.Fatal("local wrapped executor missing Worktree()")
	}
	if got := rooted.Worktree(); got != localDir {
		t.Fatalf("local wrapped Worktree() = %q, want %q", got, localDir)
	}
	if _, ok := localWrapped.(remoteShell); ok {
		t.Fatal("local wrapped executor unexpectedly implements remoteShell")
	}
	if _, ok := localWrapped.(remoteEditShell); ok {
		t.Fatal("local wrapped executor unexpectedly implements remoteEditShell")
	}

	sshWrapped := wrapRecordingExecutor(&git.SSHExecutor{Host: "example.invalid", Dir: "/srv/repo"}, rec)
	if rooted, ok := sshWrapped.(interface{ Worktree() string }); ok && rooted.Worktree() != "" {
		t.Fatalf("SSH wrapped Worktree() = %q, want empty", rooted.Worktree())
	}
	sh, ok := sshWrapped.(remoteShell)
	if !ok {
		t.Fatal("SSH wrapped executor missing remoteShell")
	}
	if got := sh.DirPath(); got != "/srv/repo" {
		t.Fatalf("SSH wrapped DirPath() = %q, want /srv/repo", got)
	}
	edit, ok := sshWrapped.(remoteEditShell)
	if !ok {
		t.Fatal("SSH wrapped executor missing remoteEditShell")
	}
	if got := edit.DirPath(); got != "/srv/repo" {
		t.Fatalf("SSH wrapped remoteEditShell DirPath() = %q, want /srv/repo", got)
	}

	cases := []struct {
		args []string
		name string
		want bool
	}{
		{[]string{"push", "origin", "main"}, "push", true},
		{[]string{"-c", "color.ui=false", "push", "origin"}, "push", true},
		{[]string{"-C", "/repo", "-c", "a=b", "apply", "-"}, "apply", true},
		{[]string{"stash", "push"}, "push", false},
		{[]string{"stash", "apply"}, "apply", false},
		{[]string{"-c", "alias.branchlinescript=!echo push", "branchlinescript"}, "push", false},
		{nil, "push", false},
	}
	for _, tc := range cases {
		if got := gitSubcommandIs(tc.args, tc.name); got != tc.want {
			t.Errorf("gitSubcommandIs(%q, %q) = %v, want %v", tc.args, tc.name, got, tc.want)
		}
	}
}
