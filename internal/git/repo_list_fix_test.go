package git

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// When git init fails after New Repository created the folder, the folder
// the create made itself must not stay behind: once the toolchain works
// again, retrying with the same name succeeds instead of colliding with the
// leftover forever.
func TestRepoListFixInitNewRetryAfterInitFailure(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "git-works")

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git on PATH: %v", err)
	}
	// A git that fails every init until the marker appears, as the broken
	// toolchain of the first try does; everything else hands through so the
	// capability probe answers.
	fake := filepath.Join(root, "fakegit")
	script := "#!/bin/sh\n" +
		"isinit=\"\"\nfor a do [ \"$a\" = init ] && isinit=yes; done\n" +
		"if [ -n \"$isinit\" ] && [ ! -e " + ShellQuote(marker) + " ]; then\n" +
		"  echo 'fatal: init is broken here' >&2\n  exit 128\nfi\n" +
		"exec " + ShellQuote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ex := &LocalExecutor{Dir: parent, Git: fake, NoGlobalConfig: true}
	if _, err := InitNew(ex, "fresh", "main"); err == nil {
		t.Fatal("fixture: the first InitNew did not fail with the broken git")
	} else if !strings.Contains(err.Error(), "init is broken here") {
		t.Fatalf("fixture: first error = %q, want the injected init failure", err)
	}
	if _, err := os.Lstat(filepath.Join(parent, "fresh")); !os.IsNotExist(err) {
		t.Fatalf("the failed create left %q behind: %v — it collides with every retry", filepath.Join(parent, "fresh"), err)
	}

	// The toolchain is fixed; the user clicks Create again, unchanged.
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	top, err := InitNew(ex, "fresh", "main")
	if err != nil {
		t.Fatalf("retrying New Repository after git works again: %v — the folder the first create made blocks every retry", err)
	}
	if got := initBranchIn(t, top); got != "refs/heads/main" {
		t.Fatalf("HEAD of the retried create = %q, want refs/heads/main", got)
	}
}

// The cleanup of a failed create removes only what the create itself made:
// the folder and anything else in it survive when something other than
// git init put them there, and the failure still reports git's own error.
func TestRepoListFixInitNewKeepsForeignContent(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "parent")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git on PATH: %v", err)
	}
	// A git that writes keep.txt into the folder it was asked to initialize
	// before failing, as a broken but busy toolchain does: the content is not
	// the create's own, so both it and the folder must survive. The -C the
	// executor opens the folder with moves the script's working directory,
	// so the files land where real git would work.
	fake := filepath.Join(root, "fakegit")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"-C\" ]; then cd \"$2\" || exit 1; shift 2; fi\n" +
		"isinit=\"\"\nfor a do [ \"$a\" = init ] && isinit=yes; done\n" +
		"if [ -n \"$isinit\" ]; then\n" +
		"  mkdir .git\n  echo keep > keep.txt\n" +
		"  echo 'fatal: init is broken here' >&2\n  exit 128\nfi\n" +
		"exec " + ShellQuote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ex := &LocalExecutor{Dir: parent, Git: fake, NoGlobalConfig: true}
	_, err = InitNew(ex, "fresh", "main")
	if err == nil {
		t.Fatal("fixture: InitNew did not fail with the broken git")
	}
	folder := filepath.Join(parent, "fresh")
	if !strings.Contains(err.Error(), "init is broken here") {
		t.Fatalf("error = %q, want git init's own failure reported", err)
	}
	// The folder stays, and the error says so: the user retrying the create
	// would otherwise read a bare "already exists" without learning why.
	if !strings.Contains(err.Error(), folder) {
		t.Fatalf("error = %q, want the leftover folder %q named", err, folder)
	}
	if !strings.Contains(err.Error(), "is still there") {
		t.Fatalf("error = %q, want the leftover folder explained as still there", err)
	}
	if !strings.Contains(err.Error(), "git init did not write") {
		t.Fatalf("error = %q, want the reason the folder stays", err)
	}
	// The init's own error stays matchable through the appended explanation.
	var ge *Error
	if !errors.As(err, &ge) {
		t.Fatalf("error = %q, want the git init error still matchable", err)
	}

	kept, err := os.ReadFile(filepath.Join(folder, "keep.txt"))
	if err != nil {
		t.Fatalf("keep.txt of the failed create is gone: %v", err)
	}
	if string(kept) != "keep\n" {
		t.Fatalf("keep.txt = %q, want intact", kept)
	}
	// What the init itself made is gone either way: only the .git the
	// failing git wrote is the create's own.
	if _, err := os.Lstat(filepath.Join(folder, ".git")); !os.IsNotExist(err) {
		t.Fatalf("the partial .git of the failed init survived: %v", err)
	}
}

