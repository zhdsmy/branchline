package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitCheckIgnore reports whether git check-ignore answers the path ignored.
// The probe runs against the test's own temporary repository only, and
// reads nothing but the exit code: the output is C-quoted for the unusual
// names under test, so comparing text would misread the answer.
func gitCheckIgnore(t *testing.T, dir, path string) bool {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "check-ignore", "--", path)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true
	}
	if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
		return false
	}
	t.Fatalf("git check-ignore %q: %v\n%s", path, err, out)
	return false
}

// writeGitignoreRule replaces the fixture's .gitignore with exactly rule.
func writeGitignoreRule(t *testing.T, dir, rule string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(rule+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ignoreRuleTexts flattens the rules to their pattern lines.
func ignoreRuleTexts(rules []IgnoreRule) []string {
	var out []string
	for _, r := range rules {
		out = append(out, r.Pattern)
	}
	return out
}

// IgnoreRules offers the exact file first, then the extension, then the
// parent folders nearest first. Characters glob syntax reads — backslash,
// star, question mark and the opening bracket — are escaped, the trailing
// spaces of a line's final component one per space, and the file's own row
// is anchored at the top of the repository while the folders end in a
// slash.
func TestIgnoreRulesShapes(t *testing.T) {
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"a.txt", []string{"/a.txt", "*.txt"}},
		{"src/gen/out.txt", []string{"/src/gen/out.txt", "*.txt", "/src/gen/", "/src/"}},
		{"top/deep/out", []string{"/top/deep/out", "/top/deep/", "/top/"}},
		{".env", []string{"/.env"}},
		{".env.local", []string{"/.env.local", "*.local"}},
		{"a[1].log", []string{"/a\\[1].log", "*.log"}},
		{"star*.log", []string{"/star\\*.log", "*.log"}},
		{"q?.log", []string{"/q\\?.log", "*.log"}},
		{"back\\slash.log", []string{"/back\\\\slash.log", "*.log"}},
		{"end .log", []string{"/end .log", "*.log"}},
		{"trail.txt ", []string{"/trail.txt\\ ", "*.txt\\ "}},
		{"multi  ", []string{"/multi\\ \\ "}},
		{"s t /gen/out.txt", []string{"/s t /gen/out.txt", "*.txt", "/s t /gen/", "/s t /"}},
		{"dir /x", []string{"/dir /x", "/dir /"}},
		{"d/gen.log", []string{"/d/gen.log", "*.log", "/d/"}},
		{"#hash.txt", []string{"/#hash.txt", "*.txt"}},
		{"!bang.txt", []string{"/!bang.txt", "*.txt"}},
		{"f.x[1", []string{"/f.x\\[1", "*.x\\[1"}},
	} {
		got := ignoreRuleTexts(IgnoreRules(tc.path))
		if len(got) != len(tc.want) {
			t.Fatalf("IgnoreRules(%q) = %q, want %q", tc.path, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Errorf("IgnoreRules(%q)[%d] = %q, want %q", tc.path, i, got[i], tc.want[i])
			}
		}
	}

	// The kind of every rule names its shape: the file itself, its
	// extension, or a folder.
	kinds := map[string]int{}
	for _, r := range IgnoreRules("src/gen/out.txt") {
		kinds[r.Kind]++
	}
	if kinds["file"] != 1 || kinds["extension"] != 1 || kinds["folder"] != 2 {
		t.Fatalf("kinds of src/gen/out.txt = %v, want one file, one extension, two folders", kinds)
	}

	// A path with a newline in it cannot be written on one gitignore line,
	// so it offers nothing.
	if got := IgnoreRules("bad\nname.txt"); len(got) != 0 {
		t.Fatalf("IgnoreRules of a newline path = %q, want none", ignoreRuleTexts(got))
	}
	if got := IgnoreRules("dir/bad\nname.txt"); len(got) != 0 {
		t.Fatalf("IgnoreRules of a nested newline path = %q, want none", ignoreRuleTexts(got))
	}
}

