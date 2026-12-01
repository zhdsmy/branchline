package git

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// binaryWorktreeGit runs git in dir with a fixed identity and no global
// configuration, failing the test on error.
func binaryWorktreeGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// binaryWorktreeFixture makes a repository whose one binary file is
// committed, then rewritten longer in the working tree.
func binaryWorktreeFixture(t *testing.T) (dir string, committed, modified []byte) {
	t.Helper()
	dir = t.TempDir()
	binaryWorktreeGit(t, dir, "init", "-q", "-b", "main")
	committed = []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3}
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), committed, 0o644); err != nil {
		t.Fatal(err)
	}
	binaryWorktreeGit(t, dir, "add", "logo.png")
	binaryWorktreeGit(t, dir, "commit", "-q", "-m", "logo")
	modified = append(append([]byte{}, committed...), committed...)
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), modified, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, committed, modified
}

// binaryWorktreeObjectCounts is the loose and packed object count of the
// repository as git count-objects -v reports them.
func binaryWorktreeObjectCounts(t *testing.T, r *Repo) (loose, packed int64) {
	t.Helper()
	out, err := r.run(quick, "count-objects", "-v")
	if err != nil {
		t.Fatalf("count-objects: %v", err)
	}
	fields := map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil {
			fields[key] = n
		}
	}
	return fields["count"], fields["in-pack"]
}

// binaryWorktreeRecording wraps an SSH executor and counts the round trips
// and bytes the shell commands carry back, so a size read can be proven not
// to move the file's content over the connection.
type binaryWorktreeRecording struct {
	*SSHExecutor
	shellCalls int
	shellBytes int
}

func (w *binaryWorktreeRecording) RunShell(ctx context.Context, command string) ([]byte, error) {
	out, err := w.SSHExecutor.RunShell(ctx, command)
	if err == nil {
		w.shellCalls++
		w.shellBytes += len(out)
	}
	return out, err
}

// binaryWorktreeChmodDirs adds or removes the write permission of every
// directory under root, files untouched: objects are written as new files
// in fanout directories, so read-only directories make the store read-only.
func binaryWorktreeChmodDirs(t *testing.T, root string, write bool) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if write {
			mode |= 0o200
		} else {
			mode &^= 0o222
		}
		return os.Chmod(path, mode)
	})
	if err != nil {
		t.Fatalf("chmod %s: %v", root, err)
	}
}

func TestBinaryWorktreeTrackedAndUntracked(t *testing.T) {
	dir, _, modified := binaryWorktreeFixture(t)
	untracked := []byte("untracked \x00 binary\n")
	if err := os.WriteFile(filepath.Join(dir, "new.png"), untracked, 0o644); err != nil {
		t.Fatal(err)
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		loose0, packed0 := binaryWorktreeObjectCounts(t, r)
		for _, tc := range []struct {
			path string
			want []byte
		}{
			{"logo.png", modified},
			{"new.png", untracked},
		} {
			info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: tc.path}, 0)
			if err != nil || !info.Exists || info.Size != int64(len(tc.want)) {
				t.Fatalf("%s size: %+v %v", tc.path, info, err)
			}
			if info.Hash != "" {
				t.Errorf("%s hash of a working tree side: %q", tc.path, info.Hash)
			}
			if len(info.Head) != 0 {
				t.Errorf("%s head with limit 0: %d bytes", tc.path, len(info.Head))
			}
			content, err := r.BlobContent(BlobSide{Rev: "worktree", Path: tc.path})
			if err != nil || !bytes.Equal(content, tc.want) {
				t.Fatalf("%s content: %q %v", tc.path, content, err)
			}
			head, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: tc.path}, 4)
			if err != nil || !bytes.Equal(head.Head, tc.want[:4]) {
				t.Errorf("%s head: %q %v", tc.path, head.Head, err)
			}
		}
		loose1, packed1 := binaryWorktreeObjectCounts(t, r)
		if loose0 != loose1 || packed0 != packed1 {
			t.Errorf("objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
		}
	})
}

func TestBinaryWorktreeReadOnlyObjectStore(t *testing.T) {
	dir, _, modified := binaryWorktreeFixture(t)
	objects := filepath.Join(dir, ".git", "objects")
	binaryWorktreeChmodDirs(t, objects, false)
	t.Cleanup(func() { binaryWorktreeChmodDirs(t, objects, true) })
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		loose0, packed0 := binaryWorktreeObjectCounts(t, r)
		info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "logo.png"}, 0)
		if err != nil || !info.Exists || info.Size != int64(len(modified)) {
			t.Fatalf("size: %+v %v", info, err)
		}
		content, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "logo.png"})
		if err != nil || !bytes.Equal(content, modified) {
			t.Fatalf("content: %q %v", content, err)
		}
		loose1, packed1 := binaryWorktreeObjectCounts(t, r)
		if loose0 != loose1 || packed0 != packed1 {
			t.Errorf("objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
		}
	})
}

