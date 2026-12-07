package git

import (
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ErrNoGPG says gpg is not installed where the repository's git runs.
var ErrNoGPG = errors.New("GPG Tools are not installed")

// GPGKey is a secret key gpg can sign with.
type GPGKey struct {
	ID          string // the long key ID
	Fingerprint string
	User        string // the first user ID, as Name <email>
	Unusable    bool   // expired, revoked or disabled
}

// Label is how a key is listed: its user and ID.
func (k GPGKey) Label() string {
	if k.User == "" {
		return k.ID
	}
	return k.User + " (" + k.ID + ")"
}

// GPGKeys lists the secret keys of the gpg git signs with: gpg.program,
// or gpg. It runs where git runs, so a repository on a server lists the
// server's keys.
func (r *Repo) GPGKeys() ([]GPGKey, error) {
	out, err := r.Script(`p=$(git config gpg.program || echo gpg); command -v "$p" >/dev/null 2>&1 || exit 127; "$p" --batch --list-secret-keys --with-colons`)
	if err != nil {
		if ExitCode(err) == 127 || strings.Contains(err.Error(), "not found") {
			return nil, ErrNoGPG
		}
		return nil, err
	}
	return ParseGPGKeys(out), nil
}

// ParseGPGKeys reads gpg --list-secret-keys --with-colons.
func ParseGPGKeys(out string) []GPGKey {
	var keys []GPGKey
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), ":")
		if len(f) < 10 {
			continue
		}
		switch f[0] {
		case "sec":
			k := GPGKey{ID: f[4]}
			k.Unusable = strings.ContainsAny(f[1], "erd") || len(f) > 11 && strings.Contains(f[11], "D")
			keys = append(keys, k)
		case "fpr":
			if n := len(keys); n > 0 && keys[n-1].Fingerprint == "" {
				keys[n-1].Fingerprint = f[9]
			}
		case "uid":
			if n := len(keys); n > 0 && keys[n-1].User == "" {
				keys[n-1].User = strings.ReplaceAll(f[9], `\x3a`, ":")
			}
		}
	}
	return keys
}

// LocalUser returns the user.name and user.email of the repository's own
// configuration, empty when only the global one sets them.
func (r *Repo) LocalUser() (name, email string, err error) {
	get := func(key string) (string, error) {
		out, err := r.run(quick, "config", "--local", "--get", key)
		if ExitCode(err) == 1 {
			return "", nil
		}
		return strings.TrimSpace(string(out)), err
	}
	if name, err = get("user.name"); err != nil {
		return
	}
	email, err = get("user.email")
	return
}

// GlobalUser returns the user.name and user.email git uses outside the
// repository's own configuration.
func (r *Repo) GlobalUser() (name, email string) {
	get := func(key string) string {
		out, _ := r.run(quick, "config", "--global", "--get", key)
		return strings.TrimSpace(string(out))
	}
	return get("user.name"), get("user.email")
}

