package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/refview"
)

// The repository list mixing a local and an SSH repository: the palette
// lists both with their own locations, choosing the SSH repository opens it,
// and in it a remote-tracking branch locates its commit exactly as a local
// repository's does — all of it read-only.
func TestQuickLaunchLoopbackSSH(t *testing.T) {
	local := newGitRepo(t, "ql-ssh-local")
	local.CommitFile("a.txt", "one\n", "local commit")

	sshRepo, srv := loopbackSSHRepo(t)
	sshRepo.Name = "ql-ssh-server"
	srv.WriteFile(t, sshRepo.Path, "seed.txt", []byte("seed\n"))
	srv.RunGit(t, sshRepo.Path, "add", "--", "seed.txt")
	srv.RunGit(t, sshRepo.Path, "commit", "-m", "seed commit")
	first := strings.TrimSpace(srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD"))
	bare := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, sshRepo.Path, "remote", "add", "origin", bare)
	srv.RunGit(t, sshRepo.Path, "push", "-u", "origin", "main")
	srv.RunGit(t, sshRepo.Path, "push", "origin", first+":refs/heads/ssh-remote-only")
	srv.RunGit(t, sshRepo.Path, "fetch", "origin")
	srv.WriteFile(t, sshRepo.Path, "second.txt", []byte("second\n"))
	srv.RunGit(t, sshRepo.Path, "add", "--", "second.txt")
	srv.RunGit(t, sshRepo.Path, "commit", "-m", "second commit")
	second := strings.TrimSpace(srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t, sshRepo)
	rig := installMenuBar(h)
	h.openRepo(local.StoreRepo())
	h.drain()

	openQuickLaunchThroughMenu(t, h, rig)
	st := quickLaunchStateOf(h)
	sshItem, localItem := -1, -1
	for i, it := range st.items {
		switch it.ID {
		case "repo:" + sshRepoIDOf(t, h):
			sshItem = i
			if !strings.Contains(it.Detail, sshRepo.Host) {
				t.Errorf("SSH repository detail = %q, want the host in it", it.Detail)
			}
		case "repo:" + localRepoIDOf(t, h, "ql-ssh-local"):
			localItem = i
		}
	}
	if sshItem < 0 || localItem < 0 {
		t.Fatalf("repositories missing from the palette: ssh=%d local=%d, items=%q", sshItem, localItem, quickLaunchTitles(st.items))
	}

	// Choose the SSH repository: the palette closes and the session opens it.
	chooseQuickLaunchQuery(t, h, "ql-ssh-server")
	if st.palette.Open {
		t.Fatal("the palette stayed open after Enter chose the SSH repository")
	}
	h.drain()
	if !h.app.session.HasRepo() || h.app.session.Meta().Name != "ql-ssh-server" {
		t.Fatalf("session repository = %+v, want ql-ssh-server", h.app.session.Meta())
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if !h.app.session.Loaded() {
		t.Fatal("the SSH repository never loaded")
	}

	// Inside it, a remote-tracking branch locates the commit it points at.
	openQuickLaunchThroughMenu(t, h, rig)
	chooseQuickLaunchQuery(t, h, "ssh-remote-only")
	h.drain()
	h.drain()

	if h.app.route.page != pageHistory {
		t.Fatalf("page = %v after choosing the remote branch, want the History page", h.app.route.page)
	}
	hv := &h.app.historyView
	if hv.sel != first {
		t.Fatalf("history selection = %q, want the origin/ssh-remote-only tip %q", hv.sel, first)
	}
	pick := h.app.refsView.pick
	if len(pick) != 1 || !pick[refview.RemoteBranchPickKey("refs/remotes/origin/ssh-remote-only")] {
		t.Fatalf("sidebar selection = %+v, want only origin/ssh-remote-only", pick)
	}
	if hv.detailErr != nil {
		t.Fatalf("revealed detail error over SSH: %v", hv.detailErr)
	}
	if len(hv.files) != 1 || hv.files[0].Path != "seed.txt" {
		t.Fatalf("revealed files over SSH = %+v, want exactly [seed.txt]", hv.files)
	}

	// The whole round trip is read-only: HEAD, refs and the working tree of
	// the remote repository are exactly as before.
	if got := strings.TrimSpace(srv.RunGit(t, sshRepo.Path, "rev-parse", "HEAD")); got != second {
		t.Fatalf("remote HEAD = %q, want unchanged %q", got, second)
	}
	if got := srv.RunGit(t, sshRepo.Path, "status", "--porcelain=v1"); got != "" {
		t.Fatalf("remote working tree changed: %q", got)
	}
}

// sshRepoIDOf is the store ID the seeded SSH repository was saved under.
func sshRepoIDOf(t *testing.T, h *testHarness) string {
	t.Helper()
	for _, r := range h.store.Repos() {
		if r.Name == "ql-ssh-server" {
			return r.ID
		}
	}
	t.Fatal("ql-ssh-server missing from the store")
	return ""
}

// localRepoIDOf is the store ID of the repository named name.
func localRepoIDOf(t *testing.T, h *testHarness, name string) string {
	t.Helper()
	for _, r := range h.store.Repos() {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("repository %q missing from the store", name)
	return ""
}
