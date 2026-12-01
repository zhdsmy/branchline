package git_test

// Tests of the commit template processing and the GPG signing choices of
// CommitWith. Every test uses a fake gpg program written by the test
// itself: nothing here touches a real gpg, a keyring or a keychain. The
// fake is a POSIX sh script so the same text runs on this machine, on the
// loopback server and on a configured Linux host.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
)

// commitSignKeyID is the long key ID of the usable key the fake gpg lists;
// commitSignExpiredKeyID is the expired one.
const (
	commitSignKeyID        = "AB12CD34EF567890"
	commitSignExpiredKeyID = "9999888877776666"
)

// commitSignFakeGPGScript is the text of the fake gpg: it records every
// invocation's arguments in logFile, one line each, answers the key listing
// with two fixed keys — one usable, one expired — and signs with a fixed
// armored block while reporting SIG_CREATED on stderr, as gpg --status-fd
// does. A failFile that exists turns every signing invocation into a
// failure. The paths are baked in quoted, so the script needs no
// environment of its own.
func commitSignFakeGPGScript(logFile, failFile string) string {
	return `#!/bin/sh
printf 'invocation: %s\n' "$*" >> ` + git.ShellQuote(logFile) + `
if [ -e ` + git.ShellQuote(failFile) + ` ]; then
  cat >/dev/null 2>&1 || :
  printf '%s\n' 'fake gpg: forced failure' >&2
  exit 2
fi
case " $* " in
  *--list-secret-keys*)
    cat <<'KEYS'
sec:u:255:22:AB12CD34EF567890:1700000000:::u:::scESC:::+:::ed25519:::0:
fpr:::::::::0123456789ABCDEF0123AB12CD34EF567890:
uid:u::::1700000000::HASH::Ada Lovelace <ada@example.com>::::::::::0:
sec:e:255:22:9999888877776666:1500000000:1600000000::u:::sc:::+:::ed25519:::0:
uid:e::::1500000000::HASH2::Old Key \x3a expired::::::::::0:
KEYS
    ;;
  *)
    cat >/dev/null 2>&1 || :
    printf '%s\n' '-----BEGIN PGP SIGNATURE-----' '' 'fake-test-signature' '-----END PGP SIGNATURE-----'
    printf '\n[GNUPG:] SIG_CREATED D 1 8 00 1700000000 0123456789ABCDEF0123AB12CD34EF567890\n' >&2
    ;;
esac
exit 0
`
}

// commitSignWriteLocalFakeGPG writes the fake gpg into a fresh local
// directory and returns its path and the paths of its invocation log and
// failure marker.
func commitSignWriteLocalFakeGPG(t *testing.T) (program, logFile, failFile string) {
	t.Helper()
	dir := t.TempDir()
	program = filepath.Join(dir, "fake gpg")
	logFile = filepath.Join(dir, "gpg.log")
	failFile = filepath.Join(dir, "gpg.fail")
	if err := os.WriteFile(program, []byte(commitSignFakeGPGScript(logFile, failFile)), 0o755); err != nil {
		t.Fatalf("write fake gpg: %v", err)
	}
	return program, logFile, failFile
}

// commitSignReadLog reads the fake gpg's invocation log, empty when no
// invocation was recorded yet.
func commitSignReadLog(t *testing.T, logFile string) string {
	t.Helper()
	out, err := os.ReadFile(logFile)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read fake gpg log: %v", err)
	}
	return string(out)
}

// commitSignStageFile writes relPath inside dir and stages it with the
// machine's git, so the next CommitWith has something to commit.
func commitSignStageFile(t *testing.T, dir, relPath, content string) {
	t.Helper()
	writeFileLocal(t, dir, relPath, content)
	localGit(t, dir, "add", "--", relPath)
}

// commitSignHEADCommit returns the raw commit object of HEAD, whose gpgsig
// header is the proof of a signature.
func commitSignHEADCommit(t *testing.T, dir string) string {
	t.Helper()
	return localGit(t, dir, "cat-file", "commit", "HEAD")
}

