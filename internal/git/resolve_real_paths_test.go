package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// resolveRealPathsFixture builds a tree whose paths exercise every rule of
// the resolution: plain folders, folders reached through symbolic links,
// names with spaces, non-ASCII letters, a trailing newline and a leading
// dash, a missing path, and a plain file, which is not a directory. The
// parent is resolved first so real is the physical spelling itself.
func resolveRealPathsFixture(t *testing.T) (real, link string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the fixture parent: %v", err)
	}
	real = filepath.Join(parent, "real")
	for _, rel := range []string{"alpha", "space dir", "café", "new\nline", "-leading"} {
		if err := os.MkdirAll(filepath.Join(real, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
	}
	link = filepath.Join(parent, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink the fixture root: %v", err)
	}
	return real, link
}

// On this machine ResolveRealPaths answers the physical spelling of every
// resolvable directory: a path through a symbolic link resolves to its
// target's spelling, a path that already is physical comes back unchanged,
// difficult names survive whole, and paths that do not exist or are not
// directories are left out without error.
func TestResolveRealPathsLocal(t *testing.T) {
	real, link := resolveRealPathsFixture(t)
	plain := filepath.Join(real, "alpha")
	file := filepath.Join(real, "plain-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		filepath.Join(link, "alpha"),
		filepath.Join(link, "space dir"),
		filepath.Join(link, "café"),
		filepath.Join(link, "new\nline"),
		filepath.Join(link, "-leading"),
		plain,
		filepath.Join(real, "missing"),
		file,
	}
	got, err := ResolveRealPaths(context.Background(), &LocalExecutor{Dir: real}, paths)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	want := map[string]string{
		filepath.Join(link, "alpha"):     filepath.Join(real, "alpha"),
		filepath.Join(link, "space dir"): filepath.Join(real, "space dir"),
		filepath.Join(link, "café"):      filepath.Join(real, "café"),
		filepath.Join(link, "new\nline"): filepath.Join(real, "new\nline"),
		filepath.Join(link, "-leading"):  filepath.Join(real, "-leading"),
		plain:                            plain,
	}
	if len(got) != len(want) {
		t.Fatalf("resolved %d paths %+v, want %d %+v", len(got), got, len(want), want)
	}
	for p, w := range want {
		if got[p] != w {
			t.Fatalf("real path of %q = %q, want %q", p, got[p], w)
		}
	}
	for _, p := range []string{filepath.Join(real, "missing"), file} {
		if _, ok := got[p]; ok {
			t.Fatalf("unresolvable path %q resolved to %q", p, got[p])
		}
	}

	// An empty input runs nothing and answers nothing.
	got, err = ResolveRealPaths(context.Background(), &LocalExecutor{Dir: real}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty input: %+v %v, want an empty result without error", got, err)
	}

	// A canceled context ends the resolution with the context's error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ResolveRealPaths(ctx, &LocalExecutor{Dir: real}, []string{plain}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled resolution: %v, want context.Canceled", err)
	}
}

// The fake ssh runs the remote command on this machine, so the resolution's
// tilde and relative inputs are checked against a controlled home: ~ and
// ~/folder come out at their physical spelling under it, a relative folder
// resolves as under the login directory the way a scan reads it, and a
// relative name starting with a dash is never read as a cd option.
func TestResolveRealPathsTildeSSH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, rel := range []string{"subdir", "-leading", "plain/inner"} {
		if err := os.MkdirAll(filepath.Join(home, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
	}
	wantHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatalf("resolve the home: %v", err)
	}

	ex := repoScanFakeSSH(t, "/")
	paths := []string{"~", "~/subdir", "-leading", "plain/inner", "~/missing"}
	got, err := ResolveRealPaths(context.Background(), ex, paths)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	want := map[string]string{
		"~":           wantHome,
		"~/subdir":    filepath.Join(wantHome, "subdir"),
		"-leading":    filepath.Join(wantHome, "-leading"),
		"plain/inner": filepath.Join(wantHome, "plain", "inner"),
	}
	if len(got) != len(want) {
		t.Fatalf("resolved %d paths %+v, want %d %+v", len(got), got, len(want), want)
	}
	for p, w := range want {
		if got[p] != w {
			t.Fatalf("real path of %q = %q, want %q", p, got[p], w)
		}
	}
	if _, ok := got["~/missing"]; ok {
		t.Fatalf("the missing folder resolved to %q", got["~/missing"])
	}
}

// resolveRealPathsParse reads one batch's answer: NUL-terminated fields in
// the input's order, empty fields for paths the server could not resolve.
// An answer with more or fewer fields than the batch asked for is a
// truncated stream, not a guess.
func TestResolveRealPathsParse(t *testing.T) {
	stream := func(fields ...string) []byte {
		var b bytes.Buffer
		for _, f := range fields {
			b.WriteString(f)
			b.WriteByte(0)
		}
		return b.Bytes()
	}
	batch := []string{"/in/a", "/in/b", "/in/c"}

	got, err := resolveRealPathsParse(stream("/real/a", "", "/real/c"), batch)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got) != 2 || got["/in/a"] != "/real/a" || got["/in/c"] != "/real/c" {
		t.Fatalf("parsed %+v, want a and c resolved, b missing", got)
	}

	// Fields that are not absolute are not resolutions.
	got, err = resolveRealPathsParse(stream("relative/a", "/real/b", "/real/c"), batch)
	if err != nil {
		t.Fatalf("parse with a relative field: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("parsed %+v, want only b and c", got)
	}

	if _, err := resolveRealPathsParse(stream("/real/a", "/real/b"), batch); err == nil {
		t.Fatal("a short answer parsed")
	}
	if _, err := resolveRealPathsParse(stream("/real/a", "", "/real/c", "/extra"), batch); err == nil {
		t.Fatal("a long answer parsed")
	}
}
