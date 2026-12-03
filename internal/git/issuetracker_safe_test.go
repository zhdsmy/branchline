package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// trackerTestRepo builds a repository in a throwaway directory with the
// global configuration isolated, and returns the repo and the path of its
// clone-local issuetracker file.
func trackerTestRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	isolatedGlobalConfig(t)
	dir := t.TempDir()
	runGitCLI(t, dir, "init", "-q", "-b", "main")
	r := New(&LocalExecutor{Dir: dir})
	out, err := r.trackerFile(false)
	if err != nil {
		t.Fatalf("trackerFile: %v", err)
	}
	clone := filepath.Join(dir, out)
	return r, clone
}

func writeFileBytes(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The strict read answers the clone-local rules of a well-formed file, and
// a missing file is empty rather than an error.
func TestTrackerRulesStrictReadsRules(t *testing.T) {
	r, clone := trackerTestRepo(t)

	rules, err := r.TrackerRulesStrict()
	if err != nil || len(rules) != 0 {
		t.Fatalf("missing file strict read = %+v, %v; want empty, nil", rules, err)
	}

	content := `[issuetracker "Jira Rule"]
	regex = "([A-Z]+-\\d+)"
	url = "https://jira.example.com/browse/$1"
[issuetracker "github"]
	regex = "#(\\d+)"
	url = https://github.com/o/r/issues/$1
`
	writeFileBytes(t, clone, []byte(content))
	rules, err = r.TrackerRulesStrict()
	if err != nil {
		t.Fatalf("strict read: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("rules = %+v, want 2", rules)
	}
	if rules[0].Name != "Jira Rule" || rules[0].Regex != `([A-Z]+-\d+)` || rules[0].URL != "https://jira.example.com/browse/$1" {
		t.Fatalf("rule 0 = %+v", rules[0])
	}
	if rules[1].Name != "github" || rules[1].Regex != `#(\d+)` || rules[1].URL != "https://github.com/o/r/issues/$1" {
		t.Fatalf("rule 1 = %+v", rules[1])
	}
}

// A syntactically broken issuetracker file fails the strict read instead of
// answering no rules, and so does a file git cannot read at all: git answers
// an unreadable file with the same exit code as a missing one, and only the
// warning on standard error tells them apart.
func TestTrackerRulesStrictRejectsBrokenAndUnreadable(t *testing.T) {
	r, clone := trackerTestRepo(t)

	broken := []byte("[issuetracker \"a\"\nregex = x\n")
	writeFileBytes(t, clone, broken)
	if _, err := r.TrackerRulesStrict(); err == nil {
		t.Fatal("strict read of a broken file succeeded")
	}

	readable := []byte("[issuetracker \"a\"]\n\tregex = x\n\turl = https://x\n")
	writeFileBytes(t, clone, readable)
	if err := os.Chmod(clone, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(clone, 0o644) })
	if _, err := r.TrackerRulesStrict(); err == nil {
		t.Fatal("strict read of an unreadable file succeeded")
	}
}

// SharedTrackerRules reads the rules of the working tree's .issuetracker,
// and treats it as absent when it is a symlink or not a regular file.
func TestSharedTrackerRulesReadsAndSkipsSymlink(t *testing.T) {
	r, _ := trackerTestRepo(t)
	dir := r.Exec.(*LocalExecutor).Dir

	if rules, err := r.SharedTrackerRules(); err != nil || len(rules) != 0 {
		t.Fatalf("missing shared file = %+v, %v; want empty, nil", rules, err)
	}

	shared := "[issuetracker \"s\"]\n\tregex = bug\n\turl = https://bugs.example.com/$0\n"
	writeFileBytes(t, filepath.Join(dir, ".issuetracker"), []byte(shared))
	rules, err := r.SharedTrackerRules()
	if err != nil || len(rules) != 1 || rules[0].Regex != "bug" {
		t.Fatalf("shared rules = %+v, %v", rules, err)
	}

	// A symlink is never followed: the rules of its target are invisible.
	if err := os.Remove(filepath.Join(dir, ".issuetracker")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere")
	writeFileBytes(t, target, []byte(shared))
	if err := os.Symlink(target, filepath.Join(dir, ".issuetracker")); err != nil {
		t.Fatal(err)
	}
	if rules, err := r.SharedTrackerRules(); err != nil || len(rules) != 0 {
		t.Fatalf("symlinked shared file = %+v, %v; want empty, nil", rules, err)
	}

	// A non-regular entry (directory) is treated as absent too.
	if err := os.Remove(filepath.Join(dir, ".issuetracker")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".issuetracker"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rules, err := r.SharedTrackerRules(); err != nil || len(rules) != 0 {
		t.Fatalf("directory shared file = %+v, %v; want empty, nil", rules, err)
	}

	// Includes are never followed when reading .issuetracker.
	if err := os.Remove(filepath.Join(dir, ".issuetracker")); err != nil {
		t.Fatal(err)
	}
	inc := "[include]\n\tpath = " + target + "\n"
	writeFileBytes(t, filepath.Join(dir, ".issuetracker"), []byte(inc))
	if rules, err := r.SharedTrackerRules(); err != nil || len(rules) != 0 {
		t.Fatalf("included rules leaked from .issuetracker = %+v, %v; want empty, nil", rules, err)
	}
}

// SafeSetTrackerRules writes the clone-local file in one replacement:
// TrackerRules(false) reads the new rules back, values with quotes,
// backslashes and comment characters round-trip, and content outside the
// issuetracker sections survives byte for byte.
func TestSafeSetTrackerRulesWritesAndPreserves(t *testing.T) {
	r, clone := trackerTestRepo(t)

	preamble := "# a comment of the user's own\n[other]\n\tkey = value\n"
	writeFileBytes(t, clone, []byte(preamble))

	next := []TrackerRule{
		{Name: "mine", Regex: `#(\d+)`, URL: `https://x.example.com/$1`},
		{Name: "second", Regex: `q"u\o`, URL: `https://y.example.com/a#b/$1`},
	}
	if err := r.SafeSetTrackerRules(next, nil, nil); err != nil {
		t.Fatalf("write: %v", err)
	}
	// The lenient reader sees exactly the written rules.
	if got, err := r.TrackerRules(false); err != nil || len(got) != 2 {
		t.Fatalf("read back = %+v, %v", got, err)
	} else {
		for i := range next {
			if got[i] != next[i] {
				t.Fatalf("rule %d = %+v, want %+v", i, got[i], next[i])
			}
		}
	}
	// Content outside the issuetracker sections is still there.
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(after), preamble) {
		t.Fatalf("preamble lost or altered:\n%s", after)
	}

	// Rewriting removes the old sections entirely, including empty rule sets.
	if err := r.SafeSetTrackerRules(nil, next, nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got, err := r.TrackerRules(false); err != nil || len(got) != 0 {
		t.Fatalf("after clear = %+v, %v; want no rules", got, err)
	}
	after, err = os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(after), "issuetracker") {
		t.Fatalf("issuetracker sections survived the clear:\n%s", after)
	}
	if string(after) != preamble {
		t.Fatalf("clear altered other content:\nwant:\n%s\ngot:\n%s", preamble, after)
	}
}

// The .issuetracker of the working tree is never written: a save touches
// only the clone-local file.
func TestSafeSetTrackerRulesNeverWritesSharedFile(t *testing.T) {
	r, _ := trackerTestRepo(t)
	dir := r.Exec.(*LocalExecutor).Dir

	shared := "[issuetracker \"s\"]\n\tregex = bug\n\turl = https://bugs.example.com/$0\n"
	sharedPath := filepath.Join(dir, ".issuetracker")
	writeFileBytes(t, sharedPath, []byte(shared))
	before, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatal(err)
	}

	if err := r.SafeSetTrackerRules([]TrackerRule{{Name: "mine", Regex: "x", URL: "https://x"}}, nil, nil); err != nil {
		t.Fatalf("write: %v", err)
	}
	after, err := os.ReadFile(sharedPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf(".issuetracker changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// Rules written without names keep the names of live rules with the same
// pattern and URL; genuinely new rules are named uniquely.
func TestSafeSetTrackerRulesPreservesNames(t *testing.T) {
	r, clone := trackerTestRepo(t)
	_ = clone

	first := []TrackerRule{{Name: "known", Regex: "#(\\d+)", URL: "https://x/$1"}}
	if err := r.SafeSetTrackerRules(first, nil, nil); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	// The caller's rows carry no names; the live rule's name survives through
	// the match on pattern and URL, and the new rule is named.
	unnamed := []TrackerRule{
		{Regex: "#(\\d+)", URL: "https://x/$1"},
		{Regex: "NEW-(\\d+)", URL: "https://n/$1"},
	}
	if err := r.SafeSetTrackerRules(unnamed, first, nil); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := r.TrackerRules(false)
	if err != nil || len(got) != 2 {
		t.Fatalf("read back = %+v, %v", got, err)
	}
	if got[0].Name != "known" {
		t.Fatalf("rule 0 name = %q, want the preserved %q", got[0].Name, "known")
	}
	if got[1].Name == "" || got[1].Name == "known" {
		t.Fatalf("rule 1 name = %q, want a fresh unique name", got[1].Name)
	}
}

// Writing the rules already in place runs no write at all: not even the
// temporary file is created.
func TestSafeSetTrackerRulesUnchangedWritesNothing(t *testing.T) {
	r, _ := trackerTestRepo(t)

	rules := []TrackerRule{{Name: "mine", Regex: "x", URL: "https://x"}}
	if err := r.SafeSetTrackerRules(rules, nil, nil); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	cmdLog := NewCommandLog()
	logged := r.WithCommandLog(cmdLog)
	if err := logged.SafeSetTrackerRules(rules, rules, nil); err != nil {
		t.Fatalf("unchanged write: %v", err)
	}
	records, _ := cmdLog.Snapshot()
	for _, rec := range records {
		joined := strings.Join(rec.Args, " ")
		if strings.Contains(joined, "mktemp") || strings.Contains(joined, "mv ") {
			t.Fatalf("an unchanged write ran a file write command: %v", rec.Args)
		}
	}
}

// A read error carried in refuses the write before anything runs.
func TestSafeSetTrackerRulesReadErrRefuses(t *testing.T) {
	r, clone := trackerTestRepo(t)
	writeFileBytes(t, clone, []byte("[issuetracker \"a\"]\n\tregex = x\n\turl = https://x\n"))
	before, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}

	readErr := errors.New("simulated read failure")
	err = r.SafeSetTrackerRules([]TrackerRule{{Name: "n", Regex: "y", URL: "https://y"}}, nil, readErr)
	if !errors.Is(err, readErr) {
		t.Fatalf("err = %v, want it to wrap the read error", err)
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("file changed despite the read error")
	}
}

// Newlines and other characters git configuration cannot hold are rejected
// before any write.
func TestSafeSetTrackerRulesRejectsNewlines(t *testing.T) {
	r, clone := trackerTestRepo(t)
	writeFileBytes(t, clone, []byte("# content\n"))
	before, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}

	for _, rules := range [][]TrackerRule{
		{{Name: "n", Regex: "line\nbreak", URL: "https://x"}},
		{{Name: "n", Regex: "x", URL: "https://x/\ry"}},
		{{Name: "bad\nname", Regex: "x", URL: "https://x"}},
	} {
		if err := r.SafeSetTrackerRules(rules, nil, nil); err == nil {
			t.Fatalf("write of %+v succeeded, want a rejection", rules)
		}
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("file changed despite invalid input")
	}
}

// A broken clone-local file fails the re-read and refuses the write: the
// user repairs their file instead of losing it to a replacement.
func TestSafeSetTrackerRulesBrokenFileRefuses(t *testing.T) {
	r, clone := trackerTestRepo(t)
	broken := []byte("[issuetracker \"a\"\nregex = x\n")
	writeFileBytes(t, clone, broken)

	err := r.SafeSetTrackerRules([]TrackerRule{{Name: "n", Regex: "y", URL: "https://y"}}, nil, nil)
	if err == nil {
		t.Fatal("write over a broken file succeeded")
	}
	if errors.Is(err, ErrTrackerRulesChanged) {
		t.Fatalf("broken file misreported as an external change: %v", err)
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(broken) {
		t.Fatalf("broken file overwritten:\nwant:\n%s\ngot:\n%s", broken, after)
	}
}

// When the live rules no longer match what the caller read, the write is
// refused with ErrTrackerRulesChanged and the external edit survives.
func TestSafeSetTrackerRulesExternalChangeRefuses(t *testing.T) {
	r, clone := trackerTestRepo(t)

	original := []TrackerRule{{Name: "orig", Regex: "x", URL: "https://x"}}
	if err := r.SafeSetTrackerRules(original, nil, nil); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	// Someone else replaces the rules after the caller read them.
	outside := []TrackerRule{{Name: "outside", Regex: "z", URL: "https://z"}}
	if err := r.SafeSetTrackerRules(outside, original, nil); err != nil {
		t.Fatalf("outside write: %v", err)
	}
	before, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}

	err = r.SafeSetTrackerRules([]TrackerRule{{Name: "mine", Regex: "y", URL: "https://y"}}, original, nil)
	if !errors.Is(err, ErrTrackerRulesChanged) {
		t.Fatalf("err = %v, want ErrTrackerRulesChanged", err)
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("external edit overwritten")
	}
	if got, err := r.TrackerRules(false); err != nil || len(got) != 1 || got[0].Name != "outside" {
		t.Fatalf("rules after refused write = %+v, %v; want the external edit", got, err)
	}
}

// An edit landing before the write — a comment, another section — is
// carried into the replacement: the write preserves the file's content as
// it is when the write happens, so nothing the user wrote outside the
// issuetracker sections is ever lost to it.
func TestSafeSetTrackerRulesPreservesContentEdits(t *testing.T) {
	r, clone := trackerTestRepo(t)

	original := "# the user's own comment\n[other]\n\tkey = value\n"
	writeFileBytes(t, clone, []byte(original))

	rules := []TrackerRule{{Name: "seed", Regex: "x", URL: "https://x"}}
	if err := r.SafeSetTrackerRules(rules, nil, nil); err != nil {
		t.Fatalf("seed write: %v", err)
	}
	current, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	// The edit lands ahead of every section: appending at the end would
	// fall inside the trailing issuetracker section, where it belongs to
	// the rules being replaced.
	writeFileBytes(t, clone, append([]byte("# a comment added before the write\n"), current...))

	if err := r.SafeSetTrackerRules([]TrackerRule{{Name: "seed", Regex: "y", URL: "https://y"}}, rules, nil); err != nil {
		t.Fatalf("the write with a content edit in place failed: %v", err)
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	text := string(after)
	if !strings.Contains(text, "the user's own comment") || !strings.Contains(text, "a comment added before the write") || !strings.Contains(text, "key = value") {
		t.Fatalf("content outside the issuetracker sections lost:\n%s", text)
	}
	if got, err := r.TrackerRules(false); err != nil || len(got) != 1 || got[0].Regex != "y" {
		t.Fatalf("rules after write = %+v, %v; want the new rule", got, err)
	}
}

// An edit racing inside the write itself — between the file read the
// replacement is built from and the move putting it in place — refuses the
// write instead of being silently overwritten: the move compares the live
// file byte for byte with what the replacement was built from.
func TestSafeSetTrackerRulesRacingEditRefuses(t *testing.T) {
	r, clone := trackerTestRepo(t)

	original := "# the user's own comment\n"
	writeFileBytes(t, clone, []byte(original))

	rules := []TrackerRule{{Name: "seed", Regex: "x", URL: "https://x"}}
	if err := r.SafeSetTrackerRules(rules, nil, nil); err != nil {
		t.Fatalf("seed write: %v", err)
	}

	// The gate edits the file underneath the write the moment the move is
	// invoked — inside the window the byte comparison covers — and then lets
	// the command run.
	sabotaged := &gateExecutor{inner: &LocalExecutor{Dir: r.Exec.(*LocalExecutor).Dir}}
	sabotaged.failOn = func(args []string) bool {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "mv --") && !strings.Contains(joined, "base64 -d") {
			current, err := os.ReadFile(clone)
			if err != nil {
				t.Fatal(err)
			}
			writeFileBytes(t, clone, append(current, []byte("# racing comment\n")...))
		}
		return false // let the move run; the byte guard must refuse it
	}
	gated := New(sabotaged)

	err := gated.SafeSetTrackerRules([]TrackerRule{{Name: "seed", Regex: "y", URL: "https://y"}}, rules, nil)
	if !errors.Is(err, ErrTrackerRulesChanged) {
		t.Fatalf("err = %v, want ErrTrackerRulesChanged for the racing edit", err)
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(after), "# racing comment\n") {
		t.Fatalf("the racing edit was overwritten:\n%s", after)
	}
	entries, err := os.ReadDir(filepath.Dir(clone))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "branchline-tmp") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}

// A transformation producing exactly the bytes already there writes nothing
// at all: clearing the rules of a file without issuetracker sections leaves
// it byte for byte as it is, and never creates a missing file.
func TestSafeSetTrackerRulesIdenticalBytesWriteNothing(t *testing.T) {
	r, clone := trackerTestRepo(t)

	if err := r.SafeSetTrackerRules(nil, nil, nil); err != nil {
		t.Fatalf("clear without a file: %v", err)
	}
	if _, err := os.Stat(clone); !os.IsNotExist(err) {
		t.Fatalf("clearing nothing created the file: %v", err)
	}

	other := "# only other content\n[other]\n\tkey = value\n"
	writeFileBytes(t, clone, []byte(other))
	if err := r.SafeSetTrackerRules(nil, nil, nil); err != nil {
		t.Fatalf("clear with only other content: %v", err)
	}
	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != other {
		t.Fatalf("the byte-identical write rewrote the file")
	}
}

// A failure in the middle of the write — here injected at the move replacing
// the target — leaves the original file byte for byte intact and no
// temporary file behind in the directory.
func TestSafeSetTrackerRulesMidWriteFailureKeepsOriginal(t *testing.T) {
	r, clone := trackerTestRepo(t)

	original := []byte("# user's own comment\n[issuetracker \"old\"]\n\tregex = x\n\turl = https://x\n")
	writeFileBytes(t, clone, original)

	gate := &gateExecutor{
		inner: &LocalExecutor{Dir: r.Exec.(*LocalExecutor).Dir},
		failOn: func(args []string) bool {
			// The move step is its own invocation carrying no payload: its
			// script moves the temporary file and never pipes through
			// base64 the way the write step does.
			return strings.Contains(strings.Join(args, " "), "mv --") && !strings.Contains(strings.Join(args, " "), "base64 -d")
		},
	}
	gated := New(gate)

	err := gated.SafeSetTrackerRules(
		[]TrackerRule{{Name: "new", Regex: "y", URL: "https://y"}},
		[]TrackerRule{{Name: "old", Regex: "x", URL: "https://x"}},
		nil,
	)
	if err == nil {
		t.Fatal("the injected mid-write failure did not surface")
	}

	after, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Fatalf("original file altered by the failed write:\nwant:\n%s\ngot:\n%s", original, after)
	}
	entries, err := os.ReadDir(filepath.Dir(clone))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "branchline-tmp") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}

