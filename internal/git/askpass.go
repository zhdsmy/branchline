package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Prompter asks the user for what git or ssh needs to go on: a password,
// the passphrase of a key, a user name, or a yes or no. ok is false when
// the user cancelled.
type Prompter func(prompt string) (answer string, ok bool)

// Question is what git or ssh asks. CanRemember is set when the answer
// can be saved in the keychain. Done closes when the command that asks is
// over: nobody reads the answer from then on.
type Question struct {
	Prompt      string
	CanRemember bool
	Done        <-chan struct{}
}

// Reply is the user's answer. Remember asks to save it in the keychain.
type Reply struct {
	Answer   string
	OK       bool
	Remember bool
}

// askScriptTimeout is how long a script waits for the answer before its
// watchdog ends it: the timeout of the slow commands, like fetch and push.
const askScriptTimeout = 600

// scriptTimeout is the watchdog deadline of the scripts written from now
// on, in seconds. Tests can shorten it.
var scriptTimeout = askScriptTimeout

// scriptFor is the askpass script for where it runs: L on this Mac, R on
// a server.
func scriptFor(where string) string { return scriptForTimeout(where, scriptTimeout) }

// scriptForTimeout is scriptFor with the watchdog deadline in seconds.
func scriptForTimeout(where string, timeout int) string {
	s := strings.Replace(askScript, "@WHERE@", where, 1)
	return strings.Replace(s, "@TIMEOUT@", strconv.Itoa(timeout), 1)
}

// askMarker starts the line an askpass script writes on standard error to
// ask for an answer. The record separator keeps it from any real output.
const askMarker = "\x1eBRANCHLINE-ASKPASS "

// askScript is the program git and ssh run as GIT_ASKPASS and SSH_ASKPASS.
// It makes a named pipe, says on standard error where it waits and what
// it asks, then reads the answer from the pipe. The answer goes through
// the pipe only and is never written to a file. A line starting with +
// is the answer; anything else cancels.
//
// The keeper holds the pipe open via a read-write descriptor inherited from
// the script right after mkfifo, before the script closes its own copy and
// asks the question. Inheriting the descriptor solves three things at once:
// the keeper never blocks in an open of its own (so even a SIGKILL or an
// exit before the read never strands it in open), it never opens the path
// after unlink (so it cannot recreate a deleted pipe as a regular file),
// and the script's EXIT trap only removes the pipe without signalling a PID
// that could be recycled. Holding the write end open makes every end of the
// wait observable: the read never sees an end of file while the keeper
// lives, so a read that returns empty-handed — an interrupted one — is free
// to try again while the pipe exists (-p), and when the pipe disappears the
// keeper's exit closes the last write end, the end of file wakes the read
// within the keeper's one-second round, and the script leaves instead of
// spinning on a path that no longer exists. Opening a named pipe for reading
// without a writer blocks in open, an unlink does not wake a blocked open or
// read, and POSIX has a blocked open or read fail with EINTR when a signal
// without a restarting handler arrives — with the whole login lost to a
// stray signal when the script gives up. SIGCHLD is such a signal on a
// /bin/sh of the bash line, which reaps with a handler that does not
// restart, and shells of the dash line interrupt on further signals they do
// not ignore. INT, TERM and HUP keep their traps.
//
// The keeper ends the script when no answer arrives within @TIMEOUT@
// seconds, so that a crashed app or a broken connection cannot leave it
// waiting forever: it removes the pipe and exits, and the end of file
// does the rest — no signal, so no number of a recycled process is ever
// signalled by mistake. It closes the pipes it inherits, so that it
// cannot keep the command waiting, and its own exit follows the pipe's
// removal within one second: nothing is left behind.
const askScript = `#!/bin/sh
# Branchline askpass
r=$(mktemp -u "${TMPDIR:-/tmp}/branchline-ap.XXXXXXXX") || exit 1
r=$(printf '%s' "$r" | tr -s /)
mkfifo -m 600 "$r" || exit 1
trap 'rm -f "$r"' EXIT
trap 'exit 1' INT TERM HUP
exec 9<>"$r" || exit 1
(
  w=0
  while [ "$w" -lt @TIMEOUT@ ]; do
    sleep 1 9>&-
    [ -p "$r" ] || exit 0
    w=$((w + 1))
  done
  rm -f "$r" 2>/dev/null
  exit 0
) <&- >&- 2>&- &
exec 9>&-
p=$(printf '%s' "$1" | tr '\n\r\036' '   ')
printf '\036BRANCHLINE-ASKPASS @WHERE@ %s %s\n' "$r" "$p" >&2
a=
while [ -p "$r" ]; do
  if IFS= read -r a < "$r"; then
    break
  fi
  a=
done
case $a in
+*) printf '%s\n' "${a#+}" ;;
*) exit 1 ;;
esac
`

