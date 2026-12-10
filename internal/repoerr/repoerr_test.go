package repoerr

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// The host key failure classifier tells unverified, changed and revoked host
// keys apart, using the exact lines OpenSSH prints.
func TestRepoSSHHostKeyClassification(t *testing.T) {
	cases := []struct {
		name string
		err  string
		want SSHHostKeyFailure
	}{
		{"unverified strict", "cannot connect to u@h: No ED25519 host key is known for [127.0.0.1]:2222 and you have requested strict checking.\nHost key verification failed.", SSHHostKeyUnverified},
		{"unverified plain", "ssh: Host key verification failed.", SSHHostKeyUnverified},
		{"changed", "WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key for [127.0.0.1]:2222 has changed and you have requested strict checking.\nHost key verification failed.", SSHHostKeyChanged},
		{"revoked", "WARNING: REVOKED HOST KEY DETECTED!\nThe ED25519 host key for h is marked as revoked.\nHost key verification failed.", SSHHostKeyRevoked},
		{"auth failure is not a host key failure", "u@h: Permission denied (publickey).", SSHHostKeyNone},
		{"not a git repo is not a host key failure", "fatal: not a git repository (or any of the parent directories): .git", SSHHostKeyNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifySSHHostKey(errors.New(tc.err)); got != tc.want {
				t.Fatalf("classify = %v, want %v", got, tc.want)
			}
		})
	}

	// A changed host key also reads as a host key failure, not an auth or
	// generic failure, in the dialog guidance.
	if kind := ClassifySSHHostKey(errors.New("remote host identification has changed")); kind != SSHHostKeyChanged {
		t.Fatalf("lowercase changed classify = %v", kind)
	}
}

// ExplainSSH pairs each server error line with its actionable guidance,
// matching case-insensitively: dash's "can't cd to" reads as a missing path
// just as "no such file or directory" does, and git's "not a git repository"
// line is recognized however it is capitalized.
func TestRepoExplainSSHErrorGuidance(t *testing.T) {
	cases := []struct {
		name string
		err  string
		want string
	}{
		{"dash can't cd", "sh: 1: cd: can't cd to /srv/missing", "This path does not exist on the server"},
		{"dash can't cd mixed case", "sh: 1: cd: Can't CD to /Srv/Missing", "This path does not exist on the server"},
		{"no such file or directory", "bash: line 1: cd: /srv/missing: No such file or directory", "This path does not exist on the server"},
		{"not a git repository", "fatal: not a git repository (or any of the parent directories): .git", "No Git repository is at this path on the server"},
		{"not a git repository uppercase", "fatal: NOT A GIT REPOSITORY (or any of the parent directories): .git", "No Git repository is at this path on the server"},
		{"bash command not found", "bash: line 1: git: command not found", "Install git on the server"},
		{"zsh command not found", "zsh:1: command not found: git", "Install git on the server"},
		{"busybox not found", "sh: git: not found", "Install git on the server"},
		{"permission denied", "u@h: Permission denied (publickey).", "ssh-add"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExplainSSH(errors.New(tc.err))
			if !strings.Contains(got, tc.want) {
				t.Fatalf("ExplainSSH(%q) = %q, want guidance %q", tc.err, got, tc.want)
			}
		})
	}
}

// SSHHostKeyCommand contains only connection fields: host, port, user and the
// identity file path, never the repository path, and quotes unsafe characters.
func TestRepoSSHHostKeyCommandContents(t *testing.T) {
	r := store.Repo{
		Kind:     store.SSH,
		Host:     "example.com",
		User:     "alice",
		Port:     2222,
		Identity: "~/.ssh/id ed25519",
		Path:     "/srv/secret-path",
	}
	cmd := SSHHostKeyCommand(r)
	if strings.Contains(cmd, "/srv/secret-path") {
		t.Fatalf("command leaks remote path: %q", cmd)
	}
	for _, want := range []string{"ssh", "-o StrictHostKeyChecking=ask", "-p 2222", "-l alice", "-- example.com"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("command = %q, missing %q", cmd, want)
		}
	}
	// The identity file with a space is single-quoted.
	if !strings.Contains(cmd, "'~/.ssh/id ed25519'") {
		t.Fatalf("command = %q, want quoted identity", cmd)
	}
}