// Escaping and section stripping round-trip through real git: backslashes
// (including trailing ones), quotes, comment markers and leading/trailing
// whitespace read back verbatim; deprecated [issuetracker.name] and
// mixed-case headers are stripped; comments ending in a backslash, other
// sections mentioning issuetracker, and multiline values looking like a
// header survive byte for byte.
func TestSafeSetTrackerRulesEscapingAndSectionStripping(t *testing.T) {
	r, clone := trackerTestRepo(t)

	beforeOther := "# comment mentioning [issuetracker \"fake\"] and ending in \\\n"
	afterOther := "[other \"issuetracker\"]\n" +
		"\tissuetracker = yes\n" +
		"\tmulti = \"hello \\\n" +
		"# inside quote \\\n" +
		"[issuetracker \\\"not-a-section\\\"]\"\n"
	seed := beforeOther +
		"[issuetracker.legacy]\n" +
		"\tregex = old1\n" +
		"\turl = https://old1.example.com/$0\n" +
		"[IssueTracker \"Mixed\"] # comment ending in \\\n" +
		"\tregex = old2 # inline comment ending in \\\n" +
		"\t# comment inside section ending in \\\n" +
		"\turl = https://old2.example.com/$0\n" +
		afterOther
	writeFileBytes(t, clone, []byte(seed))

	expected, err := r.TrackerRulesStrict()
	if err != nil || len(expected) != 2 {
		t.Fatalf("seed strict read = %+v, %v; want 2 legacy rules", expected, err)
	}

	next := []TrackerRule{
		{Name: `n"a\m#e; [1]`, Regex: `  "a\b#c;d"  `, URL: `  https://x.example.com/a\b#c;d/$1  `},
		{Name: "trail", Regex: "a\\", URL: "\thttps://y.example.com/\\$1\t"},
	}
	if err := r.SafeSetTrackerRules(next, expected, nil); err != nil {
		t.Fatalf("SafeSetTrackerRules: %v", err)
	}

	got, err := r.TrackerRulesStrict()
	if err != nil || len(got) != len(next) {
		t.Fatalf("strict read back = %+v, %v; want %d rules", got, err, len(next))
	}
	for i := range next {
		if got[i] != next[i] {
			t.Fatalf("rule %d = %+v, want %+v", i, got[i], next[i])
		}
	}
	lenient, err := r.TrackerRules(false)
	if err != nil || len(lenient) != len(next) {
		t.Fatalf("lenient read back = %+v, %v", lenient, err)
	}
	for i := range next {
		if lenient[i] != next[i] {
			t.Fatalf("lenient rule %d = %+v, want %+v", i, lenient[i], next[i])
		}
	}

	// Clearing all rules leaves only the non-issuetracker bytes verbatim.
	if err := r.SafeSetTrackerRules(nil, got, nil); err != nil {
		t.Fatalf("clear rules: %v", err)
	}
	raw, err := os.ReadFile(clone)
	if err != nil {
		t.Fatal(err)
	}
	wantRemaining := beforeOther + afterOther
	if string(raw) != wantRemaining {
		t.Fatalf("remaining bytes after clear:\nwant:\n%q\ngot:\n%q", wantRemaining, string(raw))
	}
}