// Every rule IgnoreRules offers is judged by git check-ignore itself: the
// file the rule stands for is ignored, and the near neighbors the glob
// syntax would catch without the escaping stay unignored — an a1.txt beside
// an a[1].txt, a starX.txt beside a star*.txt, a file of the same name in
// another folder.
func TestIgnoreRulesCheckIgnore(t *testing.T) {
	type probe struct {
		path string
		want bool
	}
	for _, tc := range []struct {
		name      string
		target    string
		ruleIdx   int // the rule of IgnoreRules(target) under test
		makeFiles []string
		probes    []probe
	}{
		{
			name:   "plain nested file",
			target: "src/gen/out.txt",
			// The extension rule: out.txt inside src/gen is ignored, and so
			// is one anywhere else in the tree, but the sibling out.md is not.
			ruleIdx:   1,
			makeFiles: []string{"src/gen/out.txt", "src/gen/out.md", "other/x.txt"},
			probes: []probe{
				{"src/gen/out.txt", true},
				{"src/gen/out.md", false},
				{"other/x.txt", true},
				{"src/gen/out.text", false},
			},
		},
		{
			name:   "exact file rule is anchored",
			target: "src/gen/out.txt",
			// The exact row matches only the file itself: the same file name
			// in another folder does not ignore.
			ruleIdx:   0,
			makeFiles: []string{"src/gen/out.txt", "x/src/gen/out.txt"},
			probes: []probe{
				{"src/gen/out.txt", true},
				{"x/src/gen/out.txt", false},
				{"src/gen/out.txt2", false},
			},
		},
		{
			name:   "folder rule covers contents only",
			target: "src/gen/out.txt",
			// The nearest folder row: everything inside src/gen is ignored,
			// the folder src itself is not part of it, and the same file a
			// step outside the anchor is untouched.
			ruleIdx:   2,
			makeFiles: []string{"src/gen/out.txt", "src/gen/nested/more.txt", "src/other.txt", "x/src/gen/out.txt"},
			probes: []probe{
				{"src/gen/out.txt", true},
				{"src/gen/nested/more.txt", true},
				{"src/other.txt", false},
				{"x/src/gen/out.txt", false},
			},
		},
		{
			name:      "brackets escaped",
			target:    "a[1].txt",
			ruleIdx:   0,
			makeFiles: []string{"a[1].txt", "a1.txt"},
			probes: []probe{
				{"a[1].txt", true},
				{"a1.txt", false},
			},
		},
		{
			name:      "star escaped",
			target:    "star*.txt",
			ruleIdx:   0,
			makeFiles: []string{"star*.txt", "starX.txt"},
			probes: []probe{
				{"star*.txt", true},
				{"starX.txt", false},
			},
		},
		{
			name:      "question escaped",
			target:    "q?.txt",
			ruleIdx:   0,
			makeFiles: []string{"q?.txt", "qa.txt"},
			probes: []probe{
				{"q?.txt", true},
				{"qa.txt", false},
			},
		},
		{
			name:      "backslash escaped",
			target:    `back\slash.txt`,
			ruleIdx:   0,
			makeFiles: []string{`back\slash.txt`, "backslash.txt"},
			probes: []probe{
				{`back\slash.txt`, true},
				{"backslash.txt", false},
			},
		},
		{
			name:      "space inside a name is literal",
			target:    "end .txt",
			ruleIdx:   0,
			makeFiles: []string{"end .txt", "end.txt"},
			probes: []probe{
				{"end .txt", true},
				{"end.txt", false},
			},
		},
		{
			name:      "trailing space escaped",
			target:    "trail.txt ",
			ruleIdx:   0,
			makeFiles: []string{"trail.txt ", "trail.txt"},
			probes: []probe{
				{"trail.txt ", true},
				{"trail.txt", false},
			},
		},
		{
			name:      "trailing space of an extension escaped",
			target:    "x.en ",
			ruleIdx:   1,
			makeFiles: []string{"x.en ", "x.en"},
			probes: []probe{
				{"x.en ", true},
				{"x.en", false},
			},
		},
		{
			name:      "bracket inside an extension escaped",
			target:    "f.x[1",
			ruleIdx:   1,
			makeFiles: []string{"f.x[1", "f.x1"},
			probes: []probe{
				{"f.x[1", true},
				{"f.x1", false},
			},
		},
		{
			name:      "hash start needs no extra escape",
			target:    "#hash.txt",
			ruleIdx:   0,
			makeFiles: []string{"#hash.txt", "hash.txt"},
			probes: []probe{
				{"#hash.txt", true},
				{"hash.txt", false},
			},
		},
		{
			name:      "bang start needs no extra escape",
			target:    "!bang.txt",
			ruleIdx:   0,
			makeFiles: []string{"!bang.txt", "bang.txt"},
			probes: []probe{
				{"!bang.txt", true},
				{"bang.txt", false},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := initRepo(t)
			for _, f := range tc.makeFiles {
				writeFileDeep(t, dir, f, "x\n")
			}
			rules := IgnoreRules(tc.target)
			if tc.ruleIdx >= len(rules) {
				t.Fatalf("IgnoreRules(%q) = %q, want at least %d rules", tc.target, ignoreRuleTexts(rules), tc.ruleIdx+1)
			}
			rule := rules[tc.ruleIdx].Pattern
			writeGitignoreRule(t, dir, rule)
			for _, p := range tc.probes {
				if got := gitCheckIgnore(t, dir, p.path); got != p.want {
					t.Errorf("rule %q: check-ignore %q = %v, want %v", rule, p.path, got, p.want)
				}
			}
		})
	}

	// A folder rule carries its trailing slash into gitignore: the slash is
	// what restricts the row to directories, so a path below the folder is
	// ignored while a same-named file beside the folder — the shape no real
	// tree can hold, but the one the slash alone guards — stays out of the
	// row's reach. The pure table pins the slash itself; this run proves
	// the anchor behavior around it.
	t.Run("folder rows end in a slash", func(t *testing.T) {
		dir := initRepo(t)
		writeFileDeep(t, dir, "build/out.txt", "x\n")
		writeFileDeep(t, dir, "sub/build", "x\n")
		rules := IgnoreRules("build/out.txt")
		folder := ""
		for _, r := range rules {
			if r.Kind == "folder" {
				folder = r.Pattern
			}
		}
		if folder != "/build/" {
			t.Fatalf("folder rule = %q, want /build/", folder)
		}
		writeGitignoreRule(t, dir, folder)
		if !gitCheckIgnore(t, dir, "build/out.txt") {
			t.Error("build/out.txt not ignored under /build/")
		}
		if gitCheckIgnore(t, dir, "sub/build") {
			t.Error("the unrelated file sub/build ignored under /build/")
		}
	})
}