func TestBinaryWorktreeLargeFile(t *testing.T) {
	dir, _, _ := binaryWorktreeFixture(t)
	f, err := os.Create(filepath.Join(dir, "big.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(17 << 20); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		repo := r
		var rec *binaryWorktreeRecording
		if ex, ok := r.Exec.(*SSHExecutor); ok {
			rec = &binaryWorktreeRecording{SSHExecutor: ex}
			repo = New(rec)
		}
		loose0, packed0 := binaryWorktreeObjectCounts(t, repo)
		info, err := repo.BinaryBlob(BlobSide{Rev: "worktree", Path: "big.png"}, 64)
		if err != nil || !info.Exists || info.Size != 17<<20 {
			t.Fatalf("size: %+v %v", info, err)
		}
		if len(info.Head) != 0 {
			t.Errorf("a 17 MiB file was read for its head: %d bytes", len(info.Head))
		}
		loose1, packed1 := binaryWorktreeObjectCounts(t, repo)
		if loose0 != loose1 || packed0 != packed1 {
			t.Errorf("objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
		}
		if rec != nil {
			if rec.shellCalls != 1 {
				t.Errorf("shell round trips for one size read: %d, want 1", rec.shellCalls)
			}
			if rec.shellBytes > 1024 {
				t.Errorf("the size read carried %d bytes back, want only the count", rec.shellBytes)
			}
		}
	})
}

func TestBinaryWorktreeSymlink(t *testing.T) {
	dir, _, _ := binaryWorktreeFixture(t)
	target := "logo.png"
	if err := os.Symlink(target, filepath.Join(dir, "link.png")); err != nil {
		t.Fatal(err)
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "link.png"}, 0)
		if err != nil || !info.Exists || info.Size != int64(len(target)) {
			t.Fatalf("symlink size: %+v %v", info, err)
		}
		content, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "link.png"})
		if err != nil || string(content) != target {
			t.Errorf("symlink content: %q %v", content, err)
		}
	})
}

func TestBinaryWorktreeMissingFile(t *testing.T) {
	dir, _, _ := binaryWorktreeFixture(t)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "gone.png"}, 64)
		if err != nil || info.Exists {
			t.Fatalf("missing file: %+v %v", info, err)
		}
		content, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "gone.png"})
		if err != nil || len(content) != 0 {
			t.Fatalf("missing content: %q %v", content, err)
		}
	})
}

func TestBinaryWorktreeQuotedName(t *testing.T) {
	dir, _, _ := binaryWorktreeFixture(t)
	name := "it's a.png"
	data := []byte("quoted \x89PNG\n")
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: name}, 0)
		if err != nil || !info.Exists || info.Size != int64(len(data)) {
			t.Fatalf("size: %+v %v", info, err)
		}
		content, err := r.BlobContent(BlobSide{Rev: "worktree", Path: name})
		if err != nil || !bytes.Equal(content, data) {
			t.Fatalf("content: %q %v", content, err)
		}
	})
}

func TestBinaryWorktreeEscapingPath(t *testing.T) {
	dir, _, _ := binaryWorktreeFixture(t)
	bothExecutors(t, dir, func(t *testing.T, r *Repo) {
		for _, path := range []string{"../x.png", "a/../x.png", "/etc/passwd"} {
			if _, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: path}, 0); err == nil {
				t.Errorf("size of %q: no error", path)
			}
			if _, err := r.BlobContent(BlobSide{Rev: "worktree", Path: path}); err == nil {
				t.Errorf("content of %q: no error", path)
			}
		}
	})
}