// IsMissingRepo tells a deleted or file-replaced repository directory
// apart from every other load failure, for a local repository from git's
// "cannot change to" line and for an SSH repository from the login shell's
// cd error of each shell dialect, while ssh transport failures, permission
// errors and corrupt repositories never read as a missing path.
func TestIsMissingRepoError(t *testing.T) {
	sshErr := func(code int, stderr string) error {
		return fmt.Errorf("read status: %w", &git.Error{Args: []string{"status"}, ExitCode: code, Stderr: stderr})
	}
	localErr := func(stderr string) error {
		return fmt.Errorf("read status: %w", &git.Error{Args: []string{"status"}, ExitCode: 128, Stderr: stderr})
	}

	cases := []struct {
		name string
		kind store.Kind
		err  error
		want bool
	}{
		// Local positives: the directory deleted or replaced by a plain file.
		{"local dir deleted", store.Local, localErr("fatal: cannot change to '/tmp/x/repo': No such file or directory"), true},
		{"local dir replaced by file", store.Local, localErr("fatal: cannot change to '/tmp/x/repo': Not a directory"), true},
		{"local plain error text", store.Local, errors.New("fatal: cannot change to '/tmp/x/repo': No such file or directory"), true},
		// Local negatives: everything else keeps the ordinary failure page.
		{"local nil error", store.Local, nil, false},
		{"local permission denied", store.Local, localErr("fatal: cannot change to '/tmp/x/repo': Permission denied"), false},
		{"local not a git repository", store.Local, localErr("fatal: not a git repository (or any of the parent directories): .git"), false},
		{"local not a git repository mount point", store.Local, localErr("fatal: not a git repository (or any parent up to mount point /srv)"), false},
		{"local broken ref", store.Local, localErr("fatal: bad object refs/heads/main"), false},
		{"local git missing", store.Local, errors.New(`exec: "git": executable file not found in $PATH`), false},
		{"local empty stderr", store.Local, &git.Error{Args: []string{"status"}, ExitCode: 128, Stderr: ""}, false},

		// SSH positives: the login shell cannot cd into the remote path, in
		// the wording of each shell family.
		{"ssh dash deleted", store.SSH, sshErr(1, "sh: 1: cd: can't cd to /srv/app"), true},
		{"ssh dash deleted exit 2", store.SSH, sshErr(2, "sh: 1: cd: can't cd to /srv/app"), true},
		{"ssh busybox ash deleted", store.SSH, sshErr(1, "sh: cd: line 1: can't cd to '/srv/app': No such file or directory"), true},
		{"ssh busybox ash file", store.SSH, sshErr(1, "sh: cd: line 1: can't cd to /srv/app: Not a directory"), true},
		{"ssh bash deleted", store.SSH, sshErr(1, "bash: line 1: cd: /srv/app: No such file or directory"), true},
		{"ssh bash 5.0 deleted", store.SSH, sshErr(1, "bash: line 0: cd: /srv/app: No such file or directory"), true},
		{"ssh bash file", store.SSH, sshErr(1, "bash: line 1: cd: /srv/app: Not a directory"), true},
		{"ssh macos sh deleted", store.SSH, sshErr(1, "sh: line 0: cd: /srv/app: No such file or directory"), true},
		{"ssh zsh deleted", store.SSH, sshErr(1, "zsh:cd:1: no such file or directory: /srv/app"), true},
		{"ssh zsh file", store.SSH, sshErr(1, "zsh:cd:1: not a directory: /srv/app"), true},
		{"ssh error string fallback", store.SSH, errors.New("git status: sh: 1: cd: can't cd to /srv/app"), true},
		// SSH negatives: transport failures, remote permission errors and
		// corrupt repositories keep the ordinary failure page.
		{"ssh nil error", store.SSH, nil, false},
		{"ssh missing local key", store.SSH, sshErr(255, "cannot connect to user@host: user@host: Permission denied (publickey).\nIdentity file /home/x/.ssh/id_ed25519 not accessible: No such file or directory"), false},
		{"ssh missing local key warning non-255", store.SSH, sshErr(128, "Warning: Identity file /home/x/.ssh/id_ed25519 not accessible: No such file or directory.\nfatal: not a git repository (or any of the parent directories): .git"), false},
		{"ssh auth failure", store.SSH, sshErr(255, "cannot connect to user@host: user@host: Permission denied (publickey)."), false},
		{"ssh host key failure", store.SSH, sshErr(255, "cannot connect to user@host: Host key verification failed."), false},
		{"ssh network timeout", store.SSH, sshErr(255, "cannot connect to user@host: ssh: connect to host example.com port 22: Operation timed out"), false},
		{"ssh transport without 255", store.SSH, sshErr(1, "cannot connect to user@host: something odd"), false},
		{"ssh remote cd permission bash", store.SSH, sshErr(1, "bash: line 1: cd: /srv/app: Permission denied"), false},
		{"ssh remote cd permission zsh", store.SSH, sshErr(1, "zsh:cd:1: permission denied: /srv/app"), false},
		{"ssh remote cd permission busybox ash", store.SSH, sshErr(1, "sh: cd: line 1: can't cd to /srv/app: Permission denied"), false},
		{"ssh not a git repository", store.SSH, sshErr(128, "fatal: not a git repository (or any of the parent directories): .git"), false},
		{"ssh other git error", store.SSH, sshErr(128, "fatal: bad object refs/heads/main"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsMissingRepo(tc.kind, tc.err); got != tc.want {
				t.Fatalf("IsMissingRepo(%q, %v) = %v, want %v", tc.kind, tc.err, got, tc.want)
			}
		})
	}
}
