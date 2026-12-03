package app

// The Repository Settings dialog over a real loopback SSH connection: the
// read and the write run on the server, the placeholders show the server's
// global identity, saving writes the server repository's configuration, and
// clearing both keys falls commits back to the server's global identity.
// The loopback sshd runs on this machine, so WithServerEnv isolates the
// server session's GIT_CONFIG_GLOBAL from the real user configuration.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Over a real loopback SSH connection, opening the dialog reads the server
// repository's own keys and shows the server's global identity in the
// placeholders; saving writes the server repository's configuration, a commit
// the app makes on the server carries the saved author, and clearing both
// keys falls the next commit back to the server's global identity.
func TestRepoSettingsLoopbackSSH(t *testing.T) {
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

	remoteDir := srv.InitRepo(t, "repo-settings")
	srv.RunGit(t, remoteDir, "config", "--local", "--unset-all", "user.name")
	srv.RunGit(t, remoteDir, "config", "--local", "--unset-all", "user.email")
	repo := sshStoreRepo(t, srv, remoteDir)

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()

	// The repository sets no keys of its own: the inputs are empty and the
	// placeholders are the server session's global values — never the test
	// process's isolated global configuration, which has none.
	if field := repoSettingsField(t, h, "Repository user name"); field.Value != "" {
		t.Fatalf("name input = %q, want empty", field.Value)
	} else if field.Placeholder != "Server Global" {
		t.Fatalf("name placeholder = %q, want the server's global Server Global", field.Placeholder)
	}
	if field := repoSettingsField(t, h, "Repository user email"); field.Placeholder != "srv.global@example.com" {
		t.Fatalf("email placeholder = %q, want the server's global srv.global@example.com", field.Placeholder)
	}

	typeInRepoSettingsField(t, h, "Repository user name", "SSH Repo Author")
	typeInRepoSettingsField(t, h, "Repository user email", "ssh.repo@example.com")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after a successful save; texts=%q", h.ui.Texts())
	}
	content := string(srv.ReadFile(t, remoteDir, ".git/config"))
	if !strings.Contains(content, "SSH Repo Author") || !strings.Contains(content, "ssh.repo@example.com") {
		t.Fatalf("the server configuration lacks the written identity:\n%s", content)
	}

	// A commit through the app's commit box carries the new author on the
	// server.
	srv.WriteFile(t, remoteDir, "authored.txt", []byte("authored\n"))
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage authored.txt")
	h.drain()
	typeCommitMessage(t, h, "ssh authored")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH commit failed: %v", err)
	}
	out := srv.RunGit(t, remoteDir, "log", "-1", "--format=%an%x00%ae")
	name, email, ok := strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "SSH Repo Author" || email != "ssh.repo@example.com" {
		t.Fatalf("server commit author = %q <%q>, want SSH Repo Author <ssh.repo@example.com>", name, email)
	}

	// Clearing both keys unsets them on the server and falls the next commit
	// back to the isolated server global identity.
	openRepoSettingsThroughMenu(t, h)
	h.drain()
	typeInRepoSettingsField(t, h, "Repository user name", "")
	typeInRepoSettingsField(t, h, "Repository user email", "")
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if repoSettingsUI(h.app).open {
		t.Fatal("the dialog stayed open after clearing the keys")
	}
	srv.WriteFile(t, remoteDir, "fallback.txt", []byte("fallback\n"))
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage fallback.txt")
	h.drain()
	typeCommitMessage(t, h, "ssh fallback")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("SSH fallback commit failed: %v", err)
	}
	out = srv.RunGit(t, remoteDir, "log", "-1", "--format=%an%x00%ae")
	name, email, ok = strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "Server Global" || email != "srv.global@example.com" {
		t.Fatalf("server commit author after clearing = %q <%q>, want Server Global <srv.global@example.com>", name, email)
	}
}
