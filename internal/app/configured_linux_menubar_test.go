package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// menubarLinuxStashEntryFiles lists on the server the files the newest stash
// entry carries: the tracked paths of the stash commit plus the untracked
// ones of its third parent. It reads them separately because git before 2.32
// does not know stash show --include-untracked.
func menubarLinuxStashEntryFiles(t *testing.T, srv *sshtest.Target, repoDir string) (tracked, untracked string) {
	t.Helper()
	tracked = srv.RunGit(t, repoDir, "stash", "show", "--name-only", "stash@{0}")
	untracked = srv.RunGit(t, repoDir, "ls-tree", "-r", "--name-only", "stash@{0}^3")
	return tracked, untracked
}

// The menu bar on a configured Linux SSH container (sshlab): Quick Stash of
// the Repository menu stashes the server's whole working tree without a
// dialog, Open in Editor stays disabled because a server has no local
// folder, and Open in Terminal hands the terminal a self-deleting .command
// script whose interactive login really lands in the repository's directory
// on the server — even when the directory's name holds a space and a quote.
func TestConfiguredLinuxMenuBar(t *testing.T) {
	t.Run("quick-stash", func(t *testing.T) {
		// Quick Stash of the Repository menu stashes the whole server
		// working tree without a dialog: the modified tracked file and the
		// untracked file both leave the worktree into one entry carrying
		// git's default message, the working tree is clean afterwards and
		// HEAD does not move.
		repo, srv := configuredLinuxRepo(t)
		srv.WriteFile(t, repo.Path, "a.txt", []byte("one\ntwo\n"))
		srv.WriteFile(t, repo.Path, "new.txt", []byte("brand new\n"))
		head := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

		h := newTestApp(t)
		rig := installMenuBar(h)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}

		if it := menuItem(t, rig, menuIDQuickStash); !it.IsEnabled() {
			t.Fatal("Quick Stash is disabled with changes to stash")
		}
		clickMenuItem(t, rig, menuIDQuickStash)
		if h.app.stashUI().saveOpen {
			t.Fatal("Quick Stash opened the Save Stash dialog")
		}
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("Linux SSH Quick Stash recorded an error: %v", err)
		}

		list := srv.RunGit(t, repo.Path, "stash", "list")
		lines := strings.Split(list, "\n")
		if len(lines) != 1 {
			t.Fatalf("server stash count = %d, want 1: %q", len(lines), list)
		}
		if !strings.HasPrefix(lines[0], "stash@{0}: ") {
			t.Fatalf("server stash list line %q does not start with the reflog name", lines[0])
		}
		if message := strings.TrimPrefix(lines[0], "stash@{0}: "); !strings.HasPrefix(message, "WIP on ") {
			t.Fatalf("server stash message = %q, want git's default starting with %q", message, "WIP on ")
		}
		tracked, untracked := menubarLinuxStashEntryFiles(t, srv, repo.Path)
		if got := strings.TrimSpace(tracked); got != "a.txt" {
			t.Fatalf("server stash entry's tracked files = %q, want a.txt", got)
		}
		if got := strings.TrimSpace(untracked); got != "new.txt" {
			t.Fatalf("server stash entry's untracked files = %q, want new.txt", got)
		}
		if got := srv.RunGit(t, repo.Path, "show", "stash@{0}:a.txt"); got != "one\ntwo" {
			t.Fatalf("server stashed a.txt = %q, want one\\ntwo", got)
		}
		if got := srv.RunGit(t, repo.Path, "show", "stash@{0}^3:new.txt"); got != "brand new" {
			t.Fatalf("server stashed untracked new.txt = %q, want brand new", got)
		}
		if got := srv.ReadFile(t, repo.Path, "a.txt"); string(got) != "one\n" {
			t.Fatalf("server working tree a.txt = %q, want the committed one\\n", string(got))
		}
		if remotePathExists(t, srv, repo.Path, "new.txt") {
			t.Fatal("untracked new.txt is still in the server working tree after the stash")
		}
		if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "status", "--porcelain")); got != "" {
			t.Fatalf("server working tree after the stash = %q, want clean", got)
		}
		if got := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD")); got != head {
			t.Fatalf("server HEAD after Quick Stash = %q, want unchanged %q", got, head)
		}
		if n := len(h.app.session.Snapshot().Stashes); n != 1 {
			t.Fatalf("sidebar snapshot holds %d stash entries, want 1", n)
		}
	})

	t.Run("editor-disabled", func(t *testing.T) {
		// Open in Editor is disabled on the server repository — a server has
		// no local folder the editor could open — and choosing it scans and
		// launches nothing.
		repo, _ := configuredLinuxRepo(t)
		first := t.TempDir()
		makeAppDir(t, first, "Cursor")
		stub := stubEditorScan(t, first)

		h := newTestApp(t)
		rig := installMenuBar(h)
		rec := &openEditorRecorder{}
		rec.install(h)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}

		if menuItem(t, rig, menuIDOpenInEditor).IsEnabled() {
			t.Fatal("Open in Editor is enabled on an SSH repository")
		}
		clickMenuItem(t, rig, menuIDOpenInEditor)
		h.drain()
		if err := h.app.session.ActionErr(); err != nil {
			t.Fatalf("disabled Open in Editor recorded an action error: %v", err)
		}
		if calls := rec.recorded(t); len(calls) != 0 {
			t.Fatalf("Open in Editor ran for an SSH repository: %+v", calls)
		}
		if got := stub.count(); got != 0 {
			t.Fatalf("the disabled choice scanned for editors %d time(s)", got)
		}
	})

	t.Run("terminal", func(t *testing.T) {
		// Open in Terminal of the Repository menu hands the terminal a
		// self-deleting .command script instead of opening a folder. Running
		// the script with pwd and exit on its standard input really logs in
		// to the server and prints the repository's directory — whose name
		// holds a space and a quote — and the script has removed itself.
		srv := sshtest.ConfiguredLinux(t)
		parent := srv.TempDir(t, "term")
		src := srv.InitRepo(t, "term-repo")
		dir := parent + "/repo with 'quote'"
		srv.RunShell(t, "mv -- "+git.ShellQuote(src)+" "+git.ShellQuote(dir))
		resolvedDir := strings.TrimSpace(srv.RunShell(t, "cd "+git.ShellQuote(dir)+" && pwd -P"))
		repo, err := store.ParseAddress(srv.Address(dir))
		if err != nil {
			t.Fatalf("parse configured Linux SSH address %q: %v", srv.Address(dir), err)
		}
		repo.Name = store.DefaultName(repo.Path)

		h := newTestApp(t)
		rig := installMenuBar(h)
		rec := &openTerminalRecorder{}
		rec.install(h)
		openSSHRepoThroughSwitcher(t, h, repo)
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("Linux SSH snapshot load failed: %v", err)
		}

		if it := menuItem(t, rig, menuIDOpenInTerminal); !it.IsEnabled() {
			t.Fatal("Open in Terminal is disabled with the server repository open")
		}
		clickMenuItem(t, rig, menuIDOpenInTerminal)
		h.drain()

		calls := rec.recorded(t)
		for _, c := range calls {
			if strings.HasPrefix(filepath.Base(c.target), "branchline-ssh-") && strings.HasSuffix(c.target, ".command") {
				removeOnCleanup(t, c.target)
			}
		}
		if len(calls) != 1 || calls[0].app != "Terminal" {
			t.Fatalf("open calls = %+v, want exactly one open -a Terminal <script>", calls)
		}
		script := calls[0].target
		if filepath.Clean(filepath.Dir(script)) != filepath.Clean(os.TempDir()) {
			t.Fatalf("script directory %q, want temp dir %q", filepath.Dir(script), os.TempDir())
		}
		if !strings.HasPrefix(filepath.Base(script), "branchline-ssh-") || !strings.HasSuffix(script, ".command") {
			t.Fatalf("script path %q is not a branchline-ssh-*.command", script)
		}
		st, err := os.Stat(script)
		if err != nil {
			t.Fatalf("the script does not exist after a successful open: %v", err)
		}
		if st.Mode().Perm() != 0o700 {
			t.Fatalf("script permissions %o, want exactly 700", st.Mode().Perm())
		}
		content, err := os.ReadFile(script)
		if err != nil {
			t.Fatalf("read the script: %v", err)
		}
		if firstLine, _, _ := strings.Cut(string(content), "\n"); firstLine != "#!/bin/sh" {
			t.Fatalf("script first line %q, want #!/bin/sh; script:\n%s", firstLine, content)
		}
		if !strings.Contains(string(content), "rm -f -- \"$0\"\n") {
			t.Fatalf("script does not remove itself first:\n%s", content)
		}

		// Run the script as the terminal would: its exec line is the
		// interactive ssh login, and the login shell answers pwd with the
		// repository's directory on the server.
		cmd := exec.Command("/bin/sh", script)
		cmd.Stdin = strings.NewReader("pwd\nexit\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("running the login script: %v\n%s", err, out)
		}
		landed := false
		for _, line := range strings.Split(string(out), "\n") {
			trimmed := strings.TrimRight(line, "\r")
			if trimmed == dir || (resolvedDir != "" && trimmed == resolvedDir) {
				landed = true
				break
			}
		}
		if !landed {
			t.Fatalf("the remote shell printed no exact line equal to %q (resolved %q):\n%s", dir, resolvedDir, out)
		}
		if _, err := os.Stat(script); !os.IsNotExist(err) {
			t.Fatalf("the script did not delete itself after running: err=%v", err)
		}
	})
}
