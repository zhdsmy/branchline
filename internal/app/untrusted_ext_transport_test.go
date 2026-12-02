package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// untrustedExtGit runs a plain git command in dir exactly as a user typing
// in a terminal would, environment and all. Unlike the fixture runner it
// inherits the test's GIT_CONFIG_GLOBAL instead of nulling it: the clone
// control needs the global configuration's protocol.ext.allow, and it reads
// the configuration files of the isolated home the test prepared, never the
// real ones. It tolerates failure — the trap scripts end the transport — and
// reports the combined output.
func untrustedExtGit(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// untrustedExtTrap writes the executable the ext:: address names: a program
// that touches marker every time it runs. The URL of an ext transport is the
// command itself — arguments would split on whitespace, which the remote
// dialog rejects — so the URL is the script's absolute path alone, free of
// whitespace as the temporary directories here are.
func untrustedExtTrap(t *testing.T, marker string) (script, url string) {
	t.Helper()
	script = filepath.Join(t.TempDir(), "ext-program")
	untrustedWriteMarkerScript(t, script, marker)
	if strings.ContainsAny(script, " \t\r\n") {
		t.Fatalf("the trap script path %q holds whitespace, the ext:: URL cannot carry it", script)
	}
	return script, "ext::" + script
}

// An ext:: remote address is the transport's command: git runs it when the
// repository or the global configuration turns the transport on. Nothing
// the product starts — not adding the remote, not fetching it, not cloning
// the address — may execute that command, because every git invocation
// carries protocol.ext.allow=never. Each control proves the same address
// does execute with plain git, so the trap is live.
func TestUntrustedExtTransport(t *testing.T) {
	// A repository allowing the ext transport in its own configuration, with
	// a remote added through the New Remote dialog pointing at ext::<script>:
	// the fetch after adding fails and shows, the remote stays configured as
	// a failed fetch leaves it, and the script never runs.
	t.Run("add-remote", func(t *testing.T) {
		repo := newGitRepo(t, "ext-add")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.Git("config", "protocol.ext.allow", "always")
		marker := filepath.Join(t.TempDir(), "executed")
		_, url := untrustedExtTrap(t, marker)

		// Control: plain git asked for the same address in this repository
		// executes the script, so the trap is live.
		_, _ = tryGitCommand(repo.Path(), "ls-remote", "--", url)
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)

		h := newTestApp(t, repo.StoreRepo())
		closeSync(t, h)
		openRepoViaSwitcher(t, h, "ext-add")
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}

		if err := h.ui.Click("New Remote"); err != nil {
			t.Fatalf("click New Remote: %v; texts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.ui.Type("evil")
		typeField(t, h, "URL", url, false)
		clickDialogButton(t, h, "Add Remote")
		h.drain()

		untrustedMarkerAbsent(t, marker)
		if err := h.app.session.ActionErr(); err == nil {
			t.Fatal("the failing fetch after the add produced no error")
		}
		if got := remoteURLOf(t, repo, "evil"); got != url {
			t.Fatalf("git remote get-url evil = %q, want %q: a failed fetch must not undo the add", got, url)
		}
		if !h.ui.HasText("Repository Error") {
			t.Errorf("no Repository Error visible after the failing fetch; texts=%q", h.ui.Texts())
		}
	})

	// A repository already carrying a remote evil = ext::<script> and the
	// transport turned on: the Fetch item of its sidebar row shows an error
	// and never runs the script.
	t.Run("fetch", func(t *testing.T) {
		repo := newGitRepo(t, "ext-fetch")
		repo.CommitFile("a.txt", "one\n", "initial commit")
		repo.Git("config", "protocol.ext.allow", "always")
		marker := filepath.Join(t.TempDir(), "executed")
		_, url := untrustedExtTrap(t, marker)
		repo.Git("remote", "add", "evil", url)

		// Control: plain git fetching the same remote in this repository
		// executes the script, so the trap is live.
		_, _ = tryGitCommand(repo.Path(), "fetch", "evil")
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)

		h := newTestApp(t, repo.StoreRepo())
		closeSync(t, h)
		openRepoViaSwitcher(t, h, "ext-fetch")
		if err := h.app.session.LoadErr(); err != nil {
			t.Fatalf("snapshot load failed: %v", err)
		}

		if err := h.ui.RightClick("evil"); err != nil {
			t.Fatalf("right-click remote row evil: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		if err := h.ui.ChooseMenuItem("Fetch 'evil'"); err != nil {
			t.Fatalf("choose Fetch 'evil': %v; menu=%q", err, h.ui.Menu())
		}
		h.ui.Frame()
		h.drain()

		untrustedMarkerAbsent(t, marker)
		if err := h.app.session.ActionErr(); err == nil {
			t.Fatal("the failing ext fetch produced no error")
		}
		if !h.ui.HasText("Repository Error") {
			t.Errorf("no Repository Error visible after the failing fetch; texts=%q", h.ui.Texts())
		}
	})

	// Cloning an ext::<script> address with the transport allowed in the
	// global configuration — git never applies a repository's own setting to
	// a clone, so only the global file can arm the trap for one: the Clone
	// dialog shows the failure, no target directory survives, nothing opens,
	// and the script never runs.
	t.Run("clone", func(t *testing.T) {
		globalCfg := isolatedPrefsGitConfig(t)
		if err := os.WriteFile(globalCfg, []byte("[protocol \"ext\"]\n\tallow = always\n"), 0o644); err != nil {
			t.Fatalf("write isolated global git config: %v", err)
		}
		marker := filepath.Join(t.TempDir(), "executed")
		_, url := untrustedExtTrap(t, marker)

		root := t.TempDir()
		parent := filepath.Join(root, "code")
		if err := os.Mkdir(parent, 0o755); err != nil {
			t.Fatalf("mkdir parent: %v", err)
		}

		// Control: plain git cloning the same address in this environment
		// executes the script. The clone fails inside the program, which is
		// expected: only the marker matters, and the control target is a
		// throwaway path, never the one the dialog is asked for.
		_, _ = untrustedExtGit(t, root, "clone", "--", url, filepath.Join(root, "control-target"))
		untrustedMarkerPresent(t, marker)
		untrustedRemoveMarker(t, marker)

		h := newTestApp(t)
		closeSync(t, h)
		openCloneDialog(t, h)
		h.ui.Type(url)
		h.ui.Frame()
		replaceField(t, h, "Parent Folder", parent)
		replaceField(t, h, "Folder Name", "cloned")
		if err := h.ui.Click("Clone"); err != nil {
			t.Fatalf("click Clone: %v", err)
		}
		h.ui.Frame()
		h.drain()

		untrustedMarkerAbsent(t, marker)
		st := h.app.cloneUI()
		if !st.open {
			t.Fatal("the clone dialog closed on the failed clone")
		}
		if st.err == "" {
			t.Fatal("no error shown for the failed clone")
		}
		if _, err := os.Stat(filepath.Join(parent, "cloned")); !os.IsNotExist(err) {
			t.Fatalf("the failed clone left a target directory: err %v", err)
		}
		if len(h.store.Repos()) != 0 {
			t.Fatalf("store gained an entry: %+v", h.store.Repos())
		}
		if h.app.session.HasRepo() {
			t.Fatal("a repository opened when the clone failed")
		}
		h.ui.Key(0, ui.KeyEscape)
		h.ui.Frame()
	})
}
