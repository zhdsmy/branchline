package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zhdsmy/branchline/internal/customcmd"
	"github.com/zhdsmy/branchline/internal/git"
)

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
			script := customcmd.Script(`printf '%s' "${branch}" > `+git.ShellQuote(out), vals)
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
		script := customcmd.Script(`echo ${branch} > /dev/null`, vals)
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
		script := customcmd.Script(`printf '%s' "${branch}"`, vals)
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
		script := customcmd.Script(`printf '%s' "${branch}" > `+git.ShellQuote(out), vals)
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
		script := customcmd.Script(`printf '%s|%s' "${branch}" "${sha}" > `+git.ShellQuote(out), vals)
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
