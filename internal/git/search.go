package git

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SearchField is what a commit search looks at.
type SearchField string

const (
	SearchMessage SearchField = "message" // the commit message, git log --grep
	SearchAuthor  SearchField = "author"  // the author's name or email, --author
	SearchHash    SearchField = "hash"    // a prefix of the commit hash
	SearchContent SearchField = "content" // lines added or removed, -G
	SearchPath    SearchField = "path"    // the paths of the files changed
)

// SearchOptions choose the commits of Search.
type SearchOptions struct {
	Field SearchField
	Query string
	// Regex takes the query as a regular expression; otherwise it is
	// matched as written.
	Regex bool
	// MatchCase keeps the search case-sensitive. With it off, a non-regex
	// message, author or content search folds Unicode letters; a regex or
	// path search folds ASCII letters only, as git's own case folding does
	// under the C locale every command here runs with.
	MatchCase bool
	// Revs are where the search starts, every branch, remote branch and
	// tag when empty.
	Revs []string
	// Limit is how many commits, 500 when 0.
	Limit int
	// Skip leaves out the first matches, for the next page.
	Skip int
	// Paths keep the commits that changed one of them, git log -- paths.
	// For a file search they narrow it instead: a commit matches only when
	// it changed a file both inside one of them and named for the query —
	// when a path names a file, that file itself, its own name holding the
	// query.
	Paths []string
	// Occurrences finds content as git log -S does, the commits that
	// change how many times the text is there, instead of -G.
	Occurrences bool
}

// limit is how many commits a search lists, Limit or 500 when 0.
func (o SearchOptions) limit() int {
	if o.Limit <= 0 {
		return 500
	}
	return o.Limit
}