// TestBinaryWorktreeBoundaries checks the working tree binary read across
// boundary states: unborn HEAD, detached HEAD, paths with spaces and non-ASCII
// characters, a merge conflict in progress, directories, and dangling or
// multi-byte symlink targets, ensuring local and SSH agree and never write
// objects.
func TestBinaryWorktreeBoundaries(t *testing.T) {
	t.Run("unborn HEAD", func(t *testing.T) {
		dir := t.TempDir()
		binaryWorktreeGit(t, dir, "init", "-q", "-b", "main")
		want := []byte{0x89, 'P', 'N', 'G', 9, 8, 7}
		if err := os.WriteFile(filepath.Join(dir, "unborn.png"), want, 0o644); err != nil {
			t.Fatal(err)
		}
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			loose0, packed0 := binaryWorktreeObjectCounts(t, r)
			info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "unborn.png"}, 0)
			if err != nil || !info.Exists || info.Size != int64(len(want)) || info.Hash != "" {
				t.Fatalf("unborn size: %+v %v", info, err)
			}
			got, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "unborn.png"})
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("unborn content: %q %v", got, err)
			}
			loose1, packed1 := binaryWorktreeObjectCounts(t, r)
			if loose0 != loose1 || packed0 != packed1 {
				t.Errorf("unborn objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
			}
		})
	})

	t.Run("detached HEAD and non-ASCII path and directory", func(t *testing.T) {
		dir, _, modified := binaryWorktreeFixture(t)
		binaryWorktreeGit(t, dir, "checkout", "-q", "--detach", "HEAD")
		nonASCII := "图 片/café '1'.png"
		want := []byte("\x89PNG non-ascii bytes")
		if err := os.MkdirAll(filepath.Join(dir, "图 片"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(nonASCII)), want, 0o644); err != nil {
			t.Fatal(err)
		}
		// Dangling symlink whose target carries multi-byte UTF-8 and quotes.
		danglingTarget := "不存在的 '图'.png"
		if err := os.Symlink(danglingTarget, filepath.Join(dir, "dangling.png")); err != nil {
			t.Fatal(err)
		}
		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			loose0, packed0 := binaryWorktreeObjectCounts(t, r)

			info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "logo.png"}, 0)
			if err != nil || !info.Exists || info.Size != int64(len(modified)) {
				t.Fatalf("detached size: %+v %v", info, err)
			}
			info, err = r.BinaryBlob(BlobSide{Rev: "worktree", Path: nonASCII}, 0)
			if err != nil || !info.Exists || info.Size != int64(len(want)) {
				t.Fatalf("non-ASCII size: %+v %v", info, err)
			}
			got, err := r.BlobContent(BlobSide{Rev: "worktree", Path: nonASCII})
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("non-ASCII content: %q %v", got, err)
			}

			symInfo, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "dangling.png"}, 0)
			if err != nil || !symInfo.Exists || symInfo.Size != int64(len(danglingTarget)) {
				t.Fatalf("dangling symlink size: %+v %v (want %d)", symInfo, err, len(danglingTarget))
			}
			symGot, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "dangling.png"})
			if err != nil || string(symGot) != danglingTarget {
				t.Fatalf("dangling symlink content: %q %v", symGot, err)
			}

			if _, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "图 片"}, 0); err == nil {
				t.Error("directory size succeeded, want error")
			}

			loose1, packed1 := binaryWorktreeObjectCounts(t, r)
			if loose0 != loose1 || packed0 != packed1 {
				t.Errorf("detached objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
			}
		})
	})

	t.Run("merge conflict in progress", func(t *testing.T) {
		dir := t.TempDir()
		binaryWorktreeGit(t, dir, "init", "-q", "-b", "main")
		base := []byte{0x89, 'P', 'N', 'G', 0, 0}
		if err := os.WriteFile(filepath.Join(dir, "pic.png"), base, 0o644); err != nil {
			t.Fatal(err)
		}
		binaryWorktreeGit(t, dir, "add", "pic.png")
		binaryWorktreeGit(t, dir, "commit", "-q", "-m", "base")

		binaryWorktreeGit(t, dir, "checkout", "-q", "-b", "side")
		theirs := []byte{0x89, 'P', 'N', 'G', 0, 2, 2, 2}
		if err := os.WriteFile(filepath.Join(dir, "pic.png"), theirs, 0o644); err != nil {
			t.Fatal(err)
		}
		binaryWorktreeGit(t, dir, "commit", "-q", "-am", "theirs")

		binaryWorktreeGit(t, dir, "checkout", "-q", "main")
		ours := []byte{0x89, 'P', 'N', 'G', 0, 1, 1}
		if err := os.WriteFile(filepath.Join(dir, "pic.png"), ours, 0o644); err != nil {
			t.Fatal(err)
		}
		binaryWorktreeGit(t, dir, "commit", "-q", "-am", "ours")

		mergeCmd := exec.Command("git", "-C", dir, "merge", "side")
		mergeCmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com",
			"GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
		if err := mergeCmd.Run(); err == nil {
			t.Fatal("expected binary merge conflict")
		}

		bothExecutors(t, dir, func(t *testing.T, r *Repo) {
			loose0, packed0 := binaryWorktreeObjectCounts(t, r)
			info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "pic.png"}, 0)
			if err != nil || !info.Exists || info.Size != int64(len(ours)) {
				t.Fatalf("conflict worktree size: %+v %v", info, err)
			}
			got, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "pic.png"})
			if err != nil || !bytes.Equal(got, ours) {
				t.Fatalf("conflict worktree content: %q %v", got, err)
			}
			loose1, packed1 := binaryWorktreeObjectCounts(t, r)
			if loose0 != loose1 || packed0 != packed1 {
				t.Errorf("conflict objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
			}
		})
	})
}

