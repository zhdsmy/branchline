package app

// The Submodules section over a real loopback SSH connection: the rows list
// the server's submodules, Open saves a new SSH repository entry carrying
// the connection of the repository it came from, and Update Submodule
// checks the recorded commit out on the server. The submodule URLs are
// local paths of the server, which only the fixtures' own commands permit
// the file transport for; the update itself needs no transport because the
// submodule is already cloned.

import (
	"path"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/activity"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// addSSHSubmodule records submodule sub in the server repository dir at
// path lib with two commits, and commits the addition. The recorded commit
// is the submodule source's main tip.
func addSSHSubmodule(t *testing.T, srv *sshtest.Target, dir string) (sub string) {
	t.Helper()
	sub = srv.InitRepo(t, "subsrc")
	srv.WriteFile(t, sub, "two.txt", []byte("two\n"))
	srv.RunGit(t, sub, "add", "two.txt")
	srv.RunGit(t, sub, "commit", "-q", "-m", "sub two")
	srv.RunGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub, "lib")
	srv.RunGit(t, dir, "commit", "-q", "-m", "add lib")
	return sub
}

// Over a real loopback SSH connection, Open on a checked-out submodule
// resolves its top level on the server and saves a new SSH repository
// entry: host, user, port and identity are those of the repository the row
// belonged to, and the path is the server's.
func TestSubmoduleSidebarLoopbackSSHOpen(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	addSSHSubmodule(t, srv, repo.Path)

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}
	if _, ok := sidebarSectionEntry(h, "Submodules"); !ok {
		t.Fatal("Submodules section missing over SSH with a recorded submodule")
	}

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()

	meta := h.app.session.Meta()
	if meta.Kind != store.SSH {
		t.Fatalf("opened repository kind = %q, want SSH", meta.Kind)
	}
	if meta.Host != repo.Host || meta.User != repo.User || meta.Port != repo.Port {
		t.Fatalf("opened repository connects to %s@%s:%d, want the source repository's %s@%s:%d",
			meta.User, meta.Host, meta.Port, repo.User, repo.Host, repo.Port)
	}
	if meta.Identity != repo.Identity {
		t.Fatalf("opened repository identity = %q, want the source repository's %q", meta.Identity, repo.Identity)
	}
	resolved := strings.TrimSpace(srv.RunGit(t, path.Join(repo.Path, "lib"), "rev-parse", "--show-toplevel"))
	if meta.Path != resolved {
		t.Fatalf("opened repository path = %q, want the server's resolved path %q", meta.Path, resolved)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened SSH submodule failed: %v", err)
	}
	wantHead := strings.TrimSpace(srv.RunGit(t, path.Join(repo.Path, "lib"), "rev-parse", "HEAD"))
	if got := h.app.session.Snapshot().Status.Head; got != wantHead {
		t.Fatalf("opened repository HEAD = %q, want %q", got, wantHead)
	}
	entries := 0
	for _, r := range h.store.Repos() {
		if r.Kind == store.SSH && r.Path == meta.Path {
			entries++
		}
	}
	if entries != 1 {
		t.Fatalf("store SSH entries at %q = %d, want exactly 1", meta.Path, entries)
	}
}

// Over SSH, Copy Path puts the server-side full path on the clipboard: the
// repository's server path plus the submodule's path inside it.
func TestSubmoduleSidebarLoopbackSSHCopyPath(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	addSSHSubmodule(t, srv, repo.Path)

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	h.drain()

	h.ui.SetClipboard("")
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Copy Path"); err != nil {
		t.Fatalf("choose Copy Path: %v; menu=%q", err, menu)
	}
	want := repo.Path + "/lib"
	if got := h.ui.Clipboard(); got != want {
		t.Fatalf("clipboard = %q, want the server path %q", got, want)
	}
}

