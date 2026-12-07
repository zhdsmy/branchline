package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/zhdsmy/branchline/internal/git"
	"github.com/zhdsmy/branchline/internal/store"
)

// roundtripCommitAssertions verifies the clipboard round trip on the target
// repository: git rev-parse and git log run through the git function the
// caller passes — the local CLI or the server's — so the one test body
// covers this Mac and the SSH server.
func roundtripCommitAssertions(t *testing.T, run func(args ...string) string, sourceTree, wantAuthor, wantSubject string) {
	t.Helper()
	if got := run("rev-parse", "HEAD^{tree}"); got != sourceTree {
		t.Fatalf("tree of the applied commit = %q, want %q", got, sourceTree)
	}
	if got := run("log", "-1", "--format=%an <%ae>"); got != wantAuthor {
		t.Fatalf("author of the applied commit = %q, want %q", got, wantAuthor)
	}
	if got := run("log", "-1", "--format=%s"); got != wantSubject {
		t.Fatalf("subject of the applied commit = %q, want %q", got, wantSubject)
	}
	if got := run("rev-list", "--count", "HEAD"); got != "2" {
		t.Fatalf("target history after the apply = %s commits, want 2: the patch must apply on top of the parent", got)
	}
}

// The whole loop of both features: Copy as Patch copies a commit of one
// repository, a clone checked out at the commit's parent takes it through
// Apply Patch from Clipboard with Create commits, and the new commit's
// tree, author and subject are the original commit's.
func TestPatchCopyClipboardApplyRoundtrip(t *testing.T) {
	repo := newGitRepo(t, "patch-roundtrip")
	repo.CommitFile("base.txt", "base\n", "base commit")
	// The copied commit carries an author the target clone's configuration
	// does not know, so the applied commit's author can only have come out
	// of the patch itself.
	repo.WriteFile("feature.txt", "feature v1\n")
	repo.Git("add", "--", "feature.txt")
	repo.Git("-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-m", "add the feature")
	c2 := strings.TrimSpace(repo.Git("rev-parse", "HEAD"))

	h := newTestApp(t)
	rig := installMenuBar(h)
	openHistoryPage(t, h, repo.StoreRepo())

	h.ui.SetClipboard("")
	chooseCopyAsPatch(t, h, c2, "add the feature")
	h.drain()
	patch := h.ui.Clipboard()
	if want := gitShowEmail(t, repo.Path(), c2); patch != want {
		t.Fatalf("clipboard patch %d bytes, CLI %d bytes — not byte-identical", len(patch), len(want))
	}

	cloneDir := filepath.Join(t.TempDir(), "clone")
	runGitCommand(t, "", "clone", "-q", repo.Path(), cloneDir)
	runGitCommand(t, cloneDir, "reset", "-q", "--hard", "HEAD~1")
	runGitCommand(t, cloneDir, "config", "user.name", "Branchline Test")
	runGitCommand(t, cloneDir, "config", "user.email", "test@branchline.local")

	h.openRepo(store.Repo{Kind: store.Local, Path: cloneDir, Name: "roundtrip-clone"})
	h.drain()
	clickClipboardPatchMenu(t, h, rig)
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !ok || box.Disabled {
		t.Fatalf("Create commits = %+v found=%v, want enabled on the copied mailbox patch", box, ok)
	}
	tickPatchOption(t, h, "Create commits")
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the roundtrip apply recorded an error: %v", err)
	}
	if !h.ui.HasText("Applied the patch from the clipboard") {
		t.Fatalf("the clipboard-flow toast is missing; texts=%q", h.ui.Texts())
	}

	sourceTree := gitOutTrim(t, repo.Path(), "rev-parse", c2+"^{tree}")
	run := func(args ...string) string { return gitOutTrim(t, cloneDir, args...) }
	roundtripCommitAssertions(t, run, sourceTree, "Patch Author <patch.author@example.com>", "add the feature")
}

// The same round trip over a loopback SSH connection: the commit's patch is
// read with the server's git, the clipboard carries it on this Mac, and a
// server-side clone at the parent commit applies it as a commit whose tree
// is the original commit's.
func TestPatchCopyClipboardApplyRoundtripLoopbackSSH(t *testing.T) {
	repo, srv := loopbackSSHRepo(t)
	// The copied commit carries an author the target clone's configuration
	// does not know, so the applied commit's author can only have come out
	// of the patch itself.
	srv.WriteFile(t, repo.Path, "f.txt", []byte("v1\n"))
	srv.RunGit(t, repo.Path, "add", "--", "f.txt")
	srv.RunGit(t, repo.Path, "-c", "user.name=Patch Author", "-c", "user.email=patch.author@example.com",
		"commit", "-q", "-m", "add f over ssh")
	c1 := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", "HEAD"))

	h := newTestApp(t, repo)
	rig := installMenuBar(h)
	openSSHHistoryPage(t, h, repo)

	h.ui.SetClipboard("")
	chooseCopyAsPatch(t, h, c1, "add f over ssh")
	h.drain()
	patch := h.ui.Clipboard()
	want := gitShowEmailRemote(t, srv, repo.Path, c1)
	if patch != string(want) {
		t.Fatalf("clipboard patch %d bytes, server CLI %d bytes — not byte-identical\ngot head:  %q\nwant head: %q",
			len(patch), len(want), firstLine(patch), firstLine(string(want)))
	}

	// A clone of the source repository on the server, reset to the copied
	// commit's parent, is the target the patch applies onto.
	parent := srv.TempDir(t, "roundtrip-target")
	var script strings.Builder
	script.WriteString("set -eu\nexport GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 LC_ALL=C\ngit clone -q ")
	script.WriteString(git.ShellQuote(repo.Path))
	script.WriteString(" ")
	script.WriteString(git.ShellQuote(parent))
	script.WriteString("\ngit -C ")
	script.WriteString(git.ShellQuote(parent))
	script.WriteString(" reset -q --hard HEAD~1\ngit -C ")
	script.WriteString(git.ShellQuote(parent))
	script.WriteString(" config user.name 'Branchline Test'\ngit -C ")
	script.WriteString(git.ShellQuote(parent))
	script.WriteString(" config user.email 'test@branchline.invalid'\n")
	srv.RunShellInput(t, script.String(), nil)

	target, err := store.ParseAddress(srv.Address(parent))
	if err != nil {
		t.Fatalf("parse target address: %v", err)
	}
	target.Name = "roundtrip-target"
	target.Identity = srv.Identity

	h.openRepo(target)
	h.drain()
	clickClipboardPatchMenu(t, h, rig)
	if box, ok := h.ui.AccessByRole(ui.RoleCheckBox, "Create commits"); !ok || box.Disabled {
		t.Fatalf("Create commits = %+v found=%v, want enabled on the copied mailbox patch", box, ok)
	}
	tickPatchOption(t, h, "Create commits")
	confirmPatchApply(t, h)
	if err := h.app.session.ActionErr(); err != nil {
		t.Fatalf("the SSH roundtrip apply recorded an error: %v", err)
	}

	sourceTree := strings.TrimSpace(srv.RunGit(t, repo.Path, "rev-parse", c1+"^{tree}"))
	run := func(args ...string) string {
		full := append([]string(nil), args...)
		return strings.TrimSpace(srv.RunGit(t, parent, full...))
	}
	roundtripCommitAssertions(t, run, sourceTree, "Patch Author <patch.author@example.com>", "add f over ssh")
}