// The rules a file row offers write straight into .gitignore: a bracketed
// extension survives the round trip end to end — the file and every other
// file of the extension ignore, the near neighbor the glob would catch
// without the escaping stays out.
func TestIgnoreRulesThroughAddToGitignore(t *testing.T) {
	dir := initRepo(t)
	writeFileDeep(t, dir, "x.n[1", "x\n")
	writeFileDeep(t, dir, "x.n1", "x\n")
	writeFileDeep(t, dir, "other/y.n[1", "x\n")
	r := New(&LocalExecutor{Dir: dir})

	rules := IgnoreRules("x.n[1")
	var lines []string
	for _, rule := range rules {
		lines = append(lines, rule.Pattern)
	}
	n, err := r.AddToGitignore(strings.Join(lines, "\n"))
	if err != nil || n != len(rules) {
		t.Fatalf("added %d, err %v, want %d", n, err, len(rules))
	}
	for _, p := range []struct {
		path string
		want bool
	}{
		{"x.n[1", true},
		{"x.n1", false},
		{"other/y.n[1", true},
	} {
		if got := gitCheckIgnore(t, dir, p.path); got != p.want {
			t.Errorf("after AddToGitignore: check-ignore %q = %v, want %v", p.path, got, p.want)
		}
	}
	if staged := gitOut(t, dir, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf(".gitignore staged through the rule path: %q", staged)
	}
}
