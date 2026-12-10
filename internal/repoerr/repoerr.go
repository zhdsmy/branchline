// Package repoerr reads the errors of reaching a repository — on disk or
// over SSH — and says what went wrong: a host key SSH could not trust, a key
// the server refused, a path with no repository, a directory that is gone.
// The explanations add what to do next to the redacted error text.
//
// It is pure logic: it reads only the error text a failed command already
// produced, and never probes the disk or the server.
package repoerr

import (
	"errors"
	"strconv"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// SSHHostKeyFailure is the kind of host key problem a connection error holds.
type SSHHostKeyFailure uint8

const (
	SSHHostKeyNone SSHHostKeyFailure = iota
	SSHHostKeyUnverified
	SSHHostKeyChanged
	SSHHostKeyRevoked
)

// ClassifySSHHostKey reads which host key problem, if any, err reports: a
// revoked key, a changed key, or a key SSH could not verify.
func ClassifySSHHostKey(err error) SSHHostKeyFailure {
	if err == nil {
		return SSHHostKeyNone
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "revoked host key"), strings.Contains(s, "host key is revoked"), strings.Contains(s, "host key ") && strings.Contains(s, "revoked by file"):
		return SSHHostKeyRevoked
	case strings.Contains(s, "remote host identification has changed"):
		return SSHHostKeyChanged
	case strings.Contains(s, "host key verification failed"), strings.Contains(s, "host key is known for"):
		return SSHHostKeyUnverified
	}
	return SSHHostKeyNone
}

func (k SSHHostKeyFailure) guidance() string {
	switch k {
	case SSHHostKeyChanged:
		return "The server's host key has changed. Verify the change independently with the server administrator before updating your trusted keys in Terminal. Branchline keeps the existing trust records. Return here and choose Retry after verification."
	case SSHHostKeyRevoked:
		return "The server's host key has been revoked. Branchline refuses this connection. Contact the server administrator to verify a valid replacement; keep the revocation records. Return here and choose Retry only after the trust issue is resolved."
	default:
		return "SSH could not verify this server's host key. Copy SSH Command, run it in Terminal, and independently verify the server fingerprint before trusting it. Then return here and choose Retry. Branchline does not accept host keys for you."
	}
}

// SSHHostKeyCommand builds the ssh command the user runs in Terminal to
// verify a server's host key. Only parsed connection fields enter it: the
// remote repository path and key contents never do.
func SSHHostKeyCommand(r store.Repo) string {
	args := []string{"ssh", "-o", "StrictHostKeyChecking=ask"}
	if r.Port != 0 {
		args = append(args, "-p", strconv.Itoa(r.Port))
	}
	if r.Identity != "" {
		args = append(args, "-i", r.Identity)
	}
	if r.User != "" {
		args = append(args, "-l", r.User)
	}
	args = append(args, "--", r.Host)
	for i := range args {
		args[i] = quoteSSHCommandArg(args[i])
	}
	return strings.Join(args, " ")
}

