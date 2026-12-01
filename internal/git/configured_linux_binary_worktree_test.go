package git_test

import (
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
// 2.25 and BusyBox Alpine) from the file system alone: size and content are
// right and the object store gains nothing.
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

	before := binaryWorktreeCountObjects(t, srv, workDir)

	info, err := repo.BinaryBlob(git.BlobSide{Rev: "worktree", Path: "logo.png"}, 0)
	if err != nil || !info.Exists || info.Size != int64(len(modified)) {
		t.Fatalf("size: %+v %v", info, err)
	}
	if info.Hash != "" {
		t.Errorf("hash of a working tree side: %q", info.Hash)
	}
	content, err := repo.BlobContent(git.BlobSide{Rev: "worktree", Path: "logo.png"})
	if err != nil || string(content) != string(modified) {
		t.Fatalf("content: %q %v", content, err)
	}

	after := binaryWorktreeCountObjects(t, srv, workDir)
	if before != after {
		t.Errorf("object counts changed: %q -> %q", before, after)
	}
}
