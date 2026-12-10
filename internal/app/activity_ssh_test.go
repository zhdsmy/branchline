package app

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/activity"
)

// activityEntryByLabel finds the one entry with label, failing the test when
// it is missing.
func activityEntryByLabel(t *testing.T, h *testHarness, label string) *activity.Entry {
	t.Helper()
	var entry *activity.Entry
	for _, e := range activityEntries(h) {
		if e.Label == label {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no %q entry among %d entries", label, len(activityEntries(h)))
	}
	return entry
}

// assertGitCommandsRecorded verifies the entry carries the git command itself
// — never an ssh shell invocation — and no askpass protocol bytes.
func assertGitCommandsRecorded(t *testing.T, e *activity.Entry, prefix string) {
	t.Helper()
	cmds, dropped := e.Commands()
	found := false
	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Command, prefix) {
			found = true
		}
		if strings.HasPrefix(cmd.Command, "$ ssh ") || strings.Contains(cmd.Command, "ssh ") && !strings.Contains(cmd.Command, "git") {
			t.Fatalf("the record holds a shell invocation instead of the git command: %q", cmd.Command)
		}
		// The askpass protocol's record separator must never survive into
		// the window: its presence means a protocol line leaked unredacted.
		if strings.ContainsRune(cmd.Stdout, '\x1e') || strings.ContainsRune(cmd.Stderr, '\x1e') {
			t.Fatalf("askpass protocol bytes leaked into the record of %q", cmd.Command)
		}
	}
	if !found {
		t.Fatalf("entry %q carries no command starting %q; commands=%q dropped=%d", e.Label, prefix, commandLines(cmds), dropped)
	}
}

// A branch created through the sidebar on a loopback SSH repository records
// one entry whose commands are the git commands themselves, proving the
// recording path works through the SSH executor.
func TestActivityLoopbackSSHBranchWrite(t *testing.T) {
	repo, _ := loopbackSSHRepo(t)
	h := newTestApp(t)
	installActivityHooks(h)
	closeSync(t, h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	if err := h.ui.Click("New Branch"); err != nil {
		t.Fatalf("click New Branch: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.ui.Type("activity-ssh-branch")
	h.ui.Frame()
	clickDialogButton(t, h, "Create Branch")
	h.drain()

	entry := activityEntryByLabel(t, h, "Create branch activity-ssh-branch")
	if entry.Status() != activity.Succeeded {
		t.Fatalf("entry status = %q, want Succeeded (err %q)", entry.Status(), entry.Err)
	}
	assertGitCommandsRecorded(t, entry, "$ git checkout -b ")
}

// Fetch and Push on a loopback SSH repository each record one entry whose
// commands are the git commands rather than the ssh transport.
func TestActivityLoopbackSSHFetchPush(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	bare := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repo.Path, "remote", "add", "origin", bare)
	srv.RunGit(t, repo.Path, "push", "-u", "origin", "main")

	h := newTestApp(t)
	installActivityHooks(h)
	closeSync(t, h)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	// Publish a branch without upstream through the Push dialog.
	srv.RunGit(t, repo.Path, "checkout", "-b", "feature")
	srv.WriteFile(t, repo.Path, "feature.txt", []byte("feature\n"))
	srv.RunGit(t, repo.Path, "add", "--", "feature.txt")
	srv.RunGit(t, repo.Path, "commit", "-m", "feature commit")
	h.app.session.Reload()
	h.drain()
	clickPushConfirm(t, h)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("setup: unexpected error after push: %v", err)
	}

	pushEntry := activityEntryByLabel(t, h, "Pushing")
	if pushEntry.Status() != activity.Succeeded {
		t.Fatalf("push entry status = %q, want Succeeded (err %q)", pushEntry.Status(), pushEntry.Err)
	}
	assertGitCommandsRecorded(t, pushEntry, "$ git push")

	// A peer advances origin/feature, then Fetch updates the tracking ref.
	peerDir := srv.TempDir(t, "peer")
	srv.RunShell(t, "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1\n"+
		"git clone -q "+shellQ(bare)+" "+shellQ(peerDir)+"\n"+
		"cd "+shellQ(peerDir)+"\n"+
		"git config user.name Peer\ngit config user.email peer@branchline.invalid\n"+
		"git checkout -q feature\n"+
		"printf 'peer\\n' > peer.txt\ngit add -- peer.txt\ngit commit -q -m 'peer commit'\n"+
		"git push -q origin feature\n")

	clickFetch(t, h)
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("unexpected error after fetch: %v", err)
	}

	fetchEntry := activityEntryByLabel(t, h, "Fetching")
	if fetchEntry.Status() != activity.Succeeded {
		t.Fatalf("fetch entry status = %q, want Succeeded (err %q)", fetchEntry.Status(), fetchEntry.Err)
	}
	assertGitCommandsRecorded(t, fetchEntry, "$ git fetch")
}

