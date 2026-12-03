package git

import (
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strings"
)

// ErrTrackerRulesChanged says the clone-local issue tracker rules no longer
// match what the caller read, so writing would overwrite someone else's edit.
var ErrTrackerRulesChanged = errors.New("the issue tracker rules changed since they were read")

// ErrTrackerRulesInvalid says the rules to write hold characters git
// configuration values cannot hold.
var ErrTrackerRulesInvalid = errors.New("the issue tracker rules hold control characters")

// trackerConfigScript builds the shell fragment reading the issuetracker
// keys of the file $f names, strictly: git answers a file it cannot read
// with the same exit code as a file without matching keys, and only the
// warning on standard error tells them apart. The fragment exits the script
// with an error whenever the read is suspect — a damaged file, an
// inaccessible one, anything on standard error, an exit code neither empty
// nor missing — and otherwise prints what git config printed, nothing for
// a missing file or one without issuetracker keys.
//
// The standard-error capture is the descriptor juggle the capture of one
// stream while passing the other through takes: with 3 a copy of the
// script's own standard output, 2>&1 sends the command's standard error
// into the command substitution the shell is already collecting, and 1>&3
// then sends its standard output to the script's.
const trackerConfigScript = `exec 3>&1; err=$(git config -f "$f" -z --get-regexp '^issuetracker\.' 2>&1 1>&3); rc=$?; exec 3>&-; if [ -n "$err" ]; then printf '%s\n' "$err" >&2; exit 1; fi; if [ "$rc" -ne 0 ] && [ "$rc" -ne 1 ]; then printf 'git config exited %s reading the issue tracker file\n' "$rc" >&2; exit 1; fi`

// TrackerRulesStrict reads the clone-local issue tracker rules — the ones
// the repository's own issuetracker file of the git directory holds — with
// the strictness the overwrite-protected write needs: a damaged or
// inaccessible file is an error, never the empty answer of a missing one.
// The read is a single command of two steps, so the repository on a server
// reads it there in one round trip.
func (r *Repo) TrackerRulesStrict() ([]TrackerRule, error) {
	script := `f=$(git rev-parse --git-path issuetracker) || exit 1; if [ -e "$f" ] || [ -L "$f" ]; then if [ ! -f "$f" ]; then printf '%s\n' "the issue tracker file is not a regular file" >&2; exit 1; fi; ` + trackerConfigScript + `; fi; exit 0`
	out, err := r.run(quick, "-c", "alias.branchlinescript=!"+script, "branchlinescript")
	if err != nil {
		return nil, err
	}
	return parseTrackerRules(string(out)), nil
}

// SharedTrackerRules reads the rules of the working tree's .issuetracker —
// the ones committed with the repository for every clone to share. A symlink
// or anything that is not a regular file answers empty: the rules of a
// symlink's target are never followed, exactly what a file committed into
// another user's clone must never cause. Includes are not read, and as with
// the clone-local read a damaged or inaccessible file is an error rather
// than no rules.
func (r *Repo) SharedTrackerRules() ([]TrackerRule, error) {
	script := `f=.issuetracker; if [ -L "$f" ]; then exit 0; fi; if [ -e "$f" ]; then if [ ! -f "$f" ]; then exit 0; fi; ` + trackerConfigScript + `; fi; exit 0`
	out, err := r.run(quick, "-c", "alias.branchlinescript=!"+script, "branchlinescript")
	if err != nil {
		return nil, err
	}
	return parseTrackerRules(string(out)), nil
}

// readTrackerFileRaw reads the exact bytes of the clone-local issuetracker
// file. The booleans report whether the file exists at all; a file that is
// not a regular file is an error, since replacing it would not preserve
// what the user has. The read goes where the repository's git runs, so a
// repository on a server reads its file there.
func (r *Repo) readTrackerFileRaw() (content string, exists bool, err error) {
	script := `f=$(git rev-parse --git-path issuetracker) || exit 1; if [ -f "$f" ]; then echo yes; cat -- "$f"; elif [ -e "$f" ] || [ -L "$f" ]; then printf '%s\n' "the issue tracker file is not a regular file" >&2; exit 1; else echo no; fi`
	out, err := r.Script(script)
	if err != nil {
		return "", false, err
	}
	marker, text, found := strings.Cut(out, "\n")
	if !found {
		marker = out
	}
	switch marker {
	case "yes":
		return text, true, nil
	case "no":
		return "", false, nil
	default:
		return "", false, fmt.Errorf("cannot tell whether the issue tracker file exists")
	}
}

