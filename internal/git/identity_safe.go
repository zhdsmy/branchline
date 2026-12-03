package git

import (
	"errors"
	"fmt"
	"strings"
)

// ErrGlobalIdentityChanged says the global git configuration no longer holds
// the identity the caller read, so writing would overwrite someone else's
// edit.
var ErrGlobalIdentityChanged = errors.New("the global Git identity changed since it was read")

// ErrGlobalIdentityInvalid says the identity to write holds characters git
// configuration values cannot hold.
var ErrGlobalIdentityInvalid = errors.New("the global Git identity holds control characters")

// ErrLocalIdentityChanged says the repository's own git configuration no
// longer holds the identity the caller read, so writing would overwrite
// someone else's edit.
var ErrLocalIdentityChanged = errors.New("the repository's Git identity changed since it was read")

// ErrLocalIdentityInvalid says the repository identity to write holds
// characters git configuration values cannot hold.
var ErrLocalIdentityInvalid = errors.New("the repository's Git identity holds control characters")

// identityScope is one place git stores the committer identity: the user's
// global configuration, or a repository's own. flag is the command line
// scope, what the prose name of the identity for errors, and configWhat the
// prose name of the configuration file for read failures. changedErr and
// invalidErr are the scope's sentinel errors.
type identityScope struct {
	flag       string
	what       string
	configWhat string
	changedErr error
	invalidErr error
}

var (
	globalIdentityScope = identityScope{
		flag:       "--global",
		what:       "the global Git identity",
		configWhat: "the global Git configuration",
		changedErr: ErrGlobalIdentityChanged,
		invalidErr: ErrGlobalIdentityInvalid,
	}
	localIdentityScope = identityScope{
		flag:       "--local",
		what:       "the repository's Git identity",
		configWhat: "the repository's Git configuration",
		changedErr: ErrLocalIdentityChanged,
		invalidErr: ErrLocalIdentityInvalid,
	}
)

// SafeSetGlobalIdentity writes user.name and user.email into the global git
// configuration without ever overwriting data blindly:
//
//   - readErr is the error of the read the caller based next and expected on;
//     when it is not nil nothing is written.
//   - A name or email holding a control character git cannot store is
//     rejected before any write.
//   - The live identity is re-read just before writing; a failed read, or a
//     live identity different from expected, refuses the write and leaves the
//     configuration untouched.
//   - An unchanged identity writes nothing at all.
//   - When the second of two writes fails, the first is rolled back to its
//     live value so a failure never leaves half of the new identity behind.
//
// An empty value unsets the key; a key both empty in live and empty in next is
// left alone.
func (r *Repo) SafeSetGlobalIdentity(next, expected Identity, readErr error) error {
	return r.safeSetIdentity(globalIdentityScope, next, expected, readErr)
}

// SafeSetLocalIdentity writes user.name and user.email into the repository's
// own git configuration with exactly the overwrite protection of
// SafeSetGlobalIdentity: a carried read error, control characters, a failed
// re-read or an identity changed underneath refuse before anything is
// written, an unchanged identity writes nothing, empty values unset, and a
// second key failing rolls the first back. Only the two identity keys are
// ever written. On a repository over SSH every command runs on the server,
// exactly where its commits would read the identity from.
func (r *Repo) SafeSetLocalIdentity(next, expected Identity, readErr error) error {
	return r.safeSetIdentity(localIdentityScope, next, expected, readErr)
}

// safeSetIdentity writes user.name and user.email in scope with the
// overwrite protection the two exported writes document: the re-read must
// answer exactly the identity the caller based the write on, no write ever
// leaves half of the new identity behind, and nothing is written when the
// identity already reads as wanted.
func (r *Repo) safeSetIdentity(scope identityScope, next, expected Identity, readErr error) error {
	if readErr != nil {
		return fmt.Errorf("not writing %s after its read failed: %w", scope.what, readErr)
	}
	next = trimIdentity(next)
	expected = trimIdentity(expected)
	for _, value := range []string{next.Name, next.Email} {
		if strings.ContainsAny(value, "\x00\r\n") {
			return scope.invalidErr
		}
	}
	live, err := r.readIdentityStrict(scope)
	if err != nil {
		return fmt.Errorf("not writing %s after its re-read failed: %w", scope.what, err)
	}
	if live != expected {
		return fmt.Errorf("%w: read name %q email %q, now name %q email %q", scope.changedErr, expected.Name, expected.Email, live.Name, live.Email)
	}
	if next == live {
		return nil
	}
	// user.name first: rolling back one written key is enough, as at most the
	// name write has happened when the email write fails.
	if next.Name != live.Name {
		if err := r.writeConfigKey(scope, "user.name", next.Name); err != nil {
			return err
		}
	}
	if next.Email != live.Email {
		if err := r.writeConfigKey(scope, "user.email", next.Email); err != nil {
			if next.Name != live.Name {
				if rbErr := r.writeConfigKey(scope, "user.name", live.Name); rbErr != nil {
					return fmt.Errorf("%w (and rolling back user.name failed too: %v)", err, rbErr)
				}
			}
			return err
		}
	}
	return nil
}

func trimIdentity(id Identity) Identity {
	return Identity{Name: strings.TrimSpace(id.Name), Email: strings.TrimSpace(id.Email)}
}

// LocalIdentityStrict reads user.name and user.email of the repository's own
// configuration — exactly the values its commits would use over the global
// ones — with the strictness of the global read: a damaged or inaccessible
// configuration file fails the read instead of looking like an empty
// identity. A key the repository does not set reads empty. On a repository
// over SSH the read runs on the server.
func (r *Repo) LocalIdentityStrict() (Identity, error) {
	return r.readIdentityStrict(localIdentityScope)
}

// readIdentityStrict reads the identity of scope without mistaking a
// damaged or inaccessible configuration for an empty one. git answers a
// configuration file it cannot read — no permission, for instance — with the
// same exit code 1 as a key that was never set, plus a warning on standard
// error; GlobalIdentity's exit-code check alone would read that as an empty
// identity, and a follow-up write would replace the file the user cannot
// read. Here anything on standard error or any other failure means the state
// of the file is unknown and the read fails.
func (r *Repo) readIdentityStrict(scope identityScope) (Identity, error) {
	var out Identity
	for _, kv := range []struct {
		key  string
		into *string
	}{{"user.name", &out.Name}, {"user.email", &out.Email}} {
		stdout, err := r.run(quick, "config", scope.flag, "--get", kv.key)
		if err == nil {
			*kv.into = strings.TrimSpace(string(stdout))
			continue
		}
		var ge *Error
		if errors.As(err, &ge) && ge.ExitCode == 1 {
			if strings.TrimSpace(ge.Stderr) != "" {
				return Identity{}, fmt.Errorf("reading %s: %s", scope.configWhat, strings.TrimSpace(ge.Stderr))
			}
			continue // the key is not set
		}
		return Identity{}, err
	}
	return out, nil
}

// writeConfigKey sets key to value in scope's git configuration, or unsets
// it when value is empty. The unset takes every value: a key the configuration
// holds twice answers a plain --unset with exit code 5 and keeps them all,
// which is exactly the "already gone" the code tolerates. Unsetting a key
// already gone (git exits 5) is not an error: the wanted state is already
// there.
func (r *Repo) writeConfigKey(scope identityScope, key, value string) error {
	if value != "" {
		_, err := r.run(quick, "config", scope.flag, key, value)
		return err
	}
	if _, err := r.run(quick, "config", scope.flag, "--unset-all", key); err != nil && ExitCode(err) != 5 {
		return err
	}
	return nil
}
