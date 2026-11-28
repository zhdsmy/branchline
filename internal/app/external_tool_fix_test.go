package app

import (
	"os"
	"path/filepath"
	"testing"
)

// The external diff of a symlink in a repository on a server compares the
// two link targets, as git diff shows them: the committed side is the target
// git recorded in the blob and the working-tree side is the target the link
// points at now, never the content of the file behind the link.
func TestExternalToolFixSSHSymlinkSides(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	// The loopback server runs on this Mac, so the repository directory is a
	// local path; the reads under test still go through the SSH executor.
	srv.WriteFile(t, repo.Path, "target.txt", []byte("the real content\n"))
	srv.WriteFile(t, repo.Path, "other.txt", []byte("other content\n"))
	if err := os.Symlink("target.txt", filepath.Join(repo.Path, "lnk")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	srv.RunGit(t, repo.Path, "add", ".")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "add symlink")
	if err := os.Remove(filepath.Join(repo.Path, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other.txt", filepath.Join(repo.Path, "lnk")); err != nil {
		t.Fatal(err)
	}

	h := newTestApp(t, repo)
	recordDir, _ := setupExternalDiffTool(t, h, "")
	openRepoViaSwitcher(t, h, repo.Name)

	chooseToolMenuItem(t, h, "Unstaged lnk")

	assertToolSides(t, recordDir, "target.txt", "other.txt")
}