// trackerConfigValue renders value as a git configuration value on one
// line: backslashes and quotes are always escaped — both parse as escapes
// quoted or not — and the value is quoted whenever quoting changes what it
// means: empty, leading or trailing whitespace, or a comment starter inside.
// Control characters other than tab never arrive here: the write rejects
// them first, and tab itself needs no escaping inside quotes.
func trackerConfigValue(value string) string {
	v := strings.ReplaceAll(value, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	quote := v == "" || strings.TrimSpace(v) != v || strings.ContainsAny(v, "#;")
	if quote {
		return `"` + v + `"`
	}
	return v
}

// trackerConfigName renders name as the subsection of an issuetracker
// section header: quotes and backslashes escaped inside the quotes.
func trackerConfigName(name string) string {
	n := strings.ReplaceAll(name, `\`, `\\`)
	n = strings.ReplaceAll(n, `"`, `\"`)
	return `"` + n + `"`
}

// parseSectionHeader reports whether line opens a git configuration section,
// whether that section is issuetracker, and the slice of line after the
// closing bracket (for trailing comments or an inline entry). Git headers
// are the canonical [issuetracker "name"] and the deprecated
// [issuetracker.name] form; the section word is case-insensitive, the
// subsection is not. A closing bracket inside a quoted subsection name
// never ends the header early.
func parseSectionHeader(line string) (issuetracker bool, isHeader bool, rest string) {
	s := strings.TrimLeft(line, " \t")
	if len(s) < 2 || s[0] != '[' {
		return false, false, ""
	}
	inQuote := false
	end := -1
	for i := 1; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inQuote = false
			}
			continue
		}
		if c == '"' {
			inQuote = true
			continue
		}
		if c == ']' {
			end = i
			break
		}
	}
	if end < 0 {
		return false, true, "" // a broken header still starts a section for git
	}
	inner := s[1:end]
	rest = s[end+1:]
	if q := strings.IndexByte(inner, '"'); q >= 0 {
		return strings.EqualFold(strings.TrimSpace(inner[:q]), "issuetracker"), true, rest
	}
	if dot := strings.IndexByte(inner, '.'); dot >= 0 {
		return strings.EqualFold(strings.TrimSpace(inner[:dot]), "issuetracker"), true, rest
	}
	return strings.EqualFold(strings.TrimSpace(inner), "issuetracker"), true, rest
}

// stripTrackerSections removes the issuetracker sections of git
// configuration text: from a line that opens an issuetracker section up to
// but not including the next section header. Everything else is copied
// byte for byte. Continuation lines — an entry line ending in an unescaped
// backslash outside comments — are tracked so a continued value looking
// like a section header never opens or closes a section, while a comment
// ending in a backslash never swallows the following section header.
func stripTrackerSections(content string) string {
	var out strings.Builder
	inTracker := false
	continued := false
	inQuote := false
	for len(content) > 0 {
		var line string
		if i := strings.IndexByte(content, '\n'); i >= 0 {
			line, content = content[:i+1], content[i+1:]
		} else {
			line, content = content, ""
		}
		body := strings.TrimRight(line, "\n")
		body = strings.TrimSuffix(body, "\r")
		if continued {
			// The continuation of an earlier entry: never a header, and part
			// of whatever section the entry started in.
			if !inTracker {
				out.WriteString(line)
			}
			inQuote, continued = scanLineContinuation(body, inQuote)
			continue
		}
		if issuetracker, isHeader, rest := parseSectionHeader(body); isHeader {
			inTracker = issuetracker
			if !inTracker {
				out.WriteString(line)
			}
			inQuote, continued = scanLineContinuation(rest, false)
			continue
		}
		if !inTracker {
			out.WriteString(line)
		}
		inQuote, continued = scanLineContinuation(body, false)
	}
	return out.String()
}