// AskPass lets git and ssh ask the user through Prompt when they need a
// secret, on this Mac and on a server reached over SSH. Only one question
// is shown at a time.
type AskPass struct {
	Prompt Prompter
	// Ask, when set, is asked instead of Prompt, and can say to remember
	// the answer.
	Ask func(Question) Reply
	// Secrets, when set, keeps the answers to remember, and is looked in
	// before the user is asked.
	Secrets SecretStore

	once   sync.Once
	dir    string
	script string
	err    error
	mu     sync.Mutex
}

// NewAskPass returns an AskPass that asks p.
func NewAskPass(p Prompter) *AskPass { return &AskPass{Prompt: p} }

// scriptPath writes the askpass script, once, in a folder only this user
// can read.
func (a *AskPass) scriptPath() (string, error) {
	a.once.Do(func() {
		dir, err := os.MkdirTemp("", "branchline-askpass")
		if err != nil {
			a.err = err
			return
		}
		path := filepath.Join(dir, "askpass.sh")
		if err := os.WriteFile(path, []byte(scriptFor("L")), 0o700); err != nil {
			a.err = err
			return
		}
		a.dir, a.script = dir, path
	})
	return a.script, a.err
}

// Close removes the askpass script.
func (a *AskPass) Close() {
	if a != nil && a.dir != "" {
		_ = os.RemoveAll(a.dir)
	}
}

// Env is what a program on this Mac needs to ask through the script:
// git reads GIT_ASKPASS, and ssh SSH_ASKPASS when SSH_ASKPASS_REQUIRE
// is force.
func (a *AskPass) Env() ([]string, error) {
	path, err := a.scriptPath()
	if err != nil {
		return nil, err
	}
	return askEnv(path), nil
}

func askEnv(path string) []string {
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = "branchline:0"
	}
	return []string{"GIT_ASKPASS=" + path, "SSH_ASKPASS=" + path, "SSH_ASKPASS_REQUIRE=force", "DISPLAY=" + display}
}

// askUser asks the user, one question at a time.
func (a *AskPass) askUser(q Question) Reply {
	if a == nil || a.Prompt == nil && a.Ask == nil {
		return Reply{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	select {
	case <-q.Done: // over while the user had an earlier question
		return Reply{}
	default:
	}
	if a.Ask != nil {
		return a.Ask(q)
	}
	answer, ok := a.Prompt(q.Prompt)
	return Reply{Answer: answer, OK: ok}
}

func (a *AskPass) secrets() SecretStore {
	if a == nil {
		return nil
	}
	return a.Secrets
}

// replyLine is what the script reads from its pipe.
func replyLine(answer string, ok bool) []byte {
	if !ok || strings.ContainsAny(answer, "\n\r") {
		return []byte("-\n")
	}
	return []byte("+" + answer + "\n")
}

// validPipe reports a pipe path the script could have made, so that a
// line on standard error cannot make the app write elsewhere.
func validPipe(path string) bool {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return false
	}
	if !strings.HasPrefix(filepath.Base(path), "branchline-ap.") {
		return false
	}
	for _, r := range path {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+", r)) {
			return false
		}
	}
	return true
}

// deliverPipe gives the answer to a script on this Mac. It is writePipe;
// tests can replace it with one that fails.
var deliverPipe = writePipe

// writePipe gives the answer to a script on this Mac. The script opens
// its end after asking, so opening is tried again for a while.
func writePipe(path string, line []byte) error {
	if !validPipe(path) {
		return errors.New("askpass: unexpected pipe " + path)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			f := os.NewFile(uintptr(fd), path)
			_, err = f.Write(line)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			return err
		}
		if !errors.Is(err, syscall.ENXIO) && !errors.Is(err, syscall.ENOENT) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// askWriter is the standard error of a command that can ask: it keeps
// what the command prints, and hands each question to answer, which
// runs on its own goroutine.
type askWriter struct {
	mu      sync.Mutex
	out     bytes.Buffer
	line    []byte
	answer  func(pipe, prompt string, remote bool)
	pending sync.WaitGroup
}

func (w *askWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range p {
		w.line = append(w.line, b)
		if b == '\n' {
			w.flushLine()
		}
	}
	return len(p), nil
}

func (w *askWriter) flushLine() {
	line := w.line
	w.line = nil
	i := bytes.Index(line, []byte(askMarker))
	if i < 0 {
		w.out.Write(line)
		return
	}
	w.out.Write(line[:i])
	rest := strings.TrimRight(string(line[i+len(askMarker):]), "\n")
	where, rest, _ := strings.Cut(rest, " ")
	pipe, prompt, _ := strings.Cut(rest, " ")
	if !validPipe(pipe) || where != "L" && where != "R" {
		return
	}
	w.pending.Add(1)
	go func() {
		defer w.pending.Done()
		w.answer(pipe, prompt, where == "R")
	}()
}

// text is what the command printed, without the questions.
func (w *askWriter) text() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.line) > 0 {
		w.flushLine()
	}
	return w.out.String()
}

