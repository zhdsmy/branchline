package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// TestNewGitRepoConfigBytesMatchGitConfig builds one repository through
// newGitRepo and a control repository whose identity two plain git config
// invocations write, and requires the .git/config bytes to be identical:
// the fixture's own way of recording the identity must stay byte-for-byte
// interchangeable with the git commands it replaces. The identity must
// also read back through git itself.
func TestNewGitRepoConfigBytesMatchGitConfig(t *testing.T) {
	controlDir := filepath.Join(t.TempDir(), "control")
	if err := os.MkdirAll(controlDir, 0o755); err != nil {
		t.Fatalf("mkdir control repo: %v", err)
	}
	runGitCommand(t, controlDir, "init", "-b", "main")
	runGitCommand(t, controlDir, "config", "user.name", "Branchline Test")
	runGitCommand(t, controlDir, "config", "user.email", "test@branchline.local")

	subject := newGitRepo(t, "subject")

	controlBytes, err := os.ReadFile(filepath.Join(controlDir, ".git", "config"))
	if err != nil {
		t.Fatalf("read control .git/config: %v", err)
	}
	subjectBytes, err := os.ReadFile(filepath.Join(subject.Path(), ".git", "config"))
	if err != nil {
		t.Fatalf("read subject .git/config: %v", err)
	}
	if !bytes.Equal(controlBytes, subjectBytes) {
		t.Fatalf(".git/config bytes differ:\ncontrol (%d bytes):\n%q\nsubject (%d bytes):\n%q",
			len(controlBytes), controlBytes, len(subjectBytes), subjectBytes)
	}

	if got := runGitCommand(t, subject.Path(), "config", "--get", "user.name"); got != "Branchline Test\n" {
		t.Fatalf("git config --get user.name = %q, want %q", got, "Branchline Test\n")
	}
	if got := runGitCommand(t, subject.Path(), "config", "--get", "user.email"); got != "test@branchline.local\n" {
		t.Fatalf("git config --get user.email = %q, want %q", got, "test@branchline.local\n")
	}
}