// A clone onto an SSH server through the Clone dialog records one entry with
// the git clone command of the server.
func TestActivityLoopbackSSHClone(t *testing.T) {
	srv := startCloneSSHServer(t)
	resetCloneSSHMemory(t)
	source := srv.InitRepo(t, "source")
	serverRoot := srv.TempDir(t, "clones")

	h := newTestApp(t)
	installActivityHooks(h)
	closeSync(t, h)

	openCloneDialogAtSSH(t, h)
	folder := sshServerFolderAddress(t, srv, serverRoot)
	// The server clones from its own file system: the URL is the source
	// repository's server-local path, as the user would type it.
	cloneSSHInto(t, h, source, folder, srv.Identity, "cloned-activity")

	if h.app.cloneUI().open {
		t.Fatalf("setup: dialog stayed open after the server clone; err %q", h.app.cloneUI().err)
	}
	var entry *activity.Entry
	for _, e := range activityEntries(h) {
		if strings.HasPrefix(e.Label, "Cloning ") {
			entry = e
		}
	}
	if entry == nil {
		t.Fatalf("no Cloning entry among %d entries", len(activityEntries(h)))
	}
	if entry.Status() != activity.Succeeded {
		t.Fatalf("server clone entry status = %q, want Succeeded (err %q)", entry.Status(), entry.Err)
	}
	assertGitCommandsRecorded(t, entry, "$ git clone ")
}

// Fetch and Push on a configured Linux SSH repository (sshlab) each record
// one Succeeded entry, and the commands and output match what the server
// ran.
func TestConfiguredLinuxActivityFetchPush(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	repoDir := repo.Path
	bareDir := srv.InitBareRepo(t, "origin")
	srv.RunGit(t, repoDir, "remote", "add", "origin", bareDir)
	srv.RunGit(t, repoDir, "push", "-u", "origin", "main")

	h := newTestApp(t, repo)
	installActivityHooks(h)
	closeSync(t, h)
	selectRepo(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}
	if !h.app.session.Loaded() {
		t.Fatal("Linux SSH snapshot did not load")
	}

	// Publish a branch without upstream through Push.
	srv.RunGit(t, repoDir, "checkout", "-b", "feature")
	srv.WriteFile(t, repoDir, "feature.txt", []byte("feature\n"))
	srv.RunGit(t, repoDir, "add", "--", "feature.txt")
	srv.RunGit(t, repoDir, "commit", "-m", "feature commit")
	featureHead := srv.RunGit(t, repoDir, "rev-parse", "HEAD")

	h.app.session.Reload()
	h.drain()
	clickPushConfirm(t, h)
	h.drain()

	if got := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/feature"); got != featureHead {
		t.Fatalf("setup: bare refs/heads/feature = %q, want %q", got, featureHead)
	}
	pushEntry := activityEntryByLabel(t, h, "Pushing")
	if pushEntry.Status() != activity.Succeeded {
		t.Fatalf("push entry status = %q, want Succeeded (err %q)", pushEntry.Status(), pushEntry.Err)
	}
	assertGitCommandsRecorded(t, pushEntry, "$ git push")

	// A peer advances origin/feature; Fetch records the fetch command with
	// the server's own output.
	peerDir := srv.TempDir(t, "peer")
	srv.RunShell(t, "set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1\n"+
		"git clone -q "+shellQ(bareDir)+" "+shellQ(peerDir)+"\n"+
		"cd "+shellQ(peerDir)+"\n"+
		"git config user.name Peer\ngit config user.email peer@branchline.invalid\n"+
		"git checkout -q feature\n"+
		"printf 'peer\\n' > peer.txt\ngit add -- peer.txt\ngit commit -q -m 'peer commit'\n"+
		"git push -q origin feature\n")
	peerHead := srv.RunGit(t, bareDir, "rev-parse", "refs/heads/feature")

	clickFetch(t, h)
	h.drain()
	if got := srv.RunGit(t, repoDir, "rev-parse", "origin/feature"); got != peerHead {
		t.Fatalf("after Linux Fetch origin/feature = %q, want %q", got, peerHead)
	}

	fetchEntry := activityEntryByLabel(t, h, "Fetching")
	if fetchEntry.Status() != activity.Succeeded {
		t.Fatalf("fetch entry status = %q, want Succeeded (err %q)", fetchEntry.Status(), fetchEntry.Err)
	}
	assertGitCommandsRecorded(t, fetchEntry, "$ git fetch")
	cmds := entryCommands(t, fetchEntry)
	fetchOutput := ""
	for _, cmd := range cmds {
		if strings.HasPrefix(cmd.Command, "$ git fetch") {
			fetchOutput = cmd.Stdout + cmd.Stderr
		}
	}
	if !strings.Contains(fetchOutput, "feature") {
		t.Fatalf("the fetch record's output does not name the fetched branch; output=%q", fetchOutput)
	}
}
