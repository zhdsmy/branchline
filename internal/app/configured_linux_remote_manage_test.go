package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// remoteManageLinuxServerState is the remote configuration and the
// remote-tracking references of the server repository at dir, as one string:
// identical snapshots prove a cancel or an unrelated write changed nothing.
func remoteManageLinuxServerState(t *testing.T, srv *sshtest.Target, dir string) string {
	t.Helper()
	return srv.RunShell(t,
		"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(dir)+" config --get-regexp '^remote\\.' 2>/dev/null || true\n"+
			"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(dir)+" for-each-ref refs/remotes 2>/dev/null || true")
}

// Remote management on a configured Linux SSH container (sshlab): adding a
// remote through the New Remote dialog wires its URL into the server's
// configuration and fetches its branches, the remote row's Fetch menu item
// picks up new commits pushed to the bare repository, Edit changes the URL
// without touching the other remote, and Delete — canceled first, confirmed
// after — removes exactly that remote's configuration and tracking refs.
func TestConfiguredLinuxRemoteManage(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path

	// origin wired and pushed, and two bare repositories on the same server:
	// upstream holds a copy of main, spare stays empty for the URL edit.
	originBare := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", originBare)
	srv.RunGit(t, repoDir, "push", "-q", "-u", "origin", "main")
	upstreamBare := srv.InitBareRepo(t, "upstream")
	srv.RunGit(t, repoDir, "push", "-q", upstreamBare, "main")
	spareBare := srv.InitBareRepo(t, "spare")
	bareMain := srv.RunGit(t, upstreamBare, "rev-parse", "refs/heads/main")

	h := newTestApp(t)
	closeSync(t, h)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// Add upstream with Fetch after adding: the URL lands in the server's
	// configuration and refs/remotes/upstream/main equals the bare's main.
	if err := h.ui.Click("New Remote"); err != nil {
		t.Fatalf("click New Remote: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type("upstream")
	typeField(t, h, "URL", upstreamBare, false)
	clickDialogButton(t, h, "Add Remote")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Linux SSH add error: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "config", "--get", "remote.upstream.url"); got != upstreamBare {
		t.Fatalf("server remote.upstream.url = %q, want %q", got, upstreamBare)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/upstream/main"); got != bareMain {
		t.Fatalf("server refs/remotes/upstream/main = %q, want the bare's main %q", got, bareMain)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleListItem, "upstream"); !ok {
		t.Fatalf("upstream missing from the sidebar after add; texts=%q", h.ui.Texts())
	}
	if _, ok := h.ui.Find("upstream/main"); !ok {
		t.Fatalf("upstream/main missing after the add fetch; texts=%q", h.ui.Texts())
	}

	// A peer pushes a new commit onto the bare's main; the remote row's Fetch
	// menu item moves refs/remotes/upstream/main onto it without touching HEAD.
	peerDir := srv.TempDir(t, "peer")
	srv.RunShell(t, "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1\n"+
		"git clone -q "+shellQ(upstreamBare)+" "+shellQ(peerDir)+"\n"+
		"cd "+shellQ(peerDir)+"\n"+
		"git config user.name Peer\ngit config user.email peer@branchline.invalid\n"+
		"printf 'peer\\n' > peer.txt\ngit add -- peer.txt\ngit commit -q -m 'peer commit'\n"+
		"git push -q origin main\n")
	peerMain := srv.RunGit(t, upstreamBare, "rev-parse", "refs/heads/main")
	if peerMain == bareMain {
		t.Fatal("fixture broken: the peer push did not move the bare's main")
	}

	headBefore := srv.RunGit(t, repoDir, "rev-parse", "HEAD")
	chooseRemoteFetch(t, h, "upstream")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH remote fetch failed: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/upstream/main"); got != peerMain {
		t.Fatalf("after Fetch refs/remotes/upstream/main = %q, want %q", got, peerMain)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("Fetch moved the server's HEAD: got %q, want unchanged %q", got, headBefore)
	}

	// Edit upstream's URL to the spare bare: only that one configuration value
	// changes — origin's configuration and both remotes' tracking refs stay.
	before := remoteManageLinuxServerState(t, srv, repoDir)
	if err := h.ui.RightClick("upstream"); err != nil {
		t.Fatalf("right-click upstream: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Edit 'upstream'…"); err != nil {
		t.Fatalf("choose Edit 'upstream'…: %v", err)
	}
	h.ui.Frame()
	typeField(t, h, "URL", spareBare, true)
	clickDialogButton(t, h, "Save")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Linux SSH edit error: %v", err)
	}
	if got := srv.RunGit(t, repoDir, "config", "--get", "remote.upstream.url"); got != spareBare {
		t.Fatalf("server remote.upstream.url after edit = %q, want %q", got, spareBare)
	}
	if got := srv.RunGit(t, repoDir, "config", "--get", "remote.origin.url"); got != originBare {
		t.Fatalf("server remote.origin.url after the edit = %q, want unchanged %q", got, originBare)
	}
	after := remoteManageLinuxServerState(t, srv, repoDir)
	if after == before {
		t.Fatal("the edit changed nothing of the server's remote state")
	}
	if strings.Replace(after, "remote.upstream.url "+spareBare, "remote.upstream.url "+upstreamBare, 1) != before {
		t.Fatalf("the edit changed more than remote.upstream.url:\nbefore=%q\nafter=%q", before, after)
	}

	// Delete upstream: canceling first leaves every configuration entry and
	// every remote-tracking ref in place; confirming removes exactly
	// upstream's while origin's configuration and refs and both bare
	// repositories stay untouched.
	before = remoteManageLinuxServerState(t, srv, repoDir)
	if err := h.ui.RightClick("upstream"); err != nil {
		t.Fatalf("right-click upstream for delete: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete 'upstream'…"); err != nil {
		t.Fatalf("choose Delete 'upstream'…: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("Cancel"); err != nil {
		t.Fatalf("cancel Delete Remote: %v", err)
	}
	h.ui.Frame()
	if got := remoteManageLinuxServerState(t, srv, repoDir); got != before {
		t.Fatalf("canceling Delete Remote changed the server state:\nbefore=%q\nafter=%q", before, got)
	}

	if err := h.ui.RightClick("upstream"); err != nil {
		t.Fatalf("right-click upstream for delete again: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("Delete 'upstream'…"); err != nil {
		t.Fatalf("choose Delete 'upstream'… again: %v", err)
	}
	h.ui.Frame()
	clickDialogButton(t, h, "Confirm Delete Remote")
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected Linux SSH delete error: %v", err)
	}
	if remotes := strings.Fields(srv.RunGit(t, repoDir, "remote")); slices.Contains(remotes, "upstream") {
		t.Fatalf("upstream survived the confirmed delete: remotes %q", remotes)
	}
	if !strings.Contains(srv.RunGit(t, repoDir, "remote"), "origin") {
		t.Fatal("origin vanished even though only upstream was deleted")
	}
	if out := strings.TrimSpace(srv.RunShell(t,
		"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(repoDir)+
			" rev-parse --verify --quiet refs/remotes/upstream/main >/dev/null 2>&1 && printf present || printf absent")); out != "absent" {
		t.Fatalf("refs/remotes/upstream/main after delete = %q, want absent", out)
	}
	if got := srv.RunGit(t, repoDir, "rev-parse", "refs/remotes/origin/main"); got != bareMain {
		t.Fatalf("refs/remotes/origin/main after delete = %q, want %q", got, bareMain)
	}
	if got := srv.RunGit(t, upstreamBare, "rev-parse", "refs/heads/main"); got != peerMain {
		t.Fatalf("the upstream bare's main = %q, want %q: deleting a remote must not touch the bare", got, peerMain)
	}
	if out := strings.TrimSpace(srv.RunShell(t,
		"GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 git -C "+git.ShellQuote(originBare)+
			" rev-parse --verify --quiet refs/heads/main >/dev/null 2>&1 && printf present || printf absent")); out != "present" {
		t.Fatalf("origin bare's main after the delete = %q, want present", out)
	}
	if _, ok := h.ui.AccessByRole(ui.RoleListItem, "upstream"); ok {
		t.Fatal("upstream stayed visible in the sidebar after delete")
	}
	if _, ok := h.ui.Find("upstream/main"); ok {
		t.Fatal("upstream/main stayed visible in the sidebar after delete")
	}
}
