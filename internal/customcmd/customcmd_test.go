package customcmd

import (
	"reflect"
	"testing"

	"github.com/zhdsmy/branchline/internal/store"
)

// Splitting the arguments of a Git custom command follows the shell's
// quoting without any expansion: whitespace separates arguments, single and
// double quotes group text into one argument, a backslash escapes the next
// character, and an unclosed quote or a trailing backslash is an error.
func TestCustomCommandSplitGitArgs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{"empty", "", nil, false},
		{"spaces only", "   \t  ", nil, false},
		{"simple words", "tag cc v1", []string{"tag", "cc", "v1"}, false},
		{"extra whitespace", "  a   b\tc  ", []string{"a", "b", "c"}, false},
		{"single quotes group", `tag 'cc one' now`, []string{"tag", "cc one", "now"}, false},
		{"double quotes group", `tag "cc one" now`, []string{"tag", "cc one", "now"}, false},
		{"quotes join unquoted", `a'b'c"d"e`, []string{"abcde"}, false},
		{"empty single quotes are an argument", `''`, []string{""}, false},
		{"empty double quotes are an argument", `""`, []string{""}, false},
		{"single quotes hold a double quote", `'"'`, []string{`"`}, false},
		{"double quotes hold a single quote", `"'"`, []string{`'`}, false},
		{"backslash escapes space", `a\ b`, []string{"a b"}, false},
		{"backslash escapes quote", `a\'b`, []string{"a'b"}, false},
		{"backslash escapes backslash", `a\\b`, []string{`a\b`}, false},
		{"backslash before other chars is literal inside double quotes", `"a\ b"`, []string{`a\ b`}, false},
		{"backslash escapes quote inside double quotes", `"a\"b"`, []string{`a"b`}, false},
		{"backslash escapes backslash inside double quotes", `"a\\b"`, []string{`a\b`}, false},
		{"backslash escapes dollar inside double quotes", `"a\$b"`, []string{`a$b`}, false},
		{"backslash escapes backtick inside double quotes", "\"a\\`b\"", []string{"a`b"}, false},
		{"backslash is literal inside single quotes", `'a\b'`, []string{`a\b`}, false},
		{"dollar stays literal", `'$(touch x)'`, []string{"$(touch x)"}, false},
		{"unclosed single quote", `'abc`, nil, true},
		{"unclosed double quote", `"abc`, nil, true},
		{"unclosed quote after a word", `tag 'cc one`, nil, true},
		{"trailing backslash", `abc\`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SplitGitArgs(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SplitGitArgs(%q) = %v, want an error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SplitGitArgs(%q): %v", tc.input, err)
			}
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitGitArgs(%q) = %#v, want %#v", tc.input, got, tc.want)
			}
		})
	}
}

// The placeholders of a Git custom command substitute after the arguments
// split, inside each argument, so a value carrying spaces, quotes or shell
// metacharacters stays inside its one argument and is never re-parsed.
func TestCustomCommandSubstituteGitArgs(t *testing.T) {
	values := [][2]string{
		{"branch", `feature/x y$(boom)'`},
		{"sha", "abc123"},
	}
	for _, tc := range []struct {
		name  string
		input string
		want  []string
	}{
		{
			"value with spaces and quotes stays one argument",
			`tag cc-${branch} ${sha}`,
			[]string{"tag", `cc-feature/x y$(boom)'`, "abc123"},
		},
		{
			"quoted placeholder is still one argument",
			`tag "cc-${branch}" '${sha}'`,
			[]string{"tag", `cc-feature/x y$(boom)'`, "abc123"},
		},
		{
			"whole argument is the value",
			`checkout ${branch}`,
			[]string{"checkout", `feature/x y$(boom)'`},
		},
		{
			"unknown placeholder stays literal",
			`echo ${nope}`,
			[]string{"echo", "${nope}"},
		},
		{
			"one substitution pass",
			`${branch}`,
			[]string{`feature/x y$(boom)'`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SubstituteGitArgs(tc.input, values)
			if err != nil {
				t.Fatalf("SubstituteGitArgs(%q): %v", tc.input, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SubstituteGitArgs(%q) = %#v, want %#v", tc.input, got, tc.want)
			}
		})
	}

	// A value that happens to contain another placeholder's spelling (such as
	// a legal Git branch named x${sha} or a repository path containing
	// ${branch}) must land byte for byte without a second pass expanding it.
	t.Run("value containing another placeholder is not re-substituted", func(t *testing.T) {
		tricky := [][2]string{
			{"branch", "x${sha}"},
			{"ref", "refs/heads/x${sha}"},
			{"sha", "abc123"},
			{"repo", "/tmp/r${branch}"},
		}
		got, err := SubstituteGitArgs(`tag cc-${branch} ${sha} ${repo}`, tricky)
		if err != nil {
			t.Fatalf("SubstituteGitArgs: %v", err)
		}
		want := []string{"tag", "cc-x${sha}", "abc123", "/tmp/r${branch}"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("SubstituteGitArgs = %#v, want %#v", got, want)
		}
	})
}

