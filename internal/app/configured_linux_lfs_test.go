package app

// The Git LFS dialog of a configured Linux SSH repository against the
// server's real git-lfs: the version of whichever git-lfs the image
// carries — 2.9 and 3.x alike, so the test never pins one — the setup
// installing the filters into the container's global configuration, a
// track written by the real git-lfs, and the preview listing the matching
// file. The images carry git-lfs; should one ever not, the setup step
// fails rather than silently passing, because the test re-reads the
// initialized state after it.

import (
	"strings"
	"testing"

	"github.com/zhdsmy/branchline/internal/git"
)

func TestConfiguredLinuxLFSDialog(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	// The repository must offer the hooks directory a real install writes:
	// the fixture disables hooks for every other test, and a git-lfs that
	// cannot place its hooks there is not the setup this test verifies.
	srv.RunGit(t, repo.Path, "config", "--unset", "core.hooksPath")

	// Whichever state the container's global configuration is in from
	// earlier runs, the dialog starts uninitialized: the reset removes
	// exactly the lfs filter section and leaves the rest of the server's
	// configuration alone. The cleanup restores that same uninitialized
	// state when the test finishes.
	srv.RunShell(t, `git config --global --remove-section filter.lfs 2>/dev/null || true`)
	t.Cleanup(func() {
		srv.RunShell(t, `git config --global --remove-section filter.lfs 2>/dev/null || true`)
	})

	// A file the preview matches later.
	srv.WriteFile(t, repo.Path, "data.dat", []byte("data\n"))

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openLFSThroughMenu(t, h)
	h.drain()

	// The version shows without pinning it: 2.9 and 3.x both print a
	// git-lfs/<version> first field.
	versionShown := false
	for _, info := range h.ui.AccessAll() {
		name := info.Name
		if strings.HasPrefix(name, "git-lfs/") && len(name) > len("git-lfs/") && name[len("git-lfs/")] >= '0' && name[len("git-lfs/")] <= '9' {
			versionShown = true
		}
	}
	if !versionShown {
		t.Fatalf("no git-lfs/<digits> version on screen; texts=%q", h.ui.Texts())
	}
	if !h.ui.HasText("Git LFS is not set up for this repository.") {
		t.Fatalf("the repository does not start uninitialized; texts=%q", h.ui.Texts())
	}

	clickLFSButton(t, h, "Set Up Git LFS")
	h.drain()
	if !lfsStateOf(h).initialized {
		t.Fatalf("the setup did not initialize the repository; texts=%q", h.ui.Texts())
	}

	typeInLFSField(t, h, "Pattern to Track", "*.dat")
	clickLFSButton(t, h, "Track Pattern")
	h.drain()

	attributes := string(srv.ReadFile(t, repo.Path, ".gitattributes"))
	if !strings.Contains(attributes, "*.dat filter=lfs") {
		t.Fatalf("the server's .gitattributes = %q, want the tracked line", attributes)
	}
	staged := srv.RunGit(t, repo.Path, "diff", "--cached", "--name-only")
	if !strings.Contains(staged, ".gitattributes") {
		t.Fatalf(".gitattributes is not staged on the server: %q", staged)
	}

	// The input cleared after the track; typing the pattern again previews
	// the file written before.
	typeInLFSField(t, h, "Pattern to Track", "*.dat")
	clickLFSButton(t, h, "Preview Matches")
	h.drain()
	if !lfsAccessHas(h, "data.dat") {
		t.Errorf("the preview does not list data.dat; texts=%q", h.ui.Texts())
	}

	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}

// The files section of the dialog against the server's real git-lfs: after
// the setup and a track, a committed .bin file lists as Downloaded — the
// object is local because the commit's clean filter wrote it — and the
// locks read either degrades to the unavailable note or answers an empty
// lock list (git-lfs 2.9.2, 3.4.1 and 3.7.1 all exit 0 with [] when a
// repository has no remote), keeping the listing usable either way. The
// commit runs through the shell of the server, not RunGit, because the
// clean filter of the track lives in the container's global configuration
// and RunGit points GIT_CONFIG_GLOBAL at /dev/null. The cleanup restores
// the uninitialized global state exactly as TestConfiguredLinuxLFSDialog
// does.
func TestConfiguredLinuxLFSFiles(t *testing.T) {
	repo, srv := configuredLinuxRepo(t)

	srv.RunGit(t, repo.Path, "config", "--unset", "core.hooksPath")

	srv.RunShell(t, `git config --global --remove-section filter.lfs 2>/dev/null || true`)
	t.Cleanup(func() {
		srv.RunShell(t, `git config --global --remove-section filter.lfs 2>/dev/null || true`)
	})

	h := newTestApp(t)
	h.openRepo(repo)
	h.drain()
	if err := h.app.session.LoadErr(); err != nil {
		t.Fatalf("SSH snapshot load failed: %v", err)
	}

	openLFSThroughMenu(t, h)
	h.drain()

	clickLFSButton(t, h, "Set Up Git LFS")
	h.drain()
	if !lfsStateOf(h).initialized {
		t.Fatalf("the setup did not initialize the repository; texts=%q", h.ui.Texts())
	}

	typeInLFSField(t, h, "Pattern to Track", "*.bin")
	clickLFSButton(t, h, "Track Pattern")
	h.drain()

	// The commit's clean filter turns data.bin into a pointer and stores
	// the object in the repository's LFS cache, so the file lists as
	// downloaded. The shell of the server reads the global configuration
	// the setup wrote; RunGit's /dev/null global would bypass the filter.
	srv.WriteFile(t, repo.Path, "data.bin", []byte("binary-data\n"))
	srv.RunShell(t, "cd "+git.ShellQuote(repo.Path)+" && git add .gitattributes data.bin && git commit -q -m 'add lfs binary'")

	clickLFSShowFiles(t, h)
	h.drain()

	st := lfsStateOf(h)
	if st.filesErr != "" {
		t.Fatalf("listing files failed: %s", st.filesErr)
	}
	if !lfsAccessHas(h, "data.bin, Downloaded") {
		t.Errorf("the committed file does not list as downloaded; texts=%q", h.ui.Texts())
	}
	if lfsAccessHas(h, "data.bin, Pointer only") {
		t.Error("the committed file lists as pointer only although its object is local")
	}
	if btn := lfsButton(t, h, "Lock data.bin"); btn.Disabled {
		t.Error("the Lock button is disabled on the listed file")
	}
	unavailable := false
	for _, txt := range h.ui.Texts() {
		if strings.HasPrefix(txt, "Locks are unavailable:") {
			unavailable = true
		}
	}
	if st.locksErr != "" && !unavailable {
		t.Errorf("locks failed (%q) without showing the locks-unavailable note; texts=%q", st.locksErr, h.ui.Texts())
	}
	if st.locksErr == "" && unavailable {
		t.Errorf("locks succeeded with an empty list yet showed a locks-unavailable note; texts=%q", h.ui.Texts())
	}

	escapeCloses(t, h, func() bool { return !lfsStateOf(h).open })
}
