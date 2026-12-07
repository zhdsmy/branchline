package git_test

// The local leg of the CommitBoxConfig matrix and the shared case runner:
// each case shapes the repository's own configuration, then the oracle —
// CommitTemplateText and CommitGPGSign, the previous readers — and the
// merged read answer the same question in the same repository, compared
// verbatim, with the invocations counted.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

// localCommitBoxOps implements the matrix harness for repositories on this
// machine.
func localCommitBoxOps() commitBoxOps {
	return commitBoxOps{
		initRepo: func(t *testing.T, name string) string {
			t.Helper()
			dir, _ := initCommittedLocal(t, name)
			return dir
		},
		appendConfig: func(t *testing.T, dir, text string) {
			t.Helper()
			cfg := filepath.Join(dir, ".git", "config")
			old, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatalf("read .git/config: %v", err)
			}
			if err := os.WriteFile(cfg, append(old, []byte(text)...), 0o644); err != nil {
				t.Fatalf("write .git/config: %v", err)
			}
		},
		writeFile: func(t *testing.T, path, text string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		},
		writeInclude: func(t *testing.T, name, text string) string {
			t.Helper()
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatalf("write include file: %v", err)
			}
			return path
		},
		scratchDir: func(t *testing.T) string {
			t.Helper()
			return t.TempDir()
		},
		configWrite: func(t *testing.T, dir string, args ...string) {
			t.Helper()
			localGit(t, dir, args...)
		},
		newRepo: func(t *testing.T, dir string) *git.Repo {
			t.Helper()
			return git.New(&git.LocalExecutor{Dir: dir})
		},
		newCountedRepo: func(t *testing.T, dir string) (*git.Repo, *commitBoxCounter) {
			t.Helper()
			ex := &git.LocalExecutor{Dir: dir}
			counter := &commitBoxCounter{real: ex}
			return git.New(counter), counter
		},
	}
}