// TestBinaryWorktreeLoopbackSSH exercises the working tree binary read over a
// real loopback sshd connection: modified/untracked files, read-only object
// store, 17 MiB size-only round trip, regular and dangling UTF-8 symlinks,
// missing files, quoted/non-ASCII paths, directories, and escaping paths.
func TestBinaryWorktreeLoopbackSSH(t *testing.T) {
	srv := startSSHD(t)
	dir, _, modified := binaryWorktreeFixture(t)

	untracked := []byte("untracked \x00 binary\n")
	if err := os.WriteFile(filepath.Join(dir, "new.png"), untracked, 0o644); err != nil {
		t.Fatal(err)
	}
	nonASCII := "图 片/café '1'.png"
	nonASCIIData := []byte("\x89PNG loopback non-ascii\n")
	if err := os.MkdirAll(filepath.Join(dir, "图 片"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(nonASCII)), nonASCIIData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("logo.png", filepath.Join(dir, "link.png")); err != nil {
		t.Fatal(err)
	}
	danglingTarget := "不存在的 '图'.png"
	if err := os.Symlink(danglingTarget, filepath.Join(dir, "dangling.png")); err != nil {
		t.Fatal(err)
	}
	bigFile, err := os.Create(filepath.Join(dir, "big.png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := bigFile.Truncate(17 << 20); err != nil {
		t.Fatal(err)
	}
	if err := bigFile.Close(); err != nil {
		t.Fatal(err)
	}

	objects := filepath.Join(dir, ".git", "objects")
	binaryWorktreeChmodDirs(t, objects, false)
	t.Cleanup(func() { binaryWorktreeChmodDirs(t, objects, true) })

	ex := srv.executor(t, dir)
	r := New(ex)
	loose0, packed0 := binaryWorktreeObjectCounts(t, r)

	for _, tc := range []struct {
		path string
		want []byte
	}{
		{"logo.png", modified},
		{"new.png", untracked},
		{nonASCII, nonASCIIData},
		{"link.png", []byte("logo.png")},
		{"dangling.png", []byte(danglingTarget)},
	} {
		info, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: tc.path}, 4)
		if err != nil || !info.Exists || info.Size != int64(len(tc.want)) || info.Hash != "" {
			t.Fatalf("loopback %s size: %+v %v", tc.path, info, err)
		}
		if !bytes.Equal(info.Head, tc.want[:min(4, len(tc.want))]) {
			t.Errorf("loopback %s head: %q", tc.path, info.Head)
		}
		got, err := r.BlobContent(BlobSide{Rev: "worktree", Path: tc.path})
		if err != nil || !bytes.Equal(got, tc.want) {
			t.Fatalf("loopback %s content: %q %v", tc.path, got, err)
		}
	}

	// 17 MiB file must answer its size in one shell round trip without carrying
	// the file body back over SSH.
	rec := &binaryWorktreeRecording{SSHExecutor: ex}
	recRepo := New(rec)
	bigInfo, err := recRepo.BinaryBlob(BlobSide{Rev: "worktree", Path: "big.png"}, 64)
	if err != nil || !bigInfo.Exists || bigInfo.Size != 17<<20 || len(bigInfo.Head) != 0 {
		t.Fatalf("loopback big.png: %+v %v", bigInfo, err)
	}
	if rec.shellCalls != 1 || rec.shellBytes > 1024 {
		t.Errorf("loopback big.png round trips=%d bytes=%d, want 1 and <=1024", rec.shellCalls, rec.shellBytes)
	}

	// Missing file reports Exists=false and empty content without error.
	miss, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "gone.png"}, 64)
	if err != nil || miss.Exists {
		t.Fatalf("loopback missing: %+v %v", miss, err)
	}
	missContent, err := r.BlobContent(BlobSide{Rev: "worktree", Path: "gone.png"})
	if err != nil || len(missContent) != 0 {
		t.Fatalf("loopback missing content: %q %v", missContent, err)
	}

	// Directory and escaping paths fail cleanly.
	if _, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: "图 片"}, 0); err == nil {
		t.Error("loopback directory size succeeded, want error")
	}
	for _, bad := range []string{"../x.png", "/etc/passwd"} {
		if _, err := r.BinaryBlob(BlobSide{Rev: "worktree", Path: bad}, 0); err == nil {
			t.Errorf("loopback escaping size %q: no error", bad)
		}
		if _, err := r.BlobContent(BlobSide{Rev: "worktree", Path: bad}); err == nil {
			t.Errorf("loopback escaping content %q: no error", bad)
		}
	}

	loose1, packed1 := binaryWorktreeObjectCounts(t, r)
	if loose0 != loose1 || packed0 != packed1 {
		t.Errorf("loopback objects changed: loose %d→%d packed %d→%d", loose0, loose1, packed0, packed1)
	}
}
