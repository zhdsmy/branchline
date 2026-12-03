package issuelink

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

func compile(t *testing.T, rules ...git.TrackerRule) Rules {
	t.Helper()
	return Compile(rules)
}

func rule(regex, url string) git.TrackerRule {
	return git.TrackerRule{Name: "x", Regex: regex, URL: url}
}

// Split cuts text into plain segments and links: the earliest match wins,
// a tie at one position goes to the rule listed first, and matches never
// overlap.
func TestSplitEarliestMatchAndRuleOrder(t *testing.T) {
	rules := compile(t,
		rule(`BB-\d+`, "https://tracker.example.com/bb/$0"),
		rule(`AA-\d+`, "https://tracker.example.com/aa/$0"),
	)
	segs := Split("see AA-12 and BB-34 done", rules)
	type want struct {
		text, url string
	}
	var got []want
	for _, s := range segs {
		got = append(got, want{s.Text, s.URL})
	}
	// AA-12 starts earlier in the text although its rule comes second.
	expect := []want{
		{"see ", ""},
		{"AA-12", "https://tracker.example.com/aa/AA-12"},
		{" and ", ""},
		{"BB-34", "https://tracker.example.com/bb/BB-34"},
		{" done", ""},
	}
	if len(got) != len(expect) {
		t.Fatalf("segments = %+v, want %+v", got, expect)
	}
	for i := range expect {
		if got[i] != expect[i] {
			t.Fatalf("segment %d = %+v, want %+v (all: %+v)", i, got[i], expect[i], got)
		}
	}

	// Two rules matching at the same position: the first-listed rule links.
	overlap := compile(t,
		rule(`[A-Z]+-\d+`, "https://first.example.com/$0"),
		rule(`AA-\d+`, "https://second.example.com/$0"),
	)
	segs = Split("AA-9", overlap)
	if len(segs) != 1 || segs[0].URL != "https://first.example.com/AA-9" {
		t.Fatalf("tie at one position = %+v, want the first rule's link", segs)
	}
}

// A pattern that matches the empty string never produces a link: the empty
// matches are skipped, and its real matches still link.
func TestSplitSkipsEmptyMatches(t *testing.T) {
	rules := compile(t, rule(`x*`, "https://t.example.com/$0"))
	segs := Split("abxxcd", rules)
	links := 0
	var joined strings.Builder
	for _, s := range segs {
		joined.WriteString(s.Text)
		if s.URL != "" {
			links++
			if s.Text != "xx" {
				t.Fatalf("link text = %q, want the one real match xx", s.Text)
			}
		}
	}
	if links != 1 {
		t.Fatalf("links = %d, want exactly 1 (the xx match); segments %+v", links, segs)
	}
	if joined.String() != "abxxcd" {
		t.Fatalf("segments joined = %q, want the original text", joined.String())
	}
}

// Matches never overlap: a long match taken first hides the matches starting
// inside it, and the scan continues after its end.
func TestSplitNonOverlapping(t *testing.T) {
	rules := compile(t, rule(`AB`, "https://t.example.com/$0"))
	segs := Split("ABAB", rules)
	links := 0
	for _, s := range segs {
		if s.URL != "" {
			links++
		}
	}
	if links != 2 {
		t.Fatalf("links = %d, want 2 non-overlapping matches; segments %+v", links, segs)
	}

	// A longer match of an earlier rule at the same position hides a shorter
	// overlapping one starting inside it.
	rules = compile(t,
		rule(`AAAA`, "https://t.example.com/long"),
		rule(`AA`, "https://t.example.com/short"),
	)
	segs = Split("AAAA", rules)
	if len(segs) != 1 || segs[0].URL != "https://t.example.com/long" {
		t.Fatalf("overlapping = %+v, want only the long match", segs)
	}
}

