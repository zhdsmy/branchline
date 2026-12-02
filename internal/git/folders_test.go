package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// folderListWrite makes the folders and files of one fixture directory:
// plain and hidden subfolders, a link to a folder, files, a link to a file
// and a dangling link.
func folderListFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"work", ".hidden", "with space", "naïve"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("work", filepath.Join(dir, "link-to-work")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("plain.txt", filepath.Join(dir, "link-to-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-target", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func folderListNames(t *testing.T, r *Repo) FolderList {
	t.Helper()
	got, err := ListFolders(context.Background(), r.Exec)
	if err != nil {
		t.Fatalf("ListFolders: %v", err)
	}
	return got
}

// A listing holds the subfolders — hidden ones and links to folders too —
// and nothing else: no plain files, no links to files, no dangling links,
// no . or ...
func TestListFoldersKinds(t *testing.T) {
	dir := folderListFixture(t)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got := folderListNames(t, r)
		want := []string{".hidden", "link-to-work", "naïve", "with space", "work"}
		if !slices.Equal(got.Folders, want) {
			t.Fatalf("Folders = %q, want %q", got.Folders, want)
		}
		if got.Truncated {
			t.Fatal("a small folder was truncated")
		}
	})
}

// An empty folder lists nothing and is not an error; the folders come back
// as a nil slice.
func TestListFoldersEmpty(t *testing.T) {
	dir := t.TempDir()
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got := folderListNames(t, r)
		if len(got.Folders) != 0 || got.Truncated {
			t.Fatalf("Folders = %q truncated %v", got.Folders, got.Truncated)
		}
		if got.Folders != nil {
			t.Fatalf("the empty listing is %v, not nil", got.Folders)
		}
	})
}

// Names with spaces, quotes, newlines, a leading dash and non-ASCII letters
// come back exactly as they are.
func TestListFoldersSpecialNames(t *testing.T) {
	dir := t.TempDir()
	names := []string{"with space", "it's", `say "hi"`, "new\nline", "-leading-dash", "日本語"}
	for _, name := range names {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got := folderListNames(t, r)
		for _, name := range names {
			if !slices.Contains(got.Folders, name) {
				t.Fatalf("%q missing in %q", name, got.Folders)
			}
		}
		if len(got.Folders) != len(names) {
			t.Fatalf("Folders = %q, want %d names", got.Folders, len(names))
		}
	})
}

// The sort is case-insensitive first; names equal apart from case order by
// their exact spelling, so the result never depends on the folder's order.
// The tie-break is checked on the sorting function itself because a
// case-insensitive file system — the one these tests usually run on —
// cannot hold two names that differ only in case.
func TestListFoldersSorting(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"beta2", "alpha", "Beta", "GAMMA"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got := folderListNames(t, r)
		want := []string{"alpha", "Beta", "beta2", "GAMMA"}
		if !slices.Equal(got.Folders, want) {
			t.Fatalf("Folders = %q, want %q", got.Folders, want)
		}
	})

	list := folderList("/x", []string{"beta", "alpha", "ALPHA", "Beta"})
	want := []string{"ALPHA", "alpha", "Beta", "beta"}
	if !slices.Equal(list.Folders, want) {
		t.Fatalf("tie-break: %q, want %q", list.Folders, want)
	}
}

// Path is absolute, and when the start is a symbolic link it is the logical
// path — the way the shell got there — not the resolved one.
func TestListFoldersPath(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(real, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	bothExecutors(t, link, func(t *testing.T, r *Repo) {
		got := folderListNames(t, r)
		if !filepath.IsAbs(got.Path) {
			t.Fatalf("Path %q is not absolute", got.Path)
		}
		if got.Path != link {
			t.Fatalf("Path %q, want the logical %q", got.Path, link)
		}
		if !slices.Equal(got.Folders, []string{"inside"}) {
			t.Fatalf("Folders = %q", got.Folders)
		}
	})
}

// The three failures are the same on both sides: a missing folder is
// fs.ErrNotExist, a file is ErrNotAFolder, and one without read and search
// permission is fs.ErrPermission. The permission half cannot run as root,
// where every folder is readable.
func TestListFoldersErrors(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "afile"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(base, "blocked")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	root := os.Geteuid() == 0
	if !root {
		if err := os.Chmod(blocked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
	}
	bothExecutors(t, base, func(t *testing.T, r *Repo) {
		ex := r.Exec
		switch e := ex.(type) {
		case *LocalExecutor:
			ex = &LocalExecutor{Dir: filepath.Join(e.Dir, "missing")}
		case *SSHExecutor:
			clone := *e
			clone.Dir = filepath.Join(e.Dir, "missing")
			ex = &clone
		}
		if _, err := ListFolders(context.Background(), ex); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("missing: %v", err)
		}

		switch e := r.Exec.(type) {
		case *LocalExecutor:
			ex = &LocalExecutor{Dir: filepath.Join(e.Dir, "afile")}
		case *SSHExecutor:
			clone := *e
			clone.Dir = filepath.Join(e.Dir, "afile")
			ex = &clone
		}
		if _, err := ListFolders(context.Background(), ex); !errors.Is(err, ErrNotAFolder) {
			t.Fatalf("a file: %v", err)
		}

		if root {
			t.Skip("running as root: permission bits are not enforced")
		}
		switch e := r.Exec.(type) {
		case *LocalExecutor:
			ex = &LocalExecutor{Dir: filepath.Join(e.Dir, "blocked")}
		case *SSHExecutor:
			clone := *e
			clone.Dir = filepath.Join(e.Dir, "blocked")
			ex = &clone
		}
		if _, err := ListFolders(context.Background(), ex); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("unreadable: %v", err)
		}
	})
}