// The placeholders a command for one target offers validate against that
// target's set, per kind: a commit command knows ${sha} and ${repo}, a
// branch command adds ${branch} and ${ref}, and a shell script also accepts
// the exported BRANCHLINE_ names.
func TestCustomCommandUnknownPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target string
		kind   string
		text   string
		want   []string
	}{
		{"commit accepts sha and repo", "commit", "git", "tag v-${sha} in ${repo}", nil},
		{"commit rejects branch", "commit", "git", "tag cc-${branch}", []string{"${branch}"}},
		{"commit rejects ref", "commit", "git", "${ref}", []string{"${ref}"}},
		{"branch accepts all four", "branch", "git", "checkout ${branch} ${ref} ${sha} ${repo}", nil},
		{"branch rejects unknown", "branch", "git", "echo ${nope}", []string{"${nope}"}},
		{"git rejects uppercase exports", "branch", "git", "${BRANCHLINE_SHA}", []string{"${BRANCHLINE_SHA}"}},
		{"script accepts lowercase", "branch", "bash", `printf '%s' "${branch}"`, nil},
		{"script accepts uppercase exports", "branch", "bash", "echo $BRANCHLINE_SHA ${BRANCHLINE_SHA}", nil},
		{"script rejects unknown", "branch", "bash", "echo ${nope}", []string{"${nope}"}},
		{"script commit rejects branch", "commit", "bash", "echo ${branch}", []string{"${branch}"}},
		{"repeated unknown reported once each", "branch", "bash", "${nope} ${nope} ${nah}", []string{"${nope}", "${nah}"}},
		{"unclosed brace is literal", "branch", "bash", "echo ${branch", nil},
		{"empty braces are literal", "branch", "bash", "echo ${}", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := UnknownPlaceholders(tc.target, tc.kind, tc.text)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("UnknownPlaceholders(%q, %q, %q) = %v, want %v", tc.target, tc.kind, tc.text, got, tc.want)
			}
		})
	}
}

// The display rendering of a shell or Git command substitutes every
// placeholder with its value in a single pass, so a value containing another
// placeholder's spelling (such as a branch named x${sha}) is never expanded
// a second time.
func TestCustomCommandDisplaySubstitution(t *testing.T) {
	values := [][2]string{
		{"branch", "x${sha}"},
		{"ref", "refs/heads/x${sha}"},
		{"sha", "abc123"},
		{"repo", "/tmp/r${branch}"},
	}
	got := SubstituteForDisplay(`printf '%s' "${branch}" ${sha} ${repo}`, values)
	want := `printf '%s' "x${sha}" abc123 /tmp/r${branch}`
	if got != want {
		t.Fatalf("SubstituteForDisplay = %q, want %q", got, want)
	}
	gitCmd := store.CustomCommand{Name: "Tag", Command: "tag cc-${branch} ${sha}", Kind: "git", Target: "branch"}
	if gotGit := DisplayText(gitCmd, values); gotGit != "git tag 'cc-x${sha}' abc123" {
		t.Fatalf("DisplayText(git) = %q, want %q", gotGit, "git tag 'cc-x${sha}' abc123")
	}
}

// ForTarget keeps the order of the settings.
func TestCustomCommandsForTargetOrder(t *testing.T) {
	cmds := []store.CustomCommand{
		{Name: "one", Command: "a", Kind: "git", Target: "branch"},
		{Name: "two", Command: "b", Kind: "git", Target: "branch"},
		{Name: "three", Command: "c", Kind: "git", Target: "branch"},
	}
	got := ForTarget(cmds, "branch")
	names := []string{}
	for _, cmd := range got {
		names = append(names, cmd.Name)
	}
	if !reflect.DeepEqual(names, []string{"one", "two", "three"}) {
		t.Fatalf("order = %v, want the settings order", names)
	}
}