// Group references substitute the matched groups: several groups in one URL,
// and $10 is group ten, never group one followed by a literal zero.
func TestSplitGroupSubstitution(t *testing.T) {
	rules := compile(t, rule(`([A-Z]+)-(\d+)`, "https://t.example.com/$1/issues/$2"))
	segs := Split("FW-123", rules)
	if len(segs) != 1 || segs[0].URL != "https://t.example.com/FW/issues/123" {
		t.Fatalf("two-group substitution = %+v", segs)
	}

	// Ten groups: $10 reads as group 10.
	rules = compile(t, rule(`(a)(b)(c)(d)(e)(f)(g)(h)(i)(j)`, "https://t.example.com/$10/$1"))
	segs = Split("abcdefghij", rules)
	if len(segs) != 1 || segs[0].URL != "https://t.example.com/j/a" {
		t.Fatalf("$10 = %+v, want group ten then group one", segs)
	}

	// A group number beyond the match's groups substitutes empty.
	rules = compile(t, rule(`(a)`, "https://t.example.com/$2x"))
	segs = Split("a", rules)
	if len(segs) != 1 || segs[0].URL != "https://t.example.com/x" {
		t.Fatalf("missing group = %+v, want an empty substitution", segs)
	}
}

// Group text is percent-escaped before entering the URL: slashes, question
// marks, hashes and spaces can never reshape the link's address.
func TestSplitEscapesGroupText(t *testing.T) {
	rules := compile(t, rule(`#(\S+)`, "https://t.example.com/issues/$1"))
	for _, tc := range []struct {
		text, wantURL string
	}{
		{"#a/b", "https://t.example.com/issues/a%2Fb"},
		{"#a?b", "https://t.example.com/issues/a%3Fb"},
		{"#a#b", "https://t.example.com/issues/a%23b"},
	} {
		segs := Split(tc.text, rules)
		if len(segs) != 1 || segs[0].URL != tc.wantURL {
			t.Fatalf("%s: url = %+v, want %q", tc.text, segs, tc.wantURL)
		}
	}
	rules = compile(t, rule(`#([\w ]+)`, "https://t.example.com/issues/$1"))
	segs := Split("#a b", rules)
	if len(segs) != 1 || segs[0].URL != "https://t.example.com/issues/a%20b" {
		t.Fatalf("space escape = %+v, want %%20", segs)
	}
}

// A match whose substituted URL fails the scheme or host check is not a
// link: its text shows as plain text.
func TestSplitInvalidSubstitutedURLStaysPlain(t *testing.T) {
	for _, tc := range []struct {
		name, regex, url, text string
	}{
		{"empty host", `#(\d*)`, "https://$1/x", "#"},
		{"port-only host", `#(\d+)`, "https://:80/$1", "#42"},
		{"javascript scheme", `#(\d+)`, "javascript:alert($1)", "#42"},
		{"file scheme", `#(\d+)`, "file:///tmp/$1", "#42"},
		{"substituted non-http scheme", `([a-z]+):(\d+)`, "$1://evil.example.com/$2", "ftp:42"},
	} {
		rules := compile(t, rule(tc.regex, tc.url))
		segs := Split(tc.text, rules)
		var joined strings.Builder
		for _, s := range segs {
			joined.WriteString(s.Text)
			if s.URL != "" {
				t.Fatalf("%s: invalid URL still linked: %+v", tc.name, segs)
			}
		}
		if joined.String() != tc.text {
			t.Fatalf("%s: plain text = %q, want %q", tc.name, joined.String(), tc.text)
		}
	}
}

// Compile drops rules that cannot link: empty patterns, patterns that do not
// compile, and empty URLs. What remains still works.
func TestCompileSkipsUnusableRules(t *testing.T) {
	rules := compile(t,
		rule(``, "https://t.example.com/"),
		rule(`(`, "https://t.example.com/"),
		rule(`valid`, ""),
		rule(`ok`, "https://t.example.com/$0"),
	)
	segs := Split("valid ok", rules)
	links := 0
	for _, s := range segs {
		if s.URL != "" {
			links++
			if s.Text != "ok" {
				t.Fatalf("linked text = %q, want only the usable rule's match", s.Text)
			}
		}
	}
	if links != 1 {
		t.Fatalf("links = %d, want 1; segments %+v", links, segs)
	}
}

