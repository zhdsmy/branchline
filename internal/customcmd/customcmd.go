// Package customcmd holds the rules of the custom commands of the settings,
// which run user-written Git commands and shell scripts against a commit or a
// local branch, filling in placeholders of the target. The one rule
// everything here serves: a value — a branch name, a commit hash, a
// repository path — never becomes part of the script text the shell parses.
// Git arguments substitute inside each argument after splitting, so the value
// stays one argument whatever bytes it carries, and shell scripts receive
// every value as an exported variable, quoted once by the prefix, so the
// script's own expansions decide word splitting but the value is never
// re-parsed as code.
//
// It is pure logic: rendering a command never runs it.
package customcmd

import (
	"errors"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// TargetVars are the placeholder names each target offers, in
// the order a script's prefix exports them.
func TargetVars(target string) []string {
	switch target {
	case "repository":
		return []string{"repo"}
	case "commit":
		return []string{"sha", "repo"}
	case "branch":
		return []string{"branch", "ref", "sha", "repo"}
	case "tag":
		return []string{"tag", "ref", "sha", "repo"}
	case "stash":
		return []string{"stash", "sha", "repo"}
	default:
		return nil
	}
}

// KindOf reads the kind of a stored command: empty is the default,
// Git arguments.
func KindOf(kind string) string {
	if kind == "" {
		return "git"
	}
	return kind
}

// TargetOf reads the target of a stored command: empty is the
// default, the repository.
func TargetOf(target string) string {
	if target == "" {
		return "repository"
	}
	return target
}

// UnknownPlaceholders scans text for ${name} tokens and reports the ones the
// target does not offer, each once, in the order they first appear. A shell
// script also accepts the exported BRANCHLINE_NAME forms of its target's
// variables, since the prefix publishes exactly those. Unclosed or empty
// braces are literal text, not placeholders.
func UnknownPlaceholders(target, kind, text string) []string {
	known := map[string]bool{}
	for _, name := range TargetVars(target) {
		known[name] = true
		if KindOf(kind) == "bash" {
			known["BRANCHLINE_"+strings.ToUpper(name)] = true
		}
	}
	var out []string
	reported := map[string]bool{}
	for i := 0; i+2 < len(text); i++ {
		if text[i] != '$' || text[i+1] != '{' {
			continue
		}
		end := strings.IndexByte(text[i+2:], '}')
		if end < 0 {
			break
		}
		name := text[i+2 : i+2+end]
		if name != "" && !known[name] && !reported[name] {
			reported[name] = true
			out = append(out, "${"+name+"}")
		}
		i += 1 + end
	}
	return out
}

// SplitGitArgs splits the argument line of a Git custom command on
// whitespace, honoring single quotes, double quotes and backslash escapes
// the way a POSIX shell does, but expanding nothing: no variables, no
// command substitution, no globs. Adjacent quoted and unquoted fragments
// join into one argument, and empty quotes are an empty argument. An
// unclosed quote or a trailing backslash is an error.
func SplitGitArgs(input string) ([]string, error) {
	var args []string
	var cur strings.Builder
	started := false
	flush := func() {
		if started {
			args = append(args, cur.String())
			cur.Reset()
			started = false
		}
	}
	for i := 0; i < len(input); i++ {
		ch := input[i]
		switch ch {
		case ' ', '\t', '\n', '\r':
			flush()
		case '\\':
			if i+1 >= len(input) {
				return nil, errors.New("the arguments end in a backslash")
			}
			i++
			cur.WriteByte(input[i])
			started = true
		case '\'':
			end := strings.IndexByte(input[i+1:], '\'')
			if end < 0 {
				return nil, errors.New("unmatched single quote")
			}
			cur.WriteString(input[i+1 : i+1+end])
			started = true
			i += end + 1
		case '"':
			// Inside double quotes a backslash escapes only $, `, ", \ and a
			// newline, as POSIX specifies; before anything else it is literal,
			// so a pattern like "\d" reaches git unchanged.
			j := i + 1
			closed := false
			for j < len(input) {
				ch2 := input[j]
				if ch2 == '"' {
					closed = true
					j++
					break
				}
				if ch2 == '\\' && j+1 < len(input) && strings.ContainsRune("$`\"\\\n", rune(input[j+1])) {
					cur.WriteByte(input[j+1])
					j += 2
				} else {
					cur.WriteByte(ch2)
					j++
				}
				started = true
			}
			if !closed {
				return nil, errors.New("unmatched double quote")
			}
			started = true
			i = j - 1
		default:
			cur.WriteByte(ch)
			started = true
		}
	}
	flush()
	return args, nil
}

// placeholderReplacer builds a single-pass replacer from placeholder tokens
// to their values, so a value that happens to contain another placeholder's
// spelling (for example a branch named x${sha}) lands byte for byte and is
// never scanned again.
func placeholderReplacer(values [][2]string) *strings.Replacer {
	pairs := make([]string, 0, len(values)*2)
	for _, v := range values {
		pairs = append(pairs, "${"+v[0]+"}", v[1])
	}
	return strings.NewReplacer(pairs...)
}

// SubstituteGitArgs renders the argument vector of a Git custom command:
// the line splits first, then each placeholder inside each argument takes
// its value byte for byte in a single pass, so spaces, quotes, metacharacters
// or placeholder-shaped text in a value never leave or re-split the argument
// they landed in and are never substituted a second time. Substituting after
// the split, never before, is what keeps the value inside one argument.
func SubstituteGitArgs(input string, values [][2]string) ([]string, error) {
	args, err := SplitGitArgs(input)
	if err != nil {
		return nil, err
	}
	r := placeholderReplacer(values)
	for i, arg := range args {
		args[i] = r.Replace(arg)
	}
	return args, nil
}

// Script renders the script a shell custom command runs: one
// prefix line assigning every placeholder value to an exported variable,
// then the user's script with each ${name} rewritten to the variable's
// expansion. The values pass through git.ShellQuote exactly once, in the
// assignments — never into the script text — so whatever bytes a value
// carries, the shell parses them as one quoted word of one assignment, and
// the script's own expansions are the only place the value is read.
func Script(userScript string, values [][2]string) string {
	var b strings.Builder
	for i, v := range values {
		if i > 0 {
			b.WriteString("; ")
		}
		name := "BRANCHLINE_" + strings.ToUpper(v[0])
		b.WriteString(name)
		b.WriteByte('=')
		b.WriteString(git.ShellQuote(v[1]))
		b.WriteString("; export ")
		b.WriteString(name)
	}
	b.WriteByte('\n')
	script := userScript
	for _, v := range values {
		script = strings.ReplaceAll(script, "${"+v[0]+"}", "${BRANCHLINE_"+strings.ToUpper(v[0])+"}")
	}
	b.WriteString(script)
	return b.String()
}

// SubstituteForDisplay renders the script text the confirmation dialog
// shows: every placeholder replaced by its value in a single pass, byte for
// byte. It is only a display — the run never parses this text.
func SubstituteForDisplay(userScript string, values [][2]string) string {
	return placeholderReplacer(values).Replace(userScript)
}

// PlaceholderHelp is the hint line under the command field of the settings
// form: the placeholders the chosen target offers.
func PlaceholderHelp(target string) string {
	vars := TargetVars(target)
	if len(vars) == 0 {
		return ""
	}
	tokens := make([]string, len(vars))
	for i, v := range vars {
		tokens[i] = "${" + v + "}"
	}
	return "Placeholders: " + strings.Join(tokens, " ")
}

// ForTarget filters the stored commands to the ones this step
// supports for the target, in the order the settings hold them.
func ForTarget(cmds []store.CustomCommand, target string) []store.CustomCommand {
	var out []store.CustomCommand
	for _, cmd := range cmds {
		if Supported(cmd) && TargetOf(cmd.Target) == target {
			out = append(out, cmd)
		}
	}
	return out
}

// Find looks the command up again by name and target, the way a
// menu choice must before running: the settings page edits the same list the
// menu reads, and a command renamed, retargeted or deleted between the click
// and the run must never execute.
func Find(cmds []store.CustomCommand, target, name string) (store.CustomCommand, bool) {
	for _, cmd := range ForTarget(cmds, target) {
		if cmd.Name == name {
			return cmd, true
		}
	}
	return store.CustomCommand{}, false
}

// Values assembles the placeholder values of one target object,
// in the order TargetVars fixes: the commit's hash for a commit,
// the branch's name, ref and hash for a branch, and the repository's
// top-level path as it is stored for both.
func Values(target, repoPath, branchName, branchRef, sha string) [][2]string {
	return ValuesFromMap(target, map[string]string{
		"branch": branchName,
		"ref":    branchRef,
		"sha":    sha,
		"repo":   repoPath,
	})
}

// ValuesFromMap orders the given placeholder values in the
// order TargetVars fixes for the target, dropping the entries
// the target does not offer.
func ValuesFromMap(target string, vals map[string]string) [][2]string {
	vars := TargetVars(target)
	out := make([][2]string, 0, len(vars))
	for _, name := range vars {
		out = append(out, [2]string{name, vals[name]})
	}
	return out
}

// DisplayText renders the command the confirmation dialog
// shows: a Git command as git followed by its substituted arguments, each
// quoted as a shell would print it, and a shell script as the user's own
// text with the placeholders replaced by their values — a display alone,
// never what runs.
func DisplayText(cmd store.CustomCommand, values [][2]string) string {
	if KindOf(cmd.Kind) == "bash" {
		return SubstituteForDisplay(cmd.Command, values)
	}
	args, err := SubstituteGitArgs(cmd.Command, values)
	if err != nil {
		return "git " + cmd.Command
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = git.ShellQuote(arg)
	}
	return "git " + strings.Join(quoted, " ")
}

// VerifyUnchanged compares the command the confirmation dialog
// stored at its opening with the settings as they are now. The command still
// standing under its name and target with the same kind and the same text is
// unchanged, even if its flags moved — the confirmation itself or the
// output choice are not part of what the dialog showed.
func VerifyUnchanged(cmds []store.CustomCommand, stored store.CustomCommand) (store.CustomCommand, bool) {
	target := TargetOf(stored.Target)
	cmd, ok := Find(cmds, target, stored.Name)
	if !ok {
		return store.CustomCommand{}, false
	}
	if KindOf(cmd.Kind) != KindOf(stored.Kind) || cmd.Command != stored.Command {
		return store.CustomCommand{}, false
	}
	return cmd, true
}

// Supported reports whether this step can edit and run the command:
// the Git and shell kinds against the repository, a commit or a branch,
// without a dialog of their own, a repository scope or a Windows
// restriction. Commands read from a hand-written settings file that fail any
// of these list as unsupported: they can be deleted but not edited, and no
// menu offers them.
func Supported(cmd store.CustomCommand) bool {
	if cmd.Shared {
		return false
	}
	switch KindOf(cmd.Kind) {
	case "git", "bash":
	default:
		return false
	}
	switch TargetOf(cmd.Target) {
	case "repository", "commit", "branch", "tag", "stash":
	default:
		return false
	}
	return cmd.UI == nil && cmd.Scope == "" && cmd.OS != "windows"
}
