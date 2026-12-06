package git

import (
	"errors"
	"fmt"
	"strings"
)

// Commit commits the index with message, or amends HEAD with it.
func (r *Repo) Commit(message string, amend bool) error {
	return r.CommitWith(message, amend, CommitOptions{})
}

// CommitSign is the signing instruction of one commit. The zero value,
// CommitSignDefault, adds no signing argument at all: git decides from the
// repository's configuration, exactly as before the choice existed.
type CommitSign int

const (
	// CommitSignDefault passes no signing argument to git commit.
	CommitSignDefault CommitSign = iota
	// CommitSignYes signs the commit, with GPGKey when one is chosen.
	CommitSignYes
	// CommitSignNo passes --no-gpg-sign, overriding the repository's
	// commit.gpgsign for this one commit.
	CommitSignNo
)

// CommitOptions are the author and trailer Settings applies to a commit.
type CommitOptions struct {
	Name, Email string
	SignedOff   bool
	// GPGKey alone signs as before: a key without a Sign choice still
	// passes -S --gpg-sign=<key>. Sign decides first when it is set —
	// CommitSignNo wins over a key, because the user asked for no
	// signature at all.
	GPGKey string
	Sign   CommitSign
	// NoVerify passes --no-verify: the pre-commit and commit-msg hooks do
	// not run for this one commit.
	NoVerify bool
}

func (r *Repo) CommitWith(message string, amend bool, o CommitOptions) error {
	if strings.TrimSpace(message) == "" {
		return errors.New("the commit message is empty")
	}
	signoff := false
	if o.SignedOff && !strings.Contains(message, "Signed-off-by:") {
		if strings.TrimSpace(o.Name) != "" {
			who := strings.TrimSpace(o.Name)
			if o.Email != "" {
				who += " <" + strings.TrimSpace(o.Email) + ">"
			}
			message = strings.TrimRight(message, "\n") + "\n\nSigned-off-by: " + who + "\n"
		} else {
			// Without an explicit author override the committer identity is
			// only settled by git itself (repository or global configuration),
			// so a hand-written trailer cannot name it: the native flag
			// appends Signed-off-by for the committer on every platform.
			signoff = true
		}
	}
	// No --cleanup flag: git treats '#' lines as comments only when it
	// seeds an editor itself. A message fed through -F is finished text,
	// so its hash lines — issue references, markdown headings — are
	// content. Leaving the flag out applies git's default cleanup
	// (whitespace for -F) and honors a repository's commit.cleanup.
	args := []string{"commit", "-F", "-"}
	if amend {
		args = append(args, "--amend")
	}
	if o.NoVerify {
		args = append(args, "--no-verify")
	}
	if signoff {
		args = append(args, "--signoff")
	}
	if o.Name != "" {
		args = append(args, "--author="+o.Name+" <"+o.Email+">")
	}
	switch {
	case o.Sign == CommitSignYes:
		if o.GPGKey != "" {
			args = append(args, "-S", "--gpg-sign="+o.GPGKey)
		} else {
			args = append(args, "-S")
		}
	case o.Sign == CommitSignNo:
		args = append(args, "--no-gpg-sign")
	case o.GPGKey != "":
		args = append(args, "-S", "--gpg-sign="+o.GPGKey)
	}
	_, err := r.runInput(quick, []byte(message), args...)
	if err != nil {
		return err
	}
	if err := r.restoreSyncStash(nil); err != nil {
		return fmt.Errorf("commit created, but saved sync changes could not be restored: %w", err)
	}
	return nil
}

// LastMessage returns HEAD's message, for amending.
func (r *Repo) LastMessage() (string, error) {
	return r.Message("HEAD")
}

// Message returns the full message of one commit.
func (r *Repo) Message(rev string) (string, error) {
	out, err := r.run(quick, withEndOfOptions([]string{"log", "-1", "--format=%B"}, rev)...)
	return strings.TrimRight(string(out), "\n"), err
}
