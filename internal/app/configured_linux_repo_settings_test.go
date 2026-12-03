package app

// Repository Settings on a configured Linux SSH container (sshlab): opening
// the dialog reads the server repository's identity, the placeholders show
// the server's global one, saving writes the server's configuration, and a
// commit the app makes there carries the saved author. The container is
// disposable, so its user's global configuration is the test's own.

import (
	"strings"
	"testing"
)

func TestConfiguredLinuxRepoSettings(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)
	isolatedPrefsGitConfig(t)

	// The container's global identity is the test's own: the repository has
	// the fixture's local keys, so the inputs load with them and the
	// placeholders answer the server's global values. Restore the container's
	// global identity on cleanup so later tests in the same container see a
	// clean state.
	t.Cleanup(func() {
		srv.RunShell(t, "git config --global --unset-all user.name 2>/dev/null || true; git config --global --unset-all user.email 2>/dev/null || true")
	})
	srv.RunShell(t, "git config --global user.name 'Linux Global' && git config --global user.email linux.global@example.com")

	h := newTestApp(t)
	openSSHRepoThroughSwitcher(t, h, repo)
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("Linux SSH snapshot load failed: %v", err)
	}

	openRepoSettingsThroughMenu(t, h)
	h.drain()

	if field := repoSettingsField(t, h, "Repository user name"); field.Value != "Branchline Test" {
		t.Fatalf("name input = %q, want the server's fixture Branchline Test", field.Value)
	} else if field.Placeholder != "Linux Global" {
		t.Fatalf("name placeholder = %q, want the server's global Linux Global", field.Placeholder)
	}
	if field := repoSettingsField(t, h, "Repository user email"); field.Placeholder != "linux.global@example.com" {
		t.Fatalf("email placeholder = %q, want linux.global@example.com", field.Placeholder)
	}

	// Saving writes the server repository's own keys.
	typeInRepoSettingsField(t, h, "Repository user name", "Linux Repo Author")
	typeInRepoSettingsField(t, h, "Repository user email", "linux.repo@example.com")
	mustClick(t, h, "Save Repository Settings")
	h.drain()

	if repoSettingsUI(h.app).open {
		t.Fatalf("the dialog stayed open after a successful save; texts=%q", h.ui.Texts())
	}
	if got := srv.RunGit(t, repo.Path, "config", "--local", "--get", "user.name"); got != "Linux Repo Author" {
		t.Fatalf("server local user.name = %q, want Linux Repo Author", got)
	}

	// A commit through the app's commit box carries the saved author.
	srv.WriteFile(t, repo.Path, "authored.txt", []byte("authored\n"))
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage authored.txt")
	h.drain()
	typeCommitMessage(t, h, "linux authored")
	mustClick(t, h, "Commit")
	h.drain()
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("Linux SSH commit failed: %v", err)
	}
	out := srv.RunGit(t, repo.Path, "log", "-1", "--format=%an%x00%ae")
	name, email, ok := strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "Linux Repo Author" || email != "linux.repo@example.com" {
		t.Fatalf("server commit author = %q <%q>, want Linux Repo Author <linux.repo@example.com>", name, email)
	}

	// Clearing both keys unsets them on the server, and the server's global
	// identity names the next commit again.
	openRepoSettingsThroughMenu(t, h)
	h.drain()
	typeInRepoSettingsField(t, h, "Repository user name", "")
	typeInRepoSettingsField(t, h, "Repository user email", "")
	mustClick(t, h, "Save Repository Settings")
	h.drain()
	if repoSettingsUI(h.app).open {
		t.Fatal("the dialog stayed open after clearing the keys")
	}
	if out := srv.RunShell(t, "git -C '"+repo.Path+"' config --local --get user.name 2>/dev/null; echo rc=$?"); !strings.Contains(out, "rc=1") {
		t.Fatalf("server user.name still set after clearing: %q", out)
	}
	srv.WriteFile(t, repo.Path, "again.txt", []byte("again\n"))
	h.app.session.Reload()
	h.drain()
	mustClick(t, h, "Stage again.txt")
	h.drain()
	typeCommitMessage(t, h, "linux global author")
	mustClick(t, h, "Commit")
	h.drain()
	out = srv.RunGit(t, repo.Path, "log", "-1", "--format=%an%x00%ae")
	name, email, ok = strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "Linux Global" || email != "linux.global@example.com" {
		t.Fatalf("server commit author after clearing = %q <%q>, want Linux Global <linux.global@example.com>", name, email)
	}
}
