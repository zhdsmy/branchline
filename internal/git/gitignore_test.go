package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGitignoreTemplates(t *testing.T) {
	list := GitignoreTemplates()
	if len(list) != 24 {
		t.Fatalf("%d templates", len(list))
	}
	found := map[string]string{}
	for _, tpl := range list {
		if strings.TrimSpace(tpl.Patterns) == "" {
			t.Errorf("%s is empty", tpl.Name)
		}
		found[tpl.Name] = tpl.Patterns
	}
	if !strings.Contains(found["Go"], "vendor/") || !strings.Contains(found["macOS"], ".DS_Store") {
		t.Fatalf("Go %q macOS %q", found["Go"], found["macOS"])
	}
	if strings.Contains(found["Go"], "###") || strings.Contains(found["Go"], ".DS_Store") {
		t.Fatalf("templates run into each other: %q", found["Go"])
	}
}

func TestAddToGitignoreSkipsLinesThatAreThere(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, ".gitignore", "*.log\n")
	gitRun(t, dir, "add", ".gitignore")
	gitRun(t, dir, "commit", "-q", "-m", "ignore logs")
	r := New(&LocalExecutor{Dir: dir})

	n, err := r.AddToGitignore("*.log\n\n  build/  \n# Mac\n.DS_Store\n")
	if err != nil || n != 2 {
		t.Fatalf("added %d patterns, err %v", n, err)
	}
	got, _ := r.ReadFile(".gitignore")
	if got != "*.log\nbuild/\n# Mac\n.DS_Store\n" {
		t.Fatalf(".gitignore is %q", got)
	}
	if staged := gitOut(t, dir, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf("staged: %q", staged)
	}

	if n, err := r.AddToGitignore("build/\n.DS_Store"); err != nil || n != 0 {
		t.Fatalf("again: %d %v", n, err)
	}
}

// gitignoreBytes reads the exact bytes of the fixture's .gitignore.
func gitignoreBytes(t *testing.T, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatalf("read .gitignore bytes: %v", err)
	}
	return raw
}

// assertGitignoreUnstaged proves that adding patterns never put .gitignore
// into the index: the staged list cannot name it, and the porcelain status
// shows it untracked or modified in the worktree columns only.
func assertGitignoreUnstaged(t *testing.T, dir string) {
	t.Helper()
	if staged := gitOut(t, dir, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf(".gitignore is staged: %q", staged)
	}
	for _, line := range strings.Split(gitOut(t, dir, "status", "--porcelain"), "\n") {
		if len(line) < 4 || line[3:] != ".gitignore" {
			continue
		}
		if line[0] != ' ' && line[0] != '?' {
			t.Fatalf(".gitignore status line %q has a staged column", line)
		}
	}
}

// Adding patterns rewrites .gitignore through the plain file path, not the
// index: the bytes already there — the comment spacing, the exact line
// endings and the BOM — survive byte for byte, a missing final newline is
// filled before the first new line, the new lines use the file's own line
// endings, and nothing lands in the index.
func TestAddToGitignorePreservesBytesAndNewlines(t *testing.T) {
	add := func(t *testing.T, dir, text string, autocrlf bool) (n int, err error) {
		t.Helper()
		if autocrlf {
			gitRun(t, dir, "config", "core.autocrlf", "true")
		}
		r := New(&LocalExecutor{Dir: dir})
		return r.AddToGitignore(text)
	}

	t.Run("missing file", func(t *testing.T) {
		dir := initRepo(t)
		n, err := add(t, dir, "*.log\nbuild/\n", false)
		if err != nil || n != 2 {
			t.Fatalf("added %d, err %v", n, err)
		}
		if got := string(gitignoreBytes(t, dir)); got != "*.log\nbuild/\n" {
			t.Fatalf(".gitignore = %q", got)
		}
		assertGitignoreUnstaged(t, dir)
	})

	t.Run("empty file", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, ".gitignore", "")
		n, err := add(t, dir, "", false)
		if err != nil || n != 0 {
			t.Fatalf("nothing to add: %d, err %v", n, err)
		}
		n, err = add(t, dir, "vendor/\n", false)
		if err != nil || n != 1 {
			t.Fatalf("added %d, err %v", n, err)
		}
		if got := string(gitignoreBytes(t, dir)); got != "vendor/\n" {
			t.Fatalf(".gitignore = %q, want no leading blank line", got)
		}
	})

	t.Run("no trailing newline", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, ".gitignore", "*.log")
		n, err := add(t, dir, "build/\n", false)
		if err != nil || n != 1 {
			t.Fatalf("added %d, err %v", n, err)
		}
		if got := string(gitignoreBytes(t, dir)); got != "*.log\nbuild/\n" {
			t.Fatalf(".gitignore = %q, want a newline filled before the new line", got)
		}
	})

	t.Run("crlf kept under autocrlf", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, ".gitignore", "*.log\r\nbuild/\r\n")
		gitRun(t, dir, "add", ".gitignore")
		gitRun(t, dir, "commit", "-q", "-m", "ignore crlf")
		n, err := add(t, dir, "out/\n# a comment\n", true)
		if err != nil || n != 1 {
			t.Fatalf("added %d, err %v", n, err)
		}
		want := "*.log\r\nbuild/\r\nout/\r\n# a comment\r\n"
		if got := string(gitignoreBytes(t, dir)); got != want {
			t.Fatalf(".gitignore = %q, want CRLF throughout %q", got, want)
		}
		assertGitignoreUnstaged(t, dir)
	})

	t.Run("bom kept", func(t *testing.T) {
		dir := initRepo(t)
		writeFile(t, dir, ".gitignore", "\ufeff*.log\n")
		n, err := add(t, dir, "build/\n", false)
		if err != nil || n != 1 {
			t.Fatalf("added %d, err %v", n, err)
		}
		want := "\ufeff*.log\nbuild/\n"
		if got := string(gitignoreBytes(t, dir)); got != want {
			t.Fatalf(".gitignore = %q, want the BOM untouched %q", got, want)
		}
		if n, err := add(t, dir, "*.log\n", false); err != nil || n != 0 {
			t.Fatalf("duplicate first line after BOM: %d, err %v", n, err)
		}
	})
}