// asksUser reports a git command that can need a password: those that
// reach a remote, and scripts of custom commands.
func asksUser(args []string) bool {
	switch subcommand(args) {
	case "fetch", "pull", "push", "clone", "ls-remote", "remote", "submodule", "lfs", "credential", "branchlinescript":
		return true
	}
	return false
}

// printfScriptFormat is the script as the format string of the printf that
// writes it: newlines as \n, backslashes doubled, % doubled, and ! as the
// octal \041. The octal is not for printf but for the shells a command can
// be parsed by before /bin/sh ever sees it: csh and tcsh expand ! even
// inside single quotes, while \ is only a backslash there, so the byte
// reaches printf as the octal it prints.
func printfScriptFormat(script string) string {
	return strings.NewReplacer(
		`\`, `\\`,
		`%`, `%%`,
		"\n", `\n`,
		`!`, `\041`,
	).Replace(script)
}

// remoteAskSetup writes the askpass script on the server for one command,
// in a file only the login can read; remoteAskCleanup removes it. Canceling
// ends the shell before it gets there, so the trap removes the file too. It
// exits, so that a stop during the setup does not let the command start.
// The shell can get SIGPIPE before SIGTERM: it reports that git was stopped
// when the connection that carried its messages is gone already.
//
// The script holds no secret. The variables need export: assignments on
// their own never leave the shell, so git would not see them. The script is
// written when the command is built, so that it holds the deadline of
// that moment. It goes through printf as one format string rather than as
// an argument: csh and tcsh reject a newline inside single quotes, so the
// script's own newlines cannot travel in the command.
func remoteAskSetup() string {
	return `trap 'rm -f "$__bl_ap"; exit 143' HUP INT PIPE TERM && __bl_ap=$(mktemp "${TMPDIR:-/tmp}/branchline-askpass.XXXXXXXX") && printf ` + ShellQuote(printfScriptFormat(scriptFor("R"))) +
		` > "$__bl_ap" && chmod 700 "$__bl_ap" && export GIT_ASKPASS="$__bl_ap" SSH_ASKPASS="$__bl_ap" SSH_ASKPASS_REQUIRE=force DISPLAY="${DISPLAY:-branchline:0}"`
}

const remoteAskCleanup = `; __bl_s=$?; rm -f "$__bl_ap"; exit $__bl_s`

// env is the environment of the ssh program on this Mac.
func (s *SSHExecutor) env() []string {
	env := commandEnv(s.Path, Trace{})
	if s.AskPass != nil {
		if extra, err := s.AskPass.Env(); err == nil {
			env = append(env, extra...)
		}
	}
	return env
}

// run runs the ssh program, answering what ssh asks on this Mac and what
// the askpass script asks on the server.
func (s *SSHExecutor) run(cmd *exec.Cmd, stdin []byte, args []string, creds []Credential) ([]byte, error) {
	return s.runContext(context.Background(), cmd, stdin, args, creds, nil, nil)
}

func (s *SSHExecutor) runContext(ctx context.Context, cmd *exec.Cmd, stdin []byte, args []string, creds []Credential, pw *pgidWriter, cancel configureCancel) ([]byte, error) {
	if s.AskPass == nil {
		return runContext(ctx, cmd, stdin, args, pw, cancel)
	}
	sess := s.AskPass.session(creds)
	out, err := runAskContext(ctx, cmd, stdin, args, pw, cancel, sess, func(pipe string, line []byte, remote bool) error {
		if !remote {
			return deliverPipe(pipe, line)
		}
		return s.replyRemote(pipe, line)
	})
	sess.finish(err)
	return out, err
}

// replyRemote gives the answer to the script on the server, through its
// pipe, over another channel of the connection. The answer travels on
// the standard input of ssh.
//
// The script removes its pipe when it stops waiting, and writing to that
// path would create a file that keeps the password on the server. So only a
// pipe is written to, and a file made because the pipe went in between is
// private and removed.
func (s *SSHExecutor) replyRemote(pipe string, line []byte) error {
	if !validPipe(pipe) {
		return errors.New("askpass: unexpected pipe " + pipe)
	}
	prog := s.SSH
	if prog == "" {
		prog = sshProgram()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	script := "umask 077; p=" + ShellQuote(pipe) + `; [ -p "$p" ] && cat > "$p"; s=$?; [ -p "$p" ] || rm -f "$p"; exit $s`
	cmd := exec.CommandContext(ctx, prog, s.SSHArgs(remoteShellCommand(script))...)
	cmd.Env = s.env()
	_, err := s.run(cmd, line, []string{"ssh"}, nil)
	var ge *Error
	if errors.As(err, &ge) && strings.TrimSpace(ge.Stderr) != "" {
		return errors.New(strings.TrimSpace(ge.Stderr))
	}
	return err
}
