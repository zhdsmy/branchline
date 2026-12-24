package git

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Repo is a repository and the git commands the app runs in it.
type Repo struct {
	Exec   Executor
	cmdLog *CommandLog
	// emptyTree caches the repository's empty-tree object id, shared by
	// every copy of the Repo: WithCommandLog, WithExecutor and WithContext
	// copy the pointer, so no copy asks git for the id a copy answered
	// before.
	emptyTree *emptyTreeCache
	// ctx is the parent of every command's context, context.Background()
	// until WithContext replaces it. Canceling it stops the commands the
	// copy runs, never those of the Repo it was copied from.
	ctx context.Context
	// noTransports makes every command run without a connection to any
	// remote; WithoutTransports sets it.
	noTransports bool
}

// New returns the repository ex runs git in.
func New(ex Executor) *Repo { return &Repo{Exec: ex, emptyTree: &emptyTreeCache{}} }

// WithCommandLog returns a shallow copy of r whose Git invocations are
// recorded in l. It does not mutate r or r.Exec.
func (r *Repo) WithCommandLog(l *CommandLog) *Repo {
	if r == nil {
		return nil
	}
	copy := *r
	copy.cmdLog = l
	return &copy
}

// WithExecutor returns a new Repo backed by ex while preserving r's
// CommandLog and context.
func (r *Repo) WithExecutor(ex Executor) *Repo {
	if r == nil {
		return New(ex)
	}
	copy := *r
	copy.Exec = ex
	return &copy
}

// WithContext returns a shallow copy of r whose commands run under ctx:
// each command's timeout is still added on top, and canceling ctx stops
// the copy's commands in flight. A nil ctx resets the copy to
// context.Background(). r itself is not affected.
func (r *Repo) WithContext(ctx context.Context) *Repo {
	if r == nil {
		return nil
	}
	copy := *r
	copy.ctx = ctx
	return &copy
}

// baseCtx is the parent every command's timeout context derives from.
func (r *Repo) baseCtx() context.Context {
	if r == nil || r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

// CommandLog returns the CommandLog bound to r, if any.
func (r *Repo) CommandLog() *CommandLog {
	if r == nil {
		return nil
	}
	return r.cmdLog
}

// WithoutPrompts uses an existing SSH connection, keys or agent without
// opening credential dialogs. It does not change the interactive executor.
func (r *Repo) WithoutPrompts() *Repo {
	if r == nil {
		return nil
	}
	switch ex := r.Exec.(type) {
	case *SSHExecutor:
		copy := *ex
		copy.AskPass = nil
		return r.WithExecutor(&copy)
	case *LocalExecutor:
		copy := *ex
		copy.AskPass = nil
		return r.WithExecutor(&copy)
	default:
		return r
	}
}

// WithoutTransports returns a shallow copy of r whose commands never connect
// to a remote. It is for the reads the app runs on its own: opening a
// repository, refreshing it, reading it again after a write. Git downloads
// an object that a partial clone misses while it reads, and the repository's
// own configuration names the programs the download runs, such as
// core.sshCommand. A repository can call itself a partial clone and leave an
// object out, so a mere status or log would run a program of its choice.
// What the user asks for runs on r itself and downloads as usual.
func (r *Repo) WithoutTransports() *Repo {
	if r == nil {
		return nil
	}
	copy := *r
	copy.noTransports = true
	return &copy
}

// noTransportsKey marks the context of a command of WithoutTransports. The
// executors read it.
type noTransportsKey struct{}

// noTransportsEnv is what keeps git from connecting to a remote.
// GIT_NO_LAZY_FETCH stops the download before it starts, in the versions of
// git that know it. GIT_ALLOW_PROTOCOL stops the rest, whatever the
// repository's configuration allows: it names the only transport git may
// use, and none has that name. The name is another one each time the app
// starts, because a repository can make up a transport. Git runs the command
// remote-<name> for it, and an alias of the repository can be that command.
var noTransportsEnv = []string{"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none-" + rand.Text()}

// commandCtx is the context the executor gets for one command of r.
func (r *Repo) commandCtx(ctx context.Context) context.Context {
	if r.noTransports {
		return context.WithValue(ctx, noTransportsKey{}, true)
	}
	return ctx
}

// emptyTreeSHA1 and emptyTreeSHA256 are the object ids of the tree with
// nothing in it — the state "before" the first commit of a history — in
// the two object formats. The id of a tree depends only on its content and
// the format, so both are constants; which one a repository diff resolves
// against depends on the repository's own object format.
const (
	emptyTreeSHA1   = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	emptyTreeSHA256 = "6ef19b41225c5369f1c104d45d8d85efa9b057b53b14b4b9b939dd74decc5321"
)

// isEmptyTreeHash reports whether rev is the empty tree of either object
// format. The comparison needs no repository access: a revision equal to
// one of these ids is the empty tree in whatever format the id is of.
func isEmptyTreeHash(rev string) bool {
	return rev == emptyTreeSHA1 || rev == emptyTreeSHA256
}

// emptyTreeCache is the empty-tree object id of one repository, resolved
// once and shared by the copies of its Repo. The mutex is held across the
// resolving command, so concurrent reads cannot ask git twice.
type emptyTreeCache struct {
	mu   sync.Mutex
	hash string
}

// emptyTreeHash is the object id of the repository's empty tree. hint, a
// revision the same command compares against, decides the format without
// asking git whenever it already is a full object id: 40 hexadecimal
// digits are a sha1 id, 64 a sha256 one, and a repository's objects are of
// one format, so root-commit diffs — whose target is always a full id —
// send exactly the commands they sent when the sha1 empty tree was a
// constant. A hint that is a ref or a short id resolves nothing, and the
// id is computed once per repository with git hash-object, the command
// EmptyTree uses, and cached.
func (r *Repo) emptyTreeHash(hint string) (string, error) {
	if isHex(hint) {
		switch len(hint) {
		case 40:
			return emptyTreeSHA1, nil
		case 64:
			return emptyTreeSHA256, nil
		}
	}
	if c := r.emptyTree; c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.hash != "" {
			return c.hash, nil
		}
		hash, err := r.hashEmptyTree()
		if err != nil {
			return "", err
		}
		c.hash = hash
		return hash, nil
	}
	// A Repo built without New has no cache: resolve without keeping.
	return r.hashEmptyTree()
}

