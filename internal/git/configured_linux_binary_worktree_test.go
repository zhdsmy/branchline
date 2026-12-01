package git_test

import (
	"bytes"
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// binaryWorktreeCountObjects is what git count-objects -v prints on the
// server, for the loose and packed object comparison.
func binaryWorktreeCountObjects(t *testing.T, srv *sshtest.Target, dir string) string {
	t.Helper()
	out := srv.RunGit(t, dir, "count-objects", "-v")
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "count:") || strings.HasPrefix(line, "in-pack:") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// TestConfiguredLinuxBinaryWorktree checks that the working tree side of a
// binary file is read on the configured Linux targets (including older Git
// 2.25 and BusyBox Alpine) from the file system alone: plain files, symlinks
// (including dangling links), missing files, quoted/non-ASCII paths, and
// directory errors behave consistently while the object store gains nothing.
func TestConfiguredLinuxBinaryWorktree(t *testing.T) {
	srv := sshtest.ConfiguredLinux(t)
	workDir := srv.InitRepo(t, "binary-worktree")
	repo := srv.Repo(t, workDir)

	committed := []byte{0x89, 'P', 'N', 'G', 0, 1, 2, 3}
	srv.WriteFile(t, workDir, "logo.png", committed)
	srv.RunGit(t, workDir, "add", "logo.png")
	srv.RunGit(t, workDir, "commit", "-q", "-m", "logo")
	modified := append(append([]byte{}, committed...), committed...)
	srv.WriteFile(t, workDir, "logo.png", modified)

	special := "sub dir/it's 图片.png"
	specialData := []byte("\x89PNG quoted non-ascii\n")
	srv.WriteFile(t, workDir, special, specialData)

	danglingTarget := "missing '图'.png"
	srv.RunShell(t, strings.Join([]string{
		"ln -s logo.png " + git.ShellQuote(path.Join(workDir, "link.png")),
		"ln -s " + git.ShellQuote(danglingTarget) + " " + git.ShellQuote(path.Join(workDir, "dangling.png")),
	}, " && "))

	before := binaryWorktreeCountObjects(t, srv, workDir)

	info, err := repo.BinaryBlob(git.BlobSide{Rev: "worktree", Path: "logo.png"}, 0)
	if err != nil || !info.Exists || info.Size != int64(len(modified)) {
		t.Fatalf("size: %+v %v", info, err)
	}
	if info.Hash != "" {
		t.Errorf("hash of a working tree side: %q", info.Hash)
	}
	content, err := repo.BlobContent(git.BlobSide{Rev: "worktree", Path: "logo.png"})
	if err != nil || !bytes.Equal(content, modified) {
		t.Fatalf("content: %q %v", content, err)
	}

	// Symlink (to existing file and dangling): size is the target text length,
	// not the followed file's length.
	for _, tc := range []struct {
		name   string
		target string
	}{
		{"link.png", "logo.png"},
		{"dangling.png", danglingTarget},
	} {
		symInfo, err := repo.BinaryBlob(git.BlobSide{Rev: "worktree", Path: tc.name}, 0)
		if err != nil || !symInfo.Exists || symInfo.Size != int64(len(tc.target)) {
			t.Fatalf("%s size: %+v %v (want %d)", tc.name, symInfo, err, len(tc.target))
		}
		symContent, err := repo.BlobContent(git.BlobSide{Rev: "worktree", Path: tc.name})
		if err != nil || string(symContent) != tc.target {
			t.Fatalf("%s content: %q %v (want %q)", tc.name, symContent, err, tc.target)
		}
	}

	// Missing file reports Exists=false and empty content without error,
	// exercising missingRemoteFile against each target's /bin/sh stderr.
	missInfo, err := repo.BinaryBlob(git.BlobSide{Rev: "worktree", Path: "gone.png"}, 0)
	if err != nil || missInfo.Exists {
		t.Fatalf("missing size: %+v %v", missInfo, err)
	}
	missContent, err := repo.BlobContent(git.BlobSide{Rev: "worktree", Path: "gone.png"})
	if err != nil || len(missContent) != 0 {
		t.Fatalf("missing content: %q %v", missContent, err)
	}

	// Quoted and non-ASCII path.
	spInfo, err := repo.BinaryBlob(git.BlobSide{Rev: "worktree", Path: special}, 0)
	if err != nil || !spInfo.Exists || spInfo.Size != int64(len(specialData)) {
		t.Fatalf("special size: %+v %v", spInfo, err)
	}
	spContent, err := repo.BlobContent(git.BlobSide{Rev: "worktree", Path: special})
	if err != nil || !bytes.Equal(spContent, specialData) {
		t.Fatalf("special content: %q %v", spContent, err)
	}

	// Directory returns an error rather than a false missing or zero size.
	if _, err := repo.BinaryBlob(git.BlobSide{Rev: "worktree", Path: "sub dir"}, 0); err == nil {
		t.Error("directory size succeeded, want error")
	}

	after := binaryWorktreeCountObjects(t, srv, workDir)
	if before != after {
		t.Errorf("object counts changed: %q -> %q", before, after)
	}
}
