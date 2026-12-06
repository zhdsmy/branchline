package git

import (
	_ "embed"
	"strings"
	"unicode"
)

// GitignoreTemplate is a named list of patterns for one language, tool or
// system, such as Go or macOS.
type GitignoreTemplate struct {
	Name     string
	Patterns string
}

//go:embed gitignore_templates.txt
var gitignoreTemplates string

// GitignoreTemplates are the built-in templates Add .gitignore Template
// offers, grouped languages first, then tools, platforms and editors.
func GitignoreTemplates() []GitignoreTemplate {
	var list []GitignoreTemplate
	for _, line := range strings.Split(gitignoreTemplates, "\n") {
		if name, ok := strings.CutPrefix(line, "### "); ok {
			list = append(list, GitignoreTemplate{Name: strings.TrimSpace(name)})
			continue
		}
		if len(list) > 0 {
			list[len(list)-1].Patterns += line + "\n"
		}
	}
	for i := range list {
		list[i].Patterns = strings.TrimSpace(list[i].Patterns) + "\n"
	}
	return list
}

// trimIgnoreLine normalizes one gitignore line for comparison and filtering:
// leading whitespace, a trailing CR, and unescaped trailing ASCII spaces are
// removed. A trailing space preceded by an odd number of backslashes is
// escaped (such as `\ ` or `\\\ `) and stays intact, while one preceded by an
// even number (such as `\\ `) is unescaped and dropped, matching gitignore(5).
func trimIgnoreLine(line string) string {
	line = strings.TrimRight(line, "\r")
	line = strings.TrimLeftFunc(line, unicode.IsSpace)
	for len(line) > 0 && line[len(line)-1] == ' ' {
		bs := 0
		for i := len(line) - 2; i >= 0 && line[i] == '\\'; i-- {
			bs++
		}
		if bs%2 == 1 {
			break
		}
		line = line[:len(line)-1]
	}
	return line
}

// IgnorePatterns turns the text typed in the sheet, one pattern per line,
// into the lines to append: blank lines are dropped, comments stay, and
// escaped trailing spaces survive intact.
func IgnorePatterns(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = trimIgnoreLine(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// AddToGitignore appends text to .gitignore and leaves out the lines that
// are already in it. It says how many lines it added. The file is read and
// written as a plain working-tree file: the bytes already in it — comments,
// a byte order mark, CRLF line endings — survive untouched, the new lines
// follow the file's own line endings, and the index is never written, so a
// user's own unstaged edit of .gitignore stays exactly that. Files that git
// already tracks stay tracked; only the file list changes.
func (r *Repo) AddToGitignore(text string) (int, error) {
	current, err := r.ReadFile(".gitignore")
	if err != nil {
		return 0, err
	}
	have := map[string]bool{}
	for i, l := range strings.Split(current, "\n") {
		if i == 0 {
			l = strings.TrimPrefix(l, "\ufeff")
		}
		have[trimIgnoreLine(l)] = true
	}
	var add []string
	for _, l := range IgnorePatterns(text) {
		if strings.HasPrefix(l, "#") || !have[l] {
			add = append(add, l)
			have[l] = true
		}
	}
	patterns := 0
	for _, l := range add {
		if !strings.HasPrefix(l, "#") {
			patterns++
		}
	}
	if patterns == 0 {
		return 0, nil
	}
	nl := "\n"
	if strings.Contains(current, "\r\n") {
		nl = "\r\n"
	}
	if current != "" && !strings.HasSuffix(current, "\n") {
		current += nl
	}
	current += strings.Join(add, nl) + nl
	if err := r.WriteFile(".gitignore", current); err != nil {
		return 0, err
	}
	return patterns, nil
}

// IgnoreRule is one gitignore line a file row offers: the pattern itself
// and its kind — "file" for the exact file, "extension" for every file of
// its extension, "folder" for one of its parent folders.
type IgnoreRule struct {
	Pattern string
	Kind    string
}

// IgnoreRules lists the gitignore lines ignoring one file of the
// repository, ordered the Ignore menu shows them: the exact file anchored
// at the top, then every file sharing its extension, then each parent
// folder nearest first. Characters the glob syntax reads — the backslash,
// star, question mark and opening bracket — are escaped with a backslash,
// the trailing spaces of a component one per space, so the lines match the
// file's own name literally. A file whose name starts with # or ! needs no
// further escape: every line is anchored with a leading slash, which sits
// where the comment or negation would be read. A path holding a newline has
// no line gitignore could carry it on, so it offers nothing.
func IgnoreRules(path string) []IgnoreRule {
	if path == "" || strings.ContainsAny(path, "\n") {
		return nil
	}
	isDir := strings.HasSuffix(path, "/")
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		return nil
	}
	comps := strings.Split(trimmed, "/")
	escaped := make([]string, len(comps))
	for i, comp := range comps {
		// Only a file's own name ends the line it stands on: the spaces
		// ending it are trailing in the pattern and each one is escaped,
		// while a folder's spaces end in a slash that already keeps them.
		escaped[i] = escapeGitignoreComponent(comp, !isDir && i == len(comps)-1)
	}
	if isDir {
		rules := make([]IgnoreRule, 0, len(escaped))
		for i := len(escaped); i > 0; i-- {
			rules = append(rules, IgnoreRule{Pattern: "/" + strings.Join(escaped[:i], "/") + "/", Kind: "folder"})
		}
		return rules
	}
	full := "/" + strings.Join(escaped, "/")
	rules := []IgnoreRule{{Pattern: full, Kind: "file"}}
	// The extension comes out of the name as it is, not as the escaped
	// line spells it, so a bracket or star inside it escapes exactly once.
	if ext := ignoreExtension(comps[len(comps)-1]); ext != "" {
		rules = append(rules, IgnoreRule{Pattern: "*." + escapeGitignoreComponent(ext, true), Kind: "extension"})
	}
	// The folders nearest first: the path's own directory chain, each
	// ending in a slash so only directories match.
	for i := len(escaped) - 1; i > 0; i-- {
		rules = append(rules, IgnoreRule{Pattern: "/" + strings.Join(escaped[:i], "/") + "/", Kind: "folder"})
	}
	return rules
}

// ignoreExtension is the extension the ignore rules offer for a file name:
// the text after the last dot, empty when the name has no dot, ends in one,
// or the dot starts the name and is its only one — a file like .env carries
// no extension in the sense the menu means.
func ignoreExtension(name string) string {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot == len(name)-1 {
		return ""
	}
	return name[dot+1:]
}

// escapeGitignoreComponent escapes the characters a gitignore pattern reads
// as glob syntax, so the line matches the component literally: the
// backslash itself, the star, the question mark and the opening bracket.
// With trailing true the component ends the pattern it lands in — the file
// or extension line — and every space of its trailing run is quoted, one
// per space, because gitignore drops unquoted trailing spaces; the spaces
// inside a name or before the slash of a folder line are never trailing in
// the pattern and stay as they are.
func escapeGitignoreComponent(comp string, trailing bool) string {
	var b strings.Builder
	b.Grow(len(comp) + 4)
	for i := 0; i < len(comp); i++ {
		c := comp[i]
		switch c {
		case '\\', '*', '?', '[':
			b.WriteByte('\\')
		case ' ':
			if trailing && trailingSpaces(comp[i:]) {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// trailingSpaces reports whether s is spaces alone, so a space starting it
// is part of the trailing run gitignore would drop.
func trailingSpaces(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			return false
		}
	}
	return true
}
