package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Over a real loopback sshd, the repository identity reads and writes on the
// server: the strict read answers the server repository's own keys, the safe
// write lands in the server's configuration file, and a commit made through
// the server carries exactly the written author. The server is this same
// machine, so the oracle reads the repository's files directly.
func TestLocalIdentitySafeLoopbackSSH(t *testing.T) {
	isolatedGlobalConfig(t)
	srv := startSSHD(t)

	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
			"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("seed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "seed.txt")
	git("commit", "-q", "-m", "seed")
	// The fixture commits carry environment identities; the repository
	// itself sets no user.name or user.email of its own.
	for _, key := range []string{"user.name", "user.email"} {
		cmd := exec.Command("git", "config", "--local", "--get", key)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("fixture repository unexpectedly has a local %s: %q", key, out)
		}
	}

	r := New(srv.executor(t, dir))

	// The strict read runs on the server: the empty identity answers before
	// any write.
	live, err := r.LocalIdentityStrict()
	if err != nil || live != (Identity{}) {
		t.Fatalf("initial local identity over SSH = %+v, %v; want empty", live, err)
	}

	if err := r.SafeSetLocalIdentity(Identity{Name: "SSH Author", Email: "ssh.author@example.com"}, live, nil); err != nil {
		t.Fatalf("write local identity over SSH: %v", err)
	}
	id, err := r.LocalIdentityStrict()
	if err != nil || id.Name != "SSH Author" || id.Email != "ssh.author@example.com" {
		t.Fatalf("local identity after write over SSH = %+v, %v", id, err)
	}

	// The write landed in the server repository's configuration file.
	content, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "SSH Author") || !strings.Contains(string(content), "ssh.author@example.com") {
		t.Fatalf("the server configuration lacks the written identity:\n%s", content)
	}

	// A commit made on the server carries exactly the written author.
	if err := os.WriteFile(filepath.Join(dir, "work.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	must(t, r.Stage("work.txt"))
	must(t, r.Commit("ssh authored", false))
	out, err := r.Output("log", "-1", "--format=%an%x00%ae")
	must(t, err)
	name, email, ok := strings.Cut(strings.TrimSpace(string(out)), "\x00")
	if !ok || name != "SSH Author" || email != "ssh.author@example.com" {
		t.Fatalf("server commit author = %q <%q>, want SSH Author <ssh.author@example.com>", name, email)
	}
}
