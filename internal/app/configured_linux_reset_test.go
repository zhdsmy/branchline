package app

import (
	"strings"
	"testing"
)

// Reset on a configured Linux SSH container (sshlab): through the History
// context menu's reset dialog, Soft moves the server's HEAD and keeps the
// difference staged, Mixed unstages it while the working tree bytes stay,
// and Hard — disabled until its explicit agreement is ticked, writing
// nothing when canceled — restores the tracked file byte for byte and the
// index to the target commit while the untracked file survives.
func TestConfiguredLinuxReset(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	hashes := remoteResetFixture(t, srv, repo.Path, "v1", "v2", "v3", "v4")
	c1, c2, c3 := hashes[0], hashes[1], hashes[2]

	h := newTestApp(t, repo)
	openSSHHistoryPage(t, h, repo)

	// Soft to the v3 commit: HEAD moves, the v4 difference stays staged and
	// the working tree bytes are untouched.
	openResetModalOnMain(t, h, c3, "f version v3")
	if err := h.ui.Click("Soft"); err != nil {
		t.Fatalf("click Soft radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Reset"); err != nil {
		t.Fatalf("click Confirm Reset: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("soft reset on the Linux server failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c3 {
		t.Fatalf("server HEAD after soft reset = %q, want %q", got, c3)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); !strings.Contains(out, "f.txt") {
		t.Fatalf("server staged after soft reset = %q, want f.txt", out)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "v4\n" {
		t.Fatalf("server f.txt after soft reset = %q, want v4", string(got))
	}

	// Mixed to the v2 commit: the index resets, the working tree bytes stay.
	openResetModalOnMain(t, h, c2, "f version v2")
	if err := h.ui.Click("Confirm Reset"); err != nil {
		t.Fatalf("click Confirm Reset: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("mixed reset on the Linux server failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c2 {
		t.Fatalf("server HEAD after mixed reset = %q, want %q", got, c2)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); strings.TrimSpace(out) != "" {
		t.Fatalf("server staged after mixed reset = %q, want empty", out)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--name-only"); !strings.Contains(out, "f.txt") {
		t.Fatalf("server unstaged after mixed reset = %q, want f.txt", out)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "v4\n" {
		t.Fatalf("server f.txt after mixed reset = %q, want v4", string(got))
	}

	// Hard canceled after the agreement is already ticked: HEAD, the index,
	// the status and every file byte stay exactly as they were.
	srv.WriteFile(t, repo.Path, "untracked.txt", []byte("keep me\n"))
	headBeforeCancel := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))
	stagedBeforeCancel := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only")
	statusBeforeCancel := srv.RunGit(t, repo.Path, "status", "--porcelain")
	fBeforeCancel := srv.ReadFile(t, repo.Path, "f.txt")
	untrackedBeforeCancel := srv.ReadFile(t, repo.Path, "untracked.txt")
	openResetModalOnMain(t, h, c1, "f version v1")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v", err)
	}
	h.ui.Frame()
	if hasExactText(h.ui, "Reset Current Branch to Revision") {
		t.Fatal("reset dialog still open after Cancel")
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Cancel produced an action error: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != headBeforeCancel {
		t.Fatalf("server HEAD moved by the canceled reset: %q, want %q", got, headBeforeCancel)
	}
	if got := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); got != stagedBeforeCancel {
		t.Fatalf("server index changed by the canceled reset: before %q after %q", stagedBeforeCancel, got)
	}
	if got := srv.RunGit(t, repo.Path, "status", "--porcelain"); got != statusBeforeCancel {
		t.Fatalf("server status changed by the canceled reset: before %q after %q", statusBeforeCancel, got)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != string(fBeforeCancel) {
		t.Fatalf("server f.txt changed by the canceled reset: before %q after %q", fBeforeCancel, got)
	}
	if got := srv.ReadFile(t, repo.Path, "untracked.txt"); string(got) != string(untrackedBeforeCancel) {
		t.Fatalf("server untracked.txt changed by the canceled reset: before %q after %q", untrackedBeforeCancel, got)
	}

	// Hard for real: disabled until the agreement is ticked again, then the
	// tracked file and the index return to the target commit byte for byte.
	openResetModalOnMain(t, h, c1, "f version v1")
	if err := h.ui.Click("Hard"); err != nil {
		t.Fatalf("click Hard radio again: %v", err)
	}
	h.ui.Frame()
	if btn := confirmResetButton(t, h); !btn.Disabled {
		t.Fatal("Confirm Reset enabled before agreeing on the Linux server dialog")
	}
	if err := h.ui.Click("Confirm Reset"); err != nil {
		t.Fatalf("click disabled Confirm Reset: %v", err)
	}
	h.drain()
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != headBeforeCancel {
		t.Fatalf("server HEAD moved by a disabled confirm click: %q, want %q", got, headBeforeCancel)
	}
	if !hasExactText(h.ui, "Reset Current Branch to Revision") {
		t.Fatal("disabled confirm click dismissed the reset dialog")
	}
	if err := h.ui.Click("I understand, discard all local changes"); err != nil {
		t.Fatalf("tick agreement again: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Confirm Reset"); err != nil {
		t.Fatalf("click Confirm Reset: %v", err)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("hard reset on the Linux server failed: %v", err)
	}
	if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != c1 {
		t.Fatalf("server HEAD after hard reset = %q, want %q", got, c1)
	}
	if got := srv.ReadFile(t, repo.Path, "f.txt"); string(got) != "v1\n" {
		t.Fatalf("server f.txt after hard reset = %q, want v1 byte for byte", string(got))
	}
	if want := srv.RunGit(t, repo.Path, "show", c1+":f.txt"); want != "v1" {
		t.Fatalf("fixture: committed %s:f.txt = %q, want v1", c1, want)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only"); strings.TrimSpace(out) != "" {
		t.Fatalf("server staged after hard reset = %q, want empty", out)
	}
	if out := srv.RunGit(t, repo.Path, "diff", "--name-only"); strings.TrimSpace(out) != "" {
		t.Fatalf("server unstaged after hard reset = %q, want empty", out)
	}
	if got := srv.ReadFile(t, repo.Path, "untracked.txt"); string(got) != "keep me\n" {
		t.Fatalf("server untracked.txt after hard reset = %q, want keep me", string(got))
	}
	if got := h.app.session.Snapshot().Status.Head; got != c1 {
		t.Fatalf("snapshot HEAD = %q, want %q", got, c1)
	}
}
