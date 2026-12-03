package app

import (
	"testing"
)

// Sidebar Push to on a configured Linux SSH container (sshlab): choosing
// Push to on a tracked non-current branch opens the shared Push dialog,
// Cancel leaves the server's bare remote untouched, and confirming pushes
// only that branch while HEAD stays on main. With HEAD detached on the
// server, pushing another tracked branch through the sidebar dialog lands on
// the server's bare remote while HEAD remains detached at the same commit.
func TestConfiguredLinuxSidebarPush(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "main")
	mainHead := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	// Non-current tracked branch pushed while main is checked out.
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "feature")
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "feature")
	srv.WriteFile(t, repoDir, "feature.txt", []byte("feature on linux\n"))
	srv.RunGit(t, repoDir, "add", "--", "feature.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "feature commit")
	featureTip := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	// Second tracked branch pushed once HEAD is detached on the server.
	srv.RunGit(t, repoDir, "checkout", "-q", "-b", "side", "main")
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "side")
	srv.WriteFile(t, repoDir, "side.txt", []byte("side on linux\n"))
	srv.RunGit(t, repoDir, "add", "--", "side.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "side commit")
	sideTip := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	srv.RunGit(t, repoDir, "checkout", "-q", "main")

	h := newTestApp(t)
	closeSync(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// Cancel on a non-current tracked branch leaves the server bare untouched.
	bareBefore := srv.RunGit(t, bareDir, "for-each-ref")
	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	assertSidebarPushPreselection(t, h, "feature", "origin", "feature", false)
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("click Cancel: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if pushDialogUI(h.app).open {
		t.Fatal("Push dialog stayed open after Cancel on Linux SSH")
	}
	h.drain()
	if got := srv.RunGit(t, bareDir, "for-each-ref"); got != bareBefore {
		t.Fatalf("server bare remote changed after Cancel:\nbefore=%q\nafter=%q", bareBefore, got)
	}

	// Reopen and confirm: feature lands on the server's bare remote while
	// main stays checked out at mainHead.
	chooseSidebarPush(t, h, "feature", "Push to 'origin/feature'…")
	assertSidebarPushPreselection(t, h, "feature", "origin", "feature", false)
	confirmOpenPushDialog(t, h)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH sidebar push of feature failed: %v", err)
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/feature"); got != featureTip {
		t.Fatalf("server bare refs/heads/feature = %q, want %q", got, featureTip)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
		t.Fatalf("server checked-out branch = %q, want main", got)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != mainHead {
		t.Fatalf("server HEAD moved to %q, want %q", got, mainHead)
	}

	// Detach HEAD on the server and push side through the sidebar Push dialog:
	// side lands on the server's bare remote while HEAD remains detached at
	// mainHead.
	srv.RunGit(t, repoDir, "checkout", "-q", mainHead)
	h.app.session.Reload()
	h.drain()
	if snap := h.app.session.Snapshot(); snap.Status.Branch != "" || snap.Status.Head != mainHead {
		t.Fatalf("snapshot after detach = (branch %q, head %q), want (empty, %q)", snap.Status.Branch, snap.Status.Head, mainHead)
	}

	chooseSidebarPush(t, h, "side", "Push to 'origin/side'…")
	assertSidebarPushPreselection(t, h, "side", "origin", "side", false)
	confirmOpenPushDialog(t, h)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH sidebar push with detached HEAD failed: %v", err)
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/side"); got != sideTip {
		t.Fatalf("server bare refs/heads/side = %q, want %q", got, sideTip)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != mainHead {
		t.Fatalf("server HEAD after detached push = %q, want %q", got, mainHead)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "--abbrev-ref", "HEAD"); got != "HEAD" {
		t.Fatalf("server HEAD symbolic state = %q, want detached HEAD", got)
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != mainHead {
		t.Fatalf("server bare refs/heads/main = %q, want unchanged %q", got, mainHead)
	}
}