// Over a real loopback SSH connection, Update Submodule on a submodule
// checked out behind the recorded commit moves it to the recorded commit on
// the server, without a confirmation dialog.
func TestSubmoduleSidebarLoopbackSSHUpdate(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	sub := addSSHSubmodule(t, srv, repo.Path)
	srv.RunGit(t, path.Join(repo.Path, "lib"), "checkout", "-q", "HEAD~1")

	h := newTestApp(t)
	openSyncRepo(t, h, repo)
	h.drain()

	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()

	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("updating the behind submodule over SSH failed: %v", err)
	}
	if confirmDialogOpen(h) {
		t.Fatalf("a confirmation dialog opened although the submodule had nothing to lose; texts=%q", h.ui.Texts())
	}
	recorded := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))
	if got := strings.TrimSpace(srv.RunGit(t, path.Join(repo.Path, "lib"), "rev-parse", "HEAD")); got != recorded {
		t.Fatalf("submodule HEAD after the SSH update = %q, want the recorded %q", got, recorded)
	}
	// The update ran through the write path: one Activity entry holds the
	// server-side git submodule update command.
	var updateEntry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.Contains(e.Label, "Update submodule lib") {
			updateEntry = e
		}
	}
	if updateEntry == nil {
		t.Fatalf("no Update submodule entry among %d activity entries", len(activityEntries(h)))
	}
	commands := entryCommands(t, updateEntry)
	ranUpdate := false
	for _, cmd := range commands {
		if len(cmd.Args) >= 2 && cmd.Args[0] == "submodule" && cmd.Args[1] == "update" {
			ranUpdate = true
		}
	}
	if !ranUpdate {
		t.Fatalf("the SSH activity entry holds no git submodule update command; commands %v", commands)
	}
}

// Submodules in a repository on a configured Linux SSH container (sshlab):
// the section reads the state of each submodule on the server, Update
// Submodule moves a behind one to the recorded commit, and Open saves and
// opens the submodule as an SSH repository of the same server. The test
// skips without the container; the reviewer runs it there.
func TestConfiguredLinuxSubmodules(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	sub := srv.InitRepo(t, "subsrc")
	srv.WriteFile(t, sub, "two.txt", []byte("two\n"))
	srv.RunGit(t, sub, "add", "two.txt")
	srv.RunGit(t, sub, "commit", "-q", "-m", "sub two")
	srv.RunGit(t, repo.Path, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", sub, "lib")
	srv.RunGit(t, repo.Path, "commit", "-q", "-m", "add lib")
	srv.RunGit(t, path.Join(repo.Path, "lib"), "checkout", "-q", "HEAD~1")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	h.drain()
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	// The state read sees the submodule one commit behind the recorded one.
	section, ok := sidebarSectionEntry(h, "Submodules")
	if !ok {
		t.Fatal("Submodules section missing on the Linux container")
	}
	if section.count != 1 {
		t.Fatalf("Submodules count = %d, want 1", section.count)
	}
	scrollSidebarRowIntoView(t, h, "sm-lib")
	if !h.ui.HasText("↓1") {
		t.Fatalf("behind count missing on the Linux row; texts=%q", h.ui.Texts())
	}

	// Update moves it to the recorded commit on the server.
	menu := openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Update Submodule"); err != nil {
		t.Fatalf("choose Update Submodule: %v; menu=%q", err, menu)
	}
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("updating the submodule on the Linux container failed: %v", err)
	}
	recorded := strings.TrimSpace(srv.RunGit(t, sub, "rev-parse", "HEAD"))
	if got := strings.TrimSpace(srv.RunGit(t, path.Join(repo.Path, "lib"), "rev-parse", "HEAD")); got != recorded {
		t.Fatalf("submodule HEAD after the Linux update = %q, want the recorded %q", got, recorded)
	}

	// Open the submodule: the new entry is an SSH repository of the same
	// server at the submodule's server path, and it loads.
	h.openRepo(repo)
	h.drain()
	h.drain()
	menu = openSubmoduleMenu(t, h, "lib")
	if err := h.ui.ChooseMenuItem("Open"); err != nil {
		t.Fatalf("choose Open: %v; menu=%q", err, menu)
	}
	h.drain()
	meta := h.app.session.Meta()
	resolved := strings.TrimSpace(srv.RunGit(t, path.Join(repo.Path, "lib"), "rev-parse", "--show-toplevel"))
	if meta.Path != resolved {
		t.Fatalf("opened repository path = %q, want the server's %q", meta.Path, resolved)
	}
	if meta.Host != repo.Host || meta.User != repo.User || meta.Port != repo.Port {
		t.Fatalf("opened repository connects to %s@%s:%d, want the source repository's %s@%s:%d",
			meta.User, meta.Host, meta.Port, repo.User, repo.Host, repo.Port)
	}
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("loading the opened submodule failed: %v", err)
	}
}