// Over a real loopback sshd the failed create cleans up on the server the
// same way: a git init that fails there — here through a repository-sharing
// value the server's git refuses — leaves no folder behind, and the retry
// with the toolchain fixed succeeds.
func TestRepoListFixInitNewSSHRetryAfterInitFailure(t *testing.T) {
	srv := startSSHD(t)
	parent := filepath.Join(t.TempDir(), "server parent")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	ex := srv.executor(t, parent)
	ex.NoGlobalConfig = true
	// The server's git reads every -c the executor carries; a sharing value
	// it cannot parse fails git init itself, while git version still answers
	// the capability probe. Clearing the list is the fixed toolchain.
	ex.Config = []string{"-c", "core.sharedRepository=bogus"}

	_, err := InitNew(ex, "fresh", "main")
	if err == nil {
		t.Fatal("fixture: InitNew did not fail with the sabotaged configuration")
	} else if !strings.Contains(err.Error(), "core.sharedrepository") {
		t.Fatalf("fixture: first error = %q, want the injected init failure", err)
	}
	if _, err := os.Lstat(filepath.Join(parent, "fresh")); !os.IsNotExist(err) {
		t.Fatalf("the failed create left %q behind on the server: %v", filepath.Join(parent, "fresh"), err)
	}

	ex.Config = nil
	top, err := InitNew(ex, "fresh", "main")
	if err != nil {
		t.Fatalf("retrying after the configuration is fixed: %v", err)
	}
	if got := initBranchIn(t, top); got != "refs/heads/main" {
		t.Fatalf("HEAD of the retried create = %q, want refs/heads/main", got)
	}
}

// On the server the folder stays for the same reason: when something other
// than git init wrote into it — here a file planted just before the init
// runs — the failed create leaves the folder and the file, and the error
// says where the folder stayed and why.
func TestRepoListFixInitNewSSHKeepsForeignContent(t *testing.T) {
	srv := startSSHD(t)
	parent := filepath.Join(t.TempDir(), "server parent")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	// A wrapper around the loopback ssh: when the remote command is the git
	// init, it plants keep.txt into the folder first — on the server, which
	// is this machine — as the foreign content a busy broken toolchain
	// leaves. Everything else hands through unchanged.
	wrapper := filepath.Join(t.TempDir(), "planting-ssh")
	script := "#!/bin/sh\n" +
		"for last do :; done\n" +
		"case \" $last \" in *\" init \"*) echo keep > " + ShellQuote(filepath.Join(parent, "fresh", "keep.txt")) + " ;; esac\n" +
		"exec " + ShellQuote(srv.ssh) + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ex := srv.executor(t, parent)
	ex.SSH = wrapper
	ex.NoGlobalConfig = true
	// The server's git reads every -c the executor carries; a sharing value
	// it cannot parse fails git init itself, after keep.txt was planted.
	ex.Config = []string{"-c", "core.sharedRepository=bogus"}

	_, err := InitNew(ex, "fresh", "main")
	if err == nil {
		t.Fatal("fixture: InitNew did not fail with the sabotaged configuration")
	}
	serverFolder := parent + "/fresh"
	if !strings.Contains(err.Error(), "core.sharedrepository") {
		t.Fatalf("error = %q, want the injected init failure", err)
	}
	if !strings.Contains(err.Error(), serverFolder) {
		t.Fatalf("error = %q, want the leftover folder %q named as the server spells it", err, serverFolder)
	}
	if !strings.Contains(err.Error(), "is still there") {
		t.Fatalf("error = %q, want the leftover folder explained as still there", err)
	}

	kept, err := os.ReadFile(filepath.Join(parent, "fresh", "keep.txt"))
	if err != nil {
		t.Fatalf("keep.txt of the failed create is gone: %v", err)
	}
	if string(kept) != "keep\n" {
		t.Fatalf("keep.txt = %q, want intact", kept)
	}
	if _, err := os.Lstat(filepath.Join(parent, "fresh", ".git")); !os.IsNotExist(err) {
		t.Fatalf("the partial .git of the failed init survived: %v", err)
	}
}