// Search walks the history for the commits that match o. The query goes to
// git as one argument, so it is never seen by a shell, here or on a server.
func (r *Repo) Search(o SearchOptions) ([]Commit, error) {
	q := strings.TrimSpace(o.Query)
	if q == "" {
		return nil, errors.New("type something to search for")
	}
	limit := o.limit()
	args := []string{"log", "--topo-order", "--decorate=short", "--format=" + logFormat}
	var paths []string
	if o.Field == SearchHash {
		return r.searchHash(strings.ToLower(q), o.Revs, o.Paths, o.Skip, limit)
	}
	// With case folding on and the query not a regex, one non-ASCII letter
	// with case forms rewrites the whole query as an extended regular
	// expression spelling every case form out, because the C locale folds
	// ASCII only. Pure-ASCII queries, match-case and regex searches and
	// queries of uncased characters alone keep their original arguments.
	fold := o.Field != SearchPath && !o.MatchCase && !o.Regex && hasFoldableNonASCII(q)
	var folded string
	if fold {
		folded = foldedPattern(q)
	}
	switch o.Field {
	case SearchAuthor:
		if fold {
			args = append(args, "--author="+folded)
		} else {
			args = append(args, "--author="+q)
		}
	case SearchContent:
		switch {
		case o.Occurrences:
			if fold {
				args = append(args, "-S"+folded, "--pickaxe-regex")
			} else {
				args = append(args, "-S"+q)
				if o.Regex {
					args = append(args, "--pickaxe-regex")
				}
			}
		case o.Regex:
			args = append(args, "-G"+q)
		case fold:
			args = append(args, "-G"+folded)
		default:
			args = append(args, "-G"+regexQuote(q))
		}
	case SearchPath:
		paths = pathSearchSpecs(q, o.MatchCase, o.Paths)
	default:
		if fold {
			args = append(args, "--grep="+folded)
		} else {
			args = append(args, "--grep="+q)
		}
	}
	if o.Field != SearchPath && o.Field != SearchContent {
		if o.Regex || fold {
			args = append(args, "--extended-regexp")
		} else {
			args = append(args, "--fixed-strings")
		}
	}
	if !o.MatchCase && o.Field != SearchPath {
		args = append(args, "--regexp-ignore-case")
	}
	args = append(args, "-n", strconv.Itoa(limit))
	if o.Skip > 0 {
		args = append(args, "--skip", strconv.Itoa(o.Skip))
	}
	args = append(appendSearchRevs(args, o.Revs), "--")
	args = append(args, paths...)
	if o.Field != SearchPath {
		// For every other field the filter paths keep their plain meaning:
		// the commits that changed one of them, whatever the query matched.
		args = append(args, cleanPaths(o.Paths)...)
	}
	out, err := r.run(slow, args...)
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits") {
			return nil, nil
		}
		if ExitCode(err) == 128 {
			retried, retryErr, done := r.searchUnbornRetry(args, o.Revs)
			if done {
				out, err = retried, retryErr
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return ParseLog(out), nil
}

// searchUnbornRetry answers a history walk that failed with exit code 128
// while HEAD is unborn — an empty repository or a not yet committed --orphan
// branch — the way Log does. When the walk uses the default revision set, it
// is retried without HEAD: the explicit --branches --remotes --tags keep git
// from falling back to HEAD, so the branches, remote branches and tags of
// the repository still answer. A walk of HEAD alone reaches nothing when
// HEAD is unborn, so its answer is no output at all, not a failure. The
// probe is structured: a corrupt ref, a missing commit object or an SSH
// failure is never mistaken for an unborn HEAD, and every such failure — as
// well as any failure of revisions the caller chose — is returned unchanged.
// revs are the caller-chosen revisions the walk used, empty for the default
// set. The third return value reports whether the case was handled: the
// output is the retried walk's, nil for no commits, and the caller parses it
// the way its own walk formats it.
func (r *Repo) searchUnbornRetry(args, revs []string) ([]byte, error, bool) {
	switch {
	case len(revs) == 0:
		if !r.isUnbornHEAD() {
			return nil, nil, false
		}
		out, err := r.run(slow, dropRevBeforeSeparator(args, "HEAD")...)
		if err != nil {
			if strings.Contains(err.Error(), "does not have any commits") {
				return nil, nil, true
			}
			return nil, err, true
		}
		return out, nil, true
	case len(revs) == 1 && revs[0] == "HEAD":
		if !r.isUnbornHEAD() {
			return nil, nil, false
		}
		return nil, nil, true
	default:
		return nil, nil, false
	}
}

// dropRevBeforeSeparator removes the rev argument from the arguments of a
// git log invocation ahead of the "--" separator. Only that span is looked
// at: a pathspec behind "--" may itself be named like the revision and stays
// the literal path it is.
func dropRevBeforeSeparator(args []string, rev string) []string {
	out := make([]string, 0, len(args))
	before := true
	for _, a := range args {
		switch {
		case a == "--":
			before = false
			out = append(out, a)
		case before && a == rev:
		default:
			out = append(out, a)
		}
	}
	return out
}

func escapeGlobPath(text string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`).Replace(text)
}

// searchPathIntersection is the pathspec pair of one In path filter of a
// file search: the commits that changed a file both inside the filter path
// and named for the query. Git ORs the pathspecs after "--", so the query
// glob and the filter cannot arrive as two of them — the filter would widen
// the search instead of narrowing it. Each pathspec here holds both halves
// instead, keeping their union the intersection:
//
//   - ":(glob)<filter>/**/*<query>*" covers the filter as a directory: every
//     depth below it, basenames holding the query. "**/" matches zero
//     directories, so the filter's immediate children are in.
//   - ":(glob)<filter>" with one character as a bracket class covers the
//     filter as a file, itself the only file inside it. The class keeps the
//     pattern a real glob: a wildcard-free glob degrades to a literal
//     pathspec, which matches everything below a directory, and a plain
//     trailing pathspec of a file filter would then wrongly widen a
//     directory filter of the same name. The file's own name must hold the
//     query — decided here in Go, as no pathspec can express it — matching
//     case the way the query glob does.
//
// Everything of the filter and the query is escaped: spaces, asterisks and
// brackets in either are the characters of the path, never glob syntax.
// Trailing slashes of the filter are dropped; a filter of slashes alone is
// the repository root and returns nothing, leaving the unfiltered query
// glob, which is the intersection for it. With matchCase off git's icase
// spans the whole pathspec, the filter portion included — under LC_ALL=C, as
// every command here runs, that folding is ASCII-only, and the Go half of
// the file case folds the same ASCII-only way.
func searchPathIntersection(filter, query string, matchCase bool) []string {
	magic := ":(glob)"
	if !matchCase {
		magic = ":(glob,icase)"
	}
	trimmed := strings.TrimRight(filter, "/")
	if trimmed == "" {
		return nil
	}
	f := escapeGlobPath(trimmed)
	specs := []string{magic + f + "/**/*" + escapeGlobPath(query) + "*"}
	base := trimmed
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		base = trimmed[i+1:]
	}
	holds := strings.Contains(base, query)
	if !matchCase {
		holds = strings.Contains(asciiLower(base), asciiLower(query))
	}
	if exact := exactFileGlob(f, matchCase); exact != "" && holds {
		specs = append(specs, magic+exact)
	}
	return specs
}

// exactFileGlob is the path of a pathspec that matches itself and nothing
// else: exactFileGlob("src/note.txt") is "src/note.tx[t]". One character is
// written as a bracket class so the pattern stays a glob — wildcard-free
// glob pathspecs degrade to literals, and literal pathspecs match everything
// below a directory of the name. git's icase does not fold letters inside a
// bracket class, so the class spells both cases itself when the match is
// insensitive; digits and dots need neither. Only letters, digits, dot and
// underscore are safe inside a bracket without more escaping; a path without
// one — no ASCII in it at all — returns "" and the file case of the filter
// goes unmatched, a corner no ordinary file name reaches.
func exactFileGlob(escapedPath string, matchCase bool) string {
	runes := []rune(escapedPath)
	for i := len(runes) - 1; i >= 0; i-- {
		c := runes[i]
		var class string
		switch {
		case c >= 'a' && c <= 'z':
			if matchCase {
				class = "[" + string(c) + "]"
			} else {
				class = "[" + string(c) + string(c-'a'+'A') + "]"
			}
		case c >= 'A' && c <= 'Z':
			if matchCase {
				class = "[" + string(c) + "]"
			} else {
				class = "[" + string(c) + string(c-'A'+'a') + "]"
			}
		case (c >= '0' && c <= '9') || c == '.' || c == '_':
			class = "[" + string(c) + "]"
		default:
			continue
		}
		return string(runes[:i]) + class + string(runes[i+1:])
	}
	return ""
}

// asciiLower folds ASCII letters only, the folding git's icase performs
// under the LC_ALL=C locale every command here runs with.
func asciiLower(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			return c - 'A' + 'a'
		}
		return c
	}, s)
}

// appendSearchRevs appends where a search walks from to the git log
// arguments args. Pseudo-options of the default revision set (--branches and
// such) are options of git log itself, so only caller-chosen revisions go
// through withEndOfOptions: one starting with "-" stays a revision, not an
// option.
func appendSearchRevs(args, revs []string) []string {
	if len(revs) > 0 {
		return withEndOfOptions(args, revs...)
	}
	return append(args, searchRevs(nil)...)
}

// pathSearchSpecs are the pathspecs of a file search for query q: every path
// holding q in its file name, or, with filter paths, every such path inside
// one of them. The filter narrows the file search instead of widening it:
// every pathspec holds the filter path and the query glob together, so the
// union git makes of them is still the intersection of both.
func pathSearchSpecs(q string, matchCase bool, filterPaths []string) []string {
	var specs []string
	for _, filter := range cleanPaths(filterPaths) {
		specs = append(specs, searchPathIntersection(filter, q, matchCase)...)
	}
	if len(specs) > 0 {
		return specs
	}
	if matchCase {
		return []string{":(glob)**/*" + escapeGlobPath(q) + "*"}
	}
	return []string{":(glob,icase)**/*" + escapeGlobPath(q) + "*"}
}

func searchRevs(revs []string) []string {
	if len(revs) > 0 {
		return revs
	}
	return []string{"--branches", "--remotes", "--tags", "HEAD"}
}

// cleanPaths are the paths a search is kept to, without empty ones; a
// path is a pathspec, after --, so one starting with - is still a path.
func cleanPaths(paths []string) []string {
	var out []string
	for _, p := range paths {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// searchHash lists the commits whose hash starts with prefix, in all the
// history from revs. git has no flag for it, so only the hashes are read,
// which is quick for a long history, and the commits found are then read.
func (r *Repo) searchHash(prefix string, revs, paths []string, skip, limit int) ([]Commit, error) {
	if !isHex(prefix) {
		return nil, nil
	}
	args := appendSearchRevs([]string{"log", "--topo-order", "--format=%H"}, revs)
	args = append(append(args, "--"), cleanPaths(paths)...)
	out, err := r.run(slow, args...)
	if err != nil {
		if strings.Contains(err.Error(), "does not have any commits") {
			return nil, nil
		}
		// An unborn HEAD fails the hash listing the same way it fails the
		// other searches: the default revision set retries without HEAD, and
		// HEAD alone answers no hashes at all.
		if ExitCode(err) == 128 {
			retried, retryErr, done := r.searchUnbornRetry(args, revs)
			if done {
				out, err = retried, retryErr
			}
		}
		if err != nil {
			return nil, err
		}
	}
	var hits []string
	for _, h := range strings.Fields(string(out)) {
		if !strings.HasPrefix(h, prefix) {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		hits = append(hits, h)
		if len(hits) >= limit {
			break
		}
	}
	if len(hits) == 0 {
		return nil, nil
	}
	out, err = r.run(quick, append([]string{"log", "--no-walk=unsorted", "--decorate=short", "--format=" + logFormat}, hits...)...)
	if err != nil {
		return nil, err
	}
	return ParseLog(out), nil
}

// regexQuote escapes the characters a POSIX regular expression gives a
// meaning to, so -G matches the text as typed.
func regexQuote(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// hasFoldableNonASCII reports whether s holds a non-ASCII character with
// another case form, the condition under which a case-insensitive search
// folds beyond what the C locale does for git.
func hasFoldableNonASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII && unicode.SimpleFold(r) != r {
			return true
		}
	}
	return false
}

// foldedPattern rewrites q as an extended regular expression whose letter
// alternatives spell out every case form, so a byte-oriented match under the
// C locale folds case the way a Unicode-aware one would: the query as typed
// matches exactly the strings a case-insensitive reader expects. A letter
// whose case forms are all ASCII becomes a bracket expression of them, one
// with a non-ASCII form — é, but also k, whose forms include the Kelvin
// sign — becomes an alternation group, because a byte-oriented regular
// expression cannot hold a multi-byte character inside a bracket. Every
// other byte is quoted as regexQuote writes it, invalid UTF-8 passed through
// verbatim.
func foldedPattern(q string) string {
	var b strings.Builder
	for i := 0; i < len(q); {
		r, size := utf8.DecodeRuneInString(q[i:])
		i += size
		orbit := caseOrbit(r)
		if len(orbit) == 1 {
			if strings.ContainsRune(`\.+*?()|[]{}^$`, r) {
				b.WriteByte('\\')
			}
			b.WriteString(q[i-size : i])
			continue
		}
		ascii := true
		for _, c := range orbit {
			if c > unicode.MaxASCII {
				ascii = false
				break
			}
		}
		if ascii {
			b.WriteByte('[')
			for _, c := range orbit {
				b.WriteRune(c)
			}
			b.WriteByte(']')
		} else {
			b.WriteByte('(')
			for j, c := range orbit {
				if j > 0 {
					b.WriteByte('|')
				}
				b.WriteRune(c)
			}
			b.WriteByte(')')
		}
	}
	return b.String()
}

// caseOrbit is every case form of r, ordered by code point: a letter with
// no other case form or a character without case at all is an orbit of one,
// left out of the folding entirely.
func caseOrbit(r rune) []rune {
	orbit := []rune{r}
	for c := unicode.SimpleFold(r); c != r; c = unicode.SimpleFold(c) {
		orbit = append(orbit, c)
	}
	slices.Sort(orbit)
	return orbit
}

// Authors lists the names and emails of the authors of the history, for
// suggestions while typing a search.
func (r *Repo) Authors() ([]string, error) {
	out, err := r.run(quick, "shortlog", "-sne", "--all", "--no-merges")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if _, who, ok := strings.Cut(line, "\t"); ok && strings.TrimSpace(who) != "" {
			names = append(names, strings.TrimSpace(who))
		}
	}
	return names, nil
}

// TrackedPaths lists the files at HEAD, for suggestions.
func (r *Repo) TrackedPaths() ([]string, error) {
	out, err := r.run(quick, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// CommitFileStatsAt is CommitFileStats from ref, HEAD when empty: the
// history the statistics and treemap of that reference are drawn from.
func (r *Repo) CommitFileStatsAt(ref string) ([]Commit, [][]FileStat, error) {
	if strings.TrimSpace(ref) == "" {
		return r.CommitFileStats()
	}
	if strings.HasPrefix(ref, "-") {
		return nil, nil, errors.New("a reference cannot start with -")
	}
	out, err := r.run(slow, "log", "--date-order", "--no-renames",
		"--format=format:%x1e%H%x1f%an%x1f%ae%x1f%at%x1f%s", "--numstat", ref, "--")
	if err != nil {
		return nil, nil, err
	}
	commits, stats := ParseFileStats(out)
	return commits, stats, nil
}