const (
	quick = 30 * time.Second
	// fetch, pull, push: the network. Also file history and blame in large
	// repositories, where git log -- path and git blame can take minutes.
	slow = 10 * time.Minute
)

// Run runs a git command whose arguments come from a custom command.
func (r *Repo) Run(args ...string) error {
	if len(args) == 0 {
		return errors.New("git needs a command")
	}
	_, err := r.run(slow, args...)
	return err
}

func (r *Repo) run(timeout time.Duration, args ...string) ([]byte, error) {
	return r.runInput(timeout, nil, args...)
}

func (r *Repo) runInput(timeout time.Duration, stdin []byte, args ...string) ([]byte, error) {
	return r.runContext(r.baseCtx(), timeout, stdin, args...)
}

// runPrepared keeps Git's prepared messages and supplies our sequence editor.
// The policy is scoped to this invocation, including on an SSH server.
func (r *Repo) runPrepared(stdin []byte, args ...string) ([]byte, error) {
	return r.runContext(context.WithValue(r.baseCtx(), preparedEditorsKey{}, true), slow, stdin, args...)
}

type preparedEditorsKey struct{}

func (r *Repo) runContext(parent context.Context, timeout time.Duration, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	return recordInvocation(ctx, r.cmdLog, args, func(runCtx context.Context) ([]byte, error) {
		out, err := r.Exec.Run(r.commandCtx(runCtx), stdin, args...)
		if ctx.Err() == context.DeadlineExceeded {
			return out, errors.New(commandMessage(args, fmt.Sprintf("timed out after %s", timeout)))
		}
		return out, err
	})
}

// countingWriter counts what it passes through, atomically: a canceled
// command's copy of the output can outlive the wait for it and write after
// the caller has read the count.
type countingWriter struct {
	w io.Writer
	n atomic.Int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// runStreaming runs like runContext, with the command's standard output
// written to w as it is produced instead of being collected. An executor
// that does not know the streaming context value returns the output whole;
// then it is written to w in a single write after the command, which the
// zero count of streamed bytes tells apart from a streamed command.
func (r *Repo) runStreaming(parent context.Context, timeout time.Duration, stdin []byte, w io.Writer, args ...string) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cw := &countingWriter{w: w}
	_, err := recordInvocation(ctx, r.cmdLog, args, func(runCtx context.Context) ([]byte, error) {
		out, err := r.Exec.Run(streamWriter(r.commandCtx(runCtx), cw), stdin, args...)
		if len(out) > 0 && cw.n.Load() == 0 {
			_, _ = w.Write(out)
		}
		if ctx.Err() == context.DeadlineExceeded {
			return out, errors.New(commandMessage(args, fmt.Sprintf("timed out after %s", timeout)))
		}
		if ctx.Err() == context.Canceled {
			// The cancellation's kill ends the process with a signal, which
			// reads as an exit error; the caller asks for the cancellation.
			return out, context.Canceled
		}
		return out, err
	})
	return err
}

// TopLevel returns the root of the working tree, and checks that the
// directory is in one.
func (r *Repo) TopLevel() (string, error) {
	out, err := r.run(quick, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	// Only the line's newline goes: a name ending in a space is a valid
	// directory of both this machine and a server, and trimming it would
	// point at a directory that is not the repository's.
	return strings.TrimRight(string(out), "\r\n"), nil
}

// Version returns what git --version prints.
func (r *Repo) Version() (string, error) {
	out, err := r.run(quick, "--version")
	return strings.TrimSpace(string(out)), err
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}