// scanLineContinuation scans one line (or the remainder after a section
// header) for git configuration line continuation: an unescaped trailing
// backslash outside comments continues onto the next line, carrying whether
// a double-quoted value is open across the break. Comments (# or ; outside
// double quotes) end the line and never continue.
func scanLineContinuation(s string, inQuote bool) (nextInQuote bool, continued bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			if i+1 == len(s) {
				return inQuote, true
			}
			i++
			continue
		}
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (c == '#' || c == ';') {
			return false, false
		}
	}
	return false, false
}

// renderTrackerSections renders rules as git configuration sections, one
// [issuetracker "name"] per rule with its regex and url keys.
func renderTrackerSections(rules []TrackerRule) string {
	var out strings.Builder
	for _, rule := range rules {
		out.WriteString("[issuetracker " + trackerConfigName(rule.Name) + "]\n")
		out.WriteString("\tregex = " + trackerConfigValue(rule.Regex) + "\n")
		out.WriteString("\turl = " + trackerConfigValue(rule.URL) + "\n")
	}
	return out.String()
}

// assignTrackerNames fills the empty names of next: a rule unchanged since
// the live read — same pattern, same URL — keeps the name it had, and every
// other rule is named rule-N with the first N nothing else uses. Names are
// a file detail only; the interface never shows them. A name a second rule
// would repeat is regenerated for the later occurrence, so two rules never
// merge into one subsection of the file.
func assignTrackerNames(next, live []TrackerRule) []TrackerRule {
	// Live names by content: a rule surviving unchanged keeps its name even
	// when the caller's rows carry none.
	liveNames := map[string]string{}
	for _, l := range live {
		liveNames[l.Regex+"\x00"+l.URL] = l.Name
	}
	used := map[string]bool{}
	out := make([]TrackerRule, len(next))
	for i, rule := range next {
		name := strings.TrimSpace(rule.Name)
		if name == "" {
			name = liveNames[rule.Regex+"\x00"+rule.URL]
		}
		if name == "" || used[name] {
			for n := 1; ; n++ {
				candidate := fmt.Sprintf("rule-%d", n)
				if !used[candidate] {
					name = candidate
					break
				}
			}
		}
		used[name] = true
		out[i] = rule
		out[i].Name = name
	}
	return out
}

