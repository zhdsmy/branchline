package app

// The Repository Settings dialog's issue tracker rules over a real loopback
// SSH connection: the rules save on the server, and the commit details link
// with them there. The loopback sshd runs on this machine, so WithServerEnv
// isolates the server session's git configuration from the real user one.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Over SSH the rules write lands in the server repository's own file, and
// the links the commit detail shows open the substituted URL.
func TestRepoSettingsTrackerLoopbackSSH(t *testing.T) {
	isolatedPrefsGitConfig(t)

	serverGitConf := filepath.Join(t.TempDir(), "server-gitconfig")
	if err := os.WriteFile(serverGitConf, []byte("[user]\n\tname = Server Global\n\temail = srv.global@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("GIT_CONFIG_GLOBAL", serverGitConf),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
	)
	if binDir := srv.BinDir(); binDir != "" {
		if pathEnv := os.Getenv("PATH"); pathEnv != "" {
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+pathEnv)
		} else {
			t.Setenv("PATH", binDir)
		}
	}

	remoteDir := srv.InitRepo(t, "tracker-settings")
	srv.WriteFile(t, remoteDir, "b.txt", []byte("two\n"))
	srv.RunGit(t, remoteDir, "add", "b.txt")
	srv.RunGit(t, remoteDir, "commit", "-q", "-m", "fix #55 now")
	repo := sshStoreRepo(t, srv, remoteDir)

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()

	mustClick(t, h, "Add Rule")
	h.ui.Frame()
	typeInRuleField(t, h, "Rule 1 Pattern", "#(\\d+)")
	typeInRuleField(t, h, "Rule 1 URL", "https://ssh-tracker.example.com/issues/$1")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after a successful save; texts=%q", h.ui.Texts())
	}
	content := string(srv.ReadFile(t, remoteDir, ".git/issuetracker"))
	if !strings.Contains(content, "https://ssh-tracker.example.com/issues/$1") {
		t.Fatalf("the server file lacks the saved rule:\n%s", content)
	}

	// The commit detail of the server repository links the reference with
	// the new rules at once.
	if err := h.ui.Click("History"); err != nil {
		t.Fatalf("click History nav row: %v", err)
	}
	h.ui.Frame()
	head := strings.TrimSpace(srv.RunGit(t, remoteDir, "rev-parse", "HEAD"))
	clickCommitRow(t, h, head, "fix #55 now")
	h.ui.Frame()
	h.drain()

	link := accessLink(t, h, "#55")
	clickAccess(t, h, link)
	urls := h.ui.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://ssh-tracker.example.com/issues/55" {
		t.Fatalf("opened URLs = %v, want the server rule's URL", urls)
	}
}
