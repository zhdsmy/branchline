package app

// The Repository Settings dialog over a real loopback SSH connection: the
// read and the write run on the server, the placeholders show the server's
// global identity, and a commit the app makes there carries the saved
// author. The loopback sshd shares this machine, so the fixture controls
// the server session's global configuration file through the sshd's own
// authorized_keys environment — never the real user configuration.

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest/sshdwatch"
	"github.com/zhdsmy/branchline/internal/store"
)

// rpsSSHServer is a loopback sshd whose sessions see a throwaway global git
// configuration: authorized_keys names it through the environment option
// sshd honors with PermitUserEnvironment, so every git the server runs reads
// and writes the fixture file instead of the user's real configuration.
type rpsSSHServer struct {
	dir           string
	port          int
	identity      string
	ssh           string
	serverGitConf string
}

// startRepoSettingsSSHD starts the fixture sshd and writes the empty
// server-global configuration file the sessions resolve.
func startRepoSettingsSSHD(t *testing.T) *rpsSSHServer {
	t.Helper()
	if _, err := os.Stat("/usr/sbin/sshd"); err != nil {
		skipOrFailSSHApp(t, "no sshd on this machine")
	}
	dir := t.TempDir()
	for _, k := range []string{"host", "user"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-C", "branchline-test", "-N", "", "-f", filepath.Join(dir, k)).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, out)
		}
	}
	pub, err := os.ReadFile(filepath.Join(dir, "user.pub"))
	if err != nil {
		t.Fatal(err)
	}
	serverGitConf := filepath.Join(dir, "server-gitconfig")
	if err := os.WriteFile(serverGitConf, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// The key's environment option points the session's git at the throwaway
	// configuration; sshd applies it because the configuration permits user
	// environments.
	line := fmt.Sprintf("environment=%s %s", shellQuoteDouble("GIT_CONFIG_GLOBAL="+serverGitConf), strings.TrimSpace(string(pub)))
	if err := os.WriteFile(filepath.Join(dir, "authorized_keys"), []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		skipOrFailSSHApp(t, "cannot listen here: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cfg := fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\nPidFile %s\n"+
		"StrictModes no\nUsePAM no\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nLogLevel ERROR\nPermitUserEnvironment yes\n",
		port, filepath.Join(dir, "host"), filepath.Join(dir, "authorized_keys"), filepath.Join(dir, "pid"))
	if err := os.WriteFile(filepath.Join(dir, "sshd_config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	var log strings.Builder
	proc, err := sshdwatch.Start(dir, filepath.Join(dir, "watchdog.pid"), io.Writer(&log), "/usr/sbin/sshd", "-D", "-e", "-f", filepath.Join(dir, "sshd_config"))
	if err != nil {
		skipOrFailSSHApp(t, "sshd: %v", err)
	}
	t.Cleanup(proc.Stop)

	wrapper := filepath.Join(dir, "ssh")
	script := "#!/bin/sh\nexec /usr/bin/ssh -F /dev/null -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	for i := 0; ; i++ {
		select {
		case <-proc.Exited():
			skipOrFailSSHApp(t, "sshd exited before accepting connections: %s", log.String())
		default:
		}
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err == nil {
			_ = c.Close()
			break
		}
		if i == 50 {
			proc.Stop()
			skipOrFailSSHApp(t, "sshd did not accept connections: %s", log.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &rpsSSHServer{dir: dir, port: port, identity: filepath.Join(dir, "user"), ssh: wrapper, serverGitConf: serverGitConf}
}

// shellQuoteDouble wraps s in double quotes for the authorized_keys
// environment option.
func shellQuoteDouble(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

// skipOrFailSSHApp fails the test when BRANCHLINE_REQUIRE_SSH asks for a
// working SSH setup and skips it otherwise, as the git package's own
// fixtures do.
func skipOrFailSSHApp(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("BRANCHLINE_REQUIRE_SSH") == "1" {
		t.Fatalf("BRANCHLINE_REQUIRE_SSH=1: "+format, args...)
	}
	t.Skipf(format, args...)
}

// storeRepo opens dir of the fixture server as the store entry the app
// opens, wiring the isolated ssh program onto PATH as the loopback helpers
// do. Tests using it must not run parallel.
func (s *rpsSSHServer) storeRepo(t *testing.T, remoteDir string) store.Repo {
	t.Helper()
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	repo, err := store.ParseAddress(fmt.Sprintf("ssh://%s@127.0.0.1:%d%s", u.Username, s.port, remoteDir))
	if err != nil {
		t.Fatalf("parse loopback address: %v", err)
	}
	repo.Name = store.DefaultName(repo.Path)
	repo.Identity = s.identity
	if pathEnv := os.Getenv("PATH"); pathEnv != "" {
		t.Setenv("PATH", s.dir+string(os.PathListSeparator)+pathEnv)
	} else {
		t.Setenv("PATH", s.dir)
	}
	// The ControlMaster socket of the app's connections must not outlive
	// the test.
	ex := &git.SSHExecutor{Host: "127.0.0.1", Port: s.port, User: u.Username, Identity: s.identity, Dir: remoteDir, SSH: s.ssh}
	t.Cleanup(func() {
		closeAppSSHControl(s.ssh, ex.ControlPath(), "127.0.0.1")
	})
	return repo
}

func closeAppSSHControl(program, controlPath, destination string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "-O", "exit", "-o", "ControlPath="+controlPath, destination)
	cmd.WaitDelay = time.Second
	_ = cmd.Run()
}

// initRepo builds the server repository locally — the loopback server is
// this machine — with a fixture commit but no identity of its own.
func (s *rpsSSHServer) initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
			"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "seed.txt")
	run("commit", "-q", "-m", "seed")
	for _, key := range []string{"user.name", "user.email"} {
		cmd := exec.Command("git", "config", "--local", "--get", key)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("fixture repository unexpectedly has a local %s: %q", key, out)
		}
	}
	return dir
}

// writeServerGlobal writes name and email into the server session's global
// configuration file.
func (s *rpsSSHServer) writeServerGlobal(t *testing.T, name, email string) {
	t.Helper()
	content := fmt.Sprintf("[user]\n\tname = %s\n\temail = %s\n", name, email)
	if err := os.WriteFile(s.serverGitConf, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Over a real loopback SSH connection, opening the dialog reads the server
// repository's own keys and shows the server's global identity in the
// placeholders; saving writes the server repository's configuration, and a
// commit the app makes on the server carries exactly the saved author.
func TestRepoSettingsLoopbackSSH(t *testing.T) {
	isolatedPrefsGitConfig(t)
	srv := startRepoSettingsSSHD(t)
	srv.writeServerGlobal(t, "Server Global", "srv.global@example.com")
	remoteDir := srv.initRepo(t)
	repo := srv.storeRepo(t, remoteDir)

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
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
	// The write landed in the server repository's own configuration.
	content, err := os.ReadFile(filepath.Join(remoteDir, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "SSH Repo Author") || !strings.Contains(string(content), "ssh.repo@example.com") {
		t.Fatalf("the server configuration lacks the written identity:\n%s", content)
	}

	// A commit through the app's commit box carries the new author on the
	// server.
	srvWriteFile(t, remoteDir, "authored.txt", "authored\n")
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
	out := runGitInheritEnv(t, remoteDir, "log", "-1", "--format=%an%x00%ae")
	name, email, ok := strings.Cut(strings.TrimSpace(out), "\x00")
	if !ok || name != "SSH Repo Author" || email != "ssh.repo@example.com" {
		t.Fatalf("server commit author = %q <%q>, want SSH Repo Author <ssh.repo@example.com>", name, email)
	}
}

// srvWriteFile writes one file into the server repository. On the loopback
// server a local write is the server's write.
func srvWriteFile(t *testing.T, remoteDir, relPath, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(remoteDir, relPath), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