func quoteSSHCommandArg(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// ExplainSSH adds what to do next to the errors connecting gives most.
func ExplainSSH(err error) string {
	msg := git.RedactText(err.Error())
	lower := strings.ToLower(msg)
	if kind := ClassifySSHHostKey(err); kind != SSHHostKeyNone {
		return msg + "\n\n" + kind.guidance()
	}
	switch {
	case IsSSHAuthFailure(err):
		return msg + "\n\nThe server did not accept a key. Add one to ssh-agent (ssh-add), or fill in the Identity file field."
	case strings.Contains(lower, "not a git repository"):
		return msg + "\n\nNo Git repository is at this path on the server. Check the repository path on the server."
	case strings.Contains(lower, "no such file or directory"), strings.Contains(lower, "can't cd to"):
		// Debian/Ubuntu dash answers a cd into a missing directory with
		// "sh: 1: cd: can't cd to /path".
		return msg + "\n\nThis path does not exist on the server. Check the repository path on the server."
	case isGitNotFoundMessage(lower):
		return msg + "\n\nThe server has no git on its non-interactive PATH. Install git on the server, or make sure the non-interactive ssh PATH finds it."
	}
	return msg
}

// isGitNotFoundMessage recognizes the shells' git-missing lines: Bash and
// Dash print "git: command not found", BusyBox Ash prints "git: not found",
// and zsh prints "command not found: git".
func isGitNotFoundMessage(lower string) bool {
	return strings.Contains(lower, "git: command not found") ||
		strings.Contains(lower, "git: not found") ||
		strings.Contains(lower, "command not found: git")
}

// IsSSHAuthFailure says the server accepted none of the keys or methods SSH
// offered: a "Permission denied (…)", "Too many authentication failures" or
// "No more authentication methods to try" line of ssh in the error output.
func IsSSHAuthFailure(err error) bool {
	if err == nil {
		return false
	}
	var stderr string
	var ge *git.Error
	if errors.As(err, &ge) {
		stderr = git.RedactText(ge.Stderr)
	} else {
		stderr = git.RedactText(err.Error())
	}
	for _, rawLine := range strings.Split(stderr, "\n") {
		line := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(rawLine, "\r")))
		if line == "" {
			continue
		}
		if ge == nil {
			line = trimLeadingGitErrorPrefix(line)
		}
		line = trimCannotConnectPrefix(line)
		if isSSHAuthFailureLine(line) {
			return true
		}
	}
	return false
}

func trimLeadingGitErrorPrefix(line string) string {
	if strings.HasPrefix(line, "git: ") {
		return strings.TrimSpace(line[len("git: "):])
	}
	if !strings.HasPrefix(line, "git ") {
		return line
	}
	colon := strings.Index(line, ": ")
	if colon <= 4 {
		return line
	}
	sub := line[4:colon]
	for _, r := range sub {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return line
		}
	}
	return strings.TrimSpace(line[colon+2:])
}

func trimCannotConnectPrefix(line string) string {
	const prefix = "cannot connect to "
	if !strings.HasPrefix(line, prefix) {
		return line
	}
	rest := line[len(prefix):]
	colon := strings.Index(rest, ": ")
	if colon <= 0 {
		return line
	}
	dest := rest[:colon]
	if strings.ContainsAny(dest, " \t/'\"") {
		return line
	}
	return strings.TrimSpace(rest[colon+2:])
}

func isSSHAuthFailureLine(line string) bool {
	if idx := strings.Index(line, "permission denied ("); idx >= 0 {
		if !isSSHAuthTargetPrefix(line[:idx]) {
			return false
		}
		rest := line[idx+len("permission denied ("):]
		if !strings.HasSuffix(rest, ")") && !strings.HasSuffix(rest, ").") {
			return false
		}
		methods := strings.TrimSuffix(strings.TrimSuffix(rest, "."), ")")
		return isSSHAuthMethodList(methods)
	}
	if idx := strings.Index(line, "too many authentication failures"); idx >= 0 {
		prefix := line[:idx]
		if !isSSHAuthTargetPrefix(prefix) && !isSSHDisconnectPrefix(prefix) {
			return false
		}
		suffix := line[idx+len("too many authentication failures"):]
		switch suffix {
		case "", ".", " [preauth]", ". [preauth]":
			return true
		}
		return strings.HasPrefix(suffix, " for ") && !strings.ContainsAny(suffix, ":/'\"")
	}
	if idx := strings.Index(line, "no more authentication methods to try"); idx >= 0 {
		if !isSSHAuthTargetPrefix(line[:idx]) {
			return false
		}
		suffix := line[idx+len("no more authentication methods to try"):]
		return suffix == "" || suffix == "."
	}
	return false
}

func isSSHAuthTargetPrefix(prefix string) bool {
	if prefix == "" || prefix == "ssh: " {
		return true
	}
	if !strings.HasSuffix(prefix, ": ") {
		return false
	}
	principal := strings.TrimSuffix(prefix, ": ")
	at := strings.IndexByte(principal, '@')
	if at <= 0 || at == len(principal)-1 {
		return false
	}
	user, host := principal[:at], principal[at+1:]
	if strings.IndexByte(host, '@') >= 0 {
		return false
	}
	return !strings.ContainsAny(user, " \t/'\":") && !strings.ContainsAny(host, " \t/'\"")
}

