package exttool

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// terminalChoices are the terminals the General settings offer, in the
// order the pop-up shows them. The open argument differs from the display
// name only for iTerm2, whose application bundle is "iTerm".
var terminalChoices = []struct {
	value   string // stored in Settings.Terminal and shown in the pop-up
	openApp string // the -a argument of open
}{
	{"Terminal", "Terminal"},
	{"iTerm2", "iTerm"},
}

// TerminalChoice normalizes a stored Terminal setting to one of the choices:
// an empty or unknown value — none was ever chosen — reads as Terminal.
func TerminalChoice(saved string) (value, openApp string) {
	for _, choice := range terminalChoices {
		if choice.value == saved {
			return choice.value, choice.openApp
		}
	}
	return terminalChoices[0].value, terminalChoices[0].openApp
}

// TerminalOptionValues are the stored values in pop-up order.
func TerminalOptionValues() []string {
	out := make([]string, len(terminalChoices))
	for i, choice := range terminalChoices {
		out[i] = choice.value
	}
	return out
}

// RunOpen runs open with the application and the target — a folder
// or a .command script — returning what open printed on standard error when
// it fails, or its own error text when stderr stayed empty.
func RunOpen(openApp, target string) error {
	cmd := exec.Command("open", "-a", openApp, target)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

// WriteTerminalScript writes the login command of ex into a private .command
// script in the temporary directory, which Terminal and iTerm2 open as a new
// shell session. The script removes itself as its first act: it holds host,
// user, port, key file paths and the server's directory — never a password —
// but there is no reason for it to outlive the launch. The exec replaces the
// script's shell with ssh, so the terminal shows exactly the login.
func WriteTerminalScript(ex *git.SSHExecutor) (string, error) {
	f, err := os.CreateTemp(os.TempDir(), "branchline-ssh-*.command")
	if err != nil {
		return "", err
	}
	path := f.Name()
	fail := func(err error) (string, error) {
		_ = f.Close()
		_ = os.Remove(path)
		return "", err
	}
	var b strings.Builder
	b.WriteString("#!/bin/sh\nrm -f -- \"$0\"\nexec")
	for _, arg := range ex.TerminalCommand() {
		b.WriteByte(' ')
		b.WriteString(git.ShellQuote(arg))
	}
	b.WriteByte('\n')
	if _, err := f.WriteString(b.String()); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	if err := os.Chmod(path, 0o700); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
