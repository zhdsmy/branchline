package app

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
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

// substituteGitArgs renders the argument vector of a Git custom command:
// the line splits first, then each placeholder inside each argument takes
// its value byte for byte in a single pass, so spaces, quotes, metacharacters
// or placeholder-shaped text in a value never leave or re-split the argument
// they landed in and are never substituted a second time. Substituting after
// the split, never before, is what keeps the value inside one argument.
func substituteGitArgs(input string, values [][2]string) ([]string, error) {
	args, err := splitGitArgs(input)
	if err != nil {
		return nil, err
	}
	r := placeholderReplacer(values)
	for i, arg := range args {
		args[i] = r.Replace(arg)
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
// shows: every placeholder replaced by its value in a single pass, byte for
// byte. It is only a display — the run never parses this text.
func substituteForDisplay(userScript string, values [][2]string) string {
	return placeholderReplacer(values).Replace(userScript)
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

// customCommandUIState is the per-app state of running custom commands: the
// confirmation dialog's draft, with the whole command as it showed when the
// dialog opened, the placeholder values captured when the menu item was
// chosen, and the rendered command the dialog shows. The output dialog's
// copy of a finished run joins them: its status line, its output truncated
// for display, and the count of bytes the truncation cut off.
type customCommandUIState struct {
	repoGen uint64

	confirmOpen    bool
	confirmCmd     store.CustomCommand
	confirmValues  [][2]string
	confirmDisplay string

	outputOpen    bool
	outputName    string
	outputStatus  string
	outputBody    string
	outputDropped int
}

// customCommandUI returns the app's custom command state, creating it on
// first use and discarding an open confirmation when the repository
// generation moved past it: a switch or close makes the captured target and
// values meaningless, so nothing of the previous repository carries over.
func customCommandUI(a *app) *customCommandUIState {
	st := featureState(a, func() *customCommandUIState { return &customCommandUIState{} })
	if gen := a.session.Generation(); st.repoGen != gen {
		st.repoGen = gen
		st.confirmOpen = false
		st.confirmCmd = store.CustomCommand{}
		st.confirmValues = nil
		st.confirmDisplay = ""
		st.outputOpen = false
		st.outputName = ""
		st.outputStatus = ""
		st.outputBody = ""
		st.outputDropped = 0
	}
	return st
}

// customCommandsForTarget filters the stored commands to the ones this step
// supports for the target, in the order the settings hold them.
func customCommandsForTarget(cmds []store.CustomCommand, target string) []store.CustomCommand {
	var out []store.CustomCommand
	for _, cmd := range cmds {
		if commandSupported(cmd) && commandTargetOf(cmd.Target) == target {
			out = append(out, cmd)
		}
	}
	return out
}

// findCustomCommand looks the command up again by name and target, the way a
// menu choice must before running: the settings page edits the same list the
// menu reads, and a command renamed, retargeted or deleted between the click
// and the run must never execute.
func findCustomCommand(cmds []store.CustomCommand, target, name string) (store.CustomCommand, bool) {
	for _, cmd := range customCommandsForTarget(cmds, target) {
		if cmd.Name == name {
			return cmd, true
		}
	}
	return store.CustomCommand{}, false
}

// customCommandValues assembles the placeholder values of one target object,
// in the order customCommandTargetVars fixes: the commit's hash for a commit,
// the branch's name, ref and hash for a branch, and the repository's
// top-level path as it is stored for both.
func customCommandValues(target, repoPath, branchName, branchRef, sha string) [][2]string {
	return customCommandValuesFromMap(target, map[string]string{
		"branch": branchName,
		"ref":    branchRef,
		"sha":    sha,
		"repo":   repoPath,
	})
}

// customCommandValuesFromMap orders the given placeholder values in the
// order customCommandTargetVars fixes for the target, dropping the entries
// the target does not offer.
func customCommandValuesFromMap(target string, vals map[string]string) [][2]string {
	vars := customCommandTargetVars(target)
	out := make([][2]string, 0, len(vars))
	for _, name := range vars {
		out = append(out, [2]string{name, vals[name]})
	}
	return out
}

// customCommandMenuItems adds the Custom Commands submenu to the context
// menu of a commit or a local branch, behind a separator: the supported
// commands of the target in the order the settings hold them, or nothing at
// all when the target has none. The items disable while a write is in flight
// or the repository never loaded, exactly like the write operations beside
// them. values are the placeholders of the object the menu opened on,
// captured by the caller on the UI thread.
func (a *app) customCommandMenuItems(m *ui.Menu, target string, values [][2]string) {
	cmds := customCommandsForTarget(a.store.Settings().Commands, target)
	if len(cmds) == 0 {
		return
	}
	m.Separator()
	disabled := a.session.Busy() || !a.session.Loaded()
	m.Submenu("Custom Commands", func(sub *ui.Menu) {
		for _, cmd := range cmds {
			name := cmd.Name
			if sub.Item(name).Disabled(disabled).Chosen() {
				a.customCommandChosen(target, name, values)
			}
		}
	})
}

// customCommandCommitMenuItems adds the Custom Commands submenu to the
// context menu of the commit cm: the commit's own hash and the repository's
// path are its placeholders.
func (a *app) customCommandCommitMenuItems(m *ui.Menu, cm git.Commit) {
	values := customCommandValues("commit", a.session.Meta().Path, "", "", cm.Hash)
	a.customCommandMenuItems(m, "commit", values)
}

// customCommandBranchMenuItems adds the Custom Commands submenu to the
// context menu of the local branch br: its short name, its full ref and the
// commit it points at are its placeholders.
func (a *app) customCommandBranchMenuItems(m *ui.Menu, br git.Branch) {
	values := customCommandValues("branch", a.session.Meta().Path, br.Name, br.FullName, br.Hash)
	a.customCommandMenuItems(m, "branch", values)
}

// customCommandTagMenuItems adds the Custom Commands submenu to the context
// menu of the tag: its name, its full ref and the commit it points at are
// its placeholders. The hash the scan peeled is the commit an annotated tag
// names, never the tag object — the target's ${sha} is the commit either
// way.
func (a *app) customCommandTagMenuItems(m *ui.Menu, tag git.Tag) {
	values := customCommandValuesFromMap("tag", map[string]string{
		"tag":  tag.Name,
		"ref":  "refs/tags/" + tag.Name,
		"sha":  tag.Hash,
		"repo": a.session.Meta().Path,
	})
	a.customCommandMenuItems(m, "tag", values)
}

// customCommandStashMenuItems adds the Custom Commands submenu to the
// context menu of the stash entry s: its reflog name, its commit and the
// repository's path are its placeholders. The reflog name is positional —
// a newer stash moves every position behind it — so the run re-verifies it
// still names the same entry before anything executes.
func (a *app) customCommandStashMenuItems(m *ui.Menu, s git.Stash) {
	values := customCommandValuesFromMap("stash", map[string]string{
		"stash": s.Name,
		"sha":   s.Hash,
		"repo":  a.session.Meta().Path,
	})
	a.customCommandMenuItems(m, "stash", values)
}

// customCommandChosen is what choosing one item of the submenu does. A
// command that asks first opens the confirmation with the rendered command,
// the whole command stored with it; any other runs at once, looking the
// command up again by name and target when it goes, because the settings
// can change between the click and the write.
func (a *app) customCommandChosen(target, name string, values [][2]string) {
	cmd, ok := findCustomCommand(a.store.Settings().Commands, target, name)
	if !ok {
		return
	}
	if !cmd.Confirm {
		a.runCustomCommand(target, name, values)
		return
	}
	st := customCommandUI(a)
	st.confirmOpen = true
	st.confirmCmd = cmd
	st.confirmValues = append([][2]string(nil), values...)
	st.confirmDisplay = customCommandDisplayText(cmd, values)
}

// customCommandDisplayText renders the command the confirmation dialog
// shows: a Git command as git followed by its substituted arguments, each
// quoted as a shell would print it, and a shell script as the user's own
// text with the placeholders replaced by their values — a display alone,
// never what runs.
func customCommandDisplayText(cmd store.CustomCommand, values [][2]string) string {
	if commandKindOf(cmd.Kind) == "bash" {
		return substituteForDisplay(cmd.Command, values)
	}
	args, err := substituteGitArgs(cmd.Command, values)
	if err != nil {
		return "git " + cmd.Command
	}
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = git.ShellQuote(arg)
	}
	return "git " + strings.Join(quoted, " ")
}

// runCustomCommand runs the command through the session's write path. The
// settings answer its lookup again here, on the UI thread just before the
// write starts — a command renamed, retargeted or deleted between the click
// and the run never executes. The fresh content is what runs: a menu choice
// is one click, and the command the menu offered is the current one.
func (a *app) runCustomCommand(target, name string, values [][2]string) {
	cmd, ok := findCustomCommand(a.store.Settings().Commands, target, name)
	if !ok {
		return
	}
	a.executeCustomCommand(cmd, cmd.ShowOutput, values)
}

// verifyCustomCommandUnchanged compares the command the confirmation dialog
// stored at its opening with the settings as they are now. The command still
// standing under its name and target with the same kind and the same text is
// unchanged, even if its flags moved — the confirmation itself or the
// output choice are not part of what the dialog showed.
func verifyCustomCommandUnchanged(cmds []store.CustomCommand, stored store.CustomCommand) (store.CustomCommand, bool) {
	target := commandTargetOf(stored.Target)
	cmd, ok := findCustomCommand(cmds, target, stored.Name)
	if !ok {
		return store.CustomCommand{}, false
	}
	if commandKindOf(cmd.Kind) != commandKindOf(stored.Kind) || cmd.Command != stored.Command {
		return store.CustomCommand{}, false
	}
	return cmd, true
}

const (
	// customCommandStashVerifyScope is the single sessionRead scope used for
	// pre-write stash position checks. Because writes are serialized anyway,
	// a newer stash command click supersedes an in-flight pre-check cleanly
	// instead of growing s.readSeq without bound.
	customCommandStashVerifyScope = "custom-command-stash-verify"

	// customCommandBusyToast explains why a custom command did not start when
	// another write already holds the session's busy gate.
	customCommandBusyToast = "Another operation is running. Choose the command again."
)

// executeCustomCommand runs one captured command through the session's write
// path: a Git command goes to repo.Output argument by argument, a shell
// script to repo.Script behind its export prefix, and the activity entry
// carries the command's name. What the command printed is collected either
// way: a command showing its output opens the output dialog when the write
// ends, success or failure, where a failure's standard error joins the
// standard output; any other success toasts and any failure surfaces as
// every write failure does.
//
// A stash command verifies the reflog position the menu captured still
// resolves to the same entry, because a newer stash or a drop moves every
// position behind it: a moved position means the values belong to another
// entry, and nothing of the command runs. The verification runs in two
// layers: a read ahead of the write refuses the common case with a toast
// alone — no write starts, no activity entry is recorded, and an earlier
// action error stays untouched — and the write worker re-checks the position
// serialized against other writes so a shift between the read and the write
// still refuses before the command executes.
func (a *app) executeCustomCommand(cmd store.CustomCommand, showOutput bool, values [][2]string) {
	if commandTargetOf(cmd.Target) == "stash" {
		cmdCopy := cmd
		vals := append([][2]string(nil), values...)
		sessionRead(a.session, customCommandStashVerifyScope, func(repo *git.Repo) (struct{}, error) {
			return struct{}{}, verifyStashPositionUnmoved(repo, vals)
		}, func(_ struct{}, err error) {
			if err != nil {
				a.toast = errStashPositionMoved.Error()
				// The list the user sees moves with the position: the same
				// refresh a write's completion would run.
				a.session.Reload()
				return
			}
			a.executeCustomCommandWrite(cmdCopy, showOutput, vals)
		})
		return
	}
	a.executeCustomCommandWrite(cmd, showOutput, values)
}

// executeCustomCommandWrite is the write of executeCustomCommand: the
// command through the session's write path, its output collected for the
// output dialog or the success toast. Stash commands re-verify their reflog
// position inside the serialized write worker as a second line of defense.
func (a *app) executeCustomCommandWrite(cmd store.CustomCommand, showOutput bool, values [][2]string) {
	name := cmd.Name
	line := cmd.Command
	kind := commandKindOf(cmd.Kind)
	target := commandTargetOf(cmd.Target)
	vals := append([][2]string(nil), values...)
	// res carries what the command printed from the worker to the completion.
	// The worker writes it before the completion is posted, and the queue
	// runs the completion after — one direction, never concurrent.
	res := &customCommandResult{}
	if !a.session.doThen(name, func(repo *git.Repo) error {
		if target == "stash" {
			if err := verifyStashPositionUnmoved(repo, vals); err != nil {
				return err
			}
		}
		if kind == "bash" {
			out, err := repo.Script(customCommandScript(line, vals))
			res.stdout = out
			return err
		}
		args, err := substituteGitArgs(line, vals)
		if err != nil {
			return err
		}
		out, runErr := repo.Output(args...)
		res.stdout = out
		return runErr
	}, func(err error) {
		if errors.Is(err, errStashPositionMoved) {
			a.toast = errStashPositionMoved.Error()
			return
		}
		if showOutput {
			st := customCommandUI(a)
			st.outputOpen = true
			st.outputName = name
			status := "Finished."
			if err != nil {
				// The status line carries only the first line of the redacted
				// error so multi-line stderr never pushes the scroll and
				// buttons out of the dialog; the full stderr joins the output
				// body below.
				status = customCommandFailureStatus(err)
			}
			st.outputStatus = status
			full := res.stdout
			if err != nil {
				if stderr := stderrOfError(err); stderr != "" {
					if full != "" && !strings.HasSuffix(full, "\n") {
						full += "\n"
					}
					full += stderr
				}
			}
			shown, dropped := truncateCustomCommandOutput(full)
			st.outputBody = shown
			st.outputDropped = dropped
			return
		}
		if err == nil {
			a.toast = name + " finished"
		}
	}) {
		if a.session.Busy() {
			a.toast = customCommandBusyToast
		}
	}
}

// customCommandResult carries the standard output of one custom command run
// out of its worker. The write path orders the worker before the completion
// callback, so no synchronization beyond theirs is needed.
type customCommandResult struct {
	stdout string
}

// customCommandStatusErrorMaxBytes bounds a single-line error inside the
// output dialog's status row so an unbounded single-line stderr never stalls
// layout; the complete stderr stays in the scrollable body below.
const customCommandStatusErrorMaxBytes = 512

// customCommandFailureStatus formats the one-line failure status of the output
// dialog: "Failed." followed by the first non-empty line of the redacted error.
func customCommandFailureStatus(err error) string {
	redacted := git.RedactText(err.Error())
	line := ""
	for _, part := range strings.FieldsFunc(redacted, func(r rune) bool { return r == '\r' || r == '\n' }) {
		if s := strings.TrimSpace(part); s != "" {
			line = s
			break
		}
	}
	if line == "" {
		return "Failed."
	}
	if len(line) > customCommandStatusErrorMaxBytes {
		cut := utf8BoundaryCut(line, customCommandStatusErrorMaxBytes)
		line = line[:cut] + "…"
	}
	return "Failed. " + line
}

// stderrOfError reads the standard error of a failed git command, empty for
// any other error.
func stderrOfError(err error) string {
	var ge *git.Error
	if errors.As(err, &ge) {
		return strings.TrimSpace(ge.Stderr)
	}
	return ""
}

// errStashPositionMoved is the refusal of a stash command whose reflog
// position no longer resolves to the entry the menu captured: the stash list
// moved after the menu opened, and running the values of the old entry
// against the new one would act on something the user never chose.
var errStashPositionMoved = errors.New("The stash list changed after the menu opened. Choose the command again.")

// verifyStashPositionUnmoved re-reads the reflog position the values were
// captured at and refuses the run when it no longer names the same entry.
// A failed read means the position is unverifiable, which is a move the
// command must not run behind either.
func verifyStashPositionUnmoved(repo *git.Repo, values [][2]string) error {
	stash := ""
	sha := ""
	for _, v := range values {
		switch v[0] {
		case "stash":
			stash = v[1]
		case "sha":
			sha = v[1]
		}
	}
	if stash == "" || sha == "" {
		return errStashPositionMoved
	}
	out, err := repo.Output("rev-parse", "--verify", stash)
	if err != nil || strings.TrimSpace(out) != sha {
		return errStashPositionMoved
	}
	return nil
}

// customCommandModals mounts the confirmation and output dialogs of the
// custom commands — the composition point refsSidebar calls on every frame.
// The confirmation names the command and shows the rendered command in
// monospace; Cancel runs nothing, Run is the one way through. What Run runs
// is the copy the dialog stored when it opened: the settings are checked
// again at the click, and a command renamed, retargeted, rewritten or
// deleted while the dialog waited never runs — the dialog closes with an
// explanation instead. A command only reflagged in the meantime is still
// the one the dialog showed, and the fresh flags apply.
func (a *app) customCommandModals(c *ui.Context) {
	a.customCommandOutputDialog(c)
	a.customCommandConfirmDialog(c)
}

// customCommandConfirmDialog mounts the confirmation dialog of a custom
// command. It names the command and shows the rendered command in monospace;
// Cancel runs nothing, Run is the one way through.
func (a *app) customCommandConfirmDialog(c *ui.Context) {
	p := a.pal
	st := customCommandUI(a)
	if !st.confirmOpen {
		return
	}
	cmd := st.confirmCmd
	values := append([][2]string(nil), st.confirmValues...)
	dismissed, cancelled, confirmed := dialogFrame(c, p, "custom-command-confirm", &st.confirmOpen, `Run "`+cmd.Name+`"?`, 480, func() {
		ui.Text(c, st.confirmDisplay).Font("monospace").FontSize(12).TextColor(p.text).MaxWidth(444)
	},
		dialogAction{key: "custom-command-cancel", text: "Cancel", label: "Cancel"},
		// The command is arbitrary and the dialog exists because the user
		// asked to be asked: Run follows the destructive rules, so the dialog
		// opens with the focus on Cancel and Enter and Space only cancel.
		dialogAction{key: "custom-command-run", text: "Run", label: "Run", destructive: true})
	if confirmed {
		st.confirmOpen = false
		fresh, ok := verifyCustomCommandUnchanged(a.store.Settings().Commands, cmd)
		if !ok {
			a.toast = `"` + cmd.Name + `" changed after this dialog opened. Choose it again to run the new version.`
			return
		}
		a.executeCustomCommand(cmd, fresh.ShowOutput, values)
	}
	if cancelled || dismissed {
		st.confirmOpen = false
	}
}
