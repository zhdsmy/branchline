package app

// The large-file commit warning over loopback SSH: the scan, the version
// probes and the track all run on the server — proven by the server's own
// git-lfs stand-in answering and the repository on the server ending with
// the tracked attributes, the renormalized pointers and no commit.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// A staged payload over the threshold on the server opens the dialog
// exactly as on this Mac; Track with Git LFS runs the server's git-lfs —
// the stand-in the server's PATH alone carries — writing .gitattributes on
// the server, replacing the staged blob with the filter's pointer text,
// and committing nothing.
func TestLargeFileLoopbackSSH(t *testing.T) {
	lowerLargeFileThreshold(t)

	serverBin := t.TempDir()
	log := filepath.Join(t.TempDir(), "lfs-server-invocations.log")
	serverGlobal := filepath.Join(t.TempDir(), "server-gitconfig")
	if err := os.WriteFile(filepath.Join(serverBin, "git-lfs"), []byte(fakeGitLFSWarnScript), 0o755); err != nil {
		t.Fatal(err)
	}

	srv := sshtest.StartLoopback(t,
		sshtest.WithServerEnv("PATH", serverBin+":/usr/bin:/bin"),
		sshtest.WithServerEnv("GIT_CONFIG_NOSYSTEM", "1"),
		sshtest.WithServerEnv("GIT_CONFIG_GLOBAL", serverGlobal),
		sshtest.WithServerEnv("LFS_FAKE_LOG", log),
	)
	remoteDir := srv.InitRepo(t, "repo")
	srv.RunGit(t, remoteDir, "config", "filter.lfs.clean", "git-lfs clean -- %f")
	repo, err := store.ParseAddress(srv.Address(remoteDir))
	if err != nil {
		t.Fatalf("parse loopback address: %v", err)
	}
	repo.Name = store.DefaultName(repo.Path)
	repo.Identity = srv.Identity
	if binDir := srv.BinDir(); binDir != "" {
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}

	// Stage a payload over the lowered threshold on the server before opening
	// the repository so the test pays one initial SSH snapshot load.
	big := strings.Repeat("0123456789abcdef\n", 300)
	srv.WriteFile(t, remoteDir, "big.bin", []byte(big))
	srv.RunGit(t, remoteDir, "add", "--", "big.bin")

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	typeCommitMessage(t, h, "add the big file on the server")
	mustClick(t, h, "Commit")
	h.drain()

	if !largeFilesStateOf(h).open {
		t.Fatalf("the dialog did not open on the server repository; texts=%q", h.ui.Texts())
	}
	if subject := strings.TrimSpace(srv.RunGit(t, remoteDir, "log", "-1", "--format=%s")); subject != "initial commit" {
		t.Fatalf("the server's HEAD moved to %q: the warning committed", subject)
	}
	st := largeFilesStateOf(h)
	if len(st.files) != 1 || st.files[0].Path != "big.bin" {
		t.Fatalf("the dialog's files = %+v, want big.bin alone", st.files)
	}
	if !st.canTrack {
		t.Errorf("the server's stand-in git-lfs did not read as trackable; texts=%q", h.ui.Texts())
	}

	clickWarnButton(t, h, "Track with Git LFS")
	h.drain()

	if warnInvocationCount(t, log, "track") != 1 {
		t.Fatalf("the server ran git-lfs track %d times, want 1", warnInvocationCount(t, log, "track"))
	}
	attributes := string(srv.ReadFile(t, remoteDir, ".gitattributes"))
	if !strings.Contains(attributes, "big.bin filter=lfs") {
		t.Errorf("the server's .gitattributes = %q, want the tracked line", attributes)
	}
	staged := srv.RunGit(t, remoteDir, "diff", "--cached", "--name-only")
	if !strings.Contains(staged, ".gitattributes") {
		t.Errorf(".gitattributes is not staged on the server: %q", staged)
	}
	blob := strings.TrimSpace(srv.RunGit(t, remoteDir, "show", ":big.bin"))
	if !strings.HasPrefix(blob, "version https://git-lfs.github.com/spec/v1") {
		t.Errorf("the server's staged blob = %q, want the filter's pointer text", blob)
	}
	if subject := strings.TrimSpace(srv.RunGit(t, remoteDir, "log", "-1", "--format=%s")); subject != "initial commit" {
		t.Errorf("the track committed on the server: HEAD subject = %q", subject)
	}
	if !h.ui.HasText("Tracked 1 file with Git LFS") {
		t.Errorf("the toast is missing; texts=%q", h.ui.Texts())
	}

	// Committing the pointer lands through the same scan, now clean: the
	// shortcut drives it because the track's toast still covers the button.
	typeCommitMessage(t, h, "commit the pointer")
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.drain()
	if subject := strings.TrimSpace(srv.RunGit(t, remoteDir, "log", "-1", "--format=%s")); subject != "commit the pointer" {
		t.Errorf("the pointer commit did not land on the server: subject = %q", subject)
	}
	if largeFilesStateOf(h).open {
		t.Error("the pointer commit re-opened the warning")
	}
}
