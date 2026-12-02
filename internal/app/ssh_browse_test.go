package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/sshtest"
	"github.com/zhdsmy/branchline/internal/store"
)

// The tests of this file drive the host menus and the server folder
// browser of the three SSH address inputs from their real entries: the
// switcher popup, the menu button, the keys and the mouse. State fields
// are read for assertions but never written, as every other UI test does.

// stubSSHConfig points the host menus at a configuration written for the
// test, restoring the package variable — which TestMain keeps pointed at
// a file that never exists — afterwards.
func stubSSHConfig(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ssh-config")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write test ssh config: %v", err)
	}
	prev := sshUserConfig
	sshUserConfig = path
	t.Cleanup(func() { sshUserConfig = prev })
}

// sshBrowseStateOf reads the browser's published state for assertions.
func sshBrowseStateOf(h *testHarness) *sshBrowseState {
	return h.app.sshBrowseUI()
}

// sshBrowseOpenDialog opens the Add SSH dialog, types the address with the
// identity, and opens the folder browser through its Browse button.
func sshBrowseOpenDialog(t *testing.T, h *testHarness, address, identity string) {
	t.Helper()
	openSSHForm(t, h)
	typeSSHForm(t, h, address, identity, "")
	h.ui.Frame()
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if !h.ui.HasText("Choose Folder") {
		t.Fatalf("folder browser did not open; texts=%q", h.ui.Texts())
	}
}

// sshBrowseAssertListed checks the browser finished loading and shows the
// folder list, not an error or the loading spinner.
func sshBrowseAssertListed(t *testing.T, h *testHarness) {
	t.Helper()
	st := sshBrowseStateOf(h)
	if st.loading {
		t.Fatal("browser still loading after drain")
	}
	if st.err != "" {
		t.Fatalf("browser shows error %q, want the listing", st.err)
	}
}

// sshBrowseCloseAll leaves the browser and then the dialog underneath, as
// a user does with Escape and Cancel: the modal browser covers the
// dialog's footer, so the order matters.
func sshBrowseCloseAll(t *testing.T, h *testHarness) {
	t.Helper()
	if sshBrowseStateOf(h).open {
		h.ui.Key(0, ui.KeyEscape)
		h.ui.Frame()
	}
	if sshFormState(h).sshOpen {
		closeDialog(t, h)
	}
}

// sshBrowseMkdirs creates the remote folder tree the tests browse, below a
// disposable directory on the server, and returns the paths by name.
func sshBrowseMkdirs(t *testing.T, srv *sshtest.Target, names ...string) map[string]string {
	t.Helper()
	base := srv.TempDir(t, "browse")
	out := map[string]string{"base": base}
	for _, name := range names {
		dir := base + "/" + name
		srv.RunShell(t, "mkdir -p -- "+git.ShellQuote(dir))
		out[name] = dir
	}
	return out
}

