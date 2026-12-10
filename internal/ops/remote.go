package ops

import (
	"errors"
	"fmt"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// RemoteNameProblem says why the typed name cannot name a remote, empty when
// it can. The rules mirror the new-branch rules: a remote name leads every
// remote-tracking reference it fetches, so it must be safe as one path
// segment of refs/remotes/<name>/…. RefNameProblem supplies the
// check-ref-format rules; on top of them a name starting with "-" would be
// read as options on git's command line, one holding whitespace would split
// into several arguments, and one ending in "/" is a directory, never a ref.
func RemoteNameProblem(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if strings.HasPrefix(name, "-") {
		return "Name cannot begin with '-'"
	}
	if strings.ContainsAny(name, " \t\r\n") {
		return "Name cannot contain whitespace"
	}
	if strings.HasSuffix(name, "/") {
		return "Name cannot end with '/'"
	}
	return git.RefNameProblem(name)
}

// RemoteURLProblem says why the typed URL cannot be added, empty when it can.
// Beyond empty, whitespace would split the URL into several arguments on
// git's command line.
func RemoteURLProblem(url string) string {
	url = strings.TrimSpace(url)
	if url == "" {
		return ""
	}
	if strings.ContainsAny(url, " \t\r\n") {
		return "URL cannot contain whitespace"
	}
	return ""
}

// GuardRemoteUnchanged is the worker-side check for editing or deleting a
// remote: the remote must still exist with exactly the URL the UI thread
// captured when the dialog opened. A missing remote, an unreadable URL or a
// changed URL refuses before anything is modified; the refusal names the
// expected URL scrubbed of its credentials.
func GuardRemoteUnchanged(r *git.Repo, remote, expectURL string, expectKnown bool) error {
	urls, err := r.RemoteURLs()
	if err != nil {
		return RedactRemoteErr(fmt.Errorf("cannot modify remote %s: reading its remotes failed: %w", remote, err))
	}
	url, ok := urls[remote]
	if !ok {
		return fmt.Errorf("cannot modify remote %s: the remote no longer exists; review the repository and try again", remote)
	}
	if !expectKnown {
		return fmt.Errorf("cannot modify remote %s: its URL was not verified when the dialog opened; review the repository and try again", remote)
	}
	if url != expectURL {
		return fmt.Errorf("cannot modify remote %s: its URL changed after the dialog opened (was %s); review the repository and try again", remote, git.RedactText(expectURL))
	}
	return nil
}

// GuardRemoteAbsent is the worker-side check that the name is still free,
// for adding a remote or renaming one onto it: a remote added elsewhere
// since the dialog opened is never overwritten or errored into. action says
// what was attempted, as in "add remote".
func GuardRemoteAbsent(r *git.Repo, action, name string) error {
	urls, err := r.RemoteURLs()
	if err != nil {
		return RedactRemoteErr(fmt.Errorf("cannot %s: reading the remotes failed: %w", action, err))
	}
	if _, exists := urls[name]; exists {
		return fmt.Errorf("cannot %s: a remote named %s already exists; review the repository and try again", action, name)
	}
	return nil
}

// RedactRemoteErr scrubs credentials out of a git error before the session
// shows it: fetch and remote failures can echo the URL they ran against.
func RedactRemoteErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(git.RedactText(err.Error()))
}