// runCommitBoxMatrix runs every HOME-independent case of the CommitBoxConfig
// matrix against one leg's primitives. The HOME-shaped cases run per leg
// because a server expands its own HOME.
func runCommitBoxMatrix(t *testing.T, ops commitBoxOps) {
	t.Helper()

	t.Run("NothingSet", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-none")
		// The fixture seeds commit.gpgsign=false; the nothing-set case unsets
		// it so the merged read exits 1 with no match at all.
		ops.configWrite(t, dir, "config", "--unset", "commit.gpgsign")
		assertCommitBox(t, ops, dir, 1)
	})

	t.Run("TemplateWithCommentsAndSemicolonChar", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-template")
		scratch := ops.scratchDir(t)
		ops.writeFile(t, filepath.Join(scratch, "tpl.txt"), "; a semicolon comment\nsubject line\n\nbody line\n; tail comment\n\n\n")
		ops.configWrite(t, dir, "config", "commit.template", filepath.Join(scratch, "tpl.txt"))
		ops.configWrite(t, dir, "config", "core.commentchar", ";")
		assertCommitBox(t, ops, dir, 2)
	})

	t.Run("RelativeTemplatePath", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-relative")
		ops.writeFile(t, filepath.Join(dir, "tpl.txt"), "# comment\nrelative subject\n")
		ops.configWrite(t, dir, "config", "commit.template", "tpl.txt")
		assertCommitBox(t, ops, dir, 2)
	})

	t.Run("MissingTemplateFile", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-missing")
		scratch := ops.scratchDir(t)
		ops.configWrite(t, dir, "config", "commit.template", filepath.Join(scratch, "does-not-exist.txt"))
		assertCommitBox(t, ops, dir, 2)
	})

	// The valueless form of commit.template — written directly, git config
	// cannot produce it — makes the typed --path read fail, which the old
	// pipeline reads as no template; the merged read falls back to it.
	t.Run("ValuelessTemplate", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-valueless-template")
		ops.appendConfig(t, dir, "[commit]\n\ttemplate\n")
		assertCommitBox(t, ops, dir, 2)
	})

	// A key set twice answers its last value, exactly as --get does.
	t.Run("TemplateSetTwice", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-twice")
		scratch := ops.scratchDir(t)
		ops.writeFile(t, filepath.Join(scratch, "first.txt"), "# first\nfirst subject\n")
		ops.writeFile(t, filepath.Join(scratch, "second.txt"), "# second\nsecond subject\n")
		ops.configWrite(t, dir, "config", "--add", "commit.template", filepath.Join(scratch, "first.txt"))
		ops.configWrite(t, dir, "config", "--add", "commit.template", filepath.Join(scratch, "second.txt"))
		assertCommitBox(t, ops, dir, 2)
	})

	t.Run("TemplateThroughInclude", func(t *testing.T) {
		runCommitBoxTemplateThroughInclude(t, ops)
	})

	// Typed --path reads validate every occurrence of commit.template while
	// scanning: a valueless entry followed by a valid path makes --path fail,
	// which CommitTemplateText treats as no template, so the merged read must
	// fall back instead of answering the last occurrence alone.
	t.Run("TemplateValuelessEarlierValidLater", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-tpl-bad-earlier")
		scratch := ops.scratchDir(t)
		tpl := filepath.Join(scratch, "valid.txt")
		ops.writeFile(t, tpl, "# comment\nvalid subject\n")
		ops.appendConfig(t, dir, "[commit]\n\ttemplate\n\ttemplate = "+tpl+"\n")
		assertCommitBox(t, ops, dir, 2)
		product, _ := ops.newCountedRepo(t, dir)
		got := product.CommitBoxConfig()
		if got.Template != "" || got.TemplateErr != nil {
			t.Fatalf("valueless-then-valid template = (%q, %v), want (\"\", nil)", got.Template, got.TemplateErr)
		}
	})

	// Typed --bool reads validate every occurrence of commit.gpgsign while
	// scanning: an invalid boolean followed by true makes --bool fail, which
	// CommitGPGSign answers as false, so the merged read must fall back
	// instead of accepting the last occurrence alone.
	t.Run("SignBadEarlierValidLater", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-sign-bad-earlier")
		ops.configWrite(t, dir, "config", "--unset", "commit.gpgsign")
		ops.appendConfig(t, dir, "[commit]\n\tgpgsign = maybe\n\tgpgsign = true\n")
		assertCommitBox(t, ops, dir, 2)
		product, _ := ops.newCountedRepo(t, dir)
		if product.CommitBoxConfig().GPGSign {
			t.Fatal("invalid-then-true gpgsign answered true, want false")
		}
	})

	t.Run("SignValues", func(t *testing.T) {
		cases := []struct {
			name     string
			line     string // the configuration line's value part
			viaCLI   bool   // write through git config instead of appending
			fallBack bool   // the value defeats the merged read's own boolean parse
		}{
			{"true", "gpgsign = true", true, false},
			{"yes", "gpgsign = yes", true, false},
			{"on", "gpgsign = on", true, false},
			{"one", "gpgsign = 1", true, false},
			{"TRUE", "gpgsign = TRUE", true, false},
			{"false", "gpgsign = false", true, false},
			{"no", "gpgsign = no", true, false},
			{"off", "gpgsign = off", true, false},
			{"zero", "gpgsign = 0", true, false},
			{"empty", "gpgsign =", false, false},
			{"valueless", "gpgsign", false, false},
			{"two", "gpgsign = 2", true, true},
			{"quoted-spaces", `gpgsign = " true "`, false, true},
			{"maybe", "gpgsign = maybe", true, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := ops.initRepo(t, "cb-sign")
				ops.configWrite(t, dir, "config", "--unset", "commit.gpgsign")
				if tc.viaCLI {
					parts := strings.SplitN(tc.line, " = ", 2)
					ops.configWrite(t, dir, "config", "commit.gpgsign", parts[1])
				} else {
					ops.appendConfig(t, dir, "[commit]\n\t"+tc.line+"\n")
				}
				want := int64(1)
				if tc.fallBack {
					// The merged read plus the fallback's own boolean lookup.
					want = 2
				}
				assertCommitBox(t, ops, dir, want)
			})
		}
	})

	t.Run("CommentChars", func(t *testing.T) {
		cases := []struct {
			name  string
			value string // empty means the empty-value form
		}{
			{"auto", "auto"},
			{"two-chars", "ab"},
			{"section-sign", "§"},
			{"empty", ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := ops.initRepo(t, "cb-chars")
				scratch := ops.scratchDir(t)
				// The template carries one line per comment character: the
				// strip the oracle and the merged read compute only agrees
				// when both pick the same character.
				ops.writeFile(t, filepath.Join(scratch, "tpl.txt"), "# hash line\n; semi line\n§ section line\ncontent\n")
				ops.configWrite(t, dir, "config", "commit.template", filepath.Join(scratch, "tpl.txt"))
				if tc.name == "empty" {
					ops.appendConfig(t, dir, "[core]\n\tcommentchar =\n")
				} else {
					ops.configWrite(t, dir, "config", "core.commentchar", tc.value)
				}
				assertCommitBox(t, ops, dir, 2)
			})
		}
	})

	// The valueless form of core.commentChar reads as an empty value, which
	// means '#'.
	t.Run("ValuelessCommentChar", func(t *testing.T) {
		dir := ops.initRepo(t, "cb-valueless-char")
		scratch := ops.scratchDir(t)
		ops.writeFile(t, filepath.Join(scratch, "tpl.txt"), "# hash line\ncontent\n")
		ops.configWrite(t, dir, "config", "commit.template", filepath.Join(scratch, "tpl.txt"))
		ops.appendConfig(t, dir, "[core]\n\tcommentchar\n")
		assertCommitBox(t, ops, dir, 2)
	})

	// Template values carrying %( or :( fall back to the typed --path read
	// because path expansion may treat them specially; both sides answer the
	// literal file. The fallback costs the merged read plus the typed path
	// lookup, the file read and the comment character lookup.
	t.Run("TemplateSpecialPrefixes", func(t *testing.T) {
		for _, prefix := range []string{"%(", ":("} {
			t.Run(strings.ReplaceAll(prefix, "(", "paren"), func(t *testing.T) {
				dir := ops.initRepo(t, "cb-special")
				scratch := ops.scratchDir(t)
				target := filepath.Join(scratch, prefix+"tpl.txt")
				ops.writeFile(t, target, "# special\nspecial subject\n")
				ops.configWrite(t, dir, "config", "commit.template", target)
				assertCommitBox(t, ops, dir, 4)
			})
		}
	})

	// A configuration git cannot parse fails the merged read itself: the
	// fallback reads the same failure back and answers exactly what the old
	// pipeline did — no template, no signing, no error — costing the merged
	// read plus the two failed single lookups.
	t.Run("BrokenConfigFallsBack", func(t *testing.T) {
		runCommitBoxBrokenConfigFallsBack(t, ops)
	})
}

func runCommitBoxTemplateThroughInclude(t *testing.T, ops commitBoxOps) {
	t.Helper()
	dir := ops.initRepo(t, "cb-include")
	scratch := ops.scratchDir(t)
	ops.writeFile(t, filepath.Join(scratch, "inc.tpl"), "# inc\nincluded subject\n")
	inc := ops.writeInclude(t, "cb.inc", "[commit]\n\ttemplate = "+filepath.Join(scratch, "inc.tpl")+"\n")
	ops.appendConfig(t, dir, "[include]\n\tpath = "+inc+"\n")
	assertCommitBox(t, ops, dir, 2)
}

func runCommitBoxBrokenConfigFallsBack(t *testing.T, ops commitBoxOps) {
	t.Helper()
	dir := ops.initRepo(t, "cb-broken")
	ops.writeFile(t, filepath.Join(dir, ".git", "config"), "[broken\n")
	assertCommitBox(t, ops, dir, 3)
}

// TestCommitBoxConfigMatrixLocal runs the CommitBoxConfig matrix against
// repositories on this machine.
func TestCommitBoxConfigMatrixLocal(t *testing.T) {
	runCommitBoxMatrix(t, localCommitBoxOps())
}