// More than 5000 subfolders come back cut at 5000 of them, sorted, with
// Truncated set.
func TestListFoldersTruncated(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5001; i++ {
		if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("f%04d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		got := folderListNames(t, r)
		if !got.Truncated || len(got.Folders) != 5000 {
			t.Fatalf("Truncated %v with %d folders", got.Truncated, len(got.Folders))
		}
		if got.Folders[0] != "f0000" || got.Folders[4999] != "f4999" {
			t.Fatalf("the cut is not the sorted head: %q…%q", got.Folders[0], got.Folders[4999])
		}
	})
}

// A canceled context lists nothing, on this machine or through ssh.
func TestListFoldersCanceled(t *testing.T) {
	dir := t.TempDir()
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := ListFolders(ctx, r.Exec); err == nil {
			t.Fatal("a canceled listing returned folders")
		}
	})
}

// A local executor needs an absolute path; a relative one is an error
// instead of a silently wrong folder.
func TestListFoldersLocalRelative(t *testing.T) {
	ex := &LocalExecutor{Dir: "relative/path"}
	if _, err := ListFolders(context.Background(), ex); err == nil {
		t.Fatal("a relative path was listed")
	}
}

// On a server Dir may be ~ or ~/folder, which the shell expands from the
// login's home — here the temporary HOME the fake ssh runs with.
func TestListFoldersHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "inner", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(bin, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"~", "~/inner"} {
		ex := &SSHExecutor{Host: "devbox", Dir: dir, SSH: bin, NoMultiplex: true}
		got, err := ListFolders(context.Background(), ex)
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
		wantPath := home
		wantFolders := []string{"inner"}
		if dir == "~/inner" {
			wantPath = filepath.Join(home, "inner")
			wantFolders = []string{"deep"}
		}
		if got.Path != wantPath {
			t.Fatalf("%s: Path %q, want %q", dir, got.Path, wantPath)
		}
		if !slices.Equal(got.Folders, wantFolders) {
			t.Fatalf("%s: Folders %q, want %q", dir, got.Folders, wantFolders)
		}
	}
}

// Over a real sshd the answers match what the fake ssh already proved:
// special names survive the connection, links count or not by their target,
// the failures map to the same errors, and a crowded folder truncates.
func TestListFoldersLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)

	dir := t.TempDir()
	names := []string{"with space", "it's", `say "hi"`, "new\nline", "-leading-dash", "日本語"}
	for _, name := range names {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("with space", filepath.Join(dir, "link-to-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("plain.txt", filepath.Join(dir, "link-to-file")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-target", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	got, err := ListFolders(context.Background(), srv.executor(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]string{}, names...), "link-to-dir")
	slices.SortFunc(want, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	if !slices.Equal(got.Folders, want) {
		t.Fatalf("Folders = %q, want %q", got.Folders, want)
	}
	if got.Path != dir {
		t.Fatalf("Path %q, want %q", got.Path, dir)
	}

	if _, err := ListFolders(context.Background(), srv.executor(t, filepath.Join(dir, "missing"))); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := ListFolders(context.Background(), srv.executor(t, filepath.Join(dir, "plain.txt"))); !errors.Is(err, ErrNotAFolder) {
		t.Fatalf("a file: %v", err)
	}
	if os.Geteuid() == 0 {
		t.Log("running as root: the permission half is skipped")
	} else {
		blocked := t.TempDir()
		if err := os.Chmod(blocked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
		if _, err := ListFolders(context.Background(), srv.executor(t, blocked)); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("unreadable: %v", err)
		}
	}

	crowded := t.TempDir()
	for i := 0; i < 5001; i++ {
		if err := os.Mkdir(filepath.Join(crowded, "c"+strconv.Itoa(i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cut, err := ListFolders(context.Background(), srv.executor(t, crowded))
	if err != nil {
		t.Fatal(err)
	}
	if !cut.Truncated || len(cut.Folders) != 5000 {
		t.Fatalf("Truncated %v with %d folders", cut.Truncated, len(cut.Folders))
	}
}