// Racing edge cases between temporary file creation and the move: a missing
// file appearing, an existing empty file vanishing, and a cleanup failure
// naming the temporary file in the returned error.
func TestSafeSetTrackerRulesRaceAppearedEmptyAndCleanErr(t *testing.T) {
	// 1. File absent at read, appears before the move.
	r1, clone1 := trackerTestRepo(t)
	race1 := &gateExecutor{
		inner: &LocalExecutor{Dir: r1.Exec.(*LocalExecutor).Dir},
		failOn: func(args []string) bool {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "mv --") && !strings.Contains(joined, "base64 -d") {
				writeFileBytes(t, clone1, []byte("# appeared\n"))
			}
			return false
		},
	}
	err := New(race1).SafeSetTrackerRules([]TrackerRule{{Name: "a", Regex: "x", URL: "https://x"}}, nil, nil)
	if !errors.Is(err, ErrTrackerRulesChanged) {
		t.Fatalf("appeared-file race err = %v, want ErrTrackerRulesChanged", err)
	}
	if raw, err := os.ReadFile(clone1); err != nil || string(raw) != "# appeared\n" {
		t.Fatalf("appeared file overwritten: %q, %v", string(raw), err)
	}
	entries, err := os.ReadDir(filepath.Dir(clone1))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "branchline-tmp") {
			t.Fatalf("temporary file left behind after appeared race: %s", e.Name())
		}
	}

	// 2. Existing 0-byte file deleted before the move.
	r2, clone2 := trackerTestRepo(t)
	writeFileBytes(t, clone2, nil)
	race2 := &gateExecutor{
		inner: &LocalExecutor{Dir: r2.Exec.(*LocalExecutor).Dir},
		failOn: func(args []string) bool {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "mv --") && !strings.Contains(joined, "base64 -d") {
				if rmErr := os.Remove(clone2); rmErr != nil {
					t.Fatal(rmErr)
				}
			}
			return false
		},
	}
	err = New(race2).SafeSetTrackerRules([]TrackerRule{{Name: "a", Regex: "x", URL: "https://x"}}, nil, nil)
	if !errors.Is(err, ErrTrackerRulesChanged) {
		t.Fatalf("deleted-empty-file race err = %v, want ErrTrackerRulesChanged", err)
	}
	if _, statErr := os.Stat(clone2); !os.IsNotExist(statErr) {
		t.Fatalf("deleted empty file recreated by refused move: %v", statErr)
	}
	entries, err = os.ReadDir(filepath.Dir(clone2))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "branchline-tmp") {
			t.Fatalf("temporary file left behind after empty-file race: %s", e.Name())
		}
	}

	// 3. When both the move and the cleanup fail, the error says so and names
	// the temporary file prefix.
	r3, clone3 := trackerTestRepo(t)
	writeFileBytes(t, clone3, []byte("# original\n"))
	failMoveAndClean := &gateExecutor{
		inner: &LocalExecutor{Dir: r3.Exec.(*LocalExecutor).Dir},
		failOn: func(args []string) bool {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "mv --") && !strings.Contains(joined, "base64 -d") {
				return true
			}
			return strings.Contains(joined, "rm -f --") && !strings.Contains(joined, "mktemp")
		},
	}
	err = New(failMoveAndClean).SafeSetTrackerRules([]TrackerRule{{Name: "a", Regex: "x", URL: "https://x"}}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "branchline-tmp.") || !strings.Contains(err.Error(), "removing the temporary file") {
		t.Fatalf("cleanup failure error = %v, want explicit mention of branchline-tmp. removal failure", err)
	}
	// Clean up the intentionally leaked temp file from the simulated rm failure.
	entries, err = os.ReadDir(filepath.Dir(clone3))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "branchline-tmp.") {
			_ = os.Remove(filepath.Join(filepath.Dir(clone3), e.Name()))
		}
	}
}

