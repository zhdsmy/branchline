// Package issuelink turns issue tracker rules into links: it compiles the
// rules of .issuetracker files, validates a rule for editing, compares rule
// lists by what linking uses, and splits text into plain segments and
// links. It is pure logic — no git commands run here.
package issuelink

import (
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/zhdsmy/branchline/internal/git"
)

// maxRules caps how many usable rules of one source are compiled: an
// .issuetracker file can be long, and every rule costs a pass over the
// text it links.
const maxRules = 50

// MaxRules is how many usable rules of one source are used at most.
const MaxRules = maxRules

// compiledRule is one tracker rule ready to match: its regular expression
// compiled, its URL template kept as written.
type compiledRule struct {
	re  *regexp.Regexp
	url string
}

// Rules is a set of tracker rules compiled for matching, in the order they
// were given: at one position the earlier rule links.
type Rules struct {
	rules []compiledRule
}

// Compile prepares rules for matching. Rules that cannot link — an empty
// pattern, a pattern that does not compile, an empty URL — are skipped
// without counting: at most the first maxRules usable rules are kept.
func Compile(rules []git.TrackerRule) Rules {
	out := Rules{}
	for _, r := range rules {
		if len(out.rules) >= maxRules {
			break
		}
		if r.Regex == "" || r.URL == "" {
			continue
		}
		re, err := regexp.Compile(r.Regex)
		if err != nil {
			continue
		}
		out.rules = append(out.rules, compiledRule{re: re, url: r.URL})
	}
	return out
}

// Empty reports whether no usable rule was compiled.
func (rs Rules) Empty() bool { return len(rs.rules) == 0 }

// Concat joins compiled rule sets in order: a match at one position links
// by the rule of the earlier set first. Compile each source on its own so
// each one's cap applies, then Concat them.
func Concat(sets ...Rules) Rules {
	var out Rules
	for _, s := range sets {
		out.rules = append(out.rules, s.rules...)
	}
	return out
}

// Segment is one piece of split text: plain text when URL is empty, or a
// link to URL showing Text.
type Segment struct {
	Text string
	URL  string
}

// substituteURL builds the link of one match: every $N in the template is
// replaced by the match's group N — $10 is group ten, never group one and
// a zero — percent-escaped so group text cannot reshape the address. A
// group number the match does not have substitutes empty.
func substituteURL(template string, groups []string) string {
	var out strings.Builder
	for i := 0; i < len(template); i++ {
		if template[i] != '$' || i+1 >= len(template) || template[i+1] < '0' || template[i+1] > '9' {
			out.WriteByte(template[i])
			continue
		}
		j := i + 1
		for j < len(template) && template[j] >= '0' && template[j] <= '9' {
			j++
		}
		n, err := strconv.Atoi(template[i+1 : j])
		if err == nil && n >= 0 && n < len(groups) {
			out.WriteString(url.PathEscape(groups[n]))
		}
		i = j - 1
	}
	return out.String()
}

// checkURL reports whether rawURL is a usable link target: it parses, its
// scheme is http or https, and it names a host.
func checkURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Hostname() != ""
}

var (
	errEmptyPattern = errors.New("the pattern is empty")
	errEmptyURL     = errors.New("the URL is empty")
	errScheme       = errors.New("the URL must start with http:// or https://")
	errHost         = errors.New("the URL has no host")
	errParse        = errors.New("the URL does not parse")
)

// Validate checks one rule for editing: the pattern compiles and is not
// empty, and the URL — its group references filled with a sample value —
// parses as an http or https address with a host. The errors are short
// enough to show under a dialog row.
func Validate(pattern, urlTemplate string) error {
	if pattern == "" {
		return errEmptyPattern
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return err
	}
	if urlTemplate == "" {
		return errEmptyURL
	}
	sample := substituteURL(urlTemplate, []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"})
	u, err := url.Parse(sample)
	if err != nil {
		return errParse
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errScheme
	}
	if u.Hostname() == "" {
		return errHost
	}
	return nil
}

// match is one rule's hit in the text: its span, its rule's place in the
// rule order, and the matched groups — groups[0] the whole match.
type match struct {
	start, end int
	rule       int
	groups     []string
	url        string
}

// Split cuts text into plain segments and links by the compiled rules. The
// scan is left to right: the match starting earliest in the text wins, a
// tie at one position goes to the rule listed first, and matches never
// overlap — a taken match hides whatever starts inside it. Empty matches
// link nothing. A match whose substituted URL fails the scheme or host
// check stays plain text.
//
// The segments cover the whole text exactly, in order; empty text splits
// into nothing.
func Split(text string, rules Rules) []Segment {
	if text == "" {
		return nil
	}
	if rules.Empty() {
		return []Segment{{Text: text}}
	}
	var matches []match
	for ri, r := range rules.rules {
		for _, loc := range r.re.FindAllStringSubmatchIndex(text, -1) {
			if loc[0] == loc[1] {
				continue
			}
			groups := make([]string, len(loc)/2)
			for g := range groups {
				if loc[2*g] >= 0 {
					groups[g] = text[loc[2*g]:loc[2*g+1]]
				}
			}
			matches = append(matches, match{start: loc[0], end: loc[1], rule: ri, groups: groups, url: substituteURL(r.url, groups)})
		}
	}
	if len(matches) == 0 {
		return []Segment{{Text: text}}
	}
	// Earliest start first; the earlier rule wins a tie at one position.
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].start != matches[j].start {
			return matches[i].start < matches[j].start
		}
		return matches[i].rule < matches[j].rule
	})
	var segs []Segment
	pos := 0
	for _, m := range matches {
		if m.start < pos {
			continue // inside a match already taken
		}
		if m.start > pos {
			segs = append(segs, Segment{Text: text[pos:m.start]})
		}
		if checkURL(m.url) {
			segs = append(segs, Segment{Text: text[m.start:m.end], URL: m.url})
		} else {
			segs = append(segs, Segment{Text: text[m.start:m.end]})
		}
		pos = m.end
	}
	if pos < len(text) {
		segs = append(segs, Segment{Text: text[pos:]})
	}
	return segs
}

// HasLink reports whether any segment is a link, so a caller can keep its
// plain-text rendering when nothing links.
func HasLink(segs []Segment) bool {
	for _, s := range segs {
		if s.URL != "" {
			return true
		}
	}
	return false
}

// RulesContentEqual compares two rule lists by what linking uses: pattern
// and URL of every rule in order. Names are a file detail the comparison
// ignores.
func RulesContentEqual(a, b []git.TrackerRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Regex != b[i].Regex || a[i].URL != b[i].URL {
			return false
		}
	}
	return true
}