// The host menu of the Add SSH dialog lists the aliases of the SSH
// configuration — skipping wildcard and negated patterns and cutting the
// inline comments — and fills in the resolved connection details behind
// the alias as ssh -G answers them. With no aliases at all, the menu's
// only entry is the disabled explanation.
func TestSSHBrowseHostsMenuListingAndResolutionLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo

	stubSSHConfig(t, `
# the test configuration
Host devbox
    HostName 127.0.0.1
    User `+srv.User+`
    Port `+fmt.Sprint(srv.Port)+`

Host plain
    HostName plain.example.com

Host *
Host !negated realone # an inline comment
Host skipped?
Include `+filepath.Join(t.TempDir(), "nothing-matching-*")+`
`)

	h := newTestApp(t)
	openSSHForm(t, h)
	h.drain()
	if err := h.ui.Click("Hosts"); err != nil {
		t.Fatalf("click Hosts: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.ui.Frame()

	menu := h.ui.Menu()
	want := []string{"devbox", "plain", "realone"}
	if len(menu) != len(want) {
		t.Fatalf("host menu = %q, want exactly %q", menu, want)
	}
	for i := range want {
		if menu[i] != want[i] {
			t.Fatalf("host menu = %q, want %q at %d", menu, want, i)
		}
	}

	// Once ssh -G answered, the devbox item carries its resolved
	// user@hostname:port in lighter text; plain, which resolves with the
	// login user and the default port, shows hostname:port without a user.
	details := fmt.Sprintf("%s@127.0.0.1:%d", srv.User, srv.Port)
	if !h.ui.HasText(details) {
		t.Fatalf("resolved trailing %q missing; texts=%q", details, h.ui.Texts())
	}
	if !h.ui.HasText("plain.example.com:22") {
		t.Fatalf("trailing for plain missing; texts=%q", h.ui.Texts())
	}
	h.ui.CloseMenu()
	h.ui.Frame()

	// With a configuration holding no single-host aliases, the menu shows
	// the disabled explanation alone. Reopening the dialog reads the new
	// configuration, as it does every time a dialog opens.
	stubSSHConfig(t, "Host *\n    ServerAliveInterval 30\n")
	closeDialog(t, h)
	openSSHForm(t, h)
	h.drain()
	if err := h.ui.Click("Hosts"); err != nil {
		t.Fatalf("re-click Hosts: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.ui.Frame()
	if menu := h.ui.Menu(); len(menu) != 1 || menu[0] != "No hosts in ~/.ssh/config" {
		t.Fatalf("empty host menu = %q, want only the disabled explanation", menu)
	}
	info, ok := h.ui.AccessByRole(ui.RoleMenuItem, "No hosts in ~/.ssh/config")
	if !ok {
		t.Fatalf("no menu item for the empty explanation; texts=%q", h.ui.Texts())
	}
	if !info.Disabled {
		t.Fatalf("the empty explanation is not disabled: %+v", info)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
	closeDialog(t, h)
}

// Under the configuration file TestMain substitutes — one that never
// exists — the host menu has no aliases and no error, proving the tests do
// not read the developer's own ~/.ssh/config.
func TestSSHBrowseHostsMenuTestMainIsolation(t *testing.T) {
	if sshUserConfig == "" {
		t.Fatal("TestMain left sshUserConfig at the user configuration")
	}
	if _, err := os.Stat(sshUserConfig); !os.IsNotExist(err) {
		t.Fatalf("the substitute configuration %q exists or cannot be stat'ed: %v", sshUserConfig, err)
	}

	h := newTestApp(t)
	openSSHForm(t, h)
	h.drain()
	if err := h.ui.Click("Hosts"); err != nil {
		t.Fatalf("click Hosts: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.ui.Frame()

	if menu := h.ui.Menu(); len(menu) != 1 || menu[0] != "No hosts in ~/.ssh/config" {
		t.Fatalf("menu = %q under the missing configuration, want only the empty explanation", menu)
	}
	st := h.app.sshHostsUI()
	if st.err != "" {
		t.Fatalf("the missing configuration reads as an error %q, want the empty list", st.err)
	}
	if len(st.aliases) != 0 {
		t.Fatalf("aliases = %q under the missing configuration, want none", st.aliases)
	}
	h.ui.CloseMenu()
	h.ui.Frame()
}

// Choosing an alias of the host menu writes its address start into the
// input and opens the folder browser at the host's home folder, so the
// first listing is the login's home directory.
func TestSSHBrowseHostsMenuPickOpensBrowserAtHomeLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo

	stubSSHConfig(t, "Host devbox\n    HostName 127.0.0.1\n    User "+srv.User+"\n    Port "+fmt.Sprint(srv.Port)+"\n")

	h := newTestApp(t)
	// The alias is a name, not an address: the connection the browser
	// makes for it comes from the injected opener, as the production one
	// comes from the user's ssh configuration.
	h.app.openRepoFn = func(meta store.Repo) *git.Repo {
		return srv.Repo(t, meta.Path)
	}

	openSSHForm(t, h)
	h.drain()
	if err := h.ui.Click("Hosts"); err != nil {
		t.Fatalf("click Hosts: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.ChooseMenuItem("devbox"); err != nil {
		t.Fatalf("choose devbox: %v", err)
	}
	h.ui.Frame()
	h.drain()

	if got := h.app.reposUI().sshAddress; got != "devbox:" {
		t.Fatalf("address after picking devbox = %q, want devbox:", got)
	}
	if !h.ui.HasText("Choose Folder on devbox") {
		t.Fatalf("browser did not open on devbox; texts=%q", h.ui.Texts())
	}
	sshBrowseAssertListed(t, h)
	st := sshBrowseStateOf(h)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("read home dir: %v", err)
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	if st.current != home {
		t.Fatalf("browser path = %q, want the login's home %q", st.current, home)
	}
	if !strings.HasPrefix(st.current, "/") {
		t.Fatalf("browser path %q is not absolute", st.current)
	}
}

// The keyboard of the browser: Down moves the highlight, Enter enters the
// highlighted folder, Backspace returns to the parent with the folder the
// user came out of highlighted, Cmd+Enter answers the folder on display —
// never the highlighted row — and Escape closes only the browser, leaving
// the dialog underneath as it was.
func TestSSHBrowseKeyboardNavigationLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	dirs := sshBrowseMkdirs(t, srv, "alpha", "beta", "alpha/deep")
	addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, dirs["base"])

	h := newTestApp(t)
	sshBrowseOpenDialog(t, h, addr, srv.Identity)
	h.drain()
	sshBrowseAssertListed(t, h)

	// Down highlights the first row, then the second.
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if st := sshBrowseStateOf(h); st.highlight != 0 {
		t.Fatalf("highlight after one Down = %d, want 0", st.highlight)
	}
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	if st := sshBrowseStateOf(h); st.highlight != 1 {
		t.Fatalf("highlight after two Downs = %d, want 1", st.highlight)
	}

	// Enter enters the highlighted folder — beta, the second row.
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	h.drain()
	if st := sshBrowseStateOf(h); st.current != dirs["beta"] {
		t.Fatalf("path after Enter = %q, want %q", st.current, dirs["beta"])
	}

	// Backspace returns to the parent with beta highlighted.
	h.ui.Key(0, ui.KeyBackspace)
	h.ui.Frame()
	h.drain()
	st := sshBrowseStateOf(h)
	if st.current != dirs["base"] {
		t.Fatalf("path after Backspace = %q, want %q", st.current, dirs["base"])
	}
	if len(st.folders) < 2 || st.highlight != 1 || st.folders[st.highlight] != "beta" {
		t.Fatalf("after returning, highlight = %d of %q, want beta at 1", st.highlight, st.folders)
	}

	// Cmd+Enter answers the folder on display, not the highlighted row:
	// the input becomes the address of the base folder, in the ssh://
	// form because the loopback port is not 22.
	h.ui.Key(ui.Cmd, ui.KeyEnter)
	h.ui.Frame()
	want := store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User, Port: srv.Port, Path: dirs["base"]}.Address()
	if got := h.app.reposUI().sshAddress; got != want {
		t.Fatalf("address after Cmd+Enter = %q, want %q", got, want)
	}
	if sshBrowseStateOf(h).open {
		t.Fatal("browser stayed open after Cmd+Enter")
	}
	if !strings.Contains(want, "ssh://") {
		t.Fatalf("address %q is not the ssh:// form", want)
	}

	// Reopen the browser and press Escape: only the browser closes — the
	// Add SSH dialog keeps the address the browser wrote.
	h.ui.Frame()
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("reopen Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if sshBrowseStateOf(h).open {
		t.Fatal("browser stayed open after Escape")
	}
	if !h.app.reposUI().sshOpen {
		t.Fatal("the Add SSH dialog closed with the browser's Escape")
	}
	if got := h.app.reposUI().sshAddress; got != want {
		t.Fatalf("address after the browser's Escape = %q, want unchanged %q", got, want)
	}
	closeDialog(t, h)
}

// The mouse of the browser: a click highlights a row, a double click
// enters it, the Parent Folder button returns, and the Choose button
// answers the current folder.
func TestSSHBrowseMouseNavigationLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	dirs := sshBrowseMkdirs(t, srv, "alpha", "beta")
	addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, dirs["base"])

	h := newTestApp(t)
	sshBrowseOpenDialog(t, h, addr, srv.Identity)
	h.drain()
	sshBrowseAssertListed(t, h)

	// A single click highlights without entering.
	if err := h.ui.Click("alpha"); err != nil {
		t.Fatalf("click alpha: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	st := sshBrowseStateOf(h)
	if st.highlight != 0 {
		t.Fatalf("highlight after clicking alpha = %d, want 0", st.highlight)
	}
	if st.current != dirs["base"] {
		t.Fatalf("a single click navigated to %q", st.current)
	}

	// A double click enters the folder. The tester's clock has to move
	// past the double-click interval first, or this pair chains onto the
	// single click above as one streak.
	h.ui.Advance(time.Second)
	h.ui.Frame()
	if err := h.ui.Click("alpha"); err != nil {
		t.Fatalf("double-click alpha first click: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("alpha"); err != nil {
		t.Fatalf("double-click alpha second click: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if st := sshBrowseStateOf(h); st.current != dirs["alpha"] {
		t.Fatalf("path after double click = %q, want %q", st.current, dirs["alpha"])
	}

	// The Parent Folder button returns.
	if err := h.ui.Click("Parent Folder"); err != nil {
		t.Fatalf("click Parent Folder: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if st := sshBrowseStateOf(h); st.current != dirs["base"] {
		t.Fatalf("path after Parent Folder = %q, want %q", st.current, dirs["base"])
	}

	// The Choose button answers the folder on display.
	if err := h.ui.Click("Choose"); err != nil {
		t.Fatalf("click Choose: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	want := store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User, Port: srv.Port, Path: dirs["base"]}.Address()
	if got := h.app.reposUI().sshAddress; got != want {
		t.Fatalf("address after Choose = %q, want %q", got, want)
	}
	if sshBrowseStateOf(h).open {
		t.Fatal("browser stayed open after Choose")
	}
	closeDialog(t, h)
}

// The browser lists the folder names exactly as the server reports them —
// spaces, quotes and non-ASCII letters survive — and hides the dotfiles,
// which remain reachable by typing their path into the address. An empty
// folder says so instead of listing nothing.
func TestSSHBrowseFolderNamesAndEmptyLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	dirs := sshBrowseMkdirs(t, srv, "with space", "quote'd", "ümläut", ".hidden")
	srv.RunShell(t, "mkdir -p -- "+git.ShellQuote(dirs["base"]+"/with space/deep"))
	addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, dirs["base"])

	h := newTestApp(t)
	sshBrowseOpenDialog(t, h, addr, srv.Identity)
	h.drain()
	sshBrowseAssertListed(t, h)

	st := sshBrowseStateOf(h)
	joined := strings.Join(st.folders, "\n")
	for _, want := range []string{"with space", "quote'd", "ümläut"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("folders %q missing %q", st.folders, want)
		}
	}
	if strings.Contains(joined, ".hidden") {
		t.Fatalf("folders %q list the hidden folder", st.folders)
	}

	// Entering the folder with a space by double click reaches its child.
	if err := h.ui.Click("with space"); err != nil {
		t.Fatalf("click 'with space': %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("with space"); err != nil {
		t.Fatalf("double-click 'with space': %v", err)
	}
	h.ui.Frame()
	h.drain()
	if st := sshBrowseStateOf(h); st.current != dirs["base"]+"/with space" {
		t.Fatalf("path after entering 'with space' = %q", st.current)
	}
	if len(sshBrowseStateOf(h).folders) != 1 || sshBrowseStateOf(h).folders[0] != "deep" {
		t.Fatalf("inside 'with space', folders = %q, want [deep]", sshBrowseStateOf(h).folders)
	}
	// The child has no folders of its own.
	if err := h.ui.Click("deep"); err != nil {
		t.Fatalf("click deep: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("deep"); err != nil {
		t.Fatalf("double-click deep: %v", err)
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("No folders") {
		t.Fatalf("empty folder missing the note; texts=%q", h.ui.Texts())
	}
	if st := sshBrowseStateOf(h); len(st.folders) != 0 {
		t.Fatalf("empty folder lists %q", st.folders)
	}

	// The hidden folder is reachable through the address, as the hint in
	// the footer says.
	sshBrowseCloseAll(t, h)
	hiddenAddr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, dirs["base"]+"/.hidden")
	sshBrowseOpenDialog(t, h, hiddenAddr, srv.Identity)
	h.drain()
	st = sshBrowseStateOf(h)
	if st.err != "" || st.current != dirs["base"]+"/.hidden" {
		t.Fatalf("browsing the hidden folder: current %q err %q", st.current, st.err)
	}
	sshBrowseCloseAll(t, h)
}

// A start folder that does not exist, one that cannot be entered, and a
// server that cannot be reached each show their own words in the browser;
// the connection failure offers Retry, and Back leaves the failed folder
// for its parent either way.
func TestSSHBrowseErrorsLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	base := srv.TempDir(t, "browse-err")
	missing := base + "/missing"

	t.Run("missing start folder", func(t *testing.T) {
		h := newTestApp(t)
		addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, missing)
		sshBrowseOpenDialog(t, h, addr, srv.Identity)
		h.drain()
		if !h.ui.HasText("This folder does not exist on the server.") {
			t.Fatalf("missing-folder error missing; texts=%q", h.ui.Texts())
		}
		if _, ok := h.ui.AccessByRole(ui.RoleAlert, "Folder Listing Error"); !ok {
			t.Fatalf("the error is no alert region; texts=%q", h.ui.Texts())
		}
		// Choose is disabled while the error shows, and Back leaves the
		// missing folder for its parent.
		if info, ok := h.ui.AccessByRole(ui.RoleButton, "Choose"); !ok || !info.Disabled {
			t.Fatalf("Choose under the error = %+v (found %v), want disabled", info, ok)
		}
		if err := h.ui.Click("Parent Folder"); err != nil {
			t.Fatalf("click Parent Folder: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		if st := sshBrowseStateOf(h); st.current != base || st.err != "" {
			t.Fatalf("after Back: current %q err %q, want the parent %q", st.current, st.err, base)
		}
		sshBrowseCloseAll(t, h)
	})

	t.Run("unreadable folder", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("running as root: permission checks do not apply")
		}
		locked := base + "/locked"
		srv.RunShell(t, "mkdir -p -- "+git.ShellQuote(locked)+" && chmod 000 "+git.ShellQuote(locked))
		t.Cleanup(func() {
			srv.RunShell(t, "chmod 700 "+git.ShellQuote(locked))
		})
		h := newTestApp(t)
		addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, locked)
		sshBrowseOpenDialog(t, h, addr, srv.Identity)
		h.drain()
		if !h.ui.HasText("You don't have permission to open this folder.") {
			t.Fatalf("permission error missing; texts=%q", h.ui.Texts())
		}
		sshBrowseCloseAll(t, h)
	})

	t.Run("connection failure with retry", func(t *testing.T) {
		// A port nothing listens on: the listing never connects. The error
		// is the connection explanation, and Retry starts the listing over,
		// which fails the same way — proving the click goes through the
		// real retry path rather than nothing.
		addr := fmt.Sprintf("ssh://%s@127.0.0.1:1%s", srv.User, srv.RootDir)
		h := newTestApp(t)
		sshBrowseOpenDialog(t, h, addr, srv.Identity)
		h.drain()
		st := sshBrowseStateOf(h)
		if st.err == "" {
			t.Fatalf("no error for the unreachable server; texts=%q", h.ui.Texts())
		}
		if !st.retry {
			t.Fatalf("the connection failure offers no retry: %q", st.err)
		}
		if _, ok := h.ui.AccessByRole(ui.RoleButton, "Retry"); !ok {
			t.Fatalf("Retry button missing; texts=%q", h.ui.Texts())
		}
		if err := h.ui.Click("Retry"); err != nil {
			t.Fatalf("click Retry: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		st = sshBrowseStateOf(h)
		if st.err == "" {
			t.Fatal("the retried listing of the unreachable server succeeded")
		}
		sshBrowseCloseAll(t, h)
	})
}

// An address that is no SSH address at all opens the browser with the
// parser's own words, without connecting anywhere.
func TestSSHBrowseUnparsableAddress(t *testing.T) {
	h := newTestApp(t)
	openSSHForm(t, h)
	typeSSHForm(t, h, "no-address-here", "", "")
	h.ui.Frame()
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse…: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if !h.ui.HasText("write the address as user@host:/path or ssh://user@host:port/path") {
		t.Fatalf("the parser's error is missing; texts=%q", h.ui.Texts())
	}
	st := sshBrowseStateOf(h)
	if !st.open || st.loading {
		t.Fatalf("browser = open %v loading %v for an unparsable address", st.open, st.loading)
	}
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	closeDialog(t, h)
}

// A listing superseded before it answers never publishes: browsing into a
// folder whose listing is held, then going back before it finishes, shows
// the parent's listing — not the slow answer, and not the cancellation.
func TestSSHBrowseStaleResultDiscardedLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	dirs := sshBrowseMkdirs(t, srv, "alpha/deep")
	addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, dirs["base"])

	h := newTestApp(t)
	sshBrowseOpenDialog(t, h, addr, srv.Identity)
	h.drain()
	sshBrowseAssertListed(t, h)

	// Enter alpha with the workers held: the listing of alpha is the
	// first gated worker. Go back at once: the parent's new listing is the
	// second.
	h.queue.PauseWorkers()
	h.ui.Key(0, ui.KeyDown)
	h.ui.Frame()
	h.ui.Key(0, ui.KeyEnter)
	h.ui.Frame()
	if !h.ui.HasText("Loading…") {
		t.Fatalf("the listing's spinner is missing; texts=%q", h.ui.Texts())
	}
	if info, ok := h.ui.AccessByRole(ui.RoleStatus, "Folder Listing Status"); !ok || !info.Busy {
		t.Fatalf("the busy status region = %+v (found %v), want busy", info, ok)
	}
	intoWorker := h.queue.WaitWorker(t)
	h.ui.Key(0, ui.KeyBackspace)
	h.ui.Frame()
	backWorker := h.queue.WaitWorker(t)

	// The back navigation answers first.
	h.queue.ReleaseWorker(backWorker)
	h.queue.RunNext(t)
	h.ui.Frame()
	st := sshBrowseStateOf(h)
	if st.loading {
		t.Fatal("the parent's listing did not finish after its worker ran")
	}
	if st.current != dirs["base"] {
		t.Fatalf("path after returning = %q, want %q", st.current, dirs["base"])
	}

	// The slow answer of alpha arrives now: the browser still shows the
	// parent's listing, not alpha's, and no error of the cancellation.
	h.queue.ReleaseWorker(intoWorker)
	h.queue.ResumeWorkers()
	h.drain()
	st = sshBrowseStateOf(h)
	if st.current != dirs["base"] {
		t.Fatalf("the stale listing moved the browser to %q, want %q", st.current, dirs["base"])
	}
	if st.err != "" {
		t.Fatalf("the canceled listing published its error %q", st.err)
	}
	if len(st.folders) != 1 || st.folders[0] != "alpha" {
		t.Fatalf("the browser lists %q, want the parent's [alpha]", st.folders)
	}
	sshBrowseCloseAll(t, h)
}

// The Clone dialog's Browse writes the chosen server folder back into its
// own input, and the clone then runs into that folder on the server.
func TestSSHBrowseCloneWriteBackLoopbackSSH(t *testing.T) {
	resetCloneSSHMemory(t)
	srv := startCloneSSHServer(t)
	src := srv.InitRepo(t, "browse-clone-src")
	wantHead := srv.RunGit(t, src, "rev-parse", "HEAD")
	parent := srv.TempDir(t, "browse-clone-parent")

	h := newTestApp(t)
	closeSync(t, h)
	openCloneDialogAtSSH(t, h)

	// The browser starts from the parent folder as typed, and Choose
	// writes it back into the Server Folder input.
	replaceField(t, h, "Server Folder", srv.Address(parent)+"/unused")
	replaceField(t, h, "Server Folder", srv.Address(parent))
	replaceField(t, h, "Identity file (optional)", srv.Identity)
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse… in Clone: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	sshBrowseAssertListed(t, h)
	if err := h.ui.Click("Choose"); err != nil {
		t.Fatalf("click Choose: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	want := store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User, Port: srv.Port, Path: parent}.Address()
	if got := h.app.cloneUI().serverFolder; got != want {
		t.Fatalf("Server Folder after Choose = %q, want %q", got, want)
	}

	// The clone with that folder succeeds into it.
	replaceField(t, h, "Repository URL", src)
	replaceField(t, h, "Folder Name", "pickedclone")
	if err := h.ui.Click("Clone"); err != nil {
		t.Fatalf("click Clone: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if st := h.app.cloneUI(); st.open || st.err != "" {
		t.Fatalf("clone failed or dialog stayed open: err %q", st.err)
	}
	target := parent + "/pickedclone"
	if got := srv.RunGit(t, target, "rev-parse", "HEAD"); got != wantHead {
		t.Fatalf("clone HEAD = %q, want %q", got, wantHead)
	}
}

// The New Repository dialog's Browse writes the chosen server folder back
// into its own input, and Create then makes the repository there.
func TestSSHBrowseNewRepoWriteBackLoopbackSSH(t *testing.T) {
	srv := startCloneSSHServer(t)
	parent := srv.TempDir(t, "browse-newrepo-parent")

	h := newTestApp(t)
	closeSync(t, h)
	if err := h.ui.Click("Repository Switcher"); err != nil {
		t.Fatalf("open Repository Switcher: %v", err)
	}
	h.ui.Frame()
	if err := h.ui.Click("New Repository…"); err != nil {
		t.Fatalf("click New Repository: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	if err := h.ui.Click("SSH Server"); err != nil {
		t.Fatalf("click SSH Server segment: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()

	replaceField(t, h, "Server Folder", srv.Address(parent))
	replaceField(t, h, "Identity file (optional)", srv.Identity)
	if err := h.ui.Click("Browse…"); err != nil {
		t.Fatalf("click Browse… in New Repository: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	sshBrowseAssertListed(t, h)
	if err := h.ui.Click("Choose"); err != nil {
		t.Fatalf("click Choose: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	want := store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User, Port: srv.Port, Path: parent}.Address()
	if got := h.app.newRepoUI().serverFolder; got != want {
		t.Fatalf("Server Folder after Choose = %q, want %q", got, want)
	}

	replaceField(t, h, "Name", "freshrepo")
	if err := h.ui.Click("Create"); err != nil {
		t.Fatalf("click Create: %v\ntexts=%q", err, h.ui.Texts())
	}
	h.ui.Frame()
	h.drain()
	if st := h.app.newRepoUI(); st.open || st.err != "" {
		t.Fatalf("create failed or dialog stayed open: err %q", st.err)
	}
	target := parent + "/freshrepo"
	if got := srv.RunGit(t, target, "rev-parse", "--show-toplevel"); got != target {
		t.Fatalf("created repo toplevel = %q, want %q", got, target)
	}
}

// Adding an SSH folder that is no repository opens the not-a-git notice
// over the dialog instead of showing the error text, and Create
// Repository Here makes the folder a repository on the server, adds it to
// the list and opens it, closing the notice and the dialog. Close instead
// returns to the untouched form, and Test Connection on the same folder
// still shows the error text as before.
func TestSSHBrowseCreateRepositoryHereLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	// Each subtest gets a folder of its own: the create-in-place of one
	// makes its folder a repository, which the others must not inherit.
	notGitAddr := func(t *testing.T) (plain, addr string) {
		t.Helper()
		plain = srv.TempDir(t, "notgit")
		return plain, fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, plain)
	}

	t.Run("create in place", func(t *testing.T) {
		plain, addr := notGitAddr(t)
		h := newTestApp(t)
		openSSHForm(t, h)
		typeSSHForm(t, h, addr, srv.Identity, "server-made")
		h.ui.Frame()
		if err := h.ui.Click("Add"); err != nil {
			t.Fatalf("click Add: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()

		if !h.ui.HasText("Not a Git Repository") {
			t.Fatalf("the notice did not open; texts=%q", h.ui.Texts())
		}
		// The notice names the SSH location, and the dialog underneath
		// shows no error text.
		if !h.ui.HasText(store.Repo{Kind: store.SSH, Host: srv.Host, User: srv.User, Port: srv.Port, Path: plain}.Location()) {
			t.Fatalf("the notice does not name the SSH location; texts=%q", h.ui.Texts())
		}
		if st := sshFormState(h); st.sshResult != "" || st.sshFailed {
			t.Fatalf("the dialog shows an error beside the notice: %q", st.sshResult)
		}
		if !sshFormState(h).sshOpen {
			t.Fatal("the dialog closed when the notice opened")
		}

		if err := h.ui.Click("Create Repository Here"); err != nil {
			t.Fatalf("click Create Repository Here: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()

		if got := srv.RunGit(t, plain, "rev-parse", "--show-toplevel"); got != plain {
			t.Fatalf("server toplevel = %q, want %q", got, plain)
		}
		if got := srv.RunGit(t, plain, "symbolic-ref", "HEAD"); got != "refs/heads/main" {
			t.Fatalf("server HEAD = %q, want refs/heads/main", got)
		}
		if h.ui.HasText("Not a Git Repository") {
			t.Fatal("the notice stayed open after the create")
		}
		if sshFormState(h).sshOpen {
			t.Fatal("the Add SSH dialog stayed open after the create")
		}
		if !h.app.session.HasRepo() || h.app.session.Meta().Kind != store.SSH {
			t.Fatalf("no SSH repository open after the create: %+v", h.app.session.Meta())
		}
		meta := h.app.session.Meta()
		if meta.Path != plain {
			t.Fatalf("opened path = %q, want %q", meta.Path, plain)
		}
		if meta.Name != "server-made" {
			t.Fatalf("opened name = %q, want the form's server-made", meta.Name)
		}
		if repos := h.store.Repos(); len(repos) != 1 || repos[0].Path != plain {
			t.Fatalf("store = %+v, want the created repository", repos)
		}
	})

	t.Run("close returns to the form", func(t *testing.T) {
		_, addr := notGitAddr(t)
		h := newTestApp(t)
		openSSHForm(t, h)
		typeSSHForm(t, h, addr, srv.Identity, "kept-name")
		h.ui.Frame()
		if err := h.ui.Click("Add"); err != nil {
			t.Fatalf("click Add: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		if !h.ui.HasText("Not a Git Repository") {
			t.Fatalf("the notice did not open; texts=%q", h.ui.Texts())
		}

		if err := h.ui.Click("Close"); err != nil {
			t.Fatalf("click Close on the notice: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		if h.ui.HasText("Not a Git Repository") {
			t.Fatal("the notice stayed open after Close")
		}
		if !sshFormState(h).sshOpen {
			t.Fatal("the dialog closed with the notice")
		}
		st := sshFormState(h)
		if st.sshAddress != addr || strings.TrimSpace(st.sshIdentity) != srv.Identity || strings.TrimSpace(st.sshName) != "kept-name" {
			t.Fatalf("the form changed across the notice: address %q identity %q name %q", st.sshAddress, st.sshIdentity, st.sshName)
		}
		if len(h.store.Repos()) != 0 {
			t.Fatalf("closing the notice saved a repository: %+v", h.store.Repos())
		}
		closeDialog(t, h)
	})

	t.Run("test connection unchanged", func(t *testing.T) {
		_, addr := notGitAddr(t)
		h := newTestApp(t)
		openSSHForm(t, h)
		typeSSHForm(t, h, addr, srv.Identity, "")
		h.ui.Frame()
		if err := h.ui.Click("Test Connection"); err != nil {
			t.Fatalf("click Test Connection: %v\ntexts=%q", err, h.ui.Texts())
		}
		h.ui.Frame()
		h.drain()
		st := sshFormState(h)
		if !st.sshFailed || !strings.Contains(st.sshResult, "not a git repository") {
			t.Fatalf("Test Connection result = %q (failed %v), want the not-a-git error text", st.sshResult, st.sshFailed)
		}
		if h.ui.HasText("Not a Git Repository") {
			t.Fatal("Test Connection opened the notice")
		}
		closeDialog(t, h)
	})
}

// Escape inside the browser closes only the browser: the same key never
// reaches the dialog underneath, which keeps its draft.
func TestSSHBrowseEscapeKeepsUnderlyingDialogLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	addr := fmt.Sprintf("ssh://%s@%s:%d%s", srv.User, srv.Host, srv.Port, repo.Path)

	h := newTestApp(t)
	sshBrowseOpenDialog(t, h, addr, srv.Identity)
	h.drain()

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if sshBrowseStateOf(h).open {
		t.Fatal("browser stayed open after Escape")
	}
	if !sshFormState(h).sshOpen {
		t.Fatal("the dialog closed with the browser's Escape")
	}
	if got := sshFormState(h).sshAddress; got != addr {
		t.Fatalf("address after the browser's Escape = %q, want unchanged %q", got, addr)
	}

	// A second Escape closes the dialog itself.
	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
	if sshFormState(h).sshOpen {
		t.Fatal("the dialog stayed open after its own Escape")
	}
}

// The new buttons stay out of the Tab order: tabbing out of Address moves
// the focus straight into the identity field, as it always did.
func TestSSHBrowseTabOrderUnchangedLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	_ = repo
	_ = srv

	h := newTestApp(t)
	openSSHForm(t, h)
	if field, ok := h.ui.AccessByRole(ui.RoleTextField, "Address"); !ok || !field.Focused {
		t.Fatalf("Address field at open = %+v found=%v, want focused", field, ok)
	}
	h.ui.Key(0, ui.KeyTab)
	h.ui.Frame()
	field, ok := h.ui.AccessByRole(ui.RoleTextField, "Identity file (optional)")
	if !ok {
		t.Fatalf("no Identity file text field; texts=%q", h.ui.Texts())
	}
	if !field.Focused {
		t.Fatalf("Tab out of Address did not focus the identity field: %+v", field)
	}
	closeDialog(t, h)
}
