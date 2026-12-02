package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Force push with lease on a configured Linux SSH container (sshlab): the
// server repository's amended main diverges from its bare remote, so the
// plain push is rejected with the bare untouched, the Force Push button
// stays disabled until the explicit agreement is ticked, and the confirmed
// force push overwrites the remote branch. When a peer moves the remote
// after the lease was taken, the confirmed force push is refused atomically
// with the stale-info reason and the peer's commit survives.
func TestConfiguredLinuxForcePush(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "main")

	// Amend the initial commit on the server: the branch diverges from the
	// pushed head while origin/main still reads as the pushed one, so the
	// lease is fresh.
	head1 := srv.RunGit(t, repoDir, "rev-parse", "HEAD")
	srv.RunGit(t, repoDir, "commit", "-q", "--amend", "-m", "amended initial commit")
	head2 := srv.RunGit(t, repoDir, "rev-parse", "HEAD")
	if head2 == head1 {
		t.Fatal("fixture broken: the amend did not change the commit hash")
	}

	h := newTestApp(t)
	closeSync(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// Without force the diverged push is rejected and the bare keeps head1.
	clickPushConfirm(t, h)
	h.drain()
	if err := h.app.session.ActionErr(); err == nil {
		t.Fatal("diverged push without force produced no error")
	} else if !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("diverged push error = %q, want the rejection named", err)
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != head1 {
		t.Fatalf("bare refs/heads/main after the rejected push = %q, want the original %q untouched", got, head1)
	}
	if err := h.ui.Click("Dismiss Error"); err != nil {
		t.Fatalf("click Dismiss Error: %v", err)
	}
	h.ui.Frame()

	// Force ticked but the agreement not: the warning unfolds and the Force
	// Push button stays disabled — pressing it changes nothing on the remote.
	openToolbarPushDialog(t, h)
	tickBox(t, h, "Force push (with lease)")
	if !h.ui.HasText("Force pushing may overwrite commits on origin/main for everyone.") {
		t.Fatalf("force warning missing; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("--force-with-lease") {
		t.Fatalf("lease explanation missing; texts=%q", h.ui.Texts())
	}
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Force Push"); !ok || !btn.Disabled {
		t.Fatalf("Confirm Force Push before agreement = %+v (found=%v), want disabled", btn, ok)
	}
	if err := h.ui.Click("Confirm Force Push"); err != nil {
		t.Fatalf("click disabled Confirm Force Push: %v", err)
	}
	h.drain()
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != head1 {
		t.Fatalf("bare refs/heads/main = %q after pressing the disabled button, want %q", got, head1)
	}

	// Both boxes ticked: the fresh-lease force push overwrites the remote
	// branch with the amended commit.
	tickBox(t, h, "Confirm force push with lease")
	if btn, ok := h.ui.AccessByRole(ui.RoleButton, "Confirm Force Push"); !ok || btn.Disabled {
		t.Fatalf("Confirm Force Push after agreement = %+v (found=%v), want enabled", btn, ok)
	}
	if err := h.ui.Click("Confirm Force Push"); err != nil {
		t.Fatalf("click Confirm Force Push: %v", err)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("confirmed force push failed: %v", err)
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != head2 {
		t.Fatalf("bare refs/heads/main after the force push = %q, want %q", got, head2)
	}

	// A peer moves the remote behind the server repository's back, and the
	// server diverges locally so the overwrite would be real: the lease no
	// longer matches, the force push is refused atomically with the
	// stale-info reason, and the bare keeps the peer's commit.
	peerDir := srv.TempDir(t, "peer")
	srv.RunShell(t, "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1\n"+
		"git clone -q "+shellQ(bareDir)+" "+shellQ(peerDir)+"\n"+
		"cd "+shellQ(peerDir)+"\n"+
		"git config user.name Peer\ngit config user.email peer@branchline.invalid\n"+
		"printf 'peer\\n' > peer.txt\ngit add -- peer.txt\ngit commit -q -m 'peer moved the remote'\n"+
		"git push -q origin main\n")
	peerHead := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main")
	if peerHead == head2 {
		t.Fatal("fixture broken: the peer push did not move the remote")
	}
	srv.WriteFile(t, repoDir, "local.txt", []byte("local\n"))
	srv.RunGit(t, repoDir, "add", "--", "local.txt")
	srv.RunGit(t, repoDir, "commit", "-q", "-m", "server diverging commit")

	// The server-side commit happened behind the snapshot's back: reload so
	// the dialog captures the diverged HEAD as the state to push.
	h.app.session.Reload()
	h.drain()
	openToolbarPushDialog(t, h)
	tickBox(t, h, "Force push (with lease)")
	tickBox(t, h, "Confirm force push with lease")
	if err := h.ui.Click("Confirm Force Push"); err != nil {
		t.Fatalf("click Confirm Force Push with a stale lease: %v", err)
	}
	h.drain()

	err := h.app.session.ActionErr()
	if err == nil {
		t.Fatal("stale force push produced no error")
	}
	if !strings.HasPrefix(err.Error(), "Force push rejected (stale info)") {
		t.Fatalf("stale lease error = %q, want it to lead with the stale info reason", err)
	}
	if !h.ui.HasText("stale info") {
		t.Fatalf("toolbar error strip missing the stale info reason; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.AccessByRole(ui.RoleStatus, "Repository Error"); !ok {
		t.Fatalf("no Repository Error after the stale lease refusal; texts=%q", h.ui.Texts())
	}
	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/main"); got != peerHead {
		t.Fatalf("bare refs/heads/main after the refused force push = %q, want the concurrent %q untouched", got, peerHead)
	}
}