// SafeSetTrackerRules replaces the clone-local issue tracker rules — never
// the shared .issuetracker of the working tree — without ever overwriting
// data blindly, as SafeSetLocalIdentity does for the commit identity:
//
//   - readErr is the error of the read the caller based next and expected
//     on; when it is not nil nothing is written.
//   - A name, pattern or URL holding a character git configuration cannot
//     store is rejected before any write.
//   - The live rules are re-read strictly just before writing; a failed
//     read, or live rules different from expected, refuses the write with
//     ErrTrackerRulesChanged or the read error, and nothing changes.
//   - Rules already in place write nothing at all.
//
// The write itself is atomic: the new file is built in a uniquely named
// temporary file of the same directory — every byte outside the
// issuetracker sections of the existing file carried over unchanged — and
// one move replaces the target. A failure anywhere leaves the original
// file untouched and the temporary file removed. On a repository over SSH
// every step runs on the server, exactly where the file lives.
func (r *Repo) SafeSetTrackerRules(next, expected []TrackerRule, readErr error) error {
	if readErr != nil {
		return fmt.Errorf("not writing the issue tracker rules after their read failed: %w", readErr)
	}
	for _, rule := range next {
		if strings.ContainsAny(rule.Name, "\x00\r\n") ||
			strings.ContainsAny(rule.Regex, "\x00\r\n") ||
			strings.ContainsAny(rule.URL, "\x00\r\n") {
			return ErrTrackerRulesInvalid
		}
	}
	live, err := r.TrackerRulesStrict()
	if err != nil {
		return fmt.Errorf("not writing the issue tracker rules after their re-read failed: %w", err)
	}
	if !trackerRulesEqual(live, expected) {
		return fmt.Errorf("%w: read %s, now %s", ErrTrackerRulesChanged, trackerRulesSummary(expected), trackerRulesSummary(live))
	}
	named := assignTrackerNames(next, live)
	if trackerRulesEqual(named, live) {
		return nil
	}

	content, exists, err := r.readTrackerFileRaw()
	if err != nil {
		return fmt.Errorf("not writing the issue tracker rules after their file read failed: %w", err)
	}
	kept := ""
	if exists {
		kept = stripTrackerSections(content)
	}
	body := kept
	if sections := renderTrackerSections(named); sections != "" {
		if body != "" && !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		body += sections
	}
	// A transformation producing exactly the bytes already there writes
	// nothing — clearing the rules of a file that has none, say, never
	// creates the file.
	if exists && body == content {
		return nil
	}

	// The write runs in two commands so a failure of either is reported
	// exactly where it happens: the first builds the replacement in a
	// uniquely named temporary file of the same directory, the second moves
	// it over the target — the only atomic replacement the same directory
	// allows. The move first compares the live file byte for byte with what
	// the replacement was built from: an edit touching only the comments or
	// other sections after the re-read — invisible to the rule comparison —
	// refuses the move instead of being silently lost, and even a racing
	// edit inside the write itself loses to the comparison. Anything failing
	// leaves the original file as it is, and the cleanup removes the
	// temporary file.
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	writeScript := `f=$(git rev-parse --git-path issuetracker) || exit 1; d=$(dirname -- "$f") || exit 1; t=$(mktemp "$d/branchline-tmp.XXXXXX") || exit 1; printf '%s' ` + ShellQuote(enc) + ` | (base64 -d 2>/dev/null || base64 -D) > "$t" || { rm -f -- "$t"; exit 1; }; printf '%s\n' "$t"`
	tmp, err := r.Script(writeScript)
	if err != nil {
		return fmt.Errorf("writing the issue tracker rules: %w", err)
	}
	tmp = strings.TrimRight(tmp, "\r\n")
	// The byte comparison rides the move: what the file held at the read
	// travels base64-encoded — whitespace-free after tr strips the wrapping
	// GNU base64 emits — and the live file must still be a readable regular
	// file encoding to exactly it. The ":OK" sentinel distinguishes a
	// genuinely empty file from a failed base64 read. A file that did not
	// exist must still not exist. Either refusing exits 3, and no move runs.
	wantEnc := base64.StdEncoding.EncodeToString([]byte(content))
	var guard string
	if exists {
		guard = `if [ ! -f "$f" ]; then printf '%s\n' 'the issue tracker file changed since it was read' >&2; exit 3; fi; cur=$({ base64 < "$f" 2>/dev/null && printf :OK; } | tr -d '\r\n'); if [ "$cur" != ` + ShellQuote(wantEnc+":OK") + ` ]; then printf '%s\n' 'the issue tracker file changed since it was read' >&2; exit 3; fi`
	} else {
		guard = `if [ -e "$f" ] || [ -L "$f" ]; then printf '%s\n' 'the issue tracker file appeared since it was read' >&2; exit 3; fi`
	}
	moveScript := `f=$(git rev-parse --git-path issuetracker) || exit 1; ` + guard + `; mv -- ` + ShellQuote(tmp) + ` "$f"`
	if _, err := r.Script(moveScript); err != nil {
		// The original file is untouched: the move never happened. The
		// temporary file must not remain.
		cleanScript := `rm -f -- ` + ShellQuote(tmp)
		_, cleanErr := r.Script(cleanScript)
		if ExitCode(err) == 3 {
			err = fmt.Errorf("%w: the file changed while the write was prepared", ErrTrackerRulesChanged)
		}
		if cleanErr != nil {
			return fmt.Errorf("writing the issue tracker rules: %w (and removing the temporary file %s failed too: %v)", err, path.Base(tmp), cleanErr)
		}
		return fmt.Errorf("writing the issue tracker rules: %w", err)
	}
	return nil
}

// trackerRulesEqual compares two rule lists exactly: name, pattern and URL
// of every rule in order.
func trackerRulesEqual(a, b []TrackerRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// trackerRulesSummary describes rules for the conflict error: how many and
// their names, never their content — a URL can carry a credential.
func trackerRulesSummary(rules []TrackerRule) string {
	if len(rules) == 0 {
		return "no rules"
	}
	names := make([]string, len(rules))
	for i, rule := range rules {
		names[i] = rule.Name
	}
	return fmt.Sprintf("%d rule(s) %s", len(rules), strings.Join(names, ", "))
}