// A template's comment lines and trailing blank lines go out of the text
// the editor would start with, on a local repository.
func TestCommitSignTemplateStripsComments(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-template-strip")
	r := localRepo(dir)
	template := filepath.Join(t.TempDir(), "template.txt")
	content := "# a comment line\nSubject line\n\nbody line\n# another comment\n\n\n"
	if err := os.WriteFile(template, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	localGit(t, dir, "config", "commit.template", template)

	text, err := r.CommitTemplateText()
	if err != nil {
		t.Fatalf("CommitTemplateText: %v", err)
	}
	if want := "Subject line\n\nbody line"; text != want {
		t.Fatalf("processed template = %q, want %q", text, want)
	}
	// Lines whose comment character is not the first character stay.
	if err := os.WriteFile(template, []byte("  # indented is content\nreal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err = r.CommitTemplateText()
	if err != nil {
		t.Fatalf("CommitTemplateText: %v", err)
	}
	if want := "  # indented is content\nreal"; text != want {
		t.Fatalf("processed template = %q, want %q", text, want)
	}
}

// core.commentChar picks the comment character; auto and values that are
// not a single character fall back to '#'.
func TestCommitSignTemplateCommentChar(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-template-char")
	r := localRepo(dir)
	template := filepath.Join(t.TempDir(), "template.txt")
	if err := os.WriteFile(template, []byte("; semicolon comment\n# hash line\ncontent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localGit(t, dir, "config", "commit.template", template)
	localGit(t, dir, "config", "core.commentChar", ";")

	text, err := r.CommitTemplateText()
	if err != nil {
		t.Fatalf("CommitTemplateText: %v", err)
	}
	if want := "# hash line\ncontent"; text != want {
		t.Fatalf("with ';' comment char = %q, want %q: the hash line is content then", text, want)
	}

	localGit(t, dir, "config", "core.commentChar", "auto")
	text, err = r.CommitTemplateText()
	if err != nil {
		t.Fatalf("CommitTemplateText: %v", err)
	}
	// auto means '#': the hash line goes, the semicolon line stays.
	if want := "; semicolon comment\ncontent"; text != want {
		t.Fatalf("with auto comment char = %q, want %q", text, want)
	}

	localGit(t, dir, "config", "core.commentChar", ";;")
	text, err = r.CommitTemplateText()
	if err != nil {
		t.Fatalf("CommitTemplateText: %v", err)
	}
	if want := "; semicolon comment\ncontent"; text != want {
		t.Fatalf("with a two-character comment char = %q, want %q", text, want)
	}
}

// A template that only carries comments and blank lines seeds nothing.
func TestCommitSignTemplateEmptyAfterStrip(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-template-empty")
	r := localRepo(dir)
	template := filepath.Join(t.TempDir(), "template.txt")
	if err := os.WriteFile(template, []byte("# only comments\n# nothing else\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localGit(t, dir, "config", "commit.template", template)

	text, err := r.CommitTemplateText()
	if err != nil {
		t.Fatalf("CommitTemplateText: %v", err)
	}
	if text != "" {
		t.Fatalf("processed template = %q, want empty", text)
	}
}

// A template that is set but cannot be read is an error, not an empty text.
func TestCommitSignTemplateMissingFile(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-template-missing")
	r := localRepo(dir)
	localGit(t, dir, "config", "commit.template", filepath.Join(t.TempDir(), "does not exist.txt"))

	text, err := r.CommitTemplateText()
	if err == nil {
		t.Fatalf("missing template file read as %q without an error", text)
	}
	// Without a template configured there is nothing and no error.
	localGit(t, dir, "config", "--unset", "commit.template")
	text, err = r.CommitTemplateText()
	if err != nil || text != "" {
		t.Fatalf("unset template = %q, %v; want empty without error", text, err)
	}
}

// A configuration git cannot answer at all — here a corrupt one — is no
// template error: there is no telling whether a template is set, so the
// answer is the unset one, silently.
func TestCommitSignTemplateBrokenConfigSilent(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-template-brokencfg")
	r := localRepo(dir)
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte("[broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := r.CommitTemplateText()
	if err != nil {
		t.Fatalf("a broken configuration surfaced as a template error: %v", err)
	}
	if text != "" {
		t.Fatalf("a broken configuration produced template text %q", text)
	}
}

// The same strip runs over a loopback SSH connection: the template file is
// the server's, and the processing answers the same text.
func TestCommitSignTemplateLoopbackSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "csign-template")
	r := srv.Repo(t, dir)
	srv.WriteFile(t, dir, "template.txt", []byte("# server comment\nserver subject\n\n# more\n\n"))
	srv.RunGit(t, dir, "config", "commit.template", "template.txt")

	text, err := r.CommitTemplateText()
	if err != nil {
		t.Fatalf("SSH CommitTemplateText: %v", err)
	}
	if want := "server subject"; text != want {
		t.Fatalf("SSH processed template = %q, want %q", text, want)
	}
}

// commitSignCommit commits the staged changes of dir through the product's
// CommitWith and returns nothing; the oracle assertions follow in the test.
func commitSignCommit(t *testing.T, r *git.Repo, message string, o git.CommitOptions) {
	t.Helper()
	if err := r.CommitWith(message, false, o); err != nil {
		t.Fatalf("CommitWith: %v", err)
	}
}

// The three signing modes: the zero value follows git's configuration,
// CommitSignYes signs with the chosen key, and CommitSignNo wins over a
// commit.gpgsign=true configuration without ever invoking gpg.
func TestCommitSignModes(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-modes")
	r := localRepo(dir)
	program, logFile, _ := commitSignWriteLocalFakeGPG(t)
	localGit(t, dir, "config", "gpg.program", program)

	// The zero value with commit.gpgsign=false signs nothing.
	commitSignStageFile(t, dir, "one.txt", "one\n")
	commitSignCommit(t, r, "unsigned by default", git.CommitOptions{})
	if strings.Contains(commitSignHEADCommit(t, dir), "gpgsig") {
		t.Fatal("the zero value signed a commit although commit.gpgsign is false")
	}

	// Signing with the chosen key: the commit carries gpgsig, and the fake
	// gpg recorded the key's ID in its invocation.
	commitSignStageFile(t, dir, "two.txt", "two\n")
	commitSignCommit(t, r, "signed with the chosen key", git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID})
	if !strings.Contains(commitSignHEADCommit(t, dir), "gpgsig") {
		t.Fatal("CommitSignYes with a key produced no gpgsig header")
	}
	log := commitSignReadLog(t, logFile)
	if !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("the fake gpg's invocations %q never name the chosen key %s", log, commitSignKeyID)
	}

	// Signing without a key signs with gpg's default: gpgsig again.
	commitSignStageFile(t, dir, "three.txt", "three\n")
	commitSignCommit(t, r, "signed with the default key", git.CommitOptions{Sign: git.CommitSignYes})
	if !strings.Contains(commitSignHEADCommit(t, dir), "gpgsig") {
		t.Fatal("CommitSignYes without a key produced no gpgsig header")
	}

	// commit.gpgsign=true, but CommitSignNo: no signature, and gpg never
	// runs for this commit at all.
	localGit(t, dir, "config", "commit.gpgsign", "true")
	if err := os.Truncate(logFile, 0); err != nil {
		t.Fatal(err)
	}
	commitSignStageFile(t, dir, "four.txt", "four\n")
	commitSignCommit(t, r, "unsigned over a signing configuration", git.CommitOptions{Sign: git.CommitSignNo})
	if strings.Contains(commitSignHEADCommit(t, dir), "gpgsig") {
		t.Fatal("CommitSignNo signed although --no-gpg-sign was asked")
	}
	if log := commitSignReadLog(t, logFile); log != "" {
		t.Fatalf("gpg ran for a --no-gpg-sign commit: %q", log)
	}

	// The zero value now follows the configuration and signs.
	commitSignStageFile(t, dir, "five.txt", "five\n")
	commitSignCommit(t, r, "signed by the configuration", git.CommitOptions{})
	if !strings.Contains(commitSignHEADCommit(t, dir), "gpgsig") {
		t.Fatal("the zero value ignored commit.gpgsign=true")
	}

	// The legacy behavior stands: a key without a Sign choice still signs
	// with it.
	commitSignStageFile(t, dir, "six.txt", "six\n")
	commitSignCommit(t, r, "signed by the key alone", git.CommitOptions{GPGKey: commitSignKeyID})
	if !strings.Contains(commitSignHEADCommit(t, dir), "gpgsig") {
		t.Fatal("a GPGKey without a Sign choice produced no gpgsig header")
	}
}

// A gpg that fails aborts the commit: CommitWith returns the error and no
// commit is created.
func TestCommitSignGPGFailureAbortsCommit(t *testing.T) {
	dir, head := initCommittedLocal(t, "csign-failure")
	r := localRepo(dir)
	program, _, failFile := commitSignWriteLocalFakeGPG(t)
	localGit(t, dir, "config", "gpg.program", program)
	if err := os.WriteFile(failFile, []byte("fail\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	commitSignStageFile(t, dir, "seven.txt", "seven\n")
	err := r.CommitWith("doomed signature", false, git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID})
	if err == nil {
		t.Fatal("a failing gpg produced no error")
	}
	if got := strings.TrimSpace(localGit(t, dir, "rev-parse", "HEAD")); got != head {
		t.Fatalf("HEAD moved to %s although the signature failed, want %s", got, head)
	}
}

// Over loopback SSH the same fake gpg signs a commit on the server, and the
// recorded invocation names the chosen key.
func TestCommitSignLoopbackSSH(t *testing.T) {
	srv := sshtest.StartLoopback(t)
	dir := srv.InitRepo(t, "csign")
	r := srv.Repo(t, dir)
	bin := srv.TempDir(t, "csign-bin")
	program := bin + "/fake gpg"
	logFile := bin + "/gpg.log"
	srv.WriteFile(t, bin, "fake gpg", []byte(commitSignFakeGPGScript(logFile, bin+"/gpg.fail")))
	srv.RunShell(t, "chmod 755 "+git.ShellQuote(program))
	srv.RunGit(t, dir, "config", "gpg.program", program)

	srv.WriteFile(t, dir, "ssh-one.txt", []byte("ssh one\n"))
	srv.RunGit(t, dir, "add", "--", "ssh-one.txt")
	if err := r.CommitWith("ssh signed", false, git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID}); err != nil {
		t.Fatalf("SSH CommitWith: %v", err)
	}
	if raw := srv.RunGit(t, dir, "cat-file", "commit", "HEAD"); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("the SSH commit carries no gpgsig header:\n%s", raw)
	}
	log := string(srv.ReadFile(t, bin, "gpg.log"))
	if !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("the server's fake gpg invocations %q never name the chosen key", log)
	}
}

// CommitTemplateText rejects directories, FIFOs, devices and oversized files
// without blocking or truncating, while allowing regular files and symlinks
// to regular files up to 64 KiB and treating shell metacharacters literally.
func TestCommitSignTemplateRejectsNonRegularAndOversized(t *testing.T) {
	dir, _ := initCommittedLocal(t, "csign-template-limits")
	r := localRepo(dir)
	tmp := t.TempDir()

	// Helper runs CommitTemplateText under a bounded context so a hang on a
	// FIFO or /dev/zero surfaces as a context timeout rather than stalling.
	readBounded := func(target string) (string, error) {
		t.Helper()
		localGit(t, dir, "config", "commit.template", target)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		text, err := r.WithContext(ctx).CommitTemplateText()
		if ctx.Err() != nil {
			t.Fatalf("CommitTemplateText(%q) timed out instead of failing fast: %v", target, err)
		}
		return text, err
	}

	// Directory is rejected without prefill.
	subDir := filepath.Join(tmp, "template-dir")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(subDir); err == nil || text != "" {
		t.Fatalf("directory template = (%q, %v), want error and empty text", text, err)
	}

	// FIFO with no writer fails immediately instead of blocking.
	fifo := filepath.Join(tmp, "template.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(fifo); err == nil || text != "" {
		t.Fatalf("FIFO template = (%q, %v), want error and empty text", text, err)
	}

	// Symlink to FIFO is also rejected without opening the FIFO.
	fifoLink := filepath.Join(tmp, "link-to-fifo")
	if err := os.Symlink(fifo, fifoLink); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(fifoLink); err == nil || text != "" {
		t.Fatalf("symlink-to-FIFO template = (%q, %v), want error and empty text", text, err)
	}

	// Character device (/dev/zero) fails immediately instead of exhausting memory.
	if text, err := readBounded("/dev/zero"); err == nil || text != "" {
		t.Fatalf("/dev/zero template = (%q, %v), want error and empty text", text, err)
	}

	// Regular file at exactly 64 KiB succeeds.
	exactPath := filepath.Join(tmp, "exact-64k.txt")
	exactBytes := strings.Repeat("a", 64<<10)
	if err := os.WriteFile(exactPath, []byte(exactBytes), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(exactPath); err != nil || len(text) != 64<<10 {
		t.Fatalf("exact 64 KiB template = (len=%d, %v), want len=%d and nil err", len(text), err, 64<<10)
	}

	// Regular file 1 byte past 64 KiB fails without truncating.
	overPath := filepath.Join(tmp, "over-64k.txt")
	if err := os.WriteFile(overPath, []byte(strings.Repeat("b", (64<<10)+1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(overPath); err == nil || text != "" {
		t.Fatalf("oversized template (64 KiB + 1) = (len=%d, %v), want error and empty text", len(text), err)
	}

	// Symlink to a regular file is accepted.
	regTarget := filepath.Join(tmp, "real-template.txt")
	if err := os.WriteFile(regTarget, []byte("# comment\nlinked subject\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	regLink := filepath.Join(tmp, "link-to-regular.txt")
	if err := os.Symlink(regTarget, regLink); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(regLink); err != nil || text != "linked subject" {
		t.Fatalf("symlink-to-regular template = (%q, %v), want linked subject", text, err)
	}

	// Shell metacharacters in the template path are never evaluated.
	markerName := "should-not-exist"
	marker := filepath.Join(dir, markerName)
	weird := filepath.Join(tmp, `$(touch `+markerName+`) 'quote'.txt`)
	if err := os.WriteFile(weird, []byte("literal path\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := readBounded(weird); err != nil || text != "literal path" {
		t.Fatalf("metacharacter template path = (%q, %v), want literal path", text, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("shell metacharacter in commit.template executed: %s exists", marker)
	}

	// Over loopback SSH the same command rejects a directory, a FIFO and an
	// oversized file on the server.
	srv := sshtest.StartLoopback(t)
	sdir := srv.InitRepo(t, "csign-template-limits-ssh")
	sr := srv.Repo(t, sdir)
	srv.RunShell(t, "mkdir -p "+git.ShellQuote(sdir+"/tdir")+" && mkfifo "+git.ShellQuote(sdir+"/tfifo"))
	srv.WriteFile(t, sdir, "big.txt", []byte(strings.Repeat("x", (64<<10)+1024)))
	for _, tc := range []struct {
		name string
		path string
	}{
		{"dir", "tdir"},
		{"fifo", "tfifo"},
		{"oversized", "big.txt"},
	} {
		srv.RunGit(t, sdir, "config", "commit.template", tc.path)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		text, err := sr.WithContext(ctx).CommitTemplateText()
		ctxErr := ctx.Err()
		cancel()
		if ctxErr != nil {
			t.Fatalf("SSH CommitTemplateText(%s) timed out: %v", tc.name, err)
		}
		if err == nil || text != "" {
			t.Fatalf("SSH CommitTemplateText(%s) = (len=%d, %v), want error and empty text", tc.name, len(text), err)
		}
	}
}

// CommitTemplateText, CommitGPGSign and CommitWith behave properly across
// repository boundaries: unborn HEAD, detached HEAD, paths with spaces and
// non-ASCII characters, and an in-progress merge conflict.
func TestCommitSignBoundaries(t *testing.T) {
	// 1. Empty repository with an unborn HEAD, plus paths with spaces and
	// non-ASCII characters.
	dir := initEmptyLocal(t, "模板 仓库 café")
	r := localRepo(dir)
	program, logFile, _ := commitSignWriteLocalFakeGPG(t)
	localGit(t, dir, "config", "gpg.program", program)
	localGit(t, dir, "config", "commit.gpgsign", "true")

	tplDir := filepath.Join(t.TempDir(), "提交 模板 café")
	if err := os.MkdirAll(tplDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tplPath := filepath.Join(tplDir, "模板 文件.txt")
	if err := os.WriteFile(tplPath, []byte("# 注释\n初始提交 café\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localGit(t, dir, "config", "commit.template", tplPath)

	if text, err := r.CommitTemplateText(); err != nil || text != "初始提交 café" {
		t.Fatalf("unborn non-ASCII template = (%q, %v), want 初始提交 café", text, err)
	}
	if !r.CommitGPGSign() {
		t.Fatal("unborn CommitGPGSign = false, want true")
	}

	commitSignStageFile(t, dir, "文件 空格 café.txt", "first\n")
	commitSignCommit(t, r, "first signed on unborn HEAD", git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID})
	if raw := commitSignHEADCommit(t, dir); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("first commit on unborn HEAD has no gpgsig:\n%s", raw)
	}
	if log := commitSignReadLog(t, logFile); !strings.Contains(log, commitSignKeyID) {
		t.Fatalf("fake gpg log %q missing key %s", log, commitSignKeyID)
	}

	// 2. Detached HEAD: CommitTemplateText, CommitGPGSign, CommitSignNo and
	// signed amend all work.
	headSHA := strings.TrimSpace(localGit(t, dir, "rev-parse", "HEAD"))
	localGit(t, dir, "checkout", "--detach", headSHA)
	if text, err := r.CommitTemplateText(); err != nil || text != "初始提交 café" {
		t.Fatalf("detached HEAD template = (%q, %v), want 初始提交 café", text, err)
	}
	if !r.CommitGPGSign() {
		t.Fatal("detached HEAD CommitGPGSign = false, want true")
	}
	commitSignStageFile(t, dir, "detached.txt", "detached\n")
	commitSignCommit(t, r, "unsigned on detached HEAD", git.CommitOptions{Sign: git.CommitSignNo})
	if raw := commitSignHEADCommit(t, dir); strings.Contains(raw, "gpgsig") {
		t.Fatalf("detached HEAD CommitSignNo produced gpgsig:\n%s", raw)
	}
	if err := r.CommitWith("signed amend on detached HEAD", true, git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID}); err != nil {
		t.Fatalf("signed amend on detached HEAD: %v", err)
	}
	if raw := commitSignHEADCommit(t, dir); !strings.Contains(raw, "gpgsig") {
		t.Fatalf("signed amend on detached HEAD has no gpgsig:\n%s", raw)
	}

	// 3. Conflict in progress: template and gpgsign reads still succeed, and
	// CommitWith refuses to commit unresolved conflicts.
	localGit(t, dir, "checkout", "-B", "base-branch")
	commitSignStageFile(t, dir, "shared.txt", "base\n")
	commitSignCommit(t, r, "base shared", git.CommitOptions{Sign: git.CommitSignNo})
	localGit(t, dir, "checkout", "-b", "side-branch")
	commitSignStageFile(t, dir, "shared.txt", "side\n")
	commitSignCommit(t, r, "side change", git.CommitOptions{Sign: git.CommitSignNo})
	localGit(t, dir, "checkout", "base-branch")
	commitSignStageFile(t, dir, "shared.txt", "main\n")
	commitSignCommit(t, r, "main change", git.CommitOptions{Sign: git.CommitSignNo})
	preConflictHead := strings.TrimSpace(localGit(t, dir, "rev-parse", "HEAD"))
	if err := r.Merge("side-branch", false); err == nil {
		t.Fatal("expected merge conflict")
	}
	if text, err := r.CommitTemplateText(); err != nil || text != "初始提交 café" {
		t.Fatalf("during conflict template = (%q, %v), want 初始提交 café", text, err)
	}
	if !r.CommitGPGSign() {
		t.Fatal("during conflict CommitGPGSign = false, want true")
	}
	if err := r.CommitWith("cannot commit conflict", false, git.CommitOptions{Sign: git.CommitSignYes, GPGKey: commitSignKeyID}); err == nil {
		t.Fatal("CommitWith succeeded with unresolved conflicts")
	}
	if got := strings.TrimSpace(localGit(t, dir, "rev-parse", "HEAD")); got != preConflictHead {
		t.Fatalf("HEAD moved during unresolved conflict commit: %s != %s", got, preConflictHead)
	}
}