// A batch whose patterns all sit in the file already writes nothing at all:
// neither content nor modification time moves, and the index never gains
// the file. A user's own unstaged edit of .gitignore stays unstaged through
// an add — the write path never touches the index for it.
func TestAddToGitignoreNoDuplicatesNeverWrites(t *testing.T) {
	dir := initRepo(t)
	writeFile(t, dir, ".gitignore", "*.log\nbuild/\n")
	gitRun(t, dir, "add", ".gitignore")
	gitRun(t, dir, "commit", "-q", "-m", "ignore some")
	r := New(&LocalExecutor{Dir: dir})

	before := gitignoreBytes(t, dir)
	statBefore, err := os.Stat(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := r.AddToGitignore("*.log\nbuild/\n\n"); err != nil || n != 0 {
		t.Fatalf("duplicate batch: %d, err %v", n, err)
	}
	statAfter, err := os.Stat(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !statBefore.ModTime().Equal(statAfter.ModTime()) {
		t.Fatalf("duplicate batch rewrote the file: %v -> %v", statBefore.ModTime().Format(time.RFC3339Nano), statAfter.ModTime().Format(time.RFC3339Nano))
	}
	if got := gitignoreBytes(t, dir); string(got) != string(before) {
		t.Fatalf("duplicate batch changed bytes: %q -> %q", before, got)
	}
	assertGitignoreUnstaged(t, dir)

	// A user edit the index does not know of stays unstaged through an add
	// of a genuinely new pattern.
	writeFile(t, dir, ".gitignore", "*.log\nbuild/\nuser draft line\n")
	if n, err := r.AddToGitignore("out/\n"); err != nil || n != 1 {
		t.Fatalf("add with a user draft: %d, err %v", n, err)
	}
	if staged := gitOut(t, dir, "diff", "--cached", "--name-only"); strings.Contains(staged, ".gitignore") {
		t.Fatalf(".gitignore with a user draft is staged: %q", staged)
	}
	if got := string(gitignoreBytes(t, dir)); got != "*.log\nbuild/\nuser draft line\nout/\n" {
		t.Fatalf(".gitignore = %q, the user draft must survive byte for byte", got)
	}

	// An edit the user already staged for .gitignore stays untouched in the
	// index when another rule is appended to the working tree.
	writeFile(t, dir, ".gitignore", "*.log\nbuild/\nstaged-by-user/\n")
	gitRun(t, dir, "add", ".gitignore")
	if n, err := r.AddToGitignore("extra/\n"); err != nil || n != 1 {
		t.Fatalf("add with staged .gitignore: %d, err %v", n, err)
	}
	if stagedBody := gitOut(t, dir, "show", ":.gitignore"); stagedBody != "*.log\nbuild/\nstaged-by-user/" {
		t.Fatalf("staged .gitignore blob changed: %q", stagedBody)
	}
	if got := string(gitignoreBytes(t, dir)); got != "*.log\nbuild/\nstaged-by-user/\nextra/\n" {
		t.Fatalf("working-tree .gitignore = %q", got)
	}
}

type failFirstRunExecutor struct {
	real  Executor
	calls int
	err   error
}

func (e *failFirstRunExecutor) Run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	e.calls++
	if e.calls == 1 {
		return nil, e.err
	}
	return e.real.Run(ctx, stdin, args...)
}

func (e *failFirstRunExecutor) Describe() string { return e.real.Describe() }

// When reading .gitignore fails, AddToGitignore returns the error and never
// overwrites the existing file.
func TestAddToGitignoreReadFailureNeverWrites(t *testing.T) {
	t.Run("executor read error stops before write", func(t *testing.T) {
		dir := initRepo(t)
		const original = "*.log\n"
		writeFile(t, dir, ".gitignore", original)
		exec := &failFirstRunExecutor{
			real: &LocalExecutor{Dir: dir},
			err:  errors.New("simulated read error"),
		}
		r := New(exec)
		n, err := r.AddToGitignore("out/\n")
		if err == nil {
			t.Fatal("AddToGitignore succeeded despite ReadFile failure")
		}
		if n != 0 {
			t.Fatalf("added = %d, want 0", n)
		}
		if exec.calls != 1 {
			t.Fatalf("executor ran %d command(s), want 1 (no write attempt)", exec.calls)
		}
		if got := string(gitignoreBytes(t, dir)); got != original {
			t.Fatalf(".gitignore changed after read failure: %q", got)
		}
	})

	t.Run("unreadable file on disk stays untouched", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores chmod 000")
		}
		dir := initRepo(t)
		const original = "*.log\nkeep/\n"
		writeFile(t, dir, ".gitignore", original)
		path := filepath.Join(dir, ".gitignore")
		if err := os.Chmod(path, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })

		r := New(&LocalExecutor{Dir: dir})
		n, err := r.AddToGitignore("out/\n")
		if err == nil {
			t.Fatal("AddToGitignore succeeded on unreadable .gitignore")
		}
		if n != 0 {
			t.Fatalf("added = %d, want 0", n)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := string(gitignoreBytes(t, dir)); got != original {
			t.Fatalf(".gitignore changed after unreadable failure: %q", got)
		}
	})
}
