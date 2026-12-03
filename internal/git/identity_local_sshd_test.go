package git_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// Over a real loopback sshd with an isolated server global configuration,
// the repository identity reads and writes on the server without touching the
// real user configuration: the strict read answers the server repository's
// own keys, the safe write lands in the server's configuration file, a commit
// carries the written author, and clearing both keys falls commits back to
// the isolated server global identity.
func TestLocalIdentitySafeLoopbackSSH(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "local-gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	serverGitConf := filepath.Join(t.TempDir(), "server-gitconfig")
	if err := os.WriteFile(serverGitConf, []byte("[user]\n\tname = Server Global\n\temail = srv.global@example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("GIT_CONFIG_GLOBAL", serverGitConf),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
	)

	dir := srv.InitRepo(t, "local-identity")
	srv.RunGit(t, dir, "config", "--local", "--unset-all", "user.name")
	srv.RunGit(t, dir, "config", "--local", "--unset-all", "user.email")

	// Clear NoGlobalConfig so git on the server uses the session's isolated
	// GIT_CONFIG_GLOBAL just as the production app does on SSH repositories.
	ex := srv.Executor(t, dir)
	ex.NoGlobalConfig = false
	r := git.New(ex)

	// Confirm the server session reads the isolated global configuration, not
	// the user's real ~/.gitconfig.
	globalID, err := r.GlobalIdentity()
	if err != nil || globalID.Name != "Server Global" || globalID.Email != "srv.global@example.com" {
		t.Fatalf("server GlobalIdentity = %+v, %v; want Server Global <srv.global@example.com>", globalID, err)
	}

	// The strict read runs on the server: the empty identity answers before
	// any write, unaffected by the server's global identity.
	live, err := r.LocalIdentityStrict()
	if err != nil || live != (git.Identity{}) {
		t.Fatalf("initial local identity over SSH = %+v, %v; want empty", live, err)
	}

	if err := r.SafeSetLocalIdentity(git.Identity{Name: "SSH Author", Email: "ssh.author@example.com"}, live, nil); err != nil {
		t.Fatalf("write local identity over SSH: %v", err)
	}
	id, err := r.LocalIdentityStrict()
	if err != nil || id.Name != "SSH Author" || id.Email != "ssh.author@example.com" {
		t.Fatalf("local identity after write over SSH = %+v, %v", id, err)
	}

	// The write landed in the server repository's configuration file.
	content := string(srv.ReadFile(t, dir, ".git/config"))
	if !strings.Contains(content, "SSH Author") || !strings.Contains(content, "ssh.author@example.com") {
		t.Fatalf("the server configuration lacks the written identity:\n%s", content)
	}

	// A commit made on the server carries exactly the written author.
	srv.WriteFile(t, dir, "work.txt", []byte("work\n"))
	if err := r.Stage("work.txt"); err != nil {
		t.Fatalf("Stage work.txt: %v", err)
	}
	if err := r.Commit("ssh authored", false); err != nil {
		t.Fatalf("Commit work.txt: %v", err)
	}
	out := srv.RunGit(t, dir, "log", "-1", "--format=%an%x00%ae")
	name, email, ok := strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "SSH Author" || email != "ssh.author@example.com" {
		t.Fatalf("server commit author = %q <%q>, want SSH Author <ssh.author@example.com>", name, email)
	}

	// Clearing both local keys falls the next commit back to the isolated
	// server global identity.
	if err := r.SafeSetLocalIdentity(git.Identity{}, id, nil); err != nil {
		t.Fatalf("clear local identity over SSH: %v", err)
	}
	srv.WriteFile(t, dir, "fallback.txt", []byte("fallback\n"))
	if err := r.Stage("fallback.txt"); err != nil {
		t.Fatalf("Stage fallback.txt: %v", err)
	}
	if err := r.Commit("ssh fallback", false); err != nil {
		t.Fatalf("Commit fallback.txt: %v", err)
	}
	out = srv.RunGit(t, dir, "log", "-1", "--format=%an%x00%ae")
	name, email, ok = strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "Server Global" || email != "srv.global@example.com" {
		t.Fatalf("server commit author after clearing = %q <%q>, want Server Global <srv.global@example.com>", name, email)
	}
}
