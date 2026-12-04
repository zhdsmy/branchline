package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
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
			got, err := splitGitArgs(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("splitGitArgs(%q) = %v, want an error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("splitGitArgs(%q): %v", tc.input, err)
			}
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("splitGitArgs(%q) = %#v, want %#v", tc.input, got, tc.want)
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
			got, err := substituteGitArgs(tc.input, values)
			if err != nil {
				t.Fatalf("substituteGitArgs(%q): %v", tc.input, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("substituteGitArgs(%q) = %#v, want %#v", tc.input, got, tc.want)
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
		got, err := substituteGitArgs(`tag cc-${branch} ${sha} ${repo}`, tricky)
		if err != nil {
			t.Fatalf("substituteGitArgs: %v", err)
		}
		want := []string{"tag", "cc-x${sha}", "abc123", "/tmp/r${branch}"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("substituteGitArgs = %#v, want %#v", got, want)
		}
	})
}

// A shell custom command runs through the production assembly in a real
// repository: the prefix exports every placeholder value as a shell variable,
// so a quoted expansion writes the value byte for byte and no value is ever
// re-parsed as script text — metacharacters, command substitutions and
// newlines in it are inert, quoted or not.
func TestCustomCommandScriptShellSafety(t *testing.T) {
	tmp := t.TempDir()
	sentinel := filepath.Join(tmp, "sentinel")
	repo := newGitRepo(t, "cc-script-safety")
	repo.CommitFile("base.txt", "base\n", "initial commit")
	r := git.New(&git.LocalExecutor{Dir: repo.Path()})

	values := []struct {
		name  string
		value string
	}{
		{"spaces", "two words"},
		{"single quote", "it's"},
		{"double quote", `say "hi"`},
		{"command substitution", "$(touch " + sentinel + ")"},
		{"semicolon", "; touch " + sentinel},
		{"backticks", "`touch " + sentinel + "`"},
		{"newline", "one\ntwo"},
		{"non-ASCII", "发布/测试"},
	}
	for _, tc := range values {
		t.Run(tc.name+" quoted", func(t *testing.T) {
			if err := os.Remove(sentinel); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			out := filepath.Join(tmp, "out-"+tc.name)
			vals := [][2]string{{"branch", tc.value}}
			script := customCommandScript(`printf '%s' "${branch}" > `+git.ShellQuote(out), vals)
			if _, err := r.Script(script); err != nil {
				t.Fatalf("script failed: %v", err)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if string(data) != tc.value {
				t.Fatalf("output bytes = %q, want the exact value %q", data, tc.value)
			}
			if _, err := os.Lstat(sentinel); !os.IsNotExist(err) {
				t.Fatalf("the sentinel %s exists: a metacharacter of the value executed", sentinel)
			}
		})
	}

	// Unquoted expansions split on whitespace — shell semantics the user
	// opted into — but never re-parse the value: nothing in it executes.
	t.Run("unquoted never executes", func(t *testing.T) {
		if err := os.Remove(sentinel); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		vals := [][2]string{{"branch", "$(touch " + sentinel + ")"}}
		script := customCommandScript(`echo ${branch} > /dev/null`, vals)
		if _, err := r.Script(script); err != nil {
			t.Fatalf("script failed: %v", err)
		}
		if _, err := os.Lstat(sentinel); !os.IsNotExist(err) {
			t.Fatalf("the sentinel %s exists: the unquoted value executed", sentinel)
		}
	})

	// The prefix is exactly one line: every assignment quoted, joined by
	// semicolons, each variable exported, ending before the user's script.
	t.Run("prefix shape", func(t *testing.T) {
		vals := [][2]string{
			{"branch", "feature/x y"},
			{"sha", "abc123"},
		}
		script := customCommandScript(`printf '%s' "${branch}"`, vals)
		want := "BRANCHLINE_BRANCH='feature/x y'; export BRANCHLINE_BRANCH; BRANCHLINE_SHA=abc123; export BRANCHLINE_SHA\n" +
			`printf '%s' "${BRANCHLINE_BRANCH}"`
		if script != want {
			t.Fatalf("script = %q, want %q", script, want)
		}
	})

	// A value with a newline still keeps the assignment syntactically whole:
	// quoting carries it, so the shell reads exactly one assignment per
	// variable and the script never re-parses the bytes.
	t.Run("newline value stays inside its quotes", func(t *testing.T) {
		if err := os.Remove(sentinel); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		out := filepath.Join(tmp, "out-newline")
		vals := [][2]string{{"branch", "line one\nline two"}}
		script := customCommandScript(`printf '%s' "${branch}" > `+git.ShellQuote(out), vals)
		if _, err := r.Script(script); err != nil {
			t.Fatalf("script failed: %v", err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		if string(data) != "line one\nline two" {
			t.Fatalf("output bytes = %q, want the exact two-line value", data)
		}
	})

	// A value carrying another placeholder's spelling stays literal in the
	// script path too: the script only rewrites placeholder tokens to
	// BRANCHLINE_* variable names and never re-scans exported values.
	t.Run("placeholder-shaped value stays literal in script", func(t *testing.T) {
		out := filepath.Join(tmp, "out-placeholder-branch")
		vals := [][2]string{
			{"branch", "x${sha}"},
			{"ref", "refs/heads/x${sha}"},
			{"sha", "abc123"},
			{"repo", repo.Path()},
		}
		script := customCommandScript(`printf '%s|%s' "${branch}" "${sha}" > `+git.ShellQuote(out), vals)
		if _, err := r.Script(script); err != nil {
			t.Fatalf("script failed: %v", err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		if string(data) != "x${sha}|abc123" {
			t.Fatalf("output bytes = %q, want %q", data, "x${sha}|abc123")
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
			got := unknownPlaceholders(tc.target, tc.kind, tc.text)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("unknownPlaceholders(%q, %q, %q) = %v, want %v", tc.target, tc.kind, tc.text, got, tc.want)
			}
		})
	}
}