// SetLocalUser writes user.name and user.email in the repository's own
// configuration. An empty value is removed, so the global one shows again.
// The removal takes every value: a key the configuration holds twice
// answers a plain --unset with exit code 5 and keeps them all, which is
// exactly the "already gone" the code tolerates.
func (r *Repo) SetLocalUser(name, email string) error {
	for _, kv := range [][2]string{{"user.name", name}, {"user.email", email}} {
		var err error
		if v := strings.TrimSpace(kv[1]); v != "" {
			_, err = r.run(quick, "config", "--local", kv[0], v)
		} else {
			_, err = r.run(quick, "config", "--local", "--unset-all", kv[0])
			if ExitCode(err) == 5 {
				err = nil
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// CommitBoxConfig is what the commit box seeds itself from.
type CommitBoxConfig struct {
	Template    string // processed template text, as CommitTemplateText returns it
	TemplateErr error  // as CommitTemplateText returns it
	GPGSign     bool   // as CommitGPGSign returns it
}

// CommitBoxConfig reads the configuration the commit box seeds itself from
// — commit.template, core.commentChar and commit.gpgsign — with one
// invocation instead of the three the single readers would run, and answers
// exactly what they answer. The one read is a plain listing: anything it
// cannot answer the way the typed single reads do falls back to those
// reads, key by key. A value the boolean spelling does not cover, a
// template path expansion may rewrite, and the whole read failing are the
// fallback cases; everything else resolves in place.
func (r *Repo) CommitBoxConfig() CommitBoxConfig {
	out, err := r.run(quick, "config", "-z", "--get-regexp", `^(commit\.(template|gpgsign)|core\.commentchar)$`)
	if ExitCode(err) == 1 {
		return CommitBoxConfig{}
	}
	if err != nil {
		return r.commitBoxConfigFallback()
	}
	values := parseCommitBoxValues(string(out))

	var cfg CommitBoxConfig
	commentChar := "#"
	if cc, ok := values["core.commentchar"]; ok {
		commentChar = commentCharOf(cc.value)
	}

	template, templateSet := values["commit.template"]
	switch {
	case !templateSet:
		// No template.
	case template.needsFallback || !template.hasValue || templateNeedsTypedRead(template.value):
		cfg.Template, cfg.TemplateErr = r.CommitTemplateText()
	default:
		path := strings.TrimSpace(template.value)
		if path == "" {
			break
		}
		raw, readErr := r.readCommitTemplateFile(path)
		if readErr != nil {
			cfg.TemplateErr = readErr
			break
		}
		cfg.Template = StripCommitTemplate(raw, commentChar)
	}

	if sign, ok := values["commit.gpgsign"]; ok {
		switch {
		case sign.needsFallback:
			cfg.GPGSign = r.CommitGPGSign()
		case !sign.hasValue:
			cfg.GPGSign = true
		case isTrueConfigValue(sign.value):
			cfg.GPGSign = true
		case falseConfigValue(sign.value):
			// Not signing.
		default:
			cfg.GPGSign = r.CommitGPGSign()
		}
	}
	return cfg
}

// commitBoxConfigFallback answers through the single readers, for the cases
// the merged read cannot answer at all.
func (r *Repo) commitBoxConfigFallback() CommitBoxConfig {
	var out CommitBoxConfig
	out.Template, out.TemplateErr = r.CommitTemplateText()
	out.GPGSign = r.CommitGPGSign()
	return out
}

// commitBoxValue is one key of the merged commit box read: its final value,
// whether that value exists at all, and whether any earlier or final
// occurrence requires the typed single-key read. Typed reads (--path,
// --bool) validate every matching occurrence as git scans the configuration,
// so an earlier invalid or special value still fails --get even when a later
// occurrence is plain.
type commitBoxValue struct {
	value         string
	hasValue      bool
	needsFallback bool
}

// parseCommitBoxValues reads the -z get-regexp output of the commit box
// keys: NUL-separated records, each the key, a newline and the value, the
// newline missing on the valueless form. The final occurrence of a key
// wins, matching the order git prints the configuration in and the value
// --get would answer, while needsFallback stays sticky across occurrences
// for typed keys.
func parseCommitBoxValues(out string) map[string]commitBoxValue {
	values := map[string]commitBoxValue{}
	for _, record := range strings.Split(out, "\x00") {
		key, value, hasValue := strings.Cut(record, "\n")
		switch key {
		case "commit.template":
			prev := values[key]
			values[key] = commitBoxValue{
				value:         value,
				hasValue:      hasValue,
				needsFallback: prev.needsFallback || !hasValue || templateNeedsTypedRead(value),
			}
		case "commit.gpgsign":
			prev := values[key]
			values[key] = commitBoxValue{
				value:         value,
				hasValue:      hasValue,
				needsFallback: prev.needsFallback || (hasValue && !isTrueConfigValue(value) && !falseConfigValue(value)),
			}
		case "core.commentchar":
			values[key] = commitBoxValue{value: value, hasValue: hasValue}
		}
	}
	return values
}

// isTrueConfigValue reports whether value is one of the spellings git reads
// as a true boolean without arithmetic: the case-insensitive true, yes, on
// and 1. Other numeric spellings are true to git too, but only git's own
// parser knows which, so they are not for this spelling.
func isTrueConfigValue(value string) bool {
	switch strings.ToLower(value) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}

// templateNeedsTypedRead reports whether a commit.template value must go
// through the typed --path read: the forms that read expands or treats
// specially, which the plain listing answers verbatim. Everything else the
// listing answers exactly as --path would, whitespace trimming included.
func templateNeedsTypedRead(value string) bool {
	return strings.Contains(value, "~") || strings.Contains(value, "%(") || strings.Contains(value, ":(")
}

// commentCharOf interprets a core.commentChar value the way git's strip
// mode does: empty, auto and anything longer than one character mean '#'.
func commentCharOf(value string) string {
	ch := strings.TrimSpace(value)
	if ch == "" || strings.EqualFold(ch, "auto") || len([]rune(ch)) != 1 {
		return "#"
	}
	return ch
}

// commitTemplatePath is where git's commit.template points, empty when
// none is set.
func (r *Repo) commitTemplatePath() (string, error) {
	out, err := r.run(quick, "config", "--path", "--get", "commit.template")
	if ExitCode(err) == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// CommitTemplate returns the text of git's commit.template, empty when
// none is set.
func (r *Repo) CommitTemplate() (string, error) {
	path, err := r.commitTemplatePath()
	if err != nil || path == "" {
		return "", err
	}
	return r.Script("cat -- " + ShellQuote(path))
}

// commentChar reads the repository's core.commentChar: the single
// character comment lines of a commit template start with. Unset, auto
// and anything longer than one character mean '#', as git's strip mode
// treats them.
func (r *Repo) commentChar() string {
	out, err := r.run(quick, "config", "--get", "core.commentChar")
	if err != nil {
		return "#"
	}
	return commentCharOf(string(out))
}

// commitTemplateMaxBytes caps the size of a commit.template file read
// automatically when a repository opens. Reading at most one byte past this
// limit rejects oversized files instead of exhausting memory or truncating
// a template into the commit box.
const commitTemplateMaxBytes = 64 << 10

// StripCommitTemplate prepares a commit template for the commit message box:
// every line whose first character is commentChar — before any whitespace —
// goes out, and the blank lines at the end follow. Leading and internal
// blank lines stay so templates with an intentional blank subject line or
// section spacing remain editable; git's default cleanup still runs on
// commit. A template that only carries comments comes back empty.
func StripCommitTemplate(text, commentChar string) string {
	if commentChar == "" {
		commentChar = "#"
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, commentChar) {
			continue
		}
		lines = append(lines, line)
	}
	// A line of whitespace alone is blank, as git counts it: the trailing
	// run of them joins the real empty lines at the end.
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// readCommitTemplateFile reads a commit template file where git runs,
// under the quick timeout. Only a regular file (following symlinks, as
// test -f does) is opened: directories, FIFOs, devices and sockets fail
// immediately without blocking or exhausting memory. At most one byte past
// commitTemplateMaxBytes is read so oversized files fail fast instead of
// being truncated or loaded whole.
func (r *Repo) readCommitTemplateFile(path string) (string, error) {
	if strings.ContainsAny(path, "\x00\n\r") {
		return "", errors.New("commit template path contains control characters")
	}
	q := ShellQuote(path)
	limit := strconv.Itoa(commitTemplateMaxBytes + 1)
	script := `p=` + q + `; ` +
		`if [ -f "$p" ]; then head -c ` + limit + ` < "$p"; ` +
		`elif [ -e "$p" ]; then printf '%s: not a regular file\n' "$p" >&2; exit 1; ` +
		`else printf '%s: no such file\n' "$p" >&2; exit 1; fi`
	out, err := r.run(quick, "-c", "alias.branchlinescript=!"+script, "branchlinescript")
	if err != nil {
		return "", err
	}
	if len(out) > commitTemplateMaxBytes {
		return "", fmt.Errorf("commit template exceeds %d KiB limit", commitTemplateMaxBytes>>10)
	}
	return string(out), nil
}

// CommitTemplateText returns the text of git's commit.template processed
// for editing: comment lines removed, trailing blank lines removed. The
// three results are the empty string when no template is set, an error
// when the template is set but cannot be read, and the processed text
// otherwise. An empty result with no error means the template holds only
// comments, and there is nothing to seed the message with.
//
// A failing configuration lookup is not an error here: git itself could
// not say whether a template is set at all, so the answer is the same
// empty one an unset template gives. Only a template that is set and then
// cannot be read — a missing, unreadable, non-regular or oversized file —
// reports its error.
func (r *Repo) CommitTemplateText() (string, error) {
	path, err := r.commitTemplatePath()
	if err != nil || path == "" {
		return "", nil
	}
	raw, err := r.readCommitTemplateFile(path)
	if err != nil {
		return "", err
	}
	return StripCommitTemplate(raw, r.commentChar()), nil
}

// CommitGPGSign reports whether the repository's commit.gpgsign asks for
// signed commits. Unset and unreadable configurations answer false, as
// git does for any boolean it cannot read.
func (r *Repo) CommitGPGSign() bool {
	out, err := r.run(quick, "config", "--bool", "--get", "commit.gpgsign")
	if err != nil {
		return false
	}
	return isTrueConfigValue(strings.TrimSpace(string(out)))
}

// ReadFile returns a file of the working tree, relative to its top, or
// "" when it does not exist.
func (r *Repo) ReadFile(path string) (string, error) {
	if strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return "", fmt.Errorf("%s is outside the repository", path)
	}
	return r.Script("if [ -f " + ShellQuote(path) + " ]; then cat -- " + ShellQuote(path) + "; fi")
}

// TrackerRule is a bug tracker rule of an .issuetracker file: text
// matching Regex links to URL, where $1, $2… are the groups.
type TrackerRule struct {
	Name  string
	Regex string
	URL   string
}

// trackerFile is where rules are kept: .issuetracker at the top of the
// working tree is shared through the repository, .git/issuetracker is
// this clone's.
func (r *Repo) trackerFile(shared bool) (string, error) {
	if shared {
		return ".issuetracker", nil
	}
	out, err := r.run(quick, "rev-parse", "--git-path", "issuetracker")
	return strings.TrimSpace(string(out)), err
}

// TrackerRules reads the rules of one .issuetracker file.
func (r *Repo) TrackerRules(shared bool) ([]TrackerRule, error) {
	file, err := r.trackerFile(shared)
	if err != nil {
		return nil, err
	}
	out, err := r.run(quick, "config", "-f", file, "-z", "--get-regexp", `^issuetracker\.`)
	if ExitCode(err) == 1 || err != nil && strings.Contains(err.Error(), "No such file") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseTrackerRules(string(out)), nil
}

func parseTrackerRules(out string) []TrackerRule {
	byName := map[string]*TrackerRule{}
	var order []string
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if !strings.HasPrefix(key, "issuetracker.") {
			continue
		}
		key = strings.TrimPrefix(key, "issuetracker.")
		dot := strings.LastIndex(key, ".")
		if dot < 0 {
			continue
		}
		name, field := key[:dot], key[dot+1:]
		rule := byName[name]
		if rule == nil {
			rule = &TrackerRule{Name: name}
			byName[name] = rule
			order = append(order, name)
		}
		switch field {
		case "regex":
			rule.Regex = value
		case "url":
			rule.URL = value
		}
	}
	rules := make([]TrackerRule, 0, len(order))
	for _, name := range order {
		rules = append(rules, *byName[name])
	}
	return rules
}

// SetTrackerRules replaces the rules of one .issuetracker file. No rules
// leave an empty file.
func (r *Repo) SetTrackerRules(shared bool, rules []TrackerRule) error {
	file, err := r.trackerFile(shared)
	if err != nil {
		return err
	}
	old, err := r.TrackerRules(shared)
	if err != nil {
		return err
	}
	for _, rule := range old {
		if _, err := r.run(quick, "config", "-f", file, "--remove-section", "issuetracker."+rule.Name); err != nil && ExitCode(err) != 128 {
			return err
		}
	}
	seen := map[string]bool{}
	for _, rule := range rules {
		name := strings.TrimSpace(rule.Name)
		if name == "" || seen[name] || strings.ContainsAny(name, "\n\"\\") {
			return fmt.Errorf("bug tracker rule names must be unique and on one line: %q", rule.Name)
		}
		seen[name] = true
		for _, kv := range [][2]string{{"regex", rule.Regex}, {"url", rule.URL}} {
			if _, err := r.run(quick, "config", "-f", file, "issuetracker."+name+"."+kv[0], kv[1]); err != nil {
				return err
			}
		}
	}
	return nil
}

// lfsPathspec turns a .gitattributes pattern into a pathspec: one without
// a slash matches a name in any folder, as Git LFS reads it.
func lfsPathspec(pattern string) string {
	if strings.Contains(strings.TrimSuffix(pattern, "/"), "/") {
		return ":(glob)" + strings.TrimPrefix(pattern, "/")
	}
	return ":(glob)**/" + pattern
}

// LFSPatterns splits the patterns typed one per line, without blanks.
func LFSPatterns(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// LFSMatches lists the files of the working tree, tracked or not, that
// the patterns would put in Git LFS.
func (r *Repo) LFSMatches(patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	args := []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard", "--"}
	for _, p := range patterns {
		args = append(args, lfsPathspec(p))
	}
	out, err := r.run(quick, args...)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" && !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	sort.Strings(files)
	return files, nil
}

// LFSTrackAll records every pattern in .gitattributes with one git lfs
// track, and stages that file.
func (r *Repo) LFSTrackAll(patterns []string) error {
	if len(patterns) == 0 {
		return fmt.Errorf("a Git LFS pattern is empty")
	}
	if _, err := r.run(quick, append([]string{"lfs", "track", "--"}, patterns...)...); err != nil {
		return err
	}
	return r.Stage(".gitattributes")
}

// ReadGitFile returns a file of the repository's git folder, such as
// info/exclude, or "" when it does not exist.
func (r *Repo) ReadGitFile(name string) (string, error) {
	text, _, err := r.ReadGitFileExists(name)
	return text, err
}

// ReadGitFileExists reads a file of the repository's git folder. The boolean
// is false when that file does not exist. An existing empty file returns an
// empty string and true, which is distinct from a missing file or a read error.
func (r *Repo) ReadGitFileExists(name string) (string, bool, error) {
	if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
		return "", false, fmt.Errorf("%s is outside the git folder", name)
	}
	out, err := r.Script(`f=$(git rev-parse --git-path ` + ShellQuote(name) + `) && if [ -f "$f" ]; then echo yes; cat -- "$f"; else echo no; fi`)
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
		return "", false, fmt.Errorf("cannot tell whether %s exists", name)
	}
}

// PushCustomRefspecKey is where the push dialog remembers the custom
// remote branch last pushed to, in the repository's own git config.
const PushCustomRefspecKey = "branchline.pushLastCustomRefspec"

// LocalConfig returns a value of the repository's own configuration,
// empty when it is not set.
func (r *Repo) LocalConfig(key string) (string, error) {
	out, err := r.run(quick, "config", "--local", "--get", key)
	if ExitCode(err) == 1 {
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}

// SetLocalConfig writes a value in the repository's own configuration.
// An empty value removes the key.
func (r *Repo) SetLocalConfig(key, value string) error {
	if value = strings.TrimSpace(value); value == "" {
		_, err := r.run(quick, "config", "--local", "--unset-all", key)
		if ExitCode(err) == 5 {
			return nil
		}
		return err
	}
	_, err := r.run(quick, "config", "--local", key, value)
	return err
}

// WriteFile replaces a file of the working tree, creating its folders.
// The text travels base64 encoded, so any bytes and any quoting reach the
// file as they are, on a local and on a remote repository alike.
func (r *Repo) WriteFile(path, text string) error {
	if path == "" || strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return fmt.Errorf("%s is outside the repository", path)
	}
	enc := base64.StdEncoding.EncodeToString([]byte(text))
	dir := ""
	if i := strings.LastIndex(path, "/"); i > 0 {
		dir = "mkdir -p -- " + ShellQuote(path[:i]) + " && "
	}
	_, err := r.Script(dir + "printf %s " + ShellQuote(enc) + " | (base64 -d 2>/dev/null || base64 -D) > " + ShellQuote(path))
	return err
}