func isSSHDisconnectPrefix(prefix string) bool {
	if !strings.HasSuffix(prefix, ": ") || strings.ContainsAny(prefix, "/'\"") {
		return false
	}
	return strings.HasPrefix(prefix, "received disconnect from ") || strings.HasPrefix(prefix, "disconnected from ")
}

func isSSHAuthMethodList(methods string) bool {
	if methods == "" {
		return false
	}
	for _, m := range strings.Split(methods, ",") {
		switch m {
		case "publickey", "password", "keyboard-interactive", "keyboard-interactive/pam",
			"gssapi-with-mic", "gssapi-keyex", "gssapi", "hostbased", "none":
		default:
			return false
		}
	}
	return true
}

// IsNotRepository says the error is git's own answer for a folder outside any
// repository, as opposed to an SSH transport failure (exit 255), a missing or
// unreadable folder, a missing git binary (exit 127), or a broken .git pointer.
func IsNotRepository(err error) bool {
	var ge *git.Error
	if !errors.As(err, &ge) || ge.ExitCode != 128 {
		return false
	}
	for _, rawLine := range strings.Split(ge.Stderr, "\n") {
		line := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(rawLine, "\r")))
		if strings.HasPrefix(line, "fatal: not a git repository (") {
			return true
		}
	}
	return false
}

// IsMissingRepo says a snapshot load failure means the repository's
// directory itself is gone — deleted or replaced by a plain file — rather
// than broken, unreadable or unreachable. It reads only the error text the
// failed load already produced: it never stats the disk or probes the
// server, so it is safe to call while a view draws.
//
// A local repository fails in git itself: "fatal: cannot change to '<dir>':
// No such file or directory" (or "Not a directory"). An SSH repository
// fails earlier, in the login shell's "cd <dir> && git …" prelude, whose
// wording differs per shell: Debian dash prints "sh: 1: cd: can't cd to
// /path", bash and macOS sh print "…: cd: /path: No such file or
// directory", zsh prints "zsh:cd:1: no such file or directory: /path" and
// BusyBox ash prints "sh: cd: line 1: can't cd to '/path': …".
//
// Anything else answers false: a corrupt repository ("not a git
// repository"), a directory without read permission, and the SSH transport
// layer (exit code 255 or "cannot connect to …", which covers missing local
// private keys — ssh's "Identity file … not accessible: No such file or
// directory" must not read as a missing remote path).
func IsMissingRepo(kind store.Kind, err error) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	var ge *git.Error
	if errors.As(err, &ge) && strings.TrimSpace(ge.Stderr) != "" {
		text = ge.Stderr
	}
	lower := strings.ToLower(text)

	if kind == store.SSH {
		if (ge != nil && ge.ExitCode == 255) || strings.Contains(lower, "cannot connect to ") {
			return false
		}
		for _, rawLine := range strings.Split(lower, "\n") {
			line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
			if line == "" {
				continue
			}
			if strings.Contains(line, ": permission denied") || strings.Contains(line, "permission denied:") {
				continue
			}
			if strings.Contains(line, "can't cd to") {
				return true
			}
			if (strings.Contains(line, "cd:") || strings.Contains(line, ":cd:")) &&
				(strings.Contains(line, "no such file or directory") || strings.Contains(line, "not a directory")) {
				return true
			}
		}
		return false
	}

	for _, rawLine := range strings.Split(lower, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(rawLine, "\r"))
		if strings.Contains(line, "cannot change to") &&
			(strings.Contains(line, "no such file or directory") || strings.Contains(line, "not a directory")) {
			return true
		}
	}
	return false
}

// ExplainCloneSSH writes a failed server clone for the dialog. What
// failed at connecting — the transport, the authentication, the host key —
// gets the guidance Add SSH Repository explains it with; everything else,
// such as the target folder git refused, reads as the connection message
// does, with credentials redacted either way.
func ExplainCloneSSH(err error) string {
	if git.ExitCode(err) == 255 ||
		IsSSHAuthFailure(err) ||
		ClassifySSHHostKey(err) != SSHHostKeyNone {
		return ExplainSSH(err)
	}
	return git.RedactText(git.ConnectionMessage(err))
}