// At most fifty rules of one source are used: rule fifty-one never links,
// and unusable rules do not count against the cap.
func TestCompileCapsAtFiftyRules(t *testing.T) {
	var many []git.TrackerRule
	for i := 0; i < 60; i++ {
		many = append(many, rule(`n\d+`, "https://t.example.com/$0"))
	}
	many = append(many, rule(`LATE`, "https://t.example.com/late"))
	rules := compile(t, many...)
	segs := Split("LATE", rules)
	for _, s := range segs {
		if s.URL != "" {
			t.Fatalf("rule 51 linked although only 50 may be used: %+v", segs)
		}
	}

	// Broken rules at the front do not consume the cap: fifty usable rules
	// still link.
	many = nil
	for i := 0; i < 49; i++ {
		many = append(many, rule(`(`, "https://t.example.com/broken"))
	}
	for i := 0; i < 50; i++ {
		many = append(many, rule(`v\d+`, "https://t.example.com/$0"))
	}
	many = append(many, rule(`LATE`, "https://t.example.com/late"))
	rules = compile(t, many...)
	segs = Split("v1", rules)
	linked := false
	for _, s := range segs {
		if s.URL != "" {
			linked = true
		}
	}
	if !linked {
		t.Fatalf("the 50th usable rule did not link: %+v", segs)
	}
	segs = Split("LATE", rules)
	for _, s := range segs {
		if s.URL != "" {
			t.Fatalf("rule 51 after the cap linked: %+v", segs)
		}
	}
}

// Validate accepts a well-formed pattern and URL, and rejects empty or
// uncompilable patterns, empty URLs, non-http schemes and hostless URLs.
func TestValidate(t *testing.T) {
	if err := Validate(`#(\d+)`, "https://example.com/issues/$1"); err != nil {
		t.Fatalf("valid rule rejected: %v", err)
	}
	for _, tc := range []struct {
		name, pattern, url string
	}{
		{"empty pattern", "", "https://example.com/"},
		{"broken pattern", "(", "https://example.com/"},
		{"empty url", `#(\d+)`, ""},
		{"javascript scheme", `#(\d+)`, "javascript:alert(1)"},
		{"wrong scheme with host", `#(\d+)`, "javascript://evil.example.com/x$1"},
		{"ftp scheme with host", `#(\d+)`, "ftp://example.com/x$1"},
		{"file scheme", `#(\d+)`, "file:///etc/passwd"},
		{"no host", `#(\d+)`, "https:///issues/$1"},
		{"port-only host", `#(\d+)`, "https://:80/issues/$1"},
		{"unparseable", `#(\d+)`, "https://exa mple.com/%zz"},
		{"scheme substituted away", `#(\d+)`, "$1"},
	} {
		if err := Validate(tc.pattern, tc.url); err == nil {
			t.Fatalf("%s: Validate(%q, %q) = nil, want an error", tc.name, tc.pattern, tc.url)
		}
	}
	// http is accepted beside https, and a URL carrying no group references
	// is fine.
	if err := Validate(`x`, "http://example.com/plain"); err != nil {
		t.Fatalf("plain http URL rejected: %v", err)
	}
}

// Split of text without matches is one plain segment; empty text and empty
// rules are safe.
func TestSplitNoMatchPlain(t *testing.T) {
	rules := compile(t, rule(`#(\d+)`, "https://t.example.com/$1"))
	segs := Split("nothing here", rules)
	if len(segs) != 1 || segs[0].URL != "" || segs[0].Text != "nothing here" {
		t.Fatalf("no-match split = %+v, want one plain segment", segs)
	}
	if segs := Split("", rules); len(segs) != 0 {
		t.Fatalf("empty text split = %+v, want nothing", segs)
	}
	if segs := Split("text", compile(t)); len(segs) != 1 || segs[0].URL != "" {
		t.Fatalf("empty rules split = %+v, want one plain segment", segs)
	}
}
