package app

import (
	"errors"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// The custom commands of the settings run user-written Git commands and
// shell scripts against a commit or a local branch, filling in placeholders
// of the target. The one rule everything here serves: a value — a branch
// name, a commit hash, a repository path — never becomes part of the script
// text the shell parses. Git arguments substitute inside each argument after
// splitting, so the value stays one argument whatever bytes it carries, and
// shell scripts receive every value as an exported variable, quoted once by
// the prefix, so the script's own expansions decide word splitting but the
// value is never re-parsed as code.

// customCommandTargetVars are the placeholder names each target offers, in
// the order a script's prefix exports them.
func customCommandTargetVars(target string) []string {
	switch target {
	case "commit":
		return []string{"sha", "repo"}
	case "branch":
		return []string{"branch", "ref", "sha", "repo"}
	default:
		return nil
	}
}

// commandKindOf reads the kind of a stored command: empty is the default,
// Git arguments.
func commandKindOf(kind string) string {
	if kind == "" {
		return "git"
	}
	return kind
}

// commandTargetOf reads the target of a stored command: empty is the
// default, the repository.
func commandTargetOf(target string) string {
	if target == "" {
		return "repository"
	}
	return target
}

// unknownPlaceholders scans text for ${name} tokens and reports the ones the
// target does not offer, each once, in the order they first appear. A shell
// script also accepts the exported BRANCHLINE_NAME forms of its target's
// variables, since the prefix publishes exactly those. Unclosed or empty
// braces are literal text, not placeholders.
func unknownPlaceholders(target, kind, text string) []string {
	known := map[string]bool{}
	for _, name := range customCommandTargetVars(target) {
		known[name] = true
		if commandKindOf(kind) == "bash" {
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

// splitGitArgs splits the argument line of a Git custom command on
// whitespace, honoring single quotes, double quotes and backslash escapes
// the way a POSIX shell does, but expanding nothing: no variables, no
// command substitution, no globs. Adjacent quoted and unquoted fragments
// join into one argument, and empty quotes are an empty argument. An
// unclosed quote or a trailing backslash is an error.
func splitGitArgs(input string) ([]string, error) {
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

// substituteGitArgs renders the argument vector of a Git custom command:
// the line splits first, then each placeholder inside each argument takes
// its value byte for byte, so spaces, quotes or metacharacters of a value
// never leave or re-split the argument they landed in. Substituting after
// the split, never before, is what keeps the value inside one argument.
func substituteGitArgs(input string, values [][2]string) ([]string, error) {
	args, err := splitGitArgs(input)
	if err != nil {
		return nil, err
	}
	for i, arg := range args {
		for _, v := range values {
			arg = strings.ReplaceAll(arg, "${"+v[0]+"}", v[1])
		}
		args[i] = arg
	}
	return args, nil
}

// customCommandScript renders the script a shell custom command runs: one
// prefix line assigning every placeholder value to an exported variable,
// then the user's script with each ${name} rewritten to the variable's
// expansion. The values pass through git.ShellQuote exactly once, in the
// assignments — never into the script text — so whatever bytes a value
// carries, the shell parses them as one quoted word of one assignment, and
// the script's own expansions are the only place the value is read.
func customCommandScript(userScript string, values [][2]string) string {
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

// substituteForDisplay renders the script text the confirmation dialog
// shows: every placeholder replaced by its value, byte for byte. It is only
// a display — the run never parses this text.
func substituteForDisplay(userScript string, values [][2]string) string {
	out := userScript
	for _, v := range values {
		out = strings.ReplaceAll(out, "${"+v[0]+"}", v[1])
	}
	return out
}

// placeholderHelp is the hint line under the command field of the settings
// form: the placeholders the chosen target offers.
func placeholderHelp(target string) string {
	vars := customCommandTargetVars(target)
	if len(vars) == 0 {
		return ""
	}
	tokens := make([]string, len(vars))
	for i, v := range vars {
		tokens[i] = "${" + v + "}"
	}
	return "Placeholders: " + strings.Join(tokens, " ")
}