// In a linked worktree, SafeSetTrackerRules and TrackerRulesStrict read and
// write that worktree's own git-path issuetracker file independently from
// the main worktree, and SharedTrackerRules reads the linked worktree's own
// .issuetracker.
func TestTrackerRulesLinkedWorktree(t *testing.T) {
	isolatedGlobalConfig(t)
	root := t.TempDir()
	mainDir := filepath.Join(root, "main repo")
	if err := os.MkdirAll(mainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCLI(t, mainDir, "init", "-q", "-b", "main")
	runGitCLI(t, mainDir, "config", "user.name", "Test")
	runGitCLI(t, mainDir, "config", "user.email", "test@example.com")
	writeFileBytes(t, filepath.Join(mainDir, "a.txt"), []byte("one\n"))
	runGitCLI(t, mainDir, "add", "a.txt")
	runGitCLI(t, mainDir, "commit", "-q", "-m", "initial")

	wtDir := filepath.Join(root, "linked café")
	runGitCLI(t, mainDir, "worktree", "add", "-q", "-b", "wt-branch", wtDir)

	mainRepo := New(&LocalExecutor{Dir: mainDir})
	wtRepo := New(&LocalExecutor{Dir: wtDir})

	mainRule := []TrackerRule{{Name: "main", Regex: `M-(\d+)`, URL: "https://main.example.com/$1"}}
	wtRule := []TrackerRule{{Name: "wt", Regex: `W-(\d+)`, URL: "https://wt.example.com/$1"}}

	if err := mainRepo.SafeSetTrackerRules(mainRule, nil, nil); err != nil {
		t.Fatalf("main write: %v", err)
	}
	if err := wtRepo.SafeSetTrackerRules(wtRule, nil, nil); err != nil {
		t.Fatalf("worktree write: %v", err)
	}

	gotMain, err := mainRepo.TrackerRulesStrict()
	if err != nil || len(gotMain) != 1 || gotMain[0] != mainRule[0] {
		t.Fatalf("main read = %+v, %v; want %+v", gotMain, err, mainRule)
	}
	gotWT, err := wtRepo.TrackerRulesStrict()
	if err != nil || len(gotWT) != 1 || gotWT[0] != wtRule[0] {
		t.Fatalf("worktree read = %+v, %v; want %+v", gotWT, err, wtRule)
	}

	// Verify the linked worktree wrote into its own --git-path file.
	wtPath, err := wtRepo.trackerFile(false)
	if err != nil {
		t.Fatalf("wt trackerFile: %v", err)
	}
	if !filepath.IsAbs(wtPath) {
		wtPath = filepath.Join(wtDir, wtPath)
	}
	if _, err := os.Stat(wtPath); err != nil {
		t.Fatalf("linked worktree issuetracker file missing at %s: %v", wtPath, err)
	}

	// Shared .issuetracker is read from the linked worktree's working tree.
	writeFileBytes(t, filepath.Join(wtDir, ".issuetracker"), []byte("[issuetracker \"s\"]\n\tregex = S-(\\\\d+)\n\turl = https://shared.example.com/$1\n"))
	gotShared, err := wtRepo.SharedTrackerRules()
	if err != nil || len(gotShared) != 1 || gotShared[0].Regex != `S-(\d+)` {
		t.Fatalf("worktree shared read = %+v, %v", gotShared, err)
	}
}