// Clearing a user.name that the global configuration holds twice must
// remove every value: a clear reported as success that leaves the key set
// keeps authoring commits under the name the user just erased.
func TestRepoListFixClearMultiValuedGlobalIdentity(t *testing.T) {
	isolatedGlobalConfig(t)
	r := New(&LocalExecutor{Dir: t.TempDir()})

	// The configuration carries two user.name values, as one written by hand
	// or by two git versions does.
	for _, name := range []string{"First Name", "Second Name"} {
		cmd := exec.Command("git", "config", "--global", "--add", "user.name", name)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("seed multi-valued user.name: %v\n%s", err, out)
		}
	}
	live, err := r.GlobalIdentity()
	if err != nil {
		t.Fatalf("read identity: %v", err)
	}

	// Clearing the name must either remove it or fail loudly; reporting
	// success while every value survives is the bug.
	err = r.SafeSetGlobalIdentity(Identity{Email: live.Email}, live, nil)
	if err != nil {
		t.Fatalf("clearing the multi-valued name must not fail: %v", err)
	}
	cmd := exec.Command("git", "config", "--global", "--get-all", "user.name")
	out, gerr := cmd.CombinedOutput()
	if gerr == nil {
		t.Fatalf("user.name still set after a reportedly successful clear: %q", out)
	}

	// Clearing a key that was never set stays a success, as before.
	if err := r.SafeSetGlobalIdentity(Identity{Email: live.Email}, Identity{Email: live.Email}, nil); err != nil {
		t.Fatalf("clearing an absent user.name must stay a success: %v", err)
	}
}

// Clearing the repository's own identity removes every value of a
// multi-valued key, so the global identity shows again, and clearing a key
// that was never set stays a success.
func TestRepoListFixClearMultiValuedLocalIdentity(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	r := New(&LocalExecutor{Dir: dir})

	for _, name := range []string{"First Name", "Second Name"} {
		gitRun(t, dir, "config", "--local", "--add", "user.name", name)
	}
	if err := r.SetLocalUser("", "ada@example.com"); err != nil {
		t.Fatalf("clearing the multi-valued local user.name must not fail: %v", err)
	}
	cmd := exec.Command("git", "-C", dir, "config", "--local", "--get-all", "user.name")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("local user.name still set after a reportedly successful clear: %q", out)
	}
	// The email write of the same call is untouched: it survives as set.
	cmd = exec.Command("git", "-C", dir, "config", "--local", "--get", "user.email")
	out, err = cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ada@example.com" {
		t.Fatalf("local user.email after clearing the name = %q err %v, want ada@example.com", out, err)
	}

	// Clearing both keys when neither is set stays a success, as before.
	if err := r.SetLocalUser("", ""); err != nil {
		t.Fatalf("clearing absent keys must stay a success: %v", err)
	}
}
