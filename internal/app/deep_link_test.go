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
