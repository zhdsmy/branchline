package app

import (
	"strings"
	"testing"
)

// Applying a patch through the menu on a configured Linux SSH container
// (sshlab) reads the patch file on this Mac and applies it to the repository
// on the server over the same connection as every other command: the change
// lands in the server's working tree, verified with the server's own git.
// Without a configured host the test skips as every TestConfiguredLinux does.
func TestConfiguredLinuxPatchApply(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// The patch is built on the server so its context matches the server's
	// repository, and read back onto this Mac for the picker.
	srv.WriteFile(t, repo.Path, "f.txt", []byte("line\n"))
	srv.RunGit(t, repo.Path, "add", "--", "f.txt")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "base content")
	srv.WriteFile(t, repo.Path, "f.txt", []byte("patched\n"))
	patch := serverPatchText(srv.RunGit(t, repo.Path, "diff"))
	srv.RunGit(t, repo.Path, "checkout", "-q", "--", "f.txt")
	if !strings.Contains(patch, "diff --git") {
		t.Fatalf("fixture: no diff produced on the server:\n%s", patch)
	}
	patchPath := writeTestPatchFile(t, "linux-change.patch", patch)

	h := newTestApp(t)
	rig := installMenuBar(h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	stubPatchPicker(t, func() (string, error) { return patchPath, nil })

	clickApplyPatchMenu(t, h, rig)
	if !h.ui.HasText("Applies cleanly.") {
		t.Fatalf("the Linux host prediction is not clean; texts=%q", h.ui.Texts())
	}
	tickPatchOption(t, h, "Stage changes")
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the Linux host apply recorded an error: %v", err)
	}

	if got := string(srv.ReadFile(t, repo.Path, "f.txt")); got != "patched\n" {
		t.Fatalf("server f.txt = %q, want patched", got)
	}
	if out := srv.RunGit(t, repo.Path, "status", "--porcelain"); strings.TrimSpace(out) != "M  f.txt" {
		t.Fatalf("server status = %q, want f.txt staged", out)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); strings.TrimSpace(out) != "f.txt" {
		t.Fatalf("server staged files = %q, want f.txt", out)
	}
}
