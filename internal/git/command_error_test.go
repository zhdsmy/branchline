package git

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"
)

// commandErrorCases are argument lists and what an error calls the command
// they run: the configuration in front of a command does not name it, and
// git only starts a script.
var commandErrorCases = []struct {
	name string
	args []string
	want string
}{
	{"plain", []string{"status", "-z"}, "git status: "},
	{"option of git", []string{"--version"}, "git --version: "},
	{"configuration", []string{"-c", "sequence.editor=true", "rebase", "-i"}, "git rebase: "},
	{"folder and configuration", []string{"-C", "/srv/app", "-c", "a.b=c", "submodule", "sync"}, "git submodule: "},
	{"script", []string{"-c", "alias.branchlinescript=!exit 3", "branchlinescript"}, ""},
}

func TestErrorNamesTheCommand(t *testing.T) {
	for _, tc := range commandErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			silent := &Error{Args: tc.args, ExitCode: 3}
			if got, want := silent.Error(), tc.want+"exit status 3"; got != want {
				t.Errorf("Error() = %q, want %q", got, want)
			}
			spoken := &Error{Args: tc.args, ExitCode: 3, Stderr: "fatal: no\n"}
			if got, want := spoken.Error(), tc.want+"fatal: no"; got != want {
				t.Errorf("Error() = %q, want %q", got, want)
			}
		})
	}
	if got, want := (&Error{ExitCode: 1}).Error(), "git: exit status 1"; got != want {
		t.Errorf("Error() without arguments = %q, want %q", got, want)
	}
}

func TestTimeoutNamesTheCommand(t *testing.T) {
	ex := newBlockingExecutor()
	t.Cleanup(ex.close)
	r := New(ex)
	for _, tc := range commandErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.want + "timed out after 1ms"
			_, err := r.runContext(context.Background(), time.Millisecond, nil, tc.args...)
			if err == nil || err.Error() != want {
				t.Errorf("runContext error = %v, want %q", err, want)
			}
			err = r.runStreaming(context.Background(), time.Millisecond, nil, &bytes.Buffer{}, tc.args...)
			if err == nil || err.Error() != want {
				t.Errorf("runStreaming error = %v, want %q", err, want)
			}
		})
	}
}

// A failing script still carries its exit code and standard error.
func TestScriptErrorIsAGitError(t *testing.T) {
	r := New(&LocalExecutor{Dir: initRepo(t)})
	_, err := r.Script("echo why >&2; exit 3")
	var ge *Error
	if !errors.As(err, &ge) || ge.ExitCode != 3 {
		t.Fatalf("Script error = %v, want a git error with exit code 3", err)
	}
	if got := err.Error(); got != "why" {
		t.Errorf("Script error = %q, want what the script printed", got)
	}
}
