package app

// End-to-end tests of branchline://clone deep links: the parser accepts
// exactly https and ssh clone addresses, and handling a link only ever opens
// the Clone Repository dialog with the address filled in — a link never runs
// a clone or any git command, and a dialog already open turns the link into
// a toast instead.

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// cloneDeepLink percent-encodes addr into the url parameter of a clone deep
// link, as a sending application would.
func cloneDeepLink(addr string) string {
	return "branchline://clone?url=" + url.QueryEscape(addr)
}

// The parser accepts the https and ssh forms a clone link may carry — the
// scheme and host of the link itself case-insensitively, an empty or root
// path, unrelated extra parameters — and hands back the decoded address.
func TestParseCloneLinkAccepts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"https", cloneDeepLink("https://github.com/owner/repo.git"), "https://github.com/owner/repo.git"},
		{"https upper scheme in address", cloneDeepLink("HTTPS://ex.com/owner/repo"), "HTTPS://ex.com/owner/repo"},
		{"https username without password", cloneDeepLink("https://user@ex.com/owner/repo"), "https://user@ex.com/owner/repo"},
		{"https ipv6 host", cloneDeepLink("https://[::1]/owner/repo"), "https://[::1]/owner/repo"},
		{"https ipv6 host with port", cloneDeepLink("https://[2001:db8::1]:8443/owner/repo"), "https://[2001:db8::1]:8443/owner/repo"},
		{"ssh url", cloneDeepLink("ssh://git@ex.com/owner/repo.git"), "ssh://git@ex.com/owner/repo.git"},
		{"ssh url with port", cloneDeepLink("ssh://git@ex.com:2222/owner/repo"), "ssh://git@ex.com:2222/owner/repo"},
		{"ssh url no user", cloneDeepLink("ssh://ex.com/owner/repo"), "ssh://ex.com/owner/repo"},
		{"ssh ipv6 host", cloneDeepLink("ssh://[::1]/owner/repo"), "ssh://[::1]/owner/repo"},
		{"ssh ipv6 host with user and port", cloneDeepLink("ssh://git@[2001:db8::1]:2222/owner/repo"), "ssh://git@[2001:db8::1]:2222/owner/repo"},
		{"ssh upper scheme in address", cloneDeepLink("SSH://git@ex.com/r"), "SSH://git@ex.com/r"},
		{"scp user host path", cloneDeepLink("git@github.com:owner/repo.git"), "git@github.com:owner/repo.git"},
		{"scp one letter host with user", cloneDeepLink("git@h:owner/repo"), "git@h:owner/repo"},
		{"scp host path no user", cloneDeepLink("github.com:owner/repo.git"), "github.com:owner/repo.git"},
		{"scp colonless user", cloneDeepLink("@host:path"), "@host:path"},
		{"scp upper host user", cloneDeepLink("GIT@HOST:owner/repo"), "GIT@HOST:owner/repo"},
		{"link scheme and host uppercase", "BRANCHLINE://CLONE?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"link mixed case", "Branchline://Clone/?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"link no slash host", "branchline://clone?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"link trailing root path", "branchline://clone/?url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"extra parameters ignored", cloneDeepLink("https://ex.com/r") + "&ref=main&x=1", "https://ex.com/r"},
		{"extra parameters before", "branchline://clone?ref=main&url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"malformed unrelated parameter ignored", "branchline://clone?junk=%zz&url=" + url.QueryEscape("https://ex.com/r"), "https://ex.com/r"},
		{"encoded question mark", cloneDeepLink("https://ex.com/r?ref=a?b"), "https://ex.com/r?ref=a?b"},
		{"encoded ampersand", cloneDeepLink("https://ex.com/r?a=1&b=2"), "https://ex.com/r?a=1&b=2"},
		{"encoded fragment", cloneDeepLink("https://ex.com/r#frag"), "https://ex.com/r#frag"},
		{"fragment after link", cloneDeepLink("https://ex.com/r") + "#frag", "https://ex.com/r"},
		{"address at length limit", cloneDeepLink("https://ex.com/" + strings.Repeat("a", 2048-len("https://ex.com/"))), "https://ex.com/" + strings.Repeat("a", 2048-len("https://ex.com/"))},
		{"scp path with colons deeper", cloneDeepLink("git@host:dir/a:b"), "git@host:dir/a:b"},
		{"scp tilde path", cloneDeepLink("git@host:~/repo.git"), "git@host:~/repo.git"},
		{"percent encoding inside the address kept", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%2520b", "https://ex.com/a%20b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCloneLink(tc.raw)
			if err != nil {
				t.Fatalf("parseCloneLink(%q) error = %v, want accept %q", tc.raw, err, tc.want)
			}
			if got != tc.want {
				t.Fatalf("parseCloneLink(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// The parser rejects everything else: links that are not the clone task are
// not supported, and a clone link whose address is missing, malformed, or
// not an https or ssh address is a bad address.
func TestParseCloneLinkRejects(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
		want error
	}{
		// Not the clone task at all.
		{"empty string", "", errLinkNotSupported},
		{"other scheme", "other://clone?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"no scheme", "clone?url=x", errLinkNotSupported},
		{"other host", "branchline://open?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"host with trailing dot", "branchline://clone.?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"host with port", "branchline://clone:443?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"host with userinfo", "branchline://user@clone?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"path below clone", "branchline://clone/extra?url=" + url.QueryEscape("https://ex.com/r"), errLinkNotSupported},
		{"uppercase scheme of another app", "HTTPS://clone?url=x", errLinkNotSupported},

		// The url parameter is not exactly one well-formed value.
		{"no parameters", "branchline://clone", errLinkBadAddress},
		{"url missing with other parameters", "branchline://clone?ref=main", errLinkBadAddress},
		{"url empty", "branchline://clone?url=", errLinkBadAddress},
		{"url bare key", "branchline://clone?url", errLinkBadAddress},
		{"url twice", "branchline://clone?url=a&url=b", errLinkBadAddress},
		{"url twice same value", "branchline://clone?url=a&url=a", errLinkBadAddress},
		{"url malformed percent", "branchline://clone?url=%zz", errLinkBadAddress},
		{"url malformed percent with valid twin", "branchline://clone?url=%zz&url=" + url.QueryEscape("https://ex.com/r"), errLinkBadAddress},
		{"key percent encoded url accepted as url", "branchline://clone?u%72l=" + url.QueryEscape("https://ex.com/r"), nil},

		// The address itself.
		{"http", cloneDeepLink("http://ex.com/owner/repo"), errLinkBadAddress},
		{"git scheme", cloneDeepLink("git://ex.com/owner/repo"), errLinkBadAddress},
		{"git+ssh scheme", cloneDeepLink("git+ssh://ex.com/owner/repo"), errLinkBadAddress},
		{"file scheme", cloneDeepLink("file:///tmp/repo"), errLinkBadAddress},
		{"file scheme with host", cloneDeepLink("file://localhost/tmp/repo"), errLinkBadAddress},
		{"ftp scheme", cloneDeepLink("ftp://ex.com/r"), errLinkBadAddress},
		{"local absolute path", cloneDeepLink("/tmp/repo"), errLinkBadAddress},
		{"local relative path", cloneDeepLink("owner/repo"), errLinkBadAddress},
		{"home path", cloneDeepLink("~/repo"), errLinkBadAddress},
		{"dot path", cloneDeepLink("./repo"), errLinkBadAddress},
		{"windows drive backslash path", cloneDeepLink(`C:\x`), errLinkBadAddress},
		{"windows drive deep path", cloneDeepLink(`C:\Users\owner\repo`), errLinkBadAddress},
		{"windows drive slash path", cloneDeepLink("C:/Users/owner/repo"), errLinkBadAddress},
		{"windows drive lowercase", cloneDeepLink(`c:\repo`), errLinkBadAddress},
		{"leading dash", cloneDeepLink("-Xanything"), errLinkBadAddress},
		{"ext transport", cloneDeepLink("ext::ssh -oProxyCommand=x host path"), errLinkBadAddress},
		{"ext transport without space", cloneDeepLink("ext::cmd"), errLinkBadAddress},
		{"ext transport with url scheme", cloneDeepLink("ext::ssh://ex.com/r"), errLinkBadAddress},
		{"fd transport", cloneDeepLink("fd::17/foo"), errLinkBadAddress},
		{"https double colon", cloneDeepLink("https::foo/bar"), errLinkBadAddress},
		{"https double colon with url", cloneDeepLink("https::https://ex.com/r"), errLinkBadAddress},
		{"double colon in scp head", cloneDeepLink("host::path"), errLinkBadAddress},
		{"double colon before slash", cloneDeepLink("git@host:a::b"), errLinkBadAddress},
		{"https no host", cloneDeepLink("https:///owner/repo"), errLinkBadAddress},
		{"https host only slashes", cloneDeepLink("https://"), errLinkBadAddress},
		{"https with password", cloneDeepLink("https://user:secret@ex.com/owner/repo"), errLinkBadAddress},
		{"https with empty password", cloneDeepLink("https://user:@ex.com/owner/repo"), errLinkBadAddress},
		{"https dash host", cloneDeepLink("https://-evil.com/owner/repo"), errLinkBadAddress},
		{"https bracketed dash host", cloneDeepLink("https://[-evil]/x"), errLinkBadAddress},
		{"https invalid port", cloneDeepLink("https://ex.com:abc/x"), errLinkBadAddress},
		{"ssh dash host", cloneDeepLink("ssh://-evil/x"), errLinkBadAddress},
		{"ssh bracketed dash host", cloneDeepLink("ssh://[-evil]/x"), errLinkBadAddress},
		{"ssh empty bracketed host", cloneDeepLink("ssh://[]/x"), errLinkBadAddress},
		{"ssh dash user", cloneDeepLink("ssh://-git@ex.com/x"), errLinkBadAddress},
		{"ssh no host", cloneDeepLink("ssh:///x"), errLinkBadAddress},
		{"ssh invalid port", cloneDeepLink("ssh://ex.com:abc/x"), errLinkBadAddress},
		{"ssh negative port", cloneDeepLink("ssh://ex.com:-22/x"), errLinkBadAddress},
		{"scp empty host", cloneDeepLink(":path"), errLinkBadAddress},
		{"scp empty path", cloneDeepLink("git@host:"), errLinkBadAddress},
		{"scp bare host empty path", cloneDeepLink("host:"), errLinkBadAddress},
		{"scp bare host no colon", cloneDeepLink("github.com"), errLinkBadAddress},
		{"scp slash before colon", cloneDeepLink("user/host:path"), errLinkBadAddress},
		{"scp backslash before colon", cloneDeepLink(`dir\host:path`), errLinkBadAddress},
		{"scp dash host", cloneDeepLink("-host:path"), errLinkBadAddress},
		{"scp dash user", cloneDeepLink("-u@host:path"), errLinkBadAddress},
		{"scp bracketed dash host", cloneDeepLink("[-oProxyCommand=id]:repo"), errLinkBadAddress},
		{"scp user bracketed dash host", cloneDeepLink("git@[-oProxyCommand=id]:repo"), errLinkBadAddress},
		{"scp bracketed ipv6 empty path", cloneDeepLink("[2001:db8:0:0:0:0:0:1]:"), errLinkBadAddress},
		{"scp bracketed ipv6", cloneDeepLink("[2001:db8::1]:owner/repo"), errLinkBadAddress},
		{"literal space", "branchline://clone?url=" + url.QueryEscape("https://ex.com/a b"), errLinkBadAddress},
		{"encoded space", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%20b", errLinkBadAddress},
		{"encoded tab", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%09b", errLinkBadAddress},
		{"encoded newline", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%0ab", errLinkBadAddress},
		{"encoded carriage return", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%0db", errLinkBadAddress},
		{"encoded NUL", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%00b", errLinkBadAddress},
		{"encoded DEL", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%7fb", errLinkBadAddress},
		{"encoded nbsp", "branchline://clone?url=https%3A%2F%2Fex.com%2Fa%c2%a0b", errLinkBadAddress},
		{"overlong address", cloneDeepLink("https://ex.com/" + strings.Repeat("a", 2049-len("https://ex.com/"))), errLinkBadAddress},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCloneLink(tc.raw)
			if tc.want == nil {
				// The one row that is an accept: the percent-encoded key
				// decodes to url, so the pair counts as the url parameter.
				if err != nil {
					t.Fatalf("parseCloneLink(%q) error = %v, want accept", tc.raw, err)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("parseCloneLink(%q) error = %v, want %v (got %q)", tc.raw, err, tc.want, got)
			}
			if got != "" {
				t.Fatalf("parseCloneLink(%q) = %q alongside error %v", tc.raw, got, err)
			}
		})
	}
}

// writeCountingGit writes a git wrapper that appends one line per invocation
// to countFile and hands every call through to the real git, so a test can
// count exactly how many git commands the application ran. It returns the
// wrapper's path.
func writeCountingGit(t *testing.T, root, countFile string) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("git on PATH: %v", err)
	}
	fake := filepath.Join(root, "countinggit")
	script := "#!/bin/sh\n" +
		"printf 'x\\n' >> " + shellQ(countFile) + "\n" +
		"exec " + shellQ(realGit) + " \"$@\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatalf("write counting git: %v", err)
	}
	return fake
}

// gitInvocationCount is the number of lines the counting git wrapper has
// written so far.
func gitInvocationCount(t *testing.T, countFile string) int {
	t.Helper()
	b, err := os.ReadFile(countFile)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatalf("read git invocation count: %v", err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if line != "" {
			n++
		}
	}
	return n
}

// A valid clone link opens the Clone Repository dialog with the address
// filled in, the folder name derived as if the user had typed the address,
// and the location at This Mac — and handling the link runs no git command
// at all. The clone afterwards is the user's own click: typing the fixture
// address over the prefill and clicking Clone walks the ordinary clone path.
func TestDeepLinkPrefillsCloneDialogWithoutGit(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "up.git")
	wantHead := newBareCloneSource(t, "up", bare)
	parent := filepath.Join(root, "code")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}

	countFile := filepath.Join(root, "git.count")
	fake := writeCountingGit(t, root, countFile)
	h := newTestApp(t)
	closeSync(t, h)
	useFakeGitPath(t, h, fake)

	h.app.openDeepLink(cloneDeepLink("https://github.com/owner/prefill-example.git"))
	h.ui.Frame()

	st := h.app.cloneUI()
	if !st.open {
		t.Fatal("the Clone dialog did not open for the link")
	}
	if st.url != "https://github.com/owner/prefill-example.git" {
		t.Fatalf("prefilled url = %q, want the link's address", st.url)
	}
	if st.name != "prefill-example" {
		t.Fatalf("derived folder name = %q, want prefill-example", st.name)
	}
	if st.nameEdited {
		t.Fatal("the prefill marked the folder name hand-edited")
	}
	if st.location != cloneThisMac {
		t.Fatalf("location = %d, want This Mac (%d)", st.location, cloneThisMac)
	}
	if st.busy {
		t.Fatal("the link started a clone")
	}
	if !h.ui.HasText("Repository URL") {
		t.Fatalf("the Clone dialog is not in the frame; texts=%q", h.ui.Texts())
	}
	if got := gitInvocationCount(t, countFile); got != 0 {
		t.Fatalf("handling the link ran %d git command(s), want none — a link must never clone on its own", got)
	}

	// The user finishing what the link prepared: the fixture address over
	// the prefill, the parent folder chosen, Clone clicked. Editing the
	// address updates the derived folder name because prefill left
	// nameEdited false.
	replaceField(t, h, "Repository URL", bare)
	if got := h.app.cloneUI().name; got != "up" {
		t.Fatalf("folder name after editing URL = %q, want up", got)
	}
	replaceField(t, h, "Parent Folder", parent)
	if err := h.ui.Click("Clone"); err != nil {
		t.Fatalf("click Clone: %v", err)
	}
	h.ui.Frame()
	h.drain()

	if h.app.cloneUI().open {
		t.Fatalf("dialog stayed open after the user's clone; err %q", h.app.cloneUI().err)
	}
	target := filepath.Join(parent, "up")
	got := strings.TrimSpace(runGitCommand(t, target, "rev-parse", "HEAD"))
	if got != wantHead {
		t.Fatalf("clone HEAD = %q, want %q", got, wantHead)
	}
	// The counting wrapper itself is proven by the user's clone: the count
	// must move once git really runs.
	if n := gitInvocationCount(t, countFile); n == 0 {
		t.Fatal("the counting git saw no invocations even after the user's clone — the zero count above proves nothing")
	}
}

// With any other dialog open the link changes nothing: the open dialog is
// exactly as it was, no Clone dialog joins it, and the answer is only the
// close-the-dialog toast — without echoing the link.
func TestDeepLinkWithDialogOpenOnlyToasts(t *testing.T) {
	alpha := newGitRepo(t, "link-alpha")
	alpha.CommitFile("a.txt", "one\n", "alpha commit")

	h := newTestApp(t)
	closeSync(t, h)
	h.openRepo(alpha.StoreRepo())
	h.drain()

	// Open a real dialog: the not-a-git notice of a dropped folder.
	if !h.ui.DropFiles(dropCenterX, dropCenterY, t.TempDir()) {
		t.Fatal("setup: the window did not take the non-git folder")
	}
	h.drain()
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("setup: the not-a-git notice did not open; texts=%q", h.ui.Texts())
	}
	h.ui.Frame()

	h.app.openDeepLink(cloneDeepLink("https://github.com/owner/unreachable-prefill.git"))
	h.ui.Frame()

	if h.app.cloneUI().open {
		t.Fatal("the Clone dialog opened over the notice")
	}
	if !h.ui.HasText("Not a Git Repository") {
		t.Fatalf("the notice closed for the link; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Close the open dialog, then open the link again.") {
		t.Fatalf("close-the-dialog toast missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("unreachable-prefill") {
		t.Fatalf("the toast echoed the link; texts=%q", h.ui.Texts())
	}

	mustClick(t, h, "Close")
	h.ui.Frame()
}

// With the Clone dialog already open and idle the link leaves the user's
// draft untouched and answers with the close-the-dialog toast without
// echoing the link.
func TestDeepLinkWithIdleCloneDialogOnlyToasts(t *testing.T) {
	h := newTestApp(t)
	closeSync(t, h)
	openCloneDialog(t, h)

	const draft = "https://github.com/owner/existing-draft.git"
	h.ui.Type(draft)
	h.ui.Frame()
	if st := h.app.cloneUI(); st.url != draft || st.name != "existing-draft" {
		t.Fatalf("setup: draft = (%q, %q), want (%q, existing-draft)", st.url, st.name, draft)
	}
	if h.ui.HasText("Close the open dialog, then open the link again.") {
		t.Fatal("setup: close-the-dialog toast already visible before the link")
	}

	h.app.openDeepLink(cloneDeepLink("https://github.com/owner/incoming-link.git"))
	h.ui.Frame()

	st := h.app.cloneUI()
	if !st.open || st.busy {
		t.Fatalf("the idle Clone dialog state changed: open=%v busy=%v", st.open, st.busy)
	}
	if st.url != draft || st.name != "existing-draft" {
		t.Fatalf("the link replaced the draft: got (%q, %q), want (%q, existing-draft)", st.url, st.name, draft)
	}
	if !h.ui.HasText("Close the open dialog, then open the link again.") {
		t.Fatalf("close-the-dialog toast missing; texts=%q", h.ui.Texts())
	}
	if h.ui.HasText("incoming-link") {
		t.Fatalf("the toast echoed the link; texts=%q", h.ui.Texts())
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}

// With the Clone dialog itself open mid-clone the link is the same toast and
// nothing else: the running clone is untouched and no second dialog opens.
func TestDeepLinkWhileCloningOnlyToasts(t *testing.T) {
	root := t.TempDir()
	bare := filepath.Join(root, "up.git")
	newBareCloneSource(t, "up", bare)
	parent := filepath.Join(root, "code")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatalf("mkdir parent: %v", err)
	}

	h := newTestApp(t)
	closeSync(t, h)
	openCloneDialog(t, h)

	// Start a real clone and hold its worker: the dialog is mid-clone for
	// as long as the test needs, with no process and no sleep involved.
	h.queue.PauseWorkers()
	h.ui.Type(bare)
	h.ui.Frame()
	replaceField(t, h, "Parent Folder", parent)
	if err := h.ui.Click("Clone"); err != nil {
		t.Fatalf("click Clone: %v", err)
	}
	h.ui.Frame()
	worker := h.queue.WaitWorker(t)
	if st := h.app.cloneUI(); !st.busy {
		t.Fatal("setup: the clone is not running")
	}

	h.app.openDeepLink(cloneDeepLink("https://github.com/owner/never-prefilled.git"))
	h.ui.Frame()

	st := h.app.cloneUI()
	if !st.open || !st.busy {
		t.Fatalf("the clone dialog changed for the link: open=%v busy=%v", st.open, st.busy)
	}
	if st.url != bare {
		t.Fatalf("the link overwrote the cloning url to %q", st.url)
	}
	if !h.ui.HasText("Cloning…") {
		t.Fatalf("the cloning status vanished; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Close the open dialog, then open the link again.") {
		t.Fatalf("close-the-dialog toast missing; texts=%q", h.ui.Texts())
	}

	// Let the clone finish so the test leaves nothing running.
	h.queue.ResumeWorkers()
	h.queue.ReleaseWorker(worker)
	h.drain()
	if h.app.cloneUI().open {
		t.Fatalf("teardown: the clone did not finish; err %q", h.app.cloneUI().err)
	}
}

// A link that is not the clone task or whose address the rules reject is
// only a toast: the Clone dialog never opens and the link's content is not
// echoed.
func TestDeepLinkRejectedLinksOnlyToast(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		toast   string
		content string
	}{
		{"other scheme", "other://clone?url=x", "This link is not supported.", "other://"},
		{"branchline other task", "branchline://open?url=x", "This link is not supported.", "open"},
		{"clone without url parameter", "branchline://clone", "Links can only clone https or ssh URLs.", ""},
		{"clone with two url parameters", "branchline://clone?url=a&url=b", "Links can only clone https or ssh URLs.", ""},
		{"http address", cloneDeepLink("http://ex.com/owner/repo"), "Links can only clone https or ssh URLs.", "http://ex.com"},
		{"file address", cloneDeepLink("file:///tmp/repo"), "Links can only clone https or ssh URLs.", "file://"},
		{"local path", cloneDeepLink("/tmp/repo"), "Links can only clone https or ssh URLs.", "/tmp/repo"},
		{"https with password", cloneDeepLink("https://user:secret@ex.com/r"), "Links can only clone https or ssh URLs.", "secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestApp(t)
			closeSync(t, h)

			h.app.openDeepLink(tc.raw)
			h.ui.Frame()

			if h.app.cloneUI().open {
				t.Fatal("the Clone dialog opened for a rejected link")
			}
			if !h.ui.HasText(tc.toast) {
				t.Fatalf("toast %q missing; texts=%q", tc.toast, h.ui.Texts())
			}
			if tc.content != "" && h.ui.HasText(tc.content) {
				t.Fatalf("the toast echoed %q of the link; texts=%q", tc.content, h.ui.Texts())
			}
		})
	}
}

// Links arriving before the app exists queue in order and flush when it is
// built: the first opens the Clone dialog, the second meets that open dialog
// and is only a toast — before any frame could separate them. Links after
// the flush go straight to the app.
func TestDeepLinkRouterFlushesStartupLinksInOrder(t *testing.T) {
	h := newTestApp(t)
	closeSync(t, h)

	r := &deepLinkRouter{}
	r.receive(cloneDeepLink("https://github.com/owner/alpha.git"))
	r.receive(cloneDeepLink("https://github.com/owner/beta.git"))
	if len(r.pending) != 2 {
		t.Fatalf("the router holds %d links before the app exists, want 2", len(r.pending))
	}
	// Nothing opens while the app does not exist.
	if h.app.cloneUI().open {
		t.Fatal("the Clone dialog opened before the app existed")
	}

	// The app finishing startup flushes the queue; no frame separates the
	// two links, exactly as no frame separates them in production.
	r.start(h.app)
	if len(r.pending) != 0 {
		t.Fatalf("the router still holds %d links after the flush", len(r.pending))
	}
	h.ui.Frame()

	st := h.app.cloneUI()
	if !st.open {
		t.Fatal("the first queued link did not open the Clone dialog")
	}
	if st.url != "https://github.com/owner/alpha.git" {
		t.Fatalf("prefilled url = %q, want the first link's alpha address", st.url)
	}
	if !h.ui.HasText("Close the open dialog, then open the link again.") {
		t.Fatalf("the second queued link did not meet the open dialog; texts=%q", h.ui.Texts())
	}

	// After the flush a new link is handled at once — here against the
	// still open dialog, so the alpha prefill stays.
	r.receive(cloneDeepLink("https://github.com/owner/gamma.git"))
	h.ui.Frame()
	if got := h.app.cloneUI().url; got != "https://github.com/owner/alpha.git" {
		t.Fatalf("a post-flush link changed the prefill to %q", got)
	}

	h.ui.Key(0, ui.KeyEscape)
	h.ui.Frame()
}
